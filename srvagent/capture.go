package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	ethPAll          = 0x0003
	solPacket        = 263
	packetRxRing     = 5
	packetStatistics = 6
	packetVersion    = 10
	tpacketV3        = 2
	tpStatusUser     = 1
	pktOutgoing      = 4

	deepSnap   = 2048 // пакет целиком (для разбора TLS/QUIC/HTTP/DNS)
	headSnap   = 128  // только заголовки (-deep=false)
	rawCap     = 384  // сколько байт каждого пакета хранить для просмотра
	blockSize  = 1 << 20
	blockNr    = 8
	ringPkts   = 5000
	trafficLen = 300 // секунд истории
	maxFlows   = 30000
	flowIdleMs = 300_000
)

var snapLen uint32 = deepSnap

const (
	DirIn  uint8 = 0
	DirOut uint8 = 1
	DirLo  uint8 = 2
)

type Pkt struct {
	Seq    uint64
	TS     int64
	If     int32
	Dir    uint8
	Proto  uint8
	Eth    uint16
	Src    netip.Addr
	Dst    netip.Addr
	SP     uint16
	DP     uint16
	Len    uint32
	Flags  uint8
	TSeq   uint32 // TCP sequence
	PayOff uint16 // смещение полезной нагрузки от начала IP-заголовка
	PayEnd uint16 // конец полезной нагрузки (по длине из IP-заголовка, без padding)
	RawN   uint16 // сколько байт сохранено в c.raw
}

type FlowKey struct {
	Proto uint8
	L, R  netip.Addr
	LP    uint16
	RP    uint16
}

type Flow struct {
	If          int32
	Dir         uint8 // направление первого пакета-инициатора (in/out/lo)
	First, Last int64
	BIn, BOut   uint64
	PIn, POut   uint64
	RIn, ROut   float64
	pBIn, pBOut uint64
	Flags       uint8
	cliRemote   bool // клиент (инициатор) — удалённая сторона
	App         *AppInfo
	dpi         *dpiState
}

type TSample struct {
	T    int64  `json:"t"`
	In   uint64 `json:"in"`
	Out  uint64 `json:"out"`
	Lo   uint64 `json:"lo"`
	PIn  uint64 `json:"pin"`
	POut uint64 `json:"pout"`
}

type Capture struct {
	mu      sync.Mutex
	socks   *SockCache
	iface   string
	running bool
	stopped int64 // когда остановили (мс), 0 — не останавливали
	mode    string
	err     string
	started int64
	stopCh  chan struct{}
	doneCh  chan struct{}

	ring      []Pkt
	raw       []byte
	seq       uint64
	dpiActive int
	flows     map[FlowKey]*Flow
	hist      []TSample
	cur       TSample
	proto     map[string]uint64

	totPkts, totBytes uint64
	kernPkts, drops   uint64

	ifNames map[int32]string
	loIf    map[int32]bool
	listen  map[uint32]bool
}

func NewCapture(iface string, socks *SockCache) *Capture {
	c := &Capture{
		socks: socks, iface: iface,
		ring:   make([]Pkt, ringPkts),
		raw:    make([]byte, ringPkts*rawCap),
		flows:  map[FlowKey]*Flow{},
		proto:  map[string]uint64{},
		listen: map[uint32]bool{},
	}
	c.refreshIfaces()
	c.listen = socks.Get(0).ListenKeys
	return c
}

func htons(v uint16) uint16 { return v<<8 | v>>8 }

func (c *Capture) refreshIfaces() {
	ifs, _ := net.Interfaces()
	names := map[int32]string{}
	lo := map[int32]bool{}
	for _, i := range ifs {
		names[int32(i.Index)] = i.Name
		if i.Flags&net.FlagLoopback != 0 {
			lo[int32(i.Index)] = true
		}
	}
	c.mu.Lock()
	c.ifNames, c.loIf = names, lo
	c.mu.Unlock()
}

func (c *Capture) ifName(i int32) string {
	if n, ok := c.ifNames[i]; ok {
		return n
	}
	return fmt.Sprintf("if%d", i)
}

// ---------- запуск / остановка ----------

type tpacketReq3 struct {
	BlockSize, BlockNr, FrameSize, FrameNr, RetireBlkTov, SizeofPriv, FeatureReqWord uint32
}

func (c *Capture) Start() error {
	c.mu.Lock()
	if c.running {
		c.mu.Unlock()
		return nil
	}
	iface := c.iface
	c.mu.Unlock()

	fail := func(err error) error {
		c.mu.Lock()
		c.err = err.Error()
		c.mu.Unlock()
		return err
	}
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_DGRAM, int(htons(ethPAll)))
	if err != nil {
		return fail(fmt.Errorf("socket(AF_PACKET): %w (нужен root или CAP_NET_RAW)", err))
	}
	ring, mode := setupRing(fd)
	if mode == "" {
		syscall.Close(fd)
		return fail(errors.New("не удалось настроить кольцевой буфер"))
	}
	if iface != "" {
		ifi, err := net.InterfaceByName(iface)
		if err != nil {
			syscall.Close(fd)
			if ring != nil {
				syscall.Munmap(ring)
			}
			return fail(fmt.Errorf("интерфейс %q: %w", iface, err))
		}
		if err := syscall.Bind(fd, &syscall.SockaddrLinklayer{Protocol: htons(ethPAll), Ifindex: ifi.Index}); err != nil {
			syscall.Close(fd)
			if ring != nil {
				syscall.Munmap(ring)
			}
			return fail(fmt.Errorf("bind %s: %w", iface, err))
		}
	}
	stop, done := make(chan struct{}), make(chan struct{})
	c.mu.Lock()
	c.running, c.mode, c.err, c.stopCh, c.doneCh = true, mode, "", stop, done
	c.started = time.Now().UnixMilli()
	c.mu.Unlock()

	go func() {
		defer close(done)
		if ring != nil {
			c.loopRing(fd, ring, stop)
			syscall.Munmap(ring)
		} else {
			c.loopRecv(fd, stop)
		}
		syscall.Close(fd)
		c.mu.Lock()
		c.running = false
		c.stopped = time.Now().UnixMilli()
		c.mu.Unlock()
	}()
	return nil
}

func (c *Capture) Stop() {
	c.mu.Lock()
	stop, done := c.stopCh, c.doneCh
	c.stopCh = nil
	c.mu.Unlock()
	if stop == nil {
		return
	}
	close(stop)
	<-done
}

// Clear сбрасывает всё накопленное: потоки, пакеты, историю, счётчики.
func (c *Capture) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ring = make([]Pkt, ringPkts)
	c.flows = map[FlowKey]*Flow{}
	c.dpiActive = 0
	c.hist, c.cur = nil, TSample{}
	c.proto = map[string]uint64{}
	c.totPkts, c.totBytes, c.kernPkts, c.drops = 0, 0, 0, 0
}

func (c *Capture) SetIface(iface string) error {
	c.Stop()
	c.mu.Lock()
	c.iface = iface
	c.mu.Unlock()
	return c.Start()
}

// setupRing пытается включить TPACKET_V3 с BPF-обрезкой до snapLen; иначе — режим recvfrom.
func setupRing(fd int) ([]byte, string) {
	if err := syscall.AttachLsf(fd, []syscall.SockFilter{{Code: 0x06, K: snapLen}}); err == nil {
		if syscall.SetsockoptInt(fd, solPacket, packetVersion, tpacketV3) == nil {
			req := tpacketReq3{BlockSize: blockSize, BlockNr: blockNr, FrameSize: 2048, FrameNr: blockSize * blockNr / 2048, RetireBlkTov: 100}
			_, _, e := syscall.Syscall6(syscall.SYS_SETSOCKOPT, uintptr(fd), solPacket, packetRxRing, uintptr(unsafe.Pointer(&req)), unsafe.Sizeof(req), 0)
			if e == 0 {
				ring, err := syscall.Mmap(fd, 0, blockSize*blockNr, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
				if err == nil {
					return ring, "tpacket_v3"
				}
				return nil, "" // кольцо создано, но не отображено — recvfrom работать не будет
			}
		}
		syscall.DetachLsf(fd)
	}
	syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_RCVBUF, 4<<20)
	tv := syscall.Timeval{Usec: 500_000}
	syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv)
	return nil, "recvfrom"
}

type pollFd struct {
	fd      int32
	events  int16
	revents int16
}

func pollWait(fd int, ms int64) {
	pfd := pollFd{fd: int32(fd), events: 0x1 | 0x8}
	ts := syscall.NsecToTimespec(ms * 1e6)
	syscall.Syscall6(syscall.SYS_PPOLL, uintptr(unsafe.Pointer(&pfd)), 1, uintptr(unsafe.Pointer(&ts)), 0, 0, 0)
}

func (c *Capture) readStats(fd int) {
	var st [3]uint32
	l := uint32(12)
	_, _, e := syscall.Syscall6(syscall.SYS_GETSOCKOPT, uintptr(fd), solPacket, packetStatistics, uintptr(unsafe.Pointer(&st[0])), uintptr(unsafe.Pointer(&l)), 0)
	if e == 0 {
		c.mu.Lock()
		c.kernPkts += uint64(st[0])
		c.drops += uint64(st[1])
		c.mu.Unlock()
	}
}

func (c *Capture) loopRing(fd int, ring []byte, stop chan struct{}) {
	le := binary.LittleEndian
	cur := 0
	lastStats := time.Now()
	for {
		select {
		case <-stop:
			return
		default:
		}
		if time.Since(lastStats) > time.Second {
			c.readStats(fd)
			lastStats = time.Now()
		}
		base := cur * blockSize
		status := (*uint32)(unsafe.Pointer(&ring[base+8]))
		if atomic.LoadUint32(status)&tpStatusUser == 0 {
			pollWait(fd, 500)
			continue
		}
		num := int(le.Uint32(ring[base+12:]))
		p := base + int(le.Uint32(ring[base+16:]))
		end := base + blockSize
		c.mu.Lock()
		for i := 0; i < num && p+68 <= end; i++ {
			next := int(le.Uint32(ring[p:]))
			sec := int64(le.Uint32(ring[p+4:]))
			nsec := int64(le.Uint32(ring[p+8:]))
			snap := int(le.Uint32(ring[p+12:]))
			wlen := le.Uint32(ring[p+16:])
			netOff := int(le.Uint16(ring[p+26:]))
			sll := p + 48
			eth := binary.BigEndian.Uint16(ring[sll+2:])
			ifidx := int32(le.Uint32(ring[sll+4:]))
			ptype := ring[sll+10]
			ds, de := p+netOff, p+netOff+snap
			if de > end {
				de = end
			}
			if ds <= de {
				c.handleLocked(sec*1000+nsec/1e6, ifidx, ptype, eth, ring[ds:de], wlen)
			}
			if next == 0 {
				break
			}
			p += next
		}
		c.mu.Unlock()
		atomic.StoreUint32(status, 0)
		cur = (cur + 1) % blockNr
	}
}

func (c *Capture) loopRecv(fd int, stop chan struct{}) {
	buf := make([]byte, snapLen)
	lastStats := time.Now()
	for {
		select {
		case <-stop:
			return
		default:
		}
		if time.Since(lastStats) > time.Second {
			c.readStats(fd)
			lastStats = time.Now()
		}
		n, from, err := syscall.Recvfrom(fd, buf, syscall.MSG_TRUNC)
		if err != nil || n <= 0 {
			continue
		}
		sll, ok := from.(*syscall.SockaddrLinklayer)
		if !ok {
			continue
		}
		data := buf
		if n < len(buf) {
			data = buf[:n]
		}
		c.mu.Lock()
		c.handleLocked(time.Now().UnixMilli(), int32(sll.Ifindex), sll.Pkttype, htons(sll.Protocol), data, uint32(n))
		c.mu.Unlock()
	}
}

// ---------- разбор пакетов ----------

func (c *Capture) handleLocked(ts int64, ifidx int32, ptype uint8, eth uint16, data []byte, wlen uint32) {
	lo := c.loIf[ifidx]
	if lo && ptype != pktOutgoing {
		return // на loopback каждый пакет виден дважды
	}
	if (eth == 0 || eth == ethPAll) && len(data) > 0 {
		switch data[0] >> 4 {
		case 4:
			eth = 0x0800
		case 6:
			eth = 0x86DD
		}
	}
	p := Pkt{TS: ts, If: ifidx, Eth: eth, Len: wlen}
	switch {
	case lo:
		p.Dir = DirLo
	case ptype == pktOutgoing:
		p.Dir = DirOut
	default:
		p.Dir = DirIn
	}
	parseL3(&p, data)
	if int(p.PayEnd) > len(data) || p.PayEnd == 0 {
		p.PayEnd = uint16(len(data))
	}

	c.seq++
	p.Seq = c.seq
	slot := int(c.seq % ringPkts)
	p.RawN = uint16(copy(c.raw[slot*rawCap:(slot+1)*rawCap], data))
	c.ring[slot] = p
	c.totPkts++
	c.totBytes += uint64(wlen)
	switch p.Dir {
	case DirIn:
		c.cur.In += uint64(wlen)
		c.cur.PIn++
	case DirOut:
		c.cur.Out += uint64(wlen)
		c.cur.POut++
	default:
		c.cur.Lo += uint64(wlen)
	}
	c.proto[protoName(p.Proto, p.Eth)] += uint64(wlen)
	if p.Src.IsValid() {
		c.updateFlowLocked(&p, data)
	}
}

func parseL3(p *Pkt, d []byte) {
	be := binary.BigEndian
	switch p.Eth {
	case 0x0800:
		if len(d) < 20 {
			return
		}
		ihl := int(d[0]&0x0f) * 4
		p.Proto = d[9]
		p.Src = netip.AddrFrom4([4]byte(d[12:16]))
		p.Dst = netip.AddrFrom4([4]byte(d[16:20]))
		if tl := int(be.Uint16(d[2:4])); tl >= 20 && tl < 65536 {
			p.PayEnd = uint16(min(tl, len(d)))
		}
		if be.Uint16(d[6:8])&0x1fff != 0 || ihl < 20 || ihl > len(d) {
			return // фрагмент без L4-заголовка
		}
		parseL4(p, d[ihl:], ihl)
	case 0x86DD:
		if len(d) < 40 {
			return
		}
		p.Src = netip.AddrFrom16([16]byte(d[8:24]))
		p.Dst = netip.AddrFrom16([16]byte(d[24:40]))
		if pl := int(be.Uint16(d[4:6])); pl > 0 {
			p.PayEnd = uint16(min(40+pl, len(d)))
		}
		nh, off := d[6], 40
		for i := 0; i < 8; i++ {
			switch nh {
			case 0, 43, 60:
				if off+2 > len(d) {
					p.Proto = nh
					return
				}
				nh, off = d[off], off+(int(d[off+1])+1)*8
				continue
			case 44:
				if off+8 > len(d) {
					p.Proto = nh
					return
				}
				frag := be.Uint16(d[off+2:]) & 0xfff8
				nh, off = d[off], off+8
				if frag != 0 {
					p.Proto = nh
					return
				}
				continue
			}
			break
		}
		p.Proto = nh
		if off <= len(d) {
			parseL4(p, d[off:], off)
		}
	}
}

func parseL4(p *Pkt, d []byte, base int) {
	be := binary.BigEndian
	switch p.Proto {
	case 6:
		if len(d) >= 14 {
			p.SP, p.DP, p.Flags = be.Uint16(d), be.Uint16(d[2:]), d[13]
			p.TSeq = be.Uint32(d[4:])
			if doff := int(d[12]>>4) * 4; doff >= 20 && base+doff <= 65535 {
				p.PayOff = uint16(base + doff)
			}
		} else if len(d) >= 4 {
			p.SP, p.DP = be.Uint16(d), be.Uint16(d[2:])
		}
	case 17, 132, 136:
		if len(d) >= 4 {
			p.SP, p.DP = be.Uint16(d), be.Uint16(d[2:])
		}
		if p.Proto == 17 {
			p.PayOff = uint16(base + 8)
		}
	case 1, 58:
		if len(d) >= 2 {
			p.Flags = d[0] // тип ICMP
			p.SP = uint16(d[1])
		}
	}
}

func hasPorts(proto uint8) bool { return proto == 6 || proto == 17 || proto == 132 || proto == 136 }

func protoName(proto uint8, eth uint16) string {
	switch eth {
	case 0x0800, 0x86DD:
	case 0x0806:
		return "arp"
	case 0:
		return "other"
	default:
		return fmt.Sprintf("eth/%04x", eth)
	}
	switch proto {
	case 1:
		return "icmp"
	case 2:
		return "igmp"
	case 6:
		return "tcp"
	case 17:
		return "udp"
	case 41:
		return "ipv6-in-ip"
	case 47:
		return "gre"
	case 50:
		return "esp"
	case 58:
		return "icmp6"
	case 132:
		return "sctp"
	}
	return fmt.Sprintf("ip/%d", proto)
}

// localIsSrc решает, какая сторона пакета «наша».
func localIsSrc(dir, proto uint8, sp, dp uint16, listen map[uint32]bool) bool {
	switch dir {
	case DirOut:
		return true
	case DirIn:
		return false
	}
	ls, ld := listen[portKey(proto, sp)], listen[portKey(proto, dp)]
	if ls && !ld {
		return true
	}
	if ld {
		return false
	}
	return sp <= dp
}

func (c *Capture) updateFlowLocked(p *Pkt, data []byte) {
	sp, dp := p.SP, p.DP
	if !hasPorts(p.Proto) {
		sp, dp = 0, 0
	}
	var k FlowKey
	inbound := false
	if localIsSrc(p.Dir, p.Proto, sp, dp, c.listen) {
		k = FlowKey{p.Proto, p.Src, p.Dst, sp, dp}
	} else {
		k = FlowKey{p.Proto, p.Dst, p.Src, dp, sp}
		inbound = true
	}
	f := c.flows[k]
	created := f == nil
	if f == nil {
		if len(c.flows) >= maxFlows {
			c.evictLocked()
		}
		f = &Flow{If: p.If, First: p.TS}
		switch {
		case p.Dir == DirLo:
			f.Dir = DirLo
		case c.listen[portKey(p.Proto, k.LP)] && hasPorts(p.Proto):
			f.Dir = DirIn
		case hasPorts(p.Proto):
			f.Dir = DirOut
		default:
			f.Dir = p.Dir
		}
		c.flows[k] = f
	}
	f.Last = p.TS
	if inbound {
		f.BIn += uint64(p.Len)
		f.PIn++
	} else {
		f.BOut += uint64(p.Len)
		f.POut++
	}
	if p.Proto == 6 {
		f.Flags |= p.Flags
	}
	if created && (p.Proto == 6 || p.Proto == 17) && c.dpiActive < dpiMaxFlows {
		f.dpi = newDPI()
		f.App = &AppInfo{}
		c.dpiActive++
		// кто клиент: по SYN, иначе — тот, кто подключился к слушающему порту
		switch {
		case p.Proto == 6 && p.Flags&0x12 == 0x02:
			f.cliRemote = inbound
		case p.Proto == 6 && p.Flags&0x12 == 0x12:
			f.cliRemote = !inbound
		default:
			f.cliRemote = f.Dir != DirOut
		}
	}
	if f.dpi != nil {
		var payload []byte
		if p.PayOff > 0 && int(p.PayOff) <= int(p.PayEnd) && int(p.PayEnd) <= len(data) {
			payload = data[p.PayOff:p.PayEnd]
		}
		if f.dpi.feed(f.App, p.Proto, p.SP, p.DP, p.TSeq, payload, inbound == f.cliRemote) {
			c.endDPI(f)
		}
	}
}

func (c *Capture) endDPI(f *Flow) {
	if f.dpi != nil {
		f.dpi = nil
		c.dpiActive--
	}
	if f.App != nil && f.App.L7 == "" {
		f.App = nil
	}
}

func (c *Capture) evictLocked() {
	type kv struct {
		k    FlowKey
		last int64
	}
	all := make([]kv, 0, len(c.flows))
	for k, f := range c.flows {
		all = append(all, kv{k, f.Last})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].last < all[j].last })
	for _, e := range all[:len(all)/4] {
		c.endDPI(c.flows[e.k])
		delete(c.flows, e.k)
	}
}

// Ticker раз в секунду считает скорости потоков, пишет историю и чистит старые потоки.
func (c *Capture) Ticker() {
	n := 0
	for range time.Tick(time.Second) {
		n++
		if n%10 == 0 {
			c.refreshIfaces()
		}
		snap := c.socks.Get(5 * time.Second)
		now := time.Now().UnixMilli()
		c.mu.Lock()
		c.listen = snap.ListenKeys
		c.cur.T = now
		if c.running { // при выключенном захвате график замирает
			c.hist = append(c.hist, c.cur)
		}
		if len(c.hist) > trafficLen {
			c.hist = c.hist[len(c.hist)-trafficLen:]
		}
		c.cur = TSample{}
		for k, f := range c.flows {
			f.RIn, f.ROut = float64(f.BIn-f.pBIn), float64(f.BOut-f.pBOut)
			f.pBIn, f.pBOut = f.BIn, f.BOut
			if f.dpi != nil && now-f.First > 15000 {
				c.endDPI(f)
			}
			if now-f.Last > flowIdleMs {
				c.endDPI(f)
				delete(c.flows, k)
			}
		}
		c.mu.Unlock()
	}
}

// ---------- запросы ----------

var dirNames = [...]string{"in", "out", "lo"}

func tcpFlagStr(f uint8) string {
	const names = "FSRPAUEC"
	b := make([]byte, 0, 8)
	for i := 0; i < 8; i++ {
		if f&(1<<i) != 0 {
			b = append(b, names[i])
		}
	}
	return string(b)
}

type CapStatus struct {
	Running bool              `json:"running"`
	Stopped int64             `json:"stopped"`
	Mode    string            `json:"mode"`
	Err     string            `json:"err"`
	Iface   string            `json:"iface"`
	Started int64             `json:"started"`
	Pkts    uint64            `json:"pkts"`
	Bytes   uint64            `json:"bytes"`
	Kern    uint64            `json:"kernPkts"`
	Drops   uint64            `json:"drops"`
	Flows   int               `json:"flows"`
	Hist    []TSample         `json:"hist"`
	Proto   map[string]uint64 `json:"proto"`
	LastSeq uint64            `json:"lastSeq"`
}

func (c *Capture) Status(withHist bool) CapStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := CapStatus{Running: c.running, Stopped: c.stopped, Mode: c.mode, Err: c.err, Iface: c.iface, Started: c.started,
		Pkts: c.totPkts, Bytes: c.totBytes, Kern: c.kernPkts, Drops: c.drops, Flows: len(c.flows), LastSeq: c.seq}
	if withHist {
		s.Hist = append([]TSample(nil), c.hist...)
		s.Proto = make(map[string]uint64, len(c.proto))
		for k, v := range c.proto {
			s.Proto[k] = v
		}
	}
	return s
}

type FlowOut struct {
	Key    string  `json:"key"`
	Domain string  `json:"domain,omitempty"`
	L7     string  `json:"l7,omitempty"`
	Proto  string  `json:"proto"`
	L      string  `json:"l"`
	LP     uint16  `json:"lp"`
	R      string  `json:"r"`
	RP     uint16  `json:"rp"`
	RName  string  `json:"rname,omitempty"`
	If     string  `json:"if"`
	Dir    string  `json:"dir"`
	Proc   string  `json:"proc"`
	PID    int     `json:"pid"`
	BIn    uint64  `json:"bin"`
	BOut   uint64  `json:"bout"`
	PIn    uint64  `json:"pin"`
	POut   uint64  `json:"pout"`
	RIn    float64 `json:"rin"`
	ROut   float64 `json:"rout"`
	First  int64   `json:"first"`
	Last   int64   `json:"last"`
	Flags  string  `json:"flags,omitempty"`
}

type TopItem struct {
	Key   string  `json:"key"`
	Bytes uint64  `json:"bytes"`
	Rate  float64 `json:"rate"`
	N     int     `json:"n"`
	Extra string  `json:"extra,omitempty"`
}

type FlowsResp struct {
	Flows   []FlowOut            `json:"flows"`
	Total   int                  `json:"total"`
	Matched int                  `json:"matched"`
	SumIn   uint64               `json:"sumIn"`
	SumOut  uint64               `json:"sumOut"`
	RateIn  float64              `json:"rateIn"`
	RateOut float64              `json:"rateOut"`
	Top     map[string][]TopItem `json:"top"`
}

func (c *Capture) Flows(m Matcher, sortBy string, limit int, rd *RDNS) FlowsResp {
	snap := c.socks.Get(3 * time.Second)
	type item struct {
		k       FlowKey
		f       Flow
		r       Rec
		dom, l7 string
	}
	c.mu.Lock()
	total := len(c.flows)
	items := make([]item, 0, len(c.flows))
	for k, f := range c.flows {
		if f.Dir != DirLo && hasPorts(k.Proto) {
			if snap.ListenKeys[portKey(k.Proto, k.LP)] {
				f.Dir = DirIn
			} else {
				f.Dir = DirOut
			}
		}
		r := Rec{Proto: k.Proto, Eth: 0x0800, Src: k.L, Dst: k.R, SP: k.LP, DP: k.RP, Len: f.BIn + f.BOut,
			Dir: f.Dir, If: c.ifName(f.If), Flags: f.Flags, LocalIsSrc: true}
		if k.L.Is6() {
			r.Eth = 0x86DD
		}
		if hasPorts(k.Proto) {
			if o, ok := snap.PortProc[portKey(k.Proto, k.LP)]; ok {
				r.Proc, r.PID = o.Name, o.PID
			}
		}
		var dom, l7 string
		if f.App != nil {
			dom, l7 = f.App.Domain(), f.App.Short()
			r.SNI, r.L7, r.L7Short = dom, f.App.L7, l7
		}
		if m != nil && !m(&r) {
			continue
		}
		items = append(items, item{k, *f, r, dom, l7})
	}
	c.mu.Unlock()

	resp := FlowsResp{Total: total, Matched: len(items), Top: map[string][]TopItem{}}
	agg := map[string]map[string]*TopItem{"remote": {}, "service": {}, "rport": {}, "proc": {}, "iface": {}}
	add := func(group, key string, f *Flow, extra string) {
		t := agg[group][key]
		if t == nil {
			t = &TopItem{Key: key, Extra: extra}
			agg[group][key] = t
		}
		t.Bytes += f.BIn + f.BOut
		t.Rate += f.RIn + f.ROut
		t.N++
	}
	for i := range items {
		it := &items[i]
		f := &it.f
		resp.SumIn += f.BIn
		resp.SumOut += f.BOut
		resp.RateIn += f.RIn
		resp.RateOut += f.ROut
		pn := protoName(it.k.Proto, it.r.Eth)
		if f.Dir != DirLo {
			add("remote", it.k.R.String(), f, "")
		}
		if hasPorts(it.k.Proto) {
			if f.Dir == DirOut {
				add("rport", fmt.Sprintf("%s/%d", pn, it.k.RP), f, "")
			} else {
				add("service", fmt.Sprintf("%s/%d", pn, it.k.LP), f, it.r.Proc)
			}
		}
		pr := it.r.Proc
		if pr == "" {
			pr = "?"
		}
		add("proc", pr, f, "")
		add("iface", it.r.If, f, "")
	}
	for g, mm := range agg {
		list := make([]TopItem, 0, len(mm))
		for _, t := range mm {
			list = append(list, *t)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Bytes > list[j].Bytes })
		if len(list) > 15 {
			list = list[:15]
		}
		if g == "remote" && rd != nil {
			for i := range list {
				list[i].Extra = rd.Get(list[i].Key)
			}
		}
		resp.Top[g] = list
	}

	less := func(a, b *item) bool { return a.f.BIn+a.f.BOut > b.f.BIn+b.f.BOut }
	switch sortBy {
	case "rate":
		less = func(a, b *item) bool { return a.f.RIn+a.f.ROut > b.f.RIn+b.f.ROut }
	case "last":
		less = func(a, b *item) bool { return a.f.Last > b.f.Last }
	case "first":
		less = func(a, b *item) bool { return a.f.First > b.f.First }
	case "pkts":
		less = func(a, b *item) bool { return a.f.PIn+a.f.POut > b.f.PIn+b.f.POut }
	}
	sort.Slice(items, func(i, j int) bool { return less(&items[i], &items[j]) })
	if limit <= 0 || limit > 2000 {
		limit = 300
	}
	if len(items) > limit {
		items = items[:limit]
	}
	resp.Flows = make([]FlowOut, 0, len(items))
	for _, it := range items {
		fo := FlowOut{Proto: protoName(it.k.Proto, it.r.Eth), L: it.k.L.String(), LP: it.k.LP, R: it.k.R.String(), RP: it.k.RP,
			If: it.r.If, Dir: dirNames[it.f.Dir], Proc: it.r.Proc, PID: it.r.PID,
			BIn: it.f.BIn, BOut: it.f.BOut, PIn: it.f.PIn, POut: it.f.POut, RIn: it.f.RIn, ROut: it.f.ROut,
			First: it.f.First, Last: it.f.Last}
		if it.k.Proto == 6 {
			fo.Flags = tcpFlagStr(it.f.Flags)
		}
		fo.Key, fo.Domain, fo.L7 = flowKeyStr(it.k), it.dom, it.l7
		if rd != nil && it.f.Dir != DirLo {
			fo.RName = rd.Get(fo.R)
		}
		resp.Flows = append(resp.Flows, fo)
	}
	return resp
}

type PktOut struct {
	Seq    uint64 `json:"seq"`
	TS     int64  `json:"ts"`
	If     string `json:"if"`
	Dir    string `json:"dir"`
	Proto  string `json:"proto"`
	Src    string `json:"src"`
	SP     uint16 `json:"sp"`
	Dst    string `json:"dst"`
	DP     uint16 `json:"dp"`
	Len    uint32 `json:"len"`
	Info   string `json:"info"`
	Proc   string `json:"proc"`
	Domain string `json:"domain,omitempty"`
}

func (c *Capture) Packets(m Matcher, since uint64, limit int) ([]PktOut, uint64) {
	snap := c.socks.Get(3 * time.Second)
	if limit <= 0 || limit > 1000 {
		limit = 300
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	start := since + 1
	if c.seq >= ringPkts && start < c.seq-ringPkts+1 {
		start = c.seq - ringPkts + 1
	}
	var out []PktOut
	for s := start; s <= c.seq; s++ {
		p := &c.ring[s%ringPkts]
		if p.Seq != s {
			continue
		}
		r := Rec{Proto: p.Proto, Eth: p.Eth, Src: p.Src, Dst: p.Dst, SP: p.SP, DP: p.DP, Len: uint64(p.Len), Dir: p.Dir, If: c.ifName(p.If)}
		if p.Proto == 6 {
			r.Flags = p.Flags
		}
		if hasPorts(p.Proto) {
			r.LocalIsSrc = localIsSrc(p.Dir, p.Proto, p.SP, p.DP, c.listen)
			lp := p.DP
			if r.LocalIsSrc {
				lp = p.SP
			}
			if o, ok := snap.PortProc[portKey(p.Proto, lp)]; ok {
				r.Proc, r.PID = o.Name, o.PID
			}
		} else {
			r.LocalIsSrc = p.Dir == DirOut
		}
		var app *AppInfo
		if p.Src.IsValid() {
			if f, ok := c.flows[c.keyForLocked(p)]; ok && f.App != nil {
				app = f.App
				r.SNI, r.L7, r.L7Short = app.Domain(), app.L7, app.Short()
			}
		}
		if m != nil && !m(&r) {
			continue
		}
		out = append(out, c.pktOutLocked(p, c.rawOf(p), app, snap))
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, c.seq
}

func icmpInfo(proto, typ, code uint8) string {
	if proto == 1 {
		switch typ {
		case 0:
			return "echo reply"
		case 8:
			return "echo request"
		case 3:
			return fmt.Sprintf("unreachable/%d", code)
		case 11:
			return "time exceeded"
		}
	} else {
		switch typ {
		case 128:
			return "echo request"
		case 129:
			return "echo reply"
		case 133:
			return "router solicit"
		case 134:
			return "router advert"
		case 135:
			return "neighbor solicit"
		case 136:
			return "neighbor advert"
		case 1:
			return fmt.Sprintf("unreachable/%d", code)
		}
	}
	return fmt.Sprintf("type %d code %d", typ, code)
}

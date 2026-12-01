package main

import (
	"encoding/hex"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Sock struct {
	Proto  string `json:"proto"` // tcp, tcp6, udp, udp6
	Local  string `json:"local"`
	LPort  int    `json:"lport"`
	Remote string `json:"remote"`
	RPort  int    `json:"rport"`
	State  string `json:"state"`
	Listen bool   `json:"listen"`
	Public bool   `json:"public"`
	// временный UDP-сокет на эфемерном порту (xray/sing-box держат такой на каждый UDP-поток клиента):
	// не открытый сервис, а исходящий сеанс — в «открытые наружу» не считаем
	Ephemeral bool   `json:"ephemeral,omitempty"`
	PID       int    `json:"pid"`
	Proc      string `json:"proc"`
	User      string `json:"user"`
	TxQ       uint64 `json:"txq"`
	RxQ       uint64 `json:"rxq"`
	inode     uint64
}

type PortOwner struct {
	PID  int    `json:"pid"`
	Name string `json:"name"`
}

type SockSnap struct {
	T          time.Time
	Socks      []Sock
	PortProc   map[uint32]PortOwner // ключ portKey(proto, port)
	ListenKeys map[uint32]bool
	PidListen  map[int][]string
	PidConns   map[int]int
	States     map[string]int
}

func portKey(proto uint8, port uint16) uint32 { return uint32(proto)<<16 | uint32(port) }

type SockCache struct {
	mu   sync.Mutex
	snap *SockSnap
}

func NewSockCache() *SockCache { return &SockCache{} }

// Get возвращает снимок не старше maxAge (неизменяемый — можно читать без блокировок).
func (c *SockCache) Get(maxAge time.Duration) *SockSnap {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.snap == nil || time.Since(c.snap.T) > maxAge {
		c.snap = buildSockSnap()
	}
	return c.snap
}

var tcpStates = map[string]string{
	"01": "ESTABLISHED", "02": "SYN_SENT", "03": "SYN_RECV", "04": "FIN_WAIT1", "05": "FIN_WAIT2",
	"06": "TIME_WAIT", "07": "CLOSE", "08": "CLOSE_WAIT", "09": "LAST_ACK", "0A": "LISTEN", "0B": "CLOSING", "0C": "NEW_SYN_RECV",
}

func buildSockSnap() *SockSnap {
	// inode -> pid
	inodes := map[uint64]int{}
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		fdDir := "/proc/" + e.Name() + "/fd/"
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			l, err := os.Readlink(fdDir + fd.Name())
			if err != nil || !strings.HasPrefix(l, "socket:[") {
				continue
			}
			ino := atou(strings.TrimSuffix(l[8:], "]"))
			if _, ok := inodes[ino]; !ok {
				inodes[ino] = pid
			}
		}
	}
	names := map[int]string{}
	pname := func(pid int) string {
		if n, ok := names[pid]; ok {
			return n
		}
		n := readStr("/proc/" + strconv.Itoa(pid) + "/comm")
		names[pid] = n
		return n
	}

	s := &SockSnap{
		T: time.Now(), PortProc: map[uint32]PortOwner{}, ListenKeys: map[uint32]bool{},
		PidListen: map[int][]string{}, PidConns: map[int]int{}, States: map[string]int{},
	}
	for _, proto := range []string{"tcp", "tcp6", "udp", "udp6"} {
		b, err := os.ReadFile("/proc/net/" + proto)
		if err != nil {
			continue
		}
		isTCP := proto[0] == 't'
		var pnum uint8 = 17
		if isTCP {
			pnum = 6
		}
		lines := strings.Split(string(b), "\n")
		for _, l := range lines[1:] {
			f := strings.Fields(l)
			if len(f) < 10 {
				continue
			}
			la, lp, ok1 := parseHexAddr(f[1])
			ra, rp, ok2 := parseHexAddr(f[2])
			if !ok1 || !ok2 {
				continue
			}
			sk := Sock{Proto: proto, Local: la.String(), LPort: lp, Remote: ra.String(), RPort: rp, inode: atou(f[9])}
			if tq, rq, ok := strings.Cut(f[4], ":"); ok {
				sk.TxQ, _ = strconv.ParseUint(tq, 16, 64)
				sk.RxQ, _ = strconv.ParseUint(rq, 16, 64)
			}
			sk.User = userName(uint32(atou(f[7])))
			if isTCP {
				sk.State = tcpStates[f[3]]
				sk.Listen = f[3] == "0A"
			} else if rp == 0 && ra.IsUnspecified() {
				sk.State = "UNCONN"
				sk.Listen = true
			} else {
				sk.State = "ESTABLISHED"
			}
			if sk.Listen {
				sk.Public = !la.IsLoopback()
			}
			if pid, ok := inodes[sk.inode]; ok && sk.inode != 0 {
				sk.PID = pid
				sk.Proc = pname(pid)
			}
			s.States[strings.TrimSuffix(proto, "6")+":"+sk.State]++
			key := portKey(pnum, uint16(lp))
			if sk.Listen {
				s.ListenKeys[key] = true
				if sk.PID != 0 {
					// pid 1 = systemd socket activation (например ssh.socket): реальный владелец — тот, кто держит соединения
					if o, ok := s.PortProc[key]; !ok || sk.PID != 1 || o.PID == 1 {
						s.PortProc[key] = PortOwner{sk.PID, sk.Proc}
					}
					s.PidListen[sk.PID] = appendUniq(s.PidListen[sk.PID], strings.TrimSuffix(proto, "6")+"/"+strconv.Itoa(lp))
				}
			} else if sk.PID != 0 {
				if o, ok := s.PortProc[key]; !ok || (o.PID == 1 && s.ListenKeys[key]) {
					s.PortProc[key] = PortOwner{sk.PID, sk.Proc}
				}
				s.PidConns[sk.PID]++
			}
			s.Socks = append(s.Socks, sk)
		}
	}
	markEphemeralUDP(s)
	return s
}

var ephLo, ephHi = func() (int, int) {
	f := strings.Fields(readStr("/proc/sys/net/ipv4/ip_local_port_range"))
	if len(f) == 2 {
		return atoi(f[0]), atoi(f[1])
	}
	return 32768, 60999
}()

// markEphemeralUDP: несвязанные UDP-сокеты на эфемерных портах у процесса, у которого их 4 и больше, —
// это сеансы UDP-проксирования, а не слушающие сервисы. Одиночные (WireGuard 51820, hysteria на высоком порту) остаются.
func markEphemeralUDP(s *SockSnap) {
	cnt := map[int]int{}
	isEph := func(k *Sock) bool {
		return strings.HasPrefix(k.Proto, "udp") && k.Listen && k.PID != 0 && k.LPort >= ephLo && k.LPort <= ephHi
	}
	for i := range s.Socks {
		if isEph(&s.Socks[i]) {
			cnt[s.Socks[i].PID]++
		}
	}
	for i := range s.Socks {
		k := &s.Socks[i]
		if !isEph(k) || cnt[k.PID] < 4 {
			continue
		}
		k.Listen, k.Public, k.Ephemeral, k.State = false, false, true, "UDP-сеанс"
		key := portKey(17, uint16(k.LPort))
		delete(s.ListenKeys, key)
		if o, ok := s.PortProc[key]; ok && o.PID == k.PID {
			delete(s.PortProc, key)
		}
		tag := "udp/" + strconv.Itoa(k.LPort)
		l := s.PidListen[k.PID][:0]
		for _, x := range s.PidListen[k.PID] {
			if x != tag {
				l = append(l, x)
			}
		}
		s.PidListen[k.PID] = l
		s.PidConns[k.PID]++
		s.States[strings.TrimSuffix(k.Proto, "6")+":UNCONN"]--
		s.States[strings.TrimSuffix(k.Proto, "6")+":UDP-сеанс"]++
	}
}

func appendUniq(xs []string, v string) []string {
	for _, x := range xs {
		if x == v {
			return xs
		}
	}
	return append(xs, v)
}

// parseHexAddr разбирает "0100007F:1F90" или 32-символьный IPv6 из /proc/net/*.
func parseHexAddr(s string) (netip.Addr, int, bool) {
	h, p, ok := strings.Cut(s, ":")
	if !ok {
		return netip.Addr{}, 0, false
	}
	port, err := strconv.ParseUint(p, 16, 16)
	if err != nil {
		return netip.Addr{}, 0, false
	}
	raw, err := hex.DecodeString(h)
	if err != nil {
		return netip.Addr{}, 0, false
	}
	switch len(raw) {
	case 4:
		return netip.AddrFrom4([4]byte{raw[3], raw[2], raw[1], raw[0]}), int(port), true
	case 16:
		var b [16]byte
		for w := 0; w < 4; w++ {
			for i := 0; i < 4; i++ {
				b[w*4+i] = raw[w*4+3-i]
			}
		}
		return netip.AddrFrom16(b).Unmap(), int(port), true
	}
	return netip.Addr{}, 0, false
}

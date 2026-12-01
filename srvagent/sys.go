package main

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	sampleEvery = 2 * time.Second
	histSamples = 300 // 10 минут
	clkTck      = 100
)

type cpuTimes struct{ user, nice, system, idle, iowait, irq, softirq, steal uint64 }

func (c cpuTimes) total() uint64 {
	return c.user + c.nice + c.system + c.idle + c.iowait + c.irq + c.softirq + c.steal
}

type IfStat struct {
	Name    string   `json:"name"`
	Up      bool     `json:"up"`
	MTU     int      `json:"mtu"`
	Addrs   []string `json:"addrs"`
	RxBytes uint64   `json:"rxBytes"`
	TxBytes uint64   `json:"txBytes"`
	RxErr   uint64   `json:"rxErr"`
	TxErr   uint64   `json:"txErr"`
	RxDrop  uint64   `json:"rxDrop"`
	TxDrop  uint64   `json:"txDrop"`
	RxRate  float64  `json:"rxRate"`
	TxRate  float64  `json:"txRate"`
	RxPps   float64  `json:"rxPps"`
	TxPps   float64  `json:"txPps"`
	rxPkts  uint64
	txPkts  uint64
}

type DiskIO struct {
	Name      string  `json:"name"`
	ReadRate  float64 `json:"readRate"`
	WriteRate float64 `json:"writeRate"`
	Util      float64 `json:"util"`
	rd, wr    uint64
	ioMs      uint64
}

type FSUsage struct {
	Mount  string  `json:"mount"`
	Dev    string  `json:"dev"`
	Type   string  `json:"type"`
	Total  uint64  `json:"total"`
	Used   uint64  `json:"used"`
	Avail  uint64  `json:"avail"`
	Inodes float64 `json:"inodesPct"`
}

type Sample struct {
	T    int64   `json:"t"`
	CPU  float64 `json:"cpu"`
	Mem  float64 `json:"mem"`
	Rx   float64 `json:"rx"`
	Tx   float64 `json:"tx"`
	DR   float64 `json:"dr"`
	DW   float64 `json:"dw"`
	Load float64 `json:"load"`
}

type SysSnap struct {
	Hostname  string     `json:"hostname"`
	Kernel    string     `json:"kernel"`
	OS        string     `json:"os"`
	Version   string     `json:"version"`
	Now       int64      `json:"now"`
	Uptime    float64    `json:"uptime"`
	NumCPU    int        `json:"numCpu"`
	Load      [3]float64 `json:"load"`
	CPU       float64    `json:"cpu"`
	CPUs      []float64  `json:"cpus"`
	IOWait    float64    `json:"iowait"`
	Steal     float64    `json:"steal"`
	MemTotal  uint64     `json:"memTotal"`
	MemAvail  uint64     `json:"memAvail"`
	Buffers   uint64     `json:"buffers"`
	Cached    uint64     `json:"cached"`
	SwapTotal uint64     `json:"swapTotal"`
	SwapUsed  uint64     `json:"swapUsed"`
	Ifaces    []IfStat   `json:"ifaces"`
	Disks     []DiskIO   `json:"disks"`
	FS        []FSUsage  `json:"fs"`
	Procs     int        `json:"procs"`
	Threads   int        `json:"threads"`
	Running   int        `json:"running"`
	History   []Sample   `json:"history"`
}

type Proc struct {
	PID     int     `json:"pid"`
	PPID    int     `json:"ppid"`
	Name    string  `json:"name"`
	Cmd     string  `json:"cmd"`
	User    string  `json:"user"`
	State   string  `json:"state"`
	CPU     float64 `json:"cpu"`
	Mem     float64 `json:"mem"`
	RSS     uint64  `json:"rss"`
	VSZ     uint64  `json:"vsz"`
	Threads int     `json:"threads"`
	Nice    int     `json:"nice"`
	Start   int64   `json:"start"`
	Unit    string  `json:"unit"`
	Kthread bool    `json:"kthread"`
}

type procPrev struct{ ticks, start uint64 }
type cmdEntry struct {
	start      uint64
	cmd, unit  string
	lastSeenAt int64
}

type SysMon struct {
	mu    sync.RWMutex
	snap  SysSnap
	procs []Proc
	hist  []Sample

	prevT    time.Time
	prevCPU  []cpuTimes
	prevNet  map[string]IfStat
	prevDisk map[string]DiskIO
	prevProc map[int]procPrev
	cmdCache map[int]cmdEntry
	btime    int64
	pageSize uint64
}

func NewSysMon() *SysMon {
	return &SysMon{
		prevNet:  map[string]IfStat{},
		prevDisk: map[string]DiskIO{},
		prevProc: map[int]procPrev{},
		cmdCache: map[int]cmdEntry{},
		pageSize: uint64(os.Getpagesize()),
	}
}

func (s *SysMon) Run() {
	s.sample()
	for range time.Tick(sampleEvery) {
		s.sample()
	}
}

func (s *SysMon) Snapshot() SysSnap {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := s.snap
	out.History = append([]Sample(nil), s.hist...)
	return out
}

func (s *SysMon) Procs() []Proc {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.procs
}

func readStr(p string) string {
	b, _ := os.ReadFile(p)
	return strings.TrimSpace(string(b))
}

func atou(s string) uint64 { v, _ := strconv.ParseUint(s, 10, 64); return v }
func atoi(s string) int    { v, _ := strconv.Atoi(s); return v }

func (s *SysMon) sample() {
	now := time.Now()
	dt := now.Sub(s.prevT).Seconds()
	first := s.prevT.IsZero()
	if first || dt <= 0 {
		dt = 1
	}

	var snap SysSnap
	snap.Version = version
	snap.Now = now.UnixMilli()
	snap.Hostname, _ = os.Hostname()
	snap.Kernel = readStr("/proc/sys/kernel/osrelease")
	snap.OS = osName()

	// CPU
	cpus, btime := readCPU()
	if btime > 0 {
		s.btime = btime
	}
	snap.NumCPU = len(cpus) - 1
	if snap.NumCPU < 1 {
		snap.NumCPU = 1
	}
	var dTotal uint64
	if len(s.prevCPU) == len(cpus) && len(cpus) > 0 {
		for i, c := range cpus {
			p := s.prevCPU[i]
			dt := float64(c.total() - p.total())
			if dt <= 0 {
				continue
			}
			busy := dt - float64(c.idle-p.idle) - float64(c.iowait-p.iowait)
			pct := busy / dt * 100
			if i == 0 {
				snap.CPU = pct
				snap.IOWait = float64(c.iowait-p.iowait) / dt * 100
				snap.Steal = float64(c.steal-p.steal) / dt * 100
				dTotal = c.total() - p.total()
			} else {
				snap.CPUs = append(snap.CPUs, pct)
			}
		}
	}
	s.prevCPU = cpus

	// Память
	mi := readKV("/proc/meminfo")
	snap.MemTotal = mi["MemTotal"] * 1024
	snap.MemAvail = mi["MemAvailable"] * 1024
	snap.Buffers = mi["Buffers"] * 1024
	snap.Cached = (mi["Cached"] + mi["SReclaimable"]) * 1024
	snap.SwapTotal = mi["SwapTotal"] * 1024
	snap.SwapUsed = (mi["SwapTotal"] - mi["SwapFree"]) * 1024

	if f := strings.Fields(readStr("/proc/loadavg")); len(f) >= 3 {
		for i := 0; i < 3; i++ {
			snap.Load[i], _ = strconv.ParseFloat(f[i], 64)
		}
	}
	if f := strings.Fields(readStr("/proc/uptime")); len(f) > 0 {
		snap.Uptime, _ = strconv.ParseFloat(f[0], 64)
	}

	// Сеть
	var rxSum, txSum float64
	var dRx, dTx uint64 // байты на внешних интерфейсах с прошлого замера — для учёта трафика по дням
	netNow := readNetDev()
	ifs, _ := net.Interfaces()
	ifInfo := map[string]net.Interface{}
	for _, i := range ifs {
		ifInfo[i.Name] = i
	}
	for _, st := range netNow {
		if p, ok := s.prevNet[st.Name]; ok && !first {
			st.RxRate = float64(st.RxBytes-p.RxBytes) / dt
			st.TxRate = float64(st.TxBytes-p.TxBytes) / dt
			st.RxPps = float64(st.rxPkts-p.rxPkts) / dt
			st.TxPps = float64(st.txPkts-p.txPkts) / dt
			if st.RxBytes < p.RxBytes || st.TxBytes < p.TxBytes {
				st.RxRate, st.TxRate = 0, 0
			} else if countedIf(st.Name) {
				dRx += st.RxBytes - p.RxBytes
				dTx += st.TxBytes - p.TxBytes
			}
		}
		if ii, ok := ifInfo[st.Name]; ok {
			st.Up = ii.Flags&net.FlagUp != 0
			st.MTU = ii.MTU
			addrs, _ := ii.Addrs()
			for _, a := range addrs {
				st.Addrs = append(st.Addrs, a.String())
			}
			if ii.Flags&net.FlagLoopback == 0 {
				rxSum += st.RxRate
				txSum += st.TxRate
			}
		}
		s.prevNet[st.Name] = st
		snap.Ifaces = append(snap.Ifaces, st)
	}
	sort.Slice(snap.Ifaces, func(i, j int) bool {
		return snap.Ifaces[i].RxBytes+snap.Ifaces[i].TxBytes > snap.Ifaces[j].RxBytes+snap.Ifaces[j].TxBytes
	})

	// Диски
	var drSum, dwSum float64
	for _, d := range readDiskstats() {
		if p, ok := s.prevDisk[d.Name]; ok && !first {
			d.ReadRate = float64(d.rd-p.rd) * 512 / dt
			d.WriteRate = float64(d.wr-p.wr) * 512 / dt
			d.Util = float64(d.ioMs-p.ioMs) / (dt * 1000) * 100
			if d.Util > 100 {
				d.Util = 100
			}
		}
		s.prevDisk[d.Name] = d
		drSum += d.ReadRate
		dwSum += d.WriteRate
		snap.Disks = append(snap.Disks, d)
	}
	snap.FS = readFS()

	// Процессы
	procs := s.readProcs(dTotal, snap.NumCPU, snap.MemTotal)
	snap.Procs = len(procs)
	for _, p := range procs {
		snap.Threads += p.Threads
		if p.State == "R" {
			snap.Running++
		}
	}

	memPct := 0.0
	if snap.MemTotal > 0 {
		memPct = float64(snap.MemTotal-snap.MemAvail) / float64(snap.MemTotal) * 100
	}
	smp := Sample{T: snap.Now, CPU: snap.CPU, Mem: memPct, Rx: rxSum, Tx: txSum, DR: drSum, DW: dwSum, Load: snap.Load[0]}

	s.mu.Lock()
	s.snap = snap
	s.procs = procs
	if !first {
		s.hist = append(s.hist, smp)
		if len(s.hist) > histSamples {
			s.hist = s.hist[len(s.hist)-histSamples:]
		}
	}
	s.mu.Unlock()
	s.prevT = now
	if !first {
		hist.addSample(smp, dRx, dTx)
	}
}

func osName() string {
	b, _ := os.ReadFile("/etc/os-release")
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "PRETTY_NAME=") {
			return strings.Trim(l[12:], `"`)
		}
	}
	return "Linux"
}

func readCPU() ([]cpuTimes, int64) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return nil, 0
	}
	defer f.Close()
	var out []cpuTimes
	var btime int64
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		l := sc.Text()
		if strings.HasPrefix(l, "cpu") {
			f := strings.Fields(l)
			if len(f) < 9 {
				continue
			}
			out = append(out, cpuTimes{atou(f[1]), atou(f[2]), atou(f[3]), atou(f[4]), atou(f[5]), atou(f[6]), atou(f[7]), atou(f[8])})
		} else if strings.HasPrefix(l, "btime ") {
			btime = int64(atou(strings.TrimSpace(l[6:])))
		}
	}
	return out, btime
}

func readKV(p string) map[string]uint64 {
	m := map[string]uint64{}
	b, _ := os.ReadFile(p)
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) > 0 {
			m[k] = atou(f[0])
		}
	}
	return m
}

func readNetDev() []IfStat {
	b, _ := os.ReadFile("/proc/net/dev")
	var out []IfStat
	for _, l := range strings.Split(string(b), "\n") {
		name, rest, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 16 {
			continue
		}
		out = append(out, IfStat{
			Name: strings.TrimSpace(name), RxBytes: atou(f[0]), rxPkts: atou(f[1]), RxErr: atou(f[2]), RxDrop: atou(f[3]),
			TxBytes: atou(f[8]), txPkts: atou(f[9]), TxErr: atou(f[10]), TxDrop: atou(f[11]),
		})
	}
	return out
}

func readDiskstats() []DiskIO {
	b, _ := os.ReadFile("/proc/diskstats")
	var out []DiskIO
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 14 {
			continue
		}
		name := f[2]
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") {
			continue
		}
		if _, err := os.Stat("/sys/block/" + name); err != nil {
			continue // раздел, не целый диск
		}
		out = append(out, DiskIO{Name: name, rd: atou(f[5]), wr: atou(f[9]), ioMs: atou(f[12])})
	}
	return out
}

var realFS = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true, "vfat": true, "exfat": true, "f2fs": true, "ntfs": true, "ntfs3": true, "fuseblk": true, "reiserfs": true, "jfs": true}

func readFS() []FSUsage {
	b, _ := os.ReadFile("/proc/mounts")
	seen := map[string]bool{}
	var out []FSUsage
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 3 || !realFS[f[2]] || seen[f[0]] {
			continue
		}
		mnt := strings.ReplaceAll(f[1], `\040`, " ")
		var st syscall.Statfs_t
		if syscall.Statfs(mnt, &st) != nil {
			continue
		}
		seen[f[0]] = true
		bs := uint64(st.Bsize)
		u := FSUsage{Mount: mnt, Dev: f[0], Type: f[2], Total: st.Blocks * bs, Avail: st.Bavail * bs, Used: (st.Blocks - st.Bfree) * bs}
		if st.Files > 0 {
			u.Inodes = float64(st.Files-st.Ffree) / float64(st.Files) * 100
		}
		out = append(out, u)
	}
	return out
}

func (s *SysMon) readProcs(dTotal uint64, ncpu int, memTotal uint64) []Proc {
	ents, _ := os.ReadDir("/proc")
	newPrev := make(map[int]procPrev, len(s.prevProc))
	out := make([]Proc, 0, len(ents))
	nowS := time.Now().Unix()
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := "/proc/" + e.Name()
		b, err := os.ReadFile(dir + "/stat")
		if err != nil {
			continue
		}
		st := string(b)
		i, j := strings.IndexByte(st, '('), strings.LastIndexByte(st, ')')
		if i < 0 || j < i || j+2 > len(st) {
			continue
		}
		f := strings.Fields(st[j+2:])
		if len(f) < 22 {
			continue
		}
		p := Proc{PID: pid, Name: st[i+1 : j], State: f[0], PPID: atoi(f[1]), Nice: atoi(f[16]), Threads: atoi(f[17])}
		ticks := atou(f[11]) + atou(f[12])
		start := atou(f[19])
		p.VSZ = atou(f[20])
		p.RSS = atou(f[21]) * s.pageSize
		p.Start = s.btime + int64(start/clkTck)
		p.Kthread = pid == 2 || p.PPID == 2
		if memTotal > 0 {
			p.Mem = float64(p.RSS) / float64(memTotal) * 100
		}
		if pv, ok := s.prevProc[pid]; ok && pv.start == start && dTotal > 0 && ticks >= pv.ticks {
			p.CPU = float64(ticks-pv.ticks) / float64(dTotal) * 100 * float64(ncpu)
		}
		newPrev[pid] = procPrev{ticks, start}

		var sst syscall.Stat_t
		if syscall.Stat(dir, &sst) == nil {
			p.User = userName(sst.Uid)
		}
		ce, ok := s.cmdCache[pid]
		if !ok || ce.start != start {
			ce = cmdEntry{start: start}
			if !p.Kthread {
				cb, _ := os.ReadFile(dir + "/cmdline")
				ce.cmd = strings.TrimSpace(strings.ReplaceAll(string(cb), "\x00", " "))
				ce.unit = unitFromCgroup(readStr(dir + "/cgroup"))
			}
		}
		ce.lastSeenAt = nowS
		s.cmdCache[pid] = ce
		p.Cmd, p.Unit = ce.cmd, ce.unit
		if p.Cmd == "" {
			p.Cmd = "[" + p.Name + "]"
		}
		out = append(out, p)
	}
	s.prevProc = newPrev
	for pid, ce := range s.cmdCache {
		if ce.lastSeenAt < nowS-30 {
			delete(s.cmdCache, pid)
		}
	}
	return out
}

func unitFromCgroup(cg string) string {
	for _, l := range strings.Split(cg, "\n") {
		parts := strings.SplitN(l, ":", 3)
		if len(parts) != 3 {
			continue
		}
		path := parts[2]
		// docker: /system.slice/docker-<id>.scope
		for path != "/" && path != "." && path != "" {
			b := filepath.Base(path)
			if strings.HasSuffix(b, ".service") || (strings.HasSuffix(b, ".scope") && !strings.HasPrefix(b, "init.scope")) {
				return b
			}
			path = filepath.Dir(path)
		}
	}
	return ""
}

// --- пользователи ---

var (
	usersMu sync.Mutex
	users   map[uint32]string
	usersT  time.Time
)

func userName(uid uint32) string {
	usersMu.Lock()
	defer usersMu.Unlock()
	if users == nil || time.Since(usersT) > time.Minute {
		users = map[uint32]string{}
		usersT = time.Now()
		b, _ := os.ReadFile("/etc/passwd")
		for _, l := range strings.Split(string(b), "\n") {
			f := strings.Split(l, ":")
			if len(f) > 2 {
				users[uint32(atou(f[2]))] = f[0]
			}
		}
	}
	if n, ok := users[uid]; ok {
		return n
	}
	return strconv.Itoa(int(uid))
}

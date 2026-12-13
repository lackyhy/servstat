package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

func portFree(p int) bool {
	l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// ---------- сводка с агента ----------

type agentOverview struct {
	Sys struct {
		Hostname, OS, Kernel, Version string
		Uptime                        float64
		NumCPU                        int
		Load                          [3]float64
		CPU                           float64
		MemTotal, MemAvail            uint64
		SwapTotal, SwapUsed           uint64
		History                       []struct {
			T                int64
			CPU, Mem, Rx, Tx float64
			DR, DW           float64
		}
		FS []struct {
			Mount       string
			Total, Used uint64
		}
		Ifaces []struct {
			Name  string
			Up    bool
			Addrs []string
		}
	}
	Public  []json.RawMessage
	Capture struct {
		Running bool
		Err     string
		Drops   uint64
	}
	SSHPort int
	TopCpu  []TopProc
	Usage   []DayUsage
	Certs   struct {
		Warn    int
		MinDays *int
		MinName string
		N       int
	}
	Xray struct {
		Found         bool
		Online, Users int
		Panel         string
	}
	Domains []SrvDomain
	API     int
	Caps    []string
	Suspect []Suspect
}

// Suspect — подозрительный процесс на сервере (майнер, запуск из /tmp, удалённый файл…)
type Suspect struct {
	PID  int     `json:"pid"`
	Name string  `json:"name"`
	Exe  string  `json:"exe,omitempty"`
	Why  string  `json:"why"`
	CPU  float64 `json:"cpu,omitempty"`
	User string  `json:"user,omitempty"`
}

type SrvDomain struct {
	Name string `json:"name"`
	Here bool   `json:"here"`
	CDN  bool   `json:"cdn,omitempty"`
	Err  string `json:"err,omitempty"`
}

type TopProc struct {
	PID  int     `json:"pid"`
	Name string  `json:"name"`
	CPU  float64 `json:"cpu"`
	RSS  uint64  `json:"rss"`
}

type Summary struct {
	Hostname  string      `json:"hostname"`
	OS        string      `json:"os"`
	Kernel    string      `json:"kernel"`
	Version   string      `json:"version"`
	Uptime    float64     `json:"uptime"`
	NumCPU    int         `json:"numCpu"`
	Load      [3]float64  `json:"load"`
	CPU       float64     `json:"cpu"`
	Mem       float64     `json:"mem"`
	MemTotal  uint64      `json:"memTotal"`
	Rx        float64     `json:"rx"`
	Tx        float64     `json:"tx"`
	DiskMax   float64     `json:"diskMax"`
	DiskMount string      `json:"diskMount"`
	Public    int         `json:"public"`
	Capture   bool        `json:"capture"`
	CapErr    string      `json:"capErr,omitempty"`
	SparkCPU  []float64   `json:"sparkCpu"`
	SparkRx   []float64   `json:"sparkRx"`
	SparkTx   []float64   `json:"sparkTx"`
	Top       []TopProc   `json:"top"`
	IPs       []SrvIP     `json:"ips"`
	Usage     []DayUsage  `json:"-"`
	CertWarn  int         `json:"certWarn,omitempty"`
	CertDays  *int        `json:"certDays,omitempty"` // сколько дней у ближайшего к истечению рабочего сертификата
	CertName  string      `json:"certName,omitempty"`
	XrayOn    *int        `json:"xrayOnline,omitempty"`
	XrayUsers int         `json:"xrayUsers,omitempty"`
	Domains   []SrvDomain `json:"domains,omitempty"`
	API       int         `json:"api,omitempty"`
	Caps      []string    `json:"caps,omitempty"`
	Suspect   []Suspect   `json:"suspect,omitempty"`
}

// SrvIP — адрес сервера с его интерфейсов (без lo, docker, мостов и link-local).
type SrvIP struct {
	IP     string `json:"ip"`
	Iface  string `json:"iface"`
	Public bool   `json:"public"`
	V6     bool   `json:"v6,omitempty"`
}

var virtIfPrefixes = []string{"lo", "docker", "br-", "veth", "virbr", "cni", "flannel", "cali", "vxlan", "kube", "lxc", "lxd", "podman", "cilium", "weave", "dummy"}

var cgnatNet = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

func serverIPs(o *agentOverview) []SrvIP {
	var pub4, pub6, priv []SrvIP
	seen := map[string]bool{}
	for _, it := range o.Sys.Ifaces {
		virt := false
		for _, p := range virtIfPrefixes {
			if strings.HasPrefix(it.Name, p) {
				virt = true
				break
			}
		}
		if virt {
			continue
		}
		for _, a := range it.Addrs {
			ip, _, err := net.ParseCIDR(a)
			if err != nil {
				ip = net.ParseIP(a)
			}
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || seen[ip.String()] {
				continue
			}
			seen[ip.String()] = true
			x := SrvIP{IP: ip.String(), Iface: it.Name, V6: ip.To4() == nil}
			x.Public = !ip.IsPrivate() && !cgnatNet.Contains(ip) && !fakeIPNet.Contains(ip)
			switch {
			case x.Public && !x.V6:
				pub4 = append(pub4, x)
			case x.Public:
				pub6 = append(pub6, x)
			default:
				priv = append(priv, x)
			}
		}
	}
	return append(append(pub4, pub6...), priv...)
}

func summarize(o *agentOverview) *Summary {
	s := &Summary{Hostname: o.Sys.Hostname, OS: o.Sys.OS, Kernel: o.Sys.Kernel, Version: o.Sys.Version, Uptime: o.Sys.Uptime,
		NumCPU: o.Sys.NumCPU, Load: o.Sys.Load, CPU: o.Sys.CPU, MemTotal: o.Sys.MemTotal, Public: len(o.Public),
		Capture: o.Capture.Running, CapErr: o.Capture.Err}
	if o.Sys.MemTotal > 0 {
		s.Mem = float64(o.Sys.MemTotal-o.Sys.MemAvail) / float64(o.Sys.MemTotal) * 100
	}
	h := o.Sys.History
	if n := len(h); n > 0 {
		s.Rx, s.Tx = h[n-1].Rx, h[n-1].Tx
	}
	if len(h) > 90 {
		h = h[len(h)-90:]
	}
	for _, x := range h {
		s.SparkCPU = append(s.SparkCPU, round1(x.CPU))
		s.SparkRx = append(s.SparkRx, round1(x.Rx))
		s.SparkTx = append(s.SparkTx, round1(x.Tx))
	}
	for _, f := range o.Sys.FS {
		if f.Total > 0 {
			if p := float64(f.Used) / float64(f.Total) * 100; p > s.DiskMax {
				s.DiskMax, s.DiskMount = p, f.Mount
			}
		}
	}
	s.IPs = serverIPs(o)
	s.Usage = o.Usage
	s.Domains = o.Domains
	s.API, s.Caps, s.Suspect = o.API, o.Caps, o.Suspect
	s.CertWarn, s.CertDays, s.CertName = o.Certs.Warn, o.Certs.MinDays, o.Certs.MinName
	if o.Xray.Found {
		on := o.Xray.Online
		s.XrayOn, s.XrayUsers = &on, o.Xray.Users
	}
	s.Top = o.TopCpu
	if len(s.Top) > 5 {
		s.Top = s.Top[:5]
	}
	return s
}

func round1(f float64) float64 { return float64(int64(f*10+0.5)) / 10 }

// ---------- узел (сервер + туннель + опрос) ----------

type Node struct {
	m  *Manager
	id string

	mu         sync.Mutex
	cmd        *exec.Cmd
	tunnelUp   time.Time
	tunnelErr  string
	lastStart  time.Time
	fails      int
	sum        *Summary
	pollErr    string
	lastOK     time.Time
	failedSvcs []string
	svcAt      time.Time
	busy       string // текущее задание (установка и т.п.)
	clog       connLog
	diag       bool      // идёт диагностика
	lastDiag   time.Time // когда была последняя (авто-диагностика не чаще раза в 10 мин)
	wasOK      bool      // для записи в лог перехода «пропал / снова на связи»
	sshAuthed  bool      // ssh туннеля прошёл вход (строка «Authenticated to …»)
	via        string    // туннель идёт через другой сервер (ProxyJump), имя сервера
	svcKnown   bool      // список упавших сервисов уже получен
	pings      []PingPt
	pingIP     string
	backupBusy bool

	stop chan struct{}
	kick chan struct{}
}

type Manager struct {
	store   *Store
	pidFile string
	logDir  string
	mu      sync.Mutex
	nodes   map[string]*Node
	jobs    *Jobs
	client  *http.Client
	metrics *metricStore
	notify  *Notifier
	geo     *geoStore
	events  *eventStore
}

func NewManager(st *Store, pidFile string) *Manager {
	logDir := filepath.Join(filepath.Dir(pidFile), "logs")
	if os.MkdirAll(logDir, 0o700) != nil {
		logDir = ""
	}
	return &Manager{store: st, pidFile: pidFile, logDir: logDir, nodes: map[string]*Node{}, jobs: NewJobs(), metrics: newMetricStore(filepath.Dir(pidFile)), events: newEventStore(filepath.Dir(pidFile)),
		client: &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second}}}
}

func (m *Manager) Start() {
	m.killStaleTunnels()
	m.notify = newNotifier(m, filepath.Dir(m.pidFile))
	ignoreKey = m.notify.ignored
	m.geo = newGeoStore(filepath.Dir(m.pidFile))
	go m.geoLoop()
	speeds = newSpeedStore(filepath.Dir(m.pidFile))
	meshLoad(filepath.Dir(m.pidFile))
	go m.speedLoop()
	go m.sentinelLoop()
	go m.notify.Loop()
	loadHubSettings(filepath.Dir(m.pidFile))
	go m.backupLoop()
	go m.autoUpdateLoop()
	go m.eventsLoop()
	go m.snapLoop()
	go m.meshLoop()
	for _, s := range m.store.List() {
		m.spawn(s.ID)
	}
	go func() {
		for range time.Tick(3 * time.Second) {
			if !m.store.ReloadIfChanged() {
				continue
			}
			log.Printf("servers.json изменён снаружи — перечитал")
			want := map[string]bool{}
			for _, s := range m.store.List() {
				want[s.ID] = true
				m.spawn(s.ID)
			}
			m.mu.Lock()
			var gone []string
			for id := range m.nodes {
				if !want[id] {
					gone = append(gone, id)
				}
			}
			m.mu.Unlock()
			for _, id := range gone {
				m.drop(id)
			}
		}
	}()
}

func (m *Manager) spawn(id string) *Node {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n, ok := m.nodes[id]; ok {
		return n
	}
	n := &Node{m: m, id: id, stop: make(chan struct{}), kick: make(chan struct{}, 1)}
	n.clog.path = m.logPath(id)
	n.clog.name = func() string {
		if s, ok := m.store.Get(id); ok {
			return s.Name
		}
		return id
	}
	m.nodes[id] = n
	go n.loop()
	go n.pingLoop()
	return n
}

func (m *Manager) node(id string) *Node {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.nodes[id]
}

func (m *Manager) drop(id string) {
	m.mu.Lock()
	n := m.nodes[id]
	delete(m.nodes, id)
	m.mu.Unlock()
	if n != nil {
		close(n.stop)
	}
}

func (m *Manager) StopAll() {
	m.mu.Lock()
	nodes := make([]*Node, 0, len(m.nodes))
	for _, n := range m.nodes {
		nodes = append(nodes, n)
	}
	m.mu.Unlock()
	for _, n := range nodes {
		n.killTunnel()
	}
	m.metrics.saveAll()
	recSave()
	os.Remove(m.pidFile)
}

// killStaleTunnels добивает ssh-туннели, оставшиеся от прошлого запуска хаба (например после падения).
func (m *Manager) killStaleTunnels() {
	b, err := os.ReadFile(m.pidFile)
	if err != nil {
		return
	}
	for _, f := range strings.Fields(string(b)) {
		pid, err := strconv.Atoi(f)
		if err != nil || pid <= 1 {
			continue
		}
		if isSSHProcess(pid) {
			terminatePid(pid)
		}
	}
	os.Remove(m.pidFile)
}

func (m *Manager) writePids() {
	m.mu.Lock()
	var pids []string
	for _, n := range m.nodes {
		n.mu.Lock()
		if n.cmd != nil && n.cmd.Process != nil {
			pids = append(pids, strconv.Itoa(n.cmd.Process.Pid))
		}
		n.mu.Unlock()
	}
	m.mu.Unlock()
	os.WriteFile(m.pidFile, []byte(strings.Join(pids, "\n")), 0o600)
}

func (n *Node) server() (Server, bool) { return n.m.store.Get(n.id) }

func (n *Node) Kick() {
	select {
	case n.kick <- struct{}{}:
	default:
	}
}

func (n *Node) loop() {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	defer n.killTunnel()
	n.step()
	for {
		select {
		case <-n.stop:
			return
		case <-n.kick:
		case <-t.C:
		}
		n.step()
	}
}

func (n *Node) step() {
	s, ok := n.server()
	if !ok {
		return
	}
	if s.Disabled {
		n.killTunnel()
		return
	}
	n.ensureTunnel(s)
	n.mu.Lock()
	up := n.cmd != nil
	n.mu.Unlock()
	if !up {
		return
	}
	n.poll(s)
}

func sshBaseArgs(s Server) []string {
	var a []string
	if !hasPass(s.ID) { // с паролем ssh должен спросить его у askpass (secrets.go); у ssh побеждает первое значение опции
		a = append(a, "-o", "BatchMode=yes")
	}
	a = append(a, sshAuthArgs(s.ID)...)
	a = append(a, "-o", "ConnectTimeout=10", "-o", "StrictHostKeyChecking=accept-new", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3")
	if s.Port > 0 {
		a = append(a, "-p", strconv.Itoa(s.Port))
	}
	return a
}

func (n *Node) ensureTunnel(s Server) {
	n.mu.Lock()
	if n.cmd != nil {
		n.mu.Unlock()
		return
	}
	backoff := time.Duration(1<<min(n.fails, 5)) * 2 * time.Second // 2с … 64с
	if n.fails > 0 && time.Since(n.lastStart) < backoff {
		n.mu.Unlock()
		return
	}
	n.lastStart = time.Now()
	n.mu.Unlock()

	if !portFree(s.LocalPort) {
		s.LocalPort = n.m.store.ReassignPort(s.ID)
	}
	args := append(sshBaseArgs(s), "-N", "-o", "ExitOnForwardFailure=yes",
		"-L", fmt.Sprintf("127.0.0.1:%d:127.0.0.1:%d", s.LocalPort, s.AgentPort))
	// запасной путь: прямое подключение не прошло 3 раза подряд — каждая вторая попытка через другой свой сервер
	n.mu.Lock()
	fails := n.fails
	n.mu.Unlock()
	via := ""
	if fails >= 3 && fails%2 == 1 {
		if j, ok := n.m.jumpFor(s.ID); ok {
			args = append(args, "-J", jumpSpec(j))
			via = j.Name
			n.clog.addf(lvlWarn, "tunnel", "прямое подключение не проходит (%d раз) — пробую через сервер %s", fails, j.Name)
		}
	}
	n.mu.Lock()
	n.via = via
	n.mu.Unlock()
	args = append(args, "--", s.Host)
	args = append([]string{"-o", "LogLevel=VERBOSE"}, args...)
	cmd := exec.Command("ssh", args...)
	sshPrep(cmd, s.ID)
	pipe, perr := cmd.StderrPipe()
	detach(cmd)
	n.mu.Lock()
	attempt := n.fails + 1
	n.mu.Unlock()
	n.clog.addf(lvlInfo, "tunnel", "запуск туннеля (попытка %d): ssh %s", attempt, strings.Join(args, " "))
	err := perr
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		n.clog.addf(lvlErr, "tunnel", "ssh не запустился: %v", err)
		n.mu.Lock()
		n.tunnelErr, n.fails = err.Error(), n.fails+1
		n.mu.Unlock()
		return
	}
	n.mu.Lock()
	n.cmd, n.tunnelUp, n.tunnelErr, n.sshAuthed = cmd, time.Now(), "", false
	n.mu.Unlock()
	n.m.writePids()

	go func() {
		// весь вывод ssh построчно в лог; хвост — для короткой ошибки в карточке
		var tail []string
		sc := bufio.NewScanner(pipe)
		sc.Buffer(make([]byte, 64<<10), 64<<10)
		for sc.Scan() {
			l := strings.TrimRight(sc.Text(), "\r")
			if strings.TrimSpace(l) == "" {
				continue
			}
			lvl := lvlDebug
			if errWordRe.MatchString(l) {
				lvl = lvlWarn
			} else if strings.HasPrefix(l, "Authenticated to") {
				lvl = lvlOK
				n.mu.Lock()
				if n.cmd == cmd {
					n.sshAuthed = true
				}
				n.mu.Unlock()
			}
			n.clog.add(lvl, "ssh", l)
			if tail = append(tail, l); len(tail) > 20 {
				tail = tail[1:]
			}
		}
		err := cmd.Wait()
		msg := lastLine(strings.Join(tail, "\n"))
		if msg == "" && err != nil {
			msg = err.Error()
		}
		code := -1
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
		lived := fDur(time.Since(n.tunnelUpOf(cmd)))
		n.mu.Lock()
		mine := n.cmd == cmd
		autoDiag := false
		if mine {
			n.cmd = nil
			n.fails++
			n.tunnelErr = msg
			if n.tunnelErr == "" {
				n.tunnelErr = "SSH-соединение закрылось"
			}
			autoDiag = !n.diag && time.Since(n.lastDiag) > 10*time.Minute
		}
		fails := n.fails
		n.mu.Unlock()
		n.m.writePids()
		if !mine {
			n.clog.add(lvlInfo, "tunnel", "туннель остановлен хабом")
			return
		}
		n.clog.addf(lvlErr, "tunnel", "туннель упал: код выхода %d, проработал %s, неудачных попыток подряд: %d — %s", code, lived, fails, msg)
		backoff := time.Duration(1<<min(fails, 5)) * 2 * time.Second
		n.clog.addf(lvlInfo, "tunnel", "следующая попытка через %s", backoff)
		if autoDiag {
			n.Diagnose("туннель упал")
		}
	}()
}

func fDur(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%.1f с", d.Seconds())
	case d < time.Hour:
		return fmt.Sprintf("%d мин %d с", int(d.Minutes()), int(d.Seconds())%60)
	case d < 48*time.Hour:
		return fmt.Sprintf("%d ч %d мин", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d дн %d ч", int(d.Hours())/24, int(d.Hours())%24)
}

// tunnelReady — ssh туннеля вошёл на сервер. Если ssh не печатает «Authenticated to»
// (старые версии), считаем готовым, раз он жив дольше ConnectTimeout.
func (n *Node) tunnelReady() bool {
	return n.sshAuthed || time.Since(n.tunnelUp) > 15*time.Second
}

func firstName(s string) string {
	if i := strings.Index(s, ","); i > 0 {
		return s[:i]
	}
	return s
}

func (n *Node) tunnelUpOf(cmd *exec.Cmd) time.Time {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.cmd == cmd {
		return n.tunnelUp
	}
	return n.lastStart
}

func lastLine(s string) string {
	ls := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(ls) - 1; i >= 0; i-- {
		l := strings.TrimSpace(ls[i])
		if l != "" && !strings.HasPrefix(l, "Warning: Permanently added") {
			return l
		}
	}
	return ""
}

func (n *Node) killTunnel() {
	n.mu.Lock()
	cmd := n.cmd
	n.cmd = nil
	n.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		killTree(cmd)
	}
}

func (n *Node) Reconnect() {
	n.clog.add(lvlInfo, "hub", "переподключение вручную")
	n.killTunnel()
	n.mu.Lock()
	n.fails, n.lastStart, n.tunnelErr = 0, time.Time{}, ""
	n.mu.Unlock()
	n.Kick()
}

func (n *Node) poll(s Server) {
	url := fmt.Sprintf("http://127.0.0.1:%d/api/overview", s.LocalPort)
	resp, err := n.m.client.Get(url)
	if err != nil {
		n.setPollErr(err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		n.setPollErr(fmt.Errorf("агент ответил HTTP %d", resp.StatusCode))
		return
	}
	var o agentOverview
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&o); err != nil {
		n.setPollErr(fmt.Errorf("ответ агента не разобран: %v", err))
		return
	}
	sum := summarize(&o)
	n.mu.Lock()
	if !n.wasOK {
		n.wasOK = true
		n.clog.addf(lvlOK, "agent", "на связи: агент %s, %s, туннель 127.0.0.1:%d → сервер:%d", sum.Version, sum.OS, s.LocalPort, s.AgentPort)
	}
	n.sum, n.pollErr, n.lastOK, n.fails = sum, "", time.Now(), 0
	n.m.metrics.feed(s.ID, sum, time.Now())
	recFeed(s.ID, sum, time.Now())
	if sum.Has("history") {
		go n.m.metrics.backfillFrom(s.ID, s.LocalPort)
	}
	needSvc := time.Since(n.svcAt) > 60*time.Second
	if needSvc {
		n.svcAt = time.Now()
	}
	n.mu.Unlock()
	if needSvc {
		go n.fetchServices(s)
	}
}

func (n *Node) setPollErr(err error) {
	msg := err.Error()
	n.mu.Lock()
	early := n.cmd != nil && time.Since(n.tunnelUp) < 4*time.Second
	n.mu.Unlock()
	if !early { // первые секунды туннель ещё поднимается — это не ошибка
		n.clog.add(lvlWarn, "agent", "опрос агента: "+msg)
	}
	if strings.Contains(msg, "EOF") || strings.Contains(msg, "connection reset") || strings.Contains(msg, "connection refused") {
		msg = "туннель есть, но агент не отвечает (не установлен или остановлен)"
	} else if strings.Contains(msg, "Client.Timeout") || strings.Contains(msg, "deadline") {
		msg = "агент не ответил вовремя"
	}
	n.mu.Lock()
	n.pollErr = msg
	autoDiag := false
	if n.wasOK {
		n.wasOK = false
		n.clog.add(lvlErr, "agent", "связь с агентом потеряна: "+msg)
	}
	if n.cmd != nil && n.tunnelReady() && time.Since(n.tunnelUp) > 8*time.Second && !n.diag && time.Since(n.lastDiag) > 10*time.Minute {
		autoDiag = true
	}
	n.mu.Unlock()
	if autoDiag {
		n.Diagnose("агент не отвечает")
	}
}

func (n *Node) fetchServices(s Server) {
	c := &http.Client{Timeout: 25 * time.Second}
	resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/api/services", s.LocalPort))
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var list []struct{ Unit, Active string }
	if json.NewDecoder(resp.Body).Decode(&list) != nil {
		return
	}
	var failed []string
	for _, x := range list {
		if x.Active == "failed" {
			failed = append(failed, strings.TrimSuffix(x.Unit, ".service"))
		}
	}
	n.mu.Lock()
	n.failedSvcs, n.svcKnown = failed, true
	n.mu.Unlock()
}

// ---------- статус для UI ----------

type Status struct {
	Server
	State    string      `json:"state"` // online, connecting, noagent, error, disabled, busy
	Err      string      `json:"err,omitempty"`
	Tunnel   bool        `json:"tunnel"`
	LastOK   int64       `json:"lastOk"`
	Sum      *Summary    `json:"sum,omitempty"`
	Stale    bool        `json:"stale"`
	Failed   []string    `json:"failed"`
	Alerts   []string    `json:"alerts"`
	Outdated bool        `json:"outdated"`
	Busy     string      `json:"busy,omitempty"`
	Diag     bool        `json:"diag,omitempty"`
	Traffic  *TrafficSum `json:"traffic,omitempty"`
	Via      string      `json:"via,omitempty"`     // туннель через другой сервер
	HasKey   bool        `json:"hasKey,omitempty"`  // свой приватный ключ в хабе
	HasPass  bool        `json:"hasPass,omitempty"` // сохранён пароль SSH
	Ping     *PingSum    `json:"ping,omitempty"`
	Geo      *SrvGeo     `json:"geo,omitempty"` // где стоит (по внешнему IP)
	Forecast []Forecast  `json:"forecast,omitempty"`
	RKN      []string    `json:"rkn,omitempty"` // адреса в реестре блокировок РКН
}

func (n *Node) Status(s Server, agentVer string) Status {
	n.mu.Lock()
	defer n.mu.Unlock()
	var failed []string
	for _, f := range n.failedSvcs {
		if !ignoreKey(s.ID + ":svc:" + f) {
			failed = append(failed, f)
		}
	}
	st := Status{RKN: rknCheck(s.ID, n.serverAddrs()), Server: s, Tunnel: n.cmd != nil, Sum: n.sum, Failed: failed, Busy: n.busy, Diag: n.diag, HasKey: hasKey(s.ID), HasPass: hasPass(s.ID)}
	if !n.lastOK.IsZero() {
		st.LastOK = n.lastOK.UnixMilli()
	}
	fresh := !n.lastOK.IsZero() && time.Since(n.lastOK) < 12*time.Second
	switch {
	case s.Disabled:
		st.State = "disabled"
	case n.busy != "":
		st.State = "busy"
	case fresh:
		st.State = "online"
	case n.cmd != nil && n.pollErr != "" && n.tunnelReady() && time.Since(n.tunnelUp) > 4*time.Second:
		st.State, st.Err = "noagent", n.pollErr
	case n.cmd != nil:
		st.State = "connecting"
		if !n.tunnelReady() && time.Since(n.tunnelUp) > 4*time.Second {
			st.Err = "SSH ещё подключается…"
		}
	case n.tunnelErr != "":
		st.State, st.Err = "error", n.tunnelErr
	default:
		st.State = "connecting"
	}
	st.Stale = n.sum != nil && !fresh
	if n.cmd != nil && n.via != "" {
		st.Via = n.via
	}
	st.Ping = n.pingSum()
	if n.sum != nil {
		st.Traffic = trafficSummary(s, n.sum.Usage, time.Now())
	}
	if st.State == "online" && n.sum != nil {
		x := n.sum
		if x.CPU > 90 {
			st.Alerts = append(st.Alerts, fmt.Sprintf("CPU %.0f%%", x.CPU))
		}
		if x.Mem > 90 {
			st.Alerts = append(st.Alerts, fmt.Sprintf("память %.0f%%", x.Mem))
		}
		if x.DiskMax > 90 {
			st.Alerts = append(st.Alerts, fmt.Sprintf("диск %s %.0f%%", x.DiskMount, x.DiskMax))
		}
		if x.NumCPU > 0 && x.Load[1] > float64(x.NumCPU)*2 {
			st.Alerts = append(st.Alerts, fmt.Sprintf("LA %.1f", x.Load[1]))
		}
		if x.CapErr != "" {
			st.Alerts = append(st.Alerts, "захват: "+x.CapErr)
		}
		for _, f := range failed {
			st.Alerts = append(st.Alerts, "упал "+f)
		}
		if x.CertWarn > 0 && x.CertDays != nil && !ignoreKey(s.ID+":cert:"+firstName(x.CertName)) {
			if *x.CertDays < 0 {
				st.Alerts = append(st.Alerts, fmt.Sprintf("SSL %s истёк %d дн. назад", firstName(x.CertName), -*x.CertDays))
			} else {
				st.Alerts = append(st.Alerts, fmt.Sprintf("SSL %s: осталось %d дн.", firstName(x.CertName), *x.CertDays))
			}
		}
		if t := st.Traffic; t != nil && t.Limit > 0 {
			switch {
			case t.Pct >= 90:
				st.Alerts = append(st.Alerts, fmt.Sprintf("трафик %.0f%% лимита", t.Pct))
			case t.RunsOut != "":
				st.Alerts = append(st.Alerts, "трафик кончится ~"+t.RunsOut[8:]+"."+t.RunsOut[5:7])
			}
		}
		if p := st.Ping; p != nil && p.Loss >= 20 {
			st.Alerts = append(st.Alerts, fmt.Sprintf("потери пинга %.0f%%", p.Loss))
		}
		st.Outdated = agentVer != "" && x.Version != agentVer
	}
	if st.State == "error" || st.State == "noagent" {
		st.Alerts = append(st.Alerts, "нет связи")
	}
	return st
}

func (m *Manager) Fleet() []Status {
	av := agentVersion()
	var out []Status
	for _, s := range m.store.List() {
		n := m.node(s.ID)
		if n == nil {
			n = m.spawn(s.ID)
		}
		st := n.Status(s, av)
		st.Geo = m.geo.get(s.ID)
		if st.Sum != nil {
			st.Forecast = m.forecast(s.ID, st.Sum.NumCPU)
		}
		out = append(out, st)
	}
	return out
}

func (n *Node) setBusy(b string) {
	n.mu.Lock()
	n.busy = b
	n.mu.Unlock()
}

// ---------- ssh-команды ----------

func sshRun(ctx context.Context, s Server, remote string, stdin []byte) (string, error) {
	args := append(sshBaseArgs(s), sshMuxArgs()...)
	args = append(args, "--", s.Host, remote)
	cmd := exec.CommandContext(ctx, "ssh", args...)
	sshPrep(cmd, s.ID)
	detach(cmd)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	err := cmd.Run()
	return out.String(), err
}

func init() { log.SetFlags(log.LstdFlags) }

// Has — умеет ли агент сервера эту функцию (старые агенты без caps не умеют ничего нового).
func (s *Summary) Has(c string) bool {
	if s == nil {
		return false
	}
	for _, x := range s.Caps {
		if x == c {
			return true
		}
	}
	return false
}

// jumpFor — свой сервер на связи, через который можно пробросить туннель к недоступному напрямую
// (лучший по времени ответа туннеля).
func (m *Manager) jumpFor(id string) (Server, bool) {
	var best Server
	bestRTT := -1.0
	for _, s := range m.store.List() {
		if s.ID == id || s.Disabled {
			continue
		}
		n := m.node(s.ID)
		if n == nil {
			continue
		}
		n.mu.Lock()
		ok := n.cmd != nil && n.via == "" && !n.lastOK.IsZero() && time.Since(n.lastOK) < 15*time.Second
		rtt := 9999.0
		if ps := n.pingSum(); ps != nil && ps.Tun > 0 {
			rtt = ps.Tun
		}
		n.mu.Unlock()
		if ok && (bestRTT < 0 || rtt < bestRTT) {
			best, bestRTT = s, rtt
		}
	}
	return best, bestRTT >= 0
}

// jumpSpec — адрес для ssh -J: [user@]host[:port] (алиас из ~/.ssh/config тоже подходит).
func jumpSpec(s Server) string {
	if s.Port > 0 {
		return s.Host + ":" + strconv.Itoa(s.Port)
	}
	return s.Host
}

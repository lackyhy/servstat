package main

import (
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
	}
	Public  []json.RawMessage
	Capture struct {
		Running bool
		Err     string
		Drops   uint64
	}
	SSHPort int
	TopCpu  []TopProc
}

type TopProc struct {
	PID  int     `json:"pid"`
	Name string  `json:"name"`
	CPU  float64 `json:"cpu"`
	RSS  uint64  `json:"rss"`
}

type Summary struct {
	Hostname  string     `json:"hostname"`
	OS        string     `json:"os"`
	Kernel    string     `json:"kernel"`
	Version   string     `json:"version"`
	Uptime    float64    `json:"uptime"`
	NumCPU    int        `json:"numCpu"`
	Load      [3]float64 `json:"load"`
	CPU       float64    `json:"cpu"`
	Mem       float64    `json:"mem"`
	MemTotal  uint64     `json:"memTotal"`
	Rx        float64    `json:"rx"`
	Tx        float64    `json:"tx"`
	DiskMax   float64    `json:"diskMax"`
	DiskMount string     `json:"diskMount"`
	Public    int        `json:"public"`
	Capture   bool       `json:"capture"`
	CapErr    string     `json:"capErr,omitempty"`
	SparkCPU  []float64  `json:"sparkCpu"`
	SparkRx   []float64  `json:"sparkRx"`
	SparkTx   []float64  `json:"sparkTx"`
	Top       []TopProc  `json:"top"`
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

	stop chan struct{}
	kick chan struct{}
}

type Manager struct {
	store   *Store
	pidFile string
	mu      sync.Mutex
	nodes   map[string]*Node
	jobs    *Jobs
	client  *http.Client
}

func NewManager(st *Store, pidFile string) *Manager {
	return &Manager{store: st, pidFile: pidFile, nodes: map[string]*Node{}, jobs: NewJobs(),
		client: &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second}}}
}

func (m *Manager) Start() {
	m.killStaleTunnels()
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
	m.nodes[id] = n
	go n.loop()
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
	a := []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "StrictHostKeyChecking=accept-new", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3"}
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
		"-L", fmt.Sprintf("127.0.0.1:%d:127.0.0.1:%d", s.LocalPort, s.AgentPort), "--", s.Host)
	cmd := exec.Command("ssh", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	detach(cmd)
	if err := cmd.Start(); err != nil {
		n.mu.Lock()
		n.tunnelErr, n.fails = err.Error(), n.fails+1
		n.mu.Unlock()
		return
	}
	n.mu.Lock()
	n.cmd, n.tunnelUp, n.tunnelErr = cmd, time.Now(), ""
	n.mu.Unlock()
	n.m.writePids()

	go func() {
		err := cmd.Wait()
		msg := strings.TrimSpace(stderr.String())
		if msg == "" && err != nil {
			msg = err.Error()
		}
		n.mu.Lock()
		if n.cmd == cmd {
			n.cmd = nil
			n.fails++
			n.tunnelErr = lastLine(msg)
			if n.tunnelErr == "" {
				n.tunnelErr = "SSH-соединение закрылось"
			}
		}
		n.mu.Unlock()
		n.m.writePids()
	}()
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
	n.sum, n.pollErr, n.lastOK, n.fails = sum, "", time.Now(), 0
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
	if strings.Contains(msg, "EOF") || strings.Contains(msg, "connection reset") || strings.Contains(msg, "connection refused") {
		msg = "туннель есть, но агент не отвечает (не установлен или остановлен)"
	} else if strings.Contains(msg, "Client.Timeout") || strings.Contains(msg, "deadline") {
		msg = "агент не ответил вовремя"
	}
	n.mu.Lock()
	n.pollErr = msg
	n.mu.Unlock()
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
	n.failedSvcs = failed
	n.mu.Unlock()
}

// ---------- статус для UI ----------

type Status struct {
	Server
	State    string   `json:"state"` // online, connecting, noagent, error, disabled, busy
	Err      string   `json:"err,omitempty"`
	Tunnel   bool     `json:"tunnel"`
	LastOK   int64    `json:"lastOk"`
	Sum      *Summary `json:"sum,omitempty"`
	Stale    bool     `json:"stale"`
	Failed   []string `json:"failed"`
	Alerts   []string `json:"alerts"`
	Outdated bool     `json:"outdated"`
	Busy     string   `json:"busy,omitempty"`
}

func (n *Node) Status(s Server, agentVer string) Status {
	n.mu.Lock()
	defer n.mu.Unlock()
	st := Status{Server: s, Tunnel: n.cmd != nil, Sum: n.sum, Failed: n.failedSvcs, Busy: n.busy}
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
	case n.cmd != nil && n.pollErr != "" && time.Since(n.tunnelUp) > 4*time.Second:
		st.State, st.Err = "noagent", n.pollErr
	case n.cmd != nil:
		st.State = "connecting"
	case n.tunnelErr != "":
		st.State, st.Err = "error", n.tunnelErr
	default:
		st.State = "connecting"
	}
	st.Stale = n.sum != nil && !fresh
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
		for _, f := range n.failedSvcs {
			st.Alerts = append(st.Alerts, "упал "+f)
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
		out = append(out, n.Status(s, av))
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

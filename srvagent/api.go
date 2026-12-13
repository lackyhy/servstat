package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type API struct {
	docker *Docker
	sys    *SysMon
	socks  *SockCache
	cap    *Capture
	rdns   *RDNS
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func readJSON(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(v)
}

func qint(r *http.Request, k string, def int) int {
	if v, err := strconv.Atoi(r.URL.Query().Get(k)); err == nil {
		return v
	}
	return def
}

func (a *API) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/overview", a.overview)
	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"ok": true, "t": time.Now().UnixMilli()})
	})
	mux.HandleFunc("GET /api/history", func(w http.ResponseWriter, r *http.Request) {
		d, err := time.ParseDuration(r.URL.Query().Get("range"))
		if err != nil || d <= 0 || d > 31*24*time.Hour {
			d = 24 * time.Hour
		}
		writeJSON(w, map[string]any{"points": hist.Range(d), "step": map[bool]int{true: 600, false: 60}[d > 24*time.Hour]})
	})
	mux.HandleFunc("GET /api/usage", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, hist.Days(usageDays)) })
	mux.HandleFunc("GET /api/certs", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, Certs(r.URL.Query().Get("force") == "1")) })
	mux.HandleFunc("GET /api/ipinfo", func(w http.ResponseWriter, r *http.Request) {
		l, busy := IPInfos(r.URL.Query().Get("force") == "1")
		writeJSON(w, map[string]any{"ips": l, "checking": busy, "clock": clockInfo()})
	})
	mux.HandleFunc("GET /api/xui", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, XUI(a.socks.Get(3*time.Second), a.sys.Procs()))
	})
	mux.HandleFunc("GET /api/xui/logs", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"text": XUILogs(qint(r, "n", 300))})
	})
	mux.HandleFunc("POST /api/xui/action", func(w http.ResponseWriter, r *http.Request) {
		var q XUIReq
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&q); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		j, err := XUIAction(q, a.socks.Get(3*time.Second), a.sys.Procs())
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, map[string]any{"job": j.ID})
	})
	mux.HandleFunc("POST /api/exec", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Cmd     string `json:"cmd"`
			Timeout int    `json:"timeout"` // секунды
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&q); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		j, err := ExecJob(q.Cmd, time.Duration(q.Timeout)*time.Second)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, map[string]any{"job": j.ID})
	})
	mux.HandleFunc("GET /api/search", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"hits": a.Search(r.URL.Query().Get("q"), r.URL.Query().Get("logs") == "1")})
	})
	mux.HandleFunc("GET /api/jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		j, ok := GetJob(r.PathValue("id"))
		if !ok {
			writeErr(w, 404, "задание не найдено")
			return
		}
		writeJSON(w, j)
	})
	mux.HandleFunc("GET /api/domains", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, Domains(r.URL.Query().Get("force") == "1")) })
	mux.HandleFunc("GET /api/xray", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, Xray(a.socks.Get(3*time.Second))) })
	mux.HandleFunc("GET /api/fs/list", func(w http.ResponseWriter, r *http.Request) {
		l, err := ListDir(r.URL.Query().Get("path"))
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, l)
	})
	mux.HandleFunc("GET /api/fs/sizes", func(w http.ResponseWriter, r *http.Request) {
		d, err := DirSizesOf(r.URL.Query().Get("path"))
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, d)
	})
	mux.HandleFunc("GET /api/fs/read", func(w http.ResponseWriter, r *http.Request) {
		t, err := ReadText(r.URL.Query().Get("path"))
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, t)
	})
	mux.HandleFunc("GET /api/fs/download", func(w http.ResponseWriter, r *http.Request) { ServeDownload(w, r, r.URL.Query().Get("path")) })
	mux.HandleFunc("POST /api/fs/write", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path, Text string
			MTime      int64
			Create     bool
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, fileReadMax+(1<<16))).Decode(&req); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		e, err := WriteText(req.Path, req.Text, req.MTime, req.Create)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, e)
	})
	mux.HandleFunc("POST /api/fs/upload", func(w http.ResponseWriter, r *http.Request) {
		e, err := Upload(r, r.URL.Query().Get("dir"), r.URL.Query().Get("name"))
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, e)
	})
	mux.HandleFunc("POST /api/fs/op", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Op, Path, To string
			Recursive    bool
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		if err := FileOp(req.Op, req.Path, req.To, req.Recursive); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /api/term", termHandler)
	mux.HandleFunc("GET /api/backup", ServeBackup)
	mux.HandleFunc("GET /api/audit", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, AuditCached(a.socks.Get(3*time.Second), r.URL.Query().Get("fresh") == "1"))
	})
	mux.HandleFunc("POST /api/audit/fix", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ ID string }
		if err := readJSON(r, &req); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		j, err := AuditFix(req.ID)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, map[string]any{"job": j.ID})
	})
	// замер скорости: этот сервер отдаёт (serve) или скачивает (fetch)
	mux.HandleFunc("POST /api/speed/serve", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Token string `json:"token"`
			Bytes int    `json:"bytes"`
			Port  int    `json:"port"`
		}
		if err := readJSON(r, &q); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		port, err := SpeedServe(q.Token, q.Bytes, q.Port)
		if err != nil {
			writeErr(w, 409, err.Error())
			return
		}
		writeJSON(w, map[string]any{"port": port})
	})
	mux.HandleFunc("POST /api/speed/fetch", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Host  string `json:"host"`
			Port  int    `json:"port"`
			Token string `json:"token"`
			SNI   string `json:"sni"`
			Bytes int    `json:"bytes"`
		}
		if err := readJSON(r, &q); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, SpeedFetch(q.Host, q.Port, q.Token, q.SNI, q.Bytes))
	})
	// сторож: настройки от хаба; в ответ — что случилось, пока хаба не было
	mux.HandleFunc("POST /api/sentinel", func(w http.ResponseWriter, r *http.Request) {
		var c SentinelCfg
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&c); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, map[string]any{"log": SentinelSet(c)})
	})
	mux.HandleFunc("POST /api/probe", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Targets []ProbeTarget
			Timeout int // мс
		}
		if err := readJSON(r, &req); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, map[string]any{"results": Probe(req.Targets, time.Duration(req.Timeout)*time.Millisecond)})
	})
	mux.HandleFunc("GET /api/snapshot", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, TakeSnapshot(a.socks.Get(3*time.Second))) })
	mux.HandleFunc("GET /api/procs", a.procs)
	mux.HandleFunc("GET /api/proc", a.procDetail)
	mux.HandleFunc("POST /api/proc/signal", a.procSignal)
	mux.HandleFunc("GET /api/sockets", a.sockets)
	mux.HandleFunc("GET /api/traffic", a.traffic)
	mux.HandleFunc("GET /api/flows", a.flows)
	mux.HandleFunc("GET /api/packets", a.packets)
	mux.HandleFunc("POST /api/capture", a.captureCtl)
	mux.HandleFunc("GET /api/packet", func(w http.ResponseWriter, r *http.Request) {
		seq, _ := strconv.ParseUint(r.URL.Query().Get("seq"), 10, 64)
		d, err := a.cap.PacketDetail(seq)
		if err != nil {
			writeErr(w, 404, err.Error())
			return
		}
		writeJSON(w, d)
	})
	mux.HandleFunc("GET /api/flow", func(w http.ResponseWriter, r *http.Request) {
		d, err := a.cap.FlowDetail(r.URL.Query().Get("key"), a.rdns)
		if err != nil {
			writeErr(w, 404, err.Error())
			return
		}
		writeJSON(w, d)
	})
	mux.HandleFunc("GET /api/services", a.services)
	mux.HandleFunc("GET /api/service", a.serviceStatus)
	mux.HandleFunc("POST /api/service", a.serviceAction)
	mux.HandleFunc("GET /api/logs", a.logs)
	mux.HandleFunc("GET /api/logfiles", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, listLogFiles()) })
	mux.HandleFunc("GET /api/firewall", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, firewall()) })
	mux.HandleFunc("GET /api/ssh", a.ssh)
	mux.HandleFunc("GET /api/fail2ban", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, Fail2Ban()) })
	mux.HandleFunc("GET /api/tmux", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, Tmux()) })
	mux.HandleFunc("GET /api/tmux/capture", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		out, err := TmuxCapture(q.Get("socket"), q.Get("pane"), qint(r, "lines", 500))
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, map[string]string{"text": out})
	})
	mux.HandleFunc("POST /api/tmux/send", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Socket, Pane, Text, Key string
			Enter                   bool
		}
		if err := readJSON(r, &req); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		if err := TmuxSend(req.Socket, req.Pane, req.Text, req.Key, req.Enter); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/tmux/action", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Action, Socket, Target, Name, Cmd string }
		if err := readJSON(r, &req); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		if err := TmuxAction(req.Action, req.Socket, req.Target, req.Name, req.Cmd); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/fail2ban", a.f2bAction)
	mux.HandleFunc("GET /api/docker", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, a.docker.Overview(a.sys.Procs())) })
	mux.HandleFunc("POST /api/docker/action", a.dockerAction)
	mux.HandleFunc("GET /api/docker/inspect", func(w http.ResponseWriter, r *http.Request) {
		x, err := a.docker.Inspect(r.URL.Query().Get("id"))
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, x)
	})
	mux.HandleFunc("GET /api/docker/logs", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		lines, err := a.docker.Logs(q.Get("id"), qint(r, "n", 300), q.Get("since"), q.Get("q"))
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, map[string]any{"lines": lines})
	})
	mux.HandleFunc("POST /api/docker/exec", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ ID, Cmd string }
		if err := readJSON(r, &req); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		out, code, err := a.docker.Exec(req.ID, req.Cmd)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, map[string]any{"output": out, "exitCode": code})
	})
	mux.HandleFunc("GET /api/docker/images", func(w http.ResponseWriter, r *http.Request) {
		im, err := a.docker.Images()
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, im)
	})
	mux.HandleFunc("POST /api/docker/image/remove", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ ID string }
		if err := readJSON(r, &req); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		if err := a.docker.RemoveImage(req.ID); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/docker/prune", func(w http.ResponseWriter, r *http.Request) {
		msg, err := a.docker.PruneImages()
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, map[string]any{"ok": true, "message": msg})
	})
}

func (a *API) overview(w http.ResponseWriter, r *http.Request) {
	snap := a.socks.Get(3 * time.Second)
	var public []Sock
	for _, s := range snap.Socks {
		if s.Public {
			public = append(public, s)
		}
	}
	sort.Slice(public, func(i, j int) bool { return public[i].LPort < public[j].LPort })
	procs := a.sys.Procs()
	top := append([]Proc(nil), procs...)
	sort.Slice(top, func(i, j int) bool { return top[i].CPU > top[j].CPU })
	if len(top) > 8 {
		top = top[:8]
	}
	topMem := append([]Proc(nil), procs...)
	sort.Slice(topMem, func(i, j int) bool { return topMem[i].RSS > topMem[j].RSS })
	if len(topMem) > 8 {
		topMem = topMem[:8]
	}
	sshPort := 0
	for _, s := range snap.Socks {
		if !s.Listen || !strings.HasPrefix(s.Proto, "tcp") {
			continue
		}
		// владелец порта с учётом socket activation (systemd → sshd-session)
		if o, ok := snap.PortProc[portKey(6, uint16(s.LPort))]; ok && strings.HasPrefix(o.Name, "sshd") {
			sshPort = s.LPort
			break
		}
	}
	// всё дополнительное — из кэшей, которые обновляет фон (см. a.background)
	certCache.Lock()
	certs := certCache.r
	certCache.Unlock()
	xrayCache.Lock()
	xr := xrayCache.r
	xrayCache.Unlock()
	xs := map[string]any{"found": xr.Found}
	if xr.Found {
		xs["online"], xs["users"], xs["panel"] = xr.Online, len(xr.Users), xr.Panel
	}
	ipi, _ := IPInfos(false)
	domainCache.Lock()
	doms := domainCache.list
	domainCache.Unlock()
	writeJSON(w, map[string]any{
		"sshPort": sshPort, "sys": a.sys.Snapshot(), "states": snap.States, "public": public,
		"topCpu": top, "topMem": topMem, "capture": a.cap.Status(false),
		"usage": hist.Days(62), "certs": map[string]any{"warn": certs.Warn, "minDays": certs.MinDays, "minName": certs.MinName, "n": len(certs.Certs)},
		"xray": xs, "ipinfo": ipi, "domains": doms, "features": features(xr.Found),
		"api": agentAPI, "caps": agentCaps, "suspect": Suspects(),
	})
}

type ProcOut struct {
	Proc
	Ports []string `json:"ports"`
	Conns int      `json:"conns"`
}

func (a *API) procs(w http.ResponseWriter, r *http.Request) {
	snap := a.socks.Get(3 * time.Second)
	procs := a.sys.Procs()
	out := make([]ProcOut, len(procs))
	for i, p := range procs {
		out[i] = ProcOut{Proc: p, Ports: snap.PidListen[p.PID], Conns: snap.PidConns[p.PID]}
	}
	writeJSON(w, out)
}

func (a *API) procDetail(w http.ResponseWriter, r *http.Request) {
	pid := qint(r, "pid", 0)
	if pid <= 0 {
		writeErr(w, 400, "нужен pid")
		return
	}
	dir := fmt.Sprintf("/proc/%d", pid)
	if _, err := os.Stat(dir); err != nil {
		writeErr(w, 404, "процесс не найден")
		return
	}
	res := map[string]any{"pid": pid}
	for _, p := range a.sys.Procs() {
		if p.PID == pid {
			res["proc"] = p
		}
	}
	cb, _ := os.ReadFile(dir + "/cmdline")
	args := strings.Split(strings.TrimRight(string(cb), "\x00"), "\x00")
	res["cmdline"] = args
	res["exe"], _ = os.Readlink(dir + "/exe")
	res["cwd"], _ = os.Readlink(dir + "/cwd")
	res["cgroup"] = readStr(dir + "/cgroup")
	var status [][2]string
	for _, l := range strings.Split(readStr(dir+"/status"), "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok {
			status = append(status, [2]string{k, strings.TrimSpace(v)})
		}
	}
	res["status"] = status
	res["io"] = readKV(dir + "/io")
	fds, _ := os.ReadDir(dir + "/fd")
	res["fds"] = len(fds)
	var children []int
	for _, p := range a.sys.Procs() {
		if p.PPID == pid {
			children = append(children, p.PID)
		}
	}
	res["children"] = children
	snap := a.socks.Get(2 * time.Second)
	var socks []Sock
	for _, s := range snap.Socks {
		if s.PID == pid {
			socks = append(socks, s)
		}
	}
	res["sockets"] = socks
	writeJSON(w, res)
}

var signals = map[string]syscall.Signal{"TERM": syscall.SIGTERM, "KILL": syscall.SIGKILL, "HUP": syscall.SIGHUP, "INT": syscall.SIGINT, "STOP": syscall.SIGSTOP, "CONT": syscall.SIGCONT, "USR1": syscall.SIGUSR1, "USR2": syscall.SIGUSR2}

func (a *API) procSignal(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PID int    `json:"pid"`
		Sig string `json:"sig"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	sig, ok := signals[strings.ToUpper(req.Sig)]
	if !ok {
		writeErr(w, 400, "неизвестный сигнал")
		return
	}
	if req.PID <= 1 || req.PID == os.Getpid() {
		writeErr(w, 400, "этому процессу сигнал не отправляем")
		return
	}
	if err := syscall.Kill(req.PID, sig); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (a *API) sockets(w http.ResponseWriter, r *http.Request) {
	snap := a.socks.Get(2 * time.Second)
	writeJSON(w, map[string]any{"sockets": snap.Socks, "states": snap.States})
}

func (a *API) traffic(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, a.cap.Status(true))
}

func (a *API) flows(w http.ResponseWriter, r *http.Request) {
	m, err := CompileFilter(r.URL.Query().Get("f"))
	if err != nil {
		writeErr(w, 400, "фильтр: "+err.Error())
		return
	}
	writeJSON(w, a.cap.Flows(m, r.URL.Query().Get("sort"), qint(r, "limit", 300), a.rdns))
}

func (a *API) packets(w http.ResponseWriter, r *http.Request) {
	m, err := CompileFilter(r.URL.Query().Get("f"))
	if err != nil {
		writeErr(w, 400, "фильтр: "+err.Error())
		return
	}
	since, _ := strconv.ParseUint(r.URL.Query().Get("since"), 10, 64)
	pk, last := a.cap.Packets(m, since, qint(r, "limit", 300))
	if pk == nil {
		pk = []PktOut{}
	}
	writeJSON(w, map[string]any{"packets": pk, "last": last})
}

func (a *API) captureCtl(w http.ResponseWriter, r *http.Request) {
	var req struct {
		On    *bool   `json:"on"`
		Iface *string `json:"iface"`
		Clear bool    `json:"clear"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var err error
	switch {
	case req.Clear:
		a.cap.Clear()
	case req.Iface != nil:
		err = a.cap.SetIface(*req.Iface)
	case req.On != nil && *req.On:
		err = a.cap.Start()
	case req.On != nil:
		a.cap.Stop()
	}
	st := a.cap.Status(false)
	saveState(agentState{Capture: st.Running || (err != nil && req.On != nil && *req.On), Iface: st.Iface})
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, st)
}

func (a *API) services(w http.ResponseWriter, r *http.Request) {
	list, err := listServices()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, list)
}

func (a *API) serviceStatus(w http.ResponseWriter, r *http.Request) {
	unit := r.URL.Query().Get("unit")
	if !unitRe.MatchString(unit) {
		writeErr(w, 400, "неверное имя юнита")
		return
	}
	out, err := run(10*time.Second, "systemctl", "status", unit, "--no-pager", "-l", "-n", "40")
	if out == "" && err != nil {
		out = err.Error()
	}
	writeJSON(w, map[string]string{"status": out})
}

func (a *API) serviceAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Unit   string `json:"unit"`
		Action string `json:"action"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	switch req.Action {
	case "start", "stop", "restart", "reload", "enable", "disable":
	case "remove":
		if !unitRe.MatchString(req.Unit) {
			writeErr(w, 400, "неверное имя юнита")
			return
		}
		out, err := svcRemove(req.Unit)
		if err != nil {
			writeErr(w, 409, strings.TrimSpace(out+"\n"+err.Error()))
			return
		}
		writeJSON(w, map[string]any{"ok": true, "output": out})
		return
	default:
		writeErr(w, 400, "неизвестное действие")
		return
	}
	if !unitRe.MatchString(req.Unit) {
		writeErr(w, 400, "неверное имя юнита")
		return
	}
	out, err := run(60*time.Second, "systemctl", req.Action, req.Unit)
	if err != nil {
		writeErr(w, 500, strings.TrimSpace(out+"\n"+err.Error()))
		return
	}
	writeJSON(w, map[string]any{"ok": true, "output": out})
}

func (a *API) logs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	n := qint(r, "n", 300)
	if n < 1 || n > 5000 {
		n = 300
	}
	var lines []string
	var err error
	if f := q.Get("file"); f != "" {
		lines, err = tailFile(f, n, q.Get("q"))
	} else {
		lines, err = journal(q.Get("unit"), q.Get("prio"), q.Get("since"), q.Get("q"), n, q.Get("kernel") == "1")
	}
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, map[string]any{"lines": lines})
}

func (a *API) ssh(w http.ResponseWriter, r *http.Request) {
	h := qint(r, "hours", 24)
	if h < 1 || h > 24*30 {
		h = 24
	}
	writeJSON(w, sshReport(h, a.socks.Get(2*time.Second)))
}

func (a *API) dockerAction(w http.ResponseWriter, r *http.Request) {
	var req struct{ ID, Action string }
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := a.docker.Action(req.ID, req.Action); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (a *API) f2bAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action, Jail, IP string
		Force            bool
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if req.Action == "ban" && !req.Force {
		for _, s := range a.socks.Get(2 * time.Second).Socks {
			if strings.HasPrefix(s.Proc, "sshd") && s.State == "ESTABLISHED" && s.Remote == req.IP {
				writeErr(w, 409, "это IP открытой сейчас SSH-сессии — бан отрежет доступ к серверу (и хабу)")
				return
			}
		}
	}
	out, err := F2BAction(req.Action, req.Jail, req.IP)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true, "output": out})
}

// features — что есть на сервере: от этого зависит, какие вкладки показывать.
func features(xray bool) map[string]bool {
	_, xui := os.Stat(xuiBin)
	_, tm := exec.LookPath("tmux")
	_, dk := os.Stat("/var/run/docker.sock")
	return map[string]bool{"xui": xui == nil, "tmux": tm == nil, "docker": dk == nil, "xray": xray}
}

// Совместимость с хабом: хаб смотрит на caps и не предлагает то, чего агент не умеет
// (старый агент — «обновите агента»), а не ломается на 404.
const agentAPI = 2

var agentCaps = []string{"history", "usage", "certs", "ipinfo", "domains", "xray", "xui", "files", "term", "backup", "ping",
	"svcorigin", "features", "jobs", "exec", "search", "snapshot", "audit", "probe", "probetls", "speed", "sentinel", "hubbackup", "sqlite", "security", "vpncheck", "reach", "sni", "suspect"}

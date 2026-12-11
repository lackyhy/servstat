package main

// Команды и поиск для хаба: выполнить команду (фоновым заданием, вывод построчно) и найти
// процесс / порт / IP / сервис / контейнер / домен / пользователя xray / строку в журнале.
// Хаб рассылает их сразу на много серверов через уже открытые туннели — без новых SSH-подключений.

import (
	"errors"
	"fmt"
	"net"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// ExecJob — команда в оболочке root. Вывод (stdout+stderr) идёт в задание построчно.
func ExecJob(cmd string, timeout time.Duration) (*Job, error) {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" || len(cmd) > 16<<10 || strings.ContainsRune(cmd, 0) {
		return nil, errors.New("пустая или слишком длинная команда")
	}
	if timeout <= 0 || timeout > 30*time.Minute {
		timeout = 2 * time.Minute
	}
	sh := "/bin/bash"
	if _, err := exec.LookPath(sh); err != nil {
		sh = "/bin/sh"
	}
	return StartJob("$ "+cmd, func(j *Job) error {
		t0 := time.Now()
		err := runJobCmdEnv(j, timeout, []string{"DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_MODE=a", "TERM=dumb", "LANG=C.UTF-8",
			"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}, sh, "-lc", cmd)
		code := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else if err != nil {
			code = -1
		}
		j.Logf("код выхода %d · %.1f с", code, time.Since(t0).Seconds())
		if code != 0 {
			return fmt.Errorf("код выхода %d", code)
		}
		return err
	}), nil
}

type SearchHit struct {
	Kind  string `json:"kind"`  // proc, port, conn, service, container, domain, ip, xray, log
	Title string `json:"title"` // что нашлось
	Sub   string `json:"sub,omitempty"`
	Tab   string `json:"tab,omitempty"` // вкладка панели, где это смотреть
	PID   int    `json:"pid,omitempty"`
}

// Search ищет по всему, что агент знает о сервере. logs — ещё и в журнале за 24 часа (медленнее).
func (a *API) Search(q string, logs bool) []SearchHit {
	q = strings.TrimSpace(q)
	hits := []SearchHit{}
	if q == "" {
		return hits
	}
	lq := strings.ToLower(q)
	has := func(s ...string) bool {
		for _, x := range s {
			if strings.Contains(strings.ToLower(x), lq) {
				return true
			}
		}
		return false
	}
	port, isPort := 0, false
	if n, err := strconv.Atoi(strings.TrimPrefix(q, ":")); err == nil && n > 0 && n < 65536 {
		port, isPort = n, true
	}
	isIP := net.ParseIP(q) != nil
	add := func(h SearchHit) {
		if len(hits) < 300 {
			hits = append(hits, h)
		}
	}

	snap := a.socks.Get(3 * time.Second)
	// порты и соединения
	seenListen := map[string]bool{}
	conns := map[string]int{}
	for _, s := range snap.Socks {
		match := (isPort && (s.LPort == port || s.RPort == port)) || (isIP && (s.Remote == q || s.Local == q)) || (!isPort && !isIP && s.Listen && has(s.Proc))
		if !match {
			continue
		}
		if s.Listen {
			k := strings.TrimSuffix(s.Proto, "6") + "/" + strconv.Itoa(s.LPort) // tcp и tcp6 — одной строкой
			if seenListen[k] {
				continue
			}
			seenListen[k] = true
			where := "только локально"
			if s.Public {
				where = "открыт наружу"
			}
			add(SearchHit{Kind: "port", Title: fmt.Sprintf("%s/%d слушает %s", strings.TrimSuffix(s.Proto, "6"), s.LPort, nz(s.Proc, "?")), Sub: where + " · " + s.Local, Tab: "ports", PID: s.PID})
		} else {
			// соединения одного процесса с одним адресом — одной строкой со счётчиком
			peer := s.Remote
			if isPort && s.RPort == port {
				peer = fmt.Sprintf("%s:%d", s.Remote, s.RPort)
			}
			conns[fmt.Sprintf("%s ↔ %s (%s)", nz(s.Proc, "?"), peer, s.State)]++
		}
	}
	type cn struct {
		k string
		n int
	}
	var cl []cn
	for k, n := range conns {
		cl = append(cl, cn{k, n})
	}
	sort.Slice(cl, func(i, j int) bool { return cl[i].n > cl[j].n || cl[i].n == cl[j].n && cl[i].k < cl[j].k })
	for i, c := range cl {
		if i == 40 {
			add(SearchHit{Kind: "conn", Title: fmt.Sprintf("…и ещё %d адресов", len(cl)-40), Tab: "ports"})
			break
		}
		t := c.k
		if c.n > 1 {
			t += fmt.Sprintf(" ×%d", c.n)
		}
		add(SearchHit{Kind: "conn", Title: t, Tab: "ports"})
	}
	// процессы
	if !isIP {
		for _, p := range a.sys.Procs() {
			if (isPort && p.PID == port) || (!isPort && has(p.Name, p.Cmd, p.User, p.Unit)) {
				add(SearchHit{Kind: "proc", Title: fmt.Sprintf("%s (pid %d, %s)", p.Name, p.PID, p.User), Sub: trunc(p.Cmd, 160), Tab: "procs", PID: p.PID})
			}
		}
	}
	// сервисы
	if !isPort && !isIP {
		if svcs, err := listServices(); err == nil {
			for _, s := range svcs {
				if has(s.Unit, s.Desc, s.Pkg) {
					add(SearchHit{Kind: "service", Title: strings.TrimSuffix(s.Unit, ".service") + " — " + s.Active, Sub: s.Desc, Tab: "services"})
				}
			}
		}
	}
	// контейнеры
	if a.docker.Available() {
		for _, c := range a.docker.Overview(a.sys.Procs()).Containers {
			if has(c.Name, c.Image, c.Project, strings.Join(c.Ports, " ")) {
				add(SearchHit{Kind: "container", Title: c.Name + " — " + c.State, Sub: c.Image + " " + strings.Join(c.Ports, " "), Tab: "containers"})
			}
		}
	}
	// домены и адреса сервера
	domainCache.Lock()
	for _, d := range domainCache.list {
		if has(d.Name) || (isIP && contains(d.IPs, q)) {
			add(SearchHit{Kind: "domain", Title: d.Name, Sub: strings.Join(d.IPs, " "), Tab: "overview"})
		}
	}
	domainCache.Unlock()
	if isIP || !isPort {
		for _, x := range publicIPs() {
			if has(x.IP) {
				add(SearchHit{Kind: "ip", Title: "адрес сервера " + x.IP, Sub: x.Iface, Tab: "overview"})
			}
		}
	}
	// xray: пользователи и их IP
	xrayCache.Lock()
	xr := xrayCache.r
	xrayCache.Unlock()
	for _, u := range xr.Users {
		ipHit := ""
		for ip := range u.IPs {
			if ip == q || (!isIP && !isPort && has(ip)) {
				ipHit = ip
			}
		}
		if has(u.Email) || ipHit != "" {
			sub := "не в сети"
			if u.Online {
				sub = "онлайн"
			}
			if ipHit != "" {
				sub += " с " + ipHit
			}
			add(SearchHit{Kind: "xray", Title: "клиент xray " + u.Email, Sub: sub, Tab: "xray"})
		}
	}
	// журнал за сутки
	if logs && len(q) >= 3 {
		out, _ := run(15*time.Second, "journalctl", "--since", "-24h", "--no-pager", "-o", "short-iso", "-q", "--grep", q, "-n", "50")
		for _, l := range splitLines(out) {
			add(SearchHit{Kind: "log", Title: trunc(l, 220), Tab: "logs"})
		}
	}
	// точные совпадения выше частичных: «Adm» — сначала клиент Adm, потом udevadm и mdadm
	score := func(h SearchHit) int {
		t := strings.ToLower(h.Title)
		for _, w := range strings.FieldsFunc(t, func(r rune) bool {
			return !(r == '.' || r == '-' || r == '_' || r == '@' || r == ':' || r == '/' || unicode.IsLetter(r) || unicode.IsDigit(r))
		}) {
			if w == lq || strings.TrimSuffix(w, ".service") == lq {
				return 0
			}
			if strings.HasPrefix(w, lq) {
				return 1
			}
		}
		return 2
	}
	sort.SliceStable(hits, func(i, j int) bool { return score(hits[i]) < score(hits[j]) })
	return hits
}

func nz(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func trunc(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

package main

// Связность VPN: каждый сервер (и сам хаб) раз в 5 минут пробует TCP-подключение к VPN- и SSH-портам
// остальных серверов. Матрица «откуда → куда» и история за сутки. Если порт перестал открываться
// с одного источника, а с других открывается — похоже на блокировку (провайдер/ТСПУ): событие и Telegram.

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	meshEvery = 5 * time.Minute
	meshHist  = 288 // сутки по 5 минут
	meshFails = 3   // подряд неудач до тревоги (15 минут)
)

type meshPort struct {
	Host  string `json:"host"`
	Port  int    `json:"port"`
	Label string `json:"label"`
}

type meshTarget struct {
	ID    string     `json:"id"`
	Name  string     `json:"name"`
	Ports []meshPort `json:"ports"`
}

type meshPair struct {
	Ms      float64 `json:"ms"`
	Err     string  `json:"err,omitempty"`
	Loss    float64 `json:"loss"` // % неудач за сутки
	N       int     `json:"n"`    // замеров за сутки
	hist    []bool
	fails   int
	failAt  int64 // когда началась серия неудач
	everOK  bool
	alerted bool
}

type meshState struct {
	mu      sync.Mutex
	T       int64
	Targets []meshTarget
	pairs   map[string]map[string]*meshPair // источник → «host:port» → пара
	down    map[string]bool                 // «host:port» не открывается ни откуда (уже сообщили)
	hubTun  bool                            // этот компьютер ходит через свой VPN (подключения «мгновенные») — его строка не прямой путь
	tls     map[string]int64                // «host:port» отвечал на TLS (когда последний раз) — на нём обрыв TLS = блокировка
	running bool
	path    string // mesh.json — чтобы после перезапуска хаба матрица, история потерь и тревоги не начинались с нуля
}

var mesh = &meshState{pairs: map[string]map[string]*meshPair{}, down: map[string]bool{}, tls: map[string]int64{}}

// meshWhy — по-человечески, как не открывается
func meshWhy(e string) string {
	switch e {
	case "timeout":
		return "нет ответа — пакеты отбрасываются"
	case "refused":
		return "отклонено (RST) — порт закрыт или сброс"
	case "reset":
		return "соединение сброшено"
	case "unreachable":
		return "адрес недоступен"
	case "tls-cut":
		return "TCP открывается, а TLS обрывается после приветствия — похоже на DPI"
	}
	return e
}

// портовые процессы, которые относятся к VPN/прокси и входу на сервер
var meshProcs = []string{"sshd", "xray", "x-ui", "sing-box", "hysteria", "tuic", "caddy", "nginx", "haproxy", "socat", "openflux",
	"mtg", "mtproto", "3proxy", "ocserv", "trojan", "v2ray", "openvpn", "naive", "brook", "gost", "shadowsocks", "ss-server", "realm"}

func (m *Manager) meshTargets() []meshTarget {
	av := agentVersion()
	var out []meshTarget
	mesh.mu.Lock()
	prev := map[string]meshTarget{}
	for _, t := range mesh.Targets {
		prev[t.ID] = t
	}
	mesh.mu.Unlock()
	for _, s := range m.store.List() {
		n := m.node(s.ID)
		if n == nil || s.Disabled {
			continue
		}
		st := n.Status(s, av)
		if st.Sum == nil { // хаб до него ещё не достучался — проверяем по прошлым адресам и портам
			if t, ok := prev[s.ID]; ok {
				t.Name = s.Name
				out = append(out, t)
			}
			continue
		}
		ips := meshIPs(s, st.Sum.IPs)
		if len(ips) == 0 {
			continue
		}
		ports := map[int]string{}
		if b, err := os.ReadFile(m.snapPath(s.ID)); err == nil {
			var sn Snap
			if json.Unmarshal(b, &sn) == nil {
				for k, v := range sn.Ports {
					proto, ps, _ := strings.Cut(k, "/")
					if proto != "tcp" || !strings.HasSuffix(v, "наружу") {
						continue
					}
					proc, _, _ := strings.Cut(v, ",")
					for _, p := range meshProcs {
						if strings.HasPrefix(strings.ToLower(proc), p) {
							if port, err := strconv.Atoi(ps); err == nil {
								ports[port] = proc
							}
							break
						}
					}
				}
			}
		}
		if len(ports) == 0 {
			ports[nzInt(s.Port, 22)] = "sshd"
		}
		pl := make([]int, 0, len(ports))
		for p := range ports {
			pl = append(pl, p)
		}
		sort.Ints(pl)
		if len(pl) > 8 {
			pl = pl[:8]
		}
		t := meshTarget{ID: s.ID, Name: s.Name}
		for _, ip := range ips {
			for _, p := range pl {
				t.Ports = append(t.Ports, meshPort{Host: ip, Port: p, Label: ports[p]})
			}
		}
		out = append(out, t)
	}
	return out
}

func nzInt(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

func (m *Manager) meshLoop() {
	time.Sleep(3 * time.Minute) // туннели и снимки состояния после запуска
	for {
		m.MeshRound()
		time.Sleep(meshEvery)
	}
}

// MeshRound — один круг замеров со всех источников.
func (m *Manager) MeshRound() {
	mesh.mu.Lock()
	if mesh.running {
		mesh.mu.Unlock()
		return
	}
	mesh.running = true
	mesh.mu.Unlock()
	defer func() { mesh.mu.Lock(); mesh.running = false; mesh.mu.Unlock() }()

	targets := m.meshTargets()
	res := map[string]map[string]ProbeRes{} // источник → host:port → результат
	var rmu sync.Mutex
	var wg sync.WaitGroup
	// сам хаб
	wg.Add(1)
	go func() {
		defer wg.Done()
		r := map[string]ProbeRes{}
		var all []meshPort
		v6 := hubV6()
		for _, t := range targets {
			for _, p := range t.Ports {
				if v6 || !strings.Contains(p.Host, ":") {
					all = append(all, p)
				}
			}
		}
		for k, v := range localProbe(all) {
			r[k] = v
		}
		rmu.Lock()
		res["hub"] = r
		rmu.Unlock()
	}()
	for _, s := range m.store.List() {
		srv, _, why := m.onlineNode(s.ID, "probe")
		if why != "" {
			continue
		}
		var req []map[string]any
		srcV6 := false
		if n := m.node(s.ID); n != nil {
			if st := n.Status(s, agentVersion()); st.Sum != nil {
				srcV6 = hasV6(st.Sum.IPs)
			}
		}
		for _, t := range targets {
			if t.ID == s.ID {
				continue
			}
			for _, p := range t.Ports {
				if strings.Contains(p.Host, ":") && !srcV6 {
					continue
				}
				req = append(req, map[string]any{"host": p.Host, "port": p.Port, "tls": true})
			}
		}
		wg.Add(1)
		go func(srv Server, req []map[string]any) {
			defer wg.Done()
			var r struct{ Results []ProbeRes }
			if err := m.agentPost(srv, "/api/probe", map[string]any{"targets": req, "timeout": 4000}, &r); err != nil {
				return
			}
			mp := map[string]ProbeRes{}
			for _, x := range r.Results {
				mp[net.JoinHostPort(x.Host, strconv.Itoa(x.Port))] = x
			}
			rmu.Lock()
			res[srv.ID] = mp
			rmu.Unlock()
		}(srv, req)
	}
	wg.Wait()
	m.meshApply(targets, res)
}

type ProbeRes struct {
	Host string  `json:"host"`
	Port int     `json:"port"`
	Ms   float64 `json:"ms"`
	Err  string  `json:"err,omitempty"`
	TLS  string  `json:"tls,omitempty"` // ok / notls / cut (агент 1.0.17+)
}

// hubTLS — то же, что у агента: после TCP отправить ClientHello и посмотреть, ответит ли сервер
func hubTLS(c net.Conn) string {
	c.SetDeadline(time.Now().Add(4 * time.Second))
	tc := tls.Client(c, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12})
	err := tc.Handshake()
	if err == nil {
		return "ok"
	}
	s := err.Error()
	var ae tls.AlertError
	var re tls.RecordHeaderError
	switch {
	case errors.As(err, &ae), strings.Contains(s, "remote error"), strings.Contains(s, "certificate"), strings.Contains(s, "protocol version"):
		return "ok"
	case errors.As(err, &re), strings.Contains(s, "does not look like a TLS"), strings.Contains(s, "first record"):
		return "notls"
	}
	return "cut"
}

func localProbe(ports []meshPort) map[string]ProbeRes {
	out := map[string]ProbeRes{}
	var mu sync.Mutex
	sem := make(chan struct{}, 32)
	var wg sync.WaitGroup
	for _, p := range ports {
		wg.Add(1)
		go func(p meshPort) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			k := net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
			r := ProbeRes{Host: p.Host, Port: p.Port}
			start := time.Now()
			c, err := net.DialTimeout("tcp", k, 4*time.Second)
			if err != nil {
				r.Err = "timeout"
				if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
					r.Err = err.Error()
					if strings.Contains(r.Err, "refused") {
						r.Err = "refused"
					}
				}
			} else {
				r.Ms = float64(time.Since(start).Microseconds())/1000 + 0.001
				r.TLS = hubTLS(c)
				c.Close()
			}
			mu.Lock()
			out[k] = r
			mu.Unlock()
		}(p)
	}
	wg.Wait()
	return out
}

// meshApply — записать результаты круга, обновить историю, найти блокировки.
func (m *Manager) meshApply(targets []meshTarget, res map[string]map[string]ProbeRes) {
	name := map[string]string{"hub": "хаба"}
	for _, s := range m.store.List() {
		name[s.ID] = s.Name
	}
	owner := map[string]meshTarget{}
	label := map[string]string{}
	for _, t := range targets {
		for _, p := range t.Ports {
			k := net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
			owner[k] = t
			label[k] = p.Label
		}
	}
	type alert struct{ id, level, text string }
	var alerts []alert
	mesh.mu.Lock()
	mesh.T = meshNow().UnixMilli()
	mesh.Targets = targets
	// трафик этого компьютера к серверам идёт через его VPN-клиент (маршрут через utun/tun/wg) —
	// тогда строка хаба показывает путь через VPN, а «обрыв TLS» с неё — не блокировка
	if len(res["hub"]) > 0 {
		via, all := 0, 0
		seen := map[string]bool{}
		for k := range res["hub"] {
			h, _, _ := net.SplitHostPort(k)
			if seen[h] {
				continue
			}
			seen[h] = true
			all++
			if viaTunnel(h) {
				via++
			}
		}
		mesh.hubTun = all > 0 && via*2 >= all
	}
	// TLS: порт, который хоть откуда-то ответил на TLS, «TLS-порт»; обрыв TLS на нём — недоступность
	for src, r := range res {
		for k, x := range r {
			if x.TLS == "ok" && !(src == "hub" && mesh.hubTun) {
				mesh.tls[k] = mesh.T
			}
		}
	}
	for src, r := range res {
		if src == "hub" && mesh.hubTun {
			continue
		}
		for k, x := range r {
			if x.Ms > 0 && x.TLS == "cut" && mesh.T-mesh.tls[k] < 7*24*3600e3 {
				x.Ms, x.Err = 0, "tls-cut"
				r[k] = x
			}
		}
	}
	okFrom := map[string]int{}
	for _, r := range res {
		for k, x := range r {
			if x.Ms > 0 {
				okFrom[k]++
			}
		}
	}
	for src, r := range res {
		pm := mesh.pairs[src]
		if pm == nil {
			pm = map[string]*meshPair{}
			mesh.pairs[src] = pm
		}
		for k, x := range r {
			p := pm[k]
			if p == nil {
				p = &meshPair{}
				pm[k] = p
			}
			ok := x.Ms > 0
			p.Ms, p.Err = x.Ms, x.Err
			p.hist = append(p.hist, ok)
			if len(p.hist) > meshHist {
				p.hist = p.hist[len(p.hist)-meshHist:]
			}
			bad := 0
			for _, h := range p.hist {
				if !h {
					bad++
				}
			}
			p.N, p.Loss = len(p.hist), float64(bad)*100/float64(len(p.hist))
			t := owner[k]
			what := fmt.Sprintf("%s %s (%s)", t.Name, k, label[k])
			if ok {
				p.everOK = true
				if p.alerted {
					alerts = append(alerts, alert{t.ID, "ok", fmt.Sprintf("связность: %s снова открывается с %s", what, name[src])})
				}
				p.fails, p.alerted, p.failAt = 0, false, 0
				continue
			}
			p.fails++
			if p.fails == 1 {
				p.failAt = mesh.T
			}
			// не меньше 3 неудач подряд за 9+ минут (обычные раунды раз в 5): ручные перепроверки подряд не поднимают тревогу
			if !p.alerted && !strings.HasPrefix(k, "[") && p.fails >= meshFails && mesh.T-p.failAt >= 9*60e3 && p.everOK && okFrom[k]-okHub(res, k) > 0 {
				p.alerted = true
				alerts = append(alerts, alert{t.ID, "warn", fmt.Sprintf("связность: %s не открывается с %s (%s), а с других открывается — похоже на блокировку", what, name[src], meshWhy(x.Err))})
			}
		}
	}
	// порт не открывается ни с одного источника
	for k, t := range owner {
		everOK, minFails, lastFailAt := false, 1<<30, int64(0)
		for _, pm := range mesh.pairs {
			if p := pm[k]; p != nil {
				everOK = everOK || p.everOK
				if p.fails < minFails {
					minFails = p.fails
				}
				lastFailAt = max(lastFailAt, p.failAt)
			}
		}
		if minFails == 1<<30 {
			continue
		}
		what := fmt.Sprintf("%s %s (%s)", t.Name, k, label[k])
		if okFrom[k] == 0 && !strings.HasPrefix(k, "[") && minFails >= meshFails && mesh.T-lastFailAt >= 9*60e3 && everOK && !mesh.down[k] {
			mesh.down[k] = true
			alerts = append(alerts, alert{t.ID, "err", "связность: " + what + " не открывается ни с одного сервера — сервис остановлен или порт закрыт"})
		} else if okFrom[k] > 0 && mesh.down[k] {
			delete(mesh.down, k)
			alerts = append(alerts, alert{t.ID, "ok", "связность: " + what + " снова открывается"})
		}
	}
	// инциденты: «сервер не открывается с источника» — один на пару серверов, с портами;
	// «порт не открывается ни с одного» — один на порт
	type grp struct {
		src, tgt string
		ports    []string
		labels   []string
		why      map[string]int
		badIP    map[string]bool
		okIP     map[string]bool
	}
	groups := map[string]*grp{}
	for src, pm := range mesh.pairs {
		for k, p := range pm {
			if !p.alerted {
				continue
			}
			t := owner[k]
			key := "mesh:" + src + ">" + t.ID
			g := groups[key]
			if g == nil {
				g = &grp{src: src, tgt: t.ID, why: map[string]int{}, badIP: map[string]bool{}, okIP: map[string]bool{}}
				groups[key] = g
			}
			host, port, _ := net.SplitHostPort(k)
			if !slices.Contains(g.ports, port) {
				g.ports = append(g.ports, port)
				g.labels = append(g.labels, label[k]+" "+port)
			}
			g.why[p.Err]++
			g.badIP[host] = true
			// тот же порт на другом адресе сервера с этого источника открывается?
			for _, x := range t.Ports {
				if x.Host != host && strconv.Itoa(x.Port) == port {
					if q := pm[net.JoinHostPort(x.Host, port)]; q != nil && q.Ms > 0 {
						g.okIP[x.Host] = true
					}
				}
			}
		}
	}
	downs := map[string]string{}
	for k := range mesh.down {
		downs[k] = owner[k].ID
	}
	mesh.save()
	mesh.mu.Unlock()
	for _, a := range alerts {
		m.event(a.id, "mesh", a.level, a.text)
	}
	if m.notify == nil {
		return
	}
	on := m.notify.Settings().Rules["mesh"].On
	specs := map[string]incSpec{}
	if on {
		for key, g := range groups {
			sort.Strings(g.ports)
			sort.Strings(g.labels)
			why, wn := "", 0
			for e, c := range g.why {
				if c > wn {
					why, wn = e, c
				}
			}
			ipNote := ""
			if len(g.okIP) > 0 {
				bad, ok := slices.Sorted(maps.Keys(g.badIP)), slices.Sorted(maps.Keys(g.okIP))
				ipNote = "\nпохоже, забанен адрес " + strings.Join(bad, ", ") + " — через " + strings.Join(ok, ", ") + " с " + html.EscapeString(name[g.src]) + " открывается"
			}
			specs[key] = incSpec{server: g.tgt, rule: "mesh", level: "warn",
				text: "<b>" + html.EscapeString(name[g.tgt]) + "</b>: не открывается с " + html.EscapeString(name[g.src]) + " — " + html.EscapeString(strings.Join(g.labels, ", ")) + ", с других открывается — похоже на блокировку" + ipNote + "\n<i>" + html.EscapeString(meshWhy(why)) + "</i>",
				meta: map[string]string{"ports": strings.Join(g.ports, ","), "src": name[g.src], "srcId": g.src, "why": why}}
		}
		for k, id := range downs {
			specs["meshdown:"+k] = incSpec{server: id, rule: "meshdown", level: "err",
				text: "<b>" + html.EscapeString(name[id]) + "</b>: " + html.EscapeString(label[k]) + " (порт " + k[strings.LastIndex(k, ":")+1:] + ") не открывается ни с одного сервера — сервис остановлен или порт закрыт"}
		}
	}
	now := time.Now()
	m.notify.syncIncidents("mesh", specs, now)
	m.notify.incTick(now)
}

func (m *Manager) meshJSON() map[string]any {
	mesh.mu.Lock()
	defer mesh.mu.Unlock()
	src := []map[string]string{{"id": "hub", "name": "этот компьютер (хаб)"}}
	byID := map[string]meshTarget{}
	for _, t := range mesh.Targets {
		byID[t.ID] = t
	}
	var targets []meshTarget
	for _, s := range m.store.List() {
		if s.Disabled {
			continue
		}
		// все серверы — и строкой, и столбцом, в общем порядке; кого ещё не проверяли — «?»
		src = append(src, map[string]string{"id": s.ID, "name": s.Name})
		t, ok := byID[s.ID]
		if !ok {
			t = meshTarget{ID: s.ID, Name: s.Name, Ports: []meshPort{}}
		}
		targets = append(targets, t)
	}
	cells := map[string]map[string]*meshPair{}
	for s, pm := range mesh.pairs {
		cells[s] = pm
	}
	// порт ни разу не открылся ни с одного сервера, но открывается с хаба — его файрвол пускает только
	// отдельные адреса; это не проблема связности, такие порты в ячейках не учитываем
	restricted := map[string]bool{}
	for _, t := range mesh.Targets {
		for _, p := range t.Ports {
			k := net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
			srvOK, srvN := false, 0
			for s, pm := range mesh.pairs {
				if q := pm[k]; q != nil && s != "hub" {
					srvN++
					srvOK = srvOK || q.everOK
				}
			}
			if hp := mesh.pairs["hub"][k]; hp != nil && hp.everOK && srvN > 0 && !srvOK {
				restricted[k] = true
			}
		}
	}
	b, _ := json.Marshal(map[string]any{"t": mesh.T, "running": mesh.running, "sources": src, "targets": targets, "cells": cells, "restricted": restricted, "tls": mesh.tls, "hubTun": mesh.hubTun})
	var out map[string]any
	json.Unmarshal(b, &out)
	return out
}

// okHub — 1, если порт открылся с хаба (для «с других открывается» считаем только серверы:
// хаб часто ходит через VPN и видит то, что серверам закрыто)
func okHub(res map[string]map[string]ProbeRes, k string) int {
	if x, ok := res["hub"][k]; ok && x.Ms > 0 {
		return 1
	}
	return 0
}

// viaTunnel — уходит ли пакет к ip через туннельный интерфейс этого компьютера (VPN-клиент)
func viaTunnel(ip string) bool {
	c, err := net.Dial("udp", net.JoinHostPort(ip, "443")) // UDP «подключение» ничего не отправляет — только выбирает маршрут
	if err != nil {
		return false
	}
	local := c.LocalAddr().(*net.UDPAddr).IP
	c.Close()
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(local) {
				nm := strings.ToLower(i.Name)
				for _, p := range []string{"utun", "tun", "tap", "wg", "ppp", "ipsec", "wintun", "nordlynx", "proton", "mullvad"} {
					if strings.HasPrefix(nm, p) {
						return true
					}
				}
				return false
			}
		}
	}
	return false
}

// meshNow — часы раундов (в тестах подменяются)
var meshNow = time.Now

// meshIPs — внешние адреса сервера для проверки связности: все IPv4 (до 4), один IPv6
// и адрес из настроек подключения, если его нет на интерфейсах (сервер за NAT)
func meshIPs(s Server, list []SrvIP) []string {
	var v4, v6 []string
	seen := map[string]bool{}
	addIP := func(ip string, isV6 bool) {
		if seen[ip] {
			return
		}
		seen[ip] = true
		if isV6 {
			v6 = append(v6, ip)
		} else {
			v4 = append(v4, ip)
		}
	}
	for _, ip := range list {
		if ip.Public {
			addIP(ip.IP, ip.V6)
		}
	}
	if ip := net.ParseIP(s.Host); ip != nil && pubIP(ip) {
		addIP(ip.String(), ip.To4() == nil)
	} else if ip == nil && s.Host != "" {
		if addrs, err := net.LookupHost(s.Host); err == nil {
			for _, a := range addrs {
				if ip := net.ParseIP(a); ip != nil && pubIP(ip) && ip.To4() != nil {
					addIP(ip.String(), false)
				}
			}
		}
	}
	if len(v4) > 4 {
		v4 = v4[:4]
	}
	if len(v6) > 1 {
		v6 = v6[:1]
	}
	return append(v4, v6...)
}

func pubIP(ip net.IP) bool {
	return !(ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast() ||
		(ip.To4() != nil && ip.To4()[0] == 100 && ip.To4()[1]&0xc0 == 64)) // 100.64/10 — CGNAT
}

// hasV6 — у источника есть внешний IPv6 (иначе IPv6-адреса с него не проверяем)
func hasV6(list []SrvIP) bool {
	for _, ip := range list {
		if ip.Public && ip.V6 {
			return true
		}
	}
	return false
}

// hubV6 — есть ли у этого компьютера маршрут в IPv6-интернет
func hubV6() bool {
	c, err := net.DialTimeout("udp6", "[2001:4860:4860::8888]:53", 2*time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// сохранённое состояние связности (mesh.json)
type meshDiskPair struct {
	Ms      float64 `json:"ms"`
	Err     string  `json:"err,omitempty"`
	Loss    float64 `json:"loss"`
	N       int     `json:"n"`
	Hist    []bool  `json:"hist,omitempty"`
	Fails   int     `json:"fails,omitempty"`
	FailAt  int64   `json:"failAt,omitempty"`
	EverOK  bool    `json:"everOK,omitempty"`
	Alerted bool    `json:"alerted,omitempty"`
}

type meshDisk struct {
	T       int64                              `json:"t"`
	Targets []meshTarget                       `json:"targets"`
	Pairs   map[string]map[string]meshDiskPair `json:"pairs"`
	Down    map[string]bool                    `json:"down,omitempty"`
	HubTun  bool                               `json:"hubTun,omitempty"`
	TLS     map[string]int64                   `json:"tls,omitempty"`
}

// save — под mesh.mu
func (ms *meshState) save() {
	if ms.path == "" {
		return
	}
	d := meshDisk{T: ms.T, Targets: ms.Targets, Pairs: map[string]map[string]meshDiskPair{}, Down: ms.down, HubTun: ms.hubTun, TLS: ms.tls}
	for src, pm := range ms.pairs {
		o := map[string]meshDiskPair{}
		for k, p := range pm {
			o[k] = meshDiskPair{p.Ms, p.Err, p.Loss, p.N, p.hist, p.fails, p.failAt, p.everOK, p.alerted}
		}
		d.Pairs[src] = o
	}
	b, err := json.Marshal(d)
	if err != nil {
		return
	}
	tmp := ms.path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, ms.path)
	}
}

// meshLoad — поднять связность с диска при запуске хаба
func meshLoad(dir string) {
	mesh.mu.Lock()
	defer mesh.mu.Unlock()
	mesh.path = filepath.Join(dir, "mesh.json")
	b, err := os.ReadFile(mesh.path)
	if err != nil {
		return
	}
	var d meshDisk
	if json.Unmarshal(b, &d) != nil {
		return
	}
	mesh.T, mesh.Targets, mesh.hubTun = d.T, d.Targets, d.HubTun
	if d.Down != nil {
		mesh.down = d.Down
	}
	if d.TLS != nil {
		mesh.tls = d.TLS
	}
	for src, pm := range d.Pairs {
		o := map[string]*meshPair{}
		for k, p := range pm {
			o[k] = &meshPair{Ms: p.Ms, Err: p.Err, Loss: p.Loss, N: p.N, hist: p.Hist, fails: p.Fails, failAt: p.FailAt, everOK: p.EverOK, alerted: p.Alerted}
		}
		mesh.pairs[src] = o
	}
}

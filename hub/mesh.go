package main

// Связность VPN: каждый сервер (и сам хаб) раз в 5 минут пробует TCP-подключение к VPN- и SSH-портам
// остальных серверов. Матрица «откуда → куда» и история за сутки. Если порт перестал открываться
// с одного источника, а с других открывается — похоже на блокировку (провайдер/ТСПУ): событие и Telegram.

import (
	"encoding/json"
	"fmt"
	"html"
	"net"
	"os"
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
	everOK  bool
	alerted bool
}

type meshState struct {
	mu      sync.Mutex
	T       int64
	Targets []meshTarget
	pairs   map[string]map[string]*meshPair // источник → «host:port» → пара
	down    map[string]bool                 // «host:port» не открывается ни откуда (уже сообщили)
	running bool
}

var mesh = &meshState{pairs: map[string]map[string]*meshPair{}, down: map[string]bool{}}

// портовые процессы, которые относятся к VPN/прокси и входу на сервер
var meshProcs = []string{"sshd", "xray", "x-ui", "sing-box", "hysteria", "tuic", "caddy", "nginx", "haproxy", "socat", "openflux",
	"mtg", "mtproto", "3proxy", "ocserv", "trojan", "v2ray", "openvpn", "naive", "brook", "gost", "shadowsocks", "ss-server", "realm"}

func (m *Manager) meshTargets() []meshTarget {
	av := agentVersion()
	var out []meshTarget
	for _, s := range m.store.List() {
		n := m.node(s.ID)
		if n == nil || s.Disabled {
			continue
		}
		st := n.Status(s, av)
		if st.Sum == nil {
			continue
		}
		var ips []string
		for _, ip := range st.Sum.IPs {
			if ip.Public && !ip.V6 {
				ips = append(ips, ip.IP)
			}
		}
		if len(ips) == 0 {
			continue
		}
		if len(ips) > 3 {
			ips = ips[:3]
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
		for _, t := range targets {
			all = append(all, t.Ports...)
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
		for _, t := range targets {
			if t.ID == s.ID {
				continue
			}
			for _, p := range t.Ports {
				req = append(req, map[string]any{"host": p.Host, "port": p.Port})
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
	mesh.T = time.Now().UnixMilli()
	mesh.Targets = targets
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
				p.fails, p.alerted = 0, false
				continue
			}
			p.fails++
			if p.fails == meshFails && p.everOK && okFrom[k]-okHub(res, k) > 0 {
				p.alerted = true
				alerts = append(alerts, alert{t.ID, "warn", fmt.Sprintf("связность: %s не открывается с %s (%s), а с других открывается — похоже на блокировку", what, name[src], x.Err)})
			}
		}
	}
	// порт не открывается ни с одного источника
	for k, t := range owner {
		everOK, minFails := false, 1<<30
		for _, pm := range mesh.pairs {
			if p := pm[k]; p != nil {
				everOK = everOK || p.everOK
				if p.fails < minFails {
					minFails = p.fails
				}
			}
		}
		if minFails == 1<<30 {
			continue
		}
		what := fmt.Sprintf("%s %s (%s)", t.Name, k, label[k])
		if okFrom[k] == 0 && minFails >= meshFails && everOK && !mesh.down[k] {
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
				g = &grp{src: src, tgt: t.ID}
				groups[key] = g
			}
			_, port, _ := net.SplitHostPort(k)
			g.ports = append(g.ports, port)
			g.labels = append(g.labels, label[k]+" "+port)
		}
	}
	downs := map[string]string{}
	for k := range mesh.down {
		downs[k] = owner[k].ID
	}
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
			specs[key] = incSpec{server: g.tgt, rule: "mesh", level: "warn",
				text: "<b>" + html.EscapeString(name[g.tgt]) + "</b>: не открывается с " + html.EscapeString(name[g.src]) + " — " + html.EscapeString(strings.Join(g.labels, ", ")) + ", с других открывается — похоже на блокировку",
				meta: map[string]string{"ports": strings.Join(g.ports, ","), "src": name[g.src]}}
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
	for _, s := range m.store.List() {
		if _, ok := mesh.pairs[s.ID]; ok {
			src = append(src, map[string]string{"id": s.ID, "name": s.Name})
		}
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
	b, _ := json.Marshal(map[string]any{"t": mesh.T, "running": mesh.running, "sources": src, "targets": mesh.Targets, "cells": cells, "restricted": restricted})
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

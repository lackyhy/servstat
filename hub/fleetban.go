package main

// Общий бан на весь парк: адрес, который fail2ban забанил на одном сервере, раз в 2 минуты банится
// и на остальных (в jail sshd). Берутся только баны из jail-ов про SSH (sshd, recidive): 3x-ipl банит
// своих же клиентов VPN за превышение лимита IP — такое разносить нельзя. Выключено по умолчанию.
// Не банятся: адреса серверов парка, частные и служебные сети, адреса открытых SSH-сессий (это проверяет сам агент).

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type fbLog struct {
	T    int64  `json:"t"`
	IP   string `json:"ip"`
	From string `json:"from"` // где забанил сам fail2ban
	To   string `json:"to"`
	Err  string `json:"err,omitempty"`
}

var fban = struct {
	sync.Mutex
	path   string
	On     bool             `json:"on"`
	Placed map[string]int64 `json:"placed"` // «id ip» → когда мы поставили бан (чтобы не считать его исходным)
	Log    []fbLog          `json:"log"`
	last   int64
	shared int
}{Placed: map[string]int64{}}

func fbanInit(dir string) {
	fban.path = filepath.Join(dir, "fleetban.json")
	if b, err := os.ReadFile(fban.path); err == nil {
		json.Unmarshal(b, &fban)
		if fban.Placed == nil {
			fban.Placed = map[string]int64{}
		}
	}
}

func fbanSave() {
	b, _ := json.Marshal(map[string]any{"on": fban.On, "placed": fban.Placed, "log": fban.Log})
	tmp := fban.path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, fban.path)
	}
}

// fbanJail — бан из этого jail можно разносить: попытки входа по SSH
func fbanJail(j string) bool {
	j = strings.ToLower(j)
	return strings.Contains(j, "ssh") || j == "recidive"
}

func fbanSkip(ip string, own map[string]bool) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		if p, err := netip.ParsePrefix(ip); err == nil {
			a = p.Addr()
		} else {
			return true
		}
	}
	return own[a.String()] || !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback()
}

type f2bView struct {
	Available bool `json:"available"`
	Running   bool `json:"running"`
	Jails     []struct {
		Name string `json:"name"`
	} `json:"jails"`
	Banned []struct {
		IP   string `json:"ip"`
		Jail string `json:"jail"`
		At   int64  `json:"at"`
	} `json:"banned"`
}

func (m *Manager) fbanRound() {
	own := map[string]bool{}
	for _, s := range m.store.List() {
		if n := m.node(s.ID); n != nil {
			n.mu.Lock()
			for _, ip := range n.serverAddrs() {
				own[ip] = true
			}
			if n.sum != nil {
				for _, ip := range n.sum.IPs {
					own[ip.IP] = true
				}
			}
			n.mu.Unlock()
		}
	}
	type srvF struct {
		s      Server
		jail   string
		banned map[string]bool // все баны сервера
		origin map[string]bool // баны из jail-ов про SSH
	}
	var srvs []*srvF
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, s := range m.store.List() {
		if s.Disabled {
			continue
		}
		wg.Add(1)
		go func(s Server) {
			defer wg.Done()
			srv, _, why := m.onlineNode(s.ID, "history")
			if why != "" {
				return
			}
			var v f2bView
			if m.agentGetT(srv, "/api/fail2ban", &v, 30*time.Second) != nil || !v.Available || !v.Running {
				return
			}
			x := &srvF{s: srv, banned: map[string]bool{}, origin: map[string]bool{}}
			for _, j := range v.Jails {
				if j.Name == "sshd" || x.jail == "" && strings.Contains(j.Name, "ssh") {
					x.jail = j.Name
				}
			}
			if x.jail == "" {
				return // нет jail для SSH — сюда не разносим и отсюда не берём
			}
			for _, b := range v.Banned {
				x.banned[b.IP] = true
				if fbanJail(b.Jail) {
					x.origin[b.IP] = true
				}
			}
			mu.Lock()
			srvs = append(srvs, x)
			mu.Unlock()
		}(s)
	}
	wg.Wait()
	// исходные баны: поставлены самим fail2ban, а не нами
	fban.Lock()
	origin := map[string]string{} // ip → имя сервера
	for _, x := range srvs {
		for ip := range x.origin {
			if fban.Placed[x.s.ID+" "+ip] == 0 && !fbanSkip(ip, own) {
				if _, ok := origin[ip]; !ok {
					origin[ip] = x.s.Name
				}
			}
		}
	}
	// наши баны, которые на сервере уже истекли, — забываем
	for k := range fban.Placed {
		if time.Since(time.UnixMilli(fban.Placed[k])) > 30*24*time.Hour {
			delete(fban.Placed, k)
		}
	}
	fban.Unlock()
	ips := make([]string, 0, len(origin))
	for ip := range origin {
		ips = append(ips, ip)
	}
	sort.Strings(ips)
	placed := 0
	for _, ip := range ips {
		for _, x := range srvs {
			if x.banned[ip] || placed >= 300 {
				continue
			}
			body, _ := json.Marshal(map[string]any{"action": "ban", "jail": x.jail, "ip": ip})
			resp, err := agentRaw(x.s, "/api/fail2ban", body, 20*time.Second)
			e := ""
			if err != nil {
				e = err.Error()
			} else {
				var r struct{ Error string }
				json.NewDecoder(resp.Body).Decode(&r)
				resp.Body.Close()
				if resp.StatusCode != 200 {
					e = firstNonEmpty(r.Error, resp.Status)
				}
			}
			now := time.Now().UnixMilli()
			fban.Lock()
			if e == "" {
				fban.Placed[x.s.ID+" "+ip] = now
				placed++
			}
			fban.Log = append(fban.Log, fbLog{T: now, IP: ip, From: origin[ip], To: x.s.Name, Err: e})
			if len(fban.Log) > 300 {
				fban.Log = fban.Log[len(fban.Log)-300:]
			}
			fban.Unlock()
		}
	}
	if placed > 0 {
		m.event("", "f2b", "info", fmt.Sprintf("общий бан: %d адресов разнесено по серверам (%d банов)", len(ips), placed))
	}
	fban.Lock()
	fban.last, fban.shared = time.Now().UnixMilli(), len(origin)
	fbanSave()
	fban.Unlock()
}

func (m *Manager) fbanLoop() {
	time.Sleep(3 * time.Minute)
	for {
		fban.Lock()
		on := fban.On
		fban.Unlock()
		if on {
			m.fbanRound()
		}
		time.Sleep(2 * time.Minute)
	}
}

func (a *API) fbanRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fleetban", func(w http.ResponseWriter, r *http.Request) {
		fban.Lock()
		defer fban.Unlock()
		log := fban.Log
		if len(log) > 100 {
			log = log[len(log)-100:]
		}
		writeJSON(w, map[string]any{"on": fban.On, "last": fban.last, "shared": fban.shared, "placed": len(fban.Placed), "log": log})
	})
	mux.HandleFunc("POST /api/fleetban", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			On bool `json:"on"`
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		fban.Lock()
		fban.On = q.On
		fbanSave()
		fban.Unlock()
		if q.On {
			go a.m.fbanRound()
		}
		writeJSON(w, map[string]any{"ok": true})
	})
}

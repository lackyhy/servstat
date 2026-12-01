package main

// Xray / 3x-ui: входящие, клиенты, кто онлайн и с каких IP, трафик по пользователям.
// Онлайн и IP — через API самого xray (`xray api …`, порт из его конфига),
// накопленный трафик — из базы 3x-ui (она сбрасывает счётчики xray каждые ~10 с),
// трафик по дням — снимки этих счётчиков, которые агент делает сам.

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const xuiDB = "/etc/x-ui/x-ui.db"

type XrayDays struct {
	Last uint64     `json:"last"` // up+down на момент прошлого снимка
	Days []DayUsage `json:"days"` // Rx = down, Tx = up
}

type XrayUser struct {
	Email      string           `json:"email"`
	Inbounds   []string         `json:"inbounds"`
	Enable     bool             `json:"enable"`
	Up         uint64           `json:"up"`
	Down       uint64           `json:"down"`
	Total      uint64           `json:"total"`  // лимит, 0 — без лимита
	Expiry     int64            `json:"expiry"` // мс, 0 — бессрочно
	LastOnline int64            `json:"lastOnline,omitempty"`
	Online     bool             `json:"online"`
	Sessions   int              `json:"sessions,omitempty"`
	IPs        map[string]int64 `json:"ips,omitempty"` // IP → когда видели (unix)
	Today      uint64           `json:"today"`
	Month      uint64           `json:"month"`
}

type XrayInbound struct {
	Tag      string `json:"tag"`
	Remark   string `json:"remark,omitempty"`
	Protocol string `json:"protocol"`
	Listen   string `json:"listen,omitempty"`
	Port     int    `json:"port"`
	Clients  int    `json:"clients"`
	Enable   bool   `json:"enable"`
	Up       uint64 `json:"up"`
	Down     uint64 `json:"down"`
	Conns    int    `json:"conns"`
	SrcIPs   int    `json:"srcIps"`
}

type XrayReport struct {
	Found    bool          `json:"found"`
	Panel    string        `json:"panel,omitempty"` // 3x-ui / xray
	PID      int           `json:"pid,omitempty"`
	Exe      string        `json:"exe,omitempty"`
	Config   string        `json:"config,omitempty"`
	Version  string        `json:"version,omitempty"`
	APIPort  int           `json:"apiPort,omitempty"`
	Online   int           `json:"online"`
	Users    []XrayUser    `json:"users"`
	Inbounds []XrayInbound `json:"inbounds"`
	Err      string        `json:"err,omitempty"`
	Hint     string        `json:"hint,omitempty"`
	At       int64         `json:"at"`
}

var xrayCache struct {
	sync.Mutex
	r  XrayReport
	at time.Time
}

// Xray — с кэшем на 10 с (команды xray api не бесплатные).
func Xray(socks *SockSnap) XrayReport {
	xrayCache.Lock()
	defer xrayCache.Unlock()
	if time.Since(xrayCache.at) < 10*time.Second && xrayCache.r.At > 0 {
		return xrayCache.r
	}
	xrayCache.r, xrayCache.at = scanXray(socks), time.Now()
	return xrayCache.r
}

func findXray() (pid int, exe, cfg string) {
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		p, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		comm := readStr("/proc/" + e.Name() + "/comm")
		if !strings.HasPrefix(comm, "xray") {
			continue
		}
		exe, _ = os.Readlink("/proc/" + e.Name() + "/exe")
		cwd, _ := os.Readlink("/proc/" + e.Name() + "/cwd")
		b, _ := os.ReadFile("/proc/" + e.Name() + "/cmdline")
		args := strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
		for i, a := range args {
			v := ""
			switch {
			case (a == "-c" || a == "-config" || a == "--config" || a == "run") && i+1 < len(args) && strings.HasSuffix(args[i+1], ".json"):
				v = args[i+1]
			case strings.HasPrefix(a, "-config="), strings.HasPrefix(a, "--config="):
				v = a[strings.Index(a, "=")+1:]
			}
			if v != "" {
				if !filepath.IsAbs(v) {
					v = filepath.Join(cwd, v)
				}
				cfg = v
			}
		}
		if cfg == "" {
			for _, c := range []string{"/usr/local/etc/xray/config.json", "/etc/xray/config.json"} {
				if _, err := os.Stat(c); err == nil {
					cfg = c
					break
				}
			}
		}
		return p, exe, cfg
	}
	return 0, "", ""
}

type xrayCfg struct {
	API *struct {
		Tag string `json:"tag"`
	} `json:"api"`
	Inbounds []struct {
		Tag      string `json:"tag"`
		Protocol string `json:"protocol"`
		Listen   string `json:"listen"`
		Port     any    `json:"port"`
		Settings struct {
			Clients []struct {
				Email string `json:"email"`
			} `json:"clients"`
		} `json:"settings"`
	} `json:"inbounds"`
}

func portOf(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(strings.SplitN(x, "-", 2)[0])
		return n
	}
	return 0
}

func scanXray(socks *SockSnap) XrayReport {
	rep := XrayReport{Users: []XrayUser{}, Inbounds: []XrayInbound{}, At: time.Now().UnixMilli()}
	pid, exe, cfgPath := findXray()
	if pid == 0 {
		return rep
	}
	rep.Found, rep.PID, rep.Exe, rep.Config, rep.Panel = true, pid, strings.TrimSuffix(exe, " (deleted)"), cfgPath, "xray"
	if v, err := run(5*time.Second, rep.Exe, "version"); err == nil {
		rep.Version = strings.TrimSpace(strings.SplitN(v, "(", 2)[0])
	}
	var cfg xrayCfg
	if b, err := os.ReadFile(cfgPath); err == nil {
		json.Unmarshal(b, &cfg)
	}
	users := map[string]*XrayUser{}
	user := func(e string) *XrayUser {
		if users[e] == nil {
			users[e] = &XrayUser{Email: e, Enable: true, Inbounds: []string{}}
		}
		return users[e]
	}
	inIdx := map[string]int{}
	for _, in := range cfg.Inbounds {
		port := portOf(in.Port)
		if cfg.API != nil && in.Tag == cfg.API.Tag {
			rep.APIPort = port
			continue
		}
		xi := XrayInbound{Tag: in.Tag, Protocol: in.Protocol, Listen: in.Listen, Port: port, Clients: len(in.Settings.Clients), Enable: true}
		for _, c := range in.Settings.Clients {
			if c.Email != "" {
				u := user(c.Email)
				u.Inbounds = appendUniq(u.Inbounds, in.Tag)
			}
		}
		inIdx[in.Tag] = len(rep.Inbounds)
		rep.Inbounds = append(rep.Inbounds, xi)
	}

	// 3x-ui: накопленный трафик, лимиты, сроки, названия входящих
	if _, err := os.Stat(xuiDB); err == nil {
		rep.Panel = "3x-ui"
		if rows, err := xuiQuery(`select tag, remark, up, down, enable from inbounds`); err == nil {
			for _, r := range rows {
				if len(r) < 5 {
					continue
				}
				if i, ok := inIdx[r[0]]; ok {
					x := &rep.Inbounds[i]
					x.Remark, x.Up, x.Down, x.Enable = stripEmoji(r[1]), atou(r[2]), atou(r[3]), r[4] == "1"
				}
			}
		}
		cols := xuiColumns("client_traffics")
		lo := "0"
		if cols["last_online"] {
			lo = "last_online"
		}
		if rows, err := xuiQuery(`select email, up, down, total, expiry_time, enable, ` + lo + ` from client_traffics`); err == nil {
			for _, r := range rows {
				if len(r) < 7 || r[0] == "" {
					continue
				}
				// у одного email может быть несколько строк (по входящим) — суммируем
				u := user(r[0])
				u.Up += atou(r[1])
				u.Down += atou(r[2])
				u.Total = max(u.Total, atou(r[3]))
				if e := int64(atoi(r[4])); e != 0 && (u.Expiry == 0 || e < u.Expiry) {
					u.Expiry = e
				}
				u.Enable = u.Enable && r[5] == "1"
				u.LastOnline = max(u.LastOnline, int64(atou(r[6])))
			}
		} else {
			rep.Err = "база 3x-ui: " + err.Error()
		}
	}

	// онлайн и IP — у самого xray
	if rep.APIPort > 0 {
		srv := "--server=127.0.0.1:" + strconv.Itoa(rep.APIPort)
		out, err := run(6*time.Second, rep.Exe, "api", "statsgetallonlineusers", srv)
		if err != nil {
			rep.Hint = "xray api statsgetallonlineusers не сработал — нужен Xray 25+ и policy statsUserOnline: true"
		} else {
			var on struct{ Users []string }
			json.Unmarshal([]byte(out), &on)
			for _, n := range on.Users {
				parts := strings.Split(n, ">>>")
				if len(parts) < 2 {
					continue
				}
				u := user(parts[1])
				u.Online = true
				rep.Online++
				if o, err := run(5*time.Second, rep.Exe, "api", "statsonlineiplist", srv, "-email", u.Email); err == nil {
					var ipl struct{ IPs map[string]int64 }
					json.Unmarshal([]byte(o), &ipl)
					u.IPs = ipl.IPs
				}
				if o, err := run(5*time.Second, rep.Exe, "api", "statsonline", srv, "-email", u.Email); err == nil {
					var so struct{ Stat struct{ Value int } }
					json.Unmarshal([]byte(o), &so)
					u.Sessions = so.Stat.Value
				}
			}
		}
		// без 3x-ui: счётчики самого xray (с его запуска)
		if rep.Panel == "xray" {
			if o, err := run(6*time.Second, rep.Exe, "api", "statsquery", srv); err == nil {
				var sq struct {
					Stat []struct {
						Name  string
						Value uint64
					}
				}
				json.Unmarshal([]byte(o), &sq)
				for _, st := range sq.Stat {
					p := strings.Split(st.Name, ">>>")
					if len(p) != 4 {
						continue
					}
					switch {
					case p[0] == "user" && p[3] == "uplink":
						user(p[1]).Up = st.Value
					case p[0] == "user" && p[3] == "downlink":
						user(p[1]).Down = st.Value
					case p[0] == "inbound":
						if i, ok := inIdx[p[1]]; ok {
							if p[3] == "uplink" {
								rep.Inbounds[i].Up = st.Value
							} else {
								rep.Inbounds[i].Down = st.Value
							}
						}
					}
				}
			}
		}
	} else if rep.Hint == "" {
		rep.Hint = "в конфиге xray нет api — онлайн и IP клиентов недоступны"
	}

	// соединения на портах входящих (видно всегда, даже без api)
	for i := range rep.Inbounds {
		x := &rep.Inbounds[i]
		ips := map[string]bool{}
		for _, s := range socks.Socks {
			if s.LPort == x.Port && !s.Listen && s.State == "ESTABLISHED" {
				x.Conns++
				ips[s.Remote] = true
			}
		}
		x.SrcIPs = len(ips)
	}

	// трафик по дням для каждого пользователя
	now := time.Now()
	today, month := now.Format("2006-01-02"), now.Format("2006-01")
	hist.mu.Lock()
	for e, u := range users {
		tot := u.Up + u.Down
		d := hist.Xray[e]
		if d.Last > 0 && tot >= d.Last && tot-d.Last > 0 {
			delta := tot - d.Last
			if n := len(d.Days); n == 0 || d.Days[n-1].D != today {
				d.Days = append(d.Days, DayUsage{D: today})
				if len(d.Days) > 62 {
					d.Days = d.Days[len(d.Days)-62:]
				}
			}
			d.Days[len(d.Days)-1].Rx += delta
			hist.dirty = true
		}
		if d.Last != tot {
			d.Last = tot
			hist.dirty = true
		}
		hist.Xray[e] = d
		for _, x := range d.Days {
			if x.D == today {
				u.Today = x.Rx
			}
			if strings.HasPrefix(x.D, month) {
				u.Month += x.Rx
			}
		}
	}
	hist.mu.Unlock()

	for _, u := range users {
		rep.Users = append(rep.Users, *u)
	}
	sort.Slice(rep.Users, func(i, j int) bool {
		a, b := rep.Users[i], rep.Users[j]
		if a.Online != b.Online {
			return a.Online
		}
		return a.Up+a.Down > b.Up+b.Down
	})
	return rep
}

// xuiQuery — чтение базы 3x-ui через python3/sqlite3 (агент без зависимостей, а база в WAL-режиме).
func xuiQuery(sql string) ([][]string, error) {
	if _, err := os.Stat(xuiDB); err != nil {
		return nil, err
	}
	const py = `import sqlite3,sys,json
c=sqlite3.connect('file:'+sys.argv[1]+'?mode=ro',uri=True,timeout=3)
print(json.dumps([[('' if v is None else str(v)) for v in r] for r in c.execute(sys.argv[2])]))`
	if p, err := exec.LookPath("python3"); err == nil {
		out, err := run(8*time.Second, p, "-c", py, xuiDB, sql)
		if err != nil {
			return nil, err
		}
		var rows [][]string
		if err := json.Unmarshal([]byte(out), &rows); err != nil {
			return nil, err
		}
		return rows, nil
	}
	if p, err := exec.LookPath("sqlite3"); err == nil {
		out, err := run(8*time.Second, p, "-readonly", "-separator", "\x1f", xuiDB, sql)
		if err != nil {
			return nil, err
		}
		var rows [][]string
		for _, l := range splitLines(out) {
			rows = append(rows, strings.Split(l, "\x1f"))
		}
		return rows, nil
	}
	return nil, errors.New("нет python3 или sqlite3 для чтения базы")
}

func xuiColumns(table string) map[string]bool {
	m := map[string]bool{}
	rows, _ := xuiQuery("select name from pragma_table_info('" + table + "')")
	for _, r := range rows {
		if len(r) > 0 {
			m[r[0]] = true
		}
	}
	return m
}

// stripEmoji — флаги и эмодзи из названий входящих 3x-ui (интерфейс без эмодзи).
func stripEmoji(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 0x1F000 || (r >= 0x2600 && r <= 0x27BF) || r == 0xFE0F || r == 0x200D {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

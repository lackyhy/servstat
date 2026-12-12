package main

// «Что изменилось на сервере»: раз в несколько часов хаб берёт у агента снимок состояния
// (пакеты, порты, сервисы, пользователи, sudo, SSH-ключи, cron, контейнеры, ядро), сравнивает с прошлым
// и пишет разницу в хронологию. Важное для безопасности (новый ключ, пользователь, sudo, cron,
// порт наружу) — ещё и в Telegram.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Snap struct {
	V          int                 `json:"v"` // формат снимка у агента
	T          int64               `json:"t"`
	Kernel     string              `json:"kernel"`
	PkgMgr     string              `json:"pkgMgr,omitempty"`
	Packages   map[string]string   `json:"packages"`
	Ports      map[string]string   `json:"ports"`
	Services   []string            `json:"services"`
	Users      map[string]string   `json:"users"`
	Sudo       []string            `json:"sudo"`
	Keys       map[string]string   `json:"keys"`
	Cron       map[string][]string `json:"cron"`
	Containers map[string]string   `json:"containers"`
}

type change struct {
	Kind  string // pkg, port, service, user, sudo, key, cron, container, kernel
	Level string
	Text  string
	Alert bool // важно для безопасности — в Telegram
}

const snapEvery = 3 * time.Hour

func (m *Manager) snapPath(id string) string {
	return filepath.Join(filepath.Dir(m.pidFile), "snapshots", id+".json")
}

func (m *Manager) snapLoop() {
	time.Sleep(2 * time.Minute)
	for {
		for _, s := range m.store.List() {
			if s.Disabled {
				continue
			}
			p := m.snapPath(s.ID)
			if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) < snapEvery {
				continue
			}
			m.CheckChanges(s.ID)
			if srv, _, why := m.onlineNode(s.ID, "audit"); why == "" {
				if r, err := m.fetchAudit(srv, true); err == nil {
					m.auditDiff(s.ID, r)
				}
			}
		}
		time.Sleep(10 * time.Minute)
	}
}

// CheckChanges — снять снимок и сравнить с прошлым; возвращает найденные изменения.
func (m *Manager) CheckChanges(id string) ([]change, error) {
	s, _, why := m.onlineNode(id, "snapshot")
	if why != "" {
		return nil, fmt.Errorf("%s", why)
	}
	resp, err := (&http.Client{Timeout: 90 * time.Second}).Get(fmt.Sprintf("http://127.0.0.1:%d/api/snapshot", s.LocalPort))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("агент ответил HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	var cur Snap
	if err := json.Unmarshal(raw, &cur); err != nil {
		return nil, err
	}
	p := m.snapPath(id)
	os.MkdirAll(filepath.Dir(p), 0o700)
	var prev *Snap
	if b, err := os.ReadFile(p); err == nil {
		var x Snap
		if json.Unmarshal(b, &x) == nil {
			prev = &x
		}
	}
	os.WriteFile(p, raw, 0o600)
	if prev != nil && prev.V != cur.V {
		m.event(id, "change", "info", "агент стал собирать снимок полнее — новый снимок принят за исходный, изменения считаются от него")
		return nil, nil
	}
	if prev == nil {
		m.event(id, "change", "info", fmt.Sprintf("первый снимок состояния: %d пакетов, %d портов, %d сервисов, %d пользователей, %d SSH-ключей — дальше хаб будет сообщать об изменениях",
			len(cur.Packages), len(cur.Ports), len(cur.Services), len(cur.Users), len(cur.Keys)))
		return nil, nil
	}
	ch := diffSnap(prev, &cur)
	var alerts []string
	for _, c := range ch {
		m.event(id, "change", c.Level, c.Text)
		if c.Alert {
			alerts = append(alerts, c.Text)
		}
	}
	if len(alerts) > 0 && m.notify != nil {
		m.notify.changesAlert(s.Name, alerts)
	}
	return ch, nil
}

func diffSnap(a, b *Snap) []change {
	var out []change
	add := func(kind, level, text string, alert bool) {
		out = append(out, change{kind, level, text, alert})
	}
	if a.Kernel != "" && b.Kernel != "" && a.Kernel != b.Kernel {
		add("kernel", "info", "ядро: "+a.Kernel+" → "+b.Kernel+" (активно после перезагрузки)", false)
	}
	// пакеты — одной-тремя строками, а не сотней событий
	if a.PkgMgr == b.PkgMgr && len(a.Packages) > 0 {
		var upd, ins, del []string
		for n, v := range b.Packages {
			if ov, ok := a.Packages[n]; !ok {
				ins = append(ins, n+" "+v)
			} else if ov != v {
				upd = append(upd, n+" "+ov+" → "+v)
			}
		}
		for n := range a.Packages {
			if _, ok := b.Packages[n]; !ok {
				del = append(del, n)
			}
		}
		if len(upd) > 0 {
			add("pkg", "info", "обновлено пакетов: "+someOf(upd, 8), false)
		}
		if len(ins) > 0 {
			add("pkg", "warn", "установлены пакеты: "+someOf(ins, 10), false)
		}
		if len(del) > 0 {
			add("pkg", "warn", "удалены пакеты: "+someOf(del, 10), false)
		}
	}
	// тот же процесс сменил порт (случайный порт после перезапуска) — одна строка без тревоги
	moved := map[string]bool{}
	for _, k := range sortedKeys(b.Ports) {
		if _, ok := a.Ports[k]; ok {
			continue
		}
		for _, ok2 := range sortedKeys(a.Ports) {
			if _, still := b.Ports[ok2]; !still && !moved[ok2] && a.Ports[ok2] == b.Ports[k] && strings.SplitN(k, "/", 2)[0] == strings.SplitN(ok2, "/", 2)[0] {
				moved[ok2], moved[k] = true, true
				add("port", "info", strings.SplitN(b.Ports[k], ",", 2)[0]+" сменил порт: "+ok2+" → "+k, false)
				break
			}
		}
	}
	for _, k := range sortedKeys(b.Ports) {
		v := b.Ports[k]
		if agentTmpPort(k, v) {
			continue
		}
		ov, ok := a.Ports[k]
		pub := strings.HasSuffix(v, "наружу")
		switch {
		case moved[k]:
		case !ok:
			add("port", map[bool]string{true: "err", false: "warn"}[pub], "открыт порт "+k+" ("+v+")", pub)
		case ov != v && pub && !strings.HasSuffix(ov, "наружу"):
			add("port", "err", "порт "+k+" теперь открыт наружу ("+v+")", true)
		}
	}
	for _, k := range sortedKeys(a.Ports) {
		if _, ok := b.Ports[k]; !ok && !moved[k] && !agentTmpPort(k, a.Ports[k]) {
			add("port", "info", "закрыт порт "+k+" ("+a.Ports[k]+")", false)
		}
	}
	setDiff(a.Services, b.Services, func(x string) { add("service", "warn", "включён автозапуск "+x, false) },
		func(x string) { add("service", "info", "выключен автозапуск "+x, false) })
	for _, u := range sortedKeys(b.Users) {
		if _, ok := a.Users[u]; !ok {
			add("user", "err", "новый пользователь "+u+" ("+b.Users[u]+")", true)
		} else if a.Users[u] != b.Users[u] {
			add("user", "warn", "пользователь "+u+": "+a.Users[u]+" → "+b.Users[u], true)
		}
	}
	for _, u := range sortedKeys(a.Users) {
		if _, ok := b.Users[u]; !ok {
			add("user", "warn", "удалён пользователь "+u, false)
		}
	}
	setDiff(a.Sudo, b.Sudo, func(x string) { add("sudo", "err", x+" получил права sudo", true) },
		func(x string) { add("sudo", "info", x+" больше не в sudo", false) })
	for _, k := range sortedKeys(b.Keys) {
		if _, ok := a.Keys[k]; !ok {
			user, fp, _ := strings.Cut(k, " ")
			add("key", "err", "новый SSH-ключ для "+user+": "+b.Keys[k]+" — "+fp, true)
		}
	}
	for _, k := range sortedKeys(a.Keys) {
		if _, ok := b.Keys[k]; !ok {
			user, _, _ := strings.Cut(k, " ")
			add("key", "warn", "удалён SSH-ключ "+user+": "+a.Keys[k], false)
		}
	}
	for _, f := range sortedKeys(b.Cron) {
		ol, ok := a.Cron[f]
		var plus, minus []string
		setDiff(ol, b.Cron[f], func(x string) { plus = append(plus, x) }, func(x string) { minus = append(minus, x) })
		switch {
		case !ok && len(b.Cron[f]) > 0:
			add("cron", "err", "новый cron "+f+": "+someOf(b.Cron[f], 3), true)
		case len(plus) > 0:
			t := "cron " + f + ": добавлено " + someOf(plus, 3)
			if len(minus) > 0 {
				t += fmt.Sprintf("; убрано строк: %d", len(minus))
			}
			add("cron", "err", t, true)
		case len(minus) > 0:
			add("cron", "info", fmt.Sprintf("cron %s: убрано строк: %d", f, len(minus)), false)
		}
	}
	for _, f := range sortedKeys(a.Cron) {
		if _, ok := b.Cron[f]; !ok && len(a.Cron[f]) > 0 {
			add("cron", "info", "удалён cron "+f, false)
		}
	}
	for _, n := range sortedKeys(b.Containers) {
		if oi, ok := a.Containers[n]; !ok {
			add("container", "warn", "новый контейнер "+n+" ("+b.Containers[n]+")", false)
		} else if oi != b.Containers[n] {
			add("container", "info", "контейнер "+n+": образ "+oi+" → "+b.Containers[n], false)
		}
	}
	for _, n := range sortedKeys(a.Containers) {
		if _, ok := b.Containers[n]; !ok {
			add("container", "info", "удалён контейнер "+n, false)
		}
	}
	return out
}

func setDiff(a, b []string, added, removed func(string)) {
	am, bm := map[string]bool{}, map[string]bool{}
	for _, x := range a {
		am[x] = true
	}
	for _, x := range b {
		bm[x] = true
		if !am[x] {
			added(x)
		}
	}
	for _, x := range a {
		if !bm[x] {
			removed(x)
		}
	}
}

// someOf — «a, b, c и ещё 5» (с общим числом впереди, если список длинный).
func someOf(l []string, n int) string {
	sort.Strings(l)
	if len(l) <= n {
		return strings.Join(l, ", ")
	}
	return fmt.Sprintf("%d: %s и ещё %d", len(l), strings.Join(l[:n], ", "), len(l)-n)
}

// agentTmpPort — временный порт самого агента (приёмник замера скорости живёт до 40 секунд)
func agentTmpPort(k, v string) bool {
	_, ps, _ := strings.Cut(k, "/")
	n, _ := strconv.Atoi(ps)
	return (n >= 32768 || n == speedPort) && strings.HasPrefix(v, "srvagent")
}

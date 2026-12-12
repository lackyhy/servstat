package main

// Сторож: хаб раз в 2 минуты отправляет выбранному серверу настройки бота и список остальных
// серверов с портами, которые с него открываются. Пока хаб присылает — сторож молчит. Хаб пропал
// (компьютер спит) — сторож сам проверяет серверы и пишет в Telegram. В ответ хаб забирает,
// что сторож заметил без него, и кладёт это в события серверов.

import (
	"net"
	"strconv"
	"time"
)

func (m *Manager) sentinelLoop() {
	time.Sleep(90 * time.Second)
	prev := ""
	for {
		set := m.notify.rawSettings()
		id := set.Sentinel
		if !set.Enabled || set.Token == "" || set.ChatID == "" {
			id = ""
		}
		if prev != "" && prev != id { // сторожа сменили или выключили — старому стереть настройки
			if s, _, why := m.onlineNode(prev, "sentinel"); why == "" {
				var r struct{}
				if m.agentPost(s, "/api/sentinel", map[string]any{"token": ""}, &r) == nil {
					prev = ""
				}
			}
		}
		if id != "" {
			if s, _, why := m.onlineNode(id, "sentinel"); why == "" {
				cfg := map[string]any{"token": set.Token, "chat": set.ChatID, "self": s.Name, "awayMin": nzInt(set.SentinelAway, 10),
					"hubGone": set.SentinelHubGone, "targets": m.sentinelTargets(id)}
				var r struct {
					Log []struct {
						T    int64  `json:"t"`
						ID   string `json:"id"`
						Down bool   `json:"down"`
						Text string `json:"text"`
					} `json:"log"`
				}
				if err := m.agentPost(s, "/api/sentinel", cfg, &r); err == nil {
					prev = id
					for _, e := range r.Log {
						lvl := "ok"
						if e.Down {
							lvl = "err"
						}
						if e.ID != "" {
							m.events.addAt(e.ID, e.T, "link", lvl, e.Text)
						}
					}
				}
			}
		}
		time.Sleep(2 * time.Minute)
	}
}

// sentinelTargets — остальные серверы: адрес и порты, которые со сторожа открывались (по матрице связности)
func (m *Manager) sentinelTargets(self string) []map[string]any {
	mesh.mu.Lock()
	defer mesh.mu.Unlock()
	var out []map[string]any
	for _, t := range mesh.Targets {
		if t.ID == self {
			continue
		}
		host, ports := "", []int{}
		for _, p := range t.Ports {
			k := net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
			if pr := mesh.pairs[self][k]; pr != nil && pr.everOK && (host == "" || host == p.Host) && len(ports) < 4 {
				host = p.Host
				ports = append(ports, p.Port)
			}
		}
		if host == "" {
			continue
		}
		name := t.Name
		out = append(out, map[string]any{"id": t.ID, "name": name, "host": host, "ports": ports})
	}
	return out
}

func (n *Notifier) rawSettings() NotifySettings {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.set
}

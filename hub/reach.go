package main

// Доступ к популярным сервисам с каждого сервера (Telegram, YouTube, ChatGPT…): раз в 30 минут,
// с датой, с которой нынешнее состояние держится, и событием при смене.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type reachCell struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	OK    bool    `json:"ok"`
	Stage string  `json:"stage,omitempty"`
	Why   string  `json:"why,omitempty"`
	Code  int     `json:"code,omitempty"`
	Ms    float64 `json:"ms,omitempty"`
	Since int64   `json:"since"` // с какого момента такое состояние
}

type reachRow struct {
	T     int64       `json:"t"`
	Cells []reachCell `json:"cells"`
	Err   string      `json:"err,omitempty"`
}

var reach = struct {
	sync.Mutex
	path    string
	Rows    map[string]*reachRow `json:"rows"`
	running bool
}{Rows: map[string]*reachRow{}}

func reachInit(dir string) {
	reach.path = filepath.Join(dir, "reach.json")
	if b, err := os.ReadFile(reach.path); err == nil {
		json.Unmarshal(b, &reach.Rows)
		if reach.Rows == nil {
			reach.Rows = map[string]*reachRow{}
		}
	}
}

func (m *Manager) reachRun(fresh bool) {
	reach.Lock()
	if reach.running {
		reach.Unlock()
		return
	}
	reach.running = true
	reach.Unlock()
	defer func() { reach.Lock(); reach.running = false; reach.Unlock() }()
	var wg sync.WaitGroup
	for _, s := range m.store.List() {
		if s.Disabled {
			continue
		}
		wg.Add(1)
		go func(s Server) {
			defer wg.Done()
			srv, _, why := m.onlineNode(s.ID, "reach")
			if why != "" {
				return // нет связи — оставляем прошлый результат
			}
			path := "/api/reach"
			if fresh {
				path += "?fresh=1"
			}
			var cells []reachCell
			if err := m.agentGetT(srv, path, &cells, 60*time.Second); err != nil {
				reach.Lock()
				if reach.Rows[s.ID] == nil {
					reach.Rows[s.ID] = &reachRow{}
				}
				reach.Rows[s.ID].Err = err.Error()
				reach.Unlock()
				return
			}
			now := time.Now().UnixMilli()
			reach.Lock()
			prev := map[string]reachCell{}
			if p := reach.Rows[s.ID]; p != nil {
				for _, c := range p.Cells {
					prev[c.ID] = c
				}
			}
			var changes []string
			for i := range cells {
				c := &cells[i]
				p, had := prev[c.ID]
				switch {
				case had && p.OK == c.OK:
					c.Since = p.Since
				default:
					c.Since = now
					if had {
						if c.OK {
							changes = append(changes, c.Name+" снова открывается")
						} else {
							changes = append(changes, c.Name+" перестал открываться: "+c.Why)
						}
					}
				}
			}
			reach.Rows[s.ID] = &reachRow{T: now, Cells: cells}
			reach.Unlock()
			for _, ch := range changes {
				m.event(s.ID, "mesh", "info", ch)
			}
		}(s)
	}
	wg.Wait()
	reach.Lock()
	b, _ := json.Marshal(reach.Rows)
	reach.Unlock()
	tmp := reach.path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, reach.path)
	}
}

func (m *Manager) reachLoop() {
	time.Sleep(2 * time.Minute) // дать подняться туннелям
	for {
		m.reachRun(false)
		time.Sleep(30 * time.Minute)
	}
}

func (a *API) reachRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/reach", func(w http.ResponseWriter, r *http.Request) {
		reach.Lock()
		defer reach.Unlock()
		writeJSON(w, map[string]any{"rows": reach.Rows, "running": reach.running})
	})
	mux.HandleFunc("POST /api/reach", func(w http.ResponseWriter, r *http.Request) {
		reach.Lock()
		busy := reach.running
		reach.Unlock()
		if busy {
			writeErr(w, 409, "проверка уже идёт")
			return
		}
		go a.m.reachRun(true)
		writeJSON(w, map[string]any{"ok": true, "msg": fmt.Sprint("проверяю")})
	})
}

package main

// Действия сразу на многих серверах: команда (через туннель к агенту, без нового SSH) и поиск.
// Каждая отправленная команда пишется в <данные>/commands.log — кто, когда, на какие серверы.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type fleetRun struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Job  string `json:"job,omitempty"`
	Err  string `json:"err,omitempty"`
}

// onlineNode — сервер на связи, и его агент умеет cap.
func (m *Manager) onlineNode(id, cap string) (Server, *Node, string) {
	s, ok := m.store.Get(id)
	if !ok {
		return s, nil, "сервер не найден"
	}
	n := m.node(id)
	if n == nil {
		return s, nil, "нет связи"
	}
	n.mu.Lock()
	fresh := !n.lastOK.IsZero() && time.Since(n.lastOK) < 15*time.Second
	sum := n.sum
	n.mu.Unlock()
	switch {
	case s.Disabled:
		return s, nil, "мониторинг отключён"
	case !fresh:
		return s, nil, "нет связи с агентом"
	case !sum.Has(cap):
		return s, nil, "агент старой версии — обновите агента"
	}
	return s, n, ""
}

func (m *Manager) agentPost(s Server, path string, body any, out any) error {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d%s", s.LocalPort, path), bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agent", "1")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		var e struct{ Error string }
		json.Unmarshal(rb, &e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return fmt.Errorf("%s", e.Error)
	}
	return json.Unmarshal(rb, out)
}

func (m *Manager) FleetExec(ids []string, cmd string, timeout int) []fleetRun {
	runs := make([]fleetRun, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			s, _, why := m.onlineNode(id, "exec")
			runs[i] = fleetRun{ID: id, Name: s.Name}
			if why != "" {
				runs[i].Err = why
				return
			}
			var r struct{ Job string }
			if err := m.agentPost(s, "/api/exec", map[string]any{"cmd": cmd, "timeout": timeout}, &r); err != nil {
				runs[i].Err = err.Error()
				return
			}
			runs[i].Job = r.Job
		}(i, id)
	}
	wg.Wait()
	// журнал отправленных команд
	short := strings.ReplaceAll(cmd, "\n", " ⏎ ")
	if len([]rune(short)) > 200 {
		short = string([]rune(short)[:200]) + "…"
	}
	for _, r := range runs {
		if r.Err != "" {
			m.event(r.ID, "cmd", "err", "команда не запущена ("+r.Err+"): "+short)
		} else {
			m.event(r.ID, "cmd", "info", "выполнена команда: "+short)
		}
	}
	var names []string
	for _, r := range runs {
		st := "ok"
		if r.Err != "" {
			st = "ошибка: " + r.Err
		}
		names = append(names, r.Name+" ("+st+")")
	}
	if f, err := os.OpenFile(filepath.Join(filepath.Dir(m.pidFile), "commands.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintf(f, "%s  [%s]  %s\n", time.Now().Format("2006-01-02 15:04:05"), strings.Join(names, ", "), strings.ReplaceAll(cmd, "\n", " ⏎ "))
		f.Close()
	}
	return runs
}

type searchRes struct {
	ID   string            `json:"id"`
	Name string            `json:"name"`
	Hits []json.RawMessage `json:"hits"`
	Err  string            `json:"err,omitempty"`
}

func (m *Manager) FleetSearch(q string, logs bool) []searchRes {
	list := m.store.List()
	res := make([]searchRes, len(list))
	var wg sync.WaitGroup
	for i, s := range list {
		wg.Add(1)
		go func(i int, s Server) {
			defer wg.Done()
			res[i] = searchRes{ID: s.ID, Name: s.Name, Hits: []json.RawMessage{}}
			_, _, why := m.onlineNode(s.ID, "search")
			if why != "" {
				res[i].Err = why
				return
			}
			u := fmt.Sprintf("http://127.0.0.1:%d/api/search?q=%s", s.LocalPort, urlQuery(q))
			if logs {
				u += "&logs=1"
			}
			resp, err := (&http.Client{Timeout: 25 * time.Second}).Get(u)
			if err != nil {
				res[i].Err = err.Error()
				return
			}
			defer resp.Body.Close()
			var r struct{ Hits []json.RawMessage }
			if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
				res[i].Err = err.Error()
				return
			}
			res[i].Hits = r.Hits
		}(i, s)
	}
	wg.Wait()
	return res
}

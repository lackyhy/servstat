package main

// Аудит безопасности: сводка по всем серверам (агент проверяет сам) и запись в хронологию
// появившихся и исправленных проблем.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

type auditItem struct {
	ID     string `json:"id"`
	Group  string `json:"group"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	Fix    string `json:"fix,omitempty"`
}

type auditReport struct {
	T     int64       `json:"t"`
	Score int         `json:"score"`
	Bad   int         `json:"bad"`
	Warn  int         `json:"warn"`
	Items []auditItem `json:"items"`
}

func (m *Manager) fetchAudit(s Server, fresh bool) (*auditReport, error) {
	u := fmt.Sprintf("http://127.0.0.1:%d/api/audit", s.LocalPort)
	if fresh {
		u += "?fresh=1"
	}
	resp, err := (&http.Client{Timeout: 90 * time.Second}).Get(u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("агент ответил HTTP %d", resp.StatusCode)
	}
	var r auditReport
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return nil, err
	}
	return &r, nil
}

type fleetAudit struct {
	ID     string       `json:"id"`
	Name   string       `json:"name"`
	Report *auditReport `json:"report,omitempty"`
	Err    string       `json:"err,omitempty"`
}

func (m *Manager) FleetAudit(fresh bool) []fleetAudit {
	list := m.store.List()
	out := make([]fleetAudit, len(list))
	var wg sync.WaitGroup
	for i, s := range list {
		out[i] = fleetAudit{ID: s.ID, Name: s.Name}
		if s.Disabled {
			out[i].Err = "отключён"
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			srv, _, why := m.onlineNode(out[i].ID, "audit")
			if why != "" {
				out[i].Err = why
				return
			}
			r, err := m.fetchAudit(srv, fresh)
			if err != nil {
				out[i].Err = err.Error()
				return
			}
			out[i].Report = r
			m.auditDiff(srv.ID, r)
		}(i)
	}
	wg.Wait()
	return out
}

var auditMu sync.Mutex

// auditDiff — новые и исправленные проблемы аудита в хронологию.
func (m *Manager) auditDiff(id string, r *auditReport) {
	auditMu.Lock()
	defer auditMu.Unlock()
	p := strings.TrimSuffix(m.snapPath(id), ".json") + ".audit.json"
	prev := map[string]auditItem{}
	b, err := os.ReadFile(p)
	first := err != nil
	if !first {
		json.Unmarshal(b, &prev)
	}
	cur := map[string]auditItem{}
	for _, it := range r.Items {
		if it.Status == "bad" || it.Status == "warn" {
			cur[it.ID] = it
		}
	}
	nb, _ := json.Marshal(cur)
	os.WriteFile(p, nb, 0o600)
	if first {
		m.event(id, "audit", "info", fmt.Sprintf("аудит безопасности: оценка %d/100, проблем %d, предупреждений %d", r.Score, r.Bad, r.Warn))
		return
	}
	for _, k := range sortedKeys(cur) {
		it := cur[k]
		if old, ok := prev[k]; !ok || old.Status != it.Status {
			lvl := map[string]string{"bad": "err", "warn": "warn"}[it.Status]
			t := "аудит: " + it.Title
			if it.Detail != "" {
				t += " — " + it.Detail
			}
			m.event(id, "audit", lvl, t)
		}
	}
	for _, k := range sortedKeys(prev) {
		if _, ok := cur[k]; !ok {
			m.event(id, "audit", "ok", "аудит: исправлено — "+prev[k].Title)
		}
	}
}

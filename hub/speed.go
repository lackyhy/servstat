package main

// Скорость между серверами (и от этого компьютера до каждого сервера): раз в сутки и по кнопке.
// Сервер-приёмник открывает временный TLS-порт, источник скачивает 4 МБ. Пары — по очереди,
// чтобы замеры не мешали друг другу. Замирание потока после первых килобайт — отдельная отметка:
// так провайдеры режут соединения с зарубежными хостингами.

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

const speedBytes = 4 << 20

type SpeedRes struct {
	T       int64   `json:"t"`
	Mbps    float64 `json:"mbps"`
	TTFB    float64 `json:"ttfb"`
	Bytes   int     `json:"bytes"`
	StallAt int     `json:"stallAt,omitempty"`
	Err     string  `json:"err,omitempty"`
}

type speedStore struct {
	mu       sync.Mutex
	path     string
	T        int64                            `json:"t"`
	Cells    map[string]map[string]*SpeedRes  `json:"cells"` // источник → приёмник
	Hist     map[string]map[string][]SpeedRes `json:"hist"`  // последние 30 замеров пары
	running  bool
	progress string
}

var speeds *speedStore

func newSpeedStore(dir string) *speedStore {
	s := &speedStore{path: filepath.Join(dir, "speed.json"), Cells: map[string]map[string]*SpeedRes{}, Hist: map[string]map[string][]SpeedRes{}}
	if b, err := os.ReadFile(s.path); err == nil {
		json.Unmarshal(b, s)
		if s.Cells == nil {
			s.Cells = map[string]map[string]*SpeedRes{}
		}
		if s.Hist == nil {
			s.Hist = map[string]map[string][]SpeedRes{}
		}
	}
	return s
}

func (s *speedStore) View(m *Manager) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := map[string]string{"hub": "этот компьютер (хаб)"}
	for _, x := range m.store.List() {
		names[x.ID] = x.Name
	}
	b, _ := json.Marshal(map[string]any{"t": s.T, "running": s.running, "progress": s.progress, "cells": s.Cells, "hist": s.Hist, "names": names})
	var out map[string]any
	json.Unmarshal(b, &out)
	return out
}

func (m *Manager) agentPostT(s Server, path string, body any, out any, timeout time.Duration) error {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d%s", s.LocalPort, path), bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agent", "1")
	resp, err := (&http.Client{Timeout: timeout}).Do(req)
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

// hubFetch — то же, что агентский SpeedFetch, но с этого компьютера
func hubFetch(host string, port int, token string) SpeedRes {
	var r SpeedRes
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: 6 * time.Second}, "tcp", net.JoinHostPort(host, strconv.Itoa(port)), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		r.Err = err.Error()
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			r.Err = speedClosed
		}
		return r
	}
	defer c.Close()
	c.Write([]byte(token))
	buf := make([]byte, 64<<10)
	t0 := time.Now()
	for r.Bytes < speedBytes && time.Since(t0) < 30*time.Second {
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, err := c.Read(buf)
		if n > 0 && r.Bytes == 0 {
			r.TTFB = float64(time.Since(t0).Microseconds()) / 1000
		}
		r.Bytes += n
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				r.StallAt, r.Err = r.Bytes, "поток замер"
			} else if err != io.EOF {
				r.Err = err.Error()
			}
			break
		}
	}
	el := time.Since(t0).Seconds()
	if r.StallAt > 0 {
		el -= 5
	}
	if el > 0 && r.Bytes > 0 {
		r.Mbps = float64(r.Bytes) * 8 / el / 1e6
	}
	if r.Bytes >= speedBytes {
		r.Err = ""
	} else if r.Err == "" {
		r.Err = "соединение закрылось раньше"
	}
	return r
}

func speedToken() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// SpeedRound — все пары по очереди
func (m *Manager) SpeedRound() {
	s := speeds
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	s.running = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.running, s.progress = false, ""
		s.T = time.Now().UnixMilli()
		s.save()
		s.mu.Unlock()
	}()

	type node struct {
		srv Server
		ip  string
	}
	var nodes []node
	av := agentVersion()
	for _, x := range m.store.List() {
		srv, n, why := m.onlineNode(x.ID, "speed")
		if why != "" {
			continue
		}
		st := n.Status(srv, av)
		for _, ip := range st.Sum.IPs {
			if ip.Public && !ip.V6 {
				nodes = append(nodes, node{srv, ip.IP})
				break
			}
		}
	}
	total, done := len(nodes)*len(nodes), 0
	for _, dst := range nodes {
		srcs := append([]string{"hub"}, func() []string {
			var l []string
			for _, n := range nodes {
				if n.srv.ID != dst.srv.ID {
					l = append(l, n.srv.ID)
				}
			}
			return l
		}()...)
		closed, okN := 0, 0 // порт приёмника закрыт файрволом для первых трёх — остальных не мучаем
		for _, src := range srcs {
			done++
			s.mu.Lock()
			s.progress = fmt.Sprintf("%d из %d: %s", done, total, dst.srv.Name)
			s.mu.Unlock()
			tok := speedToken()
			var sv struct{ Port int }
			var r SpeedRes
			if closed >= 3 && okN == 0 {
				r.Err = speedClosed
			} else if err := m.agentPost(dst.srv, "/api/speed/serve", map[string]any{"token": tok, "bytes": speedBytes, "port": speedPort}, &sv); err != nil {
				r.Err = "приёмник: " + err.Error()
			} else if src == "hub" {
				r = hubFetch(dst.ip, sv.Port, tok)
			} else {
				ss, ok := m.store.Get(src)
				if !ok {
					continue
				}
				if err := m.agentPostT(ss, "/api/speed/fetch", map[string]any{"host": dst.ip, "port": sv.Port, "token": tok, "bytes": speedBytes}, &r, 60*time.Second); err != nil {
					r.Err = err.Error()
				}
			}
			r.T = time.Now().UnixMilli()
			if r.Err == speedClosed {
				closed++
			} else if r.Err == "" {
				okN++
			}
			s.mu.Lock()
			prev := s.Cells[src][dst.srv.ID]
			if s.Cells[src] == nil {
				s.Cells[src] = map[string]*SpeedRes{}
			}
			rc := r
			s.Cells[src][dst.srv.ID] = &rc
			if s.Hist[src] == nil {
				s.Hist[src] = map[string][]SpeedRes{}
			}
			h := append(s.Hist[src][dst.srv.ID], r)
			if len(h) > 30 {
				h = h[len(h)-30:]
			}
			s.Hist[src][dst.srv.ID] = h
			s.mu.Unlock()
			// новое замирание — в события сервера-приёмника
			if r.StallAt > 0 && (prev == nil || prev.StallAt == 0) {
				from := "этого компьютера"
				if x, ok := m.store.Get(src); ok {
					from = x.Name
				}
				m.event(dst.srv.ID, "mesh", "warn", fmt.Sprintf("скорость: с %s поток замирает после %s — похоже на ограничение провайдера", from, fBytes(uint64(r.StallAt))))
			}
		}
	}
}

func (s *speedStore) save() {
	b, _ := json.Marshal(s)
	os.WriteFile(s.path, b, 0o600)
}

func (m *Manager) speedLoop() {
	time.Sleep(10 * time.Minute)
	for {
		speeds.mu.Lock()
		last := speeds.T
		speeds.mu.Unlock()
		if time.Since(time.UnixMilli(last)) > 23*time.Hour {
			m.SpeedRound()
		}
		time.Sleep(15 * time.Minute)
	}
}

const speedClosed = "порт не открылся — файрвол сервера или провайдер"

// speedPort — постоянный порт замера скорости: откройте его во входящих в файрволе серверов (TCP).
// Агент слушает его только во время замера (до 40 секунд) и отдаёт данные только с одноразовым паролем.
const speedPort = 9410

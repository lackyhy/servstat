package main

// Клиенты VPN со всех серверов: у кого истекает срок, кто упёрся в лимит, кто подключён с нескольких
// адресов сразу (ключ, похоже, передали), кто давно не подключался.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

type vpnUser struct {
	Email      string           `json:"email"`
	Inbounds   []string         `json:"inbounds"`
	Enable     bool             `json:"enable"`
	Up         uint64           `json:"up"`
	Down       uint64           `json:"down"`
	Total      uint64           `json:"total"`
	Expiry     int64            `json:"expiry"`
	LastOnline int64            `json:"lastOnline,omitempty"`
	Online     bool             `json:"online"`
	Sessions   int              `json:"sessions,omitempty"`
	IPs        map[string]int64 `json:"ips,omitempty"`
	Today      uint64           `json:"today"`
	Month      uint64           `json:"month"`
	Relay      []string         `json:"relay,omitempty"` // подключения с других серверов парка (цепочки), не устройства
}

type vpnServer struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Panel string    `json:"panel,omitempty"`
	Users []vpnUser `json:"users"`
	Err   string    `json:"err,omitempty"`
}

func (m *Manager) FleetVPN() []vpnServer {
	var out []vpnServer
	var mu sync.Mutex
	var wg sync.WaitGroup
	own := map[string]string{} // адреса серверов парка → имя
	for _, s := range m.store.List() {
		if n := m.node(s.ID); n != nil {
			n.mu.Lock()
			if n.sum != nil {
				for _, ip := range n.sum.IPs {
					own[ip.IP] = s.Name
				}
			}
			if n.pingIP != "" {
				own[n.pingIP] = s.Name
			}
			n.mu.Unlock()
		}
	}
	for _, s := range m.store.List() {
		if s.Disabled {
			continue
		}
		n := m.node(s.ID)
		if n == nil {
			continue
		}
		n.mu.Lock()
		sum := n.sum
		n.mu.Unlock()
		if sum == nil || sum.XrayOn == nil && sum.XrayUsers == 0 {
			continue // на сервере нет xray
		}
		wg.Add(1)
		go func(s Server) {
			defer wg.Done()
			v := vpnServer{ID: s.ID, Name: s.Name}
			srv, _, why := m.onlineNode(s.ID, "xray")
			if why != "" {
				v.Err = why
			} else if resp, err := (&http.Client{Timeout: 30 * time.Second}).Get(fmt.Sprintf("http://127.0.0.1:%d/api/xray", srv.LocalPort)); err != nil {
				v.Err = err.Error()
			} else {
				var r struct {
					Found bool      `json:"found"`
					Panel string    `json:"panel"`
					Users []vpnUser `json:"users"`
					Err   string    `json:"err"`
				}
				json.NewDecoder(resp.Body).Decode(&r)
				resp.Body.Close()
				v.Panel, v.Users, v.Err = r.Panel, r.Users, r.Err
				for i := range v.Users {
					for ip := range v.Users[i].IPs {
						if name, ok := own[ip]; ok {
							delete(v.Users[i].IPs, ip)
							v.Users[i].Relay = append(v.Users[i].Relay, name)
						}
					}
				}
			}
			mu.Lock()
			out = append(out, v)
			mu.Unlock()
		}(s)
	}
	wg.Wait()
	return out
}

func (a *API) vpnRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/vpnclients", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"servers": a.m.FleetVPN(), "t": time.Now().UnixMilli()})
	})
}

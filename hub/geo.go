package main

// Где стоят серверы: хаб берёт у агента сведения о внешнем IP (страна, город, координаты, AS)
// и хранит их у себя — для колонки «Страна» и карты связности. Обновляется раз в 12 часов.

import (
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

type SrvGeo struct {
	IP      string  `json:"ip"`
	CC      string  `json:"cc"`
	Country string  `json:"country,omitempty"`
	City    string  `json:"city,omitempty"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	AS      string  `json:"as,omitempty"`
	ISP     string  `json:"isp,omitempty"`
	At      int64   `json:"at"`
}

type geoStore struct {
	mu   sync.Mutex
	path string
	m    map[string]*SrvGeo
}

func newGeoStore(dir string) *geoStore {
	g := &geoStore{path: filepath.Join(dir, "geo.json"), m: map[string]*SrvGeo{}}
	if b, err := os.ReadFile(g.path); err == nil {
		json.Unmarshal(b, &g.m)
	}
	return g
}

func (g *geoStore) get(id string) *SrvGeo {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if x := g.m[id]; x != nil {
		c := *x
		return &c
	}
	return nil
}

func (g *geoStore) set(id string, x *SrvGeo) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.m[id] = x
	b, _ := json.Marshal(g.m)
	os.WriteFile(g.path, b, 0o600)
}

func (m *Manager) agentGet(s Server, path string, out any) error {
	req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d%s", s.LocalPort, path), nil)
	req.Header.Set("X-Agent", "1")
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s", resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(out)
}

func (m *Manager) geoLoop() {
	time.Sleep(60 * time.Second)
	for {
		missing := false
		for _, s := range m.store.List() {
			if x := m.geo.get(s.ID); x != nil && time.Since(time.UnixMilli(x.At)) < 12*time.Hour {
				continue
			}
			srv, _, why := m.onlineNode(s.ID, "ipinfo")
			if why != "" {
				continue
			}
			var r struct {
				IPs []struct {
					IP  string `json:"ip"`
					Geo *struct {
						Country     string  `json:"country"`
						CountryCode string  `json:"countryCode"`
						City        string  `json:"city"`
						Lat         float64 `json:"lat"`
						Lon         float64 `json:"lon"`
						AS          string  `json:"as"`
						ISP         string  `json:"isp"`
					} `json:"geo"`
				} `json:"ips"`
			}
			if m.agentGet(srv, "/api/ipinfo", &r) != nil {
				missing = true
				continue
			}
			got := false
			for _, ip := range r.IPs {
				if g := ip.Geo; g != nil && g.CountryCode != "" && strings.Count(ip.IP, ":") == 0 {
					m.geo.set(s.ID, &SrvGeo{IP: ip.IP, CC: strings.ToUpper(g.CountryCode), Country: g.Country, City: g.City,
						Lat: g.Lat, Lon: g.Lon, AS: g.AS, ISP: g.ISP, At: time.Now().UnixMilli()})
					got = true
					break
				}
			}
			if !got {
				missing = true
			}
		}
		if missing { // агент ещё узнаёт про свой адрес
			time.Sleep(2 * time.Minute)
		} else {
			time.Sleep(10 * time.Minute)
		}
	}
}

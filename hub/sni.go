package main

// Подбор SNI для reality: какие домены-маски пропускают с сервера-источника (из России) к адресу
// цели и какие годятся в маску на самой цели (TLS 1.3, h2, близко).

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

var sniCandidates = []string{
	"www.microsoft.com", "www.apple.com", "dl.google.com", "www.google.com", "www.amazon.com", "aws.amazon.com",
	"www.yahoo.com", "addons.mozilla.org", "www.mozilla.org", "www.samsung.com", "www.nvidia.com", "www.intel.com",
	"www.cloudflare.com", "gateway.icloud.com", "itunes.apple.com", "swdist.apple.com", "www.speedtest.net",
	"github.com", "www.twitch.tv", "www.tesla.com", "www.oracle.com", "www.asus.com", "www.dell.com",
	"www.lovelive-anime.jp", "www.bing.com", "www.office.com",
	"vk.com", "ya.ru", "www.ozon.ru", "www.wildberries.ru", "www.gosuslugi.ru", "www.avito.ru",
}

type sniRow struct {
	SNI     string  `json:"sni"`
	Current bool    `json:"current,omitempty"`
	PassOK  bool    `json:"passOk"`
	PassWhy string  `json:"passWhy,omitempty"`
	PassMs  float64 `json:"passMs,omitempty"`
	TLS13   bool    `json:"tls13"`
	H2      bool    `json:"h2"`
	DestMs  float64 `json:"destMs,omitempty"`
	DestErr string  `json:"destErr,omitempty"`
	Good    bool    `json:"good"`
}

func (a *API) sniRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/sni", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			From  string   `json:"from"`
			To    string   `json:"to"`
			Port  int      `json:"port"`
			Extra []string `json:"extra"`
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil || q.From == "" || q.To == "" {
			writeErr(w, 400, "нужны источник и цель")
			return
		}
		m := a.m
		src, _, why := m.onlineNode(q.From, "sni")
		if why != "" {
			writeErr(w, 409, "источник: "+why)
			return
		}
		dst, dn, why := m.onlineNode(q.To, "sni")
		if why != "" {
			writeErr(w, 409, "цель: "+why)
			return
		}
		dn.mu.Lock()
		addr := dn.pingIP
		dn.mu.Unlock()
		if addr == "" {
			writeErr(w, 409, "не знаю внешний адрес цели")
			return
		}
		// входящие reality цели и их нынешние SNI
		var obs []struct {
			Tag      string         `json:"tag"`
			Remark   string         `json:"remark"`
			Security string         `json:"security"`
			Port     int            `json:"port"`
			Outbound map[string]any `json:"outbound"`
		}
		m.agentGetT(dst, "/api/vpncheck/outbounds", &obs, 30*time.Second)
		type inb struct {
			Name string `json:"name"`
			Port int    `json:"port"`
			SNI  string `json:"sni"`
		}
		var inbs []inb
		for _, o := range obs {
			if o.Security != "reality" {
				continue
			}
			sni := ""
			if ss, ok := o.Outbound["streamSettings"].(map[string]any); ok {
				if rs, ok := ss["realitySettings"].(map[string]any); ok {
					sni, _ = rs["serverName"].(string)
				}
			}
			inbs = append(inbs, inb{firstNonEmpty(o.Remark, o.Tag), o.Port, sni})
		}
		port, cur := q.Port, ""
		for _, i := range inbs {
			if port == 0 || i.Port == port {
				port, cur = i.Port, i.SNI
				break
			}
		}
		if port == 0 {
			writeErr(w, 409, "на цели нет входящих reality")
			return
		}
		snis := append([]string{}, sniCandidates...)
		for _, s := range append(q.Extra, cur) {
			s = strings.ToLower(strings.TrimSpace(s))
			if s != "" && !contains(snis, s) {
				snis = append([]string{s}, snis...)
			}
		}
		post := func(s Server, path string, body any, out any) error {
			b, _ := json.Marshal(body)
			resp, err := agentRaw(s, path, b, 90*time.Second)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			rb, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != 200 {
				return fmt.Errorf("%s", strings.TrimSpace(string(rb)))
			}
			return json.Unmarshal(rb, out)
		}
		var probes []struct {
			SNI string  `json:"sni"`
			OK  bool    `json:"ok"`
			Why string  `json:"why"`
			Ms  float64 `json:"ms"`
		}
		var dests []struct {
			SNI   string  `json:"sni"`
			TLS13 bool    `json:"tls13"`
			H2    bool    `json:"h2"`
			Ms    float64 `json:"ms"`
			Err   string  `json:"err"`
		}
		errc := make(chan error, 2)
		go func() {
			errc <- post(src, "/api/sni/probe", map[string]any{"host": addr, "port": port, "snis": snis}, &probes)
		}()
		go func() { errc <- post(dst, "/api/sni/dest", map[string]any{"snis": snis}, &dests) }()
		for i := 0; i < 2; i++ {
			if err := <-errc; err != nil {
				writeErr(w, 502, err.Error())
				return
			}
		}
		rows := map[string]*sniRow{}
		for _, s := range snis {
			rows[s] = &sniRow{SNI: s, Current: s == cur}
		}
		for _, p := range probes {
			if x := rows[p.SNI]; x != nil {
				x.PassOK, x.PassWhy, x.PassMs = p.OK, p.Why, p.Ms
			}
		}
		for _, d := range dests {
			if x := rows[d.SNI]; x != nil {
				x.TLS13, x.H2, x.DestMs, x.DestErr = d.TLS13, d.H2, d.Ms, d.Err
			}
		}
		var out []*sniRow
		for _, s := range snis {
			x := rows[s]
			x.Good = x.PassOK && x.TLS13 && x.H2
			out = append(out, x)
		}
		sort.SliceStable(out, func(i, j int) bool {
			a, b := out[i], out[j]
			if a.Good != b.Good {
				return a.Good
			}
			if a.PassOK != b.PassOK {
				return a.PassOK
			}
			if a.DestMs == 0 || b.DestMs == 0 {
				return a.DestMs != 0
			}
			return a.DestMs < b.DestMs
		})
		writeJSON(w, map[string]any{"from": src.Name, "to": dst.Name, "port": port, "current": cur, "inbounds": inbs, "rows": out})
	})
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

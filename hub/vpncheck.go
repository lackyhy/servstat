package main

// Настоящая проверка VPN: с сервера-источника (обычно в России) временный xray-клиент подключается
// к каждому входящему серверов-целей и ходит через него в интернет.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type vpnCheckRes struct {
	From     string  `json:"from"`
	FromName string  `json:"fromName"`
	To       string  `json:"to"`
	ToName   string  `json:"toName"`
	Tag      string  `json:"tag"`
	Remark   string  `json:"remark,omitempty"`
	Proto    string  `json:"proto"`
	Port     int     `json:"port"`
	OK       bool    `json:"ok"`
	Ms       float64 `json:"ms,omitempty"`
	Mbps     float64 `json:"mbps,omitempty"`
	Exit     string  `json:"exit,omitempty"`
	ExitName string  `json:"exitName,omitempty"` // сервер парка, через который вышли
	Loc      string  `json:"loc,omitempty"`
	ExitOK   bool    `json:"exitOk"`
	Err      string  `json:"err,omitempty"`
	Log      string  `json:"log,omitempty"`
	T        int64   `json:"t"`
}

var vpnChk = struct {
	sync.Mutex
	path     string
	running  bool
	progress string
	Results  []vpnCheckRes `json:"results"`
	T        int64         `json:"t"`
}{}

func vpnChkInit(dir string) {
	vpnChk.path = filepath.Join(dir, "vpncheck.json")
	if b, err := os.ReadFile(vpnChk.path); err == nil {
		var d struct {
			Results []vpnCheckRes `json:"results"`
			T       int64         `json:"t"`
		}
		if json.Unmarshal(b, &d) == nil {
			vpnChk.Results, vpnChk.T = d.Results, d.T
		}
	}
}

func (m *Manager) agentGetT(s Server, path string, out any, timeout time.Duration) error {
	resp, err := (&http.Client{Timeout: timeout}).Get(fmt.Sprintf("http://127.0.0.1:%d%s", s.LocalPort, path))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		var e struct{ Error string }
		json.NewDecoder(resp.Body).Decode(&e)
		return fmt.Errorf("%s", e.Error)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// fillAddr — подставить адрес цели вместо "{{addr}}"
func fillAddr(v any, addr string) any {
	switch x := v.(type) {
	case map[string]any:
		for k, vv := range x {
			x[k] = fillAddr(vv, addr)
		}
	case []any:
		for i, vv := range x {
			x[i] = fillAddr(vv, addr)
		}
	case string:
		if x == "{{addr}}" {
			return addr
		}
	}
	return v
}

func (m *Manager) vpnCheck(from string, to []string) {
	defer func() {
		vpnChk.Lock()
		vpnChk.running, vpnChk.progress = false, ""
		b, _ := json.Marshal(map[string]any{"results": vpnChk.Results, "t": vpnChk.T})
		vpnChk.Unlock()
		os.WriteFile(vpnChk.path, b, 0o600)
	}()
	own := map[string]string{}
	addr := map[string]string{}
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
				addr[s.ID] = n.pingIP
			}
			n.mu.Unlock()
		}
	}
	src, _, why := m.onlineNode(from, "vpncheck")
	var fresh []vpnCheckRes
	put := func(r vpnCheckRes) {
		r.T = time.Now().UnixMilli()
		vpnChk.Lock()
		fresh = append(fresh, r)
		vpnChk.Unlock()
	}
	for i, id := range to {
		dst, _, why2 := m.onlineNode(id, "vpncheck")
		base := vpnCheckRes{From: from, FromName: src.Name, To: id, ToName: dst.Name}
		if why != "" {
			base.Err = "источник: " + why
			put(base)
			break
		}
		if why2 != "" {
			base.Err = why2
			put(base)
			continue
		}
		vpnChk.Lock()
		vpnChk.progress = fmt.Sprintf("%s → %s (%d из %d)", src.Name, dst.Name, i+1, len(to))
		vpnChk.Unlock()
		var obs []struct {
			Tag      string         `json:"tag"`
			Remark   string         `json:"remark"`
			Protocol string         `json:"protocol"`
			Port     int            `json:"port"`
			Outbound map[string]any `json:"outbound"`
			Err      string         `json:"err"`
		}
		if err := m.agentGetT(dst, "/api/vpncheck/outbounds", &obs, 30*time.Second); err != nil {
			base.Err = "настройки входящих: " + err.Error()
			put(base)
			continue
		}
		if len(obs) == 0 {
			base.Err = "нет входящих xray, доступных снаружи"
			put(base)
			continue
		}
		target := addr[id]
		if target == "" {
			target = hostOnly(dst.Host)
		}
		for _, ob := range obs {
			r := base
			r.Tag, r.Remark, r.Proto, r.Port = ob.Tag, ob.Remark, ob.Protocol, ob.Port
			if ob.Err != "" {
				r.Err = ob.Err
				put(r)
				continue
			}
			vpnChk.Lock()
			vpnChk.progress = fmt.Sprintf("%s → %s · %s (%d из %d)", src.Name, dst.Name, firstNonEmpty(ob.Remark, ob.Tag), i+1, len(to))
			vpnChk.Unlock()
			body, _ := json.Marshal(map[string]any{"outbound": fillAddr(ob.Outbound, target), "expect": target})
			resp, err := agentRaw(src, "/api/vpncheck/run", body, 70*time.Second)
			if err != nil {
				r.Err = err.Error()
				put(r)
				continue
			}
			var x struct {
				OK     bool    `json:"ok"`
				Ms     float64 `json:"ms"`
				Mbps   float64 `json:"mbps"`
				Exit   string  `json:"exit"`
				Loc    string  `json:"loc"`
				ExitOK bool    `json:"exitOk"`
				Err    string  `json:"err"`
				Log    string  `json:"log"`
				Error  string  `json:"error"`
			}
			json.NewDecoder(resp.Body).Decode(&x)
			resp.Body.Close()
			r.OK, r.Ms, r.Mbps, r.Exit, r.Loc, r.ExitOK, r.Err, r.Log = x.OK, x.Ms, x.Mbps, x.Exit, x.Loc, x.ExitOK, firstNonEmpty(x.Err, x.Error), x.Log
			r.ExitName = own[x.Exit]
			put(r)
		}
	}
	// новые результаты заменяют старые для тех же пар
	vpnChk.Lock()
	keep := fresh
	done := map[string]bool{}
	for _, r := range fresh {
		done[r.From+">"+r.To] = true
	}
	for _, r := range vpnChk.Results {
		if !done[r.From+">"+r.To] {
			keep = append(keep, r)
		}
	}
	vpnChk.Results, vpnChk.T = keep, time.Now().UnixMilli()
	vpnChk.Unlock()
	for _, r := range fresh {
		if r.Tag != "" && !r.OK {
			m.event(r.To, "mesh", "warn", fmt.Sprintf("VPN не работает из %s: %s — %s", r.FromName, firstNonEmpty(r.Remark, r.Tag), r.Err))
		}
	}
}

// agentRaw — POST агенту как есть (с заголовком, без которого агент POST не принимает)
func agentRaw(s Server, path string, body []byte, timeout time.Duration) (*http.Response, error) {
	req, err := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d%s", s.LocalPort, path), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agent", "1")
	return (&http.Client{Timeout: timeout}).Do(req)
}

func hostOnly(h string) string {
	if i := strings.LastIndex(h, "@"); i >= 0 {
		h = h[i+1:]
	}
	return h
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

func (a *API) vpnCheckRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/vpncheck", func(w http.ResponseWriter, r *http.Request) {
		vpnChk.Lock()
		defer vpnChk.Unlock()
		writeJSON(w, map[string]any{"running": vpnChk.running, "progress": vpnChk.progress, "results": vpnChk.Results, "t": vpnChk.T})
	})
	mux.HandleFunc("POST /api/vpncheck", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			From string   `json:"from"`
			To   []string `json:"to"`
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil || q.From == "" || len(q.To) == 0 {
			writeErr(w, 400, "нужны источник и цели")
			return
		}
		vpnChk.Lock()
		if vpnChk.running {
			vpnChk.Unlock()
			writeErr(w, 409, "проверка уже идёт")
			return
		}
		vpnChk.running, vpnChk.progress = true, "начинаю…"
		vpnChk.Unlock()
		go a.m.vpnCheck(q.From, q.To)
		writeJSON(w, map[string]any{"ok": true})
	})
}

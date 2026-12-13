package main

// Настоящая проверка VPN: сервер-цель отдаёт настройки клиента для своих входящих xray (протокол,
// транспорт, reality/tls, ключ одного из клиентов), сервер-источник поднимает временный xray-клиент
// с socks-входом на 127.0.0.1 и ходит через него в интернет: задержка, скорость, через какой адрес
// вышли. Так видно то же, что видит пользователь, — включая блокировки по протоколу, а не только порт.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type VPNOutbound struct {
	Tag      string         `json:"tag"`
	Remark   string         `json:"remark,omitempty"`
	Protocol string         `json:"protocol"`
	Network  string         `json:"network"`
	Security string         `json:"security"`
	Port     int            `json:"port"`
	Outbound map[string]any `json:"outbound,omitempty"` // адрес — "{{addr}}", хаб подставит
	Err      string         `json:"err,omitempty"`
}

func vpnCheckRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/vpncheck/outbounds", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, vpnOutbounds())
	})
	mux.HandleFunc("POST /api/vpncheck/run", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Outbound map[string]any `json:"outbound"`
			Expect   string         `json:"expect"` // адрес цели: выход должен быть с него
		}
		if err := readJSON(r, &q); err != nil || q.Outbound == nil {
			writeErr(w, 400, "нужны настройки клиента")
			return
		}
		writeJSON(w, vpnRun(q.Outbound, q.Expect))
	})
}

func asMap(v any) map[string]any { m, _ := v.(map[string]any); return m }
func asList(v any) []any         { l, _ := v.([]any); return l }
func asStr(v any) string         { s, _ := v.(string); return s }
func firstStr(v any) string {
	l := asList(v)
	if len(l) > 0 {
		return asStr(l[0])
	}
	return ""
}

// realityPub — публичный ключ reality: у 3x-ui он лежит в базе, иначе — из приватного через xray x25519
func realityPub(exe, tag, priv string) string {
	if rows, err := xuiQuery("select stream_settings from inbounds where tag = '" + strings.ReplaceAll(tag, "'", "''") + "'"); err == nil && len(rows) > 0 && len(rows[0]) > 0 {
		var ss map[string]any
		if json.Unmarshal([]byte(rows[0][0]), &ss) == nil {
			if pk := asStr(asMap(asMap(ss["realitySettings"])["settings"])["publicKey"]); pk != "" {
				return pk
			}
		}
	}
	if exe == "" || priv == "" {
		return ""
	}
	out, err := run(5*time.Second, exe, "x25519", "-i", priv)
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		// «Public key», у xray 25+ — «Password», у 26+ — «Password (PublicKey)»
		if k == "public key" || strings.Contains(k, "publickey") || k == "password" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func vpnOutbounds() []VPNOutbound {
	_, exe, cfgPath := findXray()
	if cfgPath == "" {
		return nil
	}
	exe = strings.TrimSuffix(exe, " (deleted)")
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		return []VPNOutbound{{Err: err.Error()}}
	}
	var cfg struct {
		API *struct {
			Tag string `json:"tag"`
		} `json:"api"`
		Inbounds []map[string]any `json:"inbounds"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return []VPNOutbound{{Err: "конфиг xray: " + err.Error()}}
	}
	remarks := map[string]string{}
	if rows, err := xuiQuery(`select tag, remark from inbounds`); err == nil {
		for _, r := range rows {
			if len(r) >= 2 {
				remarks[r[0]] = stripEmoji(r[1])
			}
		}
	}
	var res []VPNOutbound
	for _, in := range cfg.Inbounds {
		tag, proto := asStr(in["tag"]), asStr(in["protocol"])
		if cfg.API != nil && tag == cfg.API.Tag || proto == "dokodemo-door" || proto == "socks" || proto == "http" || proto == "mixed" || proto == "tunnel" {
			continue
		}
		listen := asStr(in["listen"])
		if listen == "127.0.0.1" || listen == "::1" || strings.HasPrefix(listen, "/") || strings.HasPrefix(listen, "@") {
			continue // за nginx/fallback — снаружи напрямую не подключиться
		}
		ss := asMap(in["streamSettings"])
		if ss == nil {
			ss = map[string]any{}
		}
		o := VPNOutbound{Tag: tag, Remark: remarks[tag], Protocol: proto, Port: portOf(in["port"]), Network: asStr(ss["network"]), Security: asStr(ss["security"])}
		if o.Network == "" {
			o.Network = "tcp"
		}
		if o.Security == "" {
			o.Security = "none"
		}
		out, err := buildOutbound(exe, in, ss)
		if err != nil {
			o.Err = err.Error()
		} else {
			o.Outbound = out
		}
		res = append(res, o)
	}
	return res
}

func buildOutbound(exe string, in, ss map[string]any) (map[string]any, error) {
	proto, port := asStr(in["protocol"]), portOf(in["port"])
	st := asMap(in["settings"])
	clients := asList(st["clients"])
	pick := func() map[string]any {
		for _, c := range clients {
			if m := asMap(c); m != nil && m["enable"] != false {
				return m
			}
		}
		return nil
	}
	ob := map[string]any{"tag": "check", "protocol": proto}
	switch proto {
	case "vless", "vmess":
		c := pick()
		if c == nil {
			return nil, errors.New("нет включённых клиентов")
		}
		u := map[string]any{"id": c["id"]}
		if proto == "vless" {
			u["encryption"] = "none"
			if f := asStr(c["flow"]); f != "" {
				u["flow"] = f
			}
		} else {
			u["security"] = "auto"
		}
		ob["settings"] = map[string]any{"vnext": []any{map[string]any{"address": "{{addr}}", "port": port, "users": []any{u}}}}
	case "trojan":
		c := pick()
		if c == nil {
			return nil, errors.New("нет включённых клиентов")
		}
		ob["settings"] = map[string]any{"servers": []any{map[string]any{"address": "{{addr}}", "port": port, "password": c["password"]}}}
	case "shadowsocks":
		method, pass := asStr(st["method"]), asStr(st["password"])
		if c := pick(); c != nil {
			if cp := asStr(c["password"]); cp != "" {
				if strings.HasPrefix(method, "2022-") && pass != "" {
					pass = pass + ":" + cp // многопользовательский 2022: ключ сервера и ключ клиента
				} else {
					pass = cp
				}
			}
			if m := asStr(c["method"]); m != "" {
				method = m
			}
		}
		if pass == "" {
			return nil, errors.New("нет пароля shadowsocks")
		}
		ob["settings"] = map[string]any{"servers": []any{map[string]any{"address": "{{addr}}", "port": port, "method": method, "password": pass}}}
	default:
		return nil, fmt.Errorf("протокол %s не проверяется", proto)
	}
	// транспорт: настройки сети у клиента и сервера почти те же; шифрование — клиентская форма
	cs := map[string]any{}
	for k, v := range ss {
		switch k {
		case "realitySettings", "tlsSettings", "sockopt", "externalProxy":
			continue
		}
		if m := asMap(v); m != nil {
			c := map[string]any{}
			for kk, vv := range m {
				if kk != "acceptProxyProtocol" {
					c[kk] = vv
				}
			}
			v = c
		}
		cs[k] = v
	}
	switch asStr(ss["security"]) {
	case "reality":
		rs := asMap(ss["realitySettings"])
		pub := realityPub(exe, asStr(in["tag"]), asStr(rs["privateKey"]))
		if pub == "" {
			return nil, errors.New("не удалось узнать публичный ключ reality")
		}
		fp := asStr(asMap(rs["settings"])["fingerprint"])
		if fp == "" {
			fp = "chrome"
		}
		cs["realitySettings"] = map[string]any{"serverName": firstStr(rs["serverNames"]), "publicKey": pub, "shortId": firstStr(rs["shortIds"]),
			"fingerprint": fp, "spiderX": asStr(asMap(rs["settings"])["spiderX"])}
	case "tls":
		ts := asMap(ss["tlsSettings"])
		sni := asStr(ts["serverName"])
		c := map[string]any{"serverName": sni, "fingerprint": "chrome"}
		if sni == "" {
			c["allowInsecure"] = true // проверяем путь, а не сертификат
		}
		if a := asList(ts["alpn"]); len(a) > 0 {
			c["alpn"] = a
		}
		cs["tlsSettings"] = c
	}
	ob["streamSettings"] = cs
	return ob, nil
}

// ---------- запуск временного клиента ----------

type VPNResult struct {
	OK      bool    `json:"ok"`
	Ms      float64 `json:"ms,omitempty"`   // запрос через туннель, лучший из попыток
	Mbps    float64 `json:"mbps,omitempty"` // скачивание через туннель
	Exit    string  `json:"exit,omitempty"` // адрес, с которым вышли в интернет
	Loc     string  `json:"loc,omitempty"`
	ExitOK  bool    `json:"exitOk"` // вышли через цель
	Err     string  `json:"err,omitempty"`
	Log     string  `json:"log,omitempty"`
	TookSec float64 `json:"took"`
}

var vpnRunMu sync.Mutex

func xrayBinary() string {
	if _, exe, _ := findXray(); exe != "" {
		if e := strings.TrimSuffix(exe, " (deleted)"); fileExists(e) {
			return e
		}
	}
	for _, g := range []string{"/usr/local/x-ui/bin/xray-linux-*", "/usr/local/bin/xray", "/usr/bin/xray"} {
		if m, _ := filepath.Glob(g); len(m) > 0 {
			return m[0]
		}
	}
	return ""
}

func fileExists(p string) bool { st, err := os.Stat(p); return err == nil && !st.IsDir() }

func vpnRun(outbound map[string]any, expect string) VPNResult {
	vpnRunMu.Lock()
	defer vpnRunMu.Unlock()
	t0 := time.Now()
	res := VPNResult{}
	defer func() { res.TookSec = time.Since(t0).Seconds() }()
	exe := xrayBinary()
	if exe == "" {
		res.Err = "на этом сервере нет xray — проверять отсюда нечем"
		return res
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		res.Err = err.Error()
		return res
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	dir, err := os.MkdirTemp("", "servstat-vpncheck-")
	if err != nil {
		res.Err = err.Error()
		return res
	}
	defer os.RemoveAll(dir)
	cfg := map[string]any{
		"log":       map[string]any{"loglevel": "warning"},
		"inbounds":  []any{map[string]any{"listen": "127.0.0.1", "port": port, "protocol": "socks", "settings": map[string]any{"udp": false}}},
		"outbounds": []any{outbound},
	}
	b, _ := json.Marshal(cfg)
	cf := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cf, b, 0o600); err != nil {
		res.Err = err.Error()
		return res
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "run", "-c", cf)
	var logb strings.Builder
	cmd.Stdout, cmd.Stderr = &logb, &logb
	cmd.Dir = filepath.Dir(exe) // geoip.dat / geosite.dat рядом с бинарником
	cmd.Env = append(os.Environ(), "XRAY_LOCATION_ASSET="+filepath.Dir(exe))
	if err := cmd.Start(); err != nil {
		res.Err = err.Error()
		return res
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	up := false
	for i := 0; i < 40; i++ {
		if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 200*time.Millisecond); err == nil {
			c.Close()
			up = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !up {
		res.Err, res.Log = "xray-клиент не запустился", tailStr(logb.String(), 600)
		return res
	}
	pu, _ := url.Parse(fmt.Sprintf("socks5://127.0.0.1:%d", port))
	tr := &http.Transport{Proxy: http.ProxyURL(pu), DisableKeepAlives: false, TLSHandshakeTimeout: 10 * time.Second}
	defer tr.CloseIdleConnections()
	cl := &http.Client{Transport: tr, Timeout: 12 * time.Second}
	// 1) задержка: маленький ответ, первая попытка — с установкой соединения
	best := 0.0
	var lastErr error
	for i := 0; i < 3; i++ {
		t := time.Now()
		resp, err := cl.Get("https://www.gstatic.com/generate_204")
		if err != nil {
			lastErr = err
			if i == 0 {
				break
			}
			continue
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if ms := float64(time.Since(t).Microseconds()) / 1000; best == 0 || ms < best {
			best = ms
		}
	}
	if best == 0 {
		res.Err = "через туннель интернет не открывается: " + shortNetErr(lastErr)
		res.Log = tailStr(logb.String(), 600)
		return res
	}
	res.OK, res.Ms = true, best
	// 2) с какого адреса вышли
	if resp, err := cl.Get("https://www.cloudflare.com/cdn-cgi/trace"); err == nil {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		for _, l := range strings.Split(string(body), "\n") {
			if v, ok := strings.CutPrefix(l, "ip="); ok {
				res.Exit = v
			}
			if v, ok := strings.CutPrefix(l, "loc="); ok {
				res.Loc = v
			}
		}
		res.ExitOK = expect == "" || res.Exit == expect
	}
	// 3) скорость: до 8 секунд или 25 МБ
	cl.Timeout = 15 * time.Second
	t := time.Now()
	if resp, err := cl.Get("https://speed.cloudflare.com/__down?bytes=25000000"); err == nil {
		var n int64
		buf := make([]byte, 64<<10)
		for time.Since(t) < 8*time.Second {
			k, err := resp.Body.Read(buf)
			n += int64(k)
			if err != nil {
				break
			}
		}
		resp.Body.Close()
		if d := time.Since(t).Seconds(); n > 200<<10 && d > 0 {
			res.Mbps = float64(n) * 8 / d / 1e6
		}
	}
	return res
}

func shortNetErr(err error) string {
	if err == nil {
		return "нет ответа"
	}
	s := err.Error()
	switch {
	case strings.Contains(s, "Client.Timeout"), strings.Contains(s, "deadline exceeded"):
		return "нет ответа за 12 с (соединение глушится или сервер не отвечает)"
	case strings.Contains(s, "TLS handshake timeout"):
		return "соединение есть, но трафик через него не идёт (так обычно выглядит блокировка по протоколу)"
	case strings.Contains(s, "connection reset"):
		return "соединение сброшено"
	case strings.Contains(s, "EOF"):
		return "соединение закрыто сервером (неверный ключ или блокировка)"
	}
	if i := strings.LastIndex(s, ": "); i > 0 && len(s) > 120 {
		s = s[i+2:]
	}
	return s
}

func tailStr(s string, n int) string {
	if len(s) > n {
		return "…" + s[len(s)-n:]
	}
	return s
}

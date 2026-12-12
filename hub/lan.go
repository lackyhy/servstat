package main

// Доступ к хабу из локальной сети (телефон в том же Wi-Fi): отдельный порт с HTTPS
// (самоподписанный сертификат хаба) и паролем. Основной адрес 127.0.0.1:9400 не меняется.
// Включается и настраивается только с этого компьютера.

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

type LANSettings struct {
	Enabled  bool   `json:"enabled"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
}

const lanDefaultPort = 9443

var lan = struct {
	sync.Mutex
	s        LANSettings
	dir      string
	handler  http.Handler
	srv      *http.Server
	err      string
	cert     tls.Certificate
	fp       string // SHA-256 сертификата, hex
	sessions map[string]time.Time
	fails    map[string][]time.Time
}{sessions: map[string]time.Time{}, fails: map[string][]time.Time{}}

type ctxKey int

const ctxLAN ctxKey = 1

// fromLAN — запрос пришёл с телефона/другого устройства через сетевой порт
func fromLAN(r *http.Request) bool { return r.Context().Value(ctxLAN) != nil }

func initLAN(dir string, h http.Handler) {
	lan.Lock()
	defer lan.Unlock()
	lan.dir, lan.handler = dir, h
	lan.s = LANSettings{Port: lanDefaultPort, User: "servstat"}
	if b, err := os.ReadFile(filepath.Join(dir, "lan.json")); err == nil {
		json.Unmarshal(b, &lan.s)
	}
	if lan.s.Port <= 0 || lan.s.Port > 65535 {
		lan.s.Port = lanDefaultPort
	}
	if lan.s.User == "" {
		lan.s.User = "servstat"
	}
	if lan.s.Enabled {
		lanStartLocked()
	}
}

func lanSaveLocked() error {
	b, _ := json.MarshalIndent(lan.s, "", " ")
	return os.WriteFile(filepath.Join(lan.dir, "lan.json"), b, 0o600)
}

func lanPassword() string {
	const abc = "abcdefghjkmnpqrstuvwxyz23456789" // без похожих 0/o, 1/l/i
	b := make([]byte, 16)
	rand.Read(b)
	var s strings.Builder
	for i, c := range b {
		if i > 0 && i%4 == 0 {
			s.WriteByte('-')
		}
		s.WriteByte(abc[int(c)%len(abc)])
	}
	return s.String()
}

// сертификат создаётся один раз и хранится: отпечаток не меняется, приложение может его запомнить
func lanCertLocked() error {
	if lan.fp != "" {
		return nil
	}
	cp, kp := filepath.Join(lan.dir, "lan-cert.pem"), filepath.Join(lan.dir, "lan-key.pem")
	c, err := tls.LoadX509KeyPair(cp, kp)
	if err != nil {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return err
		}
		sn, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
		tpl := &x509.Certificate{
			SerialNumber: sn, Subject: pkix.Name{CommonName: "servstat hub", Organization: []string{"servstat"}},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		}
		if h := localHostName(); h != "" {
			tpl.DNSNames = append(tpl.DNSNames, h)
		}
		for _, a := range lanAddrs() {
			tpl.IPAddresses = append(tpl.IPAddresses, net.ParseIP(a.IP))
		}
		der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
		if err != nil {
			return err
		}
		kb, _ := x509.MarshalECPrivateKey(key)
		if err := os.WriteFile(kp, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
			return err
		}
		if err := os.WriteFile(cp, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
			return err
		}
		if c, err = tls.LoadX509KeyPair(cp, kp); err != nil {
			return err
		}
	}
	sum := sha256.Sum256(c.Certificate[0])
	lan.cert, lan.fp = c, hex.EncodeToString(sum[:])
	return nil
}

func lanStartLocked() {
	lan.err = ""
	if lan.s.Password == "" {
		lan.s.Password = lanPassword()
		lanSaveLocked()
	}
	if err := lanCertLocked(); err != nil {
		lan.err = "сертификат: " + err.Error()
		return
	}
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", lan.s.Port))
	if err != nil {
		lan.err = err.Error()
		if errors.Is(err, os.ErrPermission) || strings.Contains(err.Error(), "in use") {
			lan.err = fmt.Sprintf("порт %d занят или недоступен — выберите другой", lan.s.Port)
		}
		return
	}
	srv := &http.Server{
		Handler:           lanGuard(lan.handler),
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{lan.cert}, MinVersion: tls.VersionTLS12},
		ErrorLog:          log.New(nullWriter{}, "", 0), // «TLS handshake error» от браузера, не принявшего сертификат
	}
	lan.srv = srv
	go func() {
		if err := srv.ServeTLS(ln, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			lan.Lock()
			if lan.srv == srv {
				lan.err, lan.srv = err.Error(), nil
			}
			lan.Unlock()
		}
	}()
	log.Printf("доступ из локальной сети: https://*:%d (пароль)", lan.s.Port)
}

func lanStopLocked() {
	if lan.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		lan.srv.Shutdown(ctx)
		cancel()
		lan.srv = nil
	}
	lan.err = ""
}

type nullWriter struct{}

func (nullWriter) Write(p []byte) (int, error) { return len(p), nil }

func lanClientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// lanGuard — пароль (Basic) или сессионная cookie после него; 10 неверных паролей за 10 минут — пауза
func lanGuard(next http.Handler) http.Handler {
	inner := guard(next, false)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, now := lanClientIP(r), time.Now()
		lan.Lock()
		user, pass := lan.s.User, lan.s.Password
		var recent []time.Time
		for _, t := range lan.fails[ip] {
			if now.Sub(t) < 10*time.Minute {
				recent = append(recent, t)
			}
		}
		lan.fails[ip] = recent
		ok := false
		if c, err := r.Cookie("ss_lan"); err == nil {
			if exp, has := lan.sessions[c.Value]; has && now.Before(exp) {
				ok = true
			}
		}
		lan.Unlock()
		if !ok && len(recent) >= 10 {
			http.Error(w, "слишком много неверных паролей — подождите 10 минут", http.StatusTooManyRequests)
			return
		}
		if !ok {
			u, p, has := r.BasicAuth()
			if has && subtle.ConstantTimeCompare([]byte(u), []byte(user)) == 1 && subtle.ConstantTimeCompare([]byte(p), []byte(pass)) == 1 {
				tok := make([]byte, 24)
				rand.Read(tok)
				t := hex.EncodeToString(tok)
				lan.Lock()
				for k, exp := range lan.sessions {
					if now.After(exp) {
						delete(lan.sessions, k)
					}
				}
				lan.sessions[t] = now.Add(30 * 24 * time.Hour)
				lan.Unlock()
				http.SetCookie(w, &http.Cookie{Name: "ss_lan", Value: t, Path: "/", MaxAge: 30 * 24 * 3600, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
				ok = true
			} else {
				if has {
					lan.Lock()
					lan.fails[ip] = append(lan.fails[ip], now)
					lan.Unlock()
					log.Printf("доступ из сети: неверный пароль с %s", ip)
				}
				w.Header().Set("WWW-Authenticate", `Basic realm="servstat", charset="UTF-8"`)
				http.Error(w, "нужен пароль хаба", http.StatusUnauthorized)
				return
			}
		}
		// настройки доступа из сети меняются только на самом компьютере
		if strings.HasPrefix(r.URL.Path, "/api/lan") {
			writeErr(w, 403, "доступ из сети настраивается только на компьютере с хабом")
			return
		}
		inner.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxLAN, true)))
	})
}

type lanAddr struct {
	IP    string `json:"ip"`
	Iface string `json:"iface"`
	Kind  string `json:"kind"` // Wi-Fi, Ethernet, VPN…
}

var hwPorts struct {
	sync.Once
	m map[string]string
}

// названия интерфейсов как в системе: en0 → Wi-Fi
func ifaceKind(name string) string {
	hwPorts.Do(func() {
		hwPorts.m = map[string]string{}
		if runtime.GOOS != "darwin" {
			return
		}
		out, err := exec.Command("networksetup", "-listallhardwareports").Output()
		if err != nil {
			return
		}
		var port string
		for _, l := range strings.Split(string(out), "\n") {
			if v, ok := strings.CutPrefix(l, "Hardware Port: "); ok {
				port = v
			} else if v, ok := strings.CutPrefix(l, "Device: "); ok && port != "" {
				hwPorts.m[strings.TrimSpace(v)] = port
			}
		}
	})
	if k := hwPorts.m[name]; k != "" {
		return k
	}
	if runtime.GOOS == "linux" {
		if _, err := os.Stat("/sys/class/net/" + name + "/wireless"); err == nil {
			return "Wi-Fi"
		}
	}
	for _, p := range []string{"utun", "tun", "tap", "wg", "ppp", "ipsec"} {
		if strings.HasPrefix(name, p) {
			return "VPN"
		}
	}
	for _, p := range []string{"bridge", "docker", "veth", "br-", "vmnet", "virbr"} {
		if strings.HasPrefix(name, p) {
			return "виртуальный"
		}
	}
	return ""
}

// lanAddrs — адреса этого компьютера в локальных сетях (IPv4, частные диапазоны); Wi-Fi и Ethernet первыми
func lanAddrs() []lanAddr {
	var res []lanAddr
	ifs, _ := net.Interfaces()
	for _, it := range ifs {
		if it.Flags&net.FlagUp == 0 || it.Flags&net.FlagLoopback != 0 {
			continue
		}
		as, _ := it.Addrs()
		for _, a := range as {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil || !ipn.IP.IsPrivate() {
				continue
			}
			res = append(res, lanAddr{IP: ipn.IP.String(), Iface: it.Name, Kind: ifaceKind(it.Name)})
		}
	}
	rank := func(a lanAddr) int {
		switch {
		case a.Kind == "Wi-Fi":
			return 0
		case strings.Contains(a.Kind, "Ethernet") || strings.Contains(a.Kind, "LAN"):
			return 1
		case a.Kind == "VPN" || a.Kind == "виртуальный":
			return 3
		}
		return 2
	}
	sort.SliceStable(res, func(i, j int) bool { return rank(res[i]) < rank(res[j]) })
	return res
}

// localHostName — имя компьютера в сети (Bonjour): «MacBook-Pro.local» не меняется вместе с IP
func localHostName() string {
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("scutil", "--get", "LocalHostName").Output(); err == nil {
			if h := strings.TrimSpace(string(out)); h != "" {
				return h + ".local"
			}
		}
		return ""
	}
	if _, err := exec.LookPath("avahi-daemon"); err == nil {
		if h, err := os.Hostname(); err == nil && h != "" {
			return strings.SplitN(h, ".", 2)[0] + ".local"
		}
	}
	return ""
}

// lanAppLink — ссылка для приложения servstat на iPhone: заполняет адрес, логин, пароль и запоминает сертификат
func lanAppLink(host string) string {
	q := url.Values{}
	q.Set("url", fmt.Sprintf("https://%s:%d", host, lan.s.Port))
	q.Set("user", lan.s.User)
	q.Set("pass", lan.s.Password)
	q.Set("fp", lan.fp)
	return "servstat://hub?" + q.Encode()
}

func lanStatusLocked() map[string]any {
	lanCertLocked()
	hosts := []map[string]any{}
	if h := localHostName(); h != "" {
		hosts = append(hosts, map[string]any{"host": h, "kind": "имя компьютера", "note": "не меняется, если роутер выдаст другой IP"})
	}
	for _, a := range lanAddrs() {
		hosts = append(hosts, map[string]any{"host": a.IP, "kind": a.Kind, "iface": a.Iface})
	}
	for _, h := range hosts {
		h["link"] = lanAppLink(h["host"].(string))
	}
	fp := strings.ToUpper(lan.fp)
	var fpg []string
	for i := 0; i+4 <= len(fp) && i < 64; i += 4 {
		fpg = append(fpg, fp[i:i+4])
	}
	return map[string]any{
		"settings": lan.s, "running": lan.srv != nil, "err": lan.err,
		"hosts": hosts, "fingerprint": strings.Join(fpg, " "), "sessions": len(lan.sessions),
	}
}

func (a *API) lanRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/lan", func(w http.ResponseWriter, r *http.Request) {
		lan.Lock()
		defer lan.Unlock()
		writeJSON(w, lanStatusLocked())
	})
	mux.HandleFunc("PUT /api/lan", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Enabled bool   `json:"enabled"`
			Port    int    `json:"port"`
			User    string `json:"user"`
		}
		if err := readJSON(r, &q); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		if q.Port == 0 {
			q.Port = lanDefaultPort
		}
		if q.Port < 1024 || q.Port > 65535 || q.Port == 9400 {
			writeErr(w, 400, "порт — от 1024 до 65535, кроме 9400")
			return
		}
		q.User = strings.TrimSpace(q.User)
		if q.User == "" || strings.ContainsAny(q.User, ":/ ") {
			writeErr(w, 400, "логин — без пробелов, «:» и «/»")
			return
		}
		lan.Lock()
		defer lan.Unlock()
		changed := q.Port != lan.s.Port || q.Enabled != lan.s.Enabled
		if q.User != lan.s.User {
			lan.sessions = map[string]time.Time{}
		}
		lan.s.Enabled, lan.s.Port, lan.s.User = q.Enabled, q.Port, q.User
		if err := lanSaveLocked(); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if changed || (q.Enabled && lan.srv == nil) {
			lanStopLocked()
			if q.Enabled {
				lanStartLocked()
			}
		}
		writeJSON(w, lanStatusLocked())
	})
	mux.HandleFunc("POST /api/lan/password", func(w http.ResponseWriter, r *http.Request) {
		lan.Lock()
		defer lan.Unlock()
		lan.s.Password = lanPassword()
		lan.sessions = map[string]time.Time{} // старые входы с телефонов больше не действуют
		if err := lanSaveLocked(); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, lanStatusLocked())
	})
	mux.HandleFunc("GET /api/lan/qr", func(w http.ResponseWriter, r *http.Request) {
		lan.Lock()
		host, ok := r.URL.Query().Get("host"), false
		for _, h := range lanStatusLocked()["hosts"].([]map[string]any) {
			if h["host"] == host {
				ok = true
			}
		}
		if lan.s.Password == "" {
			lan.s.Password = lanPassword()
			lanSaveLocked()
		}
		link := lanAppLink(host)
		lan.Unlock()
		if !ok {
			writeErr(w, 400, "неизвестный адрес")
			return
		}
		q, err := qrEncode(link)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte(q.SVG()))
	})
}

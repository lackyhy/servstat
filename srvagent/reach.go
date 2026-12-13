package main

// Доступность популярных сервисов с этого сервера: открывается ли и на каком шаге ломается —
// DNS (в т.ч. подмена на заглушку), TCP, TLS (почерк DPI: тишина или сброс после ClientHello),
// ответ сервиса (403/451 — сервис сам не пускает из этой страны или дата-центра).

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"time"
)

type ReachTarget struct {
	ID, Name, URL string
}

var reachTargets = []ReachTarget{
	{"telegram", "Telegram", "https://api.telegram.org/"},
	{"tgweb", "Telegram Web", "https://web.telegram.org/"},
	{"youtube", "YouTube", "https://www.youtube.com/"},
	{"ytvideo", "Видео YouTube", "https://redirector.googlevideo.com/report_mapping"},
	{"google", "Google", "https://www.google.com/generate_204"},
	{"instagram", "Instagram", "https://www.instagram.com/"},
	{"whatsapp", "WhatsApp", "https://web.whatsapp.com/"},
	{"discord", "Discord", "https://discord.com/"},
	{"x", "X (Twitter)", "https://x.com/"},
	{"facebook", "Facebook", "https://www.facebook.com/"},
	{"chatgpt", "ChatGPT", "https://chatgpt.com/"},
	{"claude", "Claude", "https://claude.ai/"},
	{"github", "GitHub", "https://github.com/"},
	{"docker", "Docker Hub", "https://registry-1.docker.io/v2/"},
	{"cloudflare", "Cloudflare", "https://www.cloudflare.com/cdn-cgi/trace"},
	{"spotify", "Spotify", "https://open.spotify.com/"},
}

type ReachRes struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	OK    bool    `json:"ok"`
	Stage string  `json:"stage,omitempty"` // dns, stub, tcp, tls, http
	Why   string  `json:"why,omitempty"`
	Code  int     `json:"code,omitempty"`
	Ms    float64 `json:"ms,omitempty"`
	IP    string  `json:"ip,omitempty"`
}

// stubIP — адреса-заглушки, которые подставляют провайдерские DNS вместо заблокированных сайтов
func stubIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast()
}

func reachOne(t ReachTarget) ReachRes {
	r := ReachRes{ID: t.ID, Name: t.Name}
	var (
		mu                                              sync.Mutex
		dnsDone, connDone, tlsStarted, tlsDone, gotResp bool
		ip                                              string
	)
	tr := &http.Transport{
		TLSClientConfig:     &tls.Config{},
		DisableKeepAlives:   true,
		TLSHandshakeTimeout: 8 * time.Second,
		ForceAttemptHTTP2:   true,
	}
	defer tr.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	trace := &httptrace.ClientTrace{
		DNSDone: func(i httptrace.DNSDoneInfo) {
			mu.Lock()
			defer mu.Unlock()
			if i.Err == nil && len(i.Addrs) > 0 {
				dnsDone = true
				ip = i.Addrs[0].IP.String()
				if stubIP(i.Addrs[0].IP) {
					r.Stage, r.Why = "stub", "DNS отдаёт заглушку "+ip
				}
			}
		},
		ConnectDone: func(_, addr string, err error) {
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				connDone = true
				if h, _, e := net.SplitHostPort(addr); e == nil {
					ip = h
				}
			}
		},
		TLSHandshakeStart:    func() { mu.Lock(); tlsStarted = true; mu.Unlock() },
		TLSHandshakeDone:     func(_ tls.ConnectionState, err error) { mu.Lock(); tlsDone = err == nil; mu.Unlock() },
		GotFirstResponseByte: func() { mu.Lock(); gotResp = true; mu.Unlock() },
	}
	req, _ := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), "GET", t.URL, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Safari/537.36")
	t0 := time.Now()
	resp, err := (&http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	ms := float64(time.Since(t0).Microseconds()) / 1000
	mu.Lock()
	defer mu.Unlock()
	r.IP = ip
	if r.Stage == "stub" {
		if resp != nil {
			resp.Body.Close()
		}
		return r
	}
	if err != nil {
		s := err.Error()
		var dnsErr *net.DNSError
		switch {
		case errors.As(err, &dnsErr) || !dnsDone:
			r.Stage, r.Why = "dns", "имя не разрешается"
		case !connDone:
			r.Stage, r.Why = "tcp", "нет TCP-соединения"
			if strings.Contains(s, "refused") {
				r.Why = "соединение отклонено"
			}
		case tlsStarted && !tlsDone:
			r.Stage = "tls"
			switch {
			case strings.Contains(s, "reset"):
				r.Why = "сброс после ClientHello — похоже на DPI"
			case strings.Contains(s, "timeout"), strings.Contains(s, "deadline"):
				r.Why = "тишина после ClientHello — похоже на DPI"
			case strings.Contains(s, "EOF"):
				r.Why = "обрыв после ClientHello — похоже на DPI"
			default:
				r.Why = "TLS: " + shortErr(s)
			}
		case !gotResp:
			r.Stage, r.Why = "http", "нет ответа после TLS — замедление или обрыв"
		default:
			r.Stage, r.Why = "http", shortErr(s)
		}
		return r
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	r.Code, r.Ms = resp.StatusCode, ms
	switch {
	case resp.StatusCode == 451:
		r.Stage, r.Why = "http", "451 — закрыто по требованию закона"
	case resp.StatusCode == 403 && strings.Contains(string(body), "unsupported_country"):
		r.Stage, r.Why = "http", "403 — сервис не работает в этой стране"
	case resp.StatusCode == 403 && (resp.Header.Get("cf-mitigated") != "" || strings.Contains(string(body), "challenge-platform") || strings.Contains(string(body), "Just a moment")):
		r.OK, r.Why = true, "открывается, но просит проверку «не робот» (Cloudflare)"
	case resp.StatusCode == 403 && t.ID != "docker":
		r.Stage, r.Why = "http", "403 — сервис не пускает из этой страны или дата-центра"
	default:
		r.OK = true
	}
	return r
}

func shortErr(s string) string {
	if i := strings.LastIndex(s, ": "); i > 0 {
		s = s[i+2:]
	}
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

var reachCache struct {
	sync.Mutex
	at  time.Time
	res []ReachRes
}

func Reach(fresh bool) []ReachRes {
	reachCache.Lock()
	defer reachCache.Unlock()
	if !fresh && time.Since(reachCache.at) < 5*time.Minute && reachCache.res != nil {
		return reachCache.res
	}
	res := make([]ReachRes, len(reachTargets))
	var wg sync.WaitGroup
	for i, t := range reachTargets {
		wg.Add(1)
		go func(i int, t ReachTarget) {
			defer wg.Done()
			res[i] = reachOne(t)
		}(i, t)
	}
	wg.Wait()
	reachCache.res, reachCache.at = res, time.Now()
	return res
}

func reachRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/reach", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, Reach(r.URL.Query().Get("fresh") == "1"))
	})
}

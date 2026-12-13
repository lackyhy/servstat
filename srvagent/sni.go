package main

// Подбор SNI для reality.
//  probe — с этого сервера (обычно в России): TLS ClientHello с каждым SNI на адрес и порт reality
//          другого сервера. Reality отдаёт чужой SNI сайту-маске, так что любой ответ TLS значит
//          «пропустили», а тишина или сброс сразу после ClientHello — что такой SNI к этому адресу режут.
//  dest  — на сервере-цели: годится ли домен в маску (TLS 1.3, X25519, h2) и как он близко.

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

type SNIProbe struct {
	SNI string  `json:"sni"`
	OK  bool    `json:"ok"`
	Why string  `json:"why,omitempty"`
	Ms  float64 `json:"ms,omitempty"`
}

type SNIDest struct {
	SNI   string  `json:"sni"`
	TLS13 bool    `json:"tls13"`
	H2    bool    `json:"h2"`
	Ms    float64 `json:"ms,omitempty"`
	Err   string  `json:"err,omitempty"`
}

func validHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	for _, c := range h {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

func sniProbeOne(addr, sni string) SNIProbe {
	r := SNIProbe{SNI: sni}
	t0 := time.Now()
	c, err := net.DialTimeout("tcp", addr, 4*time.Second)
	if err != nil {
		r.Why = "нет TCP-соединения"
		return r
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	tc := tls.Client(c, &tls.Config{ServerName: sni, InsecureSkipVerify: true, NextProtos: []string{"h2", "http/1.1"}, MinVersion: tls.VersionTLS12})
	err = tc.Handshake()
	r.Ms = float64(time.Since(t0).Microseconds()) / 1000
	if err == nil {
		r.OK = true
		return r
	}
	var ae tls.AlertError
	var ne net.Error
	s := err.Error()
	switch {
	case errors.As(err, &ae), strings.Contains(s, "remote error"), strings.Contains(s, "certificate"):
		r.OK, r.Why = true, "ответ TLS получен" // сервер ответил — DPI пропустил
	case errors.As(err, &ne) && ne.Timeout():
		r.Why = "тишина после ClientHello"
	case strings.Contains(s, "reset"):
		r.Why = "сброс после ClientHello"
	case strings.Contains(s, "EOF"):
		r.Why = "обрыв после ClientHello"
	default:
		r.Why = shortErr(s)
	}
	return r
}

func sniDestOne(sni string) SNIDest {
	r := SNIDest{SNI: sni}
	t0 := time.Now()
	d := &net.Dialer{Timeout: 6 * time.Second}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c, err := (&tls.Dialer{NetDialer: d, Config: &tls.Config{ServerName: sni, MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.X25519}, NextProtos: []string{"h2"}}}).DialContext(ctx, "tcp", sni+":443")
	if err != nil {
		r.Err = shortErr(err.Error())
		if strings.Contains(err.Error(), "protocol version") {
			r.Err = "нет TLS 1.3"
		}
		return r
	}
	defer c.Close()
	st := c.(*tls.Conn).ConnectionState()
	r.Ms = float64(time.Since(t0).Microseconds()) / 1000
	r.TLS13 = st.Version == tls.VersionTLS13
	r.H2 = st.NegotiatedProtocol == "h2"
	return r
}

func parallel[T any](items []string, n int, f func(string) T) []T {
	res := make([]T, len(items))
	sem := make(chan struct{}, n)
	var wg sync.WaitGroup
	for i, it := range items {
		wg.Add(1)
		go func(i int, it string) {
			defer wg.Done()
			sem <- struct{}{}
			res[i] = f(it)
			<-sem
		}(i, it)
	}
	wg.Wait()
	return res
}

func sniRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/sni/probe", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Host string   `json:"host"`
			Port int      `json:"port"`
			SNIs []string `json:"snis"`
		}
		if err := readJSON(r, &q); err != nil || net.ParseIP(q.Host) == nil || q.Port <= 0 || q.Port > 65535 || len(q.SNIs) == 0 || len(q.SNIs) > 60 {
			writeErr(w, 400, "нужны адрес, порт и список SNI")
			return
		}
		var snis []string
		for _, s := range q.SNIs {
			if validHost(s) {
				snis = append(snis, s)
			}
		}
		addr := net.JoinHostPort(q.Host, fmt.Sprint(q.Port))
		writeJSON(w, parallel(snis, 8, func(s string) SNIProbe { return sniProbeOne(addr, s) }))
	})
	mux.HandleFunc("POST /api/sni/dest", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			SNIs []string `json:"snis"`
		}
		if err := readJSON(r, &q); err != nil || len(q.SNIs) == 0 || len(q.SNIs) > 60 {
			writeErr(w, 400, "нужен список SNI")
			return
		}
		var snis []string
		for _, s := range q.SNIs {
			if validHost(s) {
				snis = append(snis, s)
			}
		}
		writeJSON(w, parallel(snis, 8, sniDestOne))
	})
}

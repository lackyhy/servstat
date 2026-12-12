package main

// Проверка доступности чужих портов с этого сервера (для матрицы связности VPN):
// TCP-подключение с замером времени, затем — начало TLS (ClientHello): отвечает ли сервер.
// Так видно, как именно режут: пакеты пропадают (timeout), сброс (RST), или TCP открывается,
// а TLS обрывается после приветствия — признак DPI. Хаб присылает список адресов и портов.

import (
	"crypto/tls"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ProbeTarget struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	SNI  string `json:"sni,omitempty"` // имя для TLS; пусто — без SNI
	TLS  bool   `json:"tls,omitempty"` // проверить и TLS
}

type ProbeResult struct {
	Host string  `json:"host"`
	Port int     `json:"port"`
	Ms   float64 `json:"ms"` // 0 — не подключилось
	Err  string  `json:"err,omitempty"`
	TLS  string  `json:"tls,omitempty"` // ok — сервер ответил на TLS; notls — ответил, но не TLS; cut — оборвал или молчит
	TLSE string  `json:"tlsErr,omitempty"`
}

// tlsStage — после TCP: отправить ClientHello и посмотреть, ответит ли сервер.
// Любой ответ TLS (даже ошибка сертификата или alert) — «ok»: соединение не режут.
func tlsStage(c net.Conn, sni string, timeout time.Duration) (string, string) {
	c.SetDeadline(time.Now().Add(timeout))
	cfg := &tls.Config{InsecureSkipVerify: true, ServerName: sni, MinVersion: tls.VersionTLS12}
	if net.ParseIP(sni) != nil {
		cfg.ServerName = ""
	}
	tc := tls.Client(c, cfg)
	err := tc.Handshake()
	if err == nil {
		tc.Close()
		return "ok", ""
	}
	s := err.Error()
	var ae tls.AlertError
	var re tls.RecordHeaderError
	switch {
	case errors.As(err, &ae), strings.Contains(s, "remote error"), strings.Contains(s, "certificate"), strings.Contains(s, "protocol version"):
		return "ok", ""
	case errors.As(err, &re), strings.Contains(s, "does not look like a TLS"), strings.Contains(s, "first record"):
		return "notls", ""
	case errors.Is(err, io.EOF), strings.Contains(s, "reset"), strings.Contains(s, "broken pipe"):
		return "cut", "reset"
	}
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		return "cut", "timeout"
	}
	return "cut", s
}

func Probe(targets []ProbeTarget, timeout time.Duration) []ProbeResult {
	if timeout <= 0 || timeout > 10*time.Second {
		timeout = 4 * time.Second
	}
	if len(targets) > 512 {
		targets = targets[:512]
	}
	out := make([]ProbeResult, len(targets))
	sem := make(chan struct{}, 32)
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func(i int, t ProbeTarget) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = ProbeResult{Host: t.Host, Port: t.Port}
			start := time.Now()
			c, err := net.DialTimeout("tcp", net.JoinHostPort(t.Host, strconv.Itoa(t.Port)), timeout)
			if err != nil {
				out[i].Err = probeErr(err)
				return
			}
			out[i].Ms = float64(time.Since(start).Microseconds()) / 1000
			if out[i].Ms == 0 {
				out[i].Ms = 0.01
			}
			if t.TLS {
				out[i].TLS, out[i].TLSE = tlsStage(c, t.SNI, timeout)
			}
			c.Close()
		}(i, t)
	}
	wg.Wait()
	return out
}

func probeErr(err error) string {
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		return "timeout"
	}
	s := err.Error()
	switch {
	case containsAny(s, "refused"):
		return "refused"
	case containsAny(s, "unreachable"):
		return "unreachable"
	case containsAny(s, "reset"):
		return "reset"
	}
	return s
}

func containsAny(s string, subs ...string) bool {
	for _, x := range subs {
		for i := 0; i+len(x) <= len(s); i++ {
			if s[i:i+len(x)] == x {
				return true
			}
		}
	}
	return false
}

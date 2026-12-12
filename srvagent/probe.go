package main

// Проверка доступности чужих портов с этого сервера (для матрицы связности VPN):
// TCP-подключение с замером времени. Хаб присылает список адресов и портов.

import (
	"net"
	"strconv"
	"sync"
	"time"
)

type ProbeTarget struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

type ProbeResult struct {
	Host string  `json:"host"`
	Port int     `json:"port"`
	Ms   float64 `json:"ms"` // 0 — не подключилось
	Err  string  `json:"err,omitempty"`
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

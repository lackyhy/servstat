package main

// Пинг от этого компьютера до серверов: ICMP до публичного IPv4 (системный ping) и
// время ответа агента через SSH-туннель (реальный путь, которым ходит хаб). Раз в 10 с, история — час.

import (
	"context"
	"fmt"
	"net/http"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	pingEvery = 10 * time.Second
	pingKeep  = 360
)

type PingPt struct {
	T    int64   `json:"t"`
	ICMP float64 `json:"icmp"` // мс; -1 — потерян; 0 — не мерили
	Tun  float64 `json:"tun"`  // мс; -1 — не ответил
}

type PingSum struct {
	IP   string  `json:"ip,omitempty"`
	ICMP float64 `json:"icmp"`
	Loss float64 `json:"loss"` // % потерь ICMP за 5 минут
	Tun  float64 `json:"tun"`
	Avg  float64 `json:"avg"` // средний ICMP за 5 минут
	Fake bool    `json:"fake,omitempty"`
}

var pingTimeRe = regexp.MustCompile(`(?i)(?:time|время)\s*[=<]\s*([\d.,]+)\s*(?:ms|мс)`)

func icmpPing(ip string) float64 {
	var args []string
	switch runtime.GOOS {
	case "windows":
		args = []string{"-n", "1", "-w", "2000", ip}
	case "darwin":
		args = []string{"-c", "1", "-t", "2", ip}
	default:
		args = []string{"-c", "1", "-W", "2", ip}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ping", args...)
	detach(cmd)
	out, _ := cmd.CombinedOutput()
	m := pingTimeRe.FindStringSubmatch(string(out))
	if m == nil {
		return -1
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", "."), 64)
	if err != nil {
		return -1
	}
	if v <= 0 {
		v = 0.1 // «время<1мс» на Windows
	}
	return v
}

func (n *Node) tunPing(s Server) float64 {
	c := &http.Client{Timeout: 4 * time.Second, Transport: n.m.client.Transport}
	t0 := time.Now()
	resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/api/ping", s.LocalPort))
	if err != nil {
		return -1
	}
	resp.Body.Close() // у старого агента без /api/ping будет 404 — это тоже ответ через туннель
	return float64(time.Since(t0).Microseconds()) / 1000
}

func (n *Node) pingLoop() {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-n.stop:
			return
		case <-t.C:
		}
		s, ok := n.server()
		if !ok || s.Disabled {
			continue
		}
		n.mu.Lock()
		ip := ""
		if n.sum != nil {
			for _, x := range n.sum.IPs {
				if x.Public && !x.V6 {
					ip = x.IP
					break
				}
			}
		}
		up := n.cmd != nil && n.sshAuthed
		n.mu.Unlock()
		pt := PingPt{T: time.Now().UnixMilli()}
		if ip != "" {
			pt.ICMP = icmpPing(ip)
		}
		if up {
			pt.Tun = n.tunPing(s)
		} else {
			pt.Tun = -1
		}
		n.mu.Lock()
		n.pingIP = ip
		n.pings = append(n.pings, pt)
		if len(n.pings) > pingKeep {
			n.pings = n.pings[len(n.pings)-pingKeep:]
		}
		n.mu.Unlock()
	}
}

// pingSum — под n.mu.
func (n *Node) pingSum() *PingSum {
	if len(n.pings) == 0 {
		return nil
	}
	last := n.pings[len(n.pings)-1]
	ps := &PingSum{IP: n.pingIP, ICMP: last.ICMP, Tun: last.Tun}
	from := time.Now().Add(-5 * time.Minute).UnixMilli()
	var sent, lost, fast int
	var sum float64
	for _, p := range n.pings {
		if p.T < from || p.ICMP == 0 {
			continue
		}
		sent++
		if p.ICMP < 0 {
			lost++
		} else {
			sum += p.ICMP
			if p.ICMP < 1 {
				fast++
			}
		}
	}
	if sent > 0 {
		ps.Loss = float64(lost) / float64(sent) * 100
	}
	if sent-lost > 0 {
		ps.Avg = sum / float64(sent-lost)
		// меньше 1 мс до сервера в интернете не бывает — ICMP отвечает локальный VPN/прокси
		ps.Fake = sent-lost >= 3 && (fast == sent-lost || ps.Avg < 2)
	}
	return ps
}

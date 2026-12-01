package main

// Домены сервера: из сертификатов, nginx (server_name), Caddyfile и настроек 3x-ui.
// Для каждого — куда он резолвится (DNS с самого сервера) и указывает ли на этот сервер.

import (
	"context"
	"net"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type DomainInfo struct {
	Name    string   `json:"name"`
	Sources []string `json:"sources"`       // cert, nginx, caddy, 3x-ui
	IPs     []string `json:"ips,omitempty"` // A/AAAA
	Here    bool     `json:"here"`          // хотя бы один адрес — этого сервера
	Err     string   `json:"err,omitempty"` // не резолвится
	CDN     bool     `json:"cdn,omitempty"` // за Cloudflare и т.п. — адрес не наш, но это нормально
}

var domainCache struct {
	sync.Mutex
	list []DomainInfo
	at   time.Time
}

var (
	serverNameRe = regexp.MustCompile(`(?m)^\s*server_name\s+([^;]+);`)
	caddySiteRe  = regexp.MustCompile(`(?m)^([a-zA-Z0-9*][^\s{]*(?:\s*,\s*[^\s{]+)*)\s*\{`)
	domainRe     = regexp.MustCompile(`^(\*\.)?([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
)

// Cloudflare (основные диапазоны) — домен за прокси резолвится не в наш IP
var cdnNets = func() []*net.IPNet {
	var out []*net.IPNet
	for _, c := range []string{"104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "162.158.0.0/15", "188.114.96.0/20", "141.101.64.0/18", "108.162.192.0/18", "190.93.240.0/20", "197.234.240.0/22", "198.41.128.0/17", "173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "131.0.72.0/22", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32", "2a06:98c0::/29", "2c0f:f248::/32"} {
		if _, n, err := net.ParseCIDR(c); err == nil {
			out = append(out, n)
		}
	}
	return out
}()

func Domains(force bool) []DomainInfo {
	domainCache.Lock()
	defer domainCache.Unlock()
	if !force && time.Since(domainCache.at) < 15*time.Minute && domainCache.list != nil {
		return domainCache.list
	}
	domainCache.list, domainCache.at = scanDomains(), time.Now()
	return domainCache.list
}

func scanDomains() []DomainInfo {
	src := map[string][]string{}
	add := func(name, from string) {
		name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
		name = strings.TrimPrefix(strings.TrimPrefix(name, "https://"), "http://")
		if i := strings.IndexAny(name, ":/"); i > 0 {
			name = name[:i]
		}
		if !domainRe.MatchString(name) || strings.HasSuffix(name, ".local") || strings.HasSuffix(name, ".localhost") || strings.HasSuffix(name, ".arpa") {
			return
		}
		src[name] = appendUniq(src[name], from)
	}
	for _, c := range Certs(false).Certs {
		if c.Status == "old" && c.Foreign {
			continue
		}
		for _, n := range c.Names {
			if net.ParseIP(n) == nil {
				add(n, "cert")
			}
		}
	}
	for _, f := range globAll("/etc/nginx/nginx.conf", "/etc/nginx/conf.d/*.conf", "/etc/nginx/sites-enabled/*") {
		b, _ := os.ReadFile(f)
		for _, m := range serverNameRe.FindAllStringSubmatch(string(b), -1) {
			for _, n := range strings.Fields(m[1]) {
				add(n, "nginx")
			}
		}
	}
	if b, err := os.ReadFile("/etc/caddy/Caddyfile"); err == nil {
		for _, m := range caddySiteRe.FindAllStringSubmatch(string(b), -1) {
			for _, n := range strings.Split(m[1], ",") {
				add(n, "caddy")
			}
		}
	}
	if rows, err := xuiQuery(`select value from settings where key in ('webDomain','subDomain')`); err == nil {
		for _, r := range rows {
			if len(r) > 0 {
				add(r[0], "3x-ui")
			}
		}
	}

	mine := map[string]bool{}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ip, _, err := net.ParseCIDR(a.String()); err == nil {
				mine[ip.String()] = true
			}
		}
	}
	out := make([]DomainInfo, 0, len(src))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for name, from := range src {
		wg.Add(1)
		go func(name string, from []string) {
			defer wg.Done()
			d := DomainInfo{Name: name, Sources: from}
			q := strings.TrimPrefix(name, "*.")
			if strings.HasPrefix(name, "*.") {
				q = "servstat-check." + q // любой поддомен
			}
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			ips, err := net.DefaultResolver.LookupHost(ctx, q)
			cancel()
			if err != nil {
				d.Err = "не резолвится"
				if de, ok := err.(*net.DNSError); ok && !de.IsNotFound {
					d.Err = "DNS не ответил"
				}
			}
			sort.Strings(ips)
			d.IPs = ips
			for _, s := range ips {
				ip := net.ParseIP(s)
				if mine[s] {
					d.Here = true
				}
				for _, n := range cdnNets {
					if ip != nil && n.Contains(ip) {
						d.CDN = true
					}
				}
			}
			mu.Lock()
			out = append(out, d)
			mu.Unlock()
		}(name, from)
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool {
		// сначала указывающие сюда, затем по имени (родитель раньше поддоменов)
		if out[i].Here != out[j].Here {
			return out[i].Here
		}
		return reverseDomain(out[i].Name) < reverseDomain(out[j].Name)
	})
	return out
}

func reverseDomain(s string) string {
	p := strings.Split(s, ".")
	for i, j := 0, len(p)-1; i < j; i, j = i+1, j-1 {
		p[i], p[j] = p[j], p[i]
	}
	return strings.Join(p, ".")
}

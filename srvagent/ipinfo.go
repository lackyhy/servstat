package main

// Сведения о публичных IP сервера: страна, ASN и провайдер (DNS-сервис Team Cymru),
// местоположение и владелец сети (ipgeo.go) и проверка по спам-листам (DNSBL). Запросы делает сам сервер через свой DNS; кэш — 6 часов.

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"time"
)

type BLHit struct {
	List   string `json:"list"`
	Listed bool   `json:"listed"`
	Code   string `json:"code,omitempty"`
	Err    string `json:"err,omitempty"` // не удалось проверить (например, Spamhaus не отвечает публичным DNS)
}

type IPInfo struct {
	IP       string     `json:"ip"`
	Iface    string     `json:"iface"`
	V6       bool       `json:"v6,omitempty"`
	ASN      string     `json:"asn,omitempty"`
	ASName   string     `json:"asName,omitempty"`
	Country  string     `json:"country,omitempty"`
	Prefix   string     `json:"prefix,omitempty"`
	Registry string     `json:"registry,omitempty"`
	PTR      string     `json:"ptr,omitempty"`
	Geo      *IPGeo     `json:"geo,omitempty"`
	Net      *IPNetInfo `json:"net,omitempty"`
	Lists    []BLHit    `json:"lists"`
	Listed   int        `json:"listed"`
	At       int64      `json:"at"`
}

var dnsbls = []string{"zen.spamhaus.org", "bl.spamcop.net", "b.barracudacentral.org", "dnsbl-1.uceprotect.net", "psbl.surriel.com", "dnsbl.dronebl.org", "bl.mailspike.net"}

var ipInfoCache = struct {
	sync.Mutex
	m       map[string]IPInfo
	running bool
}{m: map[string]IPInfo{}}

func publicIPs() []IPInfo {
	var out []IPInfo
	ifs, _ := net.Interfaces()
	for _, it := range ifs {
		if !countedIf(it.Name) {
			continue
		}
		addrs, _ := it.Addrs()
		for _, a := range addrs {
			ip, _, err := net.ParseCIDR(a.String())
			if err != nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsPrivate() || ip.IsMulticast() {
				continue
			}
			out = append(out, IPInfo{IP: ip.String(), Iface: it.Name, V6: ip.To4() == nil})
		}
	}
	return out
}

// IPInfos отдаёт кэш и, если он устарел, обновляет его в фоне (DNSBL-запросы медленные).
func IPInfos(force bool) ([]IPInfo, bool) {
	ips := publicIPs()
	ipInfoCache.Lock()
	defer ipInfoCache.Unlock()
	stale := false
	out := make([]IPInfo, 0, len(ips))
	for _, x := range ips {
		c, ok := ipInfoCache.m[x.IP]
		if !ok || force || time.Since(time.UnixMilli(c.At)) > 6*time.Hour {
			stale = true
		}
		if ok {
			c.Iface = x.Iface
			out = append(out, c)
		} else {
			out = append(out, x)
		}
	}
	if stale && !ipInfoCache.running {
		ipInfoCache.running = true
		go func() {
			res := make([]IPInfo, len(ips))
			var wg sync.WaitGroup
			for i, x := range ips {
				wg.Add(1)
				go func(i int, x IPInfo) { defer wg.Done(); res[i] = lookupIP(x) }(i, x)
			}
			wg.Wait()
			ipInfoCache.Lock()
			for _, r := range res {
				ipInfoCache.m[r.IP] = r
			}
			ipInfoCache.running = false
			ipInfoCache.Unlock()
		}()
	}
	return out, ipInfoCache.running
}

func txt(ctx context.Context, name string) string {
	r, err := net.DefaultResolver.LookupTXT(ctx, name)
	if err != nil || len(r) == 0 {
		return ""
	}
	return r[0]
}

func reverseIP(ip net.IP) string {
	if v4 := ip.To4(); v4 != nil {
		return fmt.Sprintf("%d.%d.%d.%d", v4[3], v4[2], v4[1], v4[0])
	}
	var b strings.Builder
	h := fmt.Sprintf("%032x", []byte(ip.To16()))
	for i := len(h) - 1; i >= 0; i-- {
		b.WriteByte(h[i])
		if i > 0 {
			b.WriteByte('.')
		}
	}
	return b.String()
}

func lookupIP(x IPInfo) IPInfo {
	ip := net.ParseIP(x.IP)
	x.At = time.Now().UnixMilli()
	x.Lists = []BLHit{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// местоположение и владелец сети — по HTTPS, параллельно с DNS-запросами
	var geo *IPGeo
	var nw *IPNetInfo
	done := make(chan struct{}, 2)
	go func() { geo = lookupGeo(ctx, x.IP); done <- struct{}{} }()
	go func() { nw = lookupRDAP(ctx, x.IP); done <- struct{}{} }()
	rev := reverseIP(ip)
	zone := "origin.asn.cymru.com"
	if x.V6 {
		zone = "origin6.asn.cymru.com"
	}
	// «12345 | 1.2.3.0/24 | DE | ripencc | 2010-01-01»
	if t := txt(ctx, rev+"."+zone); t != "" {
		f := strings.Split(t, "|")
		if len(f) >= 3 {
			if a := strings.Fields(f[0]); len(a) > 0 {
				x.ASN = a[0]
			}
			x.Prefix = strings.TrimSpace(f[1])
			x.Country = strings.TrimSpace(f[2])
			if len(f) >= 4 {
				x.Registry = strings.TrimSpace(f[3])
			}
		}
	}
	if x.ASN != "" {
		// «12345 | DE | ripencc | 2010-01-01 | HETZNER-AS, DE»
		if t := txt(ctx, "AS"+x.ASN+".asn.cymru.com"); t != "" {
			f := strings.Split(t, "|")
			x.ASName = strings.TrimSpace(f[len(f)-1])
		}
	}
	if names, err := net.DefaultResolver.LookupAddr(ctx, x.IP); err == nil && len(names) > 0 {
		x.PTR = strings.TrimSuffix(names[0], ".")
	}
	if !x.V6 { // большинство DNSBL — только IPv4
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, bl := range dnsbls {
			wg.Add(1)
			go func(bl string) {
				defer wg.Done()
				h := BLHit{List: bl}
				addrs, err := net.DefaultResolver.LookupHost(ctx, rev+"."+bl)
				switch {
				case err != nil:
					if de, ok := err.(*net.DNSError); !ok || !de.IsNotFound {
						h.Err = "не ответил"
					}
				case len(addrs) > 0:
					h.Code = addrs[0]
					// 127.255.255.x — это не листинг, а отказ: список не отвечает публичным/открытым DNS
					if strings.HasPrefix(h.Code, "127.255.255.") || h.Code == "127.0.0.1" && bl == "dnsbl-1.uceprotect.net" {
						h.Err = "отказ (запросы через публичный DNS не принимаются)"
					} else {
						h.Listed = true
					}
				}
				mu.Lock()
				x.Lists = append(x.Lists, h)
				mu.Unlock()
			}(bl)
		}
		wg.Wait()
		sort.Slice(x.Lists, func(i, j int) bool { return x.Lists[i].List < x.Lists[j].List })
		for _, h := range x.Lists {
			if h.Listed {
				x.Listed++
			}
		}
	}
	<-done
	<-done
	x.Geo, x.Net = geo, nw
	if geo != nil && geo.CountryCode != "" { // где стоит сервер; у Cymru — страна регистрации префикса
		x.Country = strings.ToUpper(geo.CountryCode)
	}
	return x
}

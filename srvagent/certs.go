package main

// SSL-сертификаты на сервере: letsencrypt, acme.sh, caddy и всё, на что ссылаются nginx/xray/3x-ui.
// Для каждого — срок, домены, кто его использует и что реально отдаётся на :443.

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type CertInfo struct {
	Path       string   `json:"path"`
	Names      []string `json:"names"`
	Issuer     string   `json:"issuer"`
	NotAfter   int64    `json:"notAfter"`
	Days       int      `json:"days"` // осталось дней (отрицательно — истёк)
	UsedBy     []string `json:"usedBy,omitempty"`
	Unused     bool     `json:"unused,omitempty"`     // давно истёк и нигде не используется
	Served     bool     `json:"served,omitempty"`     // именно он отдаётся на 127.0.0.1:443 для своего домена
	Superseded bool     `json:"superseded,omitempty"` // для тех же доменов есть более свежий
	Foreign    bool     `json:"foreign,omitempty"`    // выписан на IP, которого нет на сервере
	Status     string   `json:"status"`               // ok, soon, expired, old
}

type CertReport struct {
	Certs   []CertInfo `json:"certs"`
	Warn    int        `json:"warn"` // сколько рабочих истекают в ближайшие 14 дней или уже истекли
	MinDays *int       `json:"minDays,omitempty"`
	MinName string     `json:"minName,omitempty"`
	At      int64      `json:"at"`
}

var certCache struct {
	sync.Mutex
	r  CertReport
	at time.Time
}

func Certs(force bool) CertReport {
	certCache.Lock()
	defer certCache.Unlock()
	if !force && time.Since(certCache.at) < 10*time.Minute && certCache.r.At > 0 {
		return certCache.r
	}
	certCache.r, certCache.at = scanCerts(), time.Now()
	return certCache.r
}

var certRefRe = regexp.MustCompile(`(?m)(?:ssl_certificate|"certificateFile"|tls\s+|webCertFile|subCertFile)\s*[:=]?\s*"?(/[^"\s;]+\.(?:pem|crt|cer))`)

func scanCerts() CertReport {
	paths := map[string]bool{}
	add := func(globs ...string) {
		for _, g := range globs {
			m, _ := filepath.Glob(g)
			for _, p := range m {
				paths[p] = true
			}
		}
	}
	add("/etc/letsencrypt/live/*/cert.pem", "/root/.acme.sh/*/*.cer", "/root/.acme.sh/*/fullchain.cer",
		"/var/lib/caddy/.local/share/caddy/certificates/*/*/*.crt", "/root/.local/share/caddy/certificates/*/*/*.crt",
		"/root/cert/*/fullchain.pem", "/root/cert/*.pem", "/root/cert/*.crt")

	// ссылки из конфигов: кто какой файл использует
	used := map[string][]string{}
	refs := map[string][]string{
		"nginx":   globAll("/etc/nginx/nginx.conf", "/etc/nginx/conf.d/*.conf", "/etc/nginx/sites-enabled/*"),
		"xray":    globAll("/usr/local/x-ui/bin/config.json", "/usr/local/etc/xray/*.json", "/etc/xray/*.json"),
		"caddy":   globAll("/etc/caddy/Caddyfile"),
		"haproxy": globAll("/etc/haproxy/haproxy.cfg"),
	}
	for who, files := range refs {
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil || len(b) > 4<<20 {
				continue
			}
			for _, m := range certRefRe.FindAllStringSubmatch(string(b), -1) {
				used[m[1]] = appendUniq(used[m[1]], who)
				paths[m[1]] = true
			}
		}
	}
	// панель 3x-ui хранит пути к сертификатам в своей базе
	if out, err := xuiQuery(`select key, value from settings where key in ('webCertFile','subCertFile')`); err == nil {
		for _, row := range out {
			if len(row) == 2 && row[1] != "" {
				used[row[1]] = appendUniq(used[row[1]], "3x-ui")
				paths[row[1]] = true
			}
		}
	}

	myIPs := map[string]bool{}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ip, _, err := net.ParseCIDR(a.String()); err == nil {
				myIPs[ip.String()] = true
			}
		}
	}

	var out []CertInfo
	seen := map[string]int{} // один сертификат в разных файлах (domain.cer и fullchain.cer) — одной строкой
	sorted := make([]string, 0, len(paths))
	for p := range paths {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)
	for _, p := range sorted {
		c := parseLeaf(p)
		if c == nil {
			continue
		}
		names := certNames(c)
		ci := CertInfo{Path: p, Names: names, Issuer: c.Issuer.CommonName, NotAfter: c.NotAfter.UnixMilli(),
			Days: int(time.Until(c.NotAfter).Hours() / 24), UsedBy: used[p]}
		if time.Until(c.NotAfter) < 0 {
			ci.Days = int(time.Until(c.NotAfter).Hours()/24) - 1
		}
		key := string(c.Signature)
		if i, ok := seen[key]; ok {
			if len(ci.UsedBy) > 0 && len(out[i].UsedBy) == 0 {
				out[i].Path = p // показываем путь, который реально используется
			}
			out[i].UsedBy = mergeUniq(out[i].UsedBy, ci.UsedBy)
			continue
		}
		seen[key] = len(out)
		allIPs := len(names) > 0
		foreign := false
		for _, n := range names {
			if ip := net.ParseIP(n); ip == nil {
				allIPs = false
			} else if !myIPs[ip.String()] {
				foreign = true
			}
		}
		ci.Foreign = allIPs && foreign
		out = append(out, ci)
	}

	// заменённые: для тех же имён есть сертификат, который живёт дольше
	for i := range out {
		for j := range out {
			if i != j && out[j].NotAfter > out[i].NotAfter && covers(out[j].Names, out[i].Names) {
				out[i].Superseded = true
				break
			}
		}
	}
	// что реально отдаётся на 443 для каждого домена
	for i := range out {
		for _, n := range out[i].Names {
			if net.ParseIP(n) != nil || strings.HasPrefix(n, "*") {
				continue
			}
			if na, ok := probeTLS(n); ok && na == out[i].NotAfter {
				out[i].Served = true
				out[i].UsedBy = appendUniq(out[i].UsedBy, ":443")
				break
			}
		}
	}

	rep := CertReport{At: time.Now().UnixMilli()}
	for i := range out {
		c := &out[i]
		// истёк больше недели назад, а его никто не отдаёт и в конфигах его нет — брошенный, не тревога
		c.Unused = len(c.UsedBy) == 0 && c.Days < -7
		working := len(c.UsedBy) > 0 || (!c.Superseded && !c.Foreign && !c.Unused)
		switch {
		case !working:
			c.Status = "old"
		case c.Days < 0:
			c.Status = "expired"
		case c.Days < soonDays(c.Names):
			c.Status = "soon"
		default:
			c.Status = "ok"
		}
		if c.Status == "expired" || c.Status == "soon" {
			rep.Warn++
		}
		if working && (rep.MinDays == nil || c.Days < *rep.MinDays) {
			d := c.Days
			rep.MinDays, rep.MinName = &d, strings.Join(c.Names, ", ")
		}
	}
	// в сводке — самый срочный из тревожных (если есть), чтобы тревога называла нужный сертификат
	var wmin *CertInfo
	for i := range out {
		if c := &out[i]; (c.Status == "expired" || c.Status == "soon") && (wmin == nil || c.Days < wmin.Days) {
			wmin = c
		}
	}
	if wmin != nil {
		d := wmin.Days
		rep.MinDays, rep.MinName = &d, strings.Join(wmin.Names, ", ")
	}
	sort.Slice(out, func(i, j int) bool {
		oi, oj := out[i].Status == "old", out[j].Status == "old"
		if oi != oj {
			return !oi
		}
		return out[i].NotAfter < out[j].NotAfter
	})
	rep.Certs = out
	if rep.Certs == nil {
		rep.Certs = []CertInfo{}
	}
	return rep
}

func covers(big, small []string) bool {
	if len(small) == 0 {
		return false
	}
	set := map[string]bool{}
	for _, n := range big {
		set[n] = true
	}
	for _, n := range small {
		if !set[n] {
			return false
		}
	}
	return true
}

func certNames(c *x509.Certificate) []string {
	var n []string
	n = append(n, c.DNSNames...)
	for _, ip := range c.IPAddresses {
		n = append(n, ip.String())
	}
	if len(n) == 0 && c.Subject.CommonName != "" {
		n = append(n, c.Subject.CommonName)
	}
	sort.Strings(n)
	return n
}

func parseLeaf(p string) *x509.Certificate {
	b, err := os.ReadFile(p)
	if err != nil || len(b) > 1<<20 {
		return nil
	}
	for {
		var blk *pem.Block
		blk, b = pem.Decode(b)
		if blk == nil {
			return nil
		}
		if blk.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(blk.Bytes)
		if err != nil {
			return nil
		}
		if c.IsCA { // ca.cer от acme.sh — не наш
			return nil
		}
		return c
	}
}

func probeTLS(sni string) (int64, bool) {
	d := &net.Dialer{Timeout: 2 * time.Second}
	conn, err := tls.DialWithDialer(d, "tcp", "127.0.0.1:443", &tls.Config{ServerName: sni, InsecureSkipVerify: true})
	if err != nil {
		return 0, false
	}
	defer conn.Close()
	cs := conn.ConnectionState()
	if len(cs.PeerCertificates) == 0 {
		return 0, false
	}
	return cs.PeerCertificates[0].NotAfter.UnixMilli(), true
}

func globAll(globs ...string) []string {
	var out []string
	for _, g := range globs {
		m, _ := filepath.Glob(g)
		out = append(out, m...)
	}
	return out
}

func mergeUniq(a, b []string) []string {
	for _, v := range b {
		a = appendUniq(a, v)
	}
	return a
}

// soonDays — за сколько дней предупреждать. Сертификаты Let's Encrypt на IP живут 6 дней и
// продлеваются каждые 3–4 дня: для них «скоро» — меньше 2 дней, иначе тревога висела бы всегда.
func soonDays(names []string) int {
	if len(names) == 0 {
		return 14
	}
	for _, n := range names {
		if net.ParseIP(n) == nil {
			return 14
		}
	}
	return 2
}

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

func run(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LANG=C.UTF-8", "SYSTEMD_COLORS=0", "SYSTEMD_PAGER=", "PAGER=cat")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil && errb.Len() > 0 {
		err = errors.New(strings.TrimSpace(errb.String()))
	}
	return out.String(), err
}

// ---------- systemd ----------

type Service struct {
	Unit     string `json:"unit"`
	Load     string `json:"load"`
	Active   string `json:"active"`
	Sub      string `json:"sub"`
	Desc     string `json:"desc"`
	Enabled  string `json:"enabled"`
	PID      int    `json:"pid"`
	Mem      uint64 `json:"mem"`
	Restarts int    `json:"restarts"`
	Since    string `json:"since"`
	Origin   string `json:"origin,omitempty"` // system — штатный, user — поставлен пользователем
	Pkg      string `json:"pkg,omitempty"`
	Path     string `json:"path,omitempty"`
}

var unitRe = regexp.MustCompile(`^[A-Za-z0-9@._:\-\\]+$`)

func listServices() ([]Service, error) {
	out, err := run(15*time.Second, "systemctl", "list-units", "--type=service", "--all", "--no-legend", "--plain", "--no-pager")
	if err != nil && out == "" {
		return nil, err
	}
	byUnit := map[string]*Service{}
	var list []*Service
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 4 {
			continue
		}
		s := &Service{Unit: f[0], Load: f[1], Active: f[2], Sub: f[3], Desc: strings.Join(f[4:], " ")}
		byUnit[s.Unit] = s
		list = append(list, s)
	}
	if uf, _ := run(15*time.Second, "systemctl", "list-unit-files", "--type=service", "--no-legend", "--no-pager"); uf != "" {
		for _, l := range strings.Split(uf, "\n") {
			f := strings.Fields(l)
			if len(f) < 2 {
				continue
			}
			if s, ok := byUnit[f[0]]; ok {
				s.Enabled = f[1]
			} else if !strings.Contains(f[0], "@.") {
				s := &Service{Unit: f[0], Load: "-", Active: "inactive", Sub: "dead", Enabled: f[1]}
				byUnit[f[0]] = s
				list = append(list, s)
			}
		}
	}
	var active []string
	for _, s := range list {
		if s.Active == "active" || s.Active == "activating" || s.Active == "reloading" {
			active = append(active, s.Unit)
		}
	}
	if len(active) > 0 {
		args := append([]string{"show", "--no-pager", "-p", "Id,MainPID,MemoryCurrent,NRestarts,ActiveEnterTimestamp"}, active...)
		if sh, _ := run(15*time.Second, "systemctl", args...); sh != "" {
			for _, block := range strings.Split(sh, "\n\n") {
				kv := map[string]string{}
				for _, l := range strings.Split(block, "\n") {
					if k, v, ok := strings.Cut(l, "="); ok {
						kv[k] = v
					}
				}
				s, ok := byUnit[kv["Id"]]
				if !ok {
					continue
				}
				s.PID = atoi(kv["MainPID"])
				if m, err := strconv.ParseUint(kv["MemoryCurrent"], 10, 64); err == nil && m < 1<<60 {
					s.Mem = m
				}
				s.Restarts = atoi(kv["NRestarts"])
				s.Since = kv["ActiveEnterTimestamp"]
			}
		}
	}
	units := make([]string, 0, len(list))
	for _, s := range list {
		units = append(units, s.Unit)
	}
	orig := serviceOrigins(units)
	res := make([]Service, len(list))
	for i, s := range list {
		if o, ok := orig[s.Unit]; ok {
			s.Origin, s.Pkg, s.Path = o.Origin, o.Pkg, o.Path
		}
		res[i] = *s
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Unit < res[j].Unit })
	return res, nil
}

// ---------- журналы ----------

var sinceRe = regexp.MustCompile(`^\d+[mhd]$`)

func journal(unit, prio, since, q string, n int, kernel bool) ([]string, error) {
	args := []string{"--no-pager", "-o", "short-iso", "-n", strconv.Itoa(n)}
	if unit != "" {
		if !unitRe.MatchString(unit) {
			return nil, errors.New("неверное имя юнита")
		}
		args = append(args, "-u", unit)
	}
	if p, err := strconv.Atoi(prio); err == nil && p >= 0 && p <= 7 {
		args = append(args, "-p", strconv.Itoa(p))
	}
	if since != "" {
		if !sinceRe.MatchString(since) {
			return nil, errors.New("неверный период")
		}
		args = append(args, "--since", "-"+since)
	}
	if kernel {
		args = append(args, "-k")
	}
	if q != "" {
		args = append(args, "--case-sensitive=false", "-g", q)
	}
	out, err := run(20*time.Second, "journalctl", args...)
	if err != nil && strings.TrimSpace(out) == "" {
		if strings.Contains(err.Error(), "No entries") {
			return []string{}, nil
		}
		return nil, err
	}
	return splitLines(out), nil
}

func splitLines(s string) []string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return []string{}
	}
	return strings.Split(s, "\n")
}

type LogFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Mod  int64  `json:"mod"`
}

func listLogFiles() []LogFile {
	var out []LogFile
	filepath.WalkDir("/var/log", func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != "/var/log" && (strings.Count(p, "/") > 4 || d.Name() == "journal") {
				return filepath.SkipDir
			}
			return nil
		}
		n := d.Name()
		if strings.HasSuffix(n, ".gz") || strings.HasSuffix(n, ".xz") || strings.HasSuffix(n, ".zst") || strings.HasSuffix(n, ".bz2") {
			return nil
		}
		if n == "wtmp" || n == "btmp" || n == "lastlog" || n == "faillog" {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return nil
		}
		out = append(out, LogFile{p, info.Size(), info.ModTime().UnixMilli()})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Mod > out[j].Mod })
	return out
}

func tailFile(path string, n int, q string) ([]string, error) {
	clean := filepath.Clean(path)
	real, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(clean, "/var/log/") || !strings.HasPrefix(real, "/var/log/") {
		return nil, errors.New("можно читать только файлы из /var/log")
	}
	f, err := os.Open(real)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, _ := f.Stat()
	const maxRead = 8 << 20
	off := st.Size() - maxRead
	if off < 0 {
		off = 0
	}
	f.Seek(off, io.SeekStart)
	b, _ := io.ReadAll(io.LimitReader(f, maxRead))
	lines := splitLines(string(b))
	if off > 0 && len(lines) > 0 {
		lines = lines[1:]
	}
	if q != "" {
		ql := strings.ToLower(q)
		filtered := lines[:0]
		for _, l := range lines {
			if strings.Contains(strings.ToLower(l), ql) {
				filtered = append(filtered, l)
			}
		}
		lines = filtered
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines, nil
}

// ---------- SSH ----------

type SSHAttacker struct {
	IP    string   `json:"ip"`
	Conns int      `json:"conns"`
	Users []string `json:"users"`
	First int64    `json:"first"`
	Last  int64    `json:"last"`
}

type SSHLogin struct {
	TS     int64  `json:"ts"`
	User   string `json:"user"`
	IP     string `json:"ip"`
	Method string `json:"method"`
}

type SSHReport struct {
	Hours     int           `json:"hours"`
	Failed    int           `json:"failed"`
	UniqueIPs int           `json:"uniqueIps"`
	Attackers []SSHAttacker `json:"attackers"`
	Logins    []SSHLogin    `json:"logins"`
	Buckets   []int         `json:"buckets"`
	BucketSec int64         `json:"bucketSec"`
	From      int64         `json:"from"`
	Sessions  []Sock        `json:"sessions"`
	Err       string        `json:"err,omitempty"`
}

var (
	reJLine    = regexp.MustCompile(`^(\d+)\.\d+ \S+ ([\w.-]+)\[(\d+)\]: (.*)$`)
	reAccepted = regexp.MustCompile(`Accepted (\S+) for (\S+) from (\S+) port`)
	reFailPats = []*regexp.Regexp{
		regexp.MustCompile(`Failed \S+ for (?:invalid user )?(\S*) from (\S+) port`),
		regexp.MustCompile(`Invalid user (\S*) from (\S+) port`),
		regexp.MustCompile(`(?:Connection closed|Disconnected) (?:by|from) (?:invalid|authenticating) user (\S*) (\S+) port \d+ \[preauth\]`),
		regexp.MustCompile(`()Unable to negotiate with (\S+) port`),
		regexp.MustCompile(`()banner exchange: Connection from (\S+) port \d+: invalid format`),
		regexp.MustCompile(`()Connection (?:closed|reset) by (\S+) port \d+ \[preauth\]`),
	}
)

func sshReport(hours int, snap *SockSnap) SSHReport {
	rep := SSHReport{Hours: hours}
	now := time.Now().Unix()
	rep.From = now - int64(hours)*3600
	nb := 48
	rep.BucketSec = int64(hours) * 3600 / int64(nb)
	rep.Buckets = make([]int, nb)

	out, err := run(30*time.Second, "journalctl", "--no-pager", "-o", "short-unix", "--since", "-"+strconv.Itoa(hours)+"h",
		"_COMM=sshd", "_COMM=sshd-session", "_COMM=sshd-auth")
	if err != nil && out == "" && !strings.Contains(err.Error(), "No entries") {
		rep.Err = err.Error()
	}
	type att struct {
		conns map[string]bool
		users map[string]int
		first int64
		last  int64
	}
	byIP := map[string]*att{}
	seenConn := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		m := reJLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		ts, _ := strconv.ParseInt(m[1], 10, 64)
		pid, msg := m[3], m[4]
		if a := reAccepted.FindStringSubmatch(msg); a != nil {
			rep.Logins = append(rep.Logins, SSHLogin{TS: ts, Method: a[1], User: a[2], IP: a[3]})
			continue
		}
		for _, re := range reFailPats {
			f := re.FindStringSubmatch(msg)
			if f == nil {
				continue
			}
			ip := f[2]
			if _, err := netip.ParseAddr(ip); err != nil {
				break
			}
			a := byIP[ip]
			if a == nil {
				a = &att{conns: map[string]bool{}, users: map[string]int{}, first: ts}
				byIP[ip] = a
			}
			a.last = ts
			if f[1] != "" {
				a.users[f[1]]++
			}
			key := pid + "|" + ip
			if !a.conns[key] {
				a.conns[key] = true
				if !seenConn[key] {
					seenConn[key] = true
					rep.Failed++
					if b := int((ts - rep.From) / rep.BucketSec); b >= 0 && b < nb {
						rep.Buckets[b]++
					}
				}
			}
			break
		}
	}
	rep.UniqueIPs = len(byIP)
	for ip, a := range byIP {
		at := SSHAttacker{IP: ip, Conns: len(a.conns), First: a.first, Last: a.last}
		type uc struct {
			u string
			c int
		}
		var us []uc
		for u, c := range a.users {
			us = append(us, uc{u, c})
		}
		sort.Slice(us, func(i, j int) bool { return us[i].c > us[j].c })
		for i := 0; i < len(us) && i < 5; i++ {
			at.Users = append(at.Users, us[i].u)
		}
		rep.Attackers = append(rep.Attackers, at)
	}
	sort.Slice(rep.Attackers, func(i, j int) bool { return rep.Attackers[i].Conns > rep.Attackers[j].Conns })
	if len(rep.Attackers) > 200 {
		rep.Attackers = rep.Attackers[:200]
	}
	sort.Slice(rep.Logins, func(i, j int) bool { return rep.Logins[i].TS > rep.Logins[j].TS })
	if len(rep.Logins) > 100 {
		rep.Logins = rep.Logins[:100]
	}
	for _, s := range snap.Socks {
		if strings.HasPrefix(s.Proc, "sshd") && s.State == "ESTABLISHED" && strings.HasPrefix(s.Proto, "tcp") {
			rep.Sessions = append(rep.Sessions, s)
		}
	}
	return rep
}

// ---------- firewall / docker ----------

func firewall() map[string]string {
	res := map[string]string{}
	for _, c := range [][]string{{"nft", "list", "ruleset"}, {"iptables-save"}, {"ip6tables-save"}, {"ufw", "status", "verbose"}} {
		if _, err := exec.LookPath(c[0]); err != nil {
			continue
		}
		out, err := run(10*time.Second, c[0], c[1:]...)
		if err != nil && out == "" {
			out = "ошибка: " + err.Error()
		}
		res[strings.Join(c, " ")] = out
	}
	return res
}

// ---------- обратный DNS (асинхронный, с кэшем) ----------

type RDNS struct {
	mu    sync.Mutex
	cache map[string]string
	q     chan string
}

func NewRDNS() *RDNS {
	r := &RDNS{cache: map[string]string{}, q: make(chan string, 512)}
	for i := 0; i < 4; i++ {
		go r.worker()
	}
	return r
}

func (r *RDNS) Get(ip string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if v, ok := r.cache[ip]; ok {
		return v
	}
	a, err := netip.ParseAddr(ip)
	if err != nil || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsUnspecified() {
		r.cache[ip] = ""
		return ""
	}
	if len(r.cache) > 20000 {
		r.cache = map[string]string{}
	}
	select {
	case r.q <- ip:
		r.cache[ip] = ""
	default:
	}
	return ""
}

func (r *RDNS) worker() {
	for ip := range r.q {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		names, _ := net.DefaultResolver.LookupAddr(ctx, ip)
		cancel()
		name := ""
		if len(names) > 0 {
			name = strings.TrimSuffix(names[0], ".")
		}
		r.mu.Lock()
		r.cache[ip] = name
		r.mu.Unlock()
	}
}

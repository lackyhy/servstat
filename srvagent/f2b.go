package main

// fail2ban: jail'ы и их настройки, кто сейчас в бане и до какого времени, история из логов
// (включая ротированные .gz), график по дням, топ IP, бан/разбан, проверка «слепых» jail'ов.

import (
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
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

type F2BBan struct {
	IP    string `json:"ip"`
	Jail  string `json:"jail"`
	At    int64  `json:"at"`
	Until int64  `json:"until"`
}

type F2BJail struct {
	Name         string   `json:"name"`
	Source       string   `json:"source"`
	CurFailed    int      `json:"curFailed"`
	TotalFailed  int      `json:"totalFailed"`
	CurBanned    int      `json:"curBanned"`
	TotalBanned  int      `json:"totalBanned"`
	BanTime      int      `json:"banTime"`
	FindTime     int      `json:"findTime"`
	MaxRetry     int      `json:"maxRetry"`
	Banned       []F2BBan `json:"banned"`
	Warnings     []string `json:"warnings,omitempty"`
}

type F2BEvent struct {
	TS     int64  `json:"ts"`
	Jail   string `json:"jail"`
	Action string `json:"action"` // Ban, Unban, Found, Restore Ban, Increase Ban
	IP     string `json:"ip"`
}

type F2BTop struct {
	IP    string   `json:"ip"`
	Bans  int      `json:"bans"`
	Found int      `json:"found"`
	Jails []string `json:"jails"`
	Last  int64    `json:"last"`
}

type F2BReport struct {
	Available bool       `json:"available"`
	Running   bool       `json:"running"`
	Version   string     `json:"version,omitempty"`
	Error     string     `json:"error,omitempty"`
	Jails     []F2BJail  `json:"jails"`
	Banned    []F2BBan   `json:"banned"`
	Events    []F2BEvent `json:"events"`
	Days      []F2BDay   `json:"days"`
	Top       []F2BTop   `json:"top"`
	Bans24h   int        `json:"bans24h"`
	Found24h  int        `json:"found24h"`
	LogFrom   int64      `json:"logFrom"`
}

type F2BDay struct {
	Day   string `json:"day"`
	Bans  int    `json:"bans"`
	Found int    `json:"found"`
}

var (
	f2bMu       sync.Mutex
	f2bLogCache struct {
		at     time.Time
		events []F2BEvent
	}
	reF2BLine = regexp.MustCompile(`^(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d),\d+ fail2ban\.\w+\s+\[\d+\]: \w+\s+\[([^\]]+)\] (Restore Ban|Increase Ban|Ban|Unban|Found) (\S+)`)
	jailRe    = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)
)

func f2b(args ...string) (string, error) {
	return run(10*time.Second, "fail2ban-client", args...)
}

func f2bField(out, key string) string {
	for _, l := range strings.Split(out, "\n") {
		if i := strings.Index(l, key); i >= 0 {
			return strings.TrimSpace(l[i+len(key):])
		}
	}
	return ""
}

func Fail2Ban() F2BReport {
	rep := F2BReport{Jails: []F2BJail{}, Banned: []F2BBan{}, Events: []F2BEvent{}, Top: []F2BTop{}}
	if _, err := exec.LookPath("fail2ban-client"); err != nil {
		return rep
	}
	rep.Available = true
	if v, err := f2b("version"); err == nil {
		rep.Version = strings.TrimSpace(v)
	}
	st, err := f2b("status")
	if err != nil {
		rep.Error = strings.TrimSpace(err.Error())
	} else {
		rep.Running = true
	}
	var names []string
	for _, n := range strings.Split(f2bField(st, "Jail list:"), ",") {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	sessUnit := "?" // лениво: из какого юнита пишет sshd-session ("" — не пишет вовсе)
	for _, name := range names {
		j := F2BJail{Name: name, Banned: []F2BBan{}}
		out, _ := f2b("status", name)
		j.CurFailed, j.TotalFailed = atoi(f2bField(out, "Currently failed:")), atoi(f2bField(out, "Total failed:"))
		j.CurBanned, j.TotalBanned = atoi(f2bField(out, "Currently banned:")), atoi(f2bField(out, "Total banned:"))
		if f := f2bField(out, "File list:"); f != "" {
			j.Source = f
		} else if m := f2bField(out, "Journal matches:"); m != "" {
			j.Source = "journal: " + m
		}
		for k, dst := range map[string]*int{"bantime": &j.BanTime, "findtime": &j.FindTime, "maxretry": &j.MaxRetry} {
			v, _ := f2b("get", name, k)
			*dst = atoi(strings.TrimSpace(v))
		}
		if bo, err := f2b("get", name, "banip", "--with-time"); err == nil {
			for _, l := range splitLines(bo) {
				// 1.2.3.4 	2026-11-30 10:00:00 + 86400 = 2026-12-01 10:00:00
				f := strings.Fields(l)
				if len(f) < 1 {
					continue
				}
				if _, err := netip.ParseAddr(f[0]); err != nil {
					continue
				}
				b := F2BBan{IP: f[0], Jail: name}
				if len(f) >= 8 {
					if t, err := time.ParseInLocation("2006-01-02 15:04:05", f[1]+" "+f[2], time.Local); err == nil {
						b.At = t.UnixMilli()
					}
					if t, err := time.ParseInLocation("2006-01-02 15:04:05", f[6]+" "+f[7], time.Local); err == nil {
						b.Until = t.UnixMilli()
					}
				}
				j.Banned = append(j.Banned, b)
			}
		}
		// «слепой» sshd-jail: OpenSSH 10 пишет попытки входа от имени sshd-session.
		// В journalmatch «+» — это ИЛИ между группами, внутри группы условия через пробел — И.
		if strings.HasPrefix(j.Source, "journal:") && strings.Contains(j.Source, "sshd") {
			if sessUnit == "?" {
				sessUnit = sshdSessionUnit()
			}
			if sessUnit != "" && !journalMatchSees(strings.TrimPrefix(j.Source, "journal: "), map[string]string{"_COMM": "sshd-session", "_SYSTEMD_UNIT": sessUnit}) {
				j.Warnings = append(j.Warnings, "правило journalmatch не захватывает записи sshd-session (OpenSSH 10 пишет попытки входа от этого имени, юнит "+sessUnit+") — неудачные входы fail2ban не видит. Добавьте в journalmatch «+ _COMM=sshd-session» и перезапустите fail2ban.")
			}
		}
		if j.Source != "" && !strings.HasPrefix(j.Source, "journal:") {
			for _, f := range strings.Fields(strings.ReplaceAll(j.Source, ",", " ")) {
				if _, err := os.Stat(f); err != nil {
					j.Warnings = append(j.Warnings, "файл лога "+f+" не найден — jail ничего не видит")
				}
			}
		}
		rep.Banned = append(rep.Banned, j.Banned...)
		rep.Jails = append(rep.Jails, j)
	}
	sort.Slice(rep.Banned, func(a, b int) bool { return rep.Banned[a].At > rep.Banned[b].At })

	events := f2bEvents()
	now := time.Now()
	dayIdx := map[string]int{}
	for i := 13; i >= 0; i-- {
		d := now.AddDate(0, 0, -i).Format("2006-01-02")
		dayIdx[d] = len(rep.Days)
		rep.Days = append(rep.Days, F2BDay{Day: d})
	}
	top := map[string]*F2BTop{}
	for _, e := range events {
		if rep.LogFrom == 0 || e.TS < rep.LogFrom {
			rep.LogFrom = e.TS
		}
		isBan := e.Action == "Ban"
		recent := now.UnixMilli()-e.TS < 86400_000
		if i, ok := dayIdx[time.UnixMilli(e.TS).Format("2006-01-02")]; ok {
			if isBan {
				rep.Days[i].Bans++
			} else if e.Action == "Found" {
				rep.Days[i].Found++
			}
		}
		if recent && isBan {
			rep.Bans24h++
		}
		if recent && e.Action == "Found" {
			rep.Found24h++
		}
		if isBan || e.Action == "Found" {
			t := top[e.IP]
			if t == nil {
				t = &F2BTop{IP: e.IP}
				top[e.IP] = t
			}
			if isBan {
				t.Bans++
			} else {
				t.Found++
			}
			if e.TS > t.Last {
				t.Last = e.TS
			}
			if !contains(t.Jails, e.Jail) {
				t.Jails = append(t.Jails, e.Jail)
			}
		}
	}
	for _, t := range top {
		rep.Top = append(rep.Top, *t)
	}
	sort.Slice(rep.Top, func(a, b int) bool {
		if rep.Top[a].Bans != rep.Top[b].Bans {
			return rep.Top[a].Bans > rep.Top[b].Bans
		}
		return rep.Top[a].Found > rep.Top[b].Found
	})
	if len(rep.Top) > 50 {
		rep.Top = rep.Top[:50]
	}
	// последние события (без Found — их слишком много), новые сверху
	for i := len(events) - 1; i >= 0 && len(rep.Events) < 200; i-- {
		if events[i].Action != "Found" {
			rep.Events = append(rep.Events, events[i])
		}
	}
	return rep
}

func contains(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

// f2bEvents читает fail2ban.log и ротированные копии (до 30 дней), кэш 30 с.
func f2bEvents() []F2BEvent {
	f2bMu.Lock()
	defer f2bMu.Unlock()
	if time.Since(f2bLogCache.at) < 30*time.Second {
		return f2bLogCache.events
	}
	files, _ := filepath.Glob("/var/log/fail2ban.log*")
	sort.Slice(files, func(a, b int) bool { return logIndex(files[a]) > logIndex(files[b]) }) // от старых к новым
	cutoff := time.Now().AddDate(0, 0, -30)
	var ev []F2BEvent
	for _, f := range files {
		fh, err := os.Open(f)
		if err != nil {
			continue
		}
		st, _ := fh.Stat()
		if st != nil && st.ModTime().Before(cutoff) {
			fh.Close()
			continue
		}
		var r io.Reader = fh
		if strings.HasSuffix(f, ".gz") {
			gz, err := gzip.NewReader(fh)
			if err != nil {
				fh.Close()
				continue
			}
			r = gz
		}
		sc := bufio.NewScanner(io.LimitReader(r, 64<<20))
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			m := reF2BLine.FindStringSubmatch(sc.Text())
			if m == nil {
				continue
			}
			t, err := time.ParseInLocation("2006-01-02 15:04:05", m[1], time.Local)
			if err != nil || t.Before(cutoff) {
				continue
			}
			ev = append(ev, F2BEvent{TS: t.UnixMilli(), Jail: m[2], Action: m[3], IP: m[4]})
		}
		fh.Close()
	}
	sort.SliceStable(ev, func(a, b int) bool { return ev[a].TS < ev[b].TS })
	f2bLogCache.at, f2bLogCache.events = time.Now(), ev
	return ev
}

func logIndex(name string) int {
	b := strings.TrimSuffix(filepath.Base(name), ".gz")
	if i := strings.LastIndexByte(b, '.'); i >= 0 {
		if n, err := strconv.Atoi(b[i+1:]); err == nil {
			return n
		}
	}
	return 0
}

func F2BAction(action, jail, ip string) (string, error) {
	if !jailRe.MatchString(jail) {
		return "", errors.New("неверное имя jail")
	}
	a, err := netip.ParsePrefix(ip)
	if err != nil {
		addr, err2 := netip.ParseAddr(ip)
		if err2 != nil {
			return "", errors.New("неверный IP")
		}
		a = netip.PrefixFrom(addr, addr.BitLen())
	}
	if a.Addr().IsLoopback() {
		return "", errors.New("loopback банить нельзя")
	}
	var out string
	switch action {
	case "ban":
		out, err = f2b("set", jail, "banip", ip)
	case "unban":
		out, err = f2b("set", jail, "unbanip", ip)
	default:
		return "", errors.New("неизвестное действие")
	}
	f2bMu.Lock()
	f2bLogCache.at = time.Time{}
	f2bMu.Unlock()
	if err != nil {
		return "", fmt.Errorf("%v %s", err, strings.TrimSpace(out))
	}
	return strings.TrimSpace(out), nil
}

// sshdSessionUnit — юнит, из которого в журнал пишет sshd-session за последнюю неделю ("" — таких записей нет).
func sshdSessionUnit() string {
	// после входа процесс переезжает в session-N.scope; попытки входа пишутся из службы (ssh.service / sshd.service)
	out, _ := run(15*time.Second, "journalctl", "--no-pager", "-q", "-n", "300", "--since", "-7d", "-o", "export", "_COMM=sshd-session")
	if strings.TrimSpace(out) == "" {
		return ""
	}
	for _, l := range strings.Split(out, "\n") {
		if u, ok := strings.CutPrefix(l, "_SYSTEMD_UNIT="); ok && strings.HasSuffix(u, ".service") {
			return u
		}
	}
	return "" // только scope'ы сессий — судить не по чему
}

// journalMatchSees — попадёт ли запись с полями entry под journalmatch (группы через «+» — ИЛИ, условия в группе — И).
func journalMatchSees(match string, entry map[string]string) bool {
	for _, group := range strings.Split(match, "+") {
		terms := strings.Fields(group)
		if len(terms) == 0 {
			continue
		}
		ok := true
		for _, t := range terms {
			k, v, found := strings.Cut(t, "=")
			if !found {
				continue
			}
			if ev, known := entry[k]; known && ev != v {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

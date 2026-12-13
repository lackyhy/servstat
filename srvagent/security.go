package main

// Безопасность для сводки по всем серверам: ядро (нужна ли перезагрузка), обновления безопасности
// с номерами CVE (из журнала изменений пакета, кэшируется), SSH-ключи с тем, когда каждым входили
// последний раз (по журналу sshd), и удаление ключа.

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type SecKernel struct {
	Running    string   `json:"running"`
	Newest     string   `json:"newest"`
	Installed  []string `json:"installed"`
	Reboot     bool     `json:"reboot"`
	RebootPkgs []string `json:"rebootPkgs,omitempty"`
	Since      int64    `json:"since,omitempty"` // когда появился reboot-required
	CVEs       []string `json:"cves,omitempty"`  // исправлены в установленном ядре, но работает старое
}

type SecUpdate struct {
	Pkg  string   `json:"pkg"`
	Src  string   `json:"src,omitempty"`
	Cur  string   `json:"cur"`
	New  string   `json:"new"`
	CVEs []string `json:"cves,omitempty"`
}

type SecKey struct {
	User     string `json:"user"`
	FP       string `json:"fp"`
	Comment  string `json:"comment"`
	File     string `json:"file"`
	MTime    int64  `json:"mtime"`
	LastUsed int64  `json:"lastUsed,omitempty"`
	LastFrom string `json:"lastFrom,omitempty"`
	Uses     int    `json:"uses,omitempty"` // входов за 90 дней
}

type SecReport struct {
	T          int64       `json:"t"`
	Kernel     SecKernel   `json:"kernel"`
	PkgMgr     string      `json:"pkgMgr"`
	Updates    []SecUpdate `json:"updates"`
	CVEPending bool        `json:"cvePending,omitempty"`
	Keys       []SecKey    `json:"keys"`
	LogDays    int         `json:"logDays"` // самый старый найденный вход по ключу — столько дней назад
	Err        string      `json:"err,omitempty"`
}

var sec = struct {
	sync.Mutex
	rep     *SecReport
	cve     map[string][]string // «источник=версия» → CVE
	cveBusy bool
}{cve: map[string][]string{}}

const cveCacheFile = "/var/lib/srvagent/cve-cache.json"

func securityRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/security", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, secReport(r.URL.Query().Get("fresh") == "1"))
	})
	mux.HandleFunc("POST /api/security/key/remove", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			User  string `json:"user"`
			FP    string `json:"fp"`
			Force bool   `json:"force"`
		}
		if err := readJSON(r, &q); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		n, err := secKeyRemove(q.User, q.FP, q.Force)
		if err != nil {
			writeErr(w, 409, err.Error())
			return
		}
		writeJSON(w, map[string]any{"removed": n})
	})
}

func secReport(fresh bool) *SecReport {
	sec.Lock()
	if !fresh && sec.rep != nil && time.Since(time.UnixMilli(sec.rep.T)) < 10*time.Minute {
		r := *sec.rep
		sec.Unlock()
		secFillCVE(&r)
		return &r
	}
	sec.Unlock()
	r := &SecReport{T: time.Now().UnixMilli()}
	r.Kernel = secKernel()
	r.PkgMgr, r.Updates = secUpdates()
	r.Keys, r.LogDays = secKeys()
	sec.Lock()
	sec.rep = r
	sec.Unlock()
	c := *r
	secFillCVE(&c)
	if c.CVEPending {
		go secFetchCVE(r.Updates)
	}
	return &c
}

// ---------- ядро ----------
func secKernel() SecKernel {
	k := SecKernel{}
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		k.Running = strings.TrimSpace(string(b))
	}
	fs, _ := filepath.Glob("/boot/vmlinuz-*")
	for _, f := range fs {
		v := strings.TrimPrefix(filepath.Base(f), "vmlinuz-")
		if v == "" || strings.HasSuffix(v, ".old") || strings.Contains(v, "rescue") {
			continue
		}
		k.Installed = append(k.Installed, v)
	}
	sort.Slice(k.Installed, func(i, j int) bool { return verLess(k.Installed[i], k.Installed[j]) })
	if n := len(k.Installed); n > 0 {
		k.Newest = k.Installed[n-1]
	}
	if st, err := os.Stat("/var/run/reboot-required"); err == nil {
		k.Reboot, k.Since = true, st.ModTime().UnixMilli()
		pk, _ := os.ReadFile("/var/run/reboot-required.pkgs")
		k.RebootPkgs = uniqStr(sortedStr(strings.Fields(string(pk))))
	}
	if k.Newest != "" && k.Running != "" && k.Newest != k.Running && verLess(k.Running, k.Newest) {
		k.Reboot = true
		k.CVEs = kernelCVEs(k.Running, k.Newest)
	}
	return k
}

// kernelCVEs — CVE из журнала изменений установленного нового ядра, исправленные после версии
// работающего (журнал лежит на диске, сеть не нужна). Кэшируется по паре версий.
func kernelCVEs(running, newest string) []string {
	key := "kernel2:" + running + ">" + newest
	sec.Lock()
	if len(sec.cve) == 0 {
		if b, err := os.ReadFile(cveCacheFile); err == nil {
			json.Unmarshal(b, &sec.cve)
		}
	}
	c, ok := sec.cve[key]
	sec.Unlock()
	if ok {
		return c
	}
	curVer, _ := run(5*time.Second, "dpkg-query", "-W", "-f=${Version}", "linux-image-"+running)
	curVer = strings.TrimSpace(curVer)
	// у Ubuntu подробный журнал — в linux-modules/linux-headers, у linux-image короткий; у Debian — changelog.gz.
	// Берём самый большой из пакетов этой версии ядра.
	base := newest
	if i := strings.LastIndex(base, "-"); i > 0 {
		if _, err := strconv.Atoi(base[i+1:]); err != nil {
			base = base[:i] // 6.8.0-155-generic → 6.8.0-155
		}
	}
	var fn string
	var best int64
	for _, pat := range []string{"/usr/share/doc/linux-*" + base + "*/changelog.Debian.gz", "/usr/share/doc/linux-*" + base + "*/changelog.gz"} {
		m, _ := filepath.Glob(pat)
		for _, f := range m {
			if st, err := os.Stat(f); err == nil && st.Size() > best {
				fn, best = f, st.Size()
			}
		}
	}
	if fn == "" || curVer == "" {
		return nil
	}
	f, err := os.Open(fn)
	if err != nil {
		return nil
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil
	}
	var cves []string
	seen := map[string]bool{}
	sc := bufio.NewScanner(zr) // журнал ядра — мегабайты, читаем только до нужной записи
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		l := sc.Text()
		if l != "" && l[0] != ' ' && strings.Contains(l, "("+curVer+")") {
			break // дошли до записи работающей версии
		}
		for _, c := range cveRe.FindAllString(l, -1) {
			if !seen[c] {
				seen[c] = true
				cves = append(cves, c)
			}
		}
	}
	sort.Slice(cves, func(i, j int) bool { return verLess(cves[j], cves[i]) })
	sec.Lock()
	sec.cve[key] = cves
	b, _ := json.Marshal(sec.cve)
	sec.Unlock()
	os.MkdirAll(filepath.Dir(cveCacheFile), 0o755)
	os.WriteFile(cveCacheFile, b, 0o644)
	return cves
}

var verPartRe = regexp.MustCompile(`\d+|[^\d]+`)

// verLess — сравнение версий: числа по значению, остальное по тексту
func verLess(a, b string) bool {
	sp := func(s string) []string { return verPartRe.FindAllString(s, -1) }
	x, y := sp(a), sp(b)
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] == y[i] {
			continue
		}
		n1, e1 := strconv.Atoi(x[i])
		n2, e2 := strconv.Atoi(y[i])
		if e1 == nil && e2 == nil {
			return n1 < n2
		}
		return x[i] < y[i]
	}
	return len(x) < len(y)
}

// ---------- обновления безопасности ----------
func secUpdates() (string, []SecUpdate) {
	if _, err := exec.LookPath("apt"); err == nil {
		out, _ := run(60*time.Second, "apt", "list", "--upgradable")
		srcOf := map[string]string{}
		if o, err := run(20*time.Second, "dpkg-query", "-W", "-f=${Package} ${source:Package}\n"); err == nil {
			for _, l := range strings.Split(o, "\n") {
				if f := strings.Fields(l); len(f) == 2 {
					srcOf[f[0]] = f[1]
				}
			}
		}
		var res []SecUpdate
		for _, l := range strings.Split(out, "\n") {
			// openssl/noble-updates,noble-security 3.0.13-0ubuntu3.5 amd64 [upgradable from: 3.0.13-0ubuntu3.4]
			f := strings.Fields(l)
			if len(f) < 6 || !strings.Contains(l, "upgradable from") {
				continue
			}
			name, origin, _ := strings.Cut(f[0], "/")
			if !strings.Contains(origin, "-security") {
				continue
			}
			u := SecUpdate{Pkg: name, New: f[1], Cur: strings.TrimSuffix(f[len(f)-1], "]"), Src: srcOf[name]}
			if u.Src == name {
				u.Src = ""
			}
			res = append(res, u)
		}
		return "apt", res
	}
	if _, err := exec.LookPath("dnf"); err == nil {
		out, _ := run(90*time.Second, "dnf", "-q", "updateinfo", "list", "--security")
		var res []SecUpdate
		for _, l := range strings.Split(out, "\n") {
			f := strings.Fields(l) // RHSA-2024:1234 Important/Sec. openssl-1:3.0.7-27.el9.x86_64
			if len(f) < 3 {
				continue
			}
			res = append(res, SecUpdate{Pkg: f[2], New: f[0]})
		}
		return "dnf", res
	}
	return "", nil
}

var cveRe = regexp.MustCompile(`CVE-\d{4}-\d{4,7}`)

func cveKey(u SecUpdate) string {
	s := u.Src
	if s == "" {
		s = u.Pkg
	}
	return s + "=" + u.New
}

func secFillCVE(r *SecReport) {
	if r.PkgMgr != "apt" {
		return
	}
	sec.Lock()
	defer sec.Unlock()
	if len(sec.cve) == 0 {
		if b, err := os.ReadFile(cveCacheFile); err == nil {
			json.Unmarshal(b, &sec.cve)
		}
	}
	ups := make([]SecUpdate, len(r.Updates))
	copy(ups, r.Updates)
	for i := range ups {
		if c, ok := sec.cve[cveKey(ups[i])]; ok {
			ups[i].CVEs = c
		} else {
			r.CVEPending = true
		}
	}
	r.Updates = ups
}

// secFetchCVE — журнал изменений новой версии (apt-get changelog скачивает его с сайта дистрибутива),
// CVE из записей новее установленной версии. По одному разу на исходный пакет и версию.
func secFetchCVE(ups []SecUpdate) {
	sec.Lock()
	if sec.cveBusy {
		sec.Unlock()
		return
	}
	sec.cveBusy = true
	sec.Unlock()
	defer func() { sec.Lock(); sec.cveBusy = false; sec.Unlock() }()
	done := map[string]bool{}
	n := 0
	for _, u := range ups {
		k := cveKey(u)
		sec.Lock()
		_, have := sec.cve[k]
		sec.Unlock()
		if have || done[k] {
			continue
		}
		done[k] = true
		if n++; n > 40 {
			break
		}
		out, err := run(25*time.Second, "apt-get", "changelog", u.Pkg+"="+u.New)
		if err != nil && out == "" {
			continue
		}
		var cves []string
		seen := map[string]bool{}
		for _, l := range strings.Split(out, "\n") {
			// заголовок записи: «openssl (3.0.13-0ubuntu3.4) noble-security; urgency=medium» — дошли до установленной
			if !strings.HasPrefix(l, " ") && strings.Contains(l, "("+u.Cur+")") {
				break
			}
			for _, c := range cveRe.FindAllString(l, -1) {
				if !seen[c] {
					seen[c] = true
					cves = append(cves, c)
				}
			}
		}
		sort.Slice(cves, func(i, j int) bool { return verLess(cves[j], cves[i]) }) // новые сначала
		sec.Lock()
		sec.cve[k] = cves
		b, _ := json.Marshal(sec.cve)
		sec.Unlock()
		os.MkdirAll(filepath.Dir(cveCacheFile), 0o755)
		os.WriteFile(cveCacheFile, b, 0o644)
	}
}

// ---------- SSH-ключи ----------
func homeDirs() map[string]string {
	homes := map[string]string{}
	f, err := os.Open("/etc/passwd")
	if err != nil {
		return homes
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		p := strings.Split(sc.Text(), ":")
		if len(p) < 7 || p[5] == "" || p[5] == "/" {
			continue
		}
		uid, _ := strconv.Atoi(p[2])
		login := !strings.HasSuffix(p[6], "nologin") && !strings.HasSuffix(p[6], "/false") && p[6] != "/bin/sync"
		if uid == 0 || uid >= 1000 && uid < 60000 || login {
			homes[p[0]] = p[5]
		}
	}
	return homes
}

// keyFiles — файлы authorized_keys пользователя
func keyFiles(user, home string, akf []string) []string {
	var res []string
	seen := map[string]bool{}
	for _, pat := range akf {
		fn := strings.NewReplacer("%%", "%", "%h", home, "%u", user).Replace(pat)
		if !strings.HasPrefix(fn, "/") {
			fn = filepath.Join(home, fn)
		}
		if !seen[fn] {
			seen[fn] = true
			res = append(res, fn)
		}
	}
	return res
}

var acceptRe = regexp.MustCompile(`Accepted publickey for (\S+) from (\S+) port \d+ ssh2: \S+ (SHA256:[A-Za-z0-9+/=]+)`)

type keyUse struct {
	last int64
	from string
	n    int
}

// keyUses — входы по ключам за 90 дней (журнал systemd или auth.log)
func keyUses() (map[string]*keyUse, int) {
	uses := map[string]*keyUse{}
	oldest := time.Now().UnixMilli()
	add := func(ts int64, l string) {
		m := acceptRe.FindStringSubmatch(l)
		if m == nil {
			return
		}
		k := m[1] + " " + m[3]
		u := uses[k]
		if u == nil {
			u = &keyUse{}
			uses[k] = u
		}
		u.n++
		if ts > u.last {
			u.last, u.from = ts, m[2]
		}
		if ts < oldest {
			oldest = ts
		}
	}
	got := false
	if _, err := exec.LookPath("journalctl"); err == nil {
		// по полю — журнал ищет по индексу (доли секунды), а --grep по всему журналу на больших серверах идёт минуты
		args := []string{"--since=-90d", "-o", "short-unix", "--no-pager", "-q", "SYSLOG_IDENTIFIER=sshd", "+", "SYSLOG_IDENTIFIER=sshd-session"}
		out, err := run(30*time.Second, "journalctl", append(args, "--grep=Accepted publickey")...)
		if err != nil && out == "" { // journalctl без поддержки --grep
			out, err = run(30*time.Second, "journalctl", args...)
		}
		if err == nil || out != "" {
			for _, l := range strings.Split(out, "\n") {
				ts, rest, ok := strings.Cut(l, " ")
				if !ok {
					continue
				}
				f, _ := strconv.ParseFloat(ts, 64)
				add(int64(f*1000), rest)
			}
			got = len(uses) > 0
		}
	}
	if !got {
		fs, _ := filepath.Glob("/var/log/auth.log*")
		fs = append(fs, "/var/log/secure")
		year := time.Now().Year()
		for _, fn := range fs {
			if strings.HasSuffix(fn, ".gz") {
				continue
			}
			b, err := os.ReadFile(fn)
			if err != nil {
				continue
			}
			for _, l := range strings.Split(string(b), "\n") {
				if !strings.Contains(l, "Accepted publickey") {
					continue
				}
				var ts int64
				if t, err := time.Parse(time.RFC3339Nano, strings.Fields(l)[0]); err == nil {
					ts = t.UnixMilli()
				} else if len(l) > 15 {
					if t, err := time.ParseInLocation("Jan _2 15:04:05 2006", l[:15]+" "+strconv.Itoa(year), time.Local); err == nil {
						if t.After(time.Now().Add(24 * time.Hour)) {
							t = t.AddDate(-1, 0, 0)
						}
						ts = t.UnixMilli()
					}
				}
				add(ts, l)
			}
		}
	}
	days := int(time.Since(time.UnixMilli(oldest)).Hours() / 24)
	return uses, days
}

func secKeys() ([]SecKey, int) {
	uses, days := keyUses()
	akf := authorizedKeysFiles()
	var res []SecKey
	for u, h := range homeDirs() {
		for _, fn := range keyFiles(u, h, akf) {
			b, err := os.ReadFile(fn)
			if err != nil {
				continue
			}
			var mt int64
			if st, err := os.Stat(fn); err == nil {
				mt = st.ModTime().UnixMilli()
			}
			for _, l := range strings.Split(string(b), "\n") {
				fp, comment, ok := keyFingerprint(l)
				if !ok {
					continue
				}
				k := SecKey{User: u, FP: fp, Comment: comment, File: fn, MTime: mt}
				if x := uses[u+" "+fp]; x != nil {
					k.LastUsed, k.LastFrom, k.Uses = x.last, x.from, x.n
				}
				res = append(res, k)
			}
		}
	}
	sort.Slice(res, func(i, j int) bool {
		if res[i].User != res[j].User {
			return res[i].User < res[j].User
		}
		return res[i].LastUsed > res[j].LastUsed
	})
	return res, days
}

// secKeyRemove — убрать ключ пользователя из его authorized_keys; копия файла рядом.
// Ключ, которым входили за последние сутки, без force не удаляется — им, скорее всего, ходит хаб.
func secKeyRemove(user, fp string, force bool) (int, error) {
	h := homeDirs()[user]
	if h == "" || !strings.HasPrefix(fp, "SHA256:") {
		return 0, fmt.Errorf("нет такого пользователя или ключа")
	}
	if !force {
		uses, _ := keyUses()
		if x := uses[user+" "+fp]; x != nil && time.Since(time.UnixMilli(x.last)) < 24*time.Hour {
			return 0, fmt.Errorf("этим ключом входили %s назад (с %s) — возможно, это ключ хаба; удалить всё равно?", time.Since(time.UnixMilli(x.last)).Round(time.Minute), x.from)
		}
	}
	total := 0
	for _, fn := range keyFiles(user, h, authorizedKeysFiles()) {
		b, err := os.ReadFile(fn)
		if err != nil {
			continue
		}
		var keep []string
		n := 0
		for _, l := range strings.Split(string(b), "\n") {
			if f, _, ok := keyFingerprint(l); ok && f == fp {
				n++
				continue
			}
			keep = append(keep, l)
		}
		if n == 0 {
			continue
		}
		st, _ := os.Stat(fn)
		bak := fn + ".servstat-" + time.Now().Format("20060102-150405")
		if err := os.WriteFile(bak, b, 0o600); err != nil {
			return total, err
		}
		tmp := fn + ".tmp"
		if err := os.WriteFile(tmp, []byte(strings.Join(keep, "\n")), st.Mode().Perm()); err != nil {
			return total, err
		}
		if st, ok := st.Sys().(*syscall.Stat_t); ok {
			os.Chown(tmp, int(st.Uid), int(st.Gid))
		}
		if err := os.Rename(tmp, fn); err != nil {
			os.Remove(tmp)
			return total, err
		}
		total += n
	}
	if total == 0 {
		return 0, fmt.Errorf("ключ не найден")
	}
	sec.Lock()
	sec.rep = nil
	sec.Unlock()
	return total, nil
}

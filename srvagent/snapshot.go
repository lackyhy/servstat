package main

// Снимок состояния сервера для «что изменилось»: пакеты, открытые порты, включённые сервисы,
// пользователи и sudo, SSH-ключи, cron, контейнеры, ядро. Хаб снимает его раз в несколько часов
// и сравнивает с прошлым.

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// snapFormat — меняется, когда снимок начинает собирать что-то иначе (хаб тогда не сравнивает со старым)
const snapFormat = 2

type Snapshot struct {
	V          int                 `json:"v"`
	T          int64               `json:"t"`
	Kernel     string              `json:"kernel"`
	PkgMgr     string              `json:"pkgMgr,omitempty"`
	Packages   map[string]string   `json:"packages"`   // имя → версия
	Ports      map[string]string   `json:"ports"`      // «tcp/443» → «nginx, наружу»
	Services   []string            `json:"services"`   // включённые сервисы и таймеры
	Users      map[string]string   `json:"users"`      // имя → «uid 1000, /bin/bash»
	Sudo       []string            `json:"sudo"`       // участники sudo/wheel/admin
	Keys       map[string]string   `json:"keys"`       // «root SHA256:…» → комментарий ключа
	Cron       map[string][]string `json:"cron"`       // файл → строки без комментариев
	Containers map[string]string   `json:"containers"` // имя → образ
}

func TakeSnapshot(socks *SockSnap) Snapshot {
	s := Snapshot{V: snapFormat, T: time.Now().UnixMilli(), Packages: map[string]string{}, Ports: map[string]string{}, Users: map[string]string{},
		Keys: map[string]string{}, Cron: map[string][]string{}, Containers: map[string]string{}}
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		s.Kernel = strings.TrimSpace(string(b))
	}
	s.PkgMgr, s.Packages = snapPackages()
	if socks != nil {
		for _, k := range socks.Socks {
			if !k.Listen || k.Ephemeral {
				continue
			}
			if !k.Public && k.LPort >= 32768 { // локальные слушатели на случайных портах — шум
				continue
			}
			if strings.HasPrefix(k.Proc, "srvagent") && speedPort(k.LPort) { // временный приёмник замера скорости
				continue
			}
			proto := strings.TrimSuffix(k.Proto, "6")
			key := proto + "/" + strconv.Itoa(k.LPort)
			where := "локально"
			if k.Public {
				where = "наружу"
			}
			v := k.Proc
			if v == "" {
				v = "?"
			}
			v += ", " + where
			if old, ok := s.Ports[key]; ok && strings.HasSuffix(old, "наружу") {
				continue // наружу важнее, чем локально
			}
			s.Ports[key] = v
		}
	}
	if out, err := run(15*time.Second, "systemctl", "list-unit-files", "--type=service,timer", "--state=enabled", "--no-legend", "--no-pager"); err == nil {
		for _, l := range strings.Split(out, "\n") {
			if f := strings.Fields(l); len(f) > 0 && !strings.Contains(f[0], "@.") {
				s.Services = append(s.Services, f[0])
			}
		}
		sort.Strings(s.Services)
	}
	homes := map[string]string{} // пользователь → домашний каталог
	if f, err := os.Open("/etc/passwd"); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			p := strings.Split(sc.Text(), ":")
			if len(p) < 7 {
				continue
			}
			uid, _ := strconv.Atoi(p[2])
			login := !strings.HasSuffix(p[6], "nologin") && !strings.HasSuffix(p[6], "/false") && p[6] != "/bin/sync"
			if uid == 0 || uid >= 1000 && uid < 60000 || login {
				s.Users[p[0]] = "uid " + p[2] + ", " + p[6]
				homes[p[0]] = p[5]
			}
		}
		f.Close()
	}
	if b, err := os.ReadFile("/etc/group"); err == nil {
		seen := map[string]bool{}
		for _, l := range strings.Split(string(b), "\n") {
			p := strings.Split(l, ":")
			if len(p) < 4 || (p[0] != "sudo" && p[0] != "wheel" && p[0] != "admin") {
				continue
			}
			for _, u := range strings.Split(p[3], ",") {
				if u = strings.TrimSpace(u); u != "" && !seen[u] {
					seen[u] = true
					s.Sudo = append(s.Sudo, u)
				}
			}
		}
		sort.Strings(s.Sudo)
	}
	akf := authorizedKeysFiles()
	for u, h := range homes {
		if h == "" || h == "/" {
			continue
		}
		seen := map[string]bool{}
		for _, pat := range akf {
			fn := strings.NewReplacer("%%", "%", "%h", h, "%u", u).Replace(pat)
			if !strings.HasPrefix(fn, "/") {
				fn = filepath.Join(h, fn)
			}
			if seen[fn] {
				continue
			}
			seen[fn] = true
			b, err := os.ReadFile(fn)
			if err != nil {
				continue
			}
			for _, l := range strings.Split(string(b), "\n") {
				if fp, comment, ok := keyFingerprint(l); ok {
					s.Keys[u+" "+fp] = comment
				}
			}
		}
	}
	cronFiles := []string{"/etc/crontab"}
	for _, g := range []string{"/etc/cron.d/*", "/var/spool/cron/crontabs/*", "/var/spool/cron/*"} {
		m, _ := filepath.Glob(g)
		cronFiles = append(cronFiles, m...)
	}
	for _, p := range cronFiles {
		if st, err := os.Stat(p); err != nil || st.IsDir() || st.Size() > 256<<10 {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var lines []string
		for _, l := range strings.Split(string(b), "\n") {
			if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
				lines = append(lines, l)
			}
		}
		s.Cron[p] = lines
	}
	if out, err := run(10*time.Second, "docker", "ps", "-a", "--format", "{{.Names}}\t{{.Image}}"); err == nil {
		for _, l := range strings.Split(out, "\n") {
			if n, img, ok := strings.Cut(strings.TrimSpace(l), "\t"); ok {
				s.Containers[n] = img
			}
		}
	}
	return s
}

func snapPackages() (string, map[string]string) {
	m := map[string]string{}
	if out, err := run(30*time.Second, "dpkg-query", "-W", "-f", "${db:Status-Abbrev}\t${Package}\t${Version}\n"); err == nil && out != "" {
		for _, l := range strings.Split(out, "\n") {
			p := strings.Split(l, "\t")
			if len(p) == 3 && strings.HasPrefix(p[0], "ii") {
				m[p[1]] = p[2]
			}
		}
		return "dpkg", m
	}
	if out, err := run(60*time.Second, "rpm", "-qa", "--qf", "%{NAME}\t%{VERSION}-%{RELEASE}\n"); err == nil && out != "" {
		for _, l := range strings.Split(out, "\n") {
			if n, v, ok := strings.Cut(l, "\t"); ok && n != "gpg-pubkey" {
				m[n] = v
			}
		}
		return "rpm", m
	}
	if out, err := run(30*time.Second, "pacman", "-Q"); err == nil && out != "" {
		for _, l := range strings.Split(out, "\n") {
			if n, v, ok := strings.Cut(l, " "); ok {
				m[n] = v
			}
		}
		return "pacman", m
	}
	return "", m
}

// authorizedKeysFiles — где sshd ищет ключи (AuthorizedKeysFile, у некоторых свой путь, например .ssh/keys).
func authorizedKeysFiles() []string {
	val := ""
	if out, err := run(5*time.Second, "sshd", "-T"); err == nil {
		for _, l := range strings.Split(out, "\n") {
			if k, v, ok := strings.Cut(l, " "); ok && k == "authorizedkeysfile" {
				val = v
			}
		}
	}
	if val == "" {
		if b, err := os.ReadFile("/etc/ssh/sshd_config"); err == nil {
			for _, l := range strings.Split(string(b), "\n") {
				f := strings.Fields(l)
				if len(f) >= 2 && strings.EqualFold(f[0], "AuthorizedKeysFile") {
					val = strings.Join(f[1:], " ")
					break // первое значение побеждает, как в sshd
				}
				if len(f) > 0 && strings.EqualFold(f[0], "Match") {
					break
				}
			}
		}
	}
	if val == "" || val == "none" {
		return []string{".ssh/authorized_keys", ".ssh/authorized_keys2"}
	}
	return strings.Fields(val)
}

// keyFingerprint — отпечаток ключа из строки authorized_keys (как у ssh-keygen -l: SHA256:…).
func keyFingerprint(line string) (fp, comment string, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false
	}
	f := strings.Fields(line)
	for i := 0; i+1 < len(f); i++ { // перед типом ключа могут быть опции (from=…, command=…)
		if strings.HasPrefix(f[i], "ssh-") || strings.HasPrefix(f[i], "ecdsa-") || strings.HasPrefix(f[i], "sk-") {
			blob, err := base64.StdEncoding.DecodeString(f[i+1])
			if err != nil {
				return "", "", false
			}
			h := sha256.Sum256(blob)
			comment = f[i]
			if i+2 < len(f) {
				comment = strings.Join(f[i+2:], " ") + " (" + f[i] + ")"
			}
			if i > 0 {
				comment += " — с ограничениями"
			}
			return "SHA256:" + base64.RawStdEncoding.EncodeToString(h[:]), comment, true
		}
	}
	return "", "", false
}

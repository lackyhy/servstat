package main

// Аудит безопасности сервера: проверки с пояснениями и безопасные исправления.
// Исправления только обратимые и с проверкой: настройки SSH — отдельным файлом в sshd_config.d,
// с `sshd -t` до перезагрузки и сверкой действующего значения после (иначе откат).
// Файрвол автоматически не трогаем — слишком легко отрезать доступ.

import (
	"errors"
	"fmt"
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

type AuditItem struct {
	ID       string `json:"id"`
	Group    string `json:"group"`
	Title    string `json:"title"`
	Status   string `json:"status"` // ok, info, warn, bad
	Detail   string `json:"detail,omitempty"`
	Hint     string `json:"hint,omitempty"`
	Fix      string `json:"fix,omitempty"`      // id исправления
	FixTitle string `json:"fixTitle,omitempty"` // что сделает кнопка
}

type AuditReport struct {
	T     int64       `json:"t"`
	Score int         `json:"score"`
	Bad   int         `json:"bad"`
	Warn  int         `json:"warn"`
	Items []AuditItem `json:"items"`
}

var auditCache struct {
	sync.Mutex
	r *AuditReport
}

func AuditCached(socks *SockSnap, fresh bool) AuditReport {
	auditCache.Lock()
	defer auditCache.Unlock()
	if !fresh && auditCache.r != nil && time.Since(time.UnixMilli(auditCache.r.T)) < 2*time.Minute {
		return *auditCache.r
	}
	r := Audit(socks)
	auditCache.r = &r
	return r
}

func sshdT() map[string]string {
	m := map[string]string{}
	out, err := run(5*time.Second, "sshd", "-T")
	if err != nil {
		return m
	}
	for _, l := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), " "); ok {
			if _, dup := m[k]; !dup {
				m[k] = v
			}
		}
	}
	return m
}

func rootKeyCount() int {
	n := 0
	for _, pat := range authorizedKeysFiles() {
		fn := strings.NewReplacer("%%", "%", "%h", "/root", "%u", "root").Replace(pat)
		if !strings.HasPrefix(fn, "/") {
			fn = filepath.Join("/root", fn)
		}
		b, err := os.ReadFile(fn)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			if _, _, ok := keyFingerprint(l); ok {
				n++
			}
		}
	}
	return n
}

var riskyPorts = map[int]string{3306: "MySQL/MariaDB", 5432: "PostgreSQL", 6379: "Redis", 27017: "MongoDB", 9200: "Elasticsearch",
	11211: "Memcached", 2375: "Docker API без TLS", 5984: "CouchDB", 8086: "InfluxDB", 1433: "MS SQL", 445: "SMB", 139: "NetBIOS/SMB",
	23: "Telnet", 21: "FTP", 111: "rpcbind", 5900: "VNC", 3389: "RDP", 9000: "Portainer/PHP-FPM", 2379: "etcd", 10250: "kubelet"}

func Audit(socks *SockSnap) AuditReport {
	var items []AuditItem
	add := func(it AuditItem) { items = append(items, it) }
	sc := sshdT()

	// ---------- SSH ----------
	keys := rootKeyCount()
	if len(sc) == 0 {
		add(AuditItem{ID: "ssh-config", Group: "SSH", Title: "Настройки SSH", Status: "info", Detail: "не удалось прочитать (sshd -T)"})
	} else {
		pw := sc["passwordauthentication"] == "yes"
		kbd := sc["kbdinteractiveauthentication"] == "yes" && sc["usepam"] == "yes"
		f2bOK := f2bSSHJail()
		switch {
		case pw || kbd:
			it := AuditItem{ID: "ssh-password", Group: "SSH", Title: "Вход по паролю включён", Status: "bad",
				Detail: "PasswordAuthentication " + sc["passwordauthentication"] + ", KbdInteractiveAuthentication " + sc["kbdinteractiveauthentication"],
				Hint:   "Боты перебирают пароли круглосуточно. Вход только по ключу почти полностью закрывает эту угрозу."}
			if f2bOK {
				it.Status = "warn"
				it.Detail += " (перебор сдерживает fail2ban)"
			}
			if keys > 0 {
				it.Fix, it.FixTitle = "ssh-nopassword", fmt.Sprintf("Выключить вход по паролю (у root %d ключ(ей) — доступ хаба не пропадёт)", keys)
			} else {
				it.Hint += " У root нет SSH-ключей — сначала добавьте ключ, иначе можно потерять доступ."
			}
			add(it)
		default:
			add(AuditItem{ID: "ssh-password", Group: "SSH", Title: "Вход только по ключу", Status: "ok"})
		}
		switch prl := sc["permitrootlogin"]; prl {
		case "yes":
			it := AuditItem{ID: "ssh-root", Group: "SSH", Title: "root может войти по паролю", Status: "warn", Detail: "PermitRootLogin yes",
				Hint: "Достаточно разрешить root вход только по ключу (prohibit-password)."}
			if pw || kbd {
				it.Status = "bad"
			}
			if keys > 0 {
				it.Fix, it.FixTitle = "ssh-root-key", "Разрешить root вход только по ключу"
			}
			add(it)
		default:
			add(AuditItem{ID: "ssh-root", Group: "SSH", Title: "Вход root: " + prl, Status: "ok"})
		}
		if sc["permitemptypasswords"] == "yes" {
			add(AuditItem{ID: "ssh-empty", Group: "SSH", Title: "Разрешены пустые пароли", Status: "bad", Detail: "PermitEmptyPasswords yes", Fix: "ssh-noempty", FixTitle: "Запретить пустые пароли"})
		}
		if p := sc["port"]; p == "22" {
			add(AuditItem{ID: "ssh-port", Group: "SSH", Title: "SSH на стандартном порту 22", Status: "info",
				Hint: "Не уязвимость, но на 22-й ломится больше всего ботов. Смена порта сильно уменьшает шум в логах (не забудьте открыть новый порт в файрволе и поправить адрес в хабе)."})
		}
		if n, _ := strconv.Atoi(sc["maxauthtries"]); n > 6 {
			add(AuditItem{ID: "ssh-tries", Group: "SSH", Title: "Много попыток входа за подключение", Status: "info", Detail: "MaxAuthTries " + sc["maxauthtries"]})
		}
	}

	// ---------- fail2ban ----------
	if _, err := exec.LookPath("fail2ban-client"); err != nil {
		it := AuditItem{ID: "f2b", Group: "Защита от перебора", Title: "fail2ban не установлен", Status: "info",
			Hint: "fail2ban банит IP после нескольких неудачных входов."}
		if sc["passwordauthentication"] == "yes" {
			it.Status = "warn"
		}
		if aptOK() {
			it.Fix, it.FixTitle = "f2b-install", "Установить fail2ban с защитой SSH (порт "+nz(sc["port"], "22")+")"
		}
		add(it)
	} else if out, err := f2b("status"); err != nil {
		add(AuditItem{ID: "f2b", Group: "Защита от перебора", Title: "fail2ban установлен, но не работает", Status: "warn", Detail: strings.TrimSpace(err.Error()),
			Hint: "Посмотрите systemctl status fail2ban — частая причина: нет /var/log/auth.log (журнал только в journald), нужен backend = systemd."})
	} else if !strings.Contains(out, "sshd") {
		add(AuditItem{ID: "f2b", Group: "Защита от перебора", Title: "fail2ban работает, но SSH не защищает", Status: "warn", Detail: strings.TrimSpace(lastLine(out))})
	} else {
		add(AuditItem{ID: "f2b", Group: "Защита от перебора", Title: "fail2ban защищает SSH", Status: "ok"})
	}

	// ---------- файрвол и порты ----------
	fwOn, fwWhat := firewallActive()
	pub := map[int]string{}
	if socks != nil {
		for _, k := range socks.Socks {
			if k.Listen && k.Public && !k.Ephemeral {
				pub[k.LPort] = nz(k.Proc, "?")
			}
		}
	}
	if fwOn {
		add(AuditItem{ID: "fw", Group: "Сеть", Title: "Файрвол включён", Status: "ok", Detail: fwWhat})
	} else {
		add(AuditItem{ID: "fw", Group: "Сеть", Title: "Файрвол не настроен", Status: "warn", Detail: fmt.Sprintf("портов наружу: %d", len(pub)),
			Hint: "Всё, что слушает на 0.0.0.0, доступно из интернета. Если у хостера нет внешнего файрвола — включите ufw/nftables, оставив SSH и нужные порты. Автоматически не включаем: легко отрезать доступ."})
	}
	var risky []string
	ports := make([]int, 0, len(pub))
	for p := range pub {
		ports = append(ports, p)
	}
	sort.Ints(ports)
	for _, p := range ports {
		if name, ok := riskyPorts[p]; ok {
			risky = append(risky, fmt.Sprintf("%d %s (%s)", p, name, pub[p]))
		}
	}
	if len(risky) > 0 {
		add(AuditItem{ID: "ports-risky", Group: "Сеть", Title: "Наружу открыты базы данных или служебные порты", Status: "bad", Detail: strings.Join(risky, ", "),
			Hint: "Такие сервисы не должны быть доступны из интернета: привяжите их к 127.0.0.1 или закройте файрволом. Порты, опубликованные Docker (-p), обходят ufw — публикуйте их как 127.0.0.1:порт:порт."})
	} else {
		add(AuditItem{ID: "ports-risky", Group: "Сеть", Title: "Базы данных и служебные порты наружу не открыты", Status: "ok"})
	}
	for _, p := range ports {
		if strings.HasPrefix(pub[p], "x-ui") {
			add(AuditItem{ID: "xui-public", Group: "Сеть", Title: "Панель 3x-ui доступна из интернета", Status: "info", Detail: fmt.Sprintf("порт %d", p),
				Hint: "Убедитесь, что задан секретный путь панели (webBasePath), сложный логин и пароль и HTTPS. Надёжнее — слушать только 127.0.0.1 и ходить через SSH-туннель."})
			break
		}
	}

	// ---------- обновления ----------
	if aptOK() {
		up, sec := aptPending()
		switch {
		case sec > 0:
			it := AuditItem{ID: "updates", Group: "Обновления", Title: fmt.Sprintf("Есть обновления безопасности: %d", sec), Status: "warn", Detail: fmt.Sprintf("всего доступно обновлений: %d (по последнему apt update)", up)}
			if _, err := exec.LookPath("unattended-upgrade"); err == nil {
				it.Fix, it.FixTitle = "updates-security", "Установить только обновления безопасности (unattended-upgrade)"
			}
			add(it)
		case up > 0:
			add(AuditItem{ID: "updates", Group: "Обновления", Title: fmt.Sprintf("Доступно обновлений: %d (не безопасности)", up), Status: "info"})
		default:
			add(AuditItem{ID: "updates", Group: "Обновления", Title: "Пакеты обновлены", Status: "ok", Detail: "по последнему apt update"})
		}
		if b, err := os.ReadFile("/etc/apt/apt.conf.d/20auto-upgrades"); err == nil && regexp.MustCompile(`Unattended-Upgrade\s+"1"`).Match(b) {
			add(AuditItem{ID: "auto-updates", Group: "Обновления", Title: "Автоустановка обновлений безопасности включена", Status: "ok"})
		} else {
			add(AuditItem{ID: "auto-updates", Group: "Обновления", Title: "Автоустановка обновлений безопасности выключена", Status: "warn",
				Hint: "unattended-upgrades сам ставит исправления безопасности раз в сутки.", Fix: "auto-updates", FixTitle: "Включить автоустановку обновлений безопасности"})
		}
	}
	if b, err := os.ReadFile("/var/run/reboot-required"); err == nil {
		_ = b
		pk, _ := os.ReadFile("/var/run/reboot-required.pkgs")
		pl := uniqStr(sortedStr(strings.Fields(string(pk))))
		det := ""
		if len(pl) > 0 {
			det = "после обновления: " + strings.Join(pl[:min(len(pl), 4)], ", ")
			if len(pl) > 4 {
				det += fmt.Sprintf(" и ещё %d", len(pl)-4)
			}
		}
		add(AuditItem{ID: "reboot", Group: "Обновления", Title: "Нужна перезагрузка", Status: "warn", Detail: det,
			Hint: "Обновления ядра или библиотек вступят в силу только после перезагрузки. Перезагружайте в удобное время сами."})
	}

	// ---------- пользователи и права ----------
	var uid0, empty []string
	if b, err := os.ReadFile("/etc/passwd"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			p := strings.Split(l, ":")
			if len(p) >= 3 && p[2] == "0" && p[0] != "root" {
				uid0 = append(uid0, p[0])
			}
		}
	}
	if len(uid0) > 0 {
		add(AuditItem{ID: "uid0", Group: "Пользователи", Title: "Кроме root есть пользователи с правами root (UID 0)", Status: "bad", Detail: strings.Join(uid0, ", "),
			Hint: "Частый признак взлома. Если вы их не создавали — разберитесь немедленно."})
	}
	if st, err := os.Stat("/etc/shadow"); err == nil {
		if st.Mode().Perm()&0o004 != 0 {
			add(AuditItem{ID: "shadow-perm", Group: "Пользователи", Title: "/etc/shadow читается всеми", Status: "bad", Detail: st.Mode().Perm().String(),
				Fix: "shadow-perm", FixTitle: "Вернуть права 640 root:shadow"})
		}
		if b, err := os.ReadFile("/etc/shadow"); err == nil {
			for _, l := range strings.Split(string(b), "\n") {
				p := strings.Split(l, ":")
				if len(p) >= 2 && p[0] != "" && p[1] == "" {
					empty = append(empty, p[0])
				}
			}
		}
	}
	if len(empty) > 0 {
		add(AuditItem{ID: "empty-pass", Group: "Пользователи", Title: "Пользователи без пароля", Status: "bad", Detail: strings.Join(empty, ", "),
			Hint: "Задайте пароль (passwd имя) или заблокируйте учётку (passwd -l имя)."})
	}
	if len(uid0) == 0 && len(empty) == 0 {
		add(AuditItem{ID: "users", Group: "Пользователи", Title: "Лишних root-пользователей и пустых паролей нет", Status: "ok"})
	}
	if np := sudoNopasswd(); len(np) > 0 {
		add(AuditItem{ID: "sudo-nopasswd", Group: "Пользователи", Title: "sudo без пароля", Status: "info", Detail: strings.Join(np, "; "),
			Hint: "Удобно, но если такую учётку взломают — сразу получат root."})
	}

	// ---------- система ----------
	if out, err := run(5*time.Second, "timedatectl", "show", "-p", "NTPSynchronized", "--value"); err == nil {
		if strings.TrimSpace(out) == "yes" {
			add(AuditItem{ID: "ntp", Group: "Система", Title: "Время синхронизировано", Status: "ok"})
		} else {
			add(AuditItem{ID: "ntp", Group: "Система", Title: "Время не синхронизируется", Status: "warn",
				Hint: "Неточное время ломает TLS-сертификаты, 2FA-коды и VLESS/Reality (xray требует точного времени).", Fix: "ntp", FixTitle: "Включить синхронизацию времени (timedatectl set-ntp true)"})
		}
	}
	if b, err := os.ReadFile("/proc/sys/net/ipv4/tcp_syncookies"); err == nil && strings.TrimSpace(string(b)) == "0" {
		add(AuditItem{ID: "syncookies", Group: "Система", Title: "Защита от SYN-флуда выключена", Status: "warn", Detail: "net.ipv4.tcp_syncookies = 0",
			Fix: "syncookies", FixTitle: "Включить tcp_syncookies"})
	}
	if out, err := run(10*time.Second, "docker", "ps", "-q"); err == nil && strings.TrimSpace(out) != "" {
		args := append([]string{"inspect", "-f", "{{.Name}} {{.HostConfig.Privileged}}"}, strings.Fields(out)...)
		if o2, err := run(15*time.Second, "docker", args...); err == nil {
			var priv []string
			for _, l := range strings.Split(o2, "\n") {
				if n, v, ok := strings.Cut(strings.TrimSpace(l), " "); ok && v == "true" {
					priv = append(priv, strings.TrimPrefix(n, "/"))
				}
			}
			if len(priv) > 0 {
				add(AuditItem{ID: "docker-priv", Group: "Docker", Title: "Привилегированные контейнеры", Status: "warn", Detail: strings.Join(priv, ", "),
					Hint: "--privileged даёт контейнеру почти полный доступ к хосту. Оставьте только если без этого никак."})
			}
		}
	}

	r := AuditReport{T: time.Now().UnixMilli(), Score: 100, Items: items}
	for _, it := range items {
		switch it.Status {
		case "bad":
			r.Bad++
			r.Score -= 15
		case "warn":
			r.Warn++
			r.Score -= 5
		}
	}
	if r.Score < 0 {
		r.Score = 0
	}
	return r
}

func lastLine(s string) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	return l[len(l)-1]
}

func aptOK() bool {
	_, err := exec.LookPath("apt-get")
	return err == nil
}

func f2bSSHJail() bool {
	if _, err := exec.LookPath("fail2ban-client"); err != nil {
		return false
	}
	out, err := f2b("status")
	return err == nil && strings.Contains(out, "sshd")
}

// aptPending — сколько обновлений доступно и сколько из них из репозитория безопасности (без apt update).
func aptPending() (all, sec int) {
	out, err := run(60*time.Second, "apt-get", "-s", "-o", "Debug::NoLocking=1", "upgrade")
	if err != nil && out == "" {
		return 0, 0
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "Inst ") {
			all++
			if strings.Contains(l, "-security") || strings.Contains(l, "Debian-Security") {
				sec++
			}
		}
	}
	return
}

func firewallActive() (bool, string) {
	if out, err := run(5*time.Second, "ufw", "status"); err == nil && strings.Contains(out, "Status: active") {
		return true, "ufw"
	}
	if out, err := run(10*time.Second, "nft", "list", "ruleset"); err == nil {
		// цепочка с hook input и политикой drop или правилами drop/reject
		inInput := false
		for _, l := range strings.Split(out, "\n") {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, "chain ") {
				inInput = false
			}
			if strings.Contains(t, "hook input") {
				inInput = true
				if strings.Contains(t, "policy drop") {
					return true, "nftables (политика drop)"
				}
			}
			if inInput && (strings.HasSuffix(t, " drop") || strings.Contains(t, " reject")) {
				return true, "nftables"
			}
		}
	}
	if out, err := run(10*time.Second, "iptables-save"); err == nil {
		if strings.Contains(out, ":INPUT DROP") {
			return true, "iptables (политика DROP)"
		}
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, "-A INPUT") && (strings.Contains(l, "-j DROP") || strings.Contains(l, "-j REJECT")) {
				return true, "iptables"
			}
		}
	}
	return false, ""
}

func sudoNopasswd() []string {
	files := []string{"/etc/sudoers"}
	m, _ := filepath.Glob("/etc/sudoers.d/*")
	files = append(files, m...)
	var out []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			l = strings.TrimSpace(l)
			if l != "" && !strings.HasPrefix(l, "#") && strings.Contains(l, "NOPASSWD") {
				who := strings.Fields(l)[0]
				if who != "root" {
					out = append(out, who)
				}
			}
		}
	}
	sort.Strings(out)
	return uniqStr(out)
}

func uniqStr(l []string) []string {
	var o []string
	for i, x := range l {
		if i == 0 || x != l[i-1] {
			o = append(o, x)
		}
	}
	return o
}

// ---------- исправления ----------

const sshDropin = "/etc/ssh/sshd_config.d/00-servstat.conf"

// sshSet — записать директивы в свой файл sshd_config.d, проверить конфиг, перезагрузить sshd
// и убедиться, что значения действуют; при любой ошибке вернуть как было.
func sshSet(j *Job, kv map[string]string) error {
	main, _ := os.ReadFile("/etc/ssh/sshd_config")
	if !regexp.MustCompile(`(?mi)^\s*Include\s+/etc/ssh/sshd_config\.d/\*\.conf`).Match(main) {
		return errors.New("в /etc/ssh/sshd_config нет строки Include /etc/ssh/sshd_config.d/*.conf — поменяйте настройку вручную")
	}
	old, hadOld := os.ReadFile(sshDropin)
	lines := map[string]string{}
	var order []string
	if hadOld == nil {
		for _, l := range strings.Split(string(old), "\n") {
			if f := strings.Fields(l); len(f) >= 2 && !strings.HasPrefix(f[0], "#") {
				lines[strings.ToLower(f[0])] = l
				order = append(order, strings.ToLower(f[0]))
			}
		}
	}
	for k, v := range kv {
		lk := strings.ToLower(k)
		if _, ok := lines[lk]; !ok {
			order = append(order, lk)
		}
		lines[lk] = k + " " + v
	}
	var b strings.Builder
	b.WriteString("# servstat: усиление SSH (аудит безопасности). Удалите файл, чтобы вернуть прежние настройки.\n")
	for _, k := range order {
		b.WriteString(lines[k] + "\n")
	}
	restore := func() {
		if hadOld == nil {
			os.WriteFile(sshDropin, old, 0o644)
		} else {
			os.Remove(sshDropin)
		}
	}
	os.MkdirAll(filepath.Dir(sshDropin), 0o755)
	if err := os.WriteFile(sshDropin, []byte(b.String()), 0o644); err != nil {
		return err
	}
	j.Logf("записан %s", sshDropin)
	if err := runJobCmd(j, 15*time.Second, "sshd", "-t"); err != nil {
		restore()
		return fmt.Errorf("sshd -t не принял конфиг, вернул как было: %v", err)
	}
	eff := sshdT()
	for k, v := range kv {
		if got := eff[strings.ToLower(k)]; sshNorm(got) != sshNorm(v) {
			restore()
			return fmt.Errorf("%s остаётся %q — значение задано в sshd_config раньше Include; вернул как было, поменяйте вручную", k, got)
		}
	}
	if err := runJobCmd(j, 20*time.Second, "systemctl", "reload", "ssh"); err != nil {
		if err2 := runJobCmd(j, 20*time.Second, "systemctl", "reload", "sshd"); err2 != nil {
			restore()
			return fmt.Errorf("не удалось перезагрузить sshd, вернул как было: %v", err2)
		}
	}
	j.Log("✓ sshd перезагружен, открытые сессии не прерваны")
	return nil
}

var auditFixes = map[string]string{
	"ssh-nopassword": "Выключить вход по паролю", "ssh-root-key": "root — вход только по ключу", "ssh-noempty": "Запретить пустые пароли",
	"f2b-install": "Установить fail2ban", "updates-security": "Обновления безопасности", "auto-updates": "Автообновления безопасности",
	"shadow-perm": "Права /etc/shadow", "ntp": "Синхронизация времени", "syncookies": "tcp_syncookies",
}

func AuditFix(id string) (*Job, error) {
	title, ok := auditFixes[id]
	if !ok {
		return nil, errors.New("неизвестное исправление")
	}
	return StartJob("Аудит: "+title, func(j *Job) error {
		defer func() { auditCache.Lock(); auditCache.r = nil; auditCache.Unlock() }()
		apt := func(pk ...string) error {
			return runJobCmdEnv(j, 10*time.Minute, []string{"DEBIAN_FRONTEND=noninteractive"}, "apt-get", append([]string{"install", "-y", "-q"}, pk...)...)
		}
		switch id {
		case "ssh-nopassword":
			if rootKeyCount() == 0 {
				return errors.New("у root нет SSH-ключей — выключать вход по паролю опасно")
			}
			return sshSet(j, map[string]string{"PasswordAuthentication": "no", "KbdInteractiveAuthentication": "no"})
		case "ssh-root-key":
			if rootKeyCount() == 0 {
				return errors.New("у root нет SSH-ключей")
			}
			return sshSet(j, map[string]string{"PermitRootLogin": "prohibit-password"})
		case "ssh-noempty":
			return sshSet(j, map[string]string{"PermitEmptyPasswords": "no"})
		case "f2b-install":
			port := nz(sshdT()["port"], "22")
			pk := []string{"fail2ban"}
			if _, err := os.Stat("/var/log/auth.log"); err != nil {
				pk = append(pk, "python3-systemd")
			}
			j.Log("$ apt-get install -y " + strings.Join(pk, " "))
			if err := apt(pk...); err != nil {
				return err
			}
			// journalmatch по имени процесса: в Ubuntu юнит называется ssh.service, а стандартный фильтр ищет sshd.service
			conf := "[sshd]\nenabled = true\nport = " + port + "\nmaxretry = 5\nbantime = 1h\nfindtime = 10m\njournalmatch = _COMM=sshd _COMM=sshd-session\n"
			if _, err := os.Stat("/var/log/auth.log"); err != nil {
				conf += "backend = systemd\n" // журнал только в journald
			}
			os.MkdirAll("/etc/fail2ban/jail.d", 0o755)
			if err := os.WriteFile("/etc/fail2ban/jail.d/servstat-sshd.local", []byte(conf), 0o644); err != nil {
				return err
			}
			j.Log("записан /etc/fail2ban/jail.d/servstat-sshd.local (порт SSH " + port + ")")
			if err := runJobCmd(j, time.Minute, "systemctl", "enable", "--now", "fail2ban"); err != nil {
				return err
			}
			runJobCmd(j, time.Minute, "systemctl", "restart", "fail2ban")
			time.Sleep(2 * time.Second)
			return runJobCmd(j, 20*time.Second, "fail2ban-client", "status", "sshd")
		case "updates-security":
			// отдельным юнитом systemd: если обновление перезапустит самого агента (needrestart),
			// установка не оборвётся посреди dpkg
			script := "apt-get update -q; unattended-upgrade -v"
			if _, err := exec.LookPath("systemd-run"); err == nil {
				j.Log("$ systemd-run … " + script)
				return runJobCmdEnv(j, 40*time.Minute, nil, "systemd-run", "--quiet", "--pipe", "--wait", "--collect", "--unit=servstat-secupd",
					"--setenv=DEBIAN_FRONTEND=noninteractive", "--setenv=NEEDRESTART_SUSPEND=1", "sh", "-c", script)
			}
			runJobCmdEnv(j, 5*time.Minute, nil, "apt-get", "update", "-q")
			return runJobCmdEnv(j, 30*time.Minute, []string{"DEBIAN_FRONTEND=noninteractive"}, "unattended-upgrade", "-v")
		case "auto-updates":
			j.Log("$ apt-get install -y unattended-upgrades")
			if err := apt("unattended-upgrades"); err != nil {
				return err
			}
			conf := "APT::Periodic::Update-Package-Lists \"1\";\nAPT::Periodic::Unattended-Upgrade \"1\";\n"
			if err := os.WriteFile("/etc/apt/apt.conf.d/20auto-upgrades", []byte(conf), 0o644); err != nil {
				return err
			}
			j.Log("✓ записан /etc/apt/apt.conf.d/20auto-upgrades — обновления безопасности будут ставиться раз в сутки")
			return nil
		case "shadow-perm":
			if err := runJobCmd(j, 10*time.Second, "chown", "root:shadow", "/etc/shadow"); err != nil {
				runJobCmd(j, 10*time.Second, "chown", "root:root", "/etc/shadow")
			}
			return runJobCmd(j, 10*time.Second, "chmod", "640", "/etc/shadow")
		case "ntp":
			return runJobCmd(j, 30*time.Second, "timedatectl", "set-ntp", "true")
		case "syncookies":
			// скрипты «включить BBR» часто дописывают tcp_syncookies = 0 в /etc/sysctl.conf, а он читается
			// последним — правим сами строки (с копией), иначе после перезагрузки защита снова выключится
			re := regexp.MustCompile(`(?m)^(\s*net\.ipv4\.tcp_syncookies\s*=\s*)0\s*$`)
			files, _ := filepath.Glob("/etc/sysctl.d/*.conf")
			for _, f := range append([]string{"/etc/sysctl.conf"}, files...) {
				b, err := os.ReadFile(f)
				if err != nil || !re.Match(b) {
					continue
				}
				os.WriteFile(f+".bak-servstat", b, 0o644)
				if err := os.WriteFile(f, re.ReplaceAll(b, []byte("${1}1")), 0o644); err != nil {
					return err
				}
				j.Logf("✓ %s: tcp_syncookies = 0 → 1 (копия %s.bak-servstat)", f, f)
			}
			return runJobCmd(j, 10*time.Second, "sysctl", "-w", "net.ipv4.tcp_syncookies=1")
		}
		return nil
	}), nil
}

func sortedStr(l []string) []string { sort.Strings(l); return l }

// sshNorm — одинаковые значения под разными именами (старый OpenSSH печатает without-password)
func sshNorm(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "without-password" {
		return "prohibit-password"
	}
	return v
}

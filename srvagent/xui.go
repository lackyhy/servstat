package main

// Вкладка 3x-ui: состояние панели и её адрес, перезапуск/остановка, логи, настройки (порт, путь,
// логин/пароль) и сертификаты: продление и выпуск через acme.sh (как делает меню x-ui),
// назначение сертификата панели, продление/удаление сертификатов certbot.
// Долгие операции идут заданиями (jobs.go) с выводом команд построчно.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	xuiBin  = "/usr/local/x-ui/x-ui"
	acmeSh  = "/root/.acme.sh/acme.sh"
	certDir = "/root/cert"
)

type AcmeCert struct {
	Domain    string   `json:"domain"`
	ECC       bool     `json:"ecc"`
	Dir       string   `json:"dir"`
	FullChain string   `json:"fullchain,omitempty"` // куда установлен (Le_RealFullChainPath)
	Key       string   `json:"key,omitempty"`
	NotAfter  int64    `json:"notAfter,omitempty"`
	Days      int      `json:"days"`
	NextRenew string   `json:"nextRenew,omitempty"`
	Mode      string   `json:"mode"` // standalone, webroot, dns
	Reload    bool     `json:"reload"`
	UsedBy    []string `json:"usedBy,omitempty"` // panel, sub
	IsIP      bool     `json:"isIp,omitempty"`
}

type CertbotCert struct {
	Name     string   `json:"name"`
	Domains  []string `json:"domains"`
	NotAfter int64    `json:"notAfter,omitempty"`
	Days     int      `json:"days"`
	Path     string   `json:"path"`
	Used     bool     `json:"used"`
}

type XUIReport struct {
	Found      bool              `json:"found"`
	Version    string            `json:"version,omitempty"`
	Active     string            `json:"active,omitempty"`
	Since      int64             `json:"since,omitempty"`
	Settings   map[string]string `json:"settings"`
	PanelURL   string            `json:"panelUrl,omitempty"`
	SubURL     string            `json:"subUrl,omitempty"`
	Xray       string            `json:"xray,omitempty"`
	Clients    int               `json:"clients"`
	Inbounds   int               `json:"inbounds"`
	Acme       []AcmeCert        `json:"acme"`
	AcmeCron   bool              `json:"acmeCron"`
	AcmeFound  bool              `json:"acmeFound"`
	Certbot    []CertbotCert     `json:"certbot"`
	CertbotOn  string            `json:"certbotTimer,omitempty"`
	Port80     string            `json:"port80,omitempty"`     // кто слушает :80 (процесс)
	Port80Unit string            `json:"port80Unit,omitempty"` // что остановим на время выпуска: «caddy.service» или «контейнер caddy»
	Port80Stop bool              `json:"port80Stop"`           // умеем ли остановить и запустить обратно
	Err        string            `json:"err,omitempty"`
}

var xuiSettingKeys = []string{"webPort", "webBasePath", "webListen", "webDomain", "webCertFile", "webKeyFile", "subEnable", "subPort", "subPath", "subDomain", "subCertFile", "subKeyFile", "tgBotEnable", "timeLocation", "twoFactorEnable"}

func XUI(socks *SockSnap, procs []Proc) XUIReport {
	r := XUIReport{Settings: map[string]string{}, Acme: []AcmeCert{}, Certbot: []CertbotCert{}}
	if _, err := os.Stat(xuiBin); err != nil {
		return r
	}
	r.Found = true
	if v, err := run(5*time.Second, xuiBin, "-v"); err == nil {
		r.Version = strings.TrimSpace(strings.SplitN(v, "\n", 2)[0])
	}
	r.Active, _ = run(5*time.Second, "systemctl", "is-active", "x-ui")
	r.Active = strings.TrimSpace(r.Active)
	if out, err := run(5*time.Second, "systemctl", "show", "x-ui", "-p", "ActiveEnterTimestamp", "--value"); err == nil {
		if t, err := time.Parse("Mon 2006-01-02 15:04:05 MST", strings.TrimSpace(out)); err == nil {
			r.Since = t.UnixMilli()
		}
	}
	q := "select key, value from settings where key in ('" + strings.Join(xuiSettingKeys, "','") + "')"
	if rows, err := xuiQuery(q); err == nil {
		for _, row := range rows {
			if len(row) == 2 {
				r.Settings[row[0]] = row[1]
			}
		}
	} else {
		r.Err = "база 3x-ui: " + err.Error()
	}
	if rows, err := xuiQuery(`select count(*) from inbounds`); err == nil && len(rows) > 0 {
		r.Inbounds = atoi(rows[0][0])
	}
	if rows, err := xuiQuery(`select count(distinct email) from client_traffics`); err == nil && len(rows) > 0 {
		r.Clients = atoi(rows[0][0])
	}
	xrayCache.Lock()
	r.Xray = xrayCache.r.Version
	xrayCache.Unlock()

	// адрес панели: домен из настроек, иначе из её сертификата, иначе публичный IP
	host := r.Settings["webDomain"]
	if host == "" && r.Settings["webCertFile"] != "" {
		if c := parseLeaf(r.Settings["webCertFile"]); c != nil {
			if n := certNames(c); len(n) > 0 {
				host = n[0]
			}
		}
	}
	if host == "" {
		if ips := publicIPs(); len(ips) > 0 {
			host = ips[0].IP
		}
	}
	scheme := "http"
	if r.Settings["webCertFile"] != "" {
		scheme = "https"
	}
	if host != "" && r.Settings["webPort"] != "" {
		r.PanelURL = scheme + "://" + hostPort(host, r.Settings["webPort"]) + ensureSlashes(r.Settings["webBasePath"])
	}
	if r.Settings["subEnable"] == "true" && r.Settings["subPort"] != "" && host != "" {
		sh := r.Settings["subDomain"]
		if sh == "" {
			sh = host
		}
		ss := "http"
		if r.Settings["subCertFile"] != "" {
			ss = "https"
		}
		r.SubURL = ss + "://" + hostPort(sh, r.Settings["subPort"]) + ensureSlashes(r.Settings["subPath"])
	}

	// acme.sh
	if _, err := os.Stat(acmeSh); err == nil {
		r.AcmeFound = true
		if out, err := run(5*time.Second, "crontab", "-l"); err == nil && strings.Contains(out, "acme.sh --cron") {
			r.AcmeCron = true
		}
		confs, _ := filepath.Glob("/root/.acme.sh/*/*.conf")
		for _, f := range confs {
			dir := filepath.Dir(f)
			base := filepath.Base(dir)
			dom := strings.TrimSuffix(base, "_ecc")
			if filepath.Base(f) != dom+".conf" {
				continue
			}
			kv := readAcmeConf(f)
			a := AcmeCert{Domain: dom, ECC: strings.HasSuffix(base, "_ecc"), Dir: dir, FullChain: kv["Le_RealFullChainPath"], Key: kv["Le_RealKeyPath"],
				NextRenew: kv["Le_NextRenewTimeStr"], Reload: kv["Le_ReloadCmd"] != "", IsIP: net.ParseIP(dom) != nil}
			switch {
			case kv["Le_Webroot"] == "no" || kv["Le_Webroot"] == "":
				a.Mode = "standalone"
			case strings.HasPrefix(kv["Le_Webroot"], "dns"):
				a.Mode = "dns"
			default:
				a.Mode = "webroot"
			}
			if c := parseLeaf(filepath.Join(dir, dom+".cer")); c != nil {
				a.NotAfter = c.NotAfter.UnixMilli()
				a.Days = daysLeft(c.NotAfter)
			}
			for _, k := range []struct{ key, who string }{{"webCertFile", "панель"}, {"subCertFile", "подписка"}} {
				if p := r.Settings[k.key]; p != "" && (p == a.FullChain || filepath.Dir(p) == filepath.Dir(a.FullChain) && a.FullChain != "") {
					a.UsedBy = append(a.UsedBy, k.who)
				}
			}
			r.Acme = append(r.Acme, a)
		}
		sort.Slice(r.Acme, func(i, j int) bool { return r.Acme[i].NotAfter < r.Acme[j].NotAfter })
	}

	// certbot
	if _, err := exec.LookPath("certbot"); err == nil {
		t, _ := run(5*time.Second, "systemctl", "is-active", "certbot.timer")
		r.CertbotOn = strings.TrimSpace(t)
		used := map[string]bool{}
		for _, c := range Certs(false).Certs {
			if len(c.UsedBy) > 0 || c.Served {
				used[c.Path] = true
			}
		}
		renewals, _ := filepath.Glob("/etc/letsencrypt/renewal/*.conf")
		for _, f := range renewals {
			name := strings.TrimSuffix(filepath.Base(f), ".conf")
			p := "/etc/letsencrypt/live/" + name + "/cert.pem"
			cb := CertbotCert{Name: name, Path: p, Used: used[p]}
			if c := parseLeaf(p); c != nil {
				cb.Domains = certNames(c)
				cb.NotAfter = c.NotAfter.UnixMilli()
				cb.Days = daysLeft(c.NotAfter)
			}
			r.Certbot = append(r.Certbot, cb)
		}
	}

	// кто занимает :80 (acme.sh в режиме standalone поднимает там свой сервер)
	o := port80Owner(socks, procs)
	r.Port80, r.Port80Unit, r.Port80Stop = o.proc, o.label, o.stop != ""
	return r
}

type p80 struct{ proc, label, stop, start string }

var dockerScopeRe = regexp.MustCompile(`^docker-([0-9a-f]{12,64})\.scope$`)

// port80Owner — кто слушает :80 и какими командами его остановить/запустить на время проверки домена.
func port80Owner(socks *SockSnap, procs []Proc) p80 {
	var r p80
	if socks == nil {
		return r
	}
	o, ok := socks.PortProc[portKey(6, 80)]
	if !ok {
		return r
	}
	r.proc = o.Name
	unit := ""
	for _, p := range procs {
		if p.PID == o.PID {
			unit = p.Unit
		}
	}
	switch {
	case unit80Re.MatchString(unit):
		r.label, r.stop, r.start = unit, "systemctl stop "+unit, "systemctl start "+unit
	case dockerScopeRe.MatchString(unit):
		id := dockerScopeRe.FindStringSubmatch(unit)[1][:12]
		name := id
		if out, err := run(5*time.Second, "docker", "inspect", "-f", "{{.Name}}", id); err == nil {
			name = strings.TrimPrefix(strings.TrimSpace(out), "/")
		}
		r.label, r.stop, r.start = "контейнер "+name, "docker stop "+id, "docker start "+id
	}
	return r
}

func daysLeft(t time.Time) int {
	d := time.Until(t).Hours() / 24
	if d < 0 {
		return int(d) - 1
	}
	return int(d)
}

func hostPort(h, p string) string {
	if strings.Contains(h, ":") {
		h = "[" + h + "]"
	}
	return h + ":" + p
}

func ensureSlashes(p string) string {
	if p == "" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if !strings.HasSuffix(p, "/") {
		p += "/"
	}
	return p
}

func readAcmeConf(f string) map[string]string {
	m := map[string]string{}
	b, _ := os.ReadFile(f)
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(l, "=")
		if ok && strings.HasPrefix(k, "Le_") {
			m[k] = strings.Trim(v, `'"`)
		}
	}
	return m
}

var (
	xuiDomainRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	xuiPathRe   = regexp.MustCompile(`^/[A-Za-z0-9._~/-]{0,120}$`)
	xuiUserRe   = regexp.MustCompile(`^[A-Za-z0-9._@-]{3,64}$`)
	unit80Re    = regexp.MustCompile(`^[A-Za-z0-9@._-]+\.service$`)
)

// runJobCmd — команда с выводом в задание построчно.
func runJobCmd(j *Job, timeout time.Duration, name string, args ...string) error {
	j.Logf("$ %s %s", name, strings.Join(args, " "))
	return runJobCmdEnv(j, timeout, nil, name, args...)
}

// runJobCmdEnv — то же без строки «$ команда» и с дополнительными переменными окружения.
func runJobCmdEnv(j *Job, timeout time.Duration, env []string, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(append(os.Environ(), "HOME=/root"), env...)
	cmd.Dir = "/root"
	pr, pw, _ := os.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		pw.Close()
		pr.Close()
		return err
	}
	pw.Close()
	sc := bufio.NewScanner(pr)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		j.Log(stripANSI(sc.Text()))
	}
	pr.Close()
	err := cmd.Wait()
	if ctx.Err() != nil {
		return fmt.Errorf("не завершилось за %s", timeout)
	}
	return err
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

func stripANSI(s string) string { return ansiRe.ReplaceAllString(s, "") }

type XUIReq struct {
	Action   string `json:"action"`
	Domain   string `json:"domain"`
	ECC      bool   `json:"ecc"`
	Name     string `json:"name"`
	Port     int    `json:"port"`
	Path     string `json:"path"`
	Username string `json:"username"`
	Password string `json:"password"`
	Stop80   bool   `json:"stop80"` // разрешено на время остановить то, что слушает :80 (что именно — агент определяет сам)
}

// XUIAction запускает действие; возвращает задание (или nil для мгновенных).
func XUIAction(q XUIReq, socks *SockSnap, procs []Proc) (*Job, error) {
	if _, err := os.Stat(xuiBin); err != nil && q.Action != "renew-certbot" && q.Action != "delete-certbot" {
		return nil, errors.New("3x-ui не найден")
	}
	hooks := func() ([]string, error) {
		if !q.Stop80 {
			return nil, nil
		}
		o := port80Owner(socks, procs)
		if o.stop == "" {
			return nil, errors.New("порт 80 занимает " + o.proc + ", и остановить его автоматически нельзя — освободите порт вручную")
		}
		return []string{"--pre-hook", o.stop, "--post-hook", o.start}, nil
	}
	switch q.Action {
	case "restart", "stop", "start":
		return StartJob("x-ui: "+q.Action, func(j *Job) error {
			if err := runJobCmd(j, 60*time.Second, "systemctl", q.Action, "x-ui"); err != nil {
				return err
			}
			out, _ := run(5*time.Second, "systemctl", "is-active", "x-ui")
			j.Logf("x-ui: %s", strings.TrimSpace(out))
			return nil
		}), nil

	case "renew-acme":
		if !(xuiDomainRe.MatchString(q.Domain) || net.ParseIP(q.Domain) != nil) {
			return nil, errors.New("неверный домен")
		}
		h, err := hooks()
		if err != nil {
			return nil, err
		}
		args := []string{"--renew", "-d", q.Domain, "--force"}
		if q.ECC {
			args = append(args, "--ecc")
		}
		args = append(args, h...)
		return StartJob("продление "+q.Domain, func(j *Job) error {
			return runJobCmd(j, 5*time.Minute, acmeSh, args...)
		}), nil

	case "issue":
		if !xuiDomainRe.MatchString(q.Domain) {
			return nil, errors.New("неверный домен")
		}
		h, err := hooks()
		if err != nil {
			return nil, err
		}
		dir := filepath.Join(certDir, q.Domain)
		return StartJob("выпуск "+q.Domain, func(j *Job) error {
			// тот же путь, что у меню x-ui: Let's Encrypt, standalone, ключ EC-256, установка в /root/cert/<домен>
			if err := runJobCmd(j, 30*time.Second, acmeSh, "--set-default-ca", "--server", "letsencrypt"); err != nil {
				return err
			}
			args := append([]string{"--issue", "-d", q.Domain, "--standalone", "--keylength", "ec-256"}, h...)
			if err := runJobCmd(j, 5*time.Minute, acmeSh, args...); err != nil {
				return err
			}
			os.MkdirAll(dir, 0o700)
			return runJobCmd(j, time.Minute, acmeSh, "--installcert", "-d", q.Domain, "--ecc",
				"--key-file", filepath.Join(dir, "privkey.pem"), "--fullchain-file", filepath.Join(dir, "fullchain.pem"),
				"--reloadcmd", "systemctl restart x-ui")
		}), nil

	case "panel-cert", "sub-cert":
		var full, key string
		if q.Domain != "" {
			// по домену из acme.sh: берём пути, куда он установлен
			for _, conf := range []string{"/root/.acme.sh/" + q.Domain + "_ecc/" + q.Domain + ".conf", "/root/.acme.sh/" + q.Domain + "/" + q.Domain + ".conf"} {
				if kv := readAcmeConf(conf); kv["Le_RealFullChainPath"] != "" {
					full, key = kv["Le_RealFullChainPath"], kv["Le_RealKeyPath"]
				}
			}
		}
		if full == "" || key == "" {
			return nil, errors.New("у этого сертификата нет установленных файлов (--installcert); выпустите его здесь заново")
		}
		for _, p := range []string{full, key} {
			if _, err := os.Stat(p); err != nil {
				return nil, fmt.Errorf("нет файла %s", p)
			}
		}
		return StartJob("сертификат "+q.Domain, func(j *Job) error {
			if q.Action == "panel-cert" {
				if err := runJobCmd(j, 30*time.Second, xuiBin, "setting", "-webCert", full, "-webCertKey", key); err != nil {
					return err
				}
			} else {
				// у CLI нет флага для подписки — пишем в базу так же, как это делает панель
				j.Log("подписка: subCertFile / subKeyFile")
				if err := xuiSetSetting("subCertFile", full); err != nil {
					return err
				}
				if err := xuiSetSetting("subKeyFile", key); err != nil {
					return err
				}
			}
			return runJobCmd(j, 60*time.Second, "systemctl", "restart", "x-ui")
		}), nil

	case "delete-acme":
		if !(xuiDomainRe.MatchString(q.Domain) || net.ParseIP(q.Domain) != nil) {
			return nil, errors.New("неверный домен")
		}
		args := []string{"--remove", "-d", q.Domain}
		dir := "/root/.acme.sh/" + q.Domain
		if q.ECC {
			args = append(args, "--ecc")
			dir += "_ecc"
		}
		return StartJob("удаление "+q.Domain+" из acme.sh", func(j *Job) error {
			if err := runJobCmd(j, time.Minute, acmeSh, args...); err != nil {
				return err
			}
			// acme.sh --remove перестаёт продлевать, но каталог оставляет — убираем, чтобы не мешал
			j.Logf("удаляю %s", dir)
			return os.RemoveAll(dir)
		}), nil

	case "renew-certbot", "delete-certbot":
		if !regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`).MatchString(q.Name) {
			return nil, errors.New("неверное имя сертификата")
		}
		if _, err := exec.LookPath("certbot"); err != nil {
			return nil, errors.New("certbot не установлен")
		}
		if q.Action == "delete-certbot" {
			return StartJob("certbot delete "+q.Name, func(j *Job) error {
				return runJobCmd(j, time.Minute, "certbot", "delete", "--cert-name", q.Name, "--non-interactive")
			}), nil
		}
		h, err := hooks()
		if err != nil {
			return nil, err
		}
		args := append([]string{"renew", "--cert-name", q.Name, "--force-renewal", "--non-interactive"}, h...)
		return StartJob("certbot renew "+q.Name, func(j *Job) error { return runJobCmd(j, 5*time.Minute, "certbot", args...) }), nil

	case "setting":
		var args []string
		switch {
		case q.Port != 0:
			if q.Port < 1 || q.Port > 65535 {
				return nil, errors.New("порт 1–65535")
			}
			args = []string{"-port", strconv.Itoa(q.Port)}
		case q.Path != "":
			if !xuiPathRe.MatchString(q.Path) {
				return nil, errors.New("путь: латиница, цифры, / . _ - ~")
			}
			args = []string{"-webBasePath", q.Path}
		case q.Username != "" || q.Password != "":
			if !xuiUserRe.MatchString(q.Username) {
				return nil, errors.New("логин: 3–64 символа, латиница, цифры, . _ @ -")
			}
			if len(q.Password) < 8 || len(q.Password) > 128 || strings.ContainsAny(q.Password, "\x00\n\r") {
				return nil, errors.New("пароль: от 8 до 128 символов")
			}
			args = []string{"-username", q.Username, "-password", q.Password}
		default:
			return nil, errors.New("нечего менять")
		}
		title := "настройка панели"
		return StartJob(title, func(j *Job) error {
			shown := strings.Join(args, " ")
			if q.Password != "" {
				shown = "-username " + q.Username + " -password ********"
			}
			j.Logf("$ %s setting %s", xuiBin, shown)
			out, err := run(30*time.Second, xuiBin, append([]string{"setting"}, args...)...)
			for _, l := range splitLines(out) {
				if !strings.Contains(strings.ToLower(l), "password") {
					j.Log(stripANSI(l))
				}
			}
			if err != nil {
				return err
			}
			return runJobCmd(j, 60*time.Second, "systemctl", "restart", "x-ui")
		}), nil

	case "reset-2fa":
		return StartJob("сброс 2FA", func(j *Job) error {
			if err := runJobCmd(j, 30*time.Second, xuiBin, "setting", "-resetTwoFactor"); err != nil {
				return err
			}
			return runJobCmd(j, 60*time.Second, "systemctl", "restart", "x-ui")
		}), nil
	}
	return nil, fmt.Errorf("неизвестное действие %q", q.Action)
}

// xuiSetSetting — запись в settings 3x-ui (база в WAL, x-ui после этого перезапускаем).
func xuiSetSetting(key, value string) error {
	py, err := exec.LookPath("python3")
	if err != nil {
		return errors.New("нужен python3")
	}
	const script = `import sqlite3,sys
c=sqlite3.connect(sys.argv[1],timeout=5); k,v=sys.argv[2],sys.argv[3]
if c.execute("update settings set value=? where key=?",(v,k)).rowcount==0: c.execute("insert into settings(key,value) values(?,?)",(k,v))
c.commit()`
	_, err = run(15*time.Second, py, "-c", script, xuiDB, key, value)
	return err
}

func XUILogs(n int) string {
	if n <= 0 || n > 5000 {
		n = 300
	}
	out, _ := run(10*time.Second, "journalctl", "-u", "x-ui", "-n", strconv.Itoa(n), "--no-pager", "-o", "short-iso")
	return stripANSI(out)
}

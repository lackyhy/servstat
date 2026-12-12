package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Job struct {
	ID      string   `json:"id"`
	Server  string   `json:"server"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Lines   []string `json:"lines"`
	Done    bool     `json:"done"`
	OK      bool     `json:"ok"`
	Started int64    `json:"started"`
	mu      sync.Mutex
	tunnel  bool // обновлено через туннель — переподключать его не нужно
}

func (j *Job) Log(format string, a ...any) {
	j.mu.Lock()
	j.Lines = append(j.Lines, time.Now().Format("15:04:05")+"  "+fmt.Sprintf(format, a...))
	j.mu.Unlock()
}

func (j *Job) IsDone() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.Done
}

func (j *Job) finish(ok bool) {
	j.mu.Lock()
	j.Done, j.OK = true, ok
	j.mu.Unlock()
}

type JobView struct {
	ID      string   `json:"id"`
	Server  string   `json:"server"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Lines   []string `json:"lines,omitempty"`
	Done    bool     `json:"done"`
	OK      bool     `json:"ok"`
	Started int64    `json:"started"`
}

func (j *Job) Snapshot() JobView {
	j.mu.Lock()
	defer j.mu.Unlock()
	return JobView{ID: j.ID, Server: j.Server, Name: j.Name, Kind: j.Kind, Lines: append([]string(nil), j.Lines...), Done: j.Done, OK: j.OK, Started: j.Started}
}

type Jobs struct {
	mu   sync.Mutex
	list []*Job
}

func NewJobs() *Jobs { return &Jobs{} }

func (js *Jobs) New(s Server, kind string) *Job {
	j := &Job{ID: newID(), Server: s.ID, Name: s.Name, Kind: kind, Started: time.Now().UnixMilli()}
	js.mu.Lock()
	js.list = append(js.list, j)
	if len(js.list) > 50 {
		js.list = js.list[len(js.list)-50:]
	}
	js.mu.Unlock()
	return j
}

func (js *Jobs) Get(id string) *Job {
	js.mu.Lock()
	defer js.mu.Unlock()
	for _, j := range js.list {
		if j.ID == id {
			return j
		}
	}
	return nil
}

func (js *Jobs) Active() []JobView {
	js.mu.Lock()
	defer js.mu.Unlock()
	out := []JobView{}
	for _, j := range js.list {
		s := j.Snapshot()
		if !s.Done || time.Since(time.UnixMilli(s.Started)) < 30*time.Second {
			s.Lines = nil
			out = append(out, s)
		}
	}
	return out
}

// ---------- установка / обновление / удаление агента ----------

const unitTmpl = `set -e
mkdir -p /opt/srvagent
mv /opt/srvagent/srvagent.new /opt/srvagent/srvagent
chmod 755 /opt/srvagent/srvagent
cat > /etc/systemd/system/srvagent.service <<'UNIT'
[Unit]
Description=srvagent - servstat monitoring agent
After=network-online.target

[Service]
ExecStart=/opt/srvagent/srvagent -listen 127.0.0.1:%d
Restart=always
RestartSec=3
Nice=10
CPUQuota=50%%
MemoryMax=256M

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable srvagent >/dev/null 2>&1 || true
systemctl restart srvagent
sleep 1
systemctl is-active srvagent
`

const uninstallScript = `systemctl disable --now srvagent 2>/dev/null || true
rm -f /etc/systemd/system/srvagent.service
rm -rf /opt/srvagent
systemctl daemon-reload
echo removed
`

type remoteInfo struct {
	arch, sudo string
	systemd    bool
}

func probe(ctx context.Context, j *Job, s Server) (*remoteInfo, bool) {
	j.Log("Подключаюсь по SSH к %s%s…", s.Host, portSuffix(s))
	out, err := sshRun(ctx, s, `uname -sm; id -u; command -v systemctl >/dev/null 2>&1 && echo systemd || echo nosystemd; if [ "$(id -u)" != 0 ]; then sudo -n true 2>/dev/null && echo sudo-ok || echo sudo-no; else echo root; fi`, nil)
	if err != nil {
		j.Log("✗ SSH не удался: %s", strings.TrimSpace(lastLine(out)+" "+err.Error()))
		j.Log("Нужен вход по ключу без пароля. Проверьте в терминале: ssh%s %s", portFlag(s), s.Host)
		j.Log("Если просит пароль — добавьте ключ: ssh-copy-id%s %s", portFlag(s), s.Host)
		return nil, false
	}
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "Warning:") {
			lines = append(lines, l)
		}
	}
	if len(lines) < 4 {
		j.Log("✗ неожиданный ответ сервера: %q", out)
		return nil, false
	}
	f := strings.Fields(lines[0])
	if len(f) < 2 || f[0] != "Linux" {
		j.Log("✗ поддерживается только Linux, а тут: %s", lines[0])
		return nil, false
	}
	ri := &remoteInfo{systemd: lines[2] == "systemd"}
	switch f[1] {
	case "x86_64", "amd64":
		ri.arch = "amd64"
	case "aarch64", "arm64":
		ri.arch = "arm64"
	default:
		j.Log("✗ архитектура %s пока не поддерживается (есть amd64 и arm64)", f[1])
		return nil, false
	}
	switch lines[3] {
	case "root":
	case "sudo-ok":
		ri.sudo = "sudo -n "
	default:
		j.Log("✗ пользователь не root и sudo требует пароль. Нужен root или sudo NOPASSWD.")
		return nil, false
	}
	if !ri.systemd {
		j.Log("✗ на сервере нет systemd — автоматическая установка не поддерживается")
		return nil, false
	}
	who := "root"
	if ri.sudo != "" {
		who = "sudo"
	}
	j.Log("✓ %s, %s, systemd, права: %s", f[0], f[1], who)
	return ri, true
}

func portSuffix(s Server) string {
	if s.Port > 0 {
		return ":" + strconv.Itoa(s.Port)
	}
	return ""
}

func portFlag(s Server) string {
	if s.Port > 0 {
		return " -p " + strconv.Itoa(s.Port)
	}
	return ""
}

func (m *Manager) RunInstall(s Server) *Job {
	j := m.jobs.New(s, "install")
	n := m.spawn(s.ID)
	n.setBusy("установка агента")
	go func() {
		defer n.setBusy("")
		ok := m.install(j, s)
		j.finish(ok)
		switch {
		case ok && j.tunnel:
			m.event(s.ID, "agent", "ok", "агент "+agentVersion()+" установлен через туннель")
		case ok:
			m.event(s.ID, "agent", "ok", "агент "+agentVersion()+" установлен по SSH")
		default:
			m.event(s.ID, "agent", "err", "установка агента не удалась — подробности в логе подключения")
		}
		if !j.tunnel {
			n.Reconnect()
		}
	}()
	return j
}

func (m *Manager) install(j *Job, s Server) bool {
	// агент уже стоит и на связи — обновляем через туннель (быстрее и не зависит от SSH)
	if m.tunnelUpdate(j, s) {
		j.tunnel = true
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	ri, ok := probe(ctx, j, s)
	if !ok {
		return false
	}
	// порт агента занят чем-то другим?
	out, err := sshRun(ctx, s, fmt.Sprintf(`%sss -ltnpH 'sport = :%d' 2>/dev/null; echo __END__`, ri.sudo, s.AgentPort), nil)
	if err != nil || !strings.Contains(out, "__END__") {
		j.Log("✗ SSH оборвался при проверке порта: %s", strings.TrimSpace(lastLine(out)+" "+fmt.Sprint(err)))
		j.Log("Похоже на ограничение частоты подключений на сервере (ufw limit / MaxStartups) или нестабильную сеть — повторите через минуту.")
		return false
	}
	out = strings.TrimSpace(strings.Replace(out, "__END__", "", 1))
	if o := out; o != "" && !strings.Contains(o, "srvagent") {
		j.Log("✗ порт %d на сервере уже занят: %s", s.AgentPort, o)
		j.Log("Укажите другой «порт агента» в настройках сервера.")
		return false
	}
	bin, err := agentBinary(ri.arch)
	if err != nil {
		j.Log("✗ в хабе нет сборки агента для %s: %v", ri.arch, err)
		return false
	}
	j.Log("Загружаю агент %s (%s, %.1f МБ)…", agentVersion(), ri.arch, float64(len(bin))/1e6)
	if out, err := sshRun(ctx, s, ri.sudo+`sh -c 'mkdir -p /opt/srvagent && cat > /opt/srvagent/srvagent.new'`, bin); err != nil {
		j.Log("✗ загрузка не удалась: %s %v", strings.TrimSpace(out), err)
		return false
	}
	j.Log("✓ загружено")
	j.Log("Устанавливаю systemd-сервис srvagent (127.0.0.1:%d)…", s.AgentPort)
	out, err = sshRun(ctx, s, ri.sudo+"sh -s", []byte(fmt.Sprintf(unitTmpl, s.AgentPort)))
	res := strings.TrimSpace(lastLine(out))
	if err != nil || res != "active" {
		j.Log("✗ сервис не запустился: %s %v", strings.TrimSpace(out), err)
		st, _ := sshRun(ctx, s, ri.sudo+"journalctl -u srvagent -n 15 --no-pager", nil)
		for _, l := range strings.Split(strings.TrimSpace(st), "\n") {
			j.Log("   %s", l)
		}
		return false
	}
	j.Log("✓ srvagent запущен (active)")
	j.Log("Готово. Хаб подключится к агенту через SSH-туннель в течение нескольких секунд.")
	return true
}

func (m *Manager) RunUninstall(s Server, thenRemove bool) *Job {
	j := m.jobs.New(s, "uninstall")
	n := m.spawn(s.ID)
	n.setBusy("удаление агента")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		ok := false
		if ri, pok := probe(ctx, j, s); pok {
			j.Log("Останавливаю и удаляю srvagent…")
			out, err := sshRun(ctx, s, ri.sudo+"sh -s", []byte(uninstallScript))
			if err != nil {
				j.Log("✗ %s %v", strings.TrimSpace(out), err)
			} else {
				j.Log("✓ агент удалён с сервера")
				ok = true
			}
		}
		n.setBusy("")
		if thenRemove && ok {
			m.store.Remove(s.ID)
			dropSecrets(s.ID)
			m.drop(s.ID)
			j.Log("✓ сервер убран из списка")
		} else {
			n.Reconnect()
		}
		j.finish(ok)
	}()
	return j
}

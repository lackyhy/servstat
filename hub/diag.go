package main

// Диагностика подключения: по шагам выясняет, где именно рвётся связь с агентом,
// и пишет всё в лог сервера вместе с подсказками, что делать.

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type sshCfg struct {
	Host, User, Port, ProxyJump, ProxyCmd string
	Keys                                  []string
}

func sshConfigFor(s Server) (sshCfg, error) {
	args := []string{"-G"}
	if s.Port > 0 {
		args = append(args, "-p", strconv.Itoa(s.Port))
	}
	args = append(args, "--", s.Host)
	cmd := exec.Command("ssh", args...)
	detach(cmd)
	out, err := cmd.Output()
	var c sshCfg
	if err != nil {
		return c, err
	}
	home, _ := os.UserHomeDir()
	for _, l := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), " ")
		if !ok {
			continue
		}
		switch k {
		case "hostname":
			c.Host = v
		case "user":
			c.User = v
		case "port":
			c.Port = v
		case "proxyjump":
			if v != "none" {
				c.ProxyJump = v
			}
		case "proxycommand":
			if v != "none" {
				c.ProxyCmd = v
			}
		case "identityfile":
			if strings.HasPrefix(v, "~") {
				v = filepath.Join(home, v[1:])
			}
			c.Keys = append(c.Keys, v)
		}
	}
	return c, nil
}

// Diagnose запускает диагностику в фоне (не чаще одной одновременно на сервер).
func (n *Node) Diagnose(reason string) bool {
	n.mu.Lock()
	if n.diag {
		n.mu.Unlock()
		return false
	}
	n.diag, n.lastDiag = true, time.Now()
	n.mu.Unlock()
	go func() {
		defer func() { n.mu.Lock(); n.diag = false; n.mu.Unlock() }()
		s, ok := n.server()
		if ok {
			n.runDiag(s, reason)
		}
	}()
	return true
}

func (n *Node) runDiag(s Server, reason string) {
	L := &n.clog
	L.addf(lvlInfo, "diag", "── диагностика (%s) ──", reason)
	var text strings.Builder // всё, что видели — для подсказок в конце

	// 1. что ssh на самом деле будет делать с учётом ~/.ssh/config
	c, err := sshConfigFor(s)
	if err != nil {
		L.addf(lvlErr, "diag", "ssh -G не сработал: %v — нет клиента OpenSSH в PATH?", err)
		L.add(lvlHint, "diag", "установите OpenSSH-клиент (Windows: «Дополнительные компоненты → Клиент OpenSSH»)")
		return
	}
	route := fmt.Sprintf("%s@%s, порт %s", c.User, c.Host, c.Port)
	if c.Host != s.Host && !strings.HasSuffix(s.Host, "@"+c.Host) {
		route += fmt.Sprintf(" (алиас «%s» из ~/.ssh/config)", s.Host)
	}
	if c.ProxyJump != "" {
		route += ", через ProxyJump " + c.ProxyJump
	}
	if c.ProxyCmd != "" {
		route += ", через ProxyCommand"
	}
	L.add(lvlInfo, "diag", "куда подключаемся: "+route)

	// 2. ключи на этой машине
	var have []string
	for _, k := range c.Keys {
		if _, err := os.Stat(k); err == nil {
			have = append(have, k)
		}
	}
	if len(have) == 0 {
		L.add(lvlWarn, "diag", "не найдено ни одного файла ключа из IdentityFile: "+strings.Join(c.Keys, ", "))
	} else {
		L.add(lvlInfo, "diag", "файлы ключей: "+strings.Join(have, ", "))
	}
	if os.Getenv("SSH_AUTH_SOCK") != "" {
		L.add(lvlInfo, "diag", "ssh-agent доступен (SSH_AUTH_SOCK)")
	}

	// 3. DNS и TCP — только при прямом подключении
	if c.ProxyJump == "" && c.ProxyCmd == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		t0 := time.Now()
		ips, err := net.DefaultResolver.LookupHost(ctx, c.Host)
		cancel()
		if err != nil {
			L.addf(lvlErr, "dns", "не удалось разрешить %s: %v", c.Host, err)
			text.WriteString("could not resolve\n")
		} else {
			if net.ParseIP(c.Host) == nil {
				L.addf(lvlOK, "dns", "%s → %s (%d мс)", c.Host, strings.Join(ips, ", "), time.Since(t0).Milliseconds())
			}
			if ip := net.ParseIP(ips[0]); ip != nil && fakeIPNet.Contains(ip) {
				L.addf(lvlWarn, "dns", "%s — адрес из 198.18.0.0/15: это fake-ip вашего VPN/прокси (Clash, sing-box, v2rayN…). Соединение идёт через прокси, поэтому «порт открыт» ниже означает только, что прокси принял соединение", ips[0])
			}
			addr := net.JoinHostPort(ips[0], c.Port)
			t0 = time.Now()
			conn, err := net.DialTimeout("tcp", addr, 8*time.Second)
			if err != nil {
				L.addf(lvlErr, "tcp", "подключение к %s: %v (%.1f с)", addr, err, time.Since(t0).Seconds())
				text.WriteString(err.Error() + "\n")
			} else {
				L.addf(lvlOK, "tcp", "порт %s открыт, соединение за %d мс", addr, time.Since(t0).Milliseconds())
				conn.SetReadDeadline(time.Now().Add(6 * time.Second))
				banner, err := bufio.NewReader(conn).ReadString('\n')
				conn.Close()
				banner = strings.TrimSpace(banner)
				switch {
				case strings.HasPrefix(banner, "SSH-"):
					L.add(lvlOK, "tcp", "sshd ответил: "+banner)
				case banner != "":
					L.add(lvlWarn, "tcp", "на порту не SSH, ответ: "+trunc(banner, 120))
					text.WriteString("not ssh banner\n")
				case isTimeout(err):
					L.add(lvlErr, "tcp", "соединение есть, но приветствие sshd не пришло за 6 с")
					text.WriteString("no banner timed out\n")
				default:
					L.addf(lvlErr, "tcp", "соединение закрыто, не прислав приветствие sshd (%v)", err)
					text.WriteString("no banner\n")
				}
			}
		}
	}

	// 4. настоящий вход по SSH с подробным выводом + проверка агента на сервере
	script := fmt.Sprintf(`echo __SS_AUTH__; echo "пользователь: $(id -un), $(uname -srm)"
S=; [ "$(id -u)" = 0 ] || { sudo -n true 2>/dev/null && S="sudo -n" || echo "__SS_NOSUDO__"; }
if [ -x /opt/srvagent/srvagent ]; then echo "агент: /opt/srvagent/srvagent есть"; else echo "__SS_NOAGENT__ /opt/srvagent/srvagent не найден"; fi
if command -v systemctl >/dev/null 2>&1; then
  echo "srvagent.service: $(systemctl is-active srvagent 2>&1), автозапуск: $(systemctl is-enabled srvagent 2>&1)"
  systemctl show srvagent -p ActiveState -p SubState -p NRestarts -p ExecMainStatus -p ActiveEnterTimestamp 2>/dev/null | tr '\n' ' '; echo
fi
L=$( (ss -ltnp 2>/dev/null || $S ss -ltnp 2>/dev/null || netstat -ltnp 2>/dev/null) | grep -E '[:.]%d[[:space:]]' )
if [ -n "$L" ]; then echo "порт %d слушается: $L"; else echo "__SS_NOPORT__ порт %d никто не слушает"; fi
A=$( (ss -ltnp 2>/dev/null || $S ss -ltnp 2>/dev/null) | grep '"srvagent"' | awk '{print $4}' | tr '\n' ' ')
[ -n "$A" ] && echo "srvagent слушает: $A"
if command -v curl >/dev/null 2>&1; then echo "curl 127.0.0.1:%d → HTTP $(curl -s -o /dev/null -m 4 -w '%%{http_code}' http://127.0.0.1:%d/api/overview)"; fi
echo "журнал srvagent:"; $S journalctl -u srvagent -n 15 --no-pager -o short-iso 2>&1 | tail -n 15
echo "df /: $(df -h / 2>/dev/null | awk 'NR==2{print $5" занято, свободно "$4}')"`,
		s.AgentPort, s.AgentPort, s.AgentPort, s.AgentPort, s.AgentPort)
	args := append([]string{"-v"}, sshBaseArgs(s)...)
	args = append(args, "--", s.Host, "sh -s") // скрипт через stdin: ssh -v не печатает его в лог
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", args...)
	sshPrep(cmd, s.ID)
	detach(cmd)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.Stdin = strings.NewReader(script + "\n")
	L.add(lvlInfo, "ssh", "ssh -v "+strings.Join(args[1:len(args)-1], " ")+" sh -s  < скрипт проверки агента")
	t0 := time.Now()
	err = cmd.Run()
	var f diagFlags
	authed := false
	for _, l := range strings.Split(out.String(), "\n") {
		l = strings.TrimRight(l, "\r")
		if strings.TrimSpace(l) == "" {
			continue
		}
		text.WriteString(l + "\n")
		switch {
		case l == "__SS_AUTH__":
			authed = true
			L.addf(lvlOK, "ssh", "вход по SSH выполнен (%.1f с)", time.Since(t0).Seconds())
		case strings.HasPrefix(l, "__SS_NOSUDO__"):
			f.noSudo = true
			L.add(lvlWarn, "сервер", "не root и нет sudo без пароля — агенту нужен root")
		case strings.HasPrefix(l, "__SS_NOAGENT__"), strings.HasPrefix(l, "__SS_NOPORT__"):
			if strings.HasPrefix(l, "__SS_NOAGENT__") {
				f.noAgent = true
			} else {
				f.noPort = true
			}
			L.add(lvlErr, "сервер", strings.TrimSpace(l[strings.Index(l, " "):]))
		case strings.HasPrefix(l, "debug1: "), strings.HasPrefix(l, "debug2: "), strings.HasPrefix(l, "debug3: "),
			strings.HasPrefix(l, "Transferred: sent"), strings.HasPrefix(l, "Bytes per second:"):
			L.add(lvlDebug, "ssh", l)
		case !authed:
			lvl := lvlInfo // сообщения ssh до входа: версия, «Authenticated to…» или ошибки
			if errWordRe.MatchString(l) {
				lvl = lvlErr
			}
			L.add(lvl, "ssh", l)
		default:
			L.add(lvlOut, "сервер", l)
		}
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		L.add(lvlErr, "ssh", "ssh не завершился за 40 с")
		text.WriteString("timed out\n")
	case err != nil && !authed:
		L.addf(lvlErr, "ssh", "ssh завершился с ошибкой: %v", err)
	}

	// 5. подсказки
	f.authed = authed
	for _, h := range diagHints(text.String(), s, c, f) {
		L.add(lvlHint, "diag", h)
	}
	L.add(lvlInfo, "diag", "── диагностика завершена ──")
}

var errWordRe = regexp.MustCompile(`(?i)denied|refused|timed out|timeout|fail|error|closed|reset|could not|cannot|changed|verification|too many|warning|no route|unreachable|bad |invalid`)

func trunc(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

type diagFlags struct{ authed, noAgent, noPort, noSudo bool }

var fakeIPNet = &net.IPNet{IP: net.IPv4(198, 18, 0, 0), Mask: net.CIDRMask(15, 32)}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func diagHints(t string, s Server, c sshCfg, f diagFlags) []string {
	authed := f.authed
	low := strings.ToLower(t)
	has := func(sub ...string) bool {
		for _, x := range sub {
			if strings.Contains(low, strings.ToLower(x)) {
				return true
			}
		}
		return false
	}
	target := s.Host
	if s.Port > 0 {
		target = fmt.Sprintf("-p %d %s", s.Port, s.Host)
	}
	var h []string
	switch {
	case has("could not resolve", "no such host", "name or service not known"):
		h = append(h, "имя хоста не разрешается: проверьте адрес и DNS / VPN")
	case has("remote host identification has changed", "host key verification failed"):
		kh := c.Host
		if c.Port != "" && c.Port != "22" {
			kh = fmt.Sprintf("[%s]:%s", c.Host, c.Port)
		}
		h = append(h, "ключ сервера изменился (переустановка?) — если это ожидаемо, удалите старый: ssh-keygen -R '"+kh+"' и переподключитесь")
	case has("connection refused"):
		h = append(h, "порт закрыт: sshd не запущен или слушает другой порт — проверьте SSH-порт в настройках сервера")
	case has("i/o timeout", "timed out", "operation timed out"):
		h = append(h, "сервер не отвечает: выключен, сеть недоступна, порт режет файрвол/провайдер, либо ваш IP забанен (fail2ban) — проверьте с другой сети или через консоль хостера")
	case has("connection reset", "no banner", "kex_exchange_identification", "connection closed by"):
		if !authed {
			h = append(h, "sshd рвёт соединение до входа: бан fail2ban/ufw limit, MaxStartups, TCP wrappers (hosts.deny) — подождите или проверьте с другой сети")
		}
	case has("permission denied"):
		h = append(h, "сервер не принял ключ: добавьте свой публичный ключ в ~/.ssh/authorized_keys пользователя "+c.User+" (ssh-copy-id "+target+"); вход по паролю хаб не умеет")
	case has("too many authentication failures"):
		h = append(h, "слишком много ключей в ssh-agent — укажите нужный в ~/.ssh/config: IdentityFile …  и IdentitiesOnly yes")
	case has("not ssh banner"):
		h = append(h, "на этом порту не sshd — проверьте SSH-порт")
	}
	if f.noAgent {
		h = append(h, "агент не установлен — «Установить агента» в карточке сервера")
	} else if f.noPort && has("srvagent слушает: ") {
		h = append(h, fmt.Sprintf("srvagent работает, но на другом порту (см. «srvagent слушает» выше), а хаб ждёт %d — поправьте «Порт агента» в настройках сервера", s.AgentPort))
	} else if f.noPort {
		h = append(h, "агент установлен, но не слушает порт: смотрите журнал выше; «Установить / обновить агента» перезапишет его и перезапустит сервис")
	}
	if f.noSudo {
		h = append(h, "нужен root или sudo без пароля (NOPASSWD) для установки и работы агента")
	}
	if authed && !f.noAgent && !f.noPort && has("порт "+strconv.Itoa(s.AgentPort)+" слушается") && has("→ http 200") {
		h = append(h, "агент на сервере работает и отвечает — значит рвётся туннель; нажмите «Переподключить» и смотрите строки tunnel/ssh выше")
	}
	if authed && len(h) == 0 {
		h = append(h, "SSH работает. Если карточка всё ещё красная — нажмите «Переподключить»")
	}
	if !authed && len(h) == 0 {
		h = append(h, "проверьте вручную в терминале: ssh "+target)
	}
	return h
}

package main

// tmux: сессии всех пользователей (агент работает от root и ходит в их сокеты),
// окна и панели, содержимое панели, ввод команд, создание/переименование/закрытие.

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
	"syscall"
	"time"
)

type TmuxPane struct {
	ID      string `json:"id"` // %3
	Window  int    `json:"window"`
	Index   int    `json:"index"`
	Command string `json:"command"`
	PID     int    `json:"pid"`
	Path    string `json:"path"`
	Size    string `json:"size"`
	Active  bool   `json:"active"`
	Dead    bool   `json:"dead"`
	Title   string `json:"title"`
}

type TmuxWindow struct {
	Index  int        `json:"index"`
	Name   string     `json:"name"`
	Active bool       `json:"active"`
	Panes  []TmuxPane `json:"panes"`
}

type TmuxSession struct {
	Socket   string       `json:"socket"`
	User     string       `json:"user"`
	Name     string       `json:"name"`
	Created  int64        `json:"created"`
	Activity int64        `json:"activity"`
	Attached int          `json:"attached"`
	Windows  []TmuxWindow `json:"windows"`
}

type TmuxReport struct {
	Available bool          `json:"available"`
	Version   string        `json:"version,omitempty"`
	Sessions  []TmuxSession `json:"sessions"`
	Sockets   []string      `json:"sockets"`
	Error     string        `json:"error,omitempty"`
}

var (
	sockRe   = regexp.MustCompile(`^/tmp/tmux-\d+/[A-Za-z0-9_.-]+$`)
	tNameRe  = regexp.MustCompile(`^[^\x00-\x1f:.]{1,64}$`)
	paneIDRe = regexp.MustCompile(`^%\d+$`)
)

func tmux(sock string, args ...string) (string, error) {
	return run(8*time.Second, "tmux", append([]string{"-S", sock}, args...)...)
}

// tmuxSockets — сокеты tmux всех пользователей: /tmp/tmux-<uid>/<имя>.
func tmuxSockets() []string {
	var out []string
	dirs, _ := filepath.Glob("/tmp/tmux-*")
	for _, d := range dirs {
		ents, _ := os.ReadDir(d)
		for _, e := range ents {
			p := filepath.Join(d, e.Name())
			if st, err := os.Stat(p); err == nil && st.Mode()&os.ModeSocket != 0 && sockRe.MatchString(p) {
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out
}

func sockOwner(p string) string {
	var st syscall.Stat_t
	if syscall.Stat(p, &st) == nil {
		return userName(st.Uid)
	}
	return "?"
}

func Tmux() TmuxReport {
	rep := TmuxReport{Sessions: []TmuxSession{}, Sockets: []string{}}
	if _, err := exec.LookPath("tmux"); err != nil {
		return rep
	}
	rep.Available = true
	if v, err := run(5*time.Second, "tmux", "-V"); err == nil {
		rep.Version = strings.TrimSpace(v)
	}
	const sep = "\x1f"
	for _, sock := range tmuxSockets() {
		rep.Sockets = append(rep.Sockets, sock)
		out, err := tmux(sock, "list-sessions", "-F", strings.Join([]string{"#{session_name}", "#{session_created}", "#{session_activity}", "#{session_attached}"}, sep))
		if err != nil {
			continue // мёртвый сокет: сервер tmux уже завершился
		}
		byName := map[string]*TmuxSession{}
		var order []string
		for _, l := range splitLines(out) {
			f := strings.Split(l, sep)
			if len(f) < 4 {
				continue
			}
			s := &TmuxSession{Socket: sock, User: sockOwner(sock), Name: f[0], Created: int64(atou(f[1])) * 1000, Activity: int64(atou(f[2])) * 1000, Attached: atoi(f[3])}
			byName[f[0]] = s
			order = append(order, f[0])
		}
		wout, _ := tmux(sock, "list-windows", "-a", "-F", strings.Join([]string{"#{session_name}", "#{window_index}", "#{window_name}", "#{window_active}"}, sep))
		for _, l := range splitLines(wout) {
			f := strings.Split(l, sep)
			if s := byName[f[0]]; s != nil && len(f) >= 4 {
				s.Windows = append(s.Windows, TmuxWindow{Index: atoi(f[1]), Name: f[2], Active: f[3] == "1", Panes: []TmuxPane{}})
			}
		}
		pout, _ := tmux(sock, "list-panes", "-a", "-F", strings.Join([]string{"#{session_name}", "#{window_index}", "#{pane_index}", "#{pane_id}",
			"#{pane_current_command}", "#{pane_pid}", "#{pane_current_path}", "#{pane_width}x#{pane_height}", "#{pane_active}", "#{pane_dead}", "#{pane_title}"}, sep))
		for _, l := range splitLines(pout) {
			f := strings.Split(l, sep)
			s := byName[f[0]]
			if s == nil || len(f) < 11 {
				continue
			}
			wi := atoi(f[1])
			for i := range s.Windows {
				if s.Windows[i].Index == wi {
					s.Windows[i].Panes = append(s.Windows[i].Panes, TmuxPane{ID: f[3], Window: wi, Index: atoi(f[2]), Command: f[4], PID: atoi(f[5]),
						Path: f[6], Size: f[7], Active: f[8] == "1", Dead: f[9] == "1", Title: f[10]})
				}
			}
		}
		for _, n := range order {
			rep.Sessions = append(rep.Sessions, *byName[n])
		}
	}
	return rep
}

func checkSock(sock string) error {
	if !sockRe.MatchString(sock) {
		return errors.New("неверный сокет tmux")
	}
	return nil
}

// TmuxCapture — текст панели с историей (lines строк назад).
func TmuxCapture(sock, pane string, lines int) (string, error) {
	if err := checkSock(sock); err != nil {
		return "", err
	}
	if !paneIDRe.MatchString(pane) {
		return "", errors.New("неверная панель")
	}
	if lines < 0 || lines > 20000 {
		lines = 500
	}
	return tmux(sock, "capture-pane", "-p", "-J", "-t", pane, "-S", strconv.Itoa(-lines))
}

var tmuxKeys = map[string]string{"Enter": "Enter", "C-c": "C-c", "C-d": "C-d", "C-z": "C-z", "C-l": "C-l", "Tab": "Tab", "Escape": "Escape",
	"Up": "Up", "Down": "Down", "Left": "Left", "Right": "Right", "PageUp": "PPage", "PageDown": "NPage", "q": "q"}

// TmuxSend — ввод в панель: текст буквально (-l) и/или одна специальная клавиша.
func TmuxSend(sock, pane, text, key string, enter bool) error {
	if err := checkSock(sock); err != nil {
		return err
	}
	if !paneIDRe.MatchString(pane) {
		return errors.New("неверная панель")
	}
	if text != "" {
		if _, err := tmux(sock, "send-keys", "-t", pane, "-l", "--", text); err != nil {
			return err
		}
	}
	if key != "" {
		k, ok := tmuxKeys[key]
		if !ok {
			return errors.New("неизвестная клавиша")
		}
		if _, err := tmux(sock, "send-keys", "-t", pane, k); err != nil {
			return err
		}
	}
	if enter {
		_, err := tmux(sock, "send-keys", "-t", pane, "Enter")
		return err
	}
	return nil
}

// TmuxAction — kill-session/window/pane, detach, rename, new.
func TmuxAction(action, sock, target, name, cmd string) error {
	if action == "new" {
		if !tNameRe.MatchString(name) {
			return errors.New("имя сессии: 1–64 символа, без «:» и «.»")
		}
		if sock == "" {
			sock = "/tmp/tmux-0/default"
		}
		if err := checkSock(sock); err != nil {
			return err
		}
		os.MkdirAll(filepath.Dir(sock), 0o700)
		args := []string{"new-session", "-d", "-s", name, "-x", "200", "-y", "50"}
		if strings.TrimSpace(cmd) != "" {
			args = append(args, cmd) // tmux сам запускает строку через $SHELL -c
		}
		_, err := tmux(sock, args...)
		return err
	}
	if err := checkSock(sock); err != nil {
		return err
	}
	// цель: сессия «=имя» (точное совпадение), окно «=имя:N» или панель «%N»
	if !(paneIDRe.MatchString(target) || regexp.MustCompile(`^=[^\x00-\x1f]{1,64}(:\d+)?$`).MatchString(target)) {
		return errors.New("неверная цель")
	}
	var err error
	switch action {
	case "kill-session":
		_, err = tmux(sock, "kill-session", "-t", target)
	case "kill-window":
		_, err = tmux(sock, "kill-window", "-t", target)
	case "kill-pane":
		_, err = tmux(sock, "kill-pane", "-t", target)
	case "detach":
		_, err = tmux(sock, "detach-client", "-s", target)
	case "rename":
		if !tNameRe.MatchString(name) {
			return errors.New("имя сессии: 1–64 символа, без «:» и «.»")
		}
		_, err = tmux(sock, "rename-session", "-t", target, name)
	case "split":
		_, err = tmux(sock, "split-window", "-d", "-t", target)
	case "new-window":
		_, err = tmux(sock, "new-window", "-d", "-t", target)
	default:
		return fmt.Errorf("неизвестное действие %q", action)
	}
	return err
}

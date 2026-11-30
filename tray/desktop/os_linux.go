//go:build linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

const exeSuffix = ""

func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func politeStop(p *os.Process) { p.Signal(syscall.SIGTERM) }

func openBrowser(target string) { exec.Command("xdg-open", target).Start() }

// copyToClipboard — wl-copy (Wayland), xclip или xsel (X11), что найдётся.
func copyToClipboard(text string) error {
	for _, c := range [][]string{{"wl-copy"}, {"xclip", "-selection", "clipboard"}, {"xsel", "--clipboard", "--input"}} {
		if _, err := exec.LookPath(c[0]); err != nil {
			continue
		}
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Stdin = strings.NewReader(text)
		if cmd.Run() == nil {
			return nil
		}
	}
	return fmt.Errorf("нет wl-copy, xclip или xsel")
}

// dbusmenu трактует «_» как мнемонику — экранируем.
func label(s string) string { return strings.ReplaceAll(s, "_", "__") }

// StatusNotifierItem принимает PNG как есть.
func iconBytes(png []byte) []byte { return png }

func stateDir() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return d
	}
	return filepath.Join(os.Getenv("HOME"), ".local", "state")
}

// ---------- автозапуск (XDG autostart) ----------

func userAutostartPath() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		dir = filepath.Join(os.Getenv("HOME"), ".config")
	}
	return filepath.Join(dir, "autostart", "servstat-tray.desktop")
}

const systemAutostart = "/etc/xdg/autostart/servstat-tray.desktop"

func autostartEnabled() bool {
	b, err := os.ReadFile(userAutostartPath())
	if err == nil {
		return !strings.Contains(string(b), "Hidden=true")
	}
	return fileExists(systemAutostart)
}

func setAutostart(on bool) {
	p := userAutostartPath()
	os.MkdirAll(filepath.Dir(p), 0o755)
	exe, _ := os.Executable()
	if on && fileExists(systemAutostart) {
		os.Remove(p) // системный ярлык из пакета включён по умолчанию
		return
	}
	hidden := "false"
	if !on {
		hidden = "true"
	}
	os.WriteFile(p, []byte(fmt.Sprintf("[Desktop Entry]\nType=Application\nName=Servstat\nComment=Мониторинг серверов\nExec=%s\nIcon=servstat\nX-GNOME-Autostart-enabled=%t\nHidden=%s\n", exe, on, hidden)), 0o644)
}

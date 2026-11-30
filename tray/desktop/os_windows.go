//go:build windows

package main

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

const exeSuffix = ".exe"

const createNoWindow = 0x08000000

// detach — хаб без консольного окна.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

// На Windows сигналов нет: хаб уже получил /api/shutdown, если не вышел — добиваем.
func politeStop(p *os.Process) {}

func openBrowser(target string) {
	c := exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	detach(c)
	c.Start()
}

// copyToClipboard — через встроенный clip.exe (код ASCII, кодировка не важна).
func copyToClipboard(text string) error {
	c := exec.Command("clip")
	detach(c)
	c.Stdin = strings.NewReader(text)
	return c.Run()
}

// В меню Windows «&» — мнемоника.
func label(s string) string { return strings.ReplaceAll(s, "&", "&&") }

// Трей Windows ждёт ICO; ICO с PNG внутри поддерживается с Vista.
func iconBytes(png []byte) []byte {
	h := make([]byte, 22)
	binary.LittleEndian.PutUint16(h[2:], 1)  // тип: иконка
	binary.LittleEndian.PutUint16(h[4:], 1)  // одна картинка
	h[6], h[7] = 64, 64                      // 64×64
	binary.LittleEndian.PutUint16(h[10:], 1) // planes
	binary.LittleEndian.PutUint16(h[12:], 32)
	binary.LittleEndian.PutUint32(h[14:], uint32(len(png)))
	binary.LittleEndian.PutUint32(h[18:], 22)
	return append(h, png...)
}

func stateDir() string {
	if d := os.Getenv("LOCALAPPDATA"); d != "" {
		return d
	}
	d, _ := os.UserCacheDir()
	return d
}

// ---------- автозапуск: HKCU\...\Run ----------

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func autostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue("Servstat")
	return err == nil
}

func setAutostart(on bool) {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if !on {
		k.DeleteValue("Servstat")
		return
	}
	exe, _ := os.Executable()
	k.SetStringValue("Servstat", `"`+filepath.Clean(exe)+`"`)
}

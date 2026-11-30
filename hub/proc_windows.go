//go:build windows

package main

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

const createNoWindow = 0x08000000

// detach — ssh.exe без консольного окна (хаб запускается из трея без консоли).
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

func killTree(cmd *exec.Cmd) { cmd.Process.Kill() }

func isSSHProcess(pid int) bool {
	c := exec.Command("tasklist", "/FI", "PID eq "+strconv.Itoa(pid), "/FO", "CSV", "/NH")
	detach(c)
	out, _ := c.Output()
	return strings.Contains(strings.ToLower(string(out)), "ssh.exe")
}

func terminatePid(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		p.Kill()
	}
}

// OpenSSH для Windows не поддерживает ControlMaster — шаги установки идут отдельными соединениями.
func sshMuxArgs() []string { return nil }

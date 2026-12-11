//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// detach — своя группа процессов, чтобы гасить туннель вместе с потомками.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func killTree(cmd *exec.Cmd) {
	syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	cmd.Process.Kill()
}

func isSSHProcess(pid int) bool {
	out, _ := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	return strings.HasSuffix(strings.TrimSpace(string(out)), "ssh")
}

func terminatePid(pid int) { syscall.Kill(pid, syscall.SIGTERM) }

// sshCtlDir — каталог для мультиплексированных SSH-соединений: все шаги установки идут
// через одно соединение (серверы с ufw limit / MaxStartups иначе режут частые подключения).
// Создаётся перед каждым использованием: macOS и systemd-tmpfiles чистят /tmp, а хаб работает неделями —
// без каталога ssh падает с «unix_listener: cannot bind to path … No such file or directory».
var sshCtlDir = fmt.Sprintf("/tmp/servstat-%d", os.Getuid())

func sshMuxArgs() []string {
	if err := os.MkdirAll(sshCtlDir, 0o700); err != nil {
		return nil // без мультиплексирования, но ssh хотя бы подключится
	}
	return []string{"-o", "ControlMaster=auto", "-o", "ControlPath=" + sshCtlDir + "/cm-%C", "-o", "ControlPersist=60"}
}

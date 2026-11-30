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
var sshCtlDir = func() string {
	d := fmt.Sprintf("/tmp/servstat-%d", os.Getuid())
	os.MkdirAll(d, 0o700)
	return d
}()

func sshMuxArgs() []string {
	return []string{"-o", "ControlMaster=auto", "-o", "ControlPath=" + sshCtlDir + "/cm-%C", "-o", "ControlPersist=60"}
}

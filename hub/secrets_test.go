package main

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Тестовый бинарник тоже может быть запущен ssh как SSH_ASKPASS.
func TestMain(m *testing.M) {
	askpassMain()
	os.Exit(m.Run())
}

func TestSaveSecrets(t *testing.T) {
	initSecrets(t.TempDir())
	bad := "ssh-ed25519 AAAA x"
	if err := saveSecrets("a", &bad, nil); err == nil {
		t.Fatal("публичный ключ принят как приватный")
	}
	k, p := "-----BEGIN OPENSSH PRIVATE KEY-----\r\nabc\r\n-----END OPENSSH PRIVATE KEY-----", "pw"
	if err := saveSecrets("a", &k, &p); err != nil {
		t.Fatal(err)
	}
	if !hasKey("a") || !hasPass("a") {
		t.Fatal("не сохранено")
	}
	st, _ := os.Stat(keyPath("a"))
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("права ключа %v", st.Mode().Perm())
	}
	b, _ := os.ReadFile(keyPath("a"))
	if strings.Contains(string(b), "\r") || !strings.HasSuffix(string(b), "\n") {
		t.Fatal("ключ не нормализован")
	}
	a := strings.Join(sshBaseArgs(Server{ID: "a"}), " ")
	if strings.Contains(a, "BatchMode=yes") || !strings.Contains(a, "-i "+keyPath("a")) {
		t.Fatalf("аргументы ssh: %s", a)
	}
	empty := ""
	saveSecrets("a", &empty, &empty)
	if hasKey("a") || hasPass("a") {
		t.Fatal("не удалено")
	}
	if a := strings.Join(sshBaseArgs(Server{ID: "a"}), " "); !strings.HasPrefix(a, "-o BatchMode=yes") {
		t.Fatalf("без пароля нужен BatchMode=yes первым: %s", a)
	}
}

func TestValidPub(t *testing.T) {
	for k, ok := range map[string]bool{
		"ssh-ed25519 AAAAC3Nz me@pc":        true,
		"ssh-rsa AAAAB3 x":                  true,
		"ssh-ed25519 AAAA'; rm -rf / #":     false,
		"ssh-ed25519 AAAA\nssh-rsa BBBB":    false,
		"-----BEGIN OPENSSH PRIVATE KEY---": false,
	} {
		if validPub(k) != ok {
			t.Errorf("%q: ждали %v", k, ok)
		}
	}
}

// Скрипт установки публичного ключа: дописывает один раз, учитывает AuthorizedKeysFile. HOME — временный.
func TestInstallPubScript(t *testing.T) {
	home := t.TempDir()
	pub := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAItest test@servstat"
	for i := 0; i < 2; i++ {
		script := strings.Split(installScript(pub), "\n")
		cmd := exec.Command("sh", "-s")
		cmd.Env = append(os.Environ(), "HOME="+home, "PATH=/nonexistent:/usr/bin:/bin") // без sshd — путь по умолчанию
		cmd.Stdin = strings.NewReader(strings.Join(script, "\n"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	b, err := os.ReadFile(filepath.Join(home, ".ssh", "authorized_keys"))
	if err != nil || strings.Count(string(b), "AAAAC3NzaC1lZDI1NTE5AAAAItest") != 1 {
		t.Fatalf("authorized_keys: %q %v", b, err)
	}
}

// Вход через свой ключ с парольной фразой: ssh спрашивает фразу у askpass (сам тестовый бинарник).
// Нужен sshd: SERVSTAT_SSHD_TEST=<порт>, SERVSTAT_SSHD_KEY=<ключ под паролем>, SERVSTAT_SSHD_PASS=<фраза>.
func TestSSHKeyWithAskpass(t *testing.T) {
	port, _ := strconv.Atoi(os.Getenv("SERVSTAT_SSHD_TEST"))
	if port == 0 {
		t.Skip("нет тестового sshd")
	}
	initSecrets(t.TempDir())
	kb, _ := os.ReadFile(os.Getenv("SERVSTAT_SSHD_KEY"))
	k, p := string(kb), os.Getenv("SERVSTAT_SSHD_PASS")
	if err := saveSecrets("srv", &k, &p); err != nil {
		t.Fatal(err)
	}
	u, _ := user.Current()
	s := Server{ID: "srv", Host: u.Username + "@127.0.0.1", Port: port}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := sshRun(ctx, s, "echo servstat-ok", nil)
	if err != nil || !strings.Contains(out, "servstat-ok") {
		t.Fatalf("вход не удался: %v %s", err, out)
	}
	// без пароля тот же ключ не открывается
	empty := ""
	saveSecrets("srv", nil, &empty)
	// напрямую, без мультиплексирования: иначе ssh переиспользует уже открытое соединение
	cmd := exec.CommandContext(ctx, "ssh", append(sshBaseArgs(s), "-o", "IdentityAgent=none", "--", s.Host, "echo servstat-ok")...)
	sshPrep(cmd, s.ID)
	if out, err := cmd.CombinedOutput(); err == nil && strings.Contains(string(out), "servstat-ok") {
		t.Fatal("ключ под паролем открылся без пароля")
	}
}

package main

// Доступ к серверу, если не хватает системного SSH (~/.ssh, ssh-agent): свой приватный ключ и/или пароль.
// Хранятся отдельно от списка серверов — <данные>/keys/<id> (ключ) и <id>.pass (пароль), права 0600;
// в экспорт и «поделиться» не попадают. Ключ передаётся ssh через -i, пароль — через SSH_ASKPASS:
// ssh запускает сам хаб с переменной SERVSTAT_ASKPASS, и тот печатает пароль из файла (askpassMain).
// Публичный ключ, если указан, хаб один раз дописывает на сервер в ~/.ssh/authorized_keys.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var secretDir string // задаётся в main: <данные>/keys

func initSecrets(dataDir string) {
	secretDir = filepath.Join(dataDir, "keys")
	os.MkdirAll(secretDir, 0o700)
}

func keyPath(id string) string  { return filepath.Join(secretDir, id) }
func passPath(id string) string { return filepath.Join(secretDir, id+".pass") }

func fileExists(p string) bool { st, err := os.Stat(p); return err == nil && st.Size() > 0 }

func hasKey(id string) bool  { return secretDir != "" && fileExists(keyPath(id)) }
func hasPass(id string) bool { return secretDir != "" && fileExists(passPath(id)) }

// askpassMain — хаб запущен ssh как SSH_ASKPASS: напечатать пароль и выйти.
func askpassMain() bool {
	p := os.Getenv("SERVSTAT_ASKPASS")
	if p == "" {
		return false
	}
	b, err := os.ReadFile(p)
	if err != nil {
		os.Exit(1)
	}
	os.Stdout.Write(append(bytes.TrimRight(b, "\r\n"), '\n'))
	os.Exit(0)
	return true
}

// sshAuthArgs — опции ssh для своего ключа и пароля.
func sshAuthArgs(id string) []string {
	var a []string
	if hasKey(id) {
		a = append(a, "-i", keyPath(id))
	}
	if hasPass(id) {
		// пароль отдаёт askpass; ключи (свои и системные) пробуются раньше
		a = append(a, "-o", "BatchMode=no", "-o", "PreferredAuthentications=publickey,keyboard-interactive,password", "-o", "NumberOfPasswordPrompts=1")
	}
	return a
}

// sshPrep — окружение для ssh: askpass с паролем сервера.
func sshPrep(cmd *exec.Cmd, id string) {
	if !hasPass(id) {
		return
	}
	self, err := os.Executable()
	if err != nil {
		return
	}
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	cmd.Env = append(env, "SSH_ASKPASS="+self, "SSH_ASKPASS_REQUIRE=force", "DISPLAY=servstat:0", "SERVSTAT_ASKPASS="+passPath(id))
}

// normKey — текст ключа: убрать \r, лишние пробелы по краям, гарантировать перевод строки в конце.
func normKey(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r", ""))
	if s == "" {
		return ""
	}
	return s + "\n"
}

// saveSecrets — сохранить то, что пришло из формы. nil — не трогать, пустая строка — удалить.
func saveSecrets(id string, privKey, password *string) error {
	if secretDir == "" {
		return errors.New("каталог ключей не задан")
	}
	if privKey != nil {
		k := normKey(*privKey)
		if k == "" {
			os.Remove(keyPath(id))
		} else {
			if !strings.Contains(k, "PRIVATE KEY-----") {
				return errors.New("приватный ключ: ожидается текст вида -----BEGIN OPENSSH PRIVATE KEY----- … (не .pub)")
			}
			if err := os.WriteFile(keyPath(id), []byte(k), 0o600); err != nil {
				return err
			}
			os.Chmod(keyPath(id), 0o600) // ssh отказывается от ключа с более широкими правами
		}
	}
	if password != nil {
		if *password == "" {
			os.Remove(passPath(id))
		} else if err := os.WriteFile(passPath(id), []byte(*password), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func dropSecrets(id string) {
	if secretDir != "" {
		os.Remove(keyPath(id))
		os.Remove(passPath(id))
	}
}

// pubFromPriv — публичный ключ из приватного (ssh-keygen -y), чтобы его можно было поставить на сервер.
func pubFromPriv(id string) string {
	if !hasKey(id) {
		return ""
	}
	cmd := exec.Command("ssh-keygen", "-y", "-f", keyPath(id))
	sshPrep(cmd, id) // если ключ под паролем — пароль сервера тот же
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// genKey — новая пара ed25519 для сервера: приватный сохраняется, публичный возвращается.
func genKey(id string) (string, error) {
	tmp, err := os.MkdirTemp(secretDir, "gen")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	f := filepath.Join(tmp, "k")
	out, err := exec.Command("ssh-keygen", "-t", "ed25519", "-N", "", "-C", "servstat-hub", "-f", f, "-q").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("ssh-keygen: %v %s", err, strings.TrimSpace(string(out)))
	}
	priv, err := os.ReadFile(f)
	if err != nil {
		return "", err
	}
	pub, _ := os.ReadFile(f + ".pub")
	p := string(priv)
	if err := saveSecrets(id, &p, nil); err != nil {
		return "", err
	}
	return strings.TrimSpace(string(pub)), nil
}

var pubKeyRe = []string{"ssh-ed25519 ", "ssh-rsa ", "ecdsa-sha2-", "sk-ssh-ed25519@", "sk-ecdsa-sha2-"}

func validPub(k string) bool {
	if strings.ContainsAny(k, "\n'\"`$\\") {
		return false
	}
	for _, p := range pubKeyRe {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	return false
}

// installPubKey — дописать публичный ключ в authorized_keys пользователя на сервере (если его там ещё нет).
// Учитывает AuthorizedKeysFile из sshd -T (бывает не ~/.ssh/authorized_keys).
func installPubKey(s Server, pub string) error {
	pub = strings.TrimSpace(pub)
	if !validPub(pub) {
		return errors.New("публичный ключ: ожидается одна строка вида ssh-ed25519 AAAA… комментарий")
	}
	script := installScript(pub)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	args := append(sshBaseArgs(s), "--", s.Host, "sh", "-s")
	cmd := exec.CommandContext(ctx, "ssh", args...)
	sshPrep(cmd, s.ID)
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("не удалось добавить ключ на сервер: %v: %s", err, lastLines(string(out), 3))
	}
	return nil
}

// installScript — sh-скрипт на сервере: дописать ключ в authorized_keys, если его там нет.
func installScript(pub string) string {
	return `set -e
k='` + pub + `'
f=$(sshd -T 2>/dev/null | awk '$1=="authorizedkeysfile"{print $2; exit}' || true)
[ -n "$f" ] || f=.ssh/authorized_keys
f=$(printf '%s' "$f" | sed "s|%h|$HOME|g; s|%u|$(id -un)|g; s|%%|%|g")
case "$f" in /*) ;; *) f="$HOME/$f" ;; esac
mkdir -p "$(dirname "$f")"; chmod 700 "$(dirname "$f")" 2>/dev/null || true
touch "$f"; chmod 600 "$f"
b=$(printf '%s' "$k" | awk '{print $2}')
if grep -qF "$b" "$f"; then echo "уже есть: $f"; else printf '%s\n' "$k" >> "$f"; echo "добавлен: $f"; fi`
}

func lastLines(s string, n int) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, " / ")
}

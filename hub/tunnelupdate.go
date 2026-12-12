package main

// Обновление агента через уже открытый туннель — без нового SSH-подключения (Ruru и подобные
// серверы с капризным SSH: туннель живой, а новые подключения не проходят).
// Использует то, что умеет агент с 1.0.0: загрузку файла и выполнение команды от root.
// Шаги: архитектура → загрузка бинарника → проверка SHA-256 → подмена → systemctl restart → ждём новую версию.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// agentExec — команда через агента; ждёт завершения и возвращает вывод (без меток времени).
func (m *Manager) agentExec(s Server, cmd string, timeout time.Duration) (string, bool, error) {
	var r struct{ Job string }
	if err := m.agentPost(s, "/api/exec", map[string]any{"cmd": cmd, "timeout": int(timeout.Seconds())}, &r); err != nil {
		return "", false, err
	}
	deadline := time.Now().Add(timeout + 10*time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(700 * time.Millisecond)
		resp, err := (&http.Client{Timeout: 10 * time.Second}).Get(fmt.Sprintf("http://127.0.0.1:%d/api/jobs/%s", s.LocalPort, r.Job))
		if err != nil {
			continue
		}
		var j struct {
			Lines []string
			Done  bool
			OK    bool
		}
		json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&j)
		resp.Body.Close()
		if j.Done {
			var out []string
			for _, l := range j.Lines {
				if len(l) > 10 && l[2] == ':' && l[5] == ':' {
					l = l[10:] // «15:04:05  »
				}
				if strings.HasPrefix(l, "код выхода ") || strings.HasPrefix(l, "✓ ") || strings.HasPrefix(l, "✗ ") {
					continue
				}
				out = append(out, l)
			}
			return strings.Join(out, "\n"), j.OK, nil
		}
	}
	return "", false, errors.New("агент не завершил команду вовремя")
}

func (m *Manager) agentUpload(s Server, dir, name string, data []byte) error {
	req, _ := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d/api/fs/upload?dir=%s&name=%s", s.LocalPort, urlQuery(dir), urlQuery(name)), bytes.NewReader(data))
	req.Header.Set("X-Agent", "1")
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// tunnelUpdate — true, если агент обновлён через туннель; false — нужно ставить по SSH.
func (m *Manager) tunnelUpdate(j *Job, s Server) bool {
	_, n, why := m.onlineNode(s.ID, "exec")
	if why != "" {
		if why != "агент старой версии — обновите агента" {
			j.Log("через туннель не получится (%s) — ставлю по SSH", why)
		}
		return false
	}
	n.mu.Lock()
	canUpload := n.sum.Has("files")
	n.mu.Unlock()
	if !canUpload {
		return false
	}
	j.Log("Обновляю через открытый туннель, без нового SSH-подключения…")
	out, _, err := m.agentExec(s, "uname -m; [ -x /opt/srvagent/srvagent ] && echo has-bin", 30*time.Second)
	if err != nil {
		j.Log("✗ агент не ответил: %v", err)
		return false
	}
	arch := ""
	switch {
	case strings.Contains(out, "x86_64"):
		arch = "amd64"
	case strings.Contains(out, "aarch64"), strings.Contains(out, "arm64"):
		arch = "arm64"
	}
	if arch == "" || !strings.Contains(out, "has-bin") {
		j.Log("✗ не определил архитектуру или нет /opt/srvagent/srvagent (%s)", strings.TrimSpace(out))
		return false
	}
	bin, err := agentBinary(arch)
	if err != nil {
		j.Log("✗ в хабе нет сборки агента для %s", arch)
		return false
	}
	sum := sha256.Sum256(bin)
	hexsum := hex.EncodeToString(sum[:])
	j.Log("Загружаю агент %s (%s, %.1f МБ) через туннель…", agentVersion(), arch, float64(len(bin))/1e6)
	if err := m.agentUpload(s, "/opt/srvagent", "srvagent.new", bin); err != nil {
		j.Log("✗ загрузка не удалась: %v", err)
		return false
	}
	j.Log("✓ загружено, проверяю контрольную сумму и подменяю")
	// перезапуск — через 2 с отдельным таймером systemd (вне cgroup агента): команда успевает вернуть ответ,
	// а перезапуск выполнится, даже когда старый агент завершится
	script := fmt.Sprintf(`set -e; cd /opt/srvagent
echo "%s  srvagent.new" | sha256sum -c - >/dev/null
chmod 755 srvagent.new
mv -f srvagent.new srvagent
echo swapped
if command -v systemd-run >/dev/null 2>&1; then systemd-run --quiet --on-active=2 --unit=srvagent-update-$$ systemctl restart srvagent; else systemctl --no-block restart srvagent; fi`, hexsum)
	out, ok, err := m.agentExec(s, script, 30*time.Second)
	switch {
	case strings.Contains(out, "swapped"):
		j.Log("✓ бинарник заменён, агент перезапускается…")
	case err != nil:
		// ответ мог потеряться вместе со старым агентом — проверим по версии
		j.Log("ответ на подмену не дошёл (%v), проверяю, вернулся ли агент с новой версией…", err)
	case !ok:
		j.Log("✗ подмена не удалась: %s", strings.TrimSpace(out))
		return false
	}
	want := agentVersion()
	for i := 0; i < 45; i++ {
		time.Sleep(2 * time.Second)
		n.mu.Lock()
		v, fresh := "", !n.lastOK.IsZero() && time.Since(n.lastOK) < 5*time.Second
		if n.sum != nil {
			v = n.sum.Version
		}
		n.mu.Unlock()
		if fresh && v == want {
			j.Log("✓ агент %s на связи — обновлено без нового SSH", want)
			return true
		}
	}
	j.Log("✗ агент не вернулся с версией %s за 90 с — пробую по SSH", want)
	return false
}

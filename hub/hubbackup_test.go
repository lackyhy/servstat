package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHubBackupRoundtrip(t *testing.T) {
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "servers.json"), []byte(`[{"id":"a"}]`), 0o600)
	os.MkdirAll(filepath.Join(src, "keys"), 0o700)
	os.WriteFile(filepath.Join(src, "keys", "a"), []byte("PRIVATE"), 0o600)
	os.MkdirAll(filepath.Join(src, "logs"), 0o700)
	os.WriteFile(filepath.Join(src, "logs", "a.log"), []byte("log"), 0o600)
	os.WriteFile(filepath.Join(src, "tunnels.pid"), []byte("1"), 0o600)

	data, n, err := hbArchive(src)
	if err != nil || n != 2 {
		t.Fatalf("архив: %v, файлов %d (ждали 2 — без логов и pid)", err, n)
	}
	blob, err := hbEncrypt("пароль-123", data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hbOpen("не тот пароль", blob); err == nil {
		t.Fatal("неверный пароль должен не подойти")
	}
	if _, err := hbEncrypt("short", data); err == nil {
		t.Fatal("короткий пароль должен не подойти")
	}
	es, err := hbOpen("пароль-123", blob)
	if err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	os.WriteFile(filepath.Join(dst, "servers.json"), []byte(`[]`), 0o600)
	os.WriteFile(filepath.Join(dst, "notify.json"), []byte(`{}`), 0o600)
	old, err := hbRestore(dst, es)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "keys", "a")); string(b) != "PRIVATE" {
		t.Fatalf("ключ не восстановлен: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(old, "notify.json")); string(b) != "{}" {
		t.Fatal("прежние данные должны лежать в before-restore")
	}
	if _, err := os.Stat(filepath.Join(dst, "notify.json")); err == nil {
		t.Fatal("файла, которого нет в копии, на месте быть не должно")
	}
	// повреждённая копия
	blob[len(blob)-1] ^= 1
	if _, err := hbOpen("пароль-123", blob); err == nil {
		t.Fatal("повреждённая копия должна не открыться")
	}
}

package main

// Бэкап конфигов серверов в хаб: раз в сутки (и по кнопке) хаб забирает у агента tar.gz с конфигами
// (nginx, xray/3x-ui, ssh, fail2ban, systemd, cron…). Новая версия сохраняется, только если что-то
// изменилось; история — до 100 версий на сервер. Хранится в <данные>/backups/<id>/ с правами 0600.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	backupKeep = 100
)

type BFile struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Hash  string `json:"hash"`
	Mode  int64  `json:"mode"`
	MTime int64  `json:"mtime"`
}

type BVersion struct {
	ID      string   `json:"id"` // 20061201-150405
	T       int64    `json:"t"`
	Files   int      `json:"files"`
	Size    int64    `json:"size"`
	Added   []string `json:"added,omitempty"`
	Removed []string `json:"removed,omitempty"`
	Changed []string `json:"changed,omitempty"`
	Reason  string   `json:"reason,omitempty"`
}

type BIndex struct {
	Versions  []BVersion `json:"versions"`
	LastCheck int64      `json:"lastCheck"`
	LastErr   string     `json:"lastErr,omitempty"`
}

var backupMu sync.Mutex // одна запись индекса за раз

func (m *Manager) backupDir(id string) string {
	return filepath.Join(filepath.Dir(m.pidFile), "backups", id)
}

func (m *Manager) loadBIndex(id string) BIndex {
	var ix BIndex
	if b, err := os.ReadFile(filepath.Join(m.backupDir(id), "index.json")); err == nil {
		json.Unmarshal(b, &ix)
	}
	if ix.Versions == nil {
		ix.Versions = []BVersion{}
	}
	return ix
}

func (m *Manager) saveBIndex(id string, ix BIndex) {
	d := m.backupDir(id)
	os.MkdirAll(d, 0o700)
	b, _ := json.MarshalIndent(ix, "", " ")
	tmp := filepath.Join(d, "index.json.tmp")
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, filepath.Join(d, "index.json"))
	}
}

func readManifest(gz []byte) ([]BFile, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	var out []BFile
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		sh := sha256.New()
		n, _ := io.Copy(sh, tr)
		out = append(out, BFile{Path: "/" + h.Name, Size: n, Hash: hex.EncodeToString(sh.Sum(nil))[:16], Mode: h.Mode, MTime: h.ModTime.UnixMilli()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func (m *Manager) manifest(id, ver string) ([]BFile, error) {
	var mf []BFile
	b, err := os.ReadFile(filepath.Join(m.backupDir(id), ver+".json"))
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal(b, &mf)
	return mf, err
}

// RunBackup забирает архив у агента. Возвращает версию (новую или последнюю, если изменений нет).
func (n *Node) RunBackup(reason string) (*BVersion, error) {
	s, ok := n.server()
	if !ok {
		return nil, errors.New("сервер не найден")
	}
	n.mu.Lock()
	if n.backupBusy {
		n.mu.Unlock()
		return nil, errors.New("бэкап уже идёт")
	}
	n.backupBusy = true
	n.mu.Unlock()
	defer func() { n.mu.Lock(); n.backupBusy = false; n.mu.Unlock() }()

	m := n.m
	fail := func(err error) (*BVersion, error) {
		backupMu.Lock()
		ix := m.loadBIndex(s.ID)
		ix.LastCheck, ix.LastErr = time.Now().UnixMilli(), err.Error()
		m.saveBIndex(s.ID, ix)
		backupMu.Unlock()
		return nil, err
	}
	c := &http.Client{Timeout: 90 * time.Second}
	resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/api/backup", s.LocalPort))
	if err != nil {
		return fail(fmt.Errorf("агент не ответил: %v", err))
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return fail(errors.New("агент старой версии — обновите агента, чтобы делать бэкапы"))
	}
	if resp.StatusCode != 200 {
		return fail(fmt.Errorf("агент ответил HTTP %d", resp.StatusCode))
	}
	gz, err := io.ReadAll(io.LimitReader(resp.Body, 200<<20))
	if err != nil {
		return fail(err)
	}
	mf, err := readManifest(gz)
	if err != nil {
		return fail(fmt.Errorf("архив повреждён: %v", err))
	}

	backupMu.Lock()
	defer backupMu.Unlock()
	ix := m.loadBIndex(s.ID)
	ix.LastCheck, ix.LastErr = time.Now().UnixMilli(), ""
	v := BVersion{ID: time.Now().Format("20060102-150405"), T: time.Now().UnixMilli(), Files: len(mf), Reason: reason}
	for _, f := range mf {
		v.Size += f.Size
	}
	if len(ix.Versions) > 0 {
		last := ix.Versions[len(ix.Versions)-1]
		prev, _ := m.manifest(s.ID, last.ID)
		pm := map[string]string{}
		for _, f := range prev {
			pm[f.Path] = f.Hash
		}
		cur := map[string]bool{}
		for _, f := range mf {
			cur[f.Path] = true
			h, ok := pm[f.Path]
			switch {
			case !ok:
				v.Added = append(v.Added, f.Path)
			case h != f.Hash:
				v.Changed = append(v.Changed, f.Path)
			}
		}
		for _, f := range prev {
			if !cur[f.Path] {
				v.Removed = append(v.Removed, f.Path)
			}
		}
		if len(v.Added)+len(v.Changed)+len(v.Removed) == 0 {
			m.saveBIndex(s.ID, ix)
			n.clog.add(lvlInfo, "backup", fmt.Sprintf("бэкап конфигов: изменений нет (%d файлов)", len(mf)))
			return &last, nil
		}
	}
	d := m.backupDir(s.ID)
	os.MkdirAll(d, 0o700)
	if err := os.WriteFile(filepath.Join(d, v.ID+".tar.gz"), gz, 0o600); err != nil {
		return nil, err
	}
	mb, _ := json.Marshal(mf)
	os.WriteFile(filepath.Join(d, v.ID+".json"), mb, 0o600)
	ix.Versions = append(ix.Versions, v)
	for len(ix.Versions) > backupKeep {
		old := ix.Versions[0]
		os.Remove(filepath.Join(d, old.ID+".tar.gz"))
		os.Remove(filepath.Join(d, old.ID+".json"))
		ix.Versions = ix.Versions[1:]
	}
	m.saveBIndex(s.ID, ix)
	n.clog.add(lvlOK, "backup", fmt.Sprintf("бэкап конфигов сохранён: %d файлов, изменено %d, новых %d, удалено %d", len(mf), len(v.Changed), len(v.Added), len(v.Removed)))
	if len(ix.Versions) == 1 {
		m.event(s.ID, "backup", "info", fmt.Sprintf("первый бэкап конфигов: %d файлов", len(mf)))
	} else {
		m.event(s.ID, "change", "warn", "изменились конфиги: "+strings.TrimSuffix(listFiles(v.Changed, "изменён", "изменено")+listFiles(v.Added, "новый", "новых")+listFiles(v.Removed, "удалён", "удалено"), "; "))
	}
	return &v, nil
}

// backupLoop — раз в 10 минут проверяет, у кого бэкап старше суток, и делает его (по одному серверу за раз).
func (m *Manager) backupLoop() {
	time.Sleep(2 * time.Minute)
	for {
		for _, s := range m.store.List() {
			n := m.node(s.ID)
			if n == nil || s.Disabled {
				continue
			}
			n.mu.Lock()
			ok := !n.lastOK.IsZero() && time.Since(n.lastOK) < 15*time.Second
			n.mu.Unlock()
			if !ok {
				continue
			}
			ix := m.loadBIndex(s.ID)
			if every := backupInterval(); every == 0 || time.Since(time.UnixMilli(ix.LastCheck)) < every {
				continue
			}
			if _, err := n.RunBackup("ежедневный"); err != nil {
				log.Printf("[%s] бэкап конфигов: %v", s.Name, err)
			}
		}
		time.Sleep(10 * time.Minute)
	}
}

// BackupFile — содержимое файла из версии.
func (m *Manager) BackupFile(id, ver, path string) ([]byte, error) {
	if !validVer(ver) {
		return nil, errors.New("неверная версия")
	}
	f, err := os.Open(filepath.Join(m.backupDir(id), ver+".tar.gz"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	want := strings.TrimPrefix(path, "/")
	for {
		h, err := tr.Next()
		if err != nil {
			return nil, errors.New("файла нет в этой версии")
		}
		if h.Name == want {
			return io.ReadAll(io.LimitReader(tr, 16<<20))
		}
	}
}

func validVer(v string) bool {
	if len(v) != 15 || v[8] != '-' {
		return false
	}
	for i, c := range v {
		if i != 8 && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// listFiles — «изменено 3: /etc/a, /etc/b, /etc/c; »
func listFiles(l []string, one, many string) string {
	if len(l) == 0 {
		return ""
	}
	show := l
	if len(show) > 5 {
		show = show[:5]
	}
	t := strings.Join(show, ", ")
	if len(l) > 5 {
		t += fmt.Sprintf(" и ещё %d", len(l)-5)
	}
	if len(l) == 1 {
		return one + ": " + t + "; "
	}
	return fmt.Sprintf("%s %d: %s; ", many, len(l), t)
}

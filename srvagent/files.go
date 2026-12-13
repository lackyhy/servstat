package main

// Файлы на сервере: список каталога, просмотр и правка текстовых файлов, скачивание и загрузка,
// создание каталога, переименование, удаление. Агент работает от root — доступ только через
// SSH-туннель, а изменяющие запросы требуют X-Agent (см. guard в main.go).
// Перед перезаписью файла старая версия кладётся в /var/lib/srvagent/backups.

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	fileReadMax   = 4 << 20 // показать/редактировать — до 4 МБ
	fileUploadMax = 512 << 20
	fileBackupDir = "/var/lib/srvagent/backups"
)

type FileEntry struct {
	Name   string `json:"name"`
	Type   string `json:"type"` // dir, file, link, other
	Size   int64  `json:"size"`
	Mode   string `json:"mode"`
	Owner  string `json:"owner"`
	Group  string `json:"group"`
	MTime  int64  `json:"mtime"`
	Target string `json:"target,omitempty"` // куда указывает ссылка
	ToDir  bool   `json:"toDir,omitempty"`  // ссылка на каталог
}

type DirList struct {
	Path    string      `json:"path"`
	Entries []FileEntry `json:"entries"`
	Total   int         `json:"total"`
}

func cleanPath(p string) (string, error) {
	if p == "" {
		p = "/"
	}
	if !filepath.IsAbs(p) {
		return "", errors.New("нужен абсолютный путь")
	}
	return filepath.Clean(p), nil
}

func groupName(gid uint32) string {
	b, _ := os.ReadFile("/etc/group")
	pre := fmt.Sprint(gid)
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(l, ":")
		if len(f) >= 3 && f[2] == pre {
			return f[0]
		}
	}
	return pre
}

func entryOf(dir string, fi os.FileInfo) FileEntry {
	e := FileEntry{Name: fi.Name(), Size: fi.Size(), Mode: fi.Mode().String(), MTime: fi.ModTime().UnixMilli()}
	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		e.Type = "link"
		e.Target, _ = os.Readlink(filepath.Join(dir, fi.Name()))
		if st, err := os.Stat(filepath.Join(dir, fi.Name())); err == nil {
			e.ToDir = st.IsDir()
			e.Size = st.Size()
		}
	case fi.IsDir():
		e.Type = "dir"
	case fi.Mode().IsRegular():
		e.Type = "file"
	default:
		e.Type = "other"
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		e.Owner, e.Group = userName(st.Uid), groupName(st.Gid)
	}
	return e
}

func ListDir(p string) (DirList, error) {
	p, err := cleanPath(p)
	if err != nil {
		return DirList{}, err
	}
	ents, err := os.ReadDir(p)
	if err != nil {
		return DirList{}, err
	}
	out := DirList{Path: p, Entries: []FileEntry{}, Total: len(ents)}
	const limit = 5000
	for i, d := range ents {
		if i >= limit {
			break
		}
		fi, err := d.Info()
		if err != nil {
			continue
		}
		out.Entries = append(out.Entries, entryOf(p, fi))
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		ad, bd := a.Type == "dir" || a.ToDir, b.Type == "dir" || b.ToDir
		if ad != bd {
			return ad
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return out, nil
}

type FileText struct {
	Path   string    `json:"path"`
	Text   string    `json:"text,omitempty"`
	Binary bool      `json:"binary,omitempty"`
	TooBig bool      `json:"tooBig,omitempty"`
	SQLite bool      `json:"sqlite,omitempty"` // база SQLite — открывается просмотром таблиц
	Info   FileEntry `json:"info"`
}

func ReadText(p string) (FileText, error) {
	p, err := cleanPath(p)
	if err != nil {
		return FileText{}, err
	}
	fi, err := os.Stat(p)
	if err != nil {
		return FileText{}, err
	}
	if fi.IsDir() {
		return FileText{}, errors.New("это каталог")
	}
	ft := FileText{Path: p, Info: entryOf(filepath.Dir(p), fi)}
	if !fi.Mode().IsRegular() {
		ft.Binary = true
		return ft, nil
	}
	if sqlIsDB(p) {
		ft.SQLite, ft.Binary = true, true
		return ft, nil
	}
	if fi.Size() > fileReadMax {
		ft.TooBig = true
		return ft, nil
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ft, err
	}
	if !utf8.Valid(b) || strings.ContainsRune(string(b[:min(len(b), 8192)]), 0) {
		ft.Binary = true
		return ft, nil
	}
	ft.Text = string(b)
	return ft, nil
}

// backupFile — копия перед перезаписью/удалением: /var/lib/srvagent/backups/<время>_<путь через _>.
func backupFile(p string) {
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 50<<20 {
		return
	}
	os.MkdirAll(fileBackupDir, 0o700)
	name := time.Now().Format("20060102-150405") + "_" + strings.ReplaceAll(strings.TrimPrefix(p, "/"), "/", "_")
	src, err := os.Open(p)
	if err != nil {
		return
	}
	defer src.Close()
	dst, err := os.OpenFile(filepath.Join(fileBackupDir, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	io.Copy(dst, src)
	dst.Close()
	// храним последние 300 копий
	ents, _ := os.ReadDir(fileBackupDir)
	if len(ents) > 300 {
		for _, e := range ents[:len(ents)-300] {
			os.Remove(filepath.Join(fileBackupDir, e.Name()))
		}
	}
}

// WriteText сохраняет файл с сохранением прав и владельца. mtime — время изменения, которое видел
// редактор: если файл с тех пор поменялся, запись отклоняется (защита от затирания чужих правок).
func WriteText(p, text string, mtime int64, create bool) (FileEntry, error) {
	p, err := cleanPath(p)
	if err != nil {
		return FileEntry{}, err
	}
	mode := os.FileMode(0o644)
	var uid, gid = -1, -1
	if fi, err := os.Stat(p); err == nil {
		if fi.IsDir() {
			return FileEntry{}, errors.New("это каталог")
		}
		if create {
			return FileEntry{}, errors.New("файл уже существует")
		}
		if mtime != 0 && fi.ModTime().UnixMilli() != mtime {
			return FileEntry{}, errors.New("файл изменился на сервере после открытия — откройте заново, чтобы не затереть чужие правки")
		}
		mode = fi.Mode().Perm()
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			uid, gid = int(st.Uid), int(st.Gid)
		}
		backupFile(p)
	} else if !create {
		return FileEntry{}, err
	}
	tmp := filepath.Join(filepath.Dir(p), "."+filepath.Base(p)+".servstat-tmp")
	if err := os.WriteFile(tmp, []byte(text), mode); err != nil {
		return FileEntry{}, err
	}
	os.Chmod(tmp, mode)
	if uid >= 0 {
		os.Chown(tmp, uid, gid)
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return FileEntry{}, err
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return FileEntry{}, err
	}
	return entryOf(filepath.Dir(p), fi), nil
}

func ServeDownload(w http.ResponseWriter, r *http.Request, p string) {
	p, err := cleanPath(p)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	f, err := os.Open(p)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		writeErr(w, 400, "это каталог")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", strings.ReplaceAll(urlPathEscape(filepath.Base(p)), "+", "%20")))
	http.ServeContent(w, r, filepath.Base(p), fi.ModTime(), f)
}

func Upload(r *http.Request, dir, name string) (FileEntry, error) {
	dir, err := cleanPath(dir)
	if err != nil {
		return FileEntry{}, err
	}
	if name == "" || strings.ContainsAny(name, "/\x00") || name == "." || name == ".." {
		return FileEntry{}, errors.New("неверное имя файла")
	}
	p := filepath.Join(dir, name)
	if _, err := os.Stat(p); err == nil {
		backupFile(p)
	}
	tmp := filepath.Join(dir, "."+name+".servstat-up")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return FileEntry{}, err
	}
	_, err = io.Copy(f, io.LimitReader(r.Body, fileUploadMax+1))
	f.Close()
	if err != nil {
		os.Remove(tmp)
		return FileEntry{}, err
	}
	if fi, _ := os.Stat(tmp); fi != nil && fi.Size() > fileUploadMax {
		os.Remove(tmp)
		return FileEntry{}, errors.New("файл больше 512 МБ")
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return FileEntry{}, err
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return FileEntry{}, err
	}
	return entryOf(dir, fi), nil
}

var protectedPaths = map[string]bool{"/": true, "/bin": true, "/boot": true, "/dev": true, "/etc": true, "/home": true, "/lib": true,
	"/lib64": true, "/proc": true, "/root": true, "/sbin": true, "/sys": true, "/usr": true, "/var": true, "/opt": true, "/run": true, "/srv": true, "/tmp": true}

func FileOp(op, p, to string, recursive bool) error {
	p, err := cleanPath(p)
	if err != nil {
		return err
	}
	switch op {
	case "mkdir":
		return os.MkdirAll(p, 0o755)
	case "rename":
		to, err := cleanPath(to)
		if err != nil {
			return err
		}
		if protectedPaths[p] {
			return errors.New("системный каталог переименовывать нельзя")
		}
		if _, err := os.Lstat(to); err == nil {
			return errors.New("такое имя уже есть")
		}
		return os.Rename(p, to)
	case "delete":
		if protectedPaths[p] || strings.HasPrefix(p, "/proc/") || strings.HasPrefix(p, "/sys/") || strings.HasPrefix(p, "/dev/") {
			return errors.New("этот путь удалять нельзя")
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if fi.IsDir() && recursive {
			return os.RemoveAll(p)
		}
		if fi.Mode().IsRegular() {
			backupFile(p)
		}
		return os.Remove(p)
	case "chmod":
		var m uint32
		if _, err := fmt.Sscanf(to, "%o", &m); err != nil || m > 0o7777 {
			return errors.New("права в восьмеричном виде, например 644")
		}
		return os.Chmod(p, os.FileMode(m))
	}
	return fmt.Errorf("неизвестная операция %q", op)
}

func urlPathEscape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// DirSizes — размер содержимого подкаталогов (du -sb на глубину 1, в пределах одной ФС).
// Долго на больших деревьях, поэтому с таймаутом: что успело посчитаться — отдаём (partial).
type DirSizes struct {
	Path    string           `json:"path"`
	Sizes   map[string]int64 `json:"sizes"`
	Total   int64            `json:"total"`
	Partial bool             `json:"partial,omitempty"`
}

var dirSizeCache = struct {
	sync.Mutex
	m map[string]dirSizeEntry
}{m: map[string]dirSizeEntry{}}

type dirSizeEntry struct {
	d  DirSizes
	at time.Time
}

func DirSizesOf(p string) (DirSizes, error) {
	p, err := cleanPath(p)
	if err != nil {
		return DirSizes{}, err
	}
	dirSizeCache.Lock()
	if e, ok := dirSizeCache.m[p]; ok && time.Since(e.at) < 2*time.Minute {
		dirSizeCache.Unlock()
		return e.d, nil
	}
	dirSizeCache.Unlock()
	if strings.HasPrefix(p+"/", "/proc/") || strings.HasPrefix(p+"/", "/sys/") || strings.HasPrefix(p+"/", "/dev/") {
		return DirSizes{Path: p, Sizes: map[string]int64{}}, nil
	}
	out, err := run(25*time.Second, "nice", "-n", "15", "du", "-x", "-b", "--max-depth=1", p)
	d := DirSizes{Path: p, Sizes: map[string]int64{}, Partial: err != nil}
	for _, l := range splitLines(out) {
		sz, path, ok := strings.Cut(l, "\t")
		if !ok {
			continue
		}
		n, _ := strconv.ParseInt(strings.TrimSpace(sz), 10, 64)
		if path == p {
			d.Total = n
		} else {
			d.Sizes[filepath.Base(path)] = n
		}
	}
	dirSizeCache.Lock()
	dirSizeCache.m[p] = dirSizeEntry{d, time.Now()}
	if len(dirSizeCache.m) > 200 {
		dirSizeCache.m = map[string]dirSizeEntry{}
	}
	dirSizeCache.Unlock()
	return d, nil
}

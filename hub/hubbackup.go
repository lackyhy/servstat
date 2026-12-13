package main

// Резервная копия самого хаба: раз в сутки архив его данных (серверы, настройки, уведомления,
// ключи и пароли SSH, история метрик, события, бэкапы конфигов; без логов) шифруется паролем
// и уходит на выбранный сервер — агент хранит последние 7 копий и прочитать их не может.
// Восстановление: в настройках хаба (файлом или прямо с сервера) или `srvhub -restore файл.ssb`.
//
// Формат .ssb: "SERVSTAT-BACKUP1\n", соль 16 байт, nonce 12 байт, AES-256-GCM(tar.gz).
// Ключ — PBKDF2-SHA256 от пароля, 600 000 итераций.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const hbMagic = "SERVSTAT-BACKUP1\n"

type HubBackupCfg struct {
	On       bool   `json:"on"`
	Server   string `json:"server"`
	Time     string `json:"time"` // ЧЧ:ММ
	Pass     string `json:"pass,omitempty"`
	Last     int64  `json:"last,omitempty"`
	LastErr  string `json:"lastErr,omitempty"`
	LastSize int64  `json:"lastSize,omitempty"`
	LastName string `json:"lastName,omitempty"`
}

var hb = struct {
	sync.Mutex
	dir     string
	cfg     HubBackupCfg
	running bool
}{}

func hbPath() string { return filepath.Join(hb.dir, "hubbackup.json") }

func hbInit(dir string) {
	hb.dir = dir
	hb.cfg = HubBackupCfg{Time: "04:30"}
	if b, err := os.ReadFile(hbPath()); err == nil {
		json.Unmarshal(b, &hb.cfg)
	}
}

func hbSave() {
	b, _ := json.MarshalIndent(hb.cfg, "", "  ")
	tmp := hbPath() + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, hbPath())
	}
}

// что не кладём в копию: логи, служебное, прошлые «до восстановления»
func hbSkip(rel string) bool {
	top := strings.SplitN(filepath.ToSlash(rel), "/", 2)[0]
	return top == "logs" || top == "tunnels.pid" || top == "hubbackup.json" || strings.HasPrefix(top, "before-restore-") ||
		strings.HasSuffix(rel, ".tmp") || strings.HasPrefix(filepath.Base(rel), ".")
}

func hbArchive(dir string) ([]byte, int, error) {
	var buf bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	tw := tar.NewWriter(gz)
	n := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		if rel == "." {
			return nil
		}
		if hbSkip(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		fi, err := d.Info()
		if err != nil || !(fi.Mode().IsRegular() || fi.IsDir()) {
			return nil
		}
		h, _ := tar.FileInfoHeader(fi, "")
		h.Name = filepath.ToSlash(rel)
		h.Uname, h.Gname, h.Uid, h.Gid = "", "", 0, 0
		if fi.IsDir() {
			h.Name += "/"
			return tw.WriteHeader(h)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil // файл мог исчезнуть — пропускаем
		}
		h.Size = int64(len(b))
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		n++
		_, err = tw.Write(b)
		return err
	})
	if err == nil {
		err = tw.Close()
	}
	if err == nil {
		err = gz.Close()
	}
	return buf.Bytes(), n, err
}

func hbKey(pass string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, pass, salt, 600000, 32)
}

func hbEncrypt(pass string, data []byte) ([]byte, error) {
	if len(pass) < 8 {
		return nil, errors.New("пароль копии — не короче 8 символов")
	}
	salt, nonce := make([]byte, 16), make([]byte, 12)
	rand.Read(salt)
	rand.Read(nonce)
	key, err := hbKey(pass, salt)
	if err != nil {
		return nil, err
	}
	blk, _ := aes.NewCipher(key)
	g, _ := cipher.NewGCM(blk)
	out := append([]byte(hbMagic), salt...)
	out = append(out, nonce...)
	return g.Seal(out, nonce, data, []byte(hbMagic)), nil
}

func hbDecrypt(pass string, blob []byte) ([]byte, error) {
	if !bytes.HasPrefix(blob, []byte(hbMagic)) || len(blob) < len(hbMagic)+28+16 {
		return nil, errors.New("это не резервная копия servstat (.ssb)")
	}
	p := blob[len(hbMagic):]
	key, err := hbKey(pass, p[:16])
	if err != nil {
		return nil, err
	}
	blk, _ := aes.NewCipher(key)
	g, _ := cipher.NewGCM(blk)
	data, err := g.Open(nil, p[16:28], p[28:], []byte(hbMagic))
	if err != nil {
		return nil, errors.New("неверный пароль или файл повреждён")
	}
	return data, nil
}

type hbEntry struct {
	name string
	mode fs.FileMode
	dir  bool
	data []byte
}

// hbOpen — расшифровать и разобрать копию целиком в памяти (до записи на диск всё проверено)
func hbOpen(pass string, blob []byte) ([]hbEntry, error) {
	data, err := hbDecrypt(pass, blob)
	if err != nil {
		return nil, err
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("копия повреждена: " + err.Error())
	}
	tr := tar.NewReader(gz)
	var out []hbEntry
	hasServers := false
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errors.New("копия повреждена: " + err.Error())
		}
		name := strings.TrimSuffix(h.Name, "/")
		if !filepath.IsLocal(name) || hbSkip(name) {
			continue
		}
		e := hbEntry{name: filepath.FromSlash(name), mode: fs.FileMode(h.Mode).Perm() | 0o600, dir: h.Typeflag == tar.TypeDir}
		if h.Typeflag == tar.TypeReg {
			if e.data, err = io.ReadAll(io.LimitReader(tr, 1<<30)); err != nil {
				return nil, err
			}
		} else if !e.dir {
			continue
		}
		if name == "servers.json" {
			hasServers = true
		}
		out = append(out, e)
	}
	if !hasServers {
		return nil, errors.New("в копии нет servers.json — это не копия хаба")
	}
	return out, nil
}

// hbRestore — нынешние данные уходят в before-restore-<время>, копия раскладывается на их место
func hbRestore(dir string, es []hbEntry) (string, error) {
	old := filepath.Join(dir, "before-restore-"+time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(old, 0o700); err != nil {
		return "", err
	}
	items, _ := os.ReadDir(dir)
	for _, it := range items {
		n := it.Name()
		if n == "logs" || n == "tunnels.pid" || n == "hubbackup.json" || strings.HasPrefix(n, "before-restore-") {
			continue
		}
		if err := os.Rename(filepath.Join(dir, n), filepath.Join(old, n)); err != nil {
			return old, err
		}
	}
	for _, e := range es {
		p := filepath.Join(dir, e.name)
		if e.dir {
			os.MkdirAll(p, 0o700)
			continue
		}
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, e.data, e.mode); err != nil {
			return old, err
		}
	}
	return old, nil
}

// ---------- отправка на сервер ----------

func (m *Manager) hbUpload(s Server, name string, blob []byte) error {
	req, _ := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d/api/hubbackup?name=%s", s.LocalPort, name), bytes.NewReader(blob))
	req.Header.Set("X-Agent", "1")
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		var e struct{ Error string }
		json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return errors.New(e.Error)
	}
	return nil
}

func (m *Manager) hbFetch(s Server, path string) (*http.Response, error) {
	req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d%s", s.LocalPort, path), nil)
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("сервер ответил %s", resp.Status)
	}
	return resp, nil
}

// HubBackupNow — сделать копию и отправить; результат — в настройках и в событиях сервера
func (m *Manager) HubBackupNow() error {
	hb.Lock()
	if hb.running {
		hb.Unlock()
		return errors.New("копия уже делается")
	}
	cfg := hb.cfg
	hb.running = true
	hb.Unlock()
	defer func() { hb.Lock(); hb.running = false; hb.Unlock() }()
	err := func() (err error) {
		if cfg.Server == "" || cfg.Pass == "" {
			return errors.New("не выбран сервер или не задан пароль")
		}
		s, _, why := m.onlineNode(cfg.Server, "hubbackup")
		if why != "" {
			return errors.New(s.Name + ": " + why)
		}
		m.metrics.saveAll()
		data, n, err := hbArchive(hb.dir)
		if err != nil {
			return err
		}
		blob, err := hbEncrypt(cfg.Pass, data)
		if err != nil {
			return err
		}
		name := "servstat-" + time.Now().Format("20060102-150405") + ".ssb"
		if err := m.hbUpload(s, name, blob); err != nil {
			return err
		}
		hb.Lock()
		hb.cfg.LastSize, hb.cfg.LastName = int64(len(blob)), name
		hb.Unlock()
		m.event(s.ID, "agent", "info", fmt.Sprintf("получил резервную копию хаба: %s, %d файлов, %s", name, n, fBytes(uint64(len(blob)))))
		return nil
	}()
	hb.Lock()
	hb.cfg.Last = time.Now().UnixMilli()
	hb.cfg.LastErr = ""
	if err != nil {
		hb.cfg.LastErr = err.Error()
		log.Printf("резервная копия хаба: %v", err)
	}
	hbSave()
	hb.Unlock()
	return err
}

// hbLoop — раз в минуту: пора ли делать копию (раз в сутки в заданное время; пропущенную — при запуске)
func (m *Manager) hbLoop() {
	time.Sleep(2 * time.Minute)
	for {
		hb.Lock()
		cfg, busy := hb.cfg, hb.running
		hb.Unlock()
		now := time.Now()
		if cfg.On && !busy {
			at, err := time.ParseInLocation("15:04", cfg.Time, now.Location())
			if err == nil {
				due := time.Date(now.Year(), now.Month(), now.Day(), at.Hour(), at.Minute(), 0, 0, now.Location())
				if now.Before(due) {
					due = due.AddDate(0, 0, -1)
				}
				done := cfg.Last >= due.UnixMilli() && cfg.LastErr == ""
				wait := cfg.LastErr != "" && now.Sub(time.UnixMilli(cfg.Last)) < time.Hour // не удалось — повтор через час
				if !done && !wait {
					m.HubBackupNow()
				}
			}
		}
		time.Sleep(time.Minute)
	}
}

// ---------- API ----------

func (a *API) hubBackupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/hubbackup", func(w http.ResponseWriter, r *http.Request) {
		hb.Lock()
		c := hb.cfg
		running := hb.running
		hb.Unlock()
		hasPass := c.Pass != ""
		c.Pass = ""
		out := map[string]any{"cfg": c, "hasPass": hasPass, "running": running, "dir": hb.dir}
		if sid := r.URL.Query().Get("server"); sid != "" || c.Server != "" {
			if sid == "" {
				sid = c.Server
			}
			if s, _, why := a.m.onlineNode(sid, "hubbackup"); why == "" {
				if resp, err := a.m.hbFetch(s, "/api/hubbackup"); err == nil {
					var x any
					json.NewDecoder(resp.Body).Decode(&x)
					resp.Body.Close()
					out["remote"] = x
				} else {
					out["remoteErr"] = err.Error()
				}
			} else {
				out["remoteErr"] = why
			}
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("POST /api/hubbackup", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			On     bool    `json:"on"`
			Server string  `json:"server"`
			Time   string  `json:"time"`
			Pass   *string `json:"pass"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			writeErr(w, 400, "bad json")
			return
		}
		if _, err := time.Parse("15:04", in.Time); err != nil {
			writeErr(w, 400, "время — в виде ЧЧ:ММ")
			return
		}
		hb.Lock()
		defer hb.Unlock()
		if in.Pass != nil && *in.Pass != "" {
			if len(*in.Pass) < 8 {
				writeErr(w, 400, "пароль копии — не короче 8 символов")
				return
			}
			hb.cfg.Pass = *in.Pass
		}
		if in.On && (in.Server == "" || hb.cfg.Pass == "") {
			writeErr(w, 400, "выберите сервер и задайте пароль")
			return
		}
		hb.cfg.On, hb.cfg.Server, hb.cfg.Time = in.On, in.Server, in.Time
		hbSave()
		writeJSON(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/hubbackup/now", func(w http.ResponseWriter, r *http.Request) {
		if err := a.m.HubBackupNow(); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		hb.Lock()
		c := hb.cfg
		hb.Unlock()
		writeJSON(w, map[string]any{"name": c.LastName, "size": c.LastSize})
	})
	// скачать копию с сервера (как есть, зашифрованной)
	mux.HandleFunc("GET /api/hubbackup/file", func(w http.ResponseWriter, r *http.Request) {
		s, _, why := a.m.onlineNode(r.URL.Query().Get("server"), "hubbackup")
		if why != "" {
			writeErr(w, 400, why)
			return
		}
		resp, err := a.m.hbFetch(s, "/api/hubbackup/file?name="+r.URL.Query().Get("name"))
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", resp.Header.Get("Content-Disposition"))
		io.Copy(w, resp.Body)
	})
	// восстановить: файл в теле запроса или копия с сервера; пароль — в заголовке
	mux.HandleFunc("POST /api/hubbackup/restore", func(w http.ResponseWriter, r *http.Request) {
		pass, _ := url.QueryUnescape(r.Header.Get("X-Backup-Pass")) // кириллица в заголовке — закодирована
		var blob []byte
		var err error
		if sid, name := r.URL.Query().Get("server"), r.URL.Query().Get("name"); sid != "" {
			s, _, why := a.m.onlineNode(sid, "hubbackup")
			if why != "" {
				writeErr(w, 400, why)
				return
			}
			var resp *http.Response
			if resp, err = a.m.hbFetch(s, "/api/hubbackup/file?name="+name); err == nil {
				blob, err = io.ReadAll(io.LimitReader(resp.Body, 600<<20))
				resp.Body.Close()
			}
		} else {
			blob, err = io.ReadAll(io.LimitReader(r.Body, 600<<20))
		}
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		es, err := hbOpen(pass, blob)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		files := 0
		for _, e := range es {
			if !e.dir {
				files++
			}
		}
		writeJSON(w, map[string]any{"ok": true, "files": files})
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		// туннели закрыть без сохранения памяти хаба на диск (иначе перезапишет восстановленное), разложить и перезапуститься
		go func() {
			time.Sleep(300 * time.Millisecond)
			a.m.killAll()
			old, err := hbRestore(hb.dir, es)
			if err != nil {
				log.Printf("восстановление: %v (прежние данные — в %s)", err, old)
			} else {
				log.Printf("восстановлено из копии: %d файлов; прежние данные — в %s; перезапуск", files, old)
			}
			os.Exit(75) // трей и systemd (Restart=on-failure) поднимут хаб заново
		}()
	})
}

// killAll — закрыть туннели, ничего не сохраняя
func (m *Manager) killAll() {
	m.mu.Lock()
	nodes := make([]*Node, 0, len(m.nodes))
	for _, n := range m.nodes {
		nodes = append(nodes, n)
	}
	m.mu.Unlock()
	for _, n := range nodes {
		n.killTunnel()
	}
	os.Remove(m.pidFile)
}

// restoreMain — `srvhub -restore файл.ssb`: пароль из SERVSTAT_BACKUP_PASS или с клавиатуры
func restoreMain(dir, file string) {
	blob, err := os.ReadFile(file)
	if err != nil {
		log.Fatal(err)
	}
	pass := os.Getenv("SERVSTAT_BACKUP_PASS")
	if pass == "" {
		fmt.Fprint(os.Stderr, "пароль копии: ")
		var line string
		fmt.Scanln(&line)
		pass = line
	}
	es, err := hbOpen(pass, blob)
	if err != nil {
		log.Fatal(err)
	}
	old, err := hbRestore(dir, es)
	if err != nil {
		log.Fatalf("%v (прежние данные — в %s)", err, old)
	}
	fmt.Printf("восстановлено в %s; прежние данные — в %s\nостановите хаб перед восстановлением, если он был запущен, и запустите снова\n", dir, old)
}

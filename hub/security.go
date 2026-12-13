package main

// Безопасность парка: ядра (кому нужна перезагрузка), обновления безопасности с CVE по всем серверам,
// SSH-ключи — где какой стоит, когда им входили, какие неизвестны; удаление ключа с сервера.

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type secKernel struct {
	Running    string   `json:"running"`
	Newest     string   `json:"newest"`
	Installed  []string `json:"installed"`
	Reboot     bool     `json:"reboot"`
	RebootPkgs []string `json:"rebootPkgs,omitempty"`
	Since      int64    `json:"since,omitempty"`
	CVEs       []string `json:"cves,omitempty"`
}

type secUpdate struct {
	Pkg  string   `json:"pkg"`
	Src  string   `json:"src,omitempty"`
	Cur  string   `json:"cur"`
	New  string   `json:"new"`
	CVEs []string `json:"cves,omitempty"`
}

type secKey struct {
	User     string `json:"user"`
	FP       string `json:"fp"`
	Comment  string `json:"comment"`
	File     string `json:"file"`
	MTime    int64  `json:"mtime"`
	LastUsed int64  `json:"lastUsed,omitempty"`
	LastFrom string `json:"lastFrom,omitempty"`
	Uses     int    `json:"uses,omitempty"`
}

type secReport struct {
	T          int64       `json:"t"`
	Kernel     secKernel   `json:"kernel"`
	PkgMgr     string      `json:"pkgMgr"`
	Updates    []secUpdate `json:"updates"`
	CVEPending bool        `json:"cvePending,omitempty"`
	Keys       []secKey    `json:"keys"`
	LogDays    int         `json:"logDays"`
}

type fleetSec struct {
	ID     string     `json:"id"`
	Name   string     `json:"name"`
	Report *secReport `json:"report,omitempty"`
	Err    string     `json:"err,omitempty"`
}

// известные ключи: отпечаток → имя, которое дал пользователь
var knownKeys = struct {
	sync.Mutex
	path string
	m    map[string]string
}{m: map[string]string{}}

func knownInit(dir string) {
	knownKeys.path = filepath.Join(dir, "known-keys.json")
	if b, err := os.ReadFile(knownKeys.path); err == nil {
		json.Unmarshal(b, &knownKeys.m)
	}
}

// pubFP — отпечаток SHA256 строки публичного ключа
func pubFP(line string) string {
	f := strings.Fields(line)
	for i := 0; i+1 < len(f); i++ {
		if strings.HasPrefix(f[i], "ssh-") || strings.HasPrefix(f[i], "ecdsa-") || strings.HasPrefix(f[i], "sk-") {
			blob, err := base64.StdEncoding.DecodeString(f[i+1])
			if err != nil {
				return ""
			}
			h := sha256.Sum256(blob)
			return "SHA256:" + base64.RawStdEncoding.EncodeToString(h[:])
		}
	}
	return ""
}

// hubKeys — ключи этого компьютера: ~/.ssh/*.pub и ключи серверов, которые хранит хаб
func (m *Manager) hubKeys() map[string]string {
	res := map[string]string{}
	if home, err := os.UserHomeDir(); err == nil {
		fs, _ := filepath.Glob(filepath.Join(home, ".ssh", "*.pub"))
		for _, f := range fs {
			if b, err := os.ReadFile(f); err == nil {
				if fp := pubFP(string(b)); fp != "" {
					res[fp] = "~/.ssh/" + filepath.Base(f)
				}
			}
		}
	}
	for _, s := range m.store.List() {
		if hasKey(s.ID) {
			if fp := pubFP(pubFromPriv(s.ID)); fp != "" {
				res[fp] = "ключ хаба для " + s.Name
			}
		}
	}
	return res
}

var secCache = struct {
	sync.Mutex
	t   time.Time
	out []fleetSec
}{}

func (m *Manager) FleetSecurity(fresh bool) []fleetSec {
	secCache.Lock()
	if !fresh && time.Since(secCache.t) < 2*time.Minute && secCache.out != nil {
		out := secCache.out
		secCache.Unlock()
		return out
	}
	secCache.Unlock()
	list := m.store.List()
	out := make([]fleetSec, len(list))
	var wg sync.WaitGroup
	for i, s := range list {
		out[i] = fleetSec{ID: s.ID, Name: s.Name}
		if s.Disabled {
			out[i].Err = "отключён"
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			srv, _, why := m.onlineNode(out[i].ID, "security")
			if why != "" {
				out[i].Err = why
				return
			}
			u := fmt.Sprintf("http://127.0.0.1:%d/api/security", srv.LocalPort)
			if fresh {
				u += "?fresh=1"
			}
			resp, err := (&http.Client{Timeout: 120 * time.Second}).Get(u)
			if err != nil {
				out[i].Err = err.Error()
				return
			}
			defer resp.Body.Close()
			var r secReport
			if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
				out[i].Err = err.Error()
				return
			}
			out[i].Report = &r
		}(i)
	}
	wg.Wait()
	for _, x := range out { // с недоступными серверами не кэшируем — сразу после запуска хаба туннели ещё поднимаются
		if x.Err != "" && x.Err != "отключён" {
			return out
		}
	}
	secCache.Lock()
	secCache.t, secCache.out = time.Now(), out
	secCache.Unlock()
	return out
}

func (a *API) securityRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/security", func(w http.ResponseWriter, r *http.Request) {
		servers := a.m.FleetSecurity(r.URL.Query().Get("fresh") == "1")
		knownKeys.Lock()
		known := map[string]string{}
		for k, v := range knownKeys.m {
			known[k] = v
		}
		knownKeys.Unlock()
		writeJSON(w, map[string]any{"servers": servers, "known": known, "hub": a.m.hubKeys()})
	})
	mux.HandleFunc("POST /api/security/known", func(w http.ResponseWriter, r *http.Request) {
		var q struct{ FP, Name string }
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil || !strings.HasPrefix(q.FP, "SHA256:") {
			writeErr(w, 400, "нужен отпечаток ключа")
			return
		}
		knownKeys.Lock()
		if q.Name = strings.TrimSpace(q.Name); q.Name == "" {
			delete(knownKeys.m, q.FP)
		} else {
			knownKeys.m[q.FP] = q.Name
		}
		b, _ := json.MarshalIndent(knownKeys.m, "", " ")
		knownKeys.Unlock()
		if err := os.WriteFile(knownKeys.path, b, 0o600); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/servers/{id}/keyremove", func(w http.ResponseWriter, r *http.Request) {
		srv, _, why := a.m.onlineNode(r.PathValue("id"), "security")
		if why != "" {
			writeErr(w, 409, why)
			return
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		var q struct {
			User, FP string
			Force    bool
		}
		json.Unmarshal(body, &q)
		if a.m.hubKeys()[q.FP] != "" && !q.Force {
			writeErr(w, 409, "это ключ этого компьютера — через него хаб подключается к серверам; удалить всё равно?")
			return
		}
		resp, err := (&http.Client{Timeout: 60 * time.Second}).Post(fmt.Sprintf("http://127.0.0.1:%d/api/security/key/remove", srv.LocalPort), "application/json", bytes.NewReader(body))
		if err != nil {
			writeErr(w, 502, err.Error())
			return
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		if resp.StatusCode == 200 {
			a.m.event(srv.ID, "change", "warn", fmt.Sprintf("удалён SSH-ключ пользователя %s: %s", q.User, q.FP))
			secCache.Lock()
			secCache.out = nil
			secCache.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		w.Write(out)
	})
}

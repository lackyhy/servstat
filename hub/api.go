package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type API struct{ m *Manager }

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func readJSON(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(v)
}

func (a *API) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fleet", a.fleet)
	mux.HandleFunc("POST /api/servers", a.add)
	mux.HandleFunc("PATCH /api/servers/{id}", a.edit)
	mux.HandleFunc("DELETE /api/servers/{id}", a.remove)
	mux.HandleFunc("POST /api/servers/{id}/install", a.install)
	mux.HandleFunc("POST /api/servers/{id}/uninstall", a.uninstall)
	mux.HandleFunc("POST /api/servers/{id}/reconnect", a.reconnect)
	mux.HandleFunc("POST /api/update-all", a.updateAll)
	mux.HandleFunc("GET /api/jobs/{id}", a.job)
	mux.HandleFunc("GET /api/sshhosts", a.sshHosts)
	mux.HandleFunc("GET /api/servers/{id}/share", a.share)
	mux.HandleFunc("POST /api/shutdown", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"ok": true})
		go func() {
			time.Sleep(150 * time.Millisecond)
			a.m.StopAll()
			os.Exit(0)
		}()
	})
	mux.HandleFunc("/s/{id}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/s/"+r.PathValue("id")+"/", http.StatusFound)
	})
	mux.HandleFunc("/s/{id}/", a.proxy)
}

func (a *API) fleet(w http.ResponseWriter, r *http.Request) {
	list := a.m.Fleet()
	if list == nil {
		list = []Status{}
	}
	writeJSON(w, map[string]any{"servers": list, "agentVersion": agentVersion(), "hubVersion": hubVersion, "jobs": a.m.jobs.Active()})
}

type serverReq struct {
	Name      *string  `json:"name"`
	Host      *string  `json:"host"`
	Port      *int     `json:"port"`
	AgentPort *int     `json:"agentPort"`
	Tags      []string `json:"tags"`
	Disabled  *bool    `json:"disabled"`
	Install   bool     `json:"install"`
}

func (q *serverReq) apply(s *Server) {
	if q.Name != nil {
		s.Name = *q.Name
	}
	if q.Host != nil {
		s.Host = *q.Host
	}
	if q.Port != nil {
		s.Port = *q.Port
	}
	if q.AgentPort != nil {
		s.AgentPort = *q.AgentPort
	}
	if q.Tags != nil {
		s.Tags = q.Tags
	}
	if q.Disabled != nil {
		s.Disabled = *q.Disabled
	}
}

func (a *API) add(w http.ResponseWriter, r *http.Request) {
	var q serverReq
	if err := readJSON(r, &q); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var s Server
	q.apply(&s)
	s, err := a.m.store.Add(s)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	res := map[string]any{"server": s}
	if q.Install {
		res["job"] = a.m.RunInstall(s).ID
	} else {
		a.m.spawn(s.ID)
	}
	writeJSON(w, res)
}

func (a *API) edit(w http.ResponseWriter, r *http.Request) {
	var q serverReq
	if err := readJSON(r, &q); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	old, ok := a.m.store.Get(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "сервер не найден")
		return
	}
	s, err := a.m.store.Update(old.ID, func(s *Server) error { q.apply(s); return nil })
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if n := a.m.node(s.ID); n != nil && (s.Host != old.Host || s.Port != old.Port || s.AgentPort != old.AgentPort || s.Disabled != old.Disabled) {
		n.Reconnect()
	}
	writeJSON(w, s)
}

func (a *API) remove(w http.ResponseWriter, r *http.Request) {
	s, ok := a.m.store.Get(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "сервер не найден")
		return
	}
	if r.URL.Query().Get("uninstall") == "1" {
		writeJSON(w, map[string]any{"job": a.m.RunUninstall(s, true).ID})
		return
	}
	a.m.store.Remove(s.ID)
	a.m.drop(s.ID)
	writeJSON(w, map[string]any{"ok": true})
}

func (a *API) install(w http.ResponseWriter, r *http.Request) {
	s, ok := a.m.store.Get(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "сервер не найден")
		return
	}
	writeJSON(w, map[string]any{"job": a.m.RunInstall(s).ID})
}

func (a *API) uninstall(w http.ResponseWriter, r *http.Request) {
	s, ok := a.m.store.Get(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "сервер не найден")
		return
	}
	writeJSON(w, map[string]any{"job": a.m.RunUninstall(s, false).ID})
}

func (a *API) reconnect(w http.ResponseWriter, r *http.Request) {
	n := a.m.node(r.PathValue("id"))
	if n == nil {
		writeErr(w, 404, "сервер не найден")
		return
	}
	n.Reconnect()
	writeJSON(w, map[string]any{"ok": true})
}

func (a *API) updateAll(w http.ResponseWriter, r *http.Request) {
	var jobs []string
	for _, st := range a.m.Fleet() {
		if st.Outdated && st.State == "online" {
			jobs = append(jobs, a.m.RunInstall(st.Server).ID)
		}
	}
	writeJSON(w, map[string]any{"jobs": jobs})
}

func (a *API) job(w http.ResponseWriter, r *http.Request) {
	j := a.m.jobs.Get(r.PathValue("id"))
	if j == nil {
		writeErr(w, 404, "задание не найдено")
		return
	}
	writeJSON(w, j.Snapshot())
}

// sshHosts — алиасы из ~/.ssh/config для автодополнения.
func (a *API) sshHosts(w http.ResponseWriter, r *http.Request) {
	home, _ := os.UserHomeDir()
	seen := map[string]bool{}
	var hosts []string
	var walk func(path string, depth int)
	walk = func(path string, depth int) {
		f, err := os.Open(path)
		if err != nil || depth > 3 {
			return
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fs := strings.Fields(sc.Text())
			if len(fs) < 2 {
				continue
			}
			switch strings.ToLower(fs[0]) {
			case "host":
				for _, h := range fs[1:] {
					if !strings.ContainsAny(h, "*?!") && !seen[h] {
						seen[h] = true
						hosts = append(hosts, h)
					}
				}
			case "include":
				for _, p := range fs[1:] {
					if strings.HasPrefix(p, "~/") {
						p = filepath.Join(home, p[2:])
					} else if !filepath.IsAbs(p) {
						p = filepath.Join(home, ".ssh", p)
					}
					matches, _ := filepath.Glob(p)
					for _, m := range matches {
						walk(m, depth+1)
					}
				}
			}
		}
	}
	walk(filepath.Join(home, ".ssh", "config"), 0)
	sort.Strings(hosts)
	if hosts == nil {
		hosts = []string{}
	}
	writeJSON(w, hosts)
}

// proxy отдаёт полную панель агента: /s/{id}/... → 127.0.0.1:<localPort>/...
func (a *API) proxy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s, ok := a.m.store.Get(id)
	if !ok {
		http.Error(w, "сервер не найден", 404)
		return
	}
	target, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", s.LocalPort))
	prefix := "/s/" + id
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, prefix)
			pr.Out.URL.RawPath = ""
			pr.Out.Host = "127.0.0.1"
		},
		ModifyResponse: func(resp *http.Response) error {
			resp.Header.Del("X-Frame-Options")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if strings.HasPrefix(strings.TrimPrefix(r.URL.Path, prefix), "/api/") {
				writeErr(w, 502, "нет связи с агентом: "+err.Error())
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(502)
			fmt.Fprintf(w, `<body style="background:#0c0f13;color:#d5dce4;font:14px system-ui;padding:40px"><h3>Нет связи с агентом «%s»</h3><p style="color:#7f8b99">%s</p><p style="color:#7f8b99">Вернитесь на дашборд хаба: там видно состояние туннеля и можно установить агента.</p><script>setTimeout(()=>location.reload(),5000)</script></body>`,
				htmlEsc(s.Name), htmlEsc(err.Error()))
		},
	}
	rp.ServeHTTP(w, r)
}

func htmlEsc(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// shareConfig — то, чем можно поделиться: без ключей, паролей и локальных портов.
type shareConfig struct {
	V         int      `json:"v"`
	Name      string   `json:"name"`
	Host      string   `json:"host"`
	Port      int      `json:"port,omitempty"`
	AgentPort int      `json:"agentPort,omitempty"`
	Tags      []string `json:"tags,omitempty"`
}

func shareCode(s Server) string {
	c := shareConfig{V: 1, Name: s.Name, Host: s.Host, Port: s.Port, Tags: s.Tags}
	if s.AgentPort != 9300 {
		c.AgentPort = s.AgentPort
	}
	b, _ := json.Marshal(c)
	return "servstat:" + base64.RawURLEncoding.EncodeToString(b)
}

func (a *API) share(w http.ResponseWriter, r *http.Request) {
	s, ok := a.m.store.Get(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "сервер не найден")
		return
	}
	code := shareCode(s)
	writeJSON(w, map[string]string{
		"code": code,
		"link": "http://localhost:9400/#/import/" + strings.TrimPrefix(code, "servstat:"),
		"name": s.Name,
	})
}

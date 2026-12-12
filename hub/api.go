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
	"runtime"
	"sort"
	"strconv"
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
	mux.HandleFunc("GET /api/servers/{id}/log", a.connLog)
	mux.HandleFunc("GET /api/servers/{id}/log.txt", a.connLogFile)
	mux.HandleFunc("POST /api/servers/{id}/diag", a.diag)
	mux.HandleFunc("POST /api/servers/{id}/log/clear", a.clearLog)
	mux.HandleFunc("GET /api/servers/{id}/ping", func(w http.ResponseWriter, r *http.Request) {
		n := a.m.node(r.PathValue("id"))
		if n == nil {
			writeErr(w, 404, "сервер не найден")
			return
		}
		n.mu.Lock()
		pts := append([]PingPt{}, n.pings...)
		sum, ip := n.pingSum(), n.pingIP
		n.mu.Unlock()
		writeJSON(w, map[string]any{"points": pts, "sum": sum, "ip": ip, "every": int(pingEvery.Seconds())})
	})
	mux.HandleFunc("GET /api/servers/{id}/backups", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		n := a.m.node(id)
		if n == nil {
			writeErr(w, 404, "сервер не найден")
			return
		}
		backupMu.Lock()
		ix := a.m.loadBIndex(id)
		backupMu.Unlock()
		n.mu.Lock()
		busy := n.backupBusy
		n.mu.Unlock()
		writeJSON(w, map[string]any{"index": ix, "busy": busy, "dir": a.m.backupDir(id), "every": getHubSettings().BackupHours})
	})
	mux.HandleFunc("POST /api/servers/{id}/backups", func(w http.ResponseWriter, r *http.Request) {
		n := a.m.node(r.PathValue("id"))
		if n == nil {
			writeErr(w, 404, "сервер не найден")
			return
		}
		v, err := n.RunBackup("вручную")
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, v)
	})
	mux.HandleFunc("GET /api/servers/{id}/backups/{ver}/files", func(w http.ResponseWriter, r *http.Request) {
		if !validVer(r.PathValue("ver")) {
			writeErr(w, 400, "неверная версия")
			return
		}
		mf, err := a.m.manifest(r.PathValue("id"), r.PathValue("ver"))
		if err != nil {
			writeErr(w, 404, "версии нет")
			return
		}
		writeJSON(w, mf)
	})
	mux.HandleFunc("GET /api/servers/{id}/backups/{ver}/file", func(w http.ResponseWriter, r *http.Request) {
		b, err := a.m.BackupFile(r.PathValue("id"), r.PathValue("ver"), r.URL.Query().Get("path"))
		if err != nil {
			writeErr(w, 404, err.Error())
			return
		}
		if r.URL.Query().Get("dl") == "1" {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(filepath.Base(r.URL.Query().Get("path")))))
			w.Write(b)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(b)
	})
	mux.HandleFunc("GET /api/servers/{id}/backups/{ver}/archive", func(w http.ResponseWriter, r *http.Request) {
		id, ver := r.PathValue("id"), r.PathValue("ver")
		s, ok := a.m.store.Get(id)
		if !ok || !validVer(ver) {
			writeErr(w, 404, "нет такой версии")
			return
		}
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape("servstat-"+s.Name+"-"+ver+".tar.gz")))
		http.ServeFile(w, r, filepath.Join(a.m.backupDir(id), ver+".tar.gz"))
	})
	mux.HandleFunc("POST /api/update-all", a.updateAll)
	mux.HandleFunc("GET /api/jobs/{id}", a.job)
	mux.HandleFunc("GET /api/sshhosts", a.sshHosts)
	mux.HandleFunc("GET /api/servers/{id}/share", a.share)
	mux.HandleFunc("GET /api/export", a.exportAll)
	mux.HandleFunc("POST /api/fleet/exec", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			IDs     []string `json:"ids"`
			Cmd     string   `json:"cmd"`
			Timeout int      `json:"timeout"`
		}
		if err := readJSON(r, &q); err != nil || strings.TrimSpace(q.Cmd) == "" || len(q.IDs) == 0 {
			writeErr(w, 400, "нужны серверы и команда")
			return
		}
		writeJSON(w, map[string]any{"runs": a.m.FleetExec(q.IDs, q.Cmd, q.Timeout)})
	})
	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) {
		dir := filepath.Dir(a.m.pidFile)
		writeJSON(w, map[string]any{"settings": getHubSettings(), "info": map[string]any{
			"hubVersion": hubVersion, "agentVersion": agentVersion(), "ui": ui.hash, "dataDir": dir,
			"servers": filepath.Join(dir, "servers.json"), "os": runtime.GOOS + "/" + runtime.GOARCH, "viaLAN": fromLAN(r)}})
	})
	mux.HandleFunc("PUT /api/settings", func(w http.ResponseWriter, r *http.Request) {
		var s HubSettings
		if err := readJSON(r, &s); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		if err := saveHubSettings(s); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /api/notify", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"settings": a.m.notify.Settings(), "log": a.m.notify.Log()})
	})
	mux.HandleFunc("PUT /api/notify", func(w http.ResponseWriter, r *http.Request) {
		var s NotifySettings
		if err := readJSON(r, &s); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		if err := a.m.notify.Save(s); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/notify/test", func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Token, ChatID string }
		readJSON(r, &q)
		if err := a.m.notify.Test(q.Token, q.ChatID); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/notify/chats", func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Token string }
		readJSON(r, &q)
		c, err := a.m.notify.FindChats(q.Token)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, map[string]any{"chats": c})
	})
	mux.HandleFunc("GET /api/metrics", a.metricsSeries)
	mux.HandleFunc("GET /api/mesh", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, a.m.meshJSON()) })
	mux.HandleFunc("POST /api/mesh/run", func(w http.ResponseWriter, r *http.Request) {
		a.m.MeshRound()
		writeJSON(w, a.m.meshJSON())
	})
	mux.HandleFunc("GET /api/audit", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"servers": a.m.FleetAudit(r.URL.Query().Get("fresh") == "1")})
	})
	mux.HandleFunc("POST /api/servers/{id}/changes", func(w http.ResponseWriter, r *http.Request) {
		ch, err := a.m.CheckChanges(r.PathValue("id"))
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, map[string]any{"count": len(ch)})
	})
	mux.HandleFunc("GET /api/notify/digest", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"text": a.m.notify.digestText(time.Now())})
	})
	// сводка в Telegram — прислать сейчас (проверить, как выглядит)
	mux.HandleFunc("POST /api/notify/digest", func(w http.ResponseWriter, r *http.Request) {
		s := a.m.notify.rawSettings()
		if s.Token == "" || s.ChatID == "" {
			writeErr(w, 400, "сначала настройте бота и чат")
			return
		}
		a.m.notify.tgSend(a.m.notify.digestText(time.Now()), nil, 0)
		writeJSON(w, map[string]any{"ok": true})
	})
	// доступность по дням
	mux.HandleFunc("GET /api/uptime", func(w http.ResponseWriter, r *http.Request) {
		d, _ := strconv.Atoi(r.URL.Query().Get("days"))
		writeJSON(w, map[string]any{"servers": a.m.Uptime(d, time.Now())})
	})
	// скорость между серверами
	mux.HandleFunc("GET /api/speed", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, speeds.View(a.m)) })
	mux.HandleFunc("POST /api/speed/run", func(w http.ResponseWriter, r *http.Request) {
		go a.m.SpeedRound()
		time.Sleep(300 * time.Millisecond)
		writeJSON(w, speeds.View(a.m))
	})
	// инциденты: открытые и решённые за неделю; принять / заглушить / снять заглушку
	mux.HandleFunc("GET /api/incidents", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, a.m.notify.Incidents())
	})
	mux.HandleFunc("POST /api/incidents/{id}/{act}", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Minutes int `json:"minutes"`
		}
		readJSON(r, &q)
		inc, err := a.m.notify.incAction(r.PathValue("id"), r.PathValue("act"), q.Minutes)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		go a.m.notify.refreshMsg(inc.ID)
		writeJSON(w, map[string]any{"ok": true})
	})
	// хронология: ?id=<сервер> — один сервер, без id — общая лента
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		limit := 300
		if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 30000 {
			limit = v
		}
		if id := r.URL.Query().Get("id"); id != "" {
			if a.m.node(id) == nil {
				writeErr(w, 404, "сервер не найден")
				return
			}
			l := a.m.events.list(id, limit)
			for i, j := 0, len(l)-1; i < j; i, j = i+1, j-1 {
				l[i], l[j] = l[j], l[i]
			}
			writeJSON(w, map[string]any{"events": l})
			return
		}
		var ids []string
		for _, s := range a.m.store.List() {
			ids = append(ids, s.ID)
		}
		writeJSON(w, map[string]any{"events": a.m.events.all(ids, limit)})
	})
	mux.HandleFunc("GET /api/traffic/monthly", a.trafficMonthly)
	mux.HandleFunc("GET /api/search", func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if q == "" {
			writeErr(w, 400, "пустой запрос")
			return
		}
		writeJSON(w, map[string]any{"results": a.m.FleetSearch(q, r.URL.Query().Get("logs") == "1")})
	})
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
	writeJSON(w, map[string]any{"servers": list, "agentVersion": agentVersion(), "hubVersion": hubVersion, "ui": ui.hash, "jobs": a.m.jobs.Active()})
}

type serverReq struct {
	Name            *string  `json:"name"`
	Host            *string  `json:"host"`
	Port            *int     `json:"port"`
	AgentPort       *int     `json:"agentPort"`
	Tags            []string `json:"tags"`
	Disabled        *bool    `json:"disabled"`
	TrafficLimitGB  *float64 `json:"trafficLimitGb"`
	TrafficResetDay *int     `json:"trafficResetDay"`
	TrafficMode     *string  `json:"trafficMode"`
	Install         bool     `json:"install"`
	// доступ (secrets.go): nil — не менять, "" — удалить
	Password   *string `json:"password"`
	PrivateKey *string `json:"privateKey"`
	PublicKey  string  `json:"publicKey"` // поставить на сервер в authorized_keys
	GenKey     bool    `json:"genKey"`    // создать пару ключей и поставить публичный на сервер
}

// applyAuth — сохранить ключ/пароль и, если просили, поставить публичный ключ на сервер.
// Возвращает текст для пользователя (что сделано с ключом) и ошибку, если что-то не удалось.
func (q *serverReq) applyAuth(s Server) (string, error) {
	if err := saveSecrets(s.ID, q.PrivateKey, q.Password); err != nil {
		return "", err
	}
	pub := strings.TrimSpace(q.PublicKey)
	if q.GenKey {
		p, err := genKey(s.ID)
		if err != nil {
			return "", err
		}
		pub = p
	}
	if pub == "" {
		return "", nil
	}
	if err := installPubKey(s, pub); err != nil {
		return "", err
	}
	return "публичный ключ добавлен на сервер", nil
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
	if q.TrafficLimitGB != nil {
		s.TrafficLimitGB = *q.TrafficLimitGB
	}
	if q.TrafficResetDay != nil {
		s.TrafficResetDay = *q.TrafficResetDay
	}
	if q.TrafficMode != nil {
		s.TrafficMode = *q.TrafficMode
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
	if note, err := q.applyAuth(s); err != nil {
		res["authErr"] = err.Error()
	} else if note != "" {
		res["authNote"] = note
	}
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
	authChanged := q.Password != nil || q.PrivateKey != nil || q.GenKey
	note, aerr := q.applyAuth(s)
	if n := a.m.node(s.ID); n != nil && (authChanged || s.Host != old.Host || s.Port != old.Port || s.AgentPort != old.AgentPort || s.Disabled != old.Disabled) {
		n.Reconnect()
	}
	res := map[string]any{"server": s}
	if aerr != nil {
		res["authErr"] = aerr.Error()
	} else if note != "" {
		res["authNote"] = note
	}
	writeJSON(w, res)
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
	dropSecrets(s.ID)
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

// connLog — подробный лог подключения (новые записи после ?since=<мс>).
func (a *API) connLog(w http.ResponseWriter, r *http.Request) {
	n := a.m.node(r.PathValue("id"))
	if n == nil {
		writeErr(w, 404, "сервер не найден")
		return
	}
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	n.mu.Lock()
	diag := n.diag
	n.mu.Unlock()
	writeJSON(w, map[string]any{"entries": n.clog.list(since), "diag": diag, "file": n.clog.path})
}

// connLogFile — файл лога целиком (с предыдущей ротацией в начале).
func (a *API) connLogFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	n := a.m.node(id)
	if n == nil || n.clog.path == "" {
		writeErr(w, 404, "лога нет")
		return
	}
	name := id
	if s, ok := a.m.store.Get(id); ok {
		name = s.Name
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape("servstat-"+name+".log")))
	for _, p := range []string{n.clog.path + ".1", n.clog.path} {
		if f, err := os.Open(p); err == nil {
			io.Copy(w, f)
			f.Close()
		}
	}
}

func (a *API) diag(w http.ResponseWriter, r *http.Request) {
	n := a.m.node(r.PathValue("id"))
	if n == nil {
		writeErr(w, 404, "сервер не найден")
		return
	}
	writeJSON(w, map[string]any{"ok": true, "started": n.Diagnose("вручную")})
}

func (a *API) clearLog(w http.ResponseWriter, r *http.Request) {
	n := a.m.node(r.PathValue("id"))
	if n == nil {
		writeErr(w, 404, "сервер не найден")
		return
	}
	n.clog.clear()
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
	// лимит трафика тарифа — чтобы при переносе на другой компьютер он не терялся
	TrafficLimitGB  float64 `json:"trafficLimitGb,omitempty"`
	TrafficResetDay int     `json:"trafficResetDay,omitempty"`
	TrafficMode     string  `json:"trafficMode,omitempty"`
}

// decodeShareCode — обратное к shareCode (код servstat:… или ссылка …#/import/…).
func decodeShareCode(code string) (shareConfig, error) {
	var c shareConfig
	code = strings.TrimSpace(code)
	if i := strings.Index(code, "#/import/"); i >= 0 {
		code = code[i+len("#/import/"):]
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(code, "servstat:"))
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(b, &c)
	return c, err
}

func shareCode(s Server) string {
	c := shareConfig{V: 1, Name: s.Name, Host: s.Host, Port: s.Port, Tags: s.Tags,
		TrafficLimitGB: s.TrafficLimitGB, TrafficResetDay: s.TrafficResetDay, TrafficMode: s.TrafficMode}
	if c.TrafficMode == "sum" {
		c.TrafficMode = ""
	}
	if s.AgentPort != 9300 {
		c.AgentPort = s.AgentPort
	}
	b, _ := json.Marshal(c)
	return "servstat:" + base64.RawURLEncoding.EncodeToString(b)
}

// exportAll — все серверы кодами servstat:… (по одному в строке, с названием в комментарии).
// Тот же формат понимает «Импорт»: вставкой или загрузкой файла.
func (a *API) exportAll(w http.ResponseWriter, r *http.Request) {
	list := a.m.store.List()
	var b strings.Builder
	fmt.Fprintf(&b, "# servstat: %d серверов, экспорт %s\n# импорт: servstat → «Импорт» → вставить этот текст или загрузить файл\n", len(list), time.Now().Format("2006-01-02 15:04"))
	codes := make([]string, 0, len(list))
	for _, s := range list {
		c := shareCode(s)
		codes = append(codes, c)
		fmt.Fprintf(&b, "%s  # %s\n", c, strings.ReplaceAll(s.Name, "\n", " "))
	}
	if r.URL.Query().Get("dl") == "1" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="servstat-servers-`+time.Now().Format("20060102")+`.txt"`)
		w.Write([]byte(b.String()))
		return
	}
	writeJSON(w, map[string]any{"count": len(list), "codes": codes, "text": b.String()})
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

func urlQuery(s string) string { return url.QueryEscape(s) }

// metricsSeries — метрика по серверам за период: ?metric=cpu|mem|rx|tx|net|disk|load&range=24h&ids=a,b (или все)
// либо &from=&to= в мс (приближение отрезка).
func (a *API) metricsSeries(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	metric := q.Get("metric")
	if _, ok := metricIdx[metric]; !ok && metric != "net" {
		writeErr(w, 400, "неизвестная метрика")
		return
	}
	to := time.Now().UnixMilli()
	d, err := time.ParseDuration(q.Get("range"))
	if err != nil || d <= 0 || d > 400*24*time.Hour {
		d = 24 * time.Hour
	}
	from := to - d.Milliseconds()
	if f, err := strconv.ParseInt(q.Get("from"), 10, 64); err == nil && f > 0 {
		from = f
		if t, err := strconv.ParseInt(q.Get("to"), 10, 64); err == nil && t > f {
			to = t
		}
	}
	want := map[string]bool{}
	for _, id := range strings.Split(q.Get("ids"), ",") {
		if id != "" {
			want[id] = true
		}
	}
	out := []seriesOut{}
	for _, s := range a.m.store.List() {
		if len(want) > 0 && !want[s.ID] {
			continue
		}
		pts := a.m.metrics.Series(s.ID, metric, from, to, 600)
		if pts == nil {
			pts = [][2]float64{}
		}
		out = append(out, seriesOut{ID: s.ID, Name: s.Name, Points: pts})
	}
	writeJSON(w, map[string]any{"metric": metric, "from": from, "to": to, "series": out})
}

// trafficMonthly — трафик серверов по месяцам (по дням от агентов, хранится в хабе бессрочно).
func (a *API) trafficMonthly(w http.ResponseWriter, r *http.Request) {
	type row struct {
		ID     string               `json:"id"`
		Name   string               `json:"name"`
		Months map[string][2]uint64 `json:"months"`
	}
	out := []row{}
	months := map[string]bool{}
	for _, s := range a.m.store.List() {
		m := a.m.metrics.Monthly(s.ID)
		for k := range m {
			months[k] = true
		}
		out = append(out, row{ID: s.ID, Name: s.Name, Months: m})
	}
	writeJSON(w, map[string]any{"servers": out, "months": sortedKeys(months)})
}

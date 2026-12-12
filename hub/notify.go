package main

// Уведомления в Telegram: хаб раз в 30 с проверяет правила по всем серверам и пишет в чат,
// когда проблема держится дольше порога, повторяет, если не уходит, и сообщает, когда всё в норме.
// Настройки и токен бота — <данные>/notify.json (0600); состояние (известные IP для SSH и т.п.) — notify-state.json.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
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

type NRule struct {
	On      bool    `json:"on"`
	Value   float64 `json:"value,omitempty"`   // порог: %, дни, штук в час
	Minutes float64 `json:"minutes,omitempty"` // сколько должно держаться
}

type NotifySettings struct {
	Enabled     bool             `json:"enabled"`
	Token       string           `json:"token,omitempty"`
	ChatID      string           `json:"chatId,omitempty"`
	QuietFrom   string           `json:"quietFrom,omitempty"` // «23:00» — тихие часы (только важное)
	QuietTo     string           `json:"quietTo,omitempty"`
	RepeatHours float64          `json:"repeatHours"` // напоминать о неустранённой проблеме; 0 — не напоминать
	Resolved    bool             `json:"resolved"`    // сообщать «снова в норме»
	Rules       map[string]NRule `json:"rules"`
}

var defaultRules = map[string]NRule{
	"offline": {On: true, Minutes: 3},
	"cpu":     {On: true, Value: 90, Minutes: 10},
	"mem":     {On: true, Value: 92, Minutes: 10},
	"disk":    {On: true, Value: 90},
	"service": {On: true, Minutes: 2},
	"cert":    {On: true, Value: 14},
	"traffic": {On: true, Value: 90},
	"loss":    {On: false, Value: 20, Minutes: 5},
	"sshnew":  {On: true},
	"f2b":     {On: false, Value: 50},
	"changes": {On: true},
	"mesh":    {On: true},
}

// важное — приходит и в тихие часы
var criticalRules = map[string]bool{"offline": true, "disk": true, "sshnew": true}

type alertState struct {
	Since    time.Time `json:"since"`
	Firing   bool      `json:"firing"`
	LastSent time.Time `json:"lastSent"`
	Text     string    `json:"text"`
}

type sentMsg struct {
	T    int64  `json:"t"`
	Text string `json:"text"`
	Err  string `json:"err,omitempty"`
}

type Notifier struct {
	m         *Manager
	mu        sync.Mutex
	path      string
	set       NotifySettings
	alerts    map[string]*alertState
	known     map[string]map[string]bool // id → IP, с которых уже входили по SSH
	sshAt     map[string]time.Time
	f2bAt     map[string]time.Time
	statePath string
	log       []sentMsg
	client    *http.Client
	sendFn    func(token, chat, text string) error // в тестах подменяется
	hold      map[string]bool                      // серверы, состояние которых сейчас неизвестно (туннель поднимается) — их тревоги не снимаем
}

func newNotifier(m *Manager, dataDir string) *Notifier {
	n := &Notifier{m: m, path: filepath.Join(dataDir, "notify.json"), statePath: filepath.Join(dataDir, "notify-state.json"),
		alerts: map[string]*alertState{}, known: map[string]map[string]bool{}, sshAt: map[string]time.Time{}, f2bAt: map[string]time.Time{},
		client: &http.Client{Timeout: 15 * time.Second}}
	n.set = NotifySettings{RepeatHours: 6, Resolved: true, Rules: map[string]NRule{}}
	if b, err := os.ReadFile(n.path); err == nil {
		json.Unmarshal(b, &n.set)
	}
	for k, v := range defaultRules {
		if _, ok := n.set.Rules[k]; !ok {
			n.set.Rules[k] = v
		}
	}
	var st struct {
		Known  map[string]map[string]bool `json:"known"`
		Alerts map[string]*alertState     `json:"alerts"`
	}
	if b, err := os.ReadFile(n.statePath); err == nil && json.Unmarshal(b, &st) == nil {
		if st.Known != nil {
			n.known = st.Known
		}
		if st.Alerts != nil { // сработавшие тревоги помним между перезапусками хаба — иначе каждый перезапуск шлёт их заново
			n.alerts = st.Alerts
		}
	}
	return n
}

func (n *Notifier) Settings() NotifySettings {
	n.mu.Lock()
	defer n.mu.Unlock()
	s := n.set
	if s.Token != "" { // токен наружу целиком не отдаём
		s.Token = s.Token[:min(6, len(s.Token))] + "…"
	}
	return s
}

func (n *Notifier) Save(s NotifySettings) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if strings.HasSuffix(s.Token, "…") || s.Token == "" && n.set.Token != "" && s.Enabled {
		s.Token = n.set.Token // поле не меняли
	}
	for k, v := range defaultRules {
		if _, ok := s.Rules[k]; !ok {
			s.Rules[k] = v
		}
	}
	n.set = s
	b, _ := json.MarshalIndent(s, "", " ")
	return os.WriteFile(n.path, b, 0o600)
}

func (n *Notifier) Log() []sentMsg {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]sentMsg{}, n.log...)
}

// send — сообщение в Telegram (HTML-разметка).
func (n *Notifier) send(token, chat, text string) error {
	if token == "" || chat == "" {
		return errors.New("не заданы токен бота или chat_id")
	}
	body, _ := json.Marshal(map[string]any{"chat_id": chat, "text": text, "parse_mode": "HTML", "disable_web_page_preview": true})
	resp, err := n.client.Post("https://api.telegram.org/bot"+token+"/sendMessage", "application/json", bytes.NewReader(body))
	if err != nil {
		return errors.New(strings.ReplaceAll(err.Error(), token, "…")) // токен в ошибку не пишем
	}
	defer resp.Body.Close()
	var r struct {
		OK          bool
		Description string
	}
	json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&r)
	if !r.OK {
		return fmt.Errorf("Telegram: %s", r.Description)
	}
	return nil
}

func (n *Notifier) deliver(text string) {
	n.mu.Lock()
	tok, chat := n.set.Token, n.set.ChatID
	n.mu.Unlock()
	send := n.send
	if n.sendFn != nil {
		send = n.sendFn
	}
	err := send(tok, chat, text)
	m := sentMsg{T: time.Now().UnixMilli(), Text: text}
	if err != nil {
		m.Err = err.Error()
		log.Printf("уведомление не отправлено: %v", err)
	}
	n.mu.Lock()
	n.log = append(n.log, m)
	if len(n.log) > 100 {
		n.log = n.log[len(n.log)-100:]
	}
	n.mu.Unlock()
}

func (n *Notifier) Test(token, chat string) error {
	n.mu.Lock()
	if token == "" || strings.HasSuffix(token, "…") {
		token = n.set.Token
	}
	n.mu.Unlock()
	return n.send(token, chat, "<b>servstat</b>: проверка уведомлений — сообщения будут приходить сюда.")
}

// FindChats — chat_id тех, кто недавно писал боту (getUpdates).
func (n *Notifier) FindChats(token string) ([]map[string]string, error) {
	n.mu.Lock()
	if token == "" || strings.HasSuffix(token, "…") {
		token = n.set.Token
	}
	n.mu.Unlock()
	if token == "" {
		return nil, errors.New("сначала укажите токен бота")
	}
	resp, err := n.client.Get("https://api.telegram.org/bot" + token + "/getUpdates")
	if err != nil {
		return nil, errors.New(strings.ReplaceAll(err.Error(), token, "…"))
	}
	defer resp.Body.Close()
	var r struct {
		OK          bool
		Description string
		Result      []struct {
			Message *struct {
				Chat struct {
					ID       int64  `json:"id"`
					Type     string `json:"type"`
					Title    string `json:"title"`
					Username string `json:"username"`
					First    string `json:"first_name"`
				} `json:"chat"`
			} `json:"message"`
		}
	}
	json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r)
	if !r.OK {
		return nil, fmt.Errorf("Telegram: %s", r.Description)
	}
	seen := map[int64]bool{}
	out := []map[string]string{}
	for _, u := range r.Result {
		if u.Message == nil || seen[u.Message.Chat.ID] {
			continue
		}
		c := u.Message.Chat
		seen[c.ID] = true
		name := c.Title
		if name == "" {
			name = strings.TrimSpace(c.First + " @" + c.Username)
		}
		out = append(out, map[string]string{"id": fmt.Sprint(c.ID), "name": name, "type": c.Type})
	}
	return out, nil
}

func inQuiet(from, to string, t time.Time) bool {
	parse := func(s string) (int, bool) {
		var h, m int
		if _, err := fmt.Sscanf(s, "%d:%d", &h, &m); err != nil {
			return 0, false
		}
		return h*60 + m, true
	}
	a, ok1 := parse(from)
	b, ok2 := parse(to)
	if !ok1 || !ok2 || a == b {
		return false
	}
	cur := t.Hour()*60 + t.Minute()
	if a < b {
		return cur >= a && cur < b
	}
	return cur >= a || cur < b
}

// Loop — проверка правил раз в 30 с.
func (n *Notifier) Loop() {
	time.Sleep(45 * time.Second) // дать туннелям подняться после запуска
	for {
		n.check()
		time.Sleep(30 * time.Second)
	}
}

type cond struct {
	key, rule, text string
	sustain         time.Duration
	repeat          time.Duration // 0 — по общей настройке
}

func (n *Notifier) check() {
	n.mu.Lock()
	set := n.set
	n.mu.Unlock()
	if !set.Enabled || set.Token == "" || set.ChatID == "" {
		return
	}
	R := set.Rules
	now := time.Now()
	av := agentVersion()
	hold := map[string]bool{}
	ourIPs := map[string]string{} // IP своих серверов — входы с них не «новые»
	var conds []cond
	for _, s := range n.m.store.List() {
		nd := n.m.node(s.ID)
		if nd == nil {
			continue
		}
		for _, x := range nd.Status(s, av).Sum.ipList() {
			ourIPs[x] = s.Name
		}
	}
	for _, s := range n.m.store.List() {
		nd := n.m.node(s.ID)
		if nd == nil || s.Disabled {
			continue
		}
		st := nd.Status(s, av)
		if st.State != "online" {
			// не на связи или подключается — о его тревогах (кроме «нет связи») сейчас ничего не известно:
			// не снимаем их, иначе после каждого обрыва они «проходят» и приходят заново
			hold[s.ID] = true
		}
		name := "<b>" + html.EscapeString(s.Name) + "</b>"
		add := func(rule, key, text string, sustain time.Duration) {
			conds = append(conds, cond{key: s.ID + ":" + key, rule: rule, text: name + ": " + text, sustain: sustain})
		}
		min := func(r NRule) time.Duration { return time.Duration(r.Minutes * float64(time.Minute)) }
		if r := R["offline"]; r.On && (st.State == "error" || st.State == "noagent") {
			add("offline", "offline", "нет связи — "+html.EscapeString(st.Err), min(r))
		}
		x := st.Sum
		if x == nil || st.State != "online" {
			continue
		}
		if r := R["cpu"]; r.On && x.CPU >= r.Value {
			add("cpu", "cpu", fmt.Sprintf("CPU %.0f%% дольше %.0f мин", x.CPU, r.Minutes), min(r))
		}
		if r := R["mem"]; r.On && x.Mem >= r.Value {
			add("mem", "mem", fmt.Sprintf("память %.0f%% дольше %.0f мин", x.Mem, r.Minutes), min(r))
		}
		if r := R["disk"]; r.On && x.DiskMax >= r.Value {
			add("disk", "disk", fmt.Sprintf("диск %s заполнен на %.0f%%", html.EscapeString(x.DiskMount), x.DiskMax), 0)
		}
		if r := R["service"]; r.On {
			for _, f := range st.Failed {
				add("service", "svc:"+f, "упал сервис <code>"+html.EscapeString(f)+"</code>", min(r))
			}
		}
		if r := R["cert"]; r.On && x.CertDays != nil && float64(*x.CertDays) < r.Value && x.CertWarn > 0 {
			t := fmt.Sprintf("SSL %s: осталось %d дн.", html.EscapeString(firstName(x.CertName)), *x.CertDays)
			if *x.CertDays < 0 {
				t = fmt.Sprintf("SSL %s истёк %d дн. назад", html.EscapeString(firstName(x.CertName)), -*x.CertDays)
			}
			conds = append(conds, cond{key: s.ID + ":cert", rule: "cert", text: name + ": " + t, repeat: 24 * time.Hour})
		}
		if r := R["traffic"]; r.On && st.Traffic != nil && st.Traffic.Limit > 0 && (st.Traffic.Pct >= r.Value || st.Traffic.RunsOut != "") {
			t := fmt.Sprintf("трафик %.0f%% лимита (%s из %s)", st.Traffic.Pct, fBytes(st.Traffic.Used), fBytes(st.Traffic.Limit))
			if st.Traffic.RunsOut != "" {
				t += ", при текущем темпе кончится " + st.Traffic.RunsOut
			}
			conds = append(conds, cond{key: s.ID + ":traffic", rule: "traffic", text: name + ": " + t, repeat: 24 * time.Hour})
		}
		if r := R["loss"]; r.On && st.Ping != nil && st.Ping.Loss >= r.Value {
			add("loss", "loss", fmt.Sprintf("потери пинга %.0f%%", st.Ping.Loss), min(r))
		}
		// SSH-входы с новых адресов и всплеск банов — опрашиваем агента не чаще раза в 5 минут
		if (R["sshnew"].On || R["f2b"].On) && now.Sub(n.sshAt[s.ID]) > 5*time.Minute {
			n.sshAt[s.ID] = now
			go n.pollSecurity(s, name, ourIPs, R)
		}
	}
	n.mu.Lock()
	n.hold = hold
	n.mu.Unlock()
	n.apply(conds, set, now)
}

func (sum *Summary) ipList() []string {
	if sum == nil {
		return nil
	}
	var out []string
	for _, x := range sum.IPs {
		out = append(out, x.IP)
	}
	return out
}

// apply — состояния тревог: сработала (держится дольше порога), напоминание, снова в норме.
func (n *Notifier) apply(conds []cond, set NotifySettings, now time.Time) {
	n.mu.Lock()
	active := map[string]bool{}
	var fire, resolved []string
	for _, c := range conds {
		active[c.key] = true
		a := n.alerts[c.key]
		if a == nil {
			a = &alertState{Since: now}
			n.alerts[c.key] = a
		}
		a.Text = c.text
		repeat := c.repeat
		if repeat == 0 {
			repeat = time.Duration(set.RepeatHours * float64(time.Hour))
		}
		quiet := inQuiet(set.QuietFrom, set.QuietTo, now) && !criticalRules[c.rule]
		switch {
		case !a.Firing && now.Sub(a.Since) >= c.sustain && !quiet:
			a.Firing, a.LastSent = true, now
			fire = append(fire, c.text)
			if id, _, ok := strings.Cut(c.key, ":"); ok {
				n.m.event(id, "notify", "info", "в Telegram: "+plainMsg(c.text))
			}
		case a.Firing && repeat > 0 && now.Sub(a.LastSent) >= repeat && !quiet:
			a.LastSent = now
			fire = append(fire, c.text+" <i>(всё ещё)</i>")
		}
	}
	for k, a := range n.alerts {
		if id, rest, _ := strings.Cut(k, ":"); active[k] || n.hold[id] && rest != "offline" {
			continue
		}
		if a.Firing && set.Resolved {
			resolved = append(resolved, a.Text)
		}
		delete(n.alerts, k)
	}
	if len(fire)+len(resolved) > 0 {
		n.saveState()
	}
	n.mu.Unlock()
	sort.Strings(fire)
	if len(fire) > 0 {
		n.deliver("<b>Проблемы</b>\n" + strings.Join(fire, "\n"))
	}
	if len(resolved) > 0 {
		sort.Strings(resolved)
		n.deliver("<b>Снова в норме</b>\n" + strings.Join(resolved, "\n"))
	}
}

func (n *Notifier) pollSecurity(s Server, name string, ourIPs map[string]string, R map[string]NRule) {
	if R["sshnew"].On {
		resp, err := (&http.Client{Timeout: 30 * time.Second}).Get(fmt.Sprintf("http://127.0.0.1:%d/api/ssh?hours=2", s.LocalPort))
		if err == nil {
			var r struct {
				Logins []struct {
					TS     int64
					User   string
					IP     string
					Method string
				}
			}
			json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&r)
			resp.Body.Close()
			n.mu.Lock()
			k := n.known[s.ID]
			first := k == nil // первый раз — просто запоминаем, без тревоги
			if first {
				k = map[string]bool{}
				n.known[s.ID] = k
			}
			var news []string
			for _, l := range r.Logins {
				if l.IP == "" || k[l.IP] {
					continue
				}
				k[l.IP] = true
				if first {
					continue
				}
				if _, ok := ourIPs[l.IP]; ok {
					continue // вход с другого своего сервера (например, через свой VPN) — не новость
				}
				n.m.event(s.ID, "ssh", "warn", fmt.Sprintf("вход по SSH с нового адреса %s — %s (%s)", l.IP, l.User, l.Method))
				news = append(news, fmt.Sprintf("%s: вход по SSH с нового адреса <code>%s</code> — %s (%s), %s", name, html.EscapeString(l.IP),
					html.EscapeString(l.User), html.EscapeString(l.Method), time.Unix(l.TS, 0).Format("15:04")))
			}
			n.saveState()
			n.mu.Unlock()
			for _, t := range news {
				n.deliver(t)
			}
		}
	}
	if r := R["f2b"]; r.On {
		resp, err := (&http.Client{Timeout: 30 * time.Second}).Get(fmt.Sprintf("http://127.0.0.1:%d/api/fail2ban", s.LocalPort))
		if err == nil {
			var f struct {
				Events []struct {
					TS     int64
					Action string
				}
			}
			json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&f)
			resp.Body.Close()
			cnt := 0
			for _, e := range f.Events {
				if strings.Contains(e.Action, "Ban") && !strings.Contains(e.Action, "Unban") && time.Since(time.UnixMilli(e.TS)) < time.Hour {
					cnt++
				}
			}
			if float64(cnt) >= r.Value {
				n.mu.Lock()
				due := time.Since(n.f2bAt[s.ID]) > time.Hour // не чаще раза в час
				if due {
					n.f2bAt[s.ID] = time.Now()
				}
				n.mu.Unlock()
				if due {
					n.m.event(s.ID, "f2b", "warn", fmt.Sprintf("fail2ban забанил %d адресов за час", cnt))
					n.deliver(fmt.Sprintf("%s: fail2ban забанил %d адресов за час — похоже на атаку", name, cnt))
				}
			}
		}
	}
}

// saveState — под n.mu.
func (n *Notifier) saveState() {
	b, _ := json.Marshal(map[string]any{"known": n.known, "alerts": n.alerts})
	os.WriteFile(n.statePath, b, 0o600)
}

// plainMsg — текст уведомления без имени сервера и HTML-разметки (для хронологии).
func plainMsg(t string) string {
	if i := strings.Index(t, "</b>: "); i >= 0 {
		t = t[i+6:]
	}
	var b strings.Builder
	in := false
	for _, r := range t {
		switch {
		case r == '<':
			in = true
		case r == '>':
			in = false
		case !in:
			b.WriteRune(r)
		}
	}
	return html.UnescapeString(b.String())
}

// changesAlert — важные изменения на сервере (из снимков состояния).
func (n *Notifier) changesAlert(server string, items []string) {
	n.mu.Lock()
	set := n.set
	n.mu.Unlock()
	if !set.Enabled || set.Token == "" || set.ChatID == "" || !set.Rules["changes"].On {
		return
	}
	var b strings.Builder
	b.WriteString("<b>" + html.EscapeString(server) + "</b>: изменения на сервере")
	for i, t := range items {
		if i == 10 {
			fmt.Fprintf(&b, "\n… и ещё %d", len(items)-10)
			break
		}
		b.WriteString("\n• " + html.EscapeString(t))
	}
	n.deliver(b.String())
}

// meshAlert — блокировки и недоступные порты из матрицы связности.
func (n *Notifier) meshAlert(items []string) {
	n.mu.Lock()
	set := n.set
	n.mu.Unlock()
	if !set.Enabled || set.Token == "" || set.ChatID == "" || !set.Rules["mesh"].On {
		return
	}
	var b strings.Builder
	b.WriteString("<b>Связность VPN</b>")
	for _, t := range items {
		b.WriteString("\n• " + html.EscapeString(t))
	}
	n.deliver(b.String())
}

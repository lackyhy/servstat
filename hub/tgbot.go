package main

// Бот в Telegram: кнопки в сообщениях инцидентов и команды /status, /incidents, /top, /events.
// Слушает только чат из настроек уведомлений. Действия, которые что-то меняют на сервере
// (перезапуск сервиса, certbot, действие при блокировке), просят подтверждения второй кнопкой.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type tgButton struct{ Text, Data string }

func tgKB(kb [][]tgButton) any {
	if kb == nil {
		return map[string]any{"inline_keyboard": [][]any{}}
	}
	rows := [][]map[string]string{}
	for _, r := range kb {
		row := []map[string]string{}
		for _, b := range r {
			row = append(row, map[string]string{"text": b.Text, "callback_data": b.Data})
		}
		rows = append(rows, row)
	}
	return map[string]any{"inline_keyboard": rows}
}

func (n *Notifier) tgCall(method string, body map[string]any, out any) error {
	return n.tgCallC(n.client, method, body, out)
}

func (n *Notifier) tgCallC(client *http.Client, method string, body map[string]any, out any) error {
	n.mu.Lock()
	tok := n.set.Token
	n.mu.Unlock()
	if tok == "" {
		return errors.New("нет токена бота")
	}
	b, _ := json.Marshal(body)
	resp, err := client.Post("https://api.telegram.org/bot"+tok+"/"+method, "application/json", bytes.NewReader(b))
	if err != nil {
		return errors.New(strings.ReplaceAll(err.Error(), tok, "…"))
	}
	defer resp.Body.Close()
	var r struct {
		OK          bool            `json:"ok"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&r)
	if !r.OK {
		return fmt.Errorf("Telegram: %s", r.Description)
	}
	if out != nil {
		return json.Unmarshal(r.Result, out)
	}
	return nil
}

// tgSend — сообщение (с кнопками, ответом на другое сообщение); возвращает его номер
func (n *Notifier) tgSend(text string, kb [][]tgButton, replyTo int64) int64 {
	n.mu.Lock()
	chat, fn := n.set.ChatID, n.sendFn
	n.mu.Unlock()
	m := sentMsg{T: time.Now().UnixMilli(), Text: text}
	var id int64
	if fn != nil { // тесты
		if err := fn("", chat, text); err != nil {
			m.Err = err.Error()
		}
		n.mu.Lock()
		n.fakeMsg++
		id = n.fakeMsg
		n.mu.Unlock()
	} else {
		body := map[string]any{"chat_id": chat, "text": text, "parse_mode": "HTML", "disable_web_page_preview": true}
		if kb != nil {
			body["reply_markup"] = tgKB(kb)
		}
		if replyTo > 0 {
			body["reply_parameters"] = map[string]any{"message_id": replyTo, "allow_sending_without_reply": true}
		}
		var r struct {
			MessageID int64 `json:"message_id"`
		}
		if err := n.tgCall("sendMessage", body, &r); err != nil {
			m.Err = err.Error()
			log.Printf("уведомление не отправлено: %v", err)
		}
		id = r.MessageID
	}
	n.mu.Lock()
	n.log = append(n.log, m)
	if len(n.log) > 100 {
		n.log = n.log[len(n.log)-100:]
	}
	n.mu.Unlock()
	return id
}

func (n *Notifier) tgEdit(msg int64, text string, kb [][]tgButton) {
	n.mu.Lock()
	chat, fn := n.set.ChatID, n.sendFn
	n.mu.Unlock()
	if fn != nil || msg <= 0 {
		return
	}
	body := map[string]any{"chat_id": chat, "message_id": msg, "text": text, "parse_mode": "HTML", "disable_web_page_preview": true, "reply_markup": tgKB(kb)}
	if err := n.tgCall("editMessageText", body, nil); err != nil && !strings.Contains(err.Error(), "not modified") {
		log.Printf("telegram: правка сообщения: %v", err)
	}
}

// ---------- приём: команды и кнопки ----------

type tgUpdate struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		MessageID int64 `json:"message_id"`
		Chat      struct {
			ID    int64  `json:"id"`
			Type  string `json:"type"`
			Title string `json:"title"`
			User  string `json:"username"`
			First string `json:"first_name"`
		} `json:"chat"`
		Text string `json:"text"`
		Date int64  `json:"date"`
	} `json:"message"`
	Callback *struct {
		ID      string `json:"id"`
		Data    string `json:"data"`
		Message *struct {
			MessageID int64 `json:"message_id"`
			Chat      struct {
				ID int64 `json:"id"`
			} `json:"chat"`
		} `json:"message"`
	} `json:"callback_query"`
}

var pollClient = &http.Client{Timeout: 70 * time.Second}

func (n *Notifier) botLoop() {
	var offset int64
	cmdsSet := ""
	for {
		n.mu.Lock()
		set := n.set
		n.mu.Unlock()
		if !set.Enabled || set.Token == "" || set.ChatID == "" || n.sendFn != nil {
			time.Sleep(20 * time.Second)
			continue
		}
		if cmdsSet != set.Token {
			cmdsSet = set.Token
			n.tgCall("setMyCommands", map[string]any{"commands": []map[string]string{
				{"command": "status", "description": "серверы и открытые инциденты"},
				{"command": "incidents", "description": "открытые инциденты с кнопками"},
				{"command": "top", "description": "кто больше всех грузит CPU, память и сеть"},
				{"command": "events", "description": "последние события: /events имя"},
				{"command": "digest", "description": "сводка за вчера"},
				{"command": "help", "description": "что умеет бот"},
			}}, nil)
		}
		var ups []tgUpdate
		err := n.tgCallC(pollClient, "getUpdates", map[string]any{"offset": offset, "timeout": 50, "allowed_updates": []string{"message", "callback_query"}}, &ups)
		if err != nil {
			time.Sleep(15 * time.Second)
			continue
		}
		for _, u := range ups {
			offset = u.UpdateID + 1
			n.handleUpdate(u, set.ChatID)
		}
	}
}

func (n *Notifier) handleUpdate(u tgUpdate, chat string) {
	if m := u.Message; m != nil {
		// запоминаем, кто писал боту, — для «Найти чат» в настройках (getUpdates тут уже занят)
		n.mu.Lock()
		name := m.Chat.Title
		if name == "" {
			name = strings.TrimSpace(m.Chat.First + " @" + m.Chat.User)
		}
		if n.seenChats == nil {
			n.seenChats = map[string]map[string]string{}
		}
		n.seenChats[fmt.Sprint(m.Chat.ID)] = map[string]string{"id": fmt.Sprint(m.Chat.ID), "name": name, "type": m.Chat.Type}
		n.mu.Unlock()
		// старые команды (лежали непрочитанными, пока хаб был выключен) не выполняем
		if fmt.Sprint(m.Chat.ID) != chat || !strings.HasPrefix(m.Text, "/") || time.Since(time.Unix(m.Date, 0)) > 2*time.Minute {
			return
		}
		go n.command(m.Text, m.MessageID)
		return
	}
	if c := u.Callback; c != nil {
		if c.Message == nil || fmt.Sprint(c.Message.Chat.ID) != chat {
			n.tgCall("answerCallbackQuery", map[string]any{"callback_query_id": c.ID, "text": "этот чат не настроен в хабе"}, nil)
			return
		}
		go n.callback(c.ID, c.Data, c.Message.MessageID)
	}
}

func (n *Notifier) answer(id, text string) {
	n.tgCall("answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}

var unitRe = regexp.MustCompile(`^[A-Za-z0-9@._:-]+$`)

func (n *Notifier) callback(cqID, data string, msgID int64) {
	f := strings.Split(data, "|")
	if len(f) < 2 {
		n.answer(cqID, "")
		return
	}
	act, id := f[0], f[1]
	now := time.Now()
	switch act {
	case "a", "m", "u", "i":
		a, mins := map[string]string{"a": "ack", "m": "mute", "u": "unmute", "i": "ignore"}[act], 0
		if len(f) > 2 {
			mins, _ = strconv.Atoi(f[2])
		}
		inc, err := n.incAction(id, a, mins)
		if err != nil {
			n.answer(cqID, err.Error())
			return
		}
		n.answer(cqID, map[string]string{"a": "принято", "m": "заглушено", "u": "заглушка снята", "i": "больше не слежу — вернуть можно в настройках уведомлений"}[act])
		n.mu.Lock()
		txt, shared := inc.incMsg(now), inc.Shared
		inc.dirty = false
		n.mu.Unlock()
		if !shared {
			n.tgEdit(inc.Msg, txt, n.incKeyboard(inc, now))
		}
		n.mu.Lock()
		n.saveState()
		n.mu.Unlock()
	case "x", "y": // x — действие (опасные спрашивают подтверждение), y — подтверждено
		if len(f) < 3 {
			n.answer(cqID, "")
			return
		}
		n.mu.Lock()
		inc := n.incByID(id)
		var cp Incident
		if inc != nil {
			cp = *inc
		}
		n.mu.Unlock()
		if inc == nil {
			n.answer(cqID, "инцидент не найден")
			return
		}
		what := f[2]
		danger := what == "restart" || what == "certbot" || what == "block"
		if act == "x" && danger {
			n.answer(cqID, "")
			label := map[string]string{"restart": "Да, перезапустить " + cp.Meta["svc"], "certbot": "Да, запустить certbot renew", "block": "Да, выполнить"}[what]
			kb := [][]tgButton{{{label, "y|" + id + "|" + what}, {"Отмена", "n|" + id}}}
			if what == "block" {
				n.tgSend("Выполнить на <b>"+html.EscapeString(n.srvName(cp.Server))+"</b>:\n<pre>"+html.EscapeString(n.blockCmd(&cp))+"</pre>", kb, msgID)
				return
			}
			n.tgEdit(msgID, cp.incMsg(now), kb)
			return
		}
		n.answer(cqID, "выполняю…")
		out, ok, err := n.runAction(&cp, what)
		head := map[bool]string{true: "готово", false: "ошибка"}[ok && err == nil]
		if err != nil {
			out = err.Error()
		}
		if len(out) > 3500 {
			out = "…" + out[len(out)-3500:]
		}
		n.mu.Lock()
		if x := n.incByID(id); x != nil {
			x.note(now, map[string]string{"restart": "перезапуск " + cp.Meta["svc"], "certbot": "certbot renew", "block": "действие при блокировке", "log": "лог", "top": "топ процессов", "du": "место на диске"}[what]+": "+head)
		}
		n.mu.Unlock()
		reply := cp.Msg
		if reply <= 0 {
			reply = msgID
		}
		n.tgSend("<b>"+html.EscapeString(n.srvName(cp.Server))+"</b> · "+head+"\n<pre>"+html.EscapeString(strings.TrimSpace(out))+"</pre>", nil, reply)
		if danger && !cp.Shared {
			n.mu.Lock()
			txt := cp.incMsg(now)
			if x := n.incByID(id); x != nil {
				txt = x.incMsg(now)
				x.dirty = false
			}
			n.mu.Unlock()
			n.tgEdit(cp.Msg, txt, n.incKeyboard(&cp, now))
		}
	case "n": // отмена подтверждения
		n.answer(cqID, "отменено")
		n.mu.Lock()
		inc := n.incByID(id)
		var cp Incident
		if inc != nil {
			cp = *inc
		}
		n.mu.Unlock()
		if inc != nil && msgID == cp.Msg {
			n.tgEdit(msgID, cp.incMsg(now), n.incKeyboard(&cp, now))
		} else {
			n.tgCall("deleteMessage", map[string]any{"chat_id": n.chatID(), "message_id": msgID}, nil)
		}
	default:
		n.answer(cqID, "")
	}
}

func (n *Notifier) chatID() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.set.ChatID
}

func (n *Notifier) srvName(id string) string {
	if n.m == nil || n.m.store == nil {
		return id
	}
	if s, ok := n.m.store.Get(id); ok {
		return s.Name
	}
	return id
}

// blockCmd — команда из настроек с подставленными портами и источником
func (n *Notifier) blockCmd(inc *Incident) string {
	n.mu.Lock()
	cmd := n.set.BlockCmd[inc.Server]
	n.mu.Unlock()
	r := strings.NewReplacer("{ports}", inc.Meta["ports"], "{port}", strings.Split(inc.Meta["ports"], ",")[0],
		"{src}", inc.Meta["src"], "{server}", n.srvName(inc.Server))
	return r.Replace(cmd)
}

func (n *Notifier) runAction(inc *Incident, what string) (string, bool, error) {
	if n.m == nil {
		return "", false, errors.New("хаб не готов")
	}
	s, _, why := n.m.onlineNode(inc.Server, "exec")
	if why != "" {
		return "", false, errors.New(why)
	}
	var cmd string
	timeout := 60 * time.Second
	switch what {
	case "restart", "log":
		svc := inc.Meta["svc"]
		if !unitRe.MatchString(svc) {
			return "", false, errors.New("непонятное имя сервиса")
		}
		if what == "restart" {
			cmd = "systemctl restart " + svc + " 2>&1; sleep 2; echo; systemctl status " + svc + " --no-pager -n 8 2>&1 | head -20"
			n.m.event(inc.Server, "cmd", "info", "из Telegram: перезапуск "+svc)
		} else {
			cmd = "journalctl -u " + svc + " -n 30 --no-pager -o short 2>&1"
		}
	case "top":
		cmd = "ps -eo pid,pcpu,pmem,rss,comm --sort=-pcpu | head -12; echo; free -h"
	case "du":
		cmd = "df -h -x tmpfs -x devtmpfs -x overlay 2>/dev/null; echo; du -xh --max-depth=2 / 2>/dev/null | sort -rh | head -15"
		timeout = 120 * time.Second
	case "certbot":
		cmd = "certbot renew --no-random-sleep-on-renew 2>&1 | tail -25"
		timeout = 180 * time.Second
		n.m.event(inc.Server, "cmd", "info", "из Telegram: certbot renew")
	case "block":
		cmd = n.blockCmd(inc)
		if strings.TrimSpace(cmd) == "" {
			return "", false, errors.New("команда при блокировке не настроена")
		}
		timeout = 180 * time.Second
		n.m.event(inc.Server, "cmd", "info", "из Telegram, при блокировке: "+cmd)
	default:
		return "", false, errors.New("неизвестное действие")
	}
	return n.m.agentExec(s, cmd, timeout)
}

// ---------- команды ----------

func (n *Notifier) command(text string, msgID int64) {
	f := strings.Fields(text)
	cmd := strings.ToLower(strings.SplitN(f[0], "@", 2)[0])
	arg := strings.TrimSpace(strings.TrimPrefix(text, f[0]))
	switch cmd {
	case "/status":
		n.tgSend(n.statusText(), nil, msgID)
	case "/incidents", "/inc":
		n.mu.Lock()
		var open []*Incident
		for _, x := range n.incs {
			if x.State != "resolved" {
				open = append(open, x)
			}
		}
		n.mu.Unlock()
		if len(open) == 0 {
			n.tgSend("Открытых инцидентов нет.", nil, msgID)
			return
		}
		now := time.Now()
		for i, x := range open {
			if i == 10 {
				n.tgSend(fmt.Sprintf("… и ещё %d — все на странице «События» хаба", len(open)-10), nil, 0)
				break
			}
			n.mu.Lock()
			cp := *x
			cp.Shared = false
			txt := cp.incMsg(now)
			n.mu.Unlock()
			id := n.tgSend(txt, n.incKeyboard(&cp, now), 0)
			n.mu.Lock()
			if x.Shared || x.Msg <= 0 { // у инцидента теперь своё сообщение с кнопками
				x.Shared, x.Msg = false, id
				n.incDirty = true
			}
			n.mu.Unlock()
		}
	case "/digest", "/summary":
		n.tgSend(n.digestText(time.Now()), nil, msgID)
	case "/top":
		n.tgSend(n.topText(), nil, msgID)
	case "/events":
		n.tgSend(n.eventsText(arg), nil, msgID)
	case "/help", "/start":
		n.tgSend("<b>servstat</b>\n/status — серверы и открытые инциденты\n/incidents — открытые инциденты с кнопками\n/top — кто грузит CPU, память и сеть\n/events имя — последние события сервера (без имени — всех)\n/digest — сводка за вчера\n\nКнопки под сообщением: «Принял» — без напоминаний; «Тихо» — без сообщений об этой проблеме на время; действия — перезапуск, лог, топ процессов, место на диске.", nil, msgID)
	}
}

func fBitsGo(bps float64) string {
	v, u := bps*8, []string{"бит/с", "Кбит/с", "Мбит/с", "Гбит/с"}
	i := 0
	for v >= 1000 && i < len(u)-1 {
		v /= 1000
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f %s", v, u[i])
	}
	return fmt.Sprintf("%.1f %s", v, u[i])
}

func (n *Notifier) statuses() []Status {
	if n.m == nil {
		return nil
	}
	av := agentVersion()
	var out []Status
	for _, s := range n.m.store.List() {
		if nd := n.m.node(s.ID); nd != nil {
			out = append(out, nd.Status(s, av))
		}
	}
	return out
}

func (n *Notifier) statusText() string {
	st := n.statuses()
	on, rx, tx := 0, 0.0, 0.0
	var off []string
	for _, s := range st {
		if s.State == "online" {
			on++
			if s.Sum != nil {
				rx += s.Sum.Rx
				tx += s.Sum.Tx
			}
		} else if s.State != "disabled" {
			off = append(off, html.EscapeString(s.Name)+" ("+map[string]string{"error": "нет SSH", "noagent": "агент не отвечает", "connecting": "подключается"}[s.State]+")")
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<b>На связи %d из %d</b> · ↓ %s · ↑ %s", on, len(st), fBitsGo(rx), fBitsGo(tx))
	if len(off) > 0 {
		b.WriteString("\nнет связи: " + strings.Join(off, ", "))
	}
	n.mu.Lock()
	var open []*Incident
	for _, x := range n.incs {
		if x.State != "resolved" {
			open = append(open, x)
		}
	}
	now := time.Now()
	if len(open) == 0 {
		b.WriteString("\nоткрытых инцидентов нет")
	} else {
		fmt.Fprintf(&b, "\n\n<b>Инциденты: %d</b>", len(open))
		for i, x := range open {
			if i == 15 {
				fmt.Fprintf(&b, "\n… и ещё %d", len(open)-15)
				break
			}
			fmt.Fprintf(&b, "\n• %s <i>(%s%s)</i>", x.Text, fDurShort(now.Sub(time.UnixMilli(x.Start))), map[bool]string{true: ", принято", false: ""}[x.Ack > 0])
		}
	}
	n.mu.Unlock()
	return b.String()
}

func (n *Notifier) topText() string {
	st := n.statuses()
	var on []Status
	for _, s := range st {
		if s.State == "online" && s.Sum != nil {
			on = append(on, s)
		}
	}
	if len(on) == 0 {
		return "Нет серверов на связи."
	}
	part := func(title string, val func(Status) float64, f func(float64) string) string {
		sort.Slice(on, func(i, j int) bool { return val(on[i]) > val(on[j]) })
		var b strings.Builder
		b.WriteString("<b>" + title + "</b>")
		for i, s := range on {
			if i == 5 {
				break
			}
			fmt.Fprintf(&b, "\n%s — %s", html.EscapeString(s.Name), f(val(s)))
		}
		return b.String()
	}
	pct := func(v float64) string { return fmt.Sprintf("%.0f%%", v) }
	return part("CPU", func(s Status) float64 { return s.Sum.CPU }, pct) + "\n\n" +
		part("Память", func(s Status) float64 { return s.Sum.Mem }, pct) + "\n\n" +
		part("Сеть (↓+↑)", func(s Status) float64 { return s.Sum.Rx + s.Sum.Tx }, fBitsGo)
}

func (n *Notifier) eventsText(name string) string {
	if n.m == nil || n.m.events == nil {
		return "событий нет"
	}
	var ids []string
	title := "всех серверов"
	for _, s := range n.m.store.List() {
		if name == "" || strings.EqualFold(s.Name, name) || strings.HasPrefix(strings.ToLower(s.Name), strings.ToLower(name)) {
			ids = append(ids, s.ID)
			if name != "" {
				title = s.Name
			}
		}
	}
	if len(ids) == 0 {
		return "Нет сервера «" + html.EscapeString(name) + "»."
	}
	ev := n.m.events.all(ids, 15)
	if len(ev) == 0 {
		return "Событий нет."
	}
	var b strings.Builder
	b.WriteString("<b>События " + html.EscapeString(title) + "</b>")
	for _, e := range ev {
		who := ""
		if len(ids) > 1 {
			who = html.EscapeString(n.srvName(e.ID)) + ": "
		}
		fmt.Fprintf(&b, "\n<code>%s</code> %s%s", time.UnixMilli(e.T).Format("02.01 15:04"), who, html.EscapeString(e.Text))
	}
	return b.String()
}

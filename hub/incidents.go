package main

// Инциденты: тревога или блокировка — один инцидент с началом, концом и числом проверок,
// а не поток одинаковых событий. Проблема, которая то пропадает, то возвращается (флаппинг),
// остаётся тем же инцидентом; после 3 возвратов за час он помечается «нестабильно» — одно сообщение.
// Решённым инцидент считается, когда проблемы нет 5 минут (нестабильный — 30 минут).
// В Telegram у каждого инцидента одно сообщение с кнопками; его состояние меняется правкой.

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"html"
	"slices"
	"sort"
	"strings"
	"time"
)

type Incident struct {
	ID       string            `json:"id"`
	Key      string            `json:"key"`
	Server   string            `json:"server,omitempty"`
	Rule     string            `json:"rule"`
	Level    string            `json:"level"`
	Title    string            `json:"title"` // без разметки
	Text     string            `json:"text"`  // HTML для Telegram
	Start    int64             `json:"start"`
	Last     int64             `json:"last"`
	End      int64             `json:"end,omitempty"`
	CalmAt   int64             `json:"calmAt,omitempty"`
	Count    int               `json:"count"`
	Flaps    int               `json:"flaps"`
	FlapAt   []int64           `json:"flapAt,omitempty"`
	State    string            `json:"state"` // open — есть сейчас; calming — пропала, ждём; resolved
	Unstable bool              `json:"unstable,omitempty"`
	Critical bool              `json:"critical,omitempty"`
	Repeat   int64             `json:"repeat,omitempty"` // секунд между напоминаниями; 0 — общая настройка
	Ack      int64             `json:"ack,omitempty"`
	Muted    int64             `json:"muted,omitempty"` // заглушено до
	Notified int64             `json:"notified,omitempty"`
	Msg      int64             `json:"msg,omitempty"`    // сообщение в Telegram
	Shared   bool              `json:"shared,omitempty"` // сообщение общее на несколько инцидентов
	Born     int64             `json:"born,omitempty"`   // когда хаб его завёл (Start бывает раньше — с начала проблемы)
	Cause    string            `json:"cause,omitempty"`  // общая причина, если пришёл в группе
	Meta     map[string]string `json:"meta,omitempty"`
	Notes    []string          `json:"notes,omitempty"` // что делали: принял, заглушил, перезапуск…
	dirty    bool              // сообщение нужно поправить
	unstNote bool              // нужно сообщить «нестабильно»
}

type incSpec struct {
	server, rule, level, text string
	meta                      map[string]string
	critical                  bool
	repeat                    time.Duration
	since                     time.Time // когда проблема началась на самом деле (тревога держалась до порога)
}

const (
	incGrace         = 5 * time.Minute
	incGraceUnstable = 30 * time.Minute
	incReopen        = 30 * time.Minute
	incFlapWindow    = time.Hour
	incFlapN         = 3
	incKeep          = 30 * 24 * time.Hour
)

func newIncID() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (inc *Incident) note(now time.Time, s string) {
	inc.Notes = append(inc.Notes, now.Format("02.01 15:04")+" "+s)
	if len(inc.Notes) > 20 {
		inc.Notes = inc.Notes[len(inc.Notes)-20:]
	}
	inc.dirty = true
}

func (n *Notifier) incByKey(key string) *Incident {
	for i := len(n.incs) - 1; i >= 0; i-- {
		if n.incs[i].Key == key {
			return n.incs[i]
		}
	}
	return nil
}

func (n *Notifier) incByID(id string) *Incident {
	for _, x := range n.incs {
		if x.ID == id {
			return x
		}
	}
	return nil
}

// syncIncidents сверяет инциденты группы (префикс ключа) с тем, что активно сейчас.
func (n *Notifier) syncIncidents(group string, active map[string]incSpec, now time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	ms := now.UnixMilli()
	for key, sp := range active {
		inc := n.incByKey(key)
		if inc != nil && inc.State == "resolved" && now.Sub(time.UnixMilli(inc.End)) > incReopen {
			inc = nil // давно решён — это новая проблема
		}
		switch {
		case inc == nil:
			start := ms
			if !sp.since.IsZero() && sp.since.Before(now) {
				start = sp.since.UnixMilli()
			}
			inc = &Incident{ID: newIncID(), Key: key, Server: sp.server, Rule: sp.rule, Level: sp.level, Text: sp.text,
				Title: plainMsg(sp.text), Start: start, Last: ms, Count: 1, State: "open", Meta: sp.meta,
				Critical: sp.critical, Repeat: int64(sp.repeat / time.Second), Born: ms}
			n.incs = append(n.incs, inc)
			n.incDirty = true
		case inc.State == "open":
			inc.Last = ms
			inc.Count++
			if s := sp.since.UnixMilli(); !sp.since.IsZero() && s < inc.Start && inc.Flaps == 0 {
				inc.Start, n.incDirty = s, true
			}
			if inc.Text != sp.text {
				inc.Text, inc.Title, inc.dirty = sp.text, plainMsg(sp.text), true
			}
			inc.Level, inc.Meta = sp.level, sp.meta
		default: // пропадала и вернулась
			inc.State, inc.End, inc.CalmAt, inc.Last = "open", 0, 0, ms
			inc.Count++
			inc.Flaps++
			var fa []int64
			for _, t := range inc.FlapAt {
				if now.Sub(time.UnixMilli(t)) < incFlapWindow {
					fa = append(fa, t)
				}
			}
			inc.FlapAt = append(fa, ms)
			if len(inc.FlapAt) >= incFlapN && !inc.Unstable {
				inc.Unstable, inc.unstNote = true, true
			}
			inc.Text, inc.Title, inc.Level, inc.Meta = sp.text, plainMsg(sp.text), sp.level, sp.meta
			inc.dirty, n.incDirty = true, true
		}
	}
	for _, inc := range n.incs {
		if inc.State == "open" && strings.HasPrefix(inc.Key, group) {
			if _, ok := active[inc.Key]; !ok {
				inc.State, inc.CalmAt = "calming", ms
				n.incDirty = true
			}
		}
	}
}

func fDurShort(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "меньше минуты"
	case d < time.Hour:
		return fmt.Sprintf("%d мин", int(d.Minutes()))
	case d < 48*time.Hour:
		h, m := int(d.Hours()), int(d.Minutes())%60
		if m == 0 {
			return fmt.Sprintf("%d ч", h)
		}
		return fmt.Sprintf("%d ч %d мин", h, m)
	}
	return fmt.Sprintf("%d дн. %d ч", int(d.Hours())/24, int(d.Hours())%24)
}

// incMsg — текст сообщения инцидента со строкой состояния
func (inc *Incident) incMsg(now time.Time) string {
	var b strings.Builder
	b.WriteString(inc.Text)
	start := time.UnixMilli(inc.Start)
	fmt.Fprintf(&b, "\n<i>с %s", start.Format("15:04"))
	if now.Sub(start) > 20*time.Hour {
		b.WriteString(" " + start.Format("02.01"))
	}
	switch inc.State {
	case "resolved":
		fmt.Fprintf(&b, " · решено через %s", fDurShort(time.UnixMilli(inc.End).Sub(start)))
	default:
		fmt.Fprintf(&b, " · длится %s", fDurShort(now.Sub(start)))
	}
	if inc.Count > 1 {
		fmt.Fprintf(&b, " · проверок %d", inc.Count)
	}
	if inc.Flaps > 0 {
		fmt.Fprintf(&b, " · возвращалось %d раз", inc.Flaps)
	}
	b.WriteString("</i>")
	if inc.Unstable && inc.State != "resolved" {
		b.WriteString("\n<b>нестабильно</b> — то пропадает, то возвращается")
	}
	if inc.Ack > 0 && inc.State != "resolved" {
		b.WriteString("\nпринято в " + time.UnixMilli(inc.Ack).Format("15:04"))
	}
	if inc.Muted > now.UnixMilli() && inc.State != "resolved" {
		b.WriteString("\nзаглушено до " + time.UnixMilli(inc.Muted).Format("15:04 02.01"))
	}
	if inc.State == "resolved" {
		b.WriteString("\n<b>решено</b>")
	}
	return b.String()
}

// incKeyboard — кнопки сообщения инцидента: общие и по типу проблемы
func (n *Notifier) incKeyboard(inc *Incident, now time.Time) [][]tgButton {
	if inc.State == "resolved" || inc.Shared {
		return nil
	}
	id := inc.ID
	row1 := []tgButton{}
	if inc.Ack == 0 {
		row1 = append(row1, tgButton{"Принял", "a|" + id})
	}
	if inc.Muted > now.UnixMilli() {
		row1 = append(row1, tgButton{"Снять заглушку", "u|" + id})
	} else {
		row1 = append(row1, tgButton{"Тихо 1 ч", "m|" + id + "|60"}, tgButton{"Тихо сутки", "m|" + id + "|1440"})
	}
	kb := [][]tgButton{row1}
	var row2 []tgButton
	switch inc.Rule {
	case "service":
		if svc := inc.Meta["svc"]; svc != "" {
			row2 = append(row2, tgButton{"Перезапустить", "x|" + id + "|restart"}, tgButton{"Лог", "x|" + id + "|log"})
		}
	case "cpu", "mem", "loss":
		row2 = append(row2, tgButton{"Топ процессов", "x|" + id + "|top"})
	case "disk":
		row2 = append(row2, tgButton{"Что занимает место", "x|" + id + "|du"})
	case "cert":
		row2 = append(row2, tgButton{"Продлить (certbot)", "x|" + id + "|certbot"})
	case "mesh":
		n.mu.Lock()
		cmd := n.set.BlockCmd[inc.Server]
		n.mu.Unlock()
		if cmd != "" {
			row2 = append(row2, tgButton{"Действие при блокировке", "x|" + id + "|block"})
		}
	}
	if inc.ignoreSpec() != "" {
		row2 = append(row2, tgButton{"Не следить", "i|" + id})
	}
	if len(row2) > 0 {
		kb = append(kb, row2)
	}
	return kb
}

// incTick — отправка, правки, напоминания и закрытие инцидентов. Сеть — вне блокировки.
func (n *Notifier) incTick(now time.Time, override ...NotifySettings) {
	n.mu.Lock()
	set := n.set
	if len(override) > 0 { // тесты и apply передают настройки явно
		set = override[0]
		if n.set.ChatID == "" {
			n.set.ChatID = set.ChatID
		}
	}
	tg := set.Enabled && set.Token != "" && set.ChatID != ""
	ms := now.UnixMilli()
	quietNow := inQuiet(set.QuietFrom, set.QuietTo, now)
	var jobs []func()
	var fresh []*Incident
	for _, inc := range n.incs {
		muted := inc.Muted > ms || n.keyMute[inc.Key] > ms
		quiet := quietNow && !inc.Critical
		switch inc.State {
		case "calming":
			grace := incGrace
			if inc.Unstable {
				grace = incGraceUnstable
			}
			if now.Sub(time.UnixMilli(inc.CalmAt)) < grace {
				continue
			}
			inc.State, inc.End = "resolved", inc.CalmAt
			n.incDirty = true
			if !tg || inc.Msg == 0 {
				continue
			}
			x, txt := inc, inc.incMsg(now)
			if !inc.Shared {
				jobs = append(jobs, func() { n.tgEdit(x.Msg, txt, nil) })
			}
			if set.Resolved && !muted {
				reply := "<b>Снова в норме</b>\n" + x.Text + "\n<i>длилось " + fDurShort(time.UnixMilli(x.End).Sub(time.UnixMilli(x.Start))) + "</i>"
				jobs = append(jobs, func() { n.tgSend(reply, nil, x.Msg) })
			}
		case "open":
			if !tg {
				continue
			}
			if inc.Msg == 0 && inc.Notified == 0 { // Notified ставится до отправки — второй вызов не пошлёт ещё раз
				if !muted && !quiet {
					if holdRules[inc.Rule] && inc.Born > 0 && ms-inc.Born < incHold.Milliseconds() {
						continue // ждём соседей: вдруг у них общая причина
					}
					fresh = append(fresh, inc)
				}
				continue
			}
			x := inc
			if inc.unstNote {
				inc.unstNote = false
				if !muted && !quiet {
					inc.Notified = ms
					t := fmt.Sprintf("<b>Нестабильно</b>: %s\n<i>возвращалось %d раз за час — сообщу, когда успокоится</i>", x.Text, len(x.FlapAt))
					jobs = append(jobs, func() { n.tgSend(t, nil, x.Msg) })
				}
			}
			rep := time.Duration(inc.Repeat) * time.Second
			if rep == 0 {
				rep = time.Duration(set.RepeatHours * float64(time.Hour))
			}
			if rep > 0 && inc.Ack == 0 && !muted && !quiet && now.Sub(time.UnixMilli(inc.Notified)) >= rep {
				inc.Notified = ms
				t := "<b>Всё ещё</b>: " + x.Text + "\n<i>длится " + fDurShort(now.Sub(time.UnixMilli(x.Start))) + "</i>"
				jobs = append(jobs, func() { n.tgSend(t, nil, x.Msg) })
			}
			if inc.dirty && !inc.Shared {
				inc.dirty = false
				txt := inc.incMsg(now)
				jobs = append(jobs, func() { n.tgEdit(x.Msg, txt, n.incKeyboard(x, now)) })
			}
		}
	}
	// новые: сначала группы с общей причиной (одно сообщение на группу)
	shared := func(txt string, list []*Incident) {
		jobs = append(jobs, func() {
			id := n.tgSend(txt, nil, 0)
			n.mu.Lock()
			for _, inc := range list {
				inc.Msg = id
			}
			n.incDirty = true
			n.mu.Unlock()
		})
	}
	if len(fresh) > 1 {
		geo := func(id string) *SrvGeo {
			if n.m == nil {
				return nil
			}
			return n.m.geo.get(id)
		}
		total := 0
		if n.m != nil && n.m.store != nil {
			for _, s := range n.m.store.List() {
				if !s.Disabled {
					total++
				}
			}
		}
		var groups []incGroup
		groups, fresh = correlate(fresh, geo, total)
		for _, g := range groups {
			for _, inc := range g.incs {
				inc.Shared, inc.Notified, inc.Cause = true, ms, plainMsg(g.cause)
				inc.note(now, "общая причина: "+plainMsg(g.cause))
			}
			shared(groupMsg(g), append([]*Incident{}, g.incs...))
			if n.m != nil && n.m.events != nil {
				for _, inc := range g.incs {
					if inc.Server != "" {
						n.m.events.add(inc.Server, "notify", "warn", "в Telegram, общая причина: "+plainMsg(g.cause))
					}
				}
			}
		}
	}
	// остальные: по одному сообщению с кнопками; если их сразу много — одно общее
	if len(fresh) > 4 {
		sort.Slice(fresh, func(i, j int) bool { return fresh[i].Text < fresh[j].Text })
		var b strings.Builder
		fmt.Fprintf(&b, "<b>Проблемы: %d</b>", len(fresh))
		for _, inc := range fresh {
			b.WriteString("\n• " + inc.Text)
			inc.Shared, inc.Notified = true, ms
		}
		b.WriteString("\n<i>подробности и кнопки — /incidents</i>")
		txt, list := b.String(), append([]*Incident{}, fresh...)
		jobs = append(jobs, func() {
			id := n.tgSend(txt, nil, 0)
			n.mu.Lock()
			for _, inc := range list {
				inc.Msg = id
			}
			n.incDirty = true
			n.mu.Unlock()
		})
	} else {
		for _, inc := range fresh {
			inc.Notified = ms
			x := inc
			jobs = append(jobs, func() {
				n.mu.Lock()
				txt := x.incMsg(now)
				n.mu.Unlock()
				id := n.tgSend(txt, n.incKeyboard(x, now), 0)
				n.mu.Lock()
				x.Msg = id
				x.dirty = false
				n.incDirty = true
				n.mu.Unlock()
				if x.Server != "" && n.m != nil {
					n.m.event(x.Server, "notify", "info", "в Telegram: "+x.Title)
				}
			})
		}
	}
	// старые решённые — забываем
	keep := n.incs[:0]
	for _, inc := range n.incs {
		if inc.State == "resolved" && now.Sub(time.UnixMilli(inc.End)) > incKeep {
			n.incDirty = true
			continue
		}
		keep = append(keep, inc)
	}
	n.incs = keep
	if len(n.incs) > 2000 {
		n.incs = n.incs[len(n.incs)-2000:]
	}
	for k, t := range n.keyMute {
		if t < ms {
			delete(n.keyMute, k)
		}
	}
	n.mu.Unlock()
	for _, j := range jobs {
		j()
	}
	n.mu.Lock()
	if n.incDirty {
		n.incDirty = false
		n.saveState()
	}
	n.mu.Unlock()
}

// Incidents — для страницы событий: открытые и решённые за 7 дней
func (n *Notifier) Incidents() map[string]any {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := time.Now()
	open, recent := []Incident{}, []Incident{}
	for i := len(n.incs) - 1; i >= 0; i-- {
		x := *n.incs[i]
		x.Text = ""
		if x.Muted < now.UnixMilli() {
			if t := n.keyMute[x.Key]; t > now.UnixMilli() {
				x.Muted = t
			}
		}
		if x.State == "resolved" {
			if now.Sub(time.UnixMilli(x.End)) < 7*24*time.Hour && len(recent) < 200 {
				recent = append(recent, x)
			}
			continue
		}
		open = append(open, x)
	}
	return map[string]any{"open": open, "recent": recent}
}

// incAction — принять / заглушить / снять заглушку (из интерфейса или Telegram)
func (n *Notifier) incAction(id, act string, minutes int) (*Incident, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	inc := n.incByID(id)
	if inc == nil {
		return nil, fmt.Errorf("инцидент не найден")
	}
	now := time.Now()
	switch act {
	case "ack":
		if inc.Ack == 0 {
			inc.Ack = now.UnixMilli()
			inc.note(now, "принято")
		}
	case "mute":
		if minutes <= 0 {
			minutes = 60
		}
		until := now.Add(time.Duration(minutes) * time.Minute).UnixMilli()
		inc.Muted = until
		if n.keyMute == nil {
			n.keyMute = map[string]int64{}
		}
		n.keyMute[inc.Key] = until // и повторы этой же проблемы
		inc.note(now, "заглушено до "+time.UnixMilli(until).Format("15:04 02.01"))
	case "unmute":
		inc.Muted = 0
		delete(n.keyMute, inc.Key)
		inc.note(now, "заглушка снята")
	case "ignore":
		k := inc.ignoreSpec()
		if k == "" {
			return nil, fmt.Errorf("за этим нельзя перестать следить")
		}
		if !slices.Contains(n.set.Ignore, k) {
			n.set.Ignore = append(n.set.Ignore, k)
			n.saveSettings()
		}
		inc.State, inc.End, inc.CalmAt = "resolved", now.UnixMilli(), now.UnixMilli()
		inc.note(now, "больше не слежу")
		delete(n.alerts, strings.TrimPrefix(inc.Key, "alert:"))
	default:
		return nil, fmt.Errorf("неизвестное действие")
	}
	n.incDirty = true
	return inc, nil
}

func htmlE(s string) string { return html.EscapeString(s) }

// refreshMsg — поправить сообщение инцидента в Telegram (после действия из интерфейса хаба)
func (n *Notifier) refreshMsg(id string) {
	now := time.Now()
	n.mu.Lock()
	inc := n.incByID(id)
	if inc == nil || inc.Msg <= 0 || inc.Shared || n.sendFn != nil {
		if inc != nil {
			n.saveState()
		}
		n.mu.Unlock()
		return
	}
	cp := *inc
	inc.dirty = false
	n.saveState()
	n.mu.Unlock()
	n.tgEdit(cp.Msg, cp.incMsg(now), n.incKeyboard(&cp, now))
}

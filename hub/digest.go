package main

// Сводка в Telegram раз в день: доступность за вчера, инциденты, трафик и лимиты тарифов,
// сертификаты, блокировки, скорость и изменения на серверах. Приходит в заданное время;
// если хаб в это время был выключен — после включения (в тот же день).

import (
	"fmt"
	"html"
	"sort"
	"strings"
	"time"
)

func (n *Notifier) digestTick(now time.Time) {
	n.mu.Lock()
	set := n.set
	last := n.digestLast
	n.mu.Unlock()
	if !set.Enabled || set.Token == "" || set.ChatID == "" || set.Digest == "" {
		return
	}
	at, err := time.ParseInLocation("15:04", set.Digest, now.Location())
	if err != nil {
		return
	}
	due := time.Date(now.Year(), now.Month(), now.Day(), at.Hour(), at.Minute(), 0, 0, now.Location())
	if now.Before(due) || last >= due.UnixMilli() || now.Hour() >= 23 {
		return
	}
	n.mu.Lock()
	n.digestLast = now.UnixMilli()
	n.saveState()
	n.mu.Unlock()
	n.tgSend(n.digestText(now), nil, 0)
}

func (n *Notifier) digestText(now time.Time) string {
	m := n.m
	y0 := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -1)
	y1 := y0.AddDate(0, 0, 1)
	yKey := y0.Format("2006-01-02")
	months := []string{"января", "февраля", "марта", "апреля", "мая", "июня", "июля", "августа", "сентября", "октября", "ноября", "декабря"}
	var b strings.Builder
	fmt.Fprintf(&b, "<b>Сводка за %d %s</b>", y0.Day(), months[y0.Month()-1])
	sec := func(title string, lines []string) {
		if len(lines) > 0 {
			b.WriteString("\n\n<b>" + title + "</b>\n" + strings.Join(lines, "\n"))
		}
	}
	st := n.statuses()
	name := map[string]string{}
	for _, s := range st {
		name[s.ID] = s.Name
	}

	// доступность за вчера
	var upl []string
	allUp, total := true, 0
	for _, u := range m.Uptime(2, now) {
		if len(u.Days) == 0 || u.Days[0].Pct < 0 {
			continue
		}
		total++
		if p := u.Days[0].Pct; p < 99.95 {
			allUp = false
			upl = append(upl, fmt.Sprintf("%s — %.1f%% (не работал ~%s)", html.EscapeString(u.Name), p, fDurShort(time.Duration((100-p)/100*1440)*time.Minute)))
		}
	}
	if allUp && total > 0 {
		upl = []string{fmt.Sprintf("все %d работали весь день", total)}
	}
	sec("Доступность", upl)

	// инциденты
	n.mu.Lock()
	newN, resolved := 0, 0
	var open []string
	for _, x := range n.incs {
		if x.Start >= y0.UnixMilli() && x.Start < y1.UnixMilli() {
			newN++
		}
		if x.State == "resolved" && x.End >= y0.UnixMilli() && x.End < y1.UnixMilli() {
			resolved++
		}
		if x.State != "resolved" {
			open = append(open, "• "+x.Text+" <i>("+fDurShort(now.Sub(time.UnixMilli(x.Start)))+")</i>")
		}
	}
	n.mu.Unlock()
	var il []string
	if newN+resolved+len(open) == 0 {
		il = []string{"не было"}
	} else {
		il = append(il, fmt.Sprintf("новых %d, решено %d, открыто сейчас %d", newN, resolved, len(open)))
		if len(open) > 6 {
			open = append(open[:6], fmt.Sprintf("… и ещё %d — /incidents", len(open)-6))
		}
		il = append(il, open...)
	}
	sec("Инциденты", il)

	// трафик за вчера и лимиты
	type tr struct {
		name   string
		rx, tx uint64
	}
	var trs []tr
	var sumRx, sumTx uint64
	var lim []string
	for _, s := range st {
		sm := m.metrics.get(s.ID)
		sm.mu.Lock()
		d := sm.Days[yKey]
		sm.mu.Unlock()
		if d[0]+d[1] > 0 {
			trs = append(trs, tr{s.Name, d[0], d[1]})
			sumRx += d[0]
			sumTx += d[1]
		}
		if t := s.Traffic; t != nil && t.Limit > 0 && (t.Pct >= 70 || t.RunsOut != "") {
			l := fmt.Sprintf("%s — %.0f%% лимита", html.EscapeString(s.Name), t.Pct)
			if t.RunsOut != "" {
				l += ", при текущем темпе кончится " + t.RunsOut
			}
			lim = append(lim, l)
		}
	}
	sort.Slice(trs, func(i, j int) bool { return trs[i].rx+trs[i].tx > trs[j].rx+trs[j].tx })
	var tl []string
	if len(trs) > 0 {
		tl = append(tl, fmt.Sprintf("всего ↓ %s ↑ %s", fBytes(sumRx), fBytes(sumTx)))
		for i, x := range trs {
			if i == 3 {
				break
			}
			tl = append(tl, fmt.Sprintf("%s — %s", html.EscapeString(x.name), fBytes(x.rx+x.tx)))
		}
	}
	tl = append(tl, lim...)
	sec("Трафик", tl)

	// сертификаты
	var cl []string
	for _, s := range st {
		if x := s.Sum; x != nil && x.CertDays != nil && *x.CertDays < 14 && x.CertWarn > 0 && !ignoreKey(s.ID+":cert:"+firstName(x.CertName)) {
			if *x.CertDays < 0 {
				cl = append(cl, fmt.Sprintf("%s: %s истёк %d дн. назад", html.EscapeString(s.Name), html.EscapeString(firstName(x.CertName)), -*x.CertDays))
			} else {
				cl = append(cl, fmt.Sprintf("%s: %s — осталось %d дн.", html.EscapeString(s.Name), html.EscapeString(firstName(x.CertName)), *x.CertDays))
			}
		}
	}
	sec("Сертификаты", cl)
	var fl []string
	for _, x := range st {
		if x.Sum == nil {
			continue
		}
		for _, f := range m.forecast(x.ID, x.Sum.NumCPU) {
			fl = append(fl, "• "+html.EscapeString(x.Name)+": "+html.EscapeString(f.Text))
		}
	}
	sec("Прогнозы", fl)

	// скорость: замирания и медленные пары
	if speeds != nil {
		speeds.mu.Lock()
		var sl []string
		for src, row := range speeds.Cells {
			for dst, r := range row {
				from := name[src]
				if src == "hub" {
					from = "этот компьютер"
				}
				switch {
				case r.StallAt > 0:
					sl = append(sl, fmt.Sprintf("%s → %s: поток замирает после %s", html.EscapeString(from), html.EscapeString(name[dst]), fBytes(uint64(r.StallAt))))
				case r.Err == "" && r.Mbps > 0 && r.Mbps < 5:
					sl = append(sl, fmt.Sprintf("%s → %s: %.1f Мбит/с", html.EscapeString(from), html.EscapeString(name[dst]), r.Mbps))
				}
			}
		}
		speeds.mu.Unlock()
		sort.Strings(sl)
		if len(sl) > 6 {
			sl = append(sl[:6], fmt.Sprintf("… и ещё %d", len(sl)-6))
		}
		sec("Скорость", sl)
	}

	// изменения на серверах (по снимкам) за вчера
	var chl []string
	if m.events != nil {
		for _, s := range st {
			c, alerts := 0, 0
			for _, e := range m.events.list(s.ID, 3000) {
				if e.T >= y0.UnixMilli() && e.T < y1.UnixMilli() && e.Kind == "change" {
					c++
					if e.Level == "warn" || e.Level == "err" {
						alerts++
					}
				}
			}
			if c > 0 {
				l := fmt.Sprintf("%s — %d", html.EscapeString(s.Name), c)
				if alerts > 0 {
					l += fmt.Sprintf(", из них важных %d", alerts)
				}
				chl = append(chl, l)
			}
		}
	}
	sec("Изменения на серверах", chl)
	return b.String()
}

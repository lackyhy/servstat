package main

// Доступность серверов по дням. Простой — промежуток без данных агента дольше 5 минут
// (минутные точки агент пишет и тогда, когда хаб выключен; хаб дописывает их себе).
// Короткие пропуски (перезапуск хаба или агента, обновление) простоем не считаются.
// Часы, за которые есть часовые данные, — сервер работал, даже если минутных нет
// (хаб был выключен дольше суток, а минутные агент хранит только сутки).
// До первой точки — «нет данных».

import (
	"sort"
	"time"
)

type UptimeDay struct {
	D   string  `json:"d"`
	Pct float64 `json:"pct"` // -1 — нет данных
}

type UptimeSrv struct {
	ID    string      `json:"id"`
	Name  string      `json:"name"`
	State string      `json:"state"`
	CC    string      `json:"cc,omitempty"`
	Pct   float64     `json:"pct"` // за период; -1 — нет данных
	Days  []UptimeDay `json:"days"`
	Down  int         `json:"down"` // минут простоя за период
}

const upGap = 5 * 60e3 // мс: пропуск короче — не простой

type span struct{ a, b int64 }

// downSpans — промежутки простоя по точкам (мс): пропуски дольше upGap, без часов, где агент работал
func downSpans(mins, hours []int64, now int64, online bool) (spans []span, first int64) {
	sort.Slice(mins, func(i, j int) bool { return mins[i] < mins[j] })
	sort.Slice(hours, func(i, j int) bool { return hours[i] < hours[j] })
	alive := map[int64]bool{}
	for _, h := range hours {
		alive[h] = true
	}
	if len(mins) > 0 {
		first = mins[0]
	}
	if len(hours) > 0 && (first == 0 || hours[0] < first) {
		first = hours[0]
	}
	cut := func(a, b int64) { // убрать из [a,b) часы с данными
		for t := a; t < b; {
			h := time.UnixMilli(t).Truncate(time.Hour).UnixMilli()
			e := min(b, h+3600e3)
			if !alive[h] {
				if n := len(spans); n > 0 && spans[n-1].b == t {
					spans[n-1].b = e
				} else {
					spans = append(spans, span{t, e})
				}
			}
			t = e
		}
	}
	// до первой минутной точки — по часовым: пропуск больше 2 часов
	if len(mins) > 0 {
		for i := 1; i < len(hours) && hours[i] < mins[0]; i++ {
			if hours[i]-hours[i-1] > 2*3600e3 {
				spans = append(spans, span{hours[i-1] + 3600e3, hours[i]})
			}
		}
	}
	for i := 1; i < len(mins); i++ {
		if d := mins[i] - mins[i-1]; d > upGap {
			cut(mins[i-1]+60e3, mins[i])
		}
	}
	// сейчас без связи дольше 5 минут, а хаб работает
	if len(mins) > 0 && !online && now-mins[len(mins)-1] > upGap {
		cut(mins[len(mins)-1]+60e3, now)
	}
	return spans, first
}

func (m *Manager) Uptime(days int, now time.Time) []UptimeSrv {
	if days <= 0 || days > 90 {
		days = 30
	}
	av := agentVersion()
	var out []UptimeSrv
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	for _, s := range m.store.List() {
		if s.Disabled {
			continue
		}
		u := UptimeSrv{ID: s.ID, Name: s.Name, Pct: -1}
		online := true
		if n := m.node(s.ID); n != nil {
			u.State = n.Status(s, av).State
			online = u.State == "online" || u.State == "connecting" || u.State == "busy"
		}
		if g := m.geo.get(s.ID); g != nil {
			u.CC = g.CC
		}
		sm := m.metrics.get(s.ID)
		sm.mu.Lock()
		mins := make([]int64, 0, len(sm.Min)+1)
		for _, p := range sm.Min {
			mins = append(mins, int64(p[0]))
		}
		if sm.am.n > 0 {
			mins = append(mins, sm.am.start)
		}
		hours := make([]int64, 0, len(sm.Hour)+1)
		for _, p := range sm.Hour {
			hours = append(hours, int64(p[0]))
		}
		if sm.ah.n > 0 {
			hours = append(hours, sm.ah.start)
		}
		sm.mu.Unlock()
		spans, first := downSpans(mins, hours, now.UnixMilli(), online)
		var sumDown, sumAll float64
		for i := days - 1; i >= 0; i-- {
			d0 := today.AddDate(0, 0, -i)
			from, to := d0.UnixMilli(), min(d0.AddDate(0, 0, 1).UnixMilli(), now.UnixMilli())
			day := UptimeDay{D: d0.Format("2006-01-02"), Pct: -1}
			if first == 0 || first >= to {
				u.Days = append(u.Days, day)
				continue
			}
			from = max(from, first)
			var down int64
			for _, sp := range spans {
				if a, b := max(sp.a, from), min(sp.b, to); b > a {
					down += b - a
				}
			}
			all := float64(to - from)
			if all < 60e3 {
				u.Days = append(u.Days, day)
				continue
			}
			day.Pct = 100 - float64(down)/all*100
			sumDown += float64(down)
			sumAll += all
			u.Days = append(u.Days, day)
		}
		if sumAll > 0 {
			u.Pct = 100 - sumDown/sumAll*100
			u.Down = int(sumDown / 60e3)
		}
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

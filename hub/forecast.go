package main

// Прогнозы по истории хаба (часовые точки): когда заполнится диск, растёт ли память ровно и без
// откатов (похоже на утечку), выросла ли нагрузка. Прямая по методу наименьших квадратов; прогноз
// показывается, только если точки хорошо ложатся на прямую — иначе это шум, а не тренд.

import (
	"fmt"
	"math"
	"sync"
	"time"
)

type Forecast struct {
	Kind  string  `json:"kind"`  // disk, mem, load
	Text  string  `json:"text"`  // для карточки и Telegram
	Days  float64 `json:"days"`  // через сколько дней упрётся в 100% (для load — 0)
	Level string  `json:"level"` // warn — скоро (до 7 дней), info — заранее
	Rate  float64 `json:"rate"`  // в сутки: % для диска и памяти
}

const (
	fcHorizon = 21.0 // дней: дальше — не предупреждаем
	fcMinSpan = 3.0  // дней истории как минимум
)

// linFit — прямая y = a + b·x и R² (насколько точки на ней лежат)
func linFit(xs, ys []float64) (a, b, r2 float64) {
	n := float64(len(xs))
	if n < 3 {
		return 0, 0, 0
	}
	var sx, sy, sxx, sxy, syy float64
	for i := range xs {
		sx += xs[i]
		sy += ys[i]
		sxx += xs[i] * xs[i]
		sxy += xs[i] * ys[i]
		syy += ys[i] * ys[i]
	}
	d := n*sxx - sx*sx
	if d == 0 {
		return sy / n, 0, 0
	}
	b = (n*sxy - sx*sy) / d
	a = (sy - b*sx) / n
	vy := n*syy - sy*sy
	if vy <= 0 {
		return a, b, 0
	}
	r := (n*sxy - sx*sy) / math.Sqrt(d*vy)
	return a, b, r * r
}

// fcSeries — значения метрики idx за последние days дней: x — дни от now (отрицательные)
func fcSeries(hour []mpt, idx int, now time.Time, days float64) (xs, ys []float64) {
	from := now.Add(-time.Duration(days * 24 * float64(time.Hour))).UnixMilli()
	for _, p := range hour {
		if int64(p[0]) < from {
			continue
		}
		xs = append(xs, (p[0]-float64(now.UnixMilli()))/86400e3)
		ys = append(ys, p[idx])
	}
	return
}

func fcDate(now time.Time, days float64) string {
	return now.Add(time.Duration(days * 24 * float64(time.Hour))).Format("02.01")
}

// forecasts — прогнозы по часовым точкам сервера
func forecasts(hour []mpt, now time.Time, numCPU int) []Forecast {
	var out []Forecast
	// диск: прямая за 14 дней, но не дольше, чем есть история
	if xs, ys := fcSeries(hour, 5, now, 14); len(xs) >= 48 && -xs[0] >= fcMinSpan {
		a, b, r2 := linFit(xs, ys)
		cur := ys[len(ys)-1]
		if b >= 0.2 && r2 >= 0.6 && cur < 99 && a > 0 {
			days := (100 - cur) / b
			if days <= fcHorizon {
				lv := "info"
				if days <= 7 {
					lv = "warn"
				}
				out = append(out, Forecast{Kind: "disk", Days: days, Level: lv, Rate: b,
					Text: fmt.Sprintf("диск заполнится через ~%s (к %s): сейчас %.0f%%, +%.1f%% в сутки", fDays(days), fcDate(now, days), cur, b)})
			}
		}
	}
	// память: ровный рост за 7 дней без откатов — похоже на утечку
	if xs, ys := fcSeries(hour, 2, now, 7); len(xs) >= 48 && -xs[0] >= fcMinSpan {
		_, b, r2 := linFit(xs, ys)
		cur := ys[len(ys)-1]
		if b >= 1 && r2 >= 0.8 && cur < 99 {
			days := (100 - cur) / b
			if days <= fcHorizon {
				lv := "info"
				if days <= 5 {
					lv = "warn"
				}
				out = append(out, Forecast{Kind: "mem", Days: days, Level: lv, Rate: b,
					Text: fmt.Sprintf("память растёт без откатов, +%.1f%% в сутки — похоже на утечку; кончится через ~%s (к %s)", b, fDays(days), fcDate(now, days))})
			}
		}
	}
	// нагрузка: средний LA за 3 дня против 4–14 дней назад
	if numCPU > 0 {
		var rs, rn, ps, pn float64
		for _, p := range hour {
			age := float64(now.UnixMilli()-int64(p[0])) / 86400e3
			switch {
			case age < 0 || age > 14:
			case age <= 3:
				rs, rn = rs+p[6], rn+1
			default:
				ps, pn = ps+p[6], pn+1
			}
		}
		if rn >= 48 && pn >= 72 {
			rec, prev := rs/rn, ps/pn
			if rec >= prev*1.8 && rec >= float64(numCPU)*0.5 && rec-prev >= 0.3 {
				out = append(out, Forecast{Kind: "load", Level: "info", Rate: rec / math.Max(prev, 0.01),
					Text: fmt.Sprintf("нагрузка выросла: LA в среднем %.2f за 3 дня против %.2f раньше (ядер %d)", rec, prev, numCPU)})
			}
		}
	}
	return out
}

func fDays(d float64) string {
	switch {
	case d < 1:
		return fmt.Sprintf("%.0f ч", math.Max(1, d*24))
	case d < 2:
		return "сутки"
	}
	return fmt.Sprintf("%.0f дн.", d)
}

// кэш прогнозов: считаются не чаще раза в 15 минут
type fcCache struct {
	mu sync.Mutex
	at map[string]time.Time
	v  map[string][]Forecast
}

var fcc = &fcCache{at: map[string]time.Time{}, v: map[string][]Forecast{}}

func (m *Manager) forecast(id string, numCPU int) []Forecast {
	fcc.mu.Lock()
	defer fcc.mu.Unlock()
	if time.Since(fcc.at[id]) < 15*time.Minute {
		return fcc.v[id]
	}
	sm := m.metrics.get(id)
	sm.mu.Lock()
	hour := append([]mpt(nil), sm.Hour...)
	sm.mu.Unlock()
	f := forecasts(hour, time.Now(), numCPU)
	fcc.at[id], fcc.v[id] = time.Now(), f
	return f
}

package main

// Трафик за расчётный период тарифа VPS: сколько израсходовано, прогноз и когда кончится лимит.
// Агент присылает байты по дням (в часовом поясе сервера), хаб считает по настройкам сервера.

import (
	"fmt"
	"time"
)

type DayUsage struct {
	D  string `json:"d"`
	Rx uint64 `json:"rx"`
	Tx uint64 `json:"tx"`
}

type TrafficSum struct {
	Mode      string     `json:"mode"`
	Used      uint64     `json:"used"`
	Rx        uint64     `json:"rx"`
	Tx        uint64     `json:"tx"`
	Today     uint64     `json:"today"`
	Limit     uint64     `json:"limit,omitempty"`
	Pct       float64    `json:"pct,omitempty"`
	Start     string     `json:"start"` // первый день периода
	End       string     `json:"end"`   // день сброса (следующий период)
	Projected uint64     `json:"projected"`
	RunsOut   string     `json:"runsOut,omitempty"` // дата, когда при текущем темпе кончится лимит (если раньше сброса)
	Partial   string     `json:"partial,omitempty"` // учёт начался позже начала периода — с этой даты
	Days      []DayUsage `json:"days,omitempty"`
}

func clampDay(y int, m time.Month, d int) time.Time {
	last := time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
	return time.Date(y, m, min(d, last), 0, 0, 0, 0, time.UTC)
}

func trafficPeriod(today time.Time, resetDay int) (start, end time.Time) {
	if resetDay <= 0 {
		resetDay = 1
	}
	start = clampDay(today.Year(), today.Month(), resetDay)
	if start.After(today) {
		start = clampDay(today.Year(), today.Month()-1, resetDay)
	}
	end = clampDay(start.Year(), start.Month()+1, resetDay)
	return
}

func trafficSummary(s Server, days []DayUsage, now time.Time) *TrafficSum {
	if len(days) == 0 {
		return nil
	}
	todayS := days[len(days)-1].D
	today, err := time.Parse("2006-01-02", todayS)
	if err != nil {
		return nil
	}
	start, end := trafficPeriod(today, s.TrafficResetDay)
	ts := &TrafficSum{Mode: s.TrafficMode, Start: start.Format("2006-01-02"), End: end.Format("2006-01-02")}
	if ts.Mode == "" {
		ts.Mode = "sum"
	}
	for _, d := range days {
		if d.D >= ts.Start && d.D < ts.End {
			ts.Rx += d.Rx
			ts.Tx += d.Tx
			ts.Days = append(ts.Days, d)
		}
	}
	last := days[len(days)-1]
	measure := func(rx, tx uint64) uint64 {
		switch ts.Mode {
		case "out":
			return tx
		case "in":
			return rx
		case "max":
			return max(rx, tx)
		}
		return rx + tx
	}
	ts.Used = measure(ts.Rx, ts.Tx)
	ts.Today = measure(last.Rx, last.Tx)
	if first := days[0].D; first > ts.Start {
		ts.Partial = first
	}
	// темп: израсходованное делим на прошедшее время периода (сегодняшний день — по часам)
	from := start
	if ts.Partial != "" {
		from, _ = time.Parse("2006-01-02", ts.Partial)
	}
	frac := float64(now.Hour()*3600+now.Minute()*60+now.Second()) / 86400
	elapsed := today.Sub(from).Hours()/24 + max(frac, 0.05)
	total := end.Sub(start).Hours() / 24
	if elapsed > 0 {
		rate := float64(ts.Used) / elapsed // байт в сутки
		ts.Projected = uint64(float64(ts.Used) + rate*(total-today.Sub(start).Hours()/24-frac))
		if s.TrafficLimitGB > 0 && rate > 0 {
			ts.Limit = uint64(s.TrafficLimitGB * 1e9)
			ts.Pct = float64(ts.Used) / float64(ts.Limit) * 100
			if ts.Used < ts.Limit {
				left := float64(ts.Limit-ts.Used) / rate // суток до исчерпания
				out := today.Add(time.Duration((frac + left) * 24 * float64(time.Hour)))
				if out.Before(end) {
					ts.RunsOut = out.Format("2006-01-02")
				}
			} else {
				ts.RunsOut = todayS
			}
		}
	}
	if s.TrafficLimitGB > 0 && ts.Limit == 0 {
		ts.Limit = uint64(s.TrafficLimitGB * 1e9)
		ts.Pct = float64(ts.Used) / float64(ts.Limit) * 100
	}
	return ts
}

func fBytes(b uint64) string {
	f := float64(b)
	u := []string{"Б", "КБ", "МБ", "ГБ", "ТБ"}
	i := 0
	for f >= 1000 && i < len(u)-1 {
		f /= 1000
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d %s", b, u[0])
	}
	return fmt.Sprintf("%.1f %s", f, u[i])
}

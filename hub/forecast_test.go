package main

import (
	"math"
	"strings"
	"testing"
	"time"
)

func fcHours(now time.Time, days int, f func(age float64, i int) (mem, disk, load float64)) []mpt {
	var out []mpt
	n := days * 24
	for i := 0; i < n; i++ {
		t := now.Add(-time.Duration(n-i) * time.Hour)
		age := float64(n-i) / 24
		mem, disk, load := f(age, i)
		out = append(out, mpt{float64(t.UnixMilli()), 10, mem, 0, 0, disk, load})
	}
	return out
}

func TestForecastDisk(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	// диск растёт на 2% в сутки с небольшим шумом, сейчас ~80% — заполнится примерно через 10 дней
	h := fcHours(now, 10, func(age float64, i int) (float64, float64, float64) {
		return 40, 80 - 2*age + float64(i%3)*0.1, 0.2
	})
	f := forecasts(h, now, 2)
	if len(f) != 1 || f[0].Kind != "disk" {
		t.Fatalf("ждали прогноз диска, получили %+v", f)
	}
	if math.Abs(f[0].Days-10) > 1 || f[0].Level != "info" || !strings.Contains(f[0].Text, "к 23.12") {
		t.Fatalf("прогноз неточный: %+v", f[0])
	}
}

func TestForecastNoise(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	// память пилой (кэш, перезапуски) и ровный диск — прогнозов нет
	h := fcHours(now, 10, func(age float64, i int) (float64, float64, float64) {
		return 30 + float64(i%48), 55, 0.3
	})
	if f := forecasts(h, now, 2); len(f) != 0 {
		t.Fatalf("на шуме прогнозов быть не должно: %+v", f)
	}
	// мало истории — тоже нет
	short := fcHours(now, 2, func(age float64, i int) (float64, float64, float64) { return 40, 80 - 5*age, 0.2 })
	if f := forecasts(short, now, 2); len(f) != 0 {
		t.Fatalf("при 2 днях истории прогнозов быть не должно: %+v", f)
	}
}

func TestForecastMemLoad(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	h := fcHours(now, 10, func(age float64, i int) (float64, float64, float64) {
		load := 0.3
		if age <= 3 {
			load = 1.5
		}
		return 70 - 4*age, 50, load
	})
	kinds := map[string]Forecast{}
	for _, f := range forecasts(h, now, 2) {
		kinds[f.Kind] = f
	}
	if m, ok := kinds["mem"]; !ok || m.Level != "info" || math.Abs(m.Days-7.5) > 1 {
		t.Fatalf("ждали утечку памяти ~7.5 дн., получили %+v", kinds)
	}
	if _, ok := kinds["load"]; !ok {
		t.Fatalf("ждали рост нагрузки, получили %+v", kinds)
	}
}

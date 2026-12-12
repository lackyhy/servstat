package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"
)

// После перерыва хаб дописывает пропущенные минуты из истории агента, диск — последнее известное значение.
func TestBackfillGap(t *testing.T) {
	now := time.Now().Truncate(time.Minute)
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var pts []map[string]any
		for m := 120; m >= 1; m-- {
			pts = append(pts, map[string]any{"T": now.Add(-time.Duration(m) * time.Minute).UnixMilli(), "CPU": 50.0, "Mem": 40.0, "Rx": 1.0, "Tx": 2.0, "Load": 0.5})
		}
		json.NewEncoder(w).Encode(map[string]any{"points": pts})
	}))
	defer agent.Close()
	u, _ := url.Parse(agent.URL)
	port, _ := strconv.Atoi(u.Port())

	ms := newMetricStore(t.TempDir())
	s := ms.get("x")
	// у хаба: точки 2 часа назад и сейчас, между ними — 2 часа пусто
	s.Min = []mpt{{float64(now.Add(-121 * time.Minute).UnixMilli()), 10, 10, 0, 0, 77, 0}}
	s.Backfilled = true
	sum := &Summary{CPU: 5, DiskMax: 80}
	ms.feed("x", sum, now)
	if s.gap == 0 {
		t.Fatal("пропуск не замечен")
	}
	ms.backfillFrom("x", port)
	if s.gap != 0 {
		t.Fatal("пропуск не закрыт")
	}
	if len(s.Min) < 120 {
		t.Fatalf("минутных точек %d, ждали 121", len(s.Min))
	}
	for i := 1; i < len(s.Min); i++ {
		if s.Min[i][0] <= s.Min[i-1][0] {
			t.Fatal("минутные точки не по порядку или с повтором")
		}
	}
	if s.Min[5][5] != 77 {
		t.Fatalf("диск в дописанной точке %v, ждали 77", s.Min[5][5])
	}
	// повторный вызов ничего не дублирует
	n := len(s.Min)
	s.tried, s.gap = time.Time{}, 1
	ms.backfillFrom("x", port)
	if len(s.Min) != n {
		t.Fatalf("повтор добавил точки: %d → %d", n, len(s.Min))
	}
}

package main

import (
	"testing"
	"time"
)

// одиночный выброс (первый замер после переподключения) — не рекорд; держался два опроса — рекорд
func TestRecFeedSpike(t *testing.T) {
	recs.path, recs.m, recs.live, recs.prev = t.TempDir()+"/r.json", map[string]statRec{}, map[string]liveRate{}, map[string]sample{}
	defer func() { recs.path = "" }()
	t0 := time.Now()
	feed := func(id string, rx float64, d time.Duration) { recFeed(id, &Summary{Rx: rx, CPU: rx / 1e6}, t0.Add(d)) }
	feed("a", 100e6, 0) // первый после подключения — выброс
	feed("a", 1e6, 3*time.Second)
	feed("a", 1e6, 6*time.Second)
	if r := recs.m["net:a"]; r.V != 1e6 {
		t.Fatalf("выброс стал рекордом: %+v", r)
	}
	feed("a", 5e6, 9*time.Second)
	feed("a", 6e6, 12*time.Second)
	feed("b", 2e6, 12*time.Second)
	feed("b", 2e6, 13*time.Second)
	if r := recs.m["net:a"]; r.V != 5e6 {
		t.Fatalf("ждали 5 МБ/с (меньшее из двух), %+v", r)
	}
	if r := recs.m["total.net"]; r.V != 7e6 || r.N != 2 {
		t.Fatalf("сумма всех: %+v", r)
	}
}

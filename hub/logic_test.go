package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"
	"time"
)

func day(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }

func TestTrafficPeriod(t *testing.T) {
	cases := []struct {
		today      string
		reset      int
		start, end string
	}{
		{"2026-12-11", 0, "2026-12-01", "2027-01-01"},
		{"2026-12-11", 24, "2026-11-24", "2026-12-24"},
		{"2026-12-24", 24, "2026-12-24", "2027-01-24"},
		{"2026-02-28", 31, "2026-02-28", "2026-03-31"}, // 31-е в феврале — последний день месяца
		{"2026-03-15", 31, "2026-02-28", "2026-03-31"},
		{"2026-01-05", 10, "2025-12-10", "2026-01-10"}, // через границу года
	}
	for _, c := range cases {
		s, e := trafficPeriod(day(c.today), c.reset)
		if s.Format("2006-01-02") != c.start || e.Format("2006-01-02") != c.end {
			t.Errorf("сегодня %s, сброс %d: %s–%s, ждали %s–%s", c.today, c.reset, s.Format("2006-01-02"), e.Format("2006-01-02"), c.start, c.end)
		}
	}
}

func TestTrafficSummary(t *testing.T) {
	days := []DayUsage{}
	for d := 1; d <= 10; d++ { // 10 дней по 100 ГБ приёма и 50 ГБ отдачи
		days = append(days, DayUsage{D: day("2026-12-01").AddDate(0, 0, d-1).Format("2006-01-02"), Rx: 100e9, Tx: 50e9})
	}
	noon := time.Date(2026, 12, 10, 12, 0, 0, 0, time.Local)

	s := Server{TrafficLimitGB: 3000}
	ts := trafficSummary(s, days, noon)
	if ts.Used != 1500e9 || ts.Mode != "sum" || ts.Start != "2026-12-01" || ts.End != "2027-01-01" {
		t.Fatalf("sum: %+v", ts)
	}
	if ts.Pct < 49.9 || ts.Pct > 50.1 {
		t.Errorf("процент %.1f, ждали 50", ts.Pct)
	}
	// 150 ГБ/сутки, 3000 ГБ кончатся примерно на 20-й день
	if ts.RunsOut == "" || ts.RunsOut < "2026-12-19" || ts.RunsOut > "2026-12-21" {
		t.Errorf("кончится %q, ждали ~2026-12-20", ts.RunsOut)
	}

	ts = trafficSummary(Server{TrafficMode: "out"}, days, noon)
	if ts.Used != 500e9 || ts.Limit != 0 || ts.RunsOut != "" {
		t.Errorf("out без лимита: %+v", ts)
	}
	ts = trafficSummary(Server{TrafficMode: "max", TrafficLimitGB: 10000}, days, noon)
	if ts.Used != 1000e9 || ts.RunsOut != "" {
		t.Errorf("max: used %d runsOut %q", ts.Used, ts.RunsOut)
	}
	// учёт начался позже начала периода
	ts = trafficSummary(Server{TrafficResetDay: 24}, days, noon)
	if ts.Partial != "2026-12-01" || ts.Start != "2026-11-24" {
		t.Errorf("partial: %+v", ts)
	}
	if trafficSummary(s, nil, noon) != nil {
		t.Error("без данных должно быть nil")
	}
}

func TestBackupManifest(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range map[string]string{"etc/nginx/nginx.conf": "user www;", "etc/hosts": "127.0.0.1 localhost"} {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	mf, err := readManifest(buf.Bytes())
	if err != nil || len(mf) != 2 || mf[0].Path != "/etc/hosts" || mf[1].Size != 9 || mf[0].Hash == "" {
		t.Fatalf("manifest %+v, %v", mf, err)
	}
	if !validVer("20261211-153000") || validVer("../../etc/passwd") || validVer("2026121-1530000") {
		t.Error("validVer")
	}
}

func TestConnLogDedupe(t *testing.T) {
	var l connLog
	for i := 0; i < 5; i++ {
		l.add(lvlWarn, "agent", "опрос агента: connect refused 127.0.0.1:1950"+string(rune('0'+i)))
		l.add(lvlWarn, "ssh", "channel 3: open failed")
	}
	es := l.list(0)
	if len(es) != 2 || es[0].N != 5 || es[1].N != 5 {
		t.Fatalf("повторы не схлопнулись: %+v", es)
	}
	l.add(lvlInfo, "hub", "переподключение вручную")
	if len(l.list(0)) != 3 {
		t.Error("новая запись не добавилась")
	}
}

func TestShareCodeRoundTrip(t *testing.T) {
	s := Server{Name: "pl", Host: "root@1.2.3.4", Port: 8998, AgentPort: 9300, Tags: []string{"vpn"}, TrafficLimitGB: 3000, TrafficResetDay: 24, TrafficMode: "out"}
	c, err := decodeShareCode(shareCode(s))
	if err != nil || c.Host != s.Host || c.Port != 8998 || c.AgentPort != 0 || c.TrafficLimitGB != 3000 || c.TrafficMode != "out" {
		t.Fatalf("%+v %v", c, err)
	}
}

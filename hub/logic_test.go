package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"path/filepath"
	"strings"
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

func TestMetricStore(t *testing.T) {
	ms := newMetricStore(t.TempDir())
	base := time.Date(2026, 12, 10, 10, 0, 0, 0, time.Local)
	for i := 0; i < 3*60*20; i++ { // 3 часа опросов раз в 3 с
		ts := base.Add(time.Duration(i) * 3 * time.Second)
		ms.feed("a", &Summary{CPU: 50, Mem: 40, Rx: 1000, Tx: 500, DiskMax: 30,
			Usage: []DayUsage{{D: "2026-11-30", Rx: 1e9, Tx: 2e9}, {D: "2026-12-10", Rx: 3e9, Tx: 1e9}}}, ts)
	}
	s := ms.get("a")
	if len(s.Min) < 170 || len(s.Hour) < 2 {
		t.Fatalf("минут %d, часов %d", len(s.Min), len(s.Hour))
	}
	pts := ms.Series("a", "net", base.UnixMilli(), base.Add(3*time.Hour).UnixMilli(), 50)
	if len(pts) == 0 || len(pts) > 51 || pts[0][1] != 1500 {
		t.Fatalf("серия: %d точек, первая %v", len(pts), pts[0])
	}
	m := ms.Monthly("a")
	if m["2026-11"] != [2]uint64{1e9, 2e9} || m["2026-12"] != [2]uint64{3e9, 1e9} {
		t.Errorf("по месяцам: %v", m)
	}
	ms.saveAll()
	ms2 := newMetricStore(filepath.Dir(ms.dir))
	if len(ms2.get("a").Min) != len(s.Min) {
		t.Error("после сохранения и загрузки точки не совпали")
	}
}

func TestNotifyRules(t *testing.T) {
	n := newNotifier(&Manager{}, t.TempDir())
	var sent []string
	n.sendFn = func(_, _, text string) error { sent = append(sent, text); return nil }
	set := NotifySettings{Enabled: true, Token: "x", ChatID: "1", RepeatHours: 1, Resolved: true}
	t0 := time.Date(2026, 12, 12, 14, 0, 0, 0, time.Local)
	c := []cond{{key: "a:cpu", rule: "cpu", text: "a: CPU 95%", sustain: 5 * time.Minute}}
	n.apply(c, set, t0)
	n.apply(c, set, t0.Add(4*time.Minute))
	if len(sent) != 0 {
		t.Fatalf("сработало раньше порога: %v", sent)
	}
	n.apply(c, set, t0.Add(5*time.Minute))
	if len(sent) != 1 || !strings.Contains(sent[0], "CPU 95%") {
		t.Fatalf("не сработало после порога: %v", sent)
	}
	n.apply(c, set, t0.Add(30*time.Minute))
	if len(sent) != 1 {
		t.Fatal("повтор раньше часа")
	}
	n.apply(c, set, t0.Add(66*time.Minute))
	if len(sent) != 2 || !strings.Contains(sent[1], "Всё ещё") {
		t.Fatalf("нет напоминания: %v", sent)
	}
	n.apply(nil, set, t0.Add(70*time.Minute))
	if len(sent) != 2 {
		t.Fatalf("«в норме» раньше, чем проблема пропала на 5 минут: %v", sent[2:])
	}
	n.apply(nil, set, t0.Add(76*time.Minute))
	if len(sent) != 3 || !strings.Contains(sent[2], "Снова в норме") {
		t.Fatalf("нет «в норме»: %v", sent)
	}
	// короткий всплеск ниже порога — без сообщений ни о проблеме, ни о норме
	n.apply(c, set, t0.Add(80*time.Minute))
	n.apply(nil, set, t0.Add(81*time.Minute))
	if len(sent) != 3 {
		t.Fatalf("лишние сообщения: %v", sent[3:])
	}
	// тихие часы: обычное молчит, важное приходит
	set.QuietFrom, set.QuietTo = "23:00", "08:00"
	night := time.Date(2026, 12, 12, 2, 0, 0, 0, time.Local)
	n.apply([]cond{{key: "a:cpu2", rule: "cpu", text: "cpu"}, {key: "a:off", rule: "offline", text: "offline"}}, set, night)
	n.apply([]cond{{key: "a:cpu2", rule: "cpu", text: "cpu"}, {key: "a:off", rule: "offline", text: "offline"}}, set, night.Add(2*time.Minute)) // «нет связи» ждёт соседей 90 с
	if len(sent) != 4 || !strings.Contains(sent[3], "offline") || strings.Contains(sent[3], "cpu") {
		t.Fatalf("тихие часы: %v", sent[3:])
	}
	if !inQuiet("23:00", "08:00", night) || inQuiet("23:00", "08:00", t0) || !inQuiet("13:00", "15:00", t0) {
		t.Error("inQuiet")
	}
}

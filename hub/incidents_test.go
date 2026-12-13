package main

import (
	"strings"
	"testing"
	"time"
)

// флаппинг: возвраты — тот же инцидент; третий за час — одно «нестабильно»; решено после 30 минут тишины
func TestIncidentFlapping(t *testing.T) {
	n := newNotifier(&Manager{}, t.TempDir())
	var sent []string
	n.sendFn = func(_, _, text string) error { sent = append(sent, text); return nil }
	set := NotifySettings{Enabled: true, Token: "x", ChatID: "1", RepeatHours: 0, Resolved: true}
	t0 := time.Date(2026, 12, 12, 14, 0, 0, 0, time.Local)
	up := map[string]incSpec{"mesh:a>b": {server: "b", rule: "mesh", level: "warn", text: "<b>b</b>: блок"}}
	tick := func(active map[string]incSpec, d time.Duration) {
		n.syncIncidents("mesh", active, t0.Add(d))
		n.incTick(t0.Add(d), set)
	}
	tick(up, 0)
	if len(sent) != 1 {
		t.Fatalf("первое: %v", sent)
	}
	for i := 1; i <= 3; i++ { // пропадает на 2 минуты и возвращается
		tick(nil, time.Duration(i*10)*time.Minute)
		tick(up, time.Duration(i*10+2)*time.Minute)
	}
	if len(n.incs) != 1 || n.incs[0].Flaps != 3 || !n.incs[0].Unstable {
		t.Fatalf("инцидентов %d, %+v", len(n.incs), n.incs[0])
	}
	if len(sent) != 2 || !strings.Contains(sent[1], "Нестабильно") {
		t.Fatalf("ждали одно «нестабильно»: %q", sent)
	}
	tick(nil, 40*time.Minute)
	tick(nil, 50*time.Minute) // 10 минут тишины — у нестабильного мало
	if n.incs[0].State != "calming" || len(sent) != 2 {
		t.Fatalf("рано решён: %s %q", n.incs[0].State, sent)
	}
	tick(nil, 71*time.Minute)
	if n.incs[0].State != "resolved" || len(sent) != 3 || !strings.Contains(sent[2], "Снова в норме") {
		t.Fatalf("не решён: %s %q", n.incs[0].State, sent)
	}
	// заглушка: повтор той же проблемы молчит
	n.incAction(n.incs[0].ID, "mute", 600)
	tick(up, 200*time.Minute)
	if len(sent) != 3 {
		t.Fatalf("заглушено, а пришло: %q", sent[3:])
	}
}

// много проблем сразу — одно общее сообщение
func TestIncidentBurst(t *testing.T) {
	n := newNotifier(&Manager{}, t.TempDir())
	var sent []string
	n.sendFn = func(_, _, text string) error { sent = append(sent, text); return nil }
	set := NotifySettings{Enabled: true, Token: "x", ChatID: "1", Resolved: true}
	act := map[string]incSpec{}
	for _, s := range []string{"a", "b", "c", "d", "e", "f"} {
		act["alert:"+s+":offline"] = incSpec{server: s, rule: "offline", level: "err", text: s + ": нет связи", critical: true}
	}
	now := time.Now()
	n.syncIncidents("alert:", act, now)
	n.incTick(now, set)
	if len(sent) != 0 {
		t.Fatalf("«нет связи» ждёт соседей 90 с, а ушло: %q", sent)
	}
	n.incTick(now.Add(2*time.Minute), set)
	if len(sent) != 1 || !strings.Contains(sent[0], "Проблемы: 6") {
		t.Fatalf("%q", sent)
	}
}

// «не следить»: инцидент закрывается без «снова в норме», и сервис больше не тревога
func TestIncidentIgnore(t *testing.T) {
	n := newNotifier(&Manager{}, t.TempDir())
	ignoreKey = n.ignored
	defer func() { ignoreKey = func(string) bool { return false } }()
	var sent []string
	n.sendFn = func(_, _, text string) error { sent = append(sent, text); return nil }
	set := NotifySettings{Enabled: true, Token: "x", ChatID: "1", Resolved: true}
	n.set = set
	now := time.Now()
	n.apply([]cond{{key: "a:svc:networking.service", rule: "service", text: "a: упал networking"}}, set, now)
	if len(n.incs) != 1 || len(sent) != 1 {
		t.Fatalf("%d %q", len(n.incs), sent)
	}
	if _, err := n.incAction(n.incs[0].ID, "ignore", 0); err != nil {
		t.Fatal(err)
	}
	if !ignoreKey("a:svc:networking.service") || n.incs[0].State != "resolved" {
		t.Fatal("не записалось")
	}
	n.apply(nil, n.set, now.Add(10*time.Minute))
	if len(sent) != 1 {
		t.Fatalf("лишнее: %q", sent[1:])
	}
}

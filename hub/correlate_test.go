package main

import (
	"strings"
	"testing"
	"time"
)

func TestCorrelate(t *testing.T) {
	geo := map[string]*SrvGeo{
		"a": {CC: "DE", Country: "Германия", ISP: "Hoster A"}, "b": {CC: "DE", Country: "Германия", ISP: "Hoster A"},
		"c": {CC: "NL", Country: "Нидерланды", ISP: "Hoster B"}, "ru1": {CC: "RU", Country: "Россия", ISP: "R1"},
		"ru2": {CC: "RU", Country: "Россия", ISP: "R2"}, "fi": {CC: "FI", Country: "Финляндия", ISP: "F"},
	}
	g := func(id string) *SrvGeo { return geo[id] }
	off := func(id string) *Incident {
		return &Incident{Rule: "offline", Server: id, Text: id + ": нет связи"}
	}
	mesh := func(src, tgt string) *Incident {
		return &Incident{Rule: "mesh", Server: tgt, Text: tgt + " с " + src, Meta: map[string]string{"srcId": src, "src": src}}
	}
	// два сервера одного хостера — группа; третий другого хостера — отдельно
	gr, rest := correlate([]*Incident{off("a"), off("b"), off("c")}, g, 10)
	if len(gr) != 1 || len(gr[0].incs) != 2 || !strings.Contains(gr[0].cause, "Hoster A") || len(rest) != 1 {
		t.Fatalf("хостер: %+v rest=%d", gr, len(rest))
	}
	// почти все серверы у разных хостеров — этот компьютер
	gr, rest = correlate([]*Incident{off("a"), off("c"), off("fi")}, g, 4)
	if len(gr) != 1 || !strings.Contains(gr[0].cause, "этого компьютера") || len(rest) != 0 {
		t.Fatalf("компьютер: %+v rest=%d", gr, len(rest))
	}
	// блокировка с двух российских серверов — страна
	gr, rest = correlate([]*Incident{mesh("ru1", "a"), mesh("ru2", "c"), mesh("fi", "a")}, g, 10)
	if len(gr) != 1 || !strings.Contains(gr[0].cause, "Россия") || len(gr[0].incs) != 2 || len(rest) != 1 {
		t.Fatalf("страна: %+v rest=%d", gr, len(rest))
	}
	// с одного сервера не открываются многие — источник
	gr, _ = correlate([]*Incident{mesh("fi", "a"), mesh("fi", "c")}, g, 10)
	if len(gr) != 1 || !strings.Contains(gr[0].cause, "с сервера fi") {
		t.Fatalf("источник: %+v", gr)
	}
	// одиночные — без групп
	if gr, rest = correlate([]*Incident{off("a"), mesh("fi", "c")}, g, 10); len(gr) != 0 || len(rest) != 2 {
		t.Fatalf("одиночные: %+v", gr)
	}
}

// новые «нет связи» ждут 90 секунд, потом приходят одним сообщением на хостера
func TestIncHoldGroup(t *testing.T) {
	n := newNotifier(&Manager{}, t.TempDir())
	var sent []string
	n.sendFn = func(_, _, text string) error { sent = append(sent, text); return nil }
	set := NotifySettings{Enabled: true, Token: "x", ChatID: "1"}
	t0 := time.Now()
	act := map[string]incSpec{
		"alert:a:offline": {server: "a", rule: "offline", level: "err", text: "a: нет связи", critical: true},
		"alert:b:offline": {server: "b", rule: "offline", level: "err", text: "b: нет связи", critical: true},
	}
	n.syncIncidents("alert:", act, t0)
	n.incTick(t0.Add(30*time.Second), set)
	if len(sent) != 0 {
		t.Fatalf("до 90 с ничего не шлём, ушло: %v", sent)
	}
	n.incTick(t0.Add(100*time.Second), set)
	if len(sent) != 2 { // без хаба и гео группы нет — по одному
		t.Fatalf("после ожидания ждали 2 сообщения, ушло %d: %v", len(sent), sent)
	}
}

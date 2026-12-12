package main

import (
	"strings"
	"testing"
	"time"
)

func TestEventStore(t *testing.T) {
	d := t.TempDir()
	es := newEventStore(d)
	es.add("a", "link", "err", "нет связи")
	es.add("b", "cmd", "info", "выполнена команда: uptime")
	es.add("a", "link", "ok", "снова на связи")
	if l := es.list("a", 0); len(l) != 2 || l[1].Text != "снова на связи" {
		t.Fatalf("list a: %+v", l)
	}
	// перечитываем с диска
	es2 := newEventStore(d)
	all := es2.all([]string{"a", "b"}, 10)
	if len(all) != 3 || all[0].ID == "" {
		t.Fatalf("all: %+v", all)
	}
	for i := 1; i < len(all); i++ {
		if all[i].T > all[i-1].T {
			t.Fatal("общая лента должна идти от новых к старым")
		}
	}
	if l := es2.list("a", 1); len(l) != 1 || l[0].Text != "снова на связи" {
		t.Fatalf("limit: %+v", l)
	}
}

func TestPlainMsg(t *testing.T) {
	got := plainMsg("<b>pl</b>: упал сервис <code>nginx</code> &amp; ещё")
	if got != "упал сервис nginx & ещё" {
		t.Fatalf("plainMsg: %q", got)
	}
}

func TestListFiles(t *testing.T) {
	if listFiles(nil, "изменён", "изменено") != "" {
		t.Fatal("пустой список")
	}
	if got := listFiles([]string{"/etc/a"}, "изменён", "изменено"); got != "изменён: /etc/a; " {
		t.Fatalf("один: %q", got)
	}
	got := listFiles([]string{"1", "2", "3", "4", "5", "6", "7"}, "изменён", "изменено")
	if !strings.HasPrefix(got, "изменено 7: 1, 2, 3, 4, 5 и ещё 2") {
		t.Fatalf("много: %q", got)
	}
}

// после перезапуска хаба уже отправленная тревога не уходит повторно,
// а тревоги сервера, который ещё подключается, не «снимаются»
func TestNotifyStatePersists(t *testing.T) {
	d := t.TempDir()
	set := NotifySettings{Enabled: true, Token: "x", ChatID: "1", RepeatHours: 6, Resolved: true}
	t0 := time.Now()
	c := []cond{{key: "a:disk", rule: "disk", text: "a: диск 95%"}}
	var sent []string
	n := newNotifier(&Manager{}, d)
	n.sendFn = func(_, _, text string) error { sent = append(sent, text); return nil }
	n.apply(c, set, t0)
	if len(sent) != 1 {
		t.Fatalf("первое срабатывание: %v", sent)
	}
	n2 := newNotifier(&Manager{}, d)
	n2.sendFn = n.sendFn
	n2.hold = map[string]bool{"a": true}
	n2.apply(nil, set, t0.Add(time.Minute)) // сервер ещё подключается
	n2.hold = nil
	n2.apply(c, set, t0.Add(2*time.Minute))
	if len(sent) != 1 {
		t.Fatalf("после перезапуска ушло повторно: %v", sent)
	}
}

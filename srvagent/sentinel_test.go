package main

import (
	"net"
	"strings"
	"testing"
	"time"
)

// хаб пропал → сторож пишет о сервере, который перестал отвечать, и о его возвращении;
// хаб вернулся → журнал уходит хабу, сторож замолкает
func TestSentinelStep(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	var sent []string
	sentinelSendFn = func(c *SentinelCfg, text string) { sent = append(sent, text) }
	defer func() { sentinelSendFn = sentinelSend }()
	t0 := time.Now()
	sentinel.lastHub = t0
	sentinel.fails, sentinel.downAt, sentinel.away, sentinel.log = map[string]int{}, map[string]time.Time{}, false, nil
	sentinel.cfg = &SentinelCfg{Token: "t", Chat: "1", Self: "pl", AwayMin: 10, HubGone: true,
		Targets: []SentinelTarget{{ID: "x", Name: "X", Host: "127.0.0.1", Ports: []int{port}}}}
	defer func() { sentinel.cfg = nil }()

	sentinelStep(t0.Add(5*time.Minute), true) // хаб молчит 5 минут — ещё рано
	if len(sent) != 0 {
		t.Fatalf("рано: %v", sent)
	}
	sentinelStep(t0.Add(11*time.Minute), true) // хаб пропал, X отвечает
	if len(sent) != 1 || !strings.Contains(sent[0], "Хаб не на связи") {
		t.Fatalf("хаб пропал: %v", sent)
	}
	ln.Close() // X перестал отвечать
	sentinelStep(t0.Add(13*time.Minute), true)
	if len(sent) != 1 {
		t.Fatalf("одна неудача — ещё не тревога: %v", sent)
	}
	sentinelStep(t0.Add(15*time.Minute), true)
	if len(sent) != 2 || !strings.Contains(sent[1], "X</b>: не отвечает") {
		t.Fatalf("не отвечает: %v", sent)
	}
	sentinelStep(t0.Add(17*time.Minute), true) // повторно не пишет
	if len(sent) != 2 {
		t.Fatalf("повтор: %v", sent)
	}
	ln2, err := net.Listen("tcp", ln.Addr().String()) // X вернулся
	if err != nil {
		t.Skip("порт занят:", err)
	}
	defer ln2.Close()
	sentinelStep(t0.Add(19*time.Minute), true)
	if len(sent) != 3 || !strings.Contains(sent[2], "снова отвечает") {
		t.Fatalf("вернулся: %v", sent)
	}
	// хаб вернулся: журнал — хабу
	log := SentinelSet(*sentinel.cfg)
	if len(log) != 2 || !log[0].Down || log[1].Down {
		t.Fatalf("журнал: %+v", log)
	}
	sentinelStep(time.Now().Add(time.Minute), true)
	if len(sent) != 4 || !strings.Contains(sent[3], "Хаб снова на связи") {
		t.Fatalf("хаб вернулся: %v", sent)
	}
}

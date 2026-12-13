package main

import (
	"net/netip"
	"testing"
)

func TestRknCheck(t *testing.T) {
	rkn.Lock()
	rkn.ips = map[netip.Addr]bool{netip.MustParseAddr("203.0.113.7"): true}
	rkn.nets = []netip.Prefix{netip.MustParsePrefix("198.51.100.0/24")}
	rkn.Unlock()
	defer func() { rkn.Lock(); rkn.ips, rkn.nets = nil, nil; rkn.Unlock() }()
	got := rknCheck("x", []string{"203.0.113.7", "198.51.100.20", "192.0.2.1", "10.0.0.1", "203.0.113.7"})
	if len(got) != 2 || got[0] != "203.0.113.7" || got[1] != "198.51.100.20 в подсети 198.51.100.0/24" {
		t.Fatalf("%v", got)
	}
	if rknCheck("x", []string{"192.0.2.1"}) != nil {
		t.Fatal("чистый адрес попал в реестр")
	}
}

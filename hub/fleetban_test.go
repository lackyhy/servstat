package main

import "testing"

func TestFbanSkip(t *testing.T) {
	own := map[string]bool{"203.0.113.7": true}
	for ip, want := range map[string]bool{
		"203.0.113.7":   true,  // свой сервер
		"10.1.2.3":      true,  // частная сеть
		"192.168.0.5":   true,  // частная сеть
		"127.0.0.1":     true,  // loopback
		"not-an-ip":     true,  // мусор
		"198.51.100.20": false, // чужой адрес — банить
		"2001:db8::1":   false,
		"45.0.0.0/24":   false,
	} {
		if got := fbanSkip(ip, own); got != want {
			t.Errorf("fbanSkip(%s) = %v, want %v", ip, got, want)
		}
	}
}

func TestFbanJail(t *testing.T) {
	for j, want := range map[string]bool{"sshd": true, "sshd-ddos": true, "recidive": true, "3x-ipl": false, "nginx-http-auth": false} {
		if fbanJail(j) != want {
			t.Errorf("fbanJail(%s) != %v", j, want)
		}
	}
}

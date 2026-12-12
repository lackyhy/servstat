package main

import (
	"net/netip"
	"strings"
	"testing"
)

func rec(src, dst string, sp, dp uint16, proto uint8, dir uint8) *Rec {
	return &Rec{Proto: proto, Eth: 0x0800, Src: netip.MustParseAddr(src), Dst: netip.MustParseAddr(dst), SP: sp, DP: dp, Dir: dir, Len: 100}
}

func TestFilter(t *testing.T) {
	https := rec("10.0.0.5", "1.2.3.4", 50000, 443, 6, DirOut)
	https.SNI, https.L7, https.L7Short = "www.youtube.com", "tls", "TLS1.3 h2"
	dns := rec("10.0.0.5", "8.8.8.8", 40000, 53, 17, DirOut)
	dns.L7 = "dns"
	ssh := rec("5.6.7.8", "10.0.0.5", 33333, 22, 6, DirIn)
	ssh.Proc = "sshd"

	cases := []struct {
		f    string
		r    *Rec
		want bool
	}{
		{"tcp port 443", https, true},
		{"tcp port 443", dns, false},
		{"udp and port 53", dns, true},
		{"port 80,443,8000-8100", https, true},
		{"port 8000-8100", https, false},
		{"not host 1.2.3.4", https, false},
		{"host 8.8.8.8", dns, true},
		{"net 1.2.3.0/24", https, true},
		{"in and port 22", ssh, true},
		{"out and port 22", ssh, false},
		{"(tcp or udp) and !port 22", https, true},
		{"(tcp or udp) and !port 22", ssh, false},
		{"proc sshd", ssh, true},
		{"sni youtube", https, true},
		{"tls", https, true},
		{"dns", dns, true},
		{"youtube", https, true}, // нечёткий поиск по домену
		{"tls1.3", https, true},  // по описанию L7
		{"len > 1k", https, false},
	}
	for _, c := range cases {
		m, err := CompileFilter(c.f)
		if err != nil {
			t.Fatalf("%q: %v", c.f, err)
		}
		if got := m(c.r); got != c.want {
			t.Errorf("%q → %v, ждали %v", c.f, got, c.want)
		}
	}
	for _, bad := range []string{"port", "host 999.1.1.1", "(tcp", "len > abc"} {
		if _, err := CompileFilter(bad); err == nil {
			t.Errorf("%q должен давать ошибку", bad)
		}
	}
}

func TestNormText(t *testing.T) {
	for _, s := range []string{"HTTP/1.1", "http1/1", "http-1.1", "http 1 1"} {
		if normText(s) != "http11" {
			t.Errorf("normText(%q) = %q", s, normText(s))
		}
	}
}

func TestClassifyUnit(t *testing.T) {
	cases := []struct{ name, path, real, pkg, want string }{
		{"nginx", "/lib/systemd/system/nginx.service", "/lib/systemd/system/nginx.service", "nginx-common", "user"},
		{"docker", "/lib/systemd/system/docker.service", "/lib/systemd/system/docker.service", "docker-ce", "user"},
		{"fail2ban", "/lib/systemd/system/fail2ban.service", "/lib/systemd/system/fail2ban.service", "fail2ban", "user"},
		{"cron", "/lib/systemd/system/cron.service", "/lib/systemd/system/cron.service", "cron", "system"},
		{"cloud-init", "/lib/systemd/system/cloud-init.service", "/lib/systemd/system/cloud-init.service", "cloud-init", "system"},
		{"systemd-journald", "/lib/systemd/system/systemd-journald.service", "/lib/systemd/system/systemd-journald.service", "systemd", "system"},
		{"x-ui", "/etc/systemd/system/x-ui.service", "/etc/systemd/system/x-ui.service", "", "user"},
		{"srvagent", "/etc/systemd/system/srvagent.service", "/etc/systemd/system/srvagent.service", "", "user"},
		// синоним в /etc — ссылка на файл пакета: смотрим на настоящий файл
		{"syslog", "/etc/systemd/system/syslog.service", "/lib/systemd/system/rsyslog.service", "rsyslog", "system"},
		{"snap.lxd.activate", "/etc/systemd/system/snap.lxd.activate.service", "/etc/systemd/system/snap.lxd.activate.service", "", "system"},
		{"snap.cups.cupsd", "/etc/systemd/system/snap.cups.cupsd.service", "/etc/systemd/system/snap.cups.cupsd.service", "", "user"},
		{"pm2-root", "/etc/systemd/system/pm2-root.service", "/etc/systemd/system/pm2-root.service", "", "user"},
		{"mystery", "/lib/systemd/system/mystery.service", "/lib/systemd/system/mystery.service", "", "user"},
		{"systemd-fsck-root", "/run/systemd/generator/systemd-fsck-root.service", "", "", "system"},
		{"redis-server", "/lib/systemd/system/redis-server.service", "/lib/systemd/system/redis-server.service", "redis-server", "user"},
	}
	for _, c := range cases {
		if got := classifyUnit(c.name, c.path, c.real, c.pkg); got != c.want {
			t.Errorf("%s (%s, пакет %q) → %s, ждали %s", c.name, c.real, c.pkg, got, c.want)
		}
	}
}

func TestEphemeralUDP(t *testing.T) {
	s := &SockSnap{PortProc: map[uint32]PortOwner{}, ListenKeys: map[uint32]bool{}, PidListen: map[int][]string{}, PidConns: map[int]int{}, States: map[string]int{}}
	add := func(proto string, port, pid int) {
		s.Socks = append(s.Socks, Sock{Proto: proto, LPort: port, PID: pid, Listen: true, Public: true, State: "UNCONN"})
		key := portKey(17, uint16(port))
		s.ListenKeys[key] = true
		s.PortProc[key] = PortOwner{pid, "x"}
	}
	for p := 40000; p < 40010; p++ { // xray: много UDP-сеансов на эфемерных портах
		add("udp6", p, 100)
	}
	add("udp", 51820, 200) // одиночный сервис на высоком порту — WireGuard/hysteria
	add("udp", 443, 100)   // настоящий UDP-вход xray на низком порту
	markEphemeralUDP(s)
	pub := 0
	for _, k := range s.Socks {
		if k.Public {
			pub++
		}
	}
	if pub != 2 {
		t.Fatalf("открытых наружу %d, ждали 2 (51820 и 443)", pub)
	}
	if s.ListenKeys[portKey(17, 40003)] {
		t.Error("эфемерный порт остался в слушающих")
	}
}

func TestCovers(t *testing.T) {
	if !covers([]string{"a.com", "www.a.com"}, []string{"a.com"}) || covers([]string{"a.com"}, []string{"a.com", "b.com"}) || covers([]string{"a.com"}, nil) {
		t.Error("covers")
	}
}

func TestHistoryAccum(t *testing.T) {
	h := &LongHist{Xray: map[string]XrayDays{}}
	base := int64(1_800_000_000_000) // ровная минута не важна
	for i := 0; i < 90; i++ {        // 3 минуты по 2 с
		h.addSample(Sample{T: base + int64(i)*2000, CPU: float64(i % 10), Rx: 1000}, 100, 50)
	}
	if len(h.H1) < 2 {
		t.Fatalf("минутных точек %d, ждали хотя бы 2", len(h.H1))
	}
	var rx, tx uint64
	for _, d := range h.Usage {
		rx += d.Rx
		tx += d.Tx
	}
	if rx != 9000 || tx != 4500 {
		t.Errorf("трафик по дням %d/%d, ждали 9000/4500", rx, tx)
	}
	for _, p := range h.H1 {
		if p.CPUx < p.CPU {
			t.Errorf("пик меньше среднего: %+v", p)
		}
	}
}

func TestSoonDays(t *testing.T) {
	if soonDays([]string{"1.2.3.4"}) != 2 || soonDays([]string{"a.com", "1.2.3.4"}) != 14 || soonDays(nil) != 14 {
		t.Error("soonDays")
	}
}

func TestKeyFingerprint(t *testing.T) {
	fp, c, ok := keyFingerprint(`ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINBIPIIy9W9TAxGStrPqCevctnAiya2xf4irN+8VUH/G test@example`)
	if !ok || fp != "SHA256:pmOPFy38tonnLpWjHGN/iPjN2+0WmQG0rEgJINcE4Hk" || c != "test@example (ssh-ed25519)" {
		t.Fatalf("got %q %q %v", fp, c, ok)
	}
	fp2, c2, ok := keyFingerprint(`from="10.0.0.1",no-pty ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINBIPIIy9W9TAxGStrPqCevctnAiya2xf4irN+8VUH/G test@example`)
	if !ok || fp2 != fp || !strings.Contains(c2, "ограничениями") {
		t.Fatalf("с опциями: %q %q %v", fp2, c2, ok)
	}
	if _, _, ok := keyFingerprint("# comment"); ok {
		t.Fatal("комментарий")
	}
}

func TestSSHNorm(t *testing.T) {
	if sshNorm("without-password") != sshNorm("prohibit-password") || sshNorm("No") != "no" {
		t.Fatal("sshNorm")
	}
}

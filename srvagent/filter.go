package main

// Мини-язык фильтров в духе tcpdump:
//   tcp port 443 and not host 1.2.3.4
//   in and (port 80,443 or portrange 8000-9000)
//   remote net 10.0.0.0/8   src host ::1   proc nginx   len > 1k   syn and not ack
// Голые значения: IP → host, CIDR → net, число/диапазон/список → port.

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

type Rec struct {
	Proto      uint8
	Eth        uint16
	Src, Dst   netip.Addr
	SP, DP     uint16
	Len        uint64
	Dir        uint8
	If         string
	Flags      uint8
	LocalIsSrc bool
	Proc       string
	PID        int
	SNI        string // домен: SNI / HTTP Host / DNS-имя
	L7         string // tls, quic, http, h2c, dns, ssh
	L7Short    string // «TLS1.3 h2», «HTTP/1.1 GET 200», «DNS A»…
}

// normText приводит текст к виду для нечёткого поиска: http1/1 == HTTP/1.1 == http-1.1.
func normText(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '/', '.', '-', '_', ':':
			return -1
		}
		return r
	}, strings.ToLower(s))
}

type Matcher func(*Rec) bool

type fparser struct {
	toks []string
	pos  int
}

func CompileFilter(s string) (Matcher, error) {
	toks := lexFilter(s)
	if len(toks) == 0 {
		return nil, nil
	}
	p := &fparser{toks: toks}
	m, err := p.or()
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.toks) {
		return nil, fmt.Errorf("неожиданное %q", p.toks[p.pos])
	}
	return m, nil
}

func lexFilter(s string) []string {
	var out []string
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '(' || c == ')':
			out = append(out, string(c))
			i++
		case c == '&' && i+1 < len(s) && s[i+1] == '&':
			out = append(out, "and")
			i += 2
		case c == '|' && i+1 < len(s) && s[i+1] == '|':
			out = append(out, "or")
			i += 2
		case c == '!' && (i+1 >= len(s) || s[i+1] != '='):
			out = append(out, "not")
			i++
		case strings.IndexByte("<>=!", c) >= 0:
			j := i
			for j < len(s) && strings.IndexByte("<>=!", s[j]) >= 0 {
				j++
			}
			out = append(out, s[i:j])
			i = j
		default:
			j := i
			for j < len(s) && strings.IndexByte(" \t\r\n()<>=!&|", s[j]) < 0 {
				j++
			}
			out = append(out, s[i:j])
			i = j
		}
	}
	return out
}

func (p *fparser) peek() string {
	if p.pos < len(p.toks) {
		return strings.ToLower(p.toks[p.pos])
	}
	return ""
}

func (p *fparser) next() string {
	if p.pos < len(p.toks) {
		p.pos++
		return p.toks[p.pos-1]
	}
	return ""
}

func (p *fparser) or() (Matcher, error) {
	l, err := p.and()
	if err != nil {
		return nil, err
	}
	for p.peek() == "or" {
		p.next()
		r, err := p.and()
		if err != nil {
			return nil, err
		}
		a, b := l, r
		l = func(x *Rec) bool { return a(x) || b(x) }
	}
	return l, nil
}

func (p *fparser) and() (Matcher, error) {
	l, err := p.not()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t == "and" {
			p.next()
		} else if t == "" || t == ")" || t == "or" {
			return l, nil
		}
		r, err := p.not()
		if err != nil {
			return nil, err
		}
		a, b := l, r
		l = func(x *Rec) bool { return a(x) && b(x) }
	}
}

func (p *fparser) not() (Matcher, error) {
	if p.peek() == "not" {
		p.next()
		m, err := p.not()
		if err != nil {
			return nil, err
		}
		return func(x *Rec) bool { return !m(x) }, nil
	}
	if p.peek() == "(" {
		p.next()
		m, err := p.or()
		if err != nil {
			return nil, err
		}
		if p.next() != ")" {
			return nil, fmt.Errorf("не хватает )")
		}
		return m, nil
	}
	return p.term()
}

var protoWords = map[string]uint8{"tcp": 6, "udp": 17, "icmp": 1, "icmp6": 58, "sctp": 132, "gre": 47, "esp": 50, "igmp": 2}
var flagWords = map[string]uint8{"fin": 1, "syn": 2, "rst": 4, "psh": 8, "ack": 16, "urg": 32}

func (p *fparser) term() (Matcher, error) {
	w := strings.ToLower(p.next())
	if w == "" {
		return nil, fmt.Errorf("фильтр оборвался")
	}
	qual := ""
	switch w {
	case "src", "dst", "local", "remote":
		qual = w
		w = strings.ToLower(p.next())
		if w == "" {
			return nil, fmt.Errorf("после %s нужно host/net/port или значение", qual)
		}
	}
	needVal := func(what string) (string, error) {
		v := p.next()
		if v == "" || v == ")" {
			return "", fmt.Errorf("после %s нужно значение", what)
		}
		return v, nil
	}
	noQual := func() error {
		if qual != "" {
			return fmt.Errorf("%s нельзя использовать с %q", qual, w)
		}
		return nil
	}

	switch w {
	case "host":
		v, err := needVal(w)
		if err != nil {
			return nil, err
		}
		a, err := netip.ParseAddr(v)
		if err != nil {
			return nil, fmt.Errorf("неверный IP %q", v)
		}
		return hostM(qual, a.Unmap()), nil
	case "net":
		v, err := needVal(w)
		if err != nil {
			return nil, err
		}
		pf, err := netip.ParsePrefix(v)
		if err != nil {
			return nil, fmt.Errorf("неверная сеть %q", v)
		}
		return netM(qual, pf.Masked()), nil
	case "port", "portrange":
		v, err := needVal(w)
		if err != nil {
			return nil, err
		}
		ps, err := parsePorts(v)
		if err != nil {
			return nil, err
		}
		return portM(qual, ps), nil
	}

	// голые значения: IP → host, CIDR → net, порт/диапазон/список → port
	if a, e := netip.ParseAddr(w); e == nil {
		return hostM(qual, a.Unmap()), nil
	}
	if pf, e := netip.ParsePrefix(w); e == nil {
		return netM(qual, pf.Masked()), nil
	}
	if ps, e := parsePorts(w); e == nil {
		return portM(qual, ps), nil
	}
	if err := noQual(); err != nil {
		return nil, err
	}

	if n, ok := protoWords[w]; ok {
		return func(x *Rec) bool { return x.Proto == n && (x.Eth == 0x0800 || x.Eth == 0x86DD) }, nil
	}
	if f, ok := flagWords[w]; ok {
		return func(x *Rec) bool { return x.Proto == 6 && x.Flags&f != 0 }, nil
	}
	switch w {
	case "arp":
		return func(x *Rec) bool { return x.Eth == 0x0806 }, nil
	case "ip", "ip4", "ipv4":
		return func(x *Rec) bool { return x.Eth == 0x0800 }, nil
	case "ip6", "ipv6":
		return func(x *Rec) bool { return x.Eth == 0x86DD }, nil
	case "proto":
		v, err := needVal(w)
		if err != nil {
			return nil, err
		}
		if n, ok := protoWords[strings.ToLower(v)]; ok {
			return func(x *Rec) bool { return x.Proto == n }, nil
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 255 {
			return nil, fmt.Errorf("неверный протокол %q", v)
		}
		return func(x *Rec) bool { return x.Proto == uint8(n) }, nil
	case "in", "inbound":
		return func(x *Rec) bool { return x.Dir == DirIn }, nil
	case "out", "outbound":
		return func(x *Rec) bool { return x.Dir == DirOut }, nil
	case "loopback":
		return func(x *Rec) bool { return x.Dir == DirLo }, nil
	case "iface", "if", "dev":
		v, err := needVal(w)
		if err != nil {
			return nil, err
		}
		v = strings.ToLower(v)
		if strings.HasSuffix(v, "*") {
			pre := strings.TrimSuffix(v, "*")
			return func(x *Rec) bool { return strings.HasPrefix(strings.ToLower(x.If), pre) }, nil
		}
		return func(x *Rec) bool { return strings.ToLower(x.If) == v }, nil
	case "proc", "process":
		v, err := needVal(w)
		if err != nil {
			return nil, err
		}
		v = strings.ToLower(v)
		return func(x *Rec) bool { return x.Proc != "" && strings.Contains(strings.ToLower(x.Proc), v) }, nil
	case "sni", "domain":
		v, err := needVal(w)
		if err != nil {
			return nil, err
		}
		v = strings.ToLower(v)
		return func(x *Rec) bool { return x.SNI != "" && strings.Contains(strings.ToLower(x.SNI), v) }, nil
	case "l7", "app":
		v, err := needVal(w)
		if err != nil {
			return nil, err
		}
		v = strings.ToLower(v)
		return func(x *Rec) bool { return x.L7 == v }, nil
	case "pid":
		v, err := needVal(w)
		if err != nil {
			return nil, err
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("неверный pid %q", v)
		}
		return func(x *Rec) bool { return x.PID == n }, nil
	case "flags":
		v, err := needVal(w)
		if err != nil {
			return nil, err
		}
		f, ok := flagWords[strings.ToLower(v)]
		if !ok {
			return nil, fmt.Errorf("неизвестный флаг %q", v)
		}
		return func(x *Rec) bool { return x.Proto == 6 && x.Flags&f != 0 }, nil
	case "len", "bytes", "size", "greater", "less":
		op := ">="
		if w == "less" {
			op = "<="
		}
		if w != "greater" && w != "less" {
			op = p.next()
		}
		v, err := needVal(w)
		if err != nil {
			return nil, err
		}
		n, err := parseSize(v)
		if err != nil {
			return nil, err
		}
		cmp, err := cmpOp(op)
		if err != nil {
			return nil, err
		}
		return func(x *Rec) bool { return cmp(x.Len, n) }, nil
	}
	switch w {
	case "tls", "https":
		return func(x *Rec) bool { return x.L7 == "tls" }, nil
	case "quic", "http3", "h3":
		return func(x *Rec) bool { return x.L7 == "quic" }, nil
	case "http":
		return func(x *Rec) bool { return x.L7 == "http" || x.L7 == "h2c" }, nil
	case "h2c", "ssh", "dns":
		l := w
		return func(x *Rec) bool { return x.L7 == l }, nil
	}
	// любое другое слово — нечёткий поиск по домену, протоколу и процессу
	if n := normText(w); n != "" {
		return func(x *Rec) bool {
			return strings.Contains(normText(x.SNI), n) || strings.Contains(normText(x.L7Short), n) || strings.Contains(strings.ToLower(x.Proc), n)
		}, nil
	}
	return nil, fmt.Errorf("непонятное слово %q", w)
}

func addrSel(qual string, x *Rec, f func(netip.Addr) bool) bool {
	switch qual {
	case "src":
		return f(x.Src)
	case "dst":
		return f(x.Dst)
	case "local":
		if x.LocalIsSrc {
			return f(x.Src)
		}
		return f(x.Dst)
	case "remote":
		if x.LocalIsSrc {
			return f(x.Dst)
		}
		return f(x.Src)
	}
	return f(x.Src) || f(x.Dst)
}

func hostM(qual string, a netip.Addr) Matcher {
	return func(x *Rec) bool {
		return addrSel(qual, x, func(b netip.Addr) bool { return b.IsValid() && b.Unmap() == a })
	}
}

func netM(qual string, pf netip.Prefix) Matcher {
	return func(x *Rec) bool {
		return addrSel(qual, x, func(b netip.Addr) bool { return b.IsValid() && pf.Contains(b.Unmap()) })
	}
}

type portRange struct{ lo, hi uint16 }

func parsePorts(v string) ([]portRange, error) {
	var out []portRange
	for _, part := range strings.Split(v, ",") {
		if part == "" {
			continue
		}
		a, b, isRange := strings.Cut(part, "-")
		lo, err := strconv.ParseUint(a, 10, 16)
		if err != nil {
			return nil, fmt.Errorf("неверный порт %q", part)
		}
		hi := lo
		if isRange {
			if hi, err = strconv.ParseUint(b, 10, 16); err != nil || hi < lo {
				return nil, fmt.Errorf("неверный диапазон %q", part)
			}
		}
		out = append(out, portRange{uint16(lo), uint16(hi)})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("пустой список портов")
	}
	return out, nil
}

func portM(qual string, ps []portRange) Matcher {
	in := func(p uint16) bool {
		for _, r := range ps {
			if p >= r.lo && p <= r.hi {
				return true
			}
		}
		return false
	}
	return func(x *Rec) bool {
		if !hasPorts(x.Proto) {
			return false
		}
		switch qual {
		case "src":
			return in(x.SP)
		case "dst":
			return in(x.DP)
		case "local":
			if x.LocalIsSrc {
				return in(x.SP)
			}
			return in(x.DP)
		case "remote":
			if x.LocalIsSrc {
				return in(x.DP)
			}
			return in(x.SP)
		}
		return in(x.SP) || in(x.DP)
	}
}

func parseSize(v string) (uint64, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	mul := 1.0
	switch {
	case strings.HasSuffix(v, "k"):
		mul, v = 1024, v[:len(v)-1]
	case strings.HasSuffix(v, "m"):
		mul, v = 1<<20, v[:len(v)-1]
	case strings.HasSuffix(v, "g"):
		mul, v = 1<<30, v[:len(v)-1]
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 {
		return 0, fmt.Errorf("неверный размер %q", v)
	}
	return uint64(f * mul), nil
}

func cmpOp(op string) (func(a, b uint64) bool, error) {
	switch op {
	case ">":
		return func(a, b uint64) bool { return a > b }, nil
	case ">=":
		return func(a, b uint64) bool { return a >= b }, nil
	case "<":
		return func(a, b uint64) bool { return a < b }, nil
	case "<=":
		return func(a, b uint64) bool { return a <= b }, nil
	case "=", "==":
		return func(a, b uint64) bool { return a == b }, nil
	case "!=":
		return func(a, b uint64) bool { return a != b }, nil
	}
	return nil, fmt.Errorf("неверный оператор %q (нужно > < >= <= = !=)", op)
}

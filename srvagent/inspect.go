package main

// Детальный просмотр: пакет по слоям (IP / TCP / UDP / ICMP / TLS / HTTP / DNS / QUIC / SSH) + hex,
// поток целиком (L7-информация и его пакеты из кольцевого буфера).

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

func flowKeyStr(k FlowKey) string {
	return fmt.Sprintf("%d|%s|%d|%s|%d", k.Proto, k.L, k.LP, k.R, k.RP)
}

func parseFlowKey(s string) (FlowKey, error) {
	f := strings.Split(s, "|")
	if len(f) != 5 {
		return FlowKey{}, errors.New("неверный ключ потока")
	}
	pr, e1 := strconv.Atoi(f[0])
	l, e2 := netip.ParseAddr(f[1])
	lp, e3 := strconv.Atoi(f[2])
	r, e4 := netip.ParseAddr(f[3])
	rp, e5 := strconv.Atoi(f[4])
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil {
		return FlowKey{}, errors.New("неверный ключ потока")
	}
	return FlowKey{uint8(pr), l, r, uint16(lp), uint16(rp)}, nil
}

// keyForLocked — ключ потока, к которому относится пакет (та же логика, что в updateFlowLocked).
func (c *Capture) keyForLocked(p *Pkt) FlowKey {
	sp, dp := p.SP, p.DP
	if !hasPorts(p.Proto) {
		sp, dp = 0, 0
	}
	if localIsSrc(p.Dir, p.Proto, sp, dp, c.listen) {
		return FlowKey{p.Proto, p.Src, p.Dst, sp, dp}
	}
	return FlowKey{p.Proto, p.Dst, p.Src, dp, sp}
}

func (c *Capture) rawOf(p *Pkt) []byte {
	slot := int(p.Seq % ringPkts)
	return c.raw[slot*rawCap : slot*rawCap+int(p.RawN)]
}

func payloadOf(p *Pkt, raw []byte) []byte {
	if p.PayOff == 0 || int(p.PayOff) >= len(raw) {
		return nil
	}
	end := min(int(p.PayEnd), len(raw))
	if end <= int(p.PayOff) {
		return nil
	}
	return raw[p.PayOff:end]
}

var tlsHsNames = map[byte]string{0: "HelloRequest", 1: "ClientHello", 2: "ServerHello", 4: "NewSessionTicket", 8: "EncryptedExtensions", 11: "Certificate", 12: "ServerKeyExchange", 13: "CertificateRequest", 14: "ServerHelloDone", 15: "CertificateVerify", 16: "ClientKeyExchange", 20: "Finished"}
var tlsCtNames = map[byte]string{20: "ChangeCipherSpec", 21: "Alert", 22: "Handshake", 23: "AppData"}

// pktInfo — короткая подпись пакета для ленты: флаги + что внутри.
func pktInfo(p *Pkt, raw []byte, app *AppInfo) string {
	pay := payloadOf(p, raw)
	var parts []string
	switch p.Proto {
	case 6:
		parts = append(parts, tcpFlagStr(p.Flags))
		if len(pay) >= 5 && pay[1] == 0x03 && pay[0] >= 20 && pay[0] <= 23 {
			s := "TLS " + tlsCtNames[pay[0]]
			if pay[0] == 22 && len(pay) >= 6 {
				if n, ok := tlsHsNames[pay[5]]; ok && pay[2] <= 4 {
					s = "TLS " + n
					if pay[5] == 1 && app != nil && app.SNI != "" {
						s += " sni=" + app.SNI
					}
				} else {
					s = "TLS Handshake (зашифровано)"
				}
			}
			parts = append(parts, s)
		} else if len(pay) > 4 && isHTTPMethod(pay) {
			l, _, _ := strings.Cut(string(pay), "\r\n")
			parts = append(parts, trimStr(l, 90))
		} else if len(pay) > 5 && strings.HasPrefix(string(pay), "HTTP/") {
			l, _, _ := strings.Cut(string(pay), "\r\n")
			parts = append(parts, trimStr(l, 90))
		} else if len(pay) > 4 && strings.HasPrefix(string(pay), "SSH-") {
			l, _, _ := strings.Cut(string(pay), "\n")
			parts = append(parts, strings.TrimSpace(l))
		} else if len(pay) > 0 {
			parts = append(parts, fmt.Sprintf("%d Б данных", int(p.Len)-int(p.PayOff)))
		}
	case 17:
		if p.SP == 53 || p.DP == 53 || p.SP == 5353 || p.DP == 5353 {
			var a AppInfo
			if parseDNS(&a, pay) {
				s := fmt.Sprintf("DNS ответ %s %s %s", a.DNSRcode, a.DNSType, a.DNSName)
				if len(a.DNSAnswers) > 0 {
					s += " → " + strings.Join(a.DNSAnswers[:min(3, len(a.DNSAnswers))], ", ")
				}
				parts = append(parts, s)
			} else if a.DNSName != "" {
				parts = append(parts, fmt.Sprintf("DNS запрос %s? %s", a.DNSType, a.DNSName))
			}
		} else if len(pay) > 5 && (app != nil && app.L7 == "quic" || pay[0]&0xc0 == 0xc0) {
			parts = append(parts, quicHeaderInfo(pay))
			if app != nil && app.SNI != "" && pay[0]&0x80 != 0 {
				parts = append(parts, "sni="+app.SNI)
			}
		}
	case 1, 58:
		return icmpInfo(p.Proto, p.Flags, uint8(p.SP))
	}
	return strings.Join(parts, " ")
}

func quicHeaderInfo(b []byte) string {
	if len(b) < 5 {
		return "QUIC?"
	}
	if b[0]&0x80 == 0 {
		return "QUIC 1-RTT"
	}
	ver := binary.BigEndian.Uint32(b[1:5])
	if ver == 0 {
		return "QUIC Version Negotiation"
	}
	t := (b[0] >> 4) & 3
	names := []string{"Initial", "0-RTT", "Handshake", "Retry"}
	if ver == 0x6b3343cf {
		names = []string{"Retry", "Initial", "0-RTT", "Handshake"}
	}
	v := fmt.Sprintf("0x%08x", ver)
	if ver == 1 {
		v = "v1"
	} else if ver == 0x6b3343cf {
		v = "v2"
	}
	return "QUIC " + names[t] + " " + v
}

// ---------- детали пакета ----------

type Layer struct {
	Name   string      `json:"name"`
	Fields [][2]string `json:"fields"`
}

type PacketDetail struct {
	Pkt     PktOut   `json:"pkt"`
	Layers  []Layer  `json:"layers"`
	App     *AppInfo `json:"app,omitempty"`
	FlowKey string   `json:"flowKey,omitempty"`
	Hex     string   `json:"hex"`
	RawLen  int      `json:"rawLen"`
	Time    string   `json:"time"`
}

func (c *Capture) PacketDetail(seq uint64) (*PacketDetail, error) {
	snap := c.socks.Get(3 * time.Second)
	c.mu.Lock()
	defer c.mu.Unlock()
	p := &c.ring[seq%ringPkts]
	if p.Seq != seq || seq == 0 {
		return nil, errors.New("пакет уже вытеснен из буфера (хранятся последние 5000)")
	}
	raw := append([]byte(nil), c.rawOf(p)...)
	d := &PacketDetail{RawLen: len(raw), Hex: hexdump(raw), Time: time.UnixMilli(p.TS).Format("15:04:05.000")}
	var app *AppInfo
	if p.Src.IsValid() {
		k := c.keyForLocked(p)
		if f, ok := c.flows[k]; ok {
			d.FlowKey = flowKeyStr(k)
			if f.App != nil {
				cp := *f.App
				app, d.App = &cp, &cp
			}
		}
	}
	d.Pkt = c.pktOutLocked(p, raw, app, snap)
	d.Layers = decodeLayers(p, raw)
	return d, nil
}

func (c *Capture) pktOutLocked(p *Pkt, raw []byte, app *AppInfo, snap *SockSnap) PktOut {
	o := PktOut{Seq: p.Seq, TS: p.TS, If: c.ifName(p.If), Dir: dirNames[p.Dir], Proto: protoName(p.Proto, p.Eth), Len: p.Len}
	if p.Src.IsValid() {
		o.Src, o.Dst = p.Src.String(), p.Dst.String()
	}
	if hasPorts(p.Proto) {
		o.SP, o.DP = p.SP, p.DP
		lp := p.DP
		if localIsSrc(p.Dir, p.Proto, p.SP, p.DP, c.listen) {
			lp = p.SP
		}
		if ow, ok := snap.PortProc[portKey(p.Proto, lp)]; ok {
			o.Proc = ow.Name
		}
	}
	o.Info = pktInfo(p, raw, app)
	if app != nil {
		o.Domain = app.Domain()
	}
	return o
}

func kv(k string, v any) [2]string { return [2]string{k, fmt.Sprint(v)} }

func decodeLayers(p *Pkt, raw []byte) []Layer {
	be := binary.BigEndian
	var ls []Layer
	l4 := 0
	switch {
	case p.Eth == 0x0800 && len(raw) >= 20:
		ihl := int(raw[0]&0x0f) * 4
		fl := be.Uint16(raw[6:8])
		var flags []string
		if fl&0x4000 != 0 {
			flags = append(flags, "DF")
		}
		if fl&0x2000 != 0 {
			flags = append(flags, "MF")
		}
		ls = append(ls, Layer{"IPv4", [][2]string{
			kv("Источник", p.Src), kv("Назначение", p.Dst),
			kv("Версия / длина заголовка", fmt.Sprintf("4 / %d Б", ihl)),
			kv("DSCP / ECN", fmt.Sprintf("%d / %d", raw[1]>>2, raw[1]&3)),
			kv("Общая длина", be.Uint16(raw[2:4])),
			kv("Идентификатор", fmt.Sprintf("0x%04x (%d)", be.Uint16(raw[4:6]), be.Uint16(raw[4:6]))),
			kv("Флаги", strings.Join(flags, " ")), kv("Смещение фрагмента", fl&0x1fff),
			kv("TTL", raw[8]), kv("Протокол", fmt.Sprintf("%d (%s)", raw[9], protoName(raw[9], 0x0800))),
			kv("Контрольная сумма", fmt.Sprintf("0x%04x", be.Uint16(raw[10:12]))),
		}})
		l4 = ihl
	case p.Eth == 0x86DD && len(raw) >= 40:
		v := be.Uint32(raw[0:4])
		ls = append(ls, Layer{"IPv6", [][2]string{
			kv("Источник", p.Src), kv("Назначение", p.Dst),
			kv("Traffic class", (v>>20)&0xff), kv("Flow label", fmt.Sprintf("0x%05x", v&0xfffff)),
			kv("Длина нагрузки", be.Uint16(raw[4:6])), kv("Next header", fmt.Sprintf("%d (%s)", raw[6], protoName(raw[6], 0x86DD))),
			kv("Hop limit", raw[7]),
		}})
		l4 = 40 // заголовки-расширения встречаются редко — считаем от фиксированных 40 байт
		if p.Proto == 17 && p.PayOff >= 48 {
			l4 = int(p.PayOff) - 8
		}
	case p.Eth == 0x0806:
		ls = append(ls, Layer{"ARP", [][2]string{kv("Длина", p.Len)}})
		return ls
	default:
		ls = append(ls, Layer{"Кадр", [][2]string{kv("EtherType", fmt.Sprintf("0x%04x", p.Eth)), kv("Длина", p.Len)}})
		return ls
	}
	if l4 > len(raw) {
		return ls
	}
	t := raw[l4:]
	switch p.Proto {
	case 6:
		if len(t) < 20 {
			break
		}
		doff := int(t[12]>>4) * 4
		var fl []string
		for i, n := range []string{"FIN", "SYN", "RST", "PSH", "ACK", "URG", "ECE", "CWR"} {
			if t[13]&(1<<i) != 0 {
				fl = append(fl, n)
			}
		}
		fields := [][2]string{
			kv("Порт источника", be.Uint16(t[0:2])), kv("Порт назначения", be.Uint16(t[2:4])),
			kv("Seq", be.Uint32(t[4:8])), kv("Ack", be.Uint32(t[8:12])),
			kv("Флаги", strings.Join(fl, " ")), kv("Окно", be.Uint16(t[14:16])),
			kv("Длина заголовка", fmt.Sprintf("%d Б", doff)),
			kv("Контрольная сумма", fmt.Sprintf("0x%04x", be.Uint16(t[16:18]))),
		}
		if opts := tcpOptions(t, doff); opts != "" {
			fields = append(fields, kv("Опции", opts))
		}
		if pl := int(p.PayEnd) - int(p.PayOff); p.PayOff > 0 && pl >= 0 {
			fields = append(fields, kv("Данные", fmt.Sprintf("%d Б", pl)))
		}
		ls = append(ls, Layer{"TCP", fields})
	case 17:
		if len(t) < 8 {
			break
		}
		ls = append(ls, Layer{"UDP", [][2]string{
			kv("Порт источника", be.Uint16(t[0:2])), kv("Порт назначения", be.Uint16(t[2:4])),
			kv("Длина", be.Uint16(t[4:6])), kv("Контрольная сумма", fmt.Sprintf("0x%04x", be.Uint16(t[6:8]))),
		}})
	case 1, 58:
		if len(t) < 4 {
			break
		}
		f := [][2]string{kv("Тип / код", fmt.Sprintf("%d / %d", t[0], t[1])), kv("Что это", icmpInfo(p.Proto, t[0], t[1]))}
		if len(t) >= 8 && (t[0] == 0 || t[0] == 8 || t[0] == 128 || t[0] == 129) {
			f = append(f, kv("Id / seq", fmt.Sprintf("%d / %d", be.Uint16(t[4:6]), be.Uint16(t[6:8]))))
		}
		ls = append(ls, Layer{map[uint8]string{1: "ICMP", 58: "ICMPv6"}[p.Proto], f})
	}
	if app := decodeApp(p, payloadOf(p, raw)); app != nil {
		ls = append(ls, *app)
	}
	return ls
}

func tcpOptions(t []byte, doff int) string {
	if doff > len(t) {
		doff = len(t)
	}
	o := t[20:doff]
	var out []string
	for i := 0; i < len(o); {
		k := o[i]
		if k == 0 {
			break
		}
		if k == 1 {
			i++
			continue
		}
		if i+1 >= len(o) || o[i+1] < 2 || i+int(o[i+1]) > len(o) {
			break
		}
		l := int(o[i+1])
		v := o[i+2 : i+l]
		switch k {
		case 2:
			if len(v) == 2 {
				out = append(out, fmt.Sprintf("MSS=%d", binary.BigEndian.Uint16(v)))
			}
		case 3:
			if len(v) == 1 {
				out = append(out, fmt.Sprintf("WS=%d", v[0]))
			}
		case 4:
			out = append(out, "SACK_PERM")
		case 5:
			out = append(out, fmt.Sprintf("SACK×%d", len(v)/8))
		case 8:
			if len(v) == 8 {
				out = append(out, fmt.Sprintf("TS=%d/%d", binary.BigEndian.Uint32(v), binary.BigEndian.Uint32(v[4:])))
			}
		case 30:
			out = append(out, "MPTCP")
		case 34:
			out = append(out, "TFO")
		default:
			out = append(out, fmt.Sprintf("opt%d", k))
		}
		i += l
	}
	return strings.Join(out, " ")
}

func decodeApp(p *Pkt, pay []byte) *Layer {
	if len(pay) == 0 {
		return nil
	}
	switch p.Proto {
	case 6:
		if len(pay) >= 5 && pay[1] == 0x03 && pay[0] >= 20 && pay[0] <= 23 {
			var f [][2]string
			b := pay
			for i := 1; len(b) >= 5 && i <= 8; i++ {
				ct, ver, rl := b[0], binary.BigEndian.Uint16(b[1:3]), int(binary.BigEndian.Uint16(b[3:5]))
				desc := fmt.Sprintf("%s, %s, %d Б", tlsCtNames[ct], tlsVer(ver), rl)
				if ct == 22 && len(b) > 5 {
					if n, ok := tlsHsNames[b[5]]; ok && b[6] == 0 {
						desc += ", " + n
					}
				}
				f = append(f, kv(fmt.Sprintf("Запись %d", i), desc))
				if len(b) < 5+rl {
					f = append(f, kv("", "(продолжение в следующих пакетах)"))
					break
				}
				b = b[5+rl:]
			}
			return &Layer{"TLS", f}
		}
		s := string(pay)
		if isHTTPMethod(pay) || strings.HasPrefix(s, "HTTP/") {
			var f [][2]string
			lines := strings.Split(s, "\r\n")
			f = append(f, kv("Стартовая строка", trimStr(lines[0], 200)))
			for _, l := range lines[1:min(len(lines), 16)] {
				if l == "" {
					break
				}
				if k, v, ok := strings.Cut(l, ":"); ok {
					f = append(f, kv(k, trimStr(strings.TrimSpace(v), 200)))
				}
			}
			return &Layer{"HTTP", f}
		}
		if strings.HasPrefix(s, "SSH-") {
			l, _, _ := strings.Cut(s, "\n")
			return &Layer{"SSH", [][2]string{kv("Баннер", strings.TrimSpace(l))}}
		}
	case 17:
		if p.SP == 53 || p.DP == 53 || p.SP == 5353 || p.DP == 5353 {
			var a AppInfo
			resp := parseDNS(&a, pay)
			if a.DNSName == "" {
				return nil
			}
			f := [][2]string{kv("Тип", map[bool]string{true: "ответ", false: "запрос"}[resp]), kv("Имя", a.DNSName), kv("Запись", a.DNSType)}
			if resp {
				f = append(f, kv("Код", a.DNSRcode))
				for i, x := range a.DNSAnswers {
					f = append(f, kv(fmt.Sprintf("Ответ %d", i+1), x))
				}
			}
			if len(pay) >= 2 {
				f = append(f, kv("ID", fmt.Sprintf("0x%04x", binary.BigEndian.Uint16(pay))))
			}
			return &Layer{"DNS", f}
		}
		if len(pay) >= 6 && pay[0]&0x80 != 0 {
			f := [][2]string{kv("Пакет", quicHeaderInfo(pay))}
			if dl := int(pay[5]); 6+dl <= len(pay) {
				f = append(f, kv("DCID", fmt.Sprintf("%x", pay[6:6+dl])))
				if 6+dl < len(pay) {
					sl := int(pay[6+dl])
					if 7+dl+sl <= len(pay) {
						f = append(f, kv("SCID", fmt.Sprintf("%x", pay[7+dl:7+dl+sl])))
					}
				}
			}
			return &Layer{"QUIC", f}
		}
	}
	return nil
}

func hexdump(b []byte) string {
	var sb strings.Builder
	for i := 0; i < len(b); i += 16 {
		end := min(i+16, len(b))
		fmt.Fprintf(&sb, "%04x  ", i)
		for j := i; j < i+16; j++ {
			if j < end {
				fmt.Fprintf(&sb, "%02x ", b[j])
			} else {
				sb.WriteString("   ")
			}
			if j == i+7 {
				sb.WriteByte(' ')
			}
		}
		sb.WriteString(" ")
		for _, x := range b[i:end] {
			if x >= 32 && x < 127 {
				sb.WriteByte(x)
			} else {
				sb.WriteByte('.')
			}
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

// ---------- детали потока ----------

type FlowDetail struct {
	Flow    FlowOut  `json:"flow"`
	App     *AppInfo `json:"app,omitempty"`
	Packets []PktOut `json:"packets"`
	DPI     string   `json:"dpi"`
}

func (c *Capture) FlowDetail(key string, rd *RDNS) (*FlowDetail, error) {
	k, err := parseFlowKey(key)
	if err != nil {
		return nil, err
	}
	snap := c.socks.Get(3 * time.Second)
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.flows[k]
	if !ok {
		return nil, errors.New("поток уже завершён и удалён")
	}
	d := &FlowDetail{Flow: c.flowOutLocked(k, f, snap, rd)}
	switch {
	case f.dpi != nil:
		d.DPI = "идёт разбор начала потока"
	case f.App != nil:
		d.DPI = "разобран"
	default:
		d.DPI = "протокол не распознан или поток начался до запуска захвата"
	}
	var app *AppInfo
	if f.App != nil {
		cp := *f.App
		app, d.App = &cp, &cp
	}
	start := uint64(1)
	if c.seq > ringPkts {
		start = c.seq - ringPkts + 1
	}
	for s := start; s <= c.seq; s++ {
		p := &c.ring[s%ringPkts]
		if p.Seq != s || p.Proto != k.Proto {
			continue
		}
		sp, dp := p.SP, p.DP
		if !hasPorts(p.Proto) {
			sp, dp = 0, 0
		}
		if (p.Src == k.L && sp == k.LP && p.Dst == k.R && dp == k.RP) || (p.Src == k.R && sp == k.RP && p.Dst == k.L && dp == k.LP) {
			d.Packets = append(d.Packets, c.pktOutLocked(p, c.rawOf(p), app, snap))
		}
	}
	if len(d.Packets) > 500 {
		d.Packets = d.Packets[len(d.Packets)-500:]
	}
	if d.Packets == nil {
		d.Packets = []PktOut{}
	}
	return d, nil
}

func (c *Capture) flowOutLocked(k FlowKey, f *Flow, snap *SockSnap, rd *RDNS) FlowOut {
	eth := uint16(0x0800)
	if k.L.Is6() {
		eth = 0x86DD
	}
	fo := FlowOut{Key: flowKeyStr(k), Proto: protoName(k.Proto, eth), L: k.L.String(), LP: k.LP, R: k.R.String(), RP: k.RP,
		If: c.ifName(f.If), Dir: dirNames[f.Dir], BIn: f.BIn, BOut: f.BOut, PIn: f.PIn, POut: f.POut, RIn: f.RIn, ROut: f.ROut,
		First: f.First, Last: f.Last}
	if k.Proto == 6 {
		fo.Flags = tcpFlagStr(f.Flags)
	}
	if hasPorts(k.Proto) {
		if o, ok := snap.PortProc[portKey(k.Proto, k.LP)]; ok {
			fo.Proc, fo.PID = o.Name, o.PID
		}
	}
	if f.App != nil {
		fo.Domain, fo.L7 = f.App.Domain(), f.App.Short()
	}
	if rd != nil && f.Dir != DirLo {
		fo.RName = rd.Get(fo.R)
	}
	return fo
}

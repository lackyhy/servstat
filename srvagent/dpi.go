package main

// Глубокий разбор начала потоков: TLS ClientHello/ServerHello (SNI, ALPN, версии, шифр, JA3/JA4, ECH),
// QUIC Initial (расшифровка по RFC 9001 → SNI), HTTP/1.x, h2c, DNS, SSH-баннеры.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/md5"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
)

type AppInfo struct {
	L7          string   `json:"l7,omitempty"` // tls, quic, http, h2c, dns, ssh
	SNI         string   `json:"sni,omitempty"`
	ALPN        []string `json:"alpn,omitempty"`
	ALPNServer  string   `json:"alpnServer,omitempty"`
	TLSOffered  string   `json:"tlsOffered,omitempty"`
	TLSVersion  string   `json:"tlsVersion,omitempty"`
	Cipher      string   `json:"cipher,omitempty"`
	Ciphers     int      `json:"ciphers,omitempty"`
	Groups      []string `json:"groups,omitempty"`
	ECH         bool     `json:"ech,omitempty"`
	JA3         string   `json:"ja3,omitempty"`
	JA4         string   `json:"ja4,omitempty"`
	QUICVersion string   `json:"quicVersion,omitempty"`
	HTTPMethod  string   `json:"httpMethod,omitempty"`
	HTTPPath    string   `json:"httpPath,omitempty"`
	HTTPHost    string   `json:"httpHost,omitempty"`
	HTTPVersion string   `json:"httpVersion,omitempty"`
	UserAgent   string   `json:"userAgent,omitempty"`
	HTTPStatus  string   `json:"httpStatus,omitempty"`
	HTTPServer  string   `json:"httpServer,omitempty"`
	ContentType string   `json:"contentType,omitempty"`
	DNSName     string   `json:"dnsName,omitempty"`
	DNSType     string   `json:"dnsType,omitempty"`
	DNSAnswers  []string `json:"dnsAnswers,omitempty"`
	DNSRcode    string   `json:"dnsRcode,omitempty"`
	SSHClient   string   `json:"sshClient,omitempty"`
	SSHServer   string   `json:"sshServer,omitempty"`
}

// Domain — самое осмысленное «имя» потока.
func (a *AppInfo) Domain() string {
	if a == nil {
		return ""
	}
	switch {
	case a.SNI != "":
		return a.SNI
	case a.HTTPHost != "":
		return a.HTTPHost
	case a.DNSName != "":
		return a.DNSName
	}
	return ""
}

// Short — краткая строка для таблиц: «TLS1.3 h2», «QUIC», «HTTP/1.1 GET 200», «DNS A»…
func (a *AppInfo) Short() string {
	if a == nil || a.L7 == "" {
		return ""
	}
	var p []string
	switch a.L7 {
	case "tls", "quic":
		if a.L7 == "quic" {
			p = append(p, "QUIC")
		}
		v := a.TLSVersion
		if v == "" {
			v = a.TLSOffered
		}
		if v != "" {
			p = append(p, strings.ReplaceAll(v, " ", ""))
		} else if a.L7 == "tls" {
			p = append(p, "TLS")
		}
		if a.ALPNServer != "" {
			p = append(p, a.ALPNServer)
		} else if len(a.ALPN) > 0 {
			p = append(p, a.ALPN[0])
		}
		if a.ECH {
			p = append(p, "ECH")
		}
	case "http":
		p = append(p, "HTTP/"+strings.TrimPrefix(a.HTTPVersion, "HTTP/"))
		if a.HTTPMethod != "" {
			p = append(p, a.HTTPMethod)
		}
		if a.HTTPStatus != "" {
			p = append(p, a.HTTPStatus)
		}
	case "h2c":
		p = append(p, "HTTP/2 (h2c)")
	case "dns":
		p = append(p, "DNS")
		if a.DNSType != "" {
			p = append(p, a.DNSType)
		}
		if a.DNSRcode != "" && a.DNSRcode != "NOERROR" {
			p = append(p, a.DNSRcode)
		}
	case "ssh":
		p = append(p, "SSH")
	}
	return strings.Join(p, " ")
}

// ---------- состояние разбора потока ----------

const (
	dpiMaxPkts  = 24
	dpiCliCap   = 6144
	dpiSrvCap   = 2048
	dpiMaxFlows = 3000
)

type reasm struct {
	have   bool
	isn    uint32
	buf    []byte
	ranges [][2]int
	limit  int
}

// add кладёт сегмент со смещением off и возвращает длину непрерывного префикса.
func (r *reasm) addAt(off int, data []byte) int {
	if off < 0 || off >= r.limit || len(data) == 0 {
		return r.contig()
	}
	end := off + len(data)
	if end > r.limit {
		end = r.limit
		data = data[:end-off]
	}
	if len(r.buf) < end {
		nb := make([]byte, end)
		copy(nb, r.buf)
		r.buf = nb
	}
	copy(r.buf[off:end], data)
	r.ranges = append(r.ranges, [2]int{off, end})
	return r.contig()
}

func (r *reasm) addTCP(seq uint32, data []byte) int {
	if !r.have {
		r.have, r.isn = true, seq
	}
	return r.addAt(int(int32(seq-r.isn)), data)
}

func (r *reasm) contig() int {
	sort.Slice(r.ranges, func(i, j int) bool { return r.ranges[i][0] < r.ranges[j][0] })
	n := 0
	for _, x := range r.ranges {
		if x[0] > n {
			break
		}
		if x[1] > n {
			n = x[1]
		}
	}
	return n
}

type dpiState struct {
	cli, srv       reasm
	cliDone        bool
	srvDone        bool
	pkts           int
	quicDCID       []byte
	quicVer        uint32
	quicCli        reasm
	quicSrv        reasm
}

func newDPI() *dpiState {
	return &dpiState{cli: reasm{limit: dpiCliCap}, srv: reasm{limit: dpiSrvCap}, quicCli: reasm{limit: dpiCliCap}, quicSrv: reasm{limit: dpiSrvCap}}
}

// feed обрабатывает полезную нагрузку пакета; возвращает true, когда разбор потока можно заканчивать.
func (d *dpiState) feed(a *AppInfo, proto uint8, sp, dp uint16, tcpSeq uint32, payload []byte, fromClient bool) bool {
	d.pkts++
	if len(payload) > 0 {
		switch proto {
		case 6:
			d.feedTCP(a, tcpSeq, payload, fromClient)
		case 17:
			d.feedUDP(a, sp, dp, payload, fromClient)
		}
	}
	return (d.cliDone && d.srvDone) || d.pkts >= dpiMaxPkts
}

func (d *dpiState) feedTCP(a *AppInfo, seq uint32, data []byte, fromClient bool) {
	if fromClient {
		if d.cliDone {
			return
		}
		n := d.cli.addTCP(seq, data)
		d.cliDone = parseClientStream(a, d.cli.buf[:n], n >= d.cli.limit)
	} else {
		if d.srvDone {
			return
		}
		n := d.srv.addTCP(seq, data)
		d.srvDone = parseServerStream(a, d.srv.buf[:n], n >= d.srv.limit)
	}
}

func parseClientStream(a *AppInfo, b []byte, full bool) bool {
	if len(b) < 4 {
		return false
	}
	switch {
	case b[0] == 0x16 && b[1] == 0x03:
		a.L7 = "tls"
		hs, complete := tlsHandshakeMsg(b)
		if hs == nil {
			return full
		}
		if hs[0] == 1 && (complete || full) {
			parseClientHello(a, hs[4:], 't')
			return true
		}
		return full || hs[0] != 1
	case len(b) >= 14 && string(b[:14]) == "PRI * HTTP/2.0":
		a.L7 = "h2c"
		return true
	case strings.HasPrefix(string(b[:4]), "SSH-"):
		a.L7 = "ssh"
		if i := strings.IndexByte(string(b), '\n'); i > 0 {
			a.SSHClient = strings.TrimSpace(string(b[:i]))
			return true
		}
		return full
	case isHTTPMethod(b):
		a.L7 = "http"
		s := string(b)
		hdrEnd := strings.Index(s, "\r\n\r\n")
		if hdrEnd < 0 && !full {
			return false
		}
		if hdrEnd > 0 {
			s = s[:hdrEnd]
		}
		lines := strings.Split(s, "\r\n")
		if f := strings.Fields(lines[0]); len(f) == 3 {
			a.HTTPMethod, a.HTTPPath, a.HTTPVersion = f[0], trimStr(f[1], 300), strings.TrimPrefix(f[2], "HTTP/")
		}
		for _, l := range lines[1:] {
			k, v, ok := strings.Cut(l, ":")
			if !ok {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(k)) {
			case "host":
				a.HTTPHost = strings.TrimSpace(v)
			case "user-agent":
				a.UserAgent = trimStr(strings.TrimSpace(v), 300)
			}
		}
		return true
	}
	return true // неизвестный протокол — дальше не смотрим
}

func parseServerStream(a *AppInfo, b []byte, full bool) bool {
	if len(b) < 4 {
		return false
	}
	switch {
	case b[0] == 0x16 && b[1] == 0x03:
		if a.L7 == "" {
			a.L7 = "tls"
		}
		hs, complete := tlsHandshakeMsg(b)
		if hs == nil {
			return full
		}
		if hs[0] == 2 && (complete || full) {
			parseServerHello(a, hs[4:])
			return true
		}
		return full || hs[0] != 2
	case strings.HasPrefix(string(b[:4]), "SSH-"):
		a.L7 = "ssh"
		if i := strings.IndexByte(string(b), '\n'); i > 0 {
			a.SSHServer = strings.TrimSpace(string(b[:i]))
			return true
		}
		return full
	case strings.HasPrefix(string(b), "HTTP/"):
		if a.L7 == "" {
			a.L7 = "http"
		}
		s := string(b)
		if he := strings.Index(s, "\r\n\r\n"); he > 0 {
			s = s[:he]
		} else if !full {
			return false
		}
		lines := strings.Split(s, "\r\n")
		if f := strings.SplitN(lines[0], " ", 3); len(f) >= 2 {
			if a.HTTPVersion == "" {
				a.HTTPVersion = strings.TrimPrefix(f[0], "HTTP/")
			}
			a.HTTPStatus = f[1]
		}
		for _, l := range lines[1:] {
			k, v, ok := strings.Cut(l, ":")
			if !ok {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(k)) {
			case "server":
				a.HTTPServer = trimStr(strings.TrimSpace(v), 200)
			case "content-type":
				a.ContentType = trimStr(strings.TrimSpace(v), 200)
			}
		}
		return true
	}
	return true
}

func trimStr(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

var httpMethods = []string{"GET ", "POST ", "PUT ", "HEAD ", "DELETE ", "OPTIONS ", "PATCH ", "CONNECT ", "TRACE "}

func isHTTPMethod(b []byte) bool {
	s := string(b[:min(len(b), 8)])
	for _, m := range httpMethods {
		if strings.HasPrefix(s, m) || (len(s) < len(m) && strings.HasPrefix(m, s)) {
			return true
		}
	}
	return false
}

// tlsHandshakeMsg собирает первое handshake-сообщение из TLS-записей (оно может занимать несколько записей).
func tlsHandshakeMsg(b []byte) (msg []byte, complete bool) {
	var hs []byte
	for len(b) >= 5 && b[0] == 0x16 {
		rl := int(binary.BigEndian.Uint16(b[3:5]))
		body := b[5:]
		if len(body) > rl {
			body = body[:rl]
		}
		hs = append(hs, body...)
		if len(b) < 5+rl {
			break
		}
		b = b[5+rl:]
		if len(hs) >= 4 && len(hs) >= 4+int(hs[1])<<16|int(hs[2])<<8|int(hs[3]) {
			break
		}
	}
	if len(hs) < 4 {
		return nil, false
	}
	need := 4 + (int(hs[1])<<16 | int(hs[2])<<8 | int(hs[3]))
	if len(hs) >= need {
		return hs[:need], true
	}
	return hs, false
}

// ---------- TLS ----------

func isGREASE(v uint16) bool { return v&0x0f0f == 0x0a0a && v>>8 == v&0xff }

func tlsVer(v uint16) string {
	switch v {
	case 0x0304:
		return "TLS 1.3"
	case 0x0303:
		return "TLS 1.2"
	case 0x0302:
		return "TLS 1.1"
	case 0x0301:
		return "TLS 1.0"
	case 0x0300:
		return "SSL 3.0"
	}
	if v&0xff00 == 0x7f00 {
		return fmt.Sprintf("TLS 1.3 draft %d", v&0xff)
	}
	return fmt.Sprintf("0x%04x", v)
}

var groupNames = map[uint16]string{0x001d: "x25519", 0x0017: "secp256r1", 0x0018: "secp384r1", 0x0019: "secp521r1", 0x001e: "x448", 0x11ec: "X25519MLKEM768", 0x11eb: "SecP256r1MLKEM768", 0x11ed: "SecP384r1MLKEM1024", 0x6399: "X25519Kyber768", 0x0100: "ffdhe2048", 0x0101: "ffdhe3072"}

type rd struct {
	b   []byte
	bad bool
}

func (r *rd) n(k int) []byte {
	if r.bad || len(r.b) < k {
		r.bad = true
		return nil
	}
	x := r.b[:k]
	r.b = r.b[k:]
	return x
}
func (r *rd) u8() int {
	x := r.n(1)
	if x == nil {
		return 0
	}
	return int(x[0])
}
func (r *rd) u16() int {
	x := r.n(2)
	if x == nil {
		return 0
	}
	return int(binary.BigEndian.Uint16(x))
}

func parseClientHello(a *AppInfo, b []byte, transport byte) {
	r := &rd{b: b}
	legacy := uint16(r.u16())
	r.n(32)
	r.n(r.u8())
	cs := r.n(r.u16())
	r.n(r.u8())
	if r.bad {
		return
	}
	var ciphers, exts, groups, sigalgs []uint16
	var pointFmts []uint8
	for i := 0; i+1 < len(cs); i += 2 {
		if v := binary.BigEndian.Uint16(cs[i:]); !isGREASE(v) {
			ciphers = append(ciphers, v)
		}
	}
	a.Ciphers = len(ciphers)
	maxVer := legacy
	sniPresent := false
	extData := r.n(r.u16())
	er := &rd{b: extData}
	for len(er.b) >= 4 && !er.bad {
		typ := uint16(er.u16())
		data := er.n(er.u16())
		if er.bad {
			break
		}
		if isGREASE(typ) {
			continue
		}
		exts = append(exts, typ)
		x := &rd{b: data}
		switch typ {
		case 0x0000:
			x.u16()
			if x.u8() == 0 {
				a.SNI = string(x.n(x.u16()))
				sniPresent = true
			}
		case 0x0010:
			l := &rd{b: x.n(x.u16())}
			for len(l.b) > 0 && !l.bad {
				if p := l.n(l.u8()); p != nil {
					a.ALPN = append(a.ALPN, string(p))
				}
			}
		case 0x002b:
			vs := x.n(x.u8())
			maxVer = 0
			for i := 0; i+1 < len(vs); i += 2 {
				if v := binary.BigEndian.Uint16(vs[i:]); !isGREASE(v) && v > maxVer {
					maxVer = v
				}
			}
		case 0x000a:
			gs := x.n(x.u16())
			for i := 0; i+1 < len(gs); i += 2 {
				if v := binary.BigEndian.Uint16(gs[i:]); !isGREASE(v) {
					groups = append(groups, v)
				}
			}
		case 0x000b:
			for _, f := range x.n(x.u8()) {
				pointFmts = append(pointFmts, f)
			}
		case 0x000d:
			ss := x.n(x.u16())
			for i := 0; i+1 < len(ss); i += 2 {
				sigalgs = append(sigalgs, binary.BigEndian.Uint16(ss[i:]))
			}
		case 0xfe0d:
			a.ECH = true
		}
	}
	a.TLSOffered = tlsVer(maxVer)
	for _, g := range groups {
		if n, ok := groupNames[g]; ok {
			a.Groups = append(a.Groups, n)
		} else {
			a.Groups = append(a.Groups, fmt.Sprintf("0x%04x", g))
		}
	}

	// JA3: version,ciphers,extensions,groups,point_formats → md5
	j := func(xs []uint16) string {
		s := make([]string, len(xs))
		for i, x := range xs {
			s[i] = strconv.Itoa(int(x))
		}
		return strings.Join(s, "-")
	}
	pf := make([]string, len(pointFmts))
	for i, x := range pointFmts {
		pf[i] = strconv.Itoa(int(x))
	}
	ja3 := fmt.Sprintf("%d,%s,%s,%s,%s", legacy, j(ciphers), j(exts), j(groups), strings.Join(pf, "-"))
	sum := md5.Sum([]byte(ja3))
	a.JA3 = hex.EncodeToString(sum[:])

	// JA4 (FoxIO): t13d1516h2_<sha256(ciphers)[:12]>_<sha256(exts_sigalgs)[:12]>
	ver := map[uint16]string{0x0304: "13", 0x0303: "12", 0x0302: "11", 0x0301: "10", 0x0300: "s3"}[maxVer]
	if ver == "" {
		ver = "00"
	}
	sn := "i"
	if sniPresent {
		sn = "d"
	}
	alpn := "00"
	if len(a.ALPN) > 0 && a.ALPN[0] != "" {
		v := a.ALPN[0]
		alpn = string(v[0]) + string(v[len(v)-1])
	}
	ja4a := fmt.Sprintf("%c%s%s%02d%02d%s", transport, ver, sn, min(len(ciphers), 99), min(len(exts), 99), alpn)
	hexs := func(xs []uint16, sorted bool) string {
		s := make([]string, 0, len(xs))
		for _, x := range xs {
			s = append(s, fmt.Sprintf("%04x", x))
		}
		if sorted {
			sort.Strings(s)
		}
		return strings.Join(s, ",")
	}
	h12 := func(s string) string {
		if s == "" {
			return "000000000000"
		}
		h := sha256.Sum256([]byte(s))
		return hex.EncodeToString(h[:])[:12]
	}
	var extNoSA []uint16
	for _, e := range exts {
		if e != 0x0000 && e != 0x0010 {
			extNoSA = append(extNoSA, e)
		}
	}
	c := hexs(extNoSA, true)
	if len(sigalgs) > 0 {
		c += "_" + hexs(sigalgs, false)
	}
	a.JA4 = ja4a + "_" + h12(hexs(ciphers, true)) + "_" + h12(c)
}

func parseServerHello(a *AppInfo, b []byte) {
	r := &rd{b: b}
	legacy := uint16(r.u16())
	r.n(32)
	r.n(r.u8())
	cs := uint16(r.u16())
	r.u8()
	if r.bad {
		return
	}
	a.Cipher = tls.CipherSuiteName(cs)
	a.TLSVersion = tlsVer(legacy)
	er := &rd{b: r.n(r.u16())}
	for len(er.b) >= 4 && !er.bad {
		typ := er.u16()
		data := er.n(er.u16())
		x := &rd{b: data}
		switch typ {
		case 0x002b:
			a.TLSVersion = tlsVer(uint16(x.u16()))
		case 0x0010:
			l := &rd{b: x.n(x.u16())}
			if p := l.n(l.u8()); p != nil {
				a.ALPNServer = string(p)
			}
		}
	}
}

// ---------- UDP: DNS и QUIC ----------

func (d *dpiState) feedUDP(a *AppInfo, sp, dp uint16, b []byte, fromClient bool) {
	if sp == 53 || dp == 53 || sp == 5353 || dp == 5353 {
		if parseDNS(a, b) && !fromClient {
			d.cliDone, d.srvDone = true, true
		}
		if fromClient {
			d.cliDone = true
		}
		return
	}
	if len(b) >= 7 && b[0]&0x80 != 0 { // QUIC long header
		ver := binary.BigEndian.Uint32(b[1:5])
		if ver == 1 || ver == 0x6b3343cf {
			a.L7 = "quic"
			a.QUICVersion = map[uint32]string{1: "v1", 0x6b3343cf: "v2"}[ver]
			if fromClient {
				if !d.cliDone {
					d.quicClient(a, b, ver)
				}
			} else if !d.srvDone {
				d.quicServer(a, b)
			}
			return
		}
		if ver == 0 {
			a.L7 = "quic"
			a.QUICVersion = "version negotiation"
		}
	}
	if d.pkts > 4 {
		d.cliDone, d.srvDone = true, true
	}
}

var (
	quicSaltV1 = mustHex("38762cf7f55934b34d179ae6a4c80cadccbb7f0a")
	quicSaltV2 = mustHex("0dede3def700a6db819381be6e269dcbf9bd2ed9")
)

func mustHex(s string) []byte { b, _ := hex.DecodeString(s); return b }

func hkdfLabel(secret []byte, label string, n int) []byte {
	full := "tls13 " + label
	info := make([]byte, 0, 4+len(full))
	info = append(info, byte(n>>8), byte(n), byte(len(full)))
	info = append(info, full...)
	info = append(info, 0)
	out, _ := hkdf.Expand(sha256.New, secret, string(info), n)
	return out
}

func readVarint(b []byte) (uint64, int) {
	if len(b) == 0 {
		return 0, 0
	}
	l := 1 << (b[0] >> 6)
	if len(b) < l {
		return 0, 0
	}
	v := uint64(b[0] & 0x3f)
	for i := 1; i < l; i++ {
		v = v<<8 | uint64(b[i])
	}
	return v, l
}

// quicDecrypt снимает защиту заголовка и расшифровывает Initial-пакет; возвращает plaintext-фреймы.
func quicDecrypt(pkt []byte, ver uint32, dcidForKeys []byte, side string) ([]byte, []byte) {
	if len(pkt) < 7 {
		return nil, nil
	}
	pos := 5
	dl := int(pkt[pos])
	pos++
	if pos+dl > len(pkt) {
		return nil, nil
	}
	dcid := pkt[pos : pos+dl]
	pos += dl
	if pos >= len(pkt) {
		return nil, nil
	}
	sl := int(pkt[pos])
	pos += 1 + sl
	typ := (pkt[0] >> 4) & 0x03
	wantInitial := byte(0)
	if ver == 0x6b3343cf {
		wantInitial = 1
	}
	if typ != wantInitial || pos > len(pkt) {
		return nil, dcid
	}
	tl, n := readVarint(pkt[pos:])
	if n == 0 {
		return nil, dcid
	}
	pos += n + int(tl)
	length, n := readVarint(pkt[min(pos, len(pkt)):])
	if n == 0 {
		return nil, dcid
	}
	pos += n
	pnOff := pos
	if pnOff+4+16 > len(pkt) || pnOff+int(length) > len(pkt) {
		return nil, dcid
	}
	if dcidForKeys == nil {
		dcidForKeys = dcid
	}
	salt, pfx := quicSaltV1, "quic "
	if ver == 0x6b3343cf {
		salt, pfx = quicSaltV2, "quicv2 "
	}
	initial, err := hkdf.Extract(sha256.New, dcidForKeys, salt)
	if err != nil {
		return nil, dcid
	}
	secret := hkdfLabel(initial, side+" in", 32)
	key, iv, hp := hkdfLabel(secret, pfx+"key", 16), hkdfLabel(secret, pfx+"iv", 12), hkdfLabel(secret, pfx+"hp", 16)
	hb, err := aes.NewCipher(hp)
	if err != nil {
		return nil, dcid
	}
	mask := make([]byte, 16)
	hb.Encrypt(mask, pkt[pnOff+4:pnOff+20])
	hdr := append([]byte(nil), pkt[:pnOff+4]...)
	hdr[0] ^= mask[0] & 0x0f
	pnLen := int(hdr[0]&0x03) + 1
	var pn uint64
	for i := 0; i < pnLen; i++ {
		hdr[pnOff+i] ^= mask[1+i]
		pn = pn<<8 | uint64(hdr[pnOff+i])
	}
	hdr = hdr[:pnOff+pnLen]
	nonce := append([]byte(nil), iv...)
	for i := 0; i < 8; i++ {
		nonce[11-i] ^= byte(pn >> (8 * i))
	}
	kb, err := aes.NewCipher(key)
	if err != nil {
		return nil, dcid
	}
	gcm, err := cipher.NewGCM(kb)
	if err != nil {
		return nil, dcid
	}
	plain, err := gcm.Open(nil, nonce, pkt[pnOff+pnLen:pnOff+int(length)], hdr)
	if err != nil {
		return nil, dcid
	}
	return plain, dcid
}

// quicCrypto достаёт CRYPTO-фреймы и складывает их в буфер по смещению.
func quicCrypto(frames []byte, r *reasm) {
	for len(frames) > 0 {
		t, n := readVarint(frames)
		if n == 0 {
			return
		}
		frames = frames[n:]
		switch {
		case t == 0x00 || t == 0x01:
		case t == 0x02 || t == 0x03:
			cnt := 4
			for i := 0; i < cnt; i++ {
				v, n := readVarint(frames)
				if n == 0 {
					return
				}
				frames = frames[n:]
				if i == 2 {
					cnt += int(v) * 2
				}
			}
			if t == 0x03 {
				for i := 0; i < 3; i++ {
					_, n := readVarint(frames)
					if n == 0 {
						return
					}
					frames = frames[n:]
				}
			}
		case t == 0x06:
			off, n1 := readVarint(frames)
			if n1 == 0 {
				return
			}
			l, n2 := readVarint(frames[n1:])
			if n2 == 0 || n1+n2+int(l) > len(frames) {
				return
			}
			r.addAt(int(off), frames[n1+n2:n1+n2+int(l)])
			frames = frames[n1+n2+int(l):]
		default:
			return
		}
	}
}

func (d *dpiState) quicClient(a *AppInfo, b []byte, ver uint32) {
	plain, dcid := quicDecrypt(b, ver, d.quicDCID, "client")
	if d.quicDCID == nil && dcid != nil {
		d.quicDCID, d.quicVer = append([]byte(nil), dcid...), ver
	}
	if plain == nil {
		return
	}
	quicCrypto(plain, &d.quicCli)
	n := d.quicCli.contig()
	hs := d.quicCli.buf[:n]
	if len(hs) >= 4 && hs[0] == 1 {
		need := 4 + (int(hs[1])<<16 | int(hs[2])<<8 | int(hs[3]))
		if n >= need || n >= d.quicCli.limit {
			parseClientHello(a, hs[4:min(need, n)], 'q')
			a.L7 = "quic"
			d.cliDone = true
		}
	}
}

func (d *dpiState) quicServer(a *AppInfo, b []byte) {
	if d.quicDCID == nil {
		return
	}
	plain, _ := quicDecrypt(b, d.quicVer, d.quicDCID, "server")
	if plain == nil {
		return
	}
	quicCrypto(plain, &d.quicSrv)
	n := d.quicSrv.contig()
	hs := d.quicSrv.buf[:n]
	if len(hs) >= 4 && hs[0] == 2 {
		need := 4 + (int(hs[1])<<16 | int(hs[2])<<8 | int(hs[3]))
		if n >= need {
			parseServerHello(a, hs[4:need])
			d.srvDone = true
		}
	}
}

// ---------- DNS ----------

var dnsTypes = map[uint16]string{1: "A", 2: "NS", 5: "CNAME", 6: "SOA", 12: "PTR", 15: "MX", 16: "TXT", 28: "AAAA", 33: "SRV", 64: "SVCB", 65: "HTTPS", 255: "ANY"}
var dnsRcodes = []string{"NOERROR", "FORMERR", "SERVFAIL", "NXDOMAIN", "NOTIMP", "REFUSED"}

func dnsType(t uint16) string {
	if s, ok := dnsTypes[t]; ok {
		return s
	}
	return "TYPE" + strconv.Itoa(int(t))
}

func dnsName(msg []byte, off int) (string, int) {
	var parts []string
	end := -1
	for hops := 0; off < len(msg) && hops < 64; hops++ {
		l := int(msg[off])
		switch {
		case l == 0:
			if end < 0 {
				end = off + 1
			}
			return strings.Join(parts, "."), end
		case l&0xc0 == 0xc0:
			if off+1 >= len(msg) {
				return strings.Join(parts, "."), -1
			}
			if end < 0 {
				end = off + 2
			}
			off = int(binary.BigEndian.Uint16(msg[off:]) & 0x3fff)
		default:
			if off+1+l > len(msg) {
				return strings.Join(parts, "."), -1
			}
			parts = append(parts, string(msg[off+1:off+1+l]))
			off += 1 + l
		}
	}
	return strings.Join(parts, "."), -1
}

// parseDNS заполняет запрос/ответ; true — если это ответ.
func parseDNS(a *AppInfo, m []byte) bool {
	if len(m) < 12 {
		return false
	}
	flags := binary.BigEndian.Uint16(m[2:])
	qd, an := int(binary.BigEndian.Uint16(m[4:])), int(binary.BigEndian.Uint16(m[6:]))
	if qd == 0 || qd > 4 {
		return false
	}
	a.L7 = "dns"
	name, off := dnsName(m, 12)
	if off < 0 || off+4 > len(m) {
		return false
	}
	a.DNSName = name
	a.DNSType = dnsType(binary.BigEndian.Uint16(m[off:]))
	off += 4
	isResp := flags&0x8000 != 0
	if !isResp {
		return false
	}
	if rc := int(flags & 0x0f); rc < len(dnsRcodes) {
		a.DNSRcode = dnsRcodes[rc]
	} else {
		a.DNSRcode = "RCODE" + strconv.Itoa(rc)
	}
	a.DNSAnswers = nil
	for i := 0; i < an && i < 12; i++ {
		_, o := dnsName(m, off)
		if o < 0 || o+10 > len(m) {
			break
		}
		t := binary.BigEndian.Uint16(m[o:])
		rl := int(binary.BigEndian.Uint16(m[o+8:]))
		rdata := o + 10
		if rdata+rl > len(m) {
			break
		}
		var v string
		switch t {
		case 1:
			if rl == 4 {
				v = netip.AddrFrom4([4]byte(m[rdata : rdata+4])).String()
			}
		case 28:
			if rl == 16 {
				v = netip.AddrFrom16([16]byte(m[rdata : rdata+16])).String()
			}
		case 5, 2, 12:
			v, _ = dnsName(m, rdata)
		default:
			v = fmt.Sprintf("(%d байт)", rl)
		}
		a.DNSAnswers = append(a.DNSAnswers, dnsType(t)+" "+v)
		off = rdata + rl
	}
	return true
}

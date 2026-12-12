package main

// Замер скорости между серверами. Хаб просит один сервер «отдать» данные (временный порт с TLS
// на 40 секунд, только по разовому паролю), а другой — «скачать». Поток идёт внутри TLS, как трафик
// VPN, поэтому видно и «замирание» соединения после первых килобайт (так режут зарубежные хостинги).

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	"net"
	"strconv"
	"sync"
	"time"
)

const speedMax = 32 << 20

var speedSrv struct {
	sync.Mutex
	sending bool              // идёт передача — новый замер ждёт
	wait    net.Listener      // приёмник ждёт подключения — новый замер его заменяет
	ports   map[int]time.Time // порты замеров за последние минуты — в снимок изменений не попадают
	cert    *tls.Certificate
}

func speedCert() (*tls.Certificate, error) {
	if speedSrv.cert != nil {
		return speedSrv.cert, nil
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "servstat speed"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(10 * 365 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		return nil, err
	}
	speedSrv.cert = &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}
	return speedSrv.cert, nil
}

// SpeedServe — открыть временный порт, отдать bytes байт тому, кто пришлёт token, и закрыть.
func SpeedServe(token string, bytes, want int) (int, error) {
	if len(token) < 16 {
		return 0, errors.New("короткий пароль")
	}
	if bytes <= 0 || bytes > speedMax {
		bytes = 4 << 20
	}
	speedSrv.Lock()
	defer speedSrv.Unlock()
	if speedSrv.sending {
		return 0, errors.New("уже идёт другой замер")
	}
	if speedSrv.wait != nil { // к прошлому приёмнику так и не подключились (порт закрыт) — он больше не нужен
		speedSrv.wait.Close()
		speedSrv.wait = nil
	}
	cert, err := speedCert()
	if err != nil {
		return 0, err
	}
	tc := &tls.Config{Certificates: []tls.Certificate{*cert}}
	var ln net.Listener
	if want > 0 && want < 65536 { // постоянный порт, открытый в файрволе; занят чем-то другим — случайный
		ln, err = tls.Listen("tcp", ":"+strconv.Itoa(want), tc)
	}
	if ln == nil {
		ln, err = tls.Listen("tcp", ":0", tc)
	}
	if err != nil {
		return 0, err
	}
	speedSrv.wait = ln
	port := ln.Addr().(*net.TCPAddr).Port
	if speedSrv.ports == nil {
		speedSrv.ports = map[int]time.Time{}
	}
	for p, t := range speedSrv.ports {
		if time.Since(t) > 10*time.Minute {
			delete(speedSrv.ports, p)
		}
	}
	speedSrv.ports[port] = time.Now()
	go func() {
		defer func() {
			speedSrv.Lock()
			if speedSrv.wait == ln {
				speedSrv.wait = nil
			}
			speedSrv.Unlock()
		}()
		done := time.AfterFunc(40*time.Second, func() { ln.Close() })
		defer done.Stop()
		defer ln.Close()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.SetDeadline(time.Now().Add(5 * time.Second))
			buf := make([]byte, len(token))
			if _, err := io.ReadFull(c, buf); err != nil || subtle.ConstantTimeCompare(buf, []byte(token)) != 1 {
				c.Close() // чужой — дальше ждём своего
				continue
			}
			speedSrv.Lock()
			if speedSrv.wait != ln { // пока проверяли пароль, приёмник заменили
				speedSrv.Unlock()
				c.Close()
				return
			}
			speedSrv.wait, speedSrv.sending = nil, true
			speedSrv.Unlock()
			defer func() { speedSrv.Lock(); speedSrv.sending = false; speedSrv.Unlock() }()
			c.SetDeadline(time.Now().Add(35 * time.Second))
			chunk := make([]byte, 32<<10)
			rand.Read(chunk)
			for left := bytes; left > 0; {
				n := min(left, len(chunk))
				if _, err := c.Write(chunk[:n]); err != nil {
					break
				}
				left -= n
			}
			c.Close()
			return
		}
	}()
	return port, nil
}

type SpeedResult struct {
	Bytes   int     `json:"bytes"`
	Ms      float64 `json:"ms"`
	Mbps    float64 `json:"mbps"`
	TTFB    float64 `json:"ttfb"`              // мс до первых данных
	StallAt int     `json:"stallAt,omitempty"` // сколько успело прийти до замирания (5 с без данных)
	Err     string  `json:"err,omitempty"`
}

// SpeedFetch — скачать с host:port, где ждёт SpeedServe.
func SpeedFetch(host string, port int, token, sni string, bytes int) SpeedResult {
	var r SpeedResult
	if bytes <= 0 || bytes > speedMax {
		bytes = 4 << 20
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	cfg := &tls.Config{InsecureSkipVerify: true, ServerName: sni}
	if net.ParseIP(sni) != nil {
		cfg.ServerName = ""
	}
	start := time.Now()
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: 6 * time.Second}, "tcp", addr, cfg)
	if err != nil {
		r.Err = probeErr(err)
		if r.Err == "timeout" {
			r.Err = "порт не открылся — файрвол сервера или провайдер"
		}
		return r
	}
	defer c.Close()
	if _, err := c.Write([]byte(token)); err != nil {
		r.Err = err.Error()
		return r
	}
	buf := make([]byte, 64<<10)
	t0 := time.Now()
	deadline := t0.Add(30 * time.Second)
	for r.Bytes < bytes && time.Now().Before(deadline) {
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, err := c.Read(buf)
		if n > 0 && r.Bytes == 0 {
			r.TTFB = float64(time.Since(t0).Microseconds()) / 1000
		}
		r.Bytes += n
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				r.StallAt = r.Bytes
				r.Err = "поток замер"
			} else if err != io.EOF {
				r.Err = probeErr(err)
			}
			break
		}
	}
	r.Ms = float64(time.Since(start).Microseconds()) / 1000
	if el := time.Since(t0).Seconds(); el > 0 && r.Bytes > 0 {
		if r.StallAt > 0 {
			el -= 5 // ожидание замершего потока не считаем
		}
		if el > 0 {
			r.Mbps = float64(r.Bytes) * 8 / el / 1e6
		}
	}
	if r.Bytes >= bytes {
		r.Err = ""
	} else if r.Err == "" {
		r.Err = "соединение закрылось раньше"
	}
	return r
}

// speedPort — порт открывал сам агент для замера скорости (не больше 40 секунд)
func speedPort(port int) bool {
	speedSrv.Lock()
	defer speedSrv.Unlock()
	t, ok := speedSrv.ports[port]
	return ok && time.Since(t) < 10*time.Minute
}

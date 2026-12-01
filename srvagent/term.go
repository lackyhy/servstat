package main

// Веб-терминал: оболочка root в псевдотерминале, связь с браузером по WebSocket.
// WebSocket реализован здесь же (RFC 6455, без расширений) — агент без внешних зависимостей.
// Кадры от браузера: двоичные — ввод с клавиатуры, текстовые — JSON-команды {"t":"r","c":cols,"r":rows}.
// Кадры к браузеру: двоичные — вывод терминала.

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	tiocsptlck = 0x40045431
	tiocgptn   = 0x80045430
	tiocswinsz = 0x5414
)

func ioctl(fd, req, arg uintptr) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, arg); e != 0 {
		return e
	}
	return nil
}

func openPTY() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	var unlock int32
	if err = ioctl(master.Fd(), tiocsptlck, uintptr(unsafe.Pointer(&unlock))); err != nil {
		master.Close()
		return nil, nil, err
	}
	var n uint32
	if err = ioctl(master.Fd(), tiocgptn, uintptr(unsafe.Pointer(&n))); err != nil {
		master.Close()
		return nil, nil, err
	}
	slave, err = os.OpenFile("/dev/pts/"+itoa(int(n)), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func setWinsize(f *os.File, cols, rows int) {
	if cols <= 0 || rows <= 0 || cols > 1000 || rows > 1000 {
		return
	}
	ws := [4]uint16{uint16(rows), uint16(cols), 0, 0}
	ioctl(f.Fd(), tiocswinsz, uintptr(unsafe.Pointer(&ws)))
}

func rootShell() string {
	b, _ := os.ReadFile("/etc/passwd")
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(l, ":")
		if len(f) >= 7 && f[0] == "root" && f[6] != "" {
			if _, err := os.Stat(f[6]); err == nil && !strings.HasSuffix(f[6], "nologin") {
				return f[6]
			}
		}
	}
	for _, s := range []string{"/bin/bash", "/bin/sh"} {
		if _, err := os.Stat(s); err == nil {
			return s
		}
	}
	return "/bin/sh"
}

// ---------- WebSocket ----------

type wsConn struct {
	c   net.Conn
	br  *bufio.Reader
	wmu sync.Mutex
}

func wsAccept(w http.ResponseWriter, r *http.Request) (*wsConn, error) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || r.Header.Get("Sec-WebSocket-Key") == "" {
		return nil, errors.New("нужен WebSocket")
	}
	// браузер разрешает WebSocket на чужой origin — пускаем только страницы с localhost
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		h := ""
		if err == nil {
			h = u.Hostname()
		}
		if !(h == "localhost" || h == "127.0.0.1" || h == "::1" || strings.HasSuffix(h, ".localhost")) {
			return nil, errors.New("чужой Origin")
		}
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil, errors.New("hijack не поддерживается")
	}
	sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	c, rw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}
	rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " +
		base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n")
	if err := rw.Flush(); err != nil {
		c.Close()
		return nil, err
	}
	return &wsConn{c: c, br: rw.Reader}, nil
}

// read возвращает очередное сообщение (склеивая фрагменты); ping обрабатывает сам.
func (ws *wsConn) read() (op byte, data []byte, err error) {
	var msg []byte
	var msgOp byte
	for {
		var h [2]byte
		if _, err = io.ReadFull(ws.br, h[:]); err != nil {
			return
		}
		fin, opc := h[0]&0x80 != 0, h[0]&0x0f
		masked := h[1]&0x80 != 0
		n := uint64(h[1] & 0x7f)
		switch n {
		case 126:
			var b [2]byte
			if _, err = io.ReadFull(ws.br, b[:]); err != nil {
				return
			}
			n = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			if _, err = io.ReadFull(ws.br, b[:]); err != nil {
				return
			}
			n = binary.BigEndian.Uint64(b[:])
		}
		if n > 4<<20 {
			return 0, nil, errors.New("слишком большой кадр")
		}
		var mask [4]byte
		if masked {
			if _, err = io.ReadFull(ws.br, mask[:]); err != nil {
				return
			}
		}
		p := make([]byte, n)
		if _, err = io.ReadFull(ws.br, p); err != nil {
			return
		}
		if masked {
			for i := range p {
				p[i] ^= mask[i%4]
			}
		}
		switch opc {
		case 8: // close
			ws.write(8, nil)
			return 8, nil, io.EOF
		case 9: // ping
			ws.write(10, p)
			continue
		case 10: // pong
			continue
		case 0: // продолжение
			msg = append(msg, p...)
		default:
			msgOp, msg = opc, p
		}
		if fin {
			return msgOp, msg, nil
		}
	}
}

func (ws *wsConn) write(op byte, p []byte) error {
	ws.wmu.Lock()
	defer ws.wmu.Unlock()
	hdr := []byte{0x80 | op}
	switch n := len(p); {
	case n < 126:
		hdr = append(hdr, byte(n))
	case n < 65536:
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 127)
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	ws.c.SetWriteDeadline(time.Now().Add(15 * time.Second))
	if _, err := ws.c.Write(append(hdr, p...)); err != nil {
		return err
	}
	return nil
}

// ---------- обработчик ----------

func termHandler(w http.ResponseWriter, r *http.Request) {
	ws, err := wsAccept(w, r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	defer ws.c.Close()
	fail := func(msg string) { ws.write(2, []byte("\r\n\x1b[31m"+msg+"\x1b[0m\r\n")); ws.write(8, nil) }

	master, slave, err := openPTY()
	if err != nil {
		fail("не удалось открыть псевдотерминал: " + err.Error())
		return
	}
	defer master.Close()
	cols, rows := qintStr(r.URL.Query().Get("c"), 120), qintStr(r.URL.Query().Get("r"), 32)
	setWinsize(master, cols, rows)

	sh := rootShell()
	var cmd *exec.Cmd
	if r.URL.Query().Get("tmux") == "1" {
		if tm, err := exec.LookPath("tmux"); err == nil {
			// сессия переживает закрытие вкладки: при следующем открытии — то же окно
			cmd = exec.Command(tm, "new-session", "-A", "-s", "servstat-web")
		}
	}
	if cmd == nil {
		cmd = exec.Command(sh)
		cmd.Args = []string{"-" + filepath.Base(sh)} // login shell: подтянет профиль
	}
	cmd.Dir = "/root"
	cmd.Env = []string{"TERM=xterm-256color", "COLORTERM=truecolor", "HOME=/root", "USER=root", "LOGNAME=root", "SHELL=" + sh,
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LANG=" + envOr("LANG", "C.UTF-8")}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		slave.Close()
		fail("не удалось запустить " + sh + ": " + err.Error())
		return
	}
	slave.Close()
	done := make(chan struct{})
	go func() {
		cmd.Wait()
		close(done)
		master.Close() // разбудит чтение
	}()
	defer func() {
		select {
		case <-done:
		default:
			syscall.Kill(-cmd.Process.Pid, syscall.SIGHUP)
			time.AfterFunc(2*time.Second, func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
		}
	}()

	// терминал → браузер
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				if ws.write(2, buf[:n]) != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		ws.write(2, []byte("\r\n\x1b[2m[сеанс завершён]\x1b[0m\r\n"))
		ws.write(8, nil)
		ws.c.Close()
	}()

	// браузер → терминал
	for {
		op, data, err := ws.read()
		if err != nil {
			return
		}
		switch op {
		case 2:
			master.Write(data)
		case 1:
			var m struct {
				T    string
				C, R int
				D    string
			}
			if json.Unmarshal(data, &m) == nil {
				switch m.T {
				case "r":
					setWinsize(master, m.C, m.R)
				case "i":
					master.Write([]byte(m.D))
				}
			}
		}
	}
}

func qintStr(s string, def int) int {
	if v := atoi(s); v > 0 {
		return v
	}
	return def
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

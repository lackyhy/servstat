package main

// Подробный лог подключения по каждому серверу: вывод ssh туннеля, ошибки опроса агента,
// диагностика (DNS, TCP, баннер sshd, ключи, ssh -v, состояние агента на сервере) и подсказки.
// В памяти — последние logMax записей, на диске — <данные>/logs/<id>.log (ротация по 1 МБ).

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	logMax     = 600
	logFileMax = 1 << 20
	lvlDebug   = "debug"
	lvlInfo    = "info"
	lvlOK      = "ok"
	lvlWarn    = "warn"
	lvlErr     = "err"
	lvlHint    = "hint"
	lvlOut     = "out"
)

type LogEntry struct {
	T   int64  `json:"t"`
	Lvl string `json:"lvl"`
	Src string `json:"src"`
	Msg string `json:"msg"`
	N   int    `json:"n,omitempty"` // сколько раз подряд повторилось
	key string
}

type connLog struct {
	mu   sync.Mutex
	e    []LogEntry
	path string
	name func() string
}

var numRe = regexp.MustCompile(`\d+`)

func (l *connLog) add(lvl, src, msg string) {
	msg = strings.TrimRight(msg, "\r\n ")
	if msg == "" {
		return
	}
	now := time.Now()
	key := lvl + src + numRe.ReplaceAllString(msg, "#")
	l.mu.Lock()
	// одинаковые ошибки каждые 3 секунды не плодим — считаем повторы
	// (ищем среди последних записей: ошибки ssh и опроса идут вперемешку)
	dup := -1
	if lvl != lvlOut {
		for i := len(l.e) - 1; i >= 0 && i >= len(l.e)-12; i-- {
			if l.e[i].key == key {
				dup = i
				break
			}
		}
	}
	if dup >= 0 {
		last := &l.e[dup]
		if last.N == 0 {
			last.N = 1
		}
		last.N++
		last.T, last.Msg = now.UnixMilli(), msg
		n := last.N
		l.mu.Unlock()
		if n == 10 || n == 100 || n%1000 == 0 {
			l.file(now, lvl, src, fmt.Sprintf("%s (повторов: %d)", msg, n))
		}
		return
	}
	l.e = append(l.e, LogEntry{T: now.UnixMilli(), Lvl: lvl, Src: src, Msg: msg, key: key})
	if len(l.e) > logMax {
		l.e = append(l.e[:0:0], l.e[len(l.e)-logMax:]...)
	}
	l.mu.Unlock()
	l.file(now, lvl, src, msg)
	if lvl == lvlErr || lvl == lvlWarn || lvl == lvlHint {
		name := ""
		if l.name != nil {
			name = l.name()
		}
		log.Printf("[%s] %s: %s", name, src, msg)
	}
}

func (l *connLog) addf(lvl, src, f string, a ...any) { l.add(lvl, src, fmt.Sprintf(f, a...)) }

func (l *connLog) file(t time.Time, lvl, src, msg string) {
	if l.path == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if st, err := os.Stat(l.path); err == nil && st.Size() > logFileMax {
		os.Rename(l.path, l.path+".1")
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	for _, line := range strings.Split(msg, "\n") {
		fmt.Fprintf(f, "%s %-5s %-6s %s\n", t.Format("2006-01-02 15:04:05.000"), lvl, src, line)
	}
}

func (l *connLog) list(since int64) []LogEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]LogEntry, 0, len(l.e))
	for _, e := range l.e {
		if e.T > since {
			out = append(out, e)
		}
	}
	return out
}

func (l *connLog) clear() {
	l.mu.Lock()
	l.e = nil
	l.mu.Unlock()
}

func (m *Manager) logPath(id string) string {
	if m.logDir == "" {
		return ""
	}
	return filepath.Join(m.logDir, id+".log")
}

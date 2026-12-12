package main

// Сторож: пока хаб выключен (компьютер спит), один из серверов сам проверяет остальные
// и пишет в Telegram, если какой-то перестал отвечать и когда вернулся. Хаб раз в пару минут
// присылает настройки (бот, чат, адреса) — это и есть признак «хаб на связи». Хаб молчит дольше
// заданного — сторож начинает проверки. Что было, пока хаба не было, хаб забирает себе в события.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const sentinelPath = "/var/lib/srvagent/sentinel.json"

type SentinelTarget struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Host  string `json:"host"`
	Ports []int  `json:"ports"`
}

type SentinelCfg struct {
	Token   string           `json:"token"`
	Chat    string           `json:"chat"`
	Self    string           `json:"self"`
	AwayMin int              `json:"awayMin"` // хаб молчит столько минут — начинаем
	HubGone bool             `json:"hubGone"` // писать «хаб пропал / вернулся»
	Targets []SentinelTarget `json:"targets"`
}

type SentinelLog struct {
	T    int64  `json:"t"`
	ID   string `json:"id,omitempty"`
	Down bool   `json:"down"`
	Text string `json:"text"`
}

var sentinel struct {
	sync.Mutex
	cfg     *SentinelCfg
	lastHub time.Time
	away    bool
	awayAt  time.Time
	fails   map[string]int
	downAt  map[string]time.Time
	log     []SentinelLog
}

func sentinelInit() {
	sentinel.lastHub = time.Now()
	sentinel.fails, sentinel.downAt = map[string]int{}, map[string]time.Time{}
	if b, err := os.ReadFile(sentinelPath); err == nil {
		var c SentinelCfg
		if json.Unmarshal(b, &c) == nil && c.Token != "" {
			sentinel.cfg = &c
		}
	}
	go sentinelLoop()
}

// SentinelSet — настройки от хаба (пустой токен — выключить). Возвращает накопленный журнал и очищает его.
func SentinelSet(c SentinelCfg) []SentinelLog {
	sentinel.Lock()
	defer sentinel.Unlock()
	sentinel.lastHub = time.Now()
	if c.Token == "" || c.Chat == "" {
		sentinel.cfg = nil
		os.Remove(sentinelPath)
	} else {
		if c.AwayMin <= 0 {
			c.AwayMin = 10
		}
		if old := sentinel.cfg; old == nil || old.Token != c.Token || old.Chat != c.Chat || len(old.Targets) != len(c.Targets) || old.HubGone != c.HubGone {
			b, _ := json.Marshal(c)
			os.MkdirAll("/var/lib/srvagent", 0o700)
			os.WriteFile(sentinelPath, b, 0o600)
		}
		sentinel.cfg = &c
	}
	l := sentinel.log
	sentinel.log = nil
	return l
}

func sentinelLoop() {
	for {
		time.Sleep(time.Minute)
		sentinelStep(time.Now(), time.Now().Minute()%2 == 0)
	}
}

var sentinelSendFn = sentinelSend

// sentinelStep — одна минута сторожа; check — пора проверять серверы (раз в 2 минуты)
func sentinelStep(now time.Time, check bool) {
	{
		sentinel.Lock()
		c := sentinel.cfg
		silent := now.Sub(sentinel.lastHub)
		sentinel.Unlock()
		if c == nil {
			return
		}
		away := silent > time.Duration(c.AwayMin)*time.Minute
		sentinel.Lock()
		was := sentinel.away
		sentinel.away = away
		if away && !was {
			sentinel.awayAt = now
		}
		awayAt := sentinel.awayAt
		sentinel.Unlock()
		switch {
		case away && !was:
			if c.HubGone {
				sentinelSendFn(c, fmt.Sprintf("Хаб не на связи с %s — пока за серверами смотрит <b>%s</b>", now.Add(-silent).Format("15:04"), html.EscapeString(c.Self)))
			}
		case !away && was:
			sentinel.Lock()
			for id := range sentinel.downAt { // хаб вернулся — дальше следит он
				delete(sentinel.downAt, id)
			}
			sentinel.fails = map[string]int{}
			sentinel.Unlock()
			if c.HubGone {
				sentinelSendFn(c, fmt.Sprintf("Хаб снова на связи (не было %s)", fDurRu(now.Sub(awayAt))))
			}
		}
		if !away || !check {
			return
		}
		var wg sync.WaitGroup
		res := make([]bool, len(c.Targets))
		for i, t := range c.Targets {
			wg.Add(1)
			go func(i int, t SentinelTarget) {
				defer wg.Done()
				for _, p := range t.Ports {
					cn, err := net.DialTimeout("tcp", net.JoinHostPort(t.Host, strconv.Itoa(p)), 5*time.Second)
					if err == nil {
						cn.Close()
						res[i] = true
						return
					}
				}
			}(i, t)
		}
		wg.Wait()
		for i, t := range c.Targets {
			sentinel.Lock()
			_, isDown := sentinel.downAt[t.ID]
			var msg string
			if res[i] {
				sentinel.fails[t.ID] = 0
				if isDown {
					d := now.Sub(sentinel.downAt[t.ID])
					delete(sentinel.downAt, t.ID)
					msg = fmt.Sprintf("<b>%s</b>: снова отвечает (не отвечал %s)", html.EscapeString(t.Name), fDurRu(d))
					sentinel.log = append(sentinel.log, SentinelLog{T: now.UnixMilli(), ID: t.ID, Text: fmt.Sprintf("снова отвечает — сторож %s, хаб был выключен; не отвечал %s", c.Self, fDurRu(d))})
				}
			} else {
				sentinel.fails[t.ID]++
				if sentinel.fails[t.ID] == 2 && !isDown {
					sentinel.downAt[t.ID] = now.Add(-2 * time.Minute)
					ps := make([]string, len(t.Ports))
					for j, p := range t.Ports {
						ps[j] = strconv.Itoa(p)
					}
					msg = fmt.Sprintf("<b>%s</b>: не отвечает (порты %s) — проверяет %s, хаб выключен", html.EscapeString(t.Name), strings.Join(ps, ", "), html.EscapeString(c.Self))
					sentinel.log = append(sentinel.log, SentinelLog{T: now.UnixMilli(), ID: t.ID, Down: true, Text: fmt.Sprintf("не отвечал — заметил сторож %s, пока хаб был выключен", c.Self)})
				}
			}
			if len(sentinel.log) > 200 {
				sentinel.log = sentinel.log[len(sentinel.log)-200:]
			}
			sentinel.Unlock()
			if msg != "" {
				sentinelSendFn(c, msg)
			}
		}
	}
}

func sentinelSend(c *SentinelCfg, text string) {
	b, _ := json.Marshal(map[string]any{"chat_id": c.Chat, "text": text, "parse_mode": "HTML", "disable_web_page_preview": true})
	cl := &http.Client{Timeout: 20 * time.Second}
	for try := 0; try < 3; try++ {
		resp, err := cl.Post("https://api.telegram.org/bot"+c.Token+"/sendMessage", "application/json", bytes.NewReader(b))
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return
			}
		}
		time.Sleep(10 * time.Second)
	}
}

func fDurRu(d time.Duration) string {
	m := int(d.Minutes())
	switch {
	case m < 1:
		return "меньше минуты"
	case m < 60:
		return fmt.Sprintf("%d мин", m)
	case m < 48*60:
		if m%60 == 0 {
			return fmt.Sprintf("%d ч", m/60)
		}
		return fmt.Sprintf("%d ч %d мин", m/60, m%60)
	}
	return fmt.Sprintf("%d дн. %d ч", m/1440, m%1440/60)
}

package main

// Хронология событий по серверам: пропала/вернулась связь, перезагрузка, обновление агента,
// упал/поднялся сервис, выполненная команда, бэкап, уведомление, изменения на сервере, аудит.
// Хранится в <данные>/events/<id>.jsonl (дописывается), в памяти — последние 1000 на сервер.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type Event struct {
	T     int64  `json:"t"`
	ID    string `json:"id,omitempty"` // сервер (в общей ленте)
	Kind  string `json:"kind"`         // link, reboot, agent, service, cmd, backup, notify, cert, change, audit, tunnel
	Level string `json:"level"`        // info, ok, warn, err
	Text  string `json:"text"`
}

const eventsKeep = 3000

type eventStore struct {
	mu  sync.Mutex
	dir string
	m   map[string][]Event
}

func newEventStore(dataDir string) *eventStore {
	d := filepath.Join(dataDir, "events")
	os.MkdirAll(d, 0o700)
	return &eventStore{dir: d, m: map[string][]Event{}}
}

func (es *eventStore) load(id string) []Event {
	if l, ok := es.m[id]; ok {
		return l
	}
	var l []Event
	if f, err := os.Open(filepath.Join(es.dir, id+".jsonl")); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			var e Event
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				l = append(l, e)
			}
		}
		f.Close()
		sort.SliceStable(l, func(i, j int) bool { return l[i].T < l[j].T }) // события сторожа дописаны задним числом
		if len(l) > eventsKeep {
			l = l[len(l)-eventsKeep:]
		}
	}
	es.m[id] = l
	return l
}

func (es *eventStore) add(id, kind, level, text string) {
	es.addAt(id, time.Now().UnixMilli(), kind, level, text)
}

// addAt — событие задним числом (лента остаётся упорядоченной по времени)
func (es *eventStore) addAt(id string, t int64, kind, level, text string) {
	e := Event{T: t, Kind: kind, Level: level, Text: text}
	es.mu.Lock()
	defer es.mu.Unlock()
	l := append(es.load(id), e)
	if n := len(l); n > 1 && l[n-2].T > t {
		sort.SliceStable(l, func(i, j int) bool { return l[i].T < l[j].T })
	}
	if len(l) > eventsKeep {
		l = l[len(l)-eventsKeep:]
	}
	es.m[id] = l
	p := filepath.Join(es.dir, id+".jsonl")
	if st, err := os.Stat(p); err == nil && st.Size() > 2<<20 { // файл подрезаем до того, что в памяти
		if f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
			w := bufio.NewWriter(f)
			for _, x := range l {
				b, _ := json.Marshal(x)
				w.Write(append(b, '\n'))
			}
			w.Flush()
			f.Close()
			return
		}
	}
	if f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		b, _ := json.Marshal(e)
		f.Write(append(b, '\n'))
		f.Close()
	}
}

func (es *eventStore) list(id string, limit int) []Event {
	es.mu.Lock()
	defer es.mu.Unlock()
	l := es.load(id)
	if limit > 0 && len(l) > limit {
		l = l[len(l)-limit:]
	}
	return append([]Event{}, l...)
}

// all — общая лента по всем серверам, новые сверху.
func (es *eventStore) all(ids []string, limit int) []Event {
	es.mu.Lock()
	defer es.mu.Unlock()
	var out []Event
	for _, id := range ids {
		for _, e := range es.load(id) {
			e.ID = id
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].T > out[j].T })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// event — короткий вызов из любого места хаба.
func (m *Manager) event(id, kind, level, text string) {
	if m.events != nil {
		m.events.add(id, kind, level, text)
	}
}

// ---------- наблюдатель: переходы состояний серверов ----------

type watchState struct {
	Boot      int64           `json:"boot"` // время загрузки, unix с
	Version   string          `json:"version"`
	Failed    map[string]bool `json:"failed"`
	Disk      bool            `json:"disk"`
	Via       string          `json:"via"`
	SvcInit   bool            `json:"svcInit"`   // список сервисов уже был получен — дальше пишем изменения
	Down      bool            `json:"down"`      // записано «нет связи»
	DownSince int64           `json:"downSince"` // мс, когда пропала (ещё не записано)
}

func (es *eventStore) statePath() string { return filepath.Join(es.dir, "state.json") }

func (m *Manager) eventsLoop() {
	st := map[string]*watchState{}
	if b, err := os.ReadFile(m.events.statePath()); err == nil {
		json.Unmarshal(b, &st)
	}
	time.Sleep(40 * time.Second) // туннели поднимаются после запуска хаба
	for {
		if m.watchOnce(st, time.Now()) {
			b, _ := json.Marshal(st)
			os.WriteFile(m.events.statePath(), b, 0o600)
		}
		time.Sleep(20 * time.Second)
	}
}

// watchOnce — сравнивает текущее состояние с прошлым и пишет события; true — состояние изменилось.
func (m *Manager) watchOnce(st map[string]*watchState, now time.Time) bool {
	av := agentVersion()
	changed := false
	for _, s := range m.store.List() {
		n := m.node(s.ID)
		if n == nil || s.Disabled {
			continue
		}
		cur := n.Status(s, av)
		w := st[s.ID]
		if w == nil {
			w = &watchState{Failed: map[string]bool{}}
			st[s.ID] = w
			changed = true
		}
		if w.Failed == nil {
			w.Failed = map[string]bool{}
		}
		ev := func(kind, level, text string) { m.event(s.ID, kind, level, text); changed = true }
		// связь: «нет связи» только если держится дольше 2 минут (перезапуск агента — не событие)
		if cur.State != "online" {
			if cur.State == "error" || cur.State == "noagent" {
				if w.DownSince == 0 {
					w.DownSince, changed = now.UnixMilli(), true
				} else if !w.Down && now.UnixMilli()-w.DownSince > 120_000 {
					w.Down = true
					ev("link", "err", "нет связи: "+cur.Err)
				}
			}
			continue
		}
		if w.Down {
			ev("link", "ok", "снова на связи, связи не было "+fDur(now.Sub(time.UnixMilli(w.DownSince))))
		}
		if w.Down || w.DownSince != 0 {
			w.Down, w.DownSince, changed = false, 0, true
		}
		x := cur.Sum
		if x == nil {
			continue
		}
		boot := now.Unix() - int64(x.Uptime)
		if w.Boot != 0 && boot-w.Boot > 120 {
			ev("reboot", "warn", "сервер перезагружен (загрузка в "+time.Unix(boot, 0).Format("02.01 15:04")+")")
		}
		if w.Boot == 0 || boot-w.Boot > 120 || w.Boot-boot > 120 {
			w.Boot, changed = boot, true
		}
		if w.Version != x.Version {
			if w.Version != "" {
				ev("agent", "info", "агент обновлён: "+w.Version+" → "+x.Version)
			}
			w.Version, changed = x.Version, true
		}
		n.mu.Lock()
		known := n.svcKnown
		n.mu.Unlock()
		cf := map[string]bool{}
		if !known { // ещё не опрошены — не сравниваем
			cf = w.Failed
		} else if !w.SvcInit { // первый раз — просто запоминаем
			for _, f := range cur.Failed {
				w.Failed[f] = true
			}
			w.SvcInit, changed = true, true
		}
		for _, f := range cur.Failed {
			cf[f] = true
			if !w.Failed[f] {
				ev("service", "err", "упал сервис "+f)
			}
		}
		for f := range w.Failed {
			if !cf[f] {
				ev("service", "ok", "сервис "+f+" снова работает")
			}
		}
		w.Failed = cf
		disk := x.DiskMax >= 90
		if disk != w.Disk {
			if disk {
				ev("disk", "warn", fmt.Sprintf("диск %s заполнен на %.0f%%", x.DiskMount, x.DiskMax))
			} else {
				ev("disk", "ok", fmt.Sprintf("на диске снова есть место (%.0f%%)", x.DiskMax))
			}
			w.Disk = disk
		}
		if cur.Via != w.Via {
			if cur.Via != "" {
				ev("tunnel", "warn", "прямой SSH не проходит — туннель через сервер "+cur.Via)
			} else {
				ev("tunnel", "ok", "туннель снова идёт напрямую")
			}
			w.Via = cur.Via
		}
	}
	return changed
}

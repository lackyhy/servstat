package main

// Статистика и рекорды. Мгновенные пики (опрос раз в 3 с) — трафик всех серверов вместе и каждого,
// CPU, память, нагрузка, онлайн VPN — хаб копит сам в records.json с момента появления этой функции.
// Остальное считается по истории: минутные точки (14 дней), часовые (400 дней), трафик по дням,
// инциденты, замеры скорости.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type statRec struct {
	V      float64 `json:"v"`
	At     int64   `json:"at"`
	Server string  `json:"server,omitempty"`
	N      int     `json:"n,omitempty"` // сколько серверов было в сумме
}

type liveRate struct {
	rx, tx float64
	xray   int
	t      time.Time
}

// sample — значения одного опроса; рекорд — меньшее из двух соседних опросов: одиночный выброс
// (первый замер после перезапуска агента или переподключения) рекордом не становится
type sample struct {
	v [7]float64 // rx, tx, cpu, mem, load, xray, есть xray
	t time.Time
}

var recs = struct {
	sync.Mutex
	path  string
	m     map[string]statRec
	since int64
	live  map[string]liveRate
	prev  map[string]sample
	dirty bool
}{m: map[string]statRec{}, live: map[string]liveRate{}, prev: map[string]sample{}}

const recVer = 2 // старые записи (до защиты от выбросов) сбрасываются

type recDisk struct {
	V     int                `json:"v"`
	Since int64              `json:"since"`
	Recs  map[string]statRec `json:"recs"`
}

func recInit(dir string) {
	recs.path = filepath.Join(dir, "records.json")
	var d recDisk
	if b, err := os.ReadFile(recs.path); err == nil && json.Unmarshal(b, &d) == nil && d.Recs != nil && d.V == recVer {
		recs.m, recs.since = d.Recs, d.Since
	}
	if recs.since == 0 {
		recs.since = time.Now().UnixMilli()
		recs.dirty = true
	}
	go func() {
		for range time.Tick(time.Minute) {
			recSave()
		}
	}()
}

func recSave() {
	recs.Lock()
	if !recs.dirty || recs.path == "" {
		recs.Unlock()
		return
	}
	b, _ := json.Marshal(recDisk{recVer, recs.since, recs.m})
	recs.dirty = false
	recs.Unlock()
	tmp := recs.path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, recs.path)
	}
}

func recMax(k string, v float64, now time.Time, srv string, n int) {
	if r, ok := recs.m[k]; !ok || v > r.V {
		recs.m[k] = statRec{V: v, At: now.UnixMilli(), Server: srv, N: n}
		recs.dirty = true
	}
}

// recFeed — каждый опрос агента: пики сервера и суммы по всем, кто ответил за последние 10 секунд
func recFeed(id string, sum *Summary, now time.Time) {
	if sum == nil {
		return
	}
	recs.Lock()
	defer recs.Unlock()
	if recs.path == "" {
		return
	}
	cur := sample{t: now}
	cur.v = [7]float64{sum.Rx, sum.Tx, sum.CPU, sum.Mem, sum.Load[0]}
	if sum.XrayOn != nil {
		cur.v[5], cur.v[6] = float64(*sum.XrayOn), 1
	}
	pr, ok := recs.prev[id]
	recs.prev[id] = cur
	if !ok || now.Sub(pr.t) > 10*time.Second {
		delete(recs.live, id) // после перерыва — ждём второй опрос
		return
	}
	var v [7]float64
	for i := range v {
		v[i] = min(cur.v[i], pr.v[i])
	}
	recMax("net:"+id, v[0]+v[1], now, id, 0)
	recMax("rx:"+id, v[0], now, id, 0)
	recMax("tx:"+id, v[1], now, id, 0)
	recMax("cpu:"+id, v[2], now, id, 0)
	recMax("mem:"+id, v[3], now, id, 0)
	recMax("load:"+id, v[4], now, id, 0)
	x := int(v[5])
	if v[6] > 0 {
		recMax("xray:"+id, v[5], now, id, 0)
	}
	recs.live[id] = liveRate{v[0], v[1], x, now}
	var rx, tx float64
	var xr, n int
	for k, l := range recs.live {
		if now.Sub(l.t) > 10*time.Second {
			delete(recs.live, k)
			continue
		}
		rx, tx, xr, n = rx+l.rx, tx+l.tx, xr+l.xray, n+1
	}
	recMax("total.net", rx+tx, now, "", n)
	recMax("total.rx", rx, now, "", n)
	recMax("total.tx", tx, now, "", n)
	recMax("total.xray", float64(xr), now, "", n)
}

type statPeak struct {
	V      float64 `json:"v"`
	At     int64   `json:"at"`
	Server string  `json:"server,omitempty"`
	Name   string  `json:"name,omitempty"`
}

func (m *Manager) statsJSON(now time.Time) map[string]any {
	servers := m.store.List()
	name := map[string]string{}
	for _, s := range servers {
		name[s.ID] = s.Name
	}
	recs.Lock()
	live := map[string]statRec{}
	for k, v := range recs.m {
		if v.Server != "" {
			v.Server = name[v.Server]
			if v.Server == "" {
				continue // сервер удалён
			}
		}
		live[k] = v
	}
	since := recs.since
	recs.Unlock()

	// по истории: пики минутных средних, сумма всех серверов по минутам, трафик по дням
	type perSrv struct {
		ID     string   `json:"id"`
		Name   string   `json:"name"`
		Net    statPeak `json:"net"` // средняя за минуту
		CPU    statPeak `json:"cpu"`
		Mem    statPeak `json:"mem"`
		Disk   statPeak `json:"disk"`
		Load   statPeak `json:"load"`
		Total  uint64   `json:"total"` // байт за всё время
		Month  uint64   `json:"month"`
		BestD  string   `json:"bestDay"`
		BestV  uint64   `json:"bestDayV"`
		Days   int      `json:"days"` // дней в истории трафика
		Uptime float64  `json:"uptime"`
		Cores  int      `json:"cores"`
		MemTot uint64   `json:"memTotal"`
		Xray   int      `json:"xrayUsers"`
		Ping   float64  `json:"ping"`
	}
	byMin := map[int64]float64{}
	dayTot := map[string]uint64{}
	monTot := map[string]uint64{}
	var all, month uint64
	curMon := now.Format("2006-01")
	var per []perSrv
	av := agentVersion()
	for _, s := range servers {
		p := perSrv{ID: s.ID, Name: s.Name}
		if nd := m.node(s.ID); nd != nil {
			st := nd.Status(s, av)
			if x := st.Sum; x != nil {
				p.Uptime, p.Cores, p.MemTot, p.Xray = x.Uptime, x.NumCPU, x.MemTotal, x.XrayUsers
			}
			if st.Ping != nil {
				p.Ping = st.Ping.Avg
			}
		}
		sm := m.metrics.get(s.ID)
		sm.mu.Lock()
		upd := func(pk *statPeak, v float64, t float64) {
			if v > pk.V {
				pk.V, pk.At = v, int64(t)
			}
		}
		for _, src := range [][]mpt{sm.Hour, sm.Min} {
			for _, pt := range src {
				upd(&p.Net, pt[3]+pt[4], pt[0])
				upd(&p.CPU, pt[1], pt[0])
				upd(&p.Mem, pt[2], pt[0])
				upd(&p.Disk, pt[5], pt[0])
				upd(&p.Load, pt[6], pt[0])
			}
		}
		for _, pt := range sm.Min {
			byMin[int64(pt[0])] += pt[3] + pt[4]
		}
		for d, v := range sm.Days {
			t := v[0] + v[1]
			p.Total += t
			p.Days++
			dayTot[d] += t
			if len(d) >= 7 {
				monTot[d[:7]] += t
			}
			if strings.HasPrefix(d, curMon) {
				p.Month += t
			}
			if t > p.BestV {
				p.BestD, p.BestV = d, t
			}
		}
		sm.mu.Unlock()
		all += p.Total
		month += p.Month
		per = append(per, p)
	}
	var minPeak statPeak
	for t, v := range byMin {
		if v > minPeak.V {
			minPeak.V, minPeak.At = v, t
		}
	}
	bestDay, bestDayV := "", uint64(0)
	for d, v := range dayTot {
		if v > bestDayV {
			bestDay, bestDayV = d, v
		}
	}
	bestMon, bestMonV := "", uint64(0)
	for d, v := range monTot {
		if v > bestMonV {
			bestMon, bestMonV = d, v
		}
	}
	// трафик по дням за 30 дней — для графика
	var last30 [][2]any
	for i := 29; i >= 0; i-- {
		d := now.AddDate(0, 0, -i).Format("2006-01-02")
		last30 = append(last30, [2]any{d, dayTot[d]})
	}
	sort.Slice(per, func(i, j int) bool { return per[i].Total > per[j].Total })

	// инциденты за 30 дней
	type incStat struct {
		Total    int            `json:"total"`
		ByRule   map[string]int `json:"byRule"`
		ByServer map[string]int `json:"byServer"`
		Longest  *Incident      `json:"longest,omitempty"`
		LongName string         `json:"longName,omitempty"`
	}
	is := incStat{ByRule: map[string]int{}, ByServer: map[string]int{}}
	if m.notify != nil {
		m.notify.mu.Lock()
		var longD int64
		for _, x := range m.notify.incs {
			if now.Sub(time.UnixMilli(x.Start)) > 30*24*time.Hour {
				continue
			}
			is.Total++
			is.ByRule[x.Rule]++
			if n := name[x.Server]; n != "" {
				is.ByServer[n]++
			}
			end := x.End
			if end == 0 {
				end = now.UnixMilli()
			}
			if d := end - x.Start; d > longD {
				longD = d
				c := *x
				c.Text, c.Notes, c.Meta = "", nil, nil
				is.Longest, is.LongName = &c, name[x.Server]
			}
		}
		m.notify.mu.Unlock()
	}

	// скорость между серверами: лучшая и худшая пара по последним замерам
	var fast, slow map[string]any
	if speeds != nil {
		speeds.mu.Lock()
		for src, row := range speeds.Cells {
			for dst, r := range row {
				if r == nil || r.Mbps <= 0 || name[src] == "" || name[dst] == "" {
					continue
				}
				e := map[string]any{"from": name[src], "to": name[dst], "mbps": r.Mbps, "t": r.T}
				if fast == nil || r.Mbps > fast["mbps"].(float64) {
					fast = e
				}
				if slow == nil || r.Mbps < slow["mbps"].(float64) {
					slow = e
				}
			}
		}
		speeds.mu.Unlock()
	}

	return map[string]any{
		"since": since, "live": live,
		"minPeak": minPeak, "bestDay": bestDay, "bestDayV": bestDayV, "bestMonth": bestMon, "bestMonthV": bestMonV,
		"allTime": all, "month": month, "days30": last30, "servers": per, "incidents": is,
		"speedFast": fast, "speedSlow": slow,
	}
}

func (a *API) statsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/heatmap", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		metric := q.Get("metric")
		if metric != "cpu" && metric != "mem" && metric != "load" {
			metric = "net"
		}
		weeks := 4
		if n, err := strconv.Atoi(q.Get("weeks")); err == nil && n >= 1 && n <= 52 {
			weeks = n
		}
		writeJSON(w, a.m.heatmap(metric, q.Get("server"), weeks, time.Now()))
	})
	mux.HandleFunc("GET /api/stats", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, a.m.statsJSON(time.Now()))
	})
}

// heatmap — средняя нагрузка по дню недели и часу за последние недели: когда парк спит, когда занят.
// metric: net (приём+отдача, байт/с), cpu (%), mem (%), load. server: id или "" — все вместе
// (трафик складывается, остальное усредняется).
func (m *Manager) heatmap(metric, server string, weeks int, now time.Time) map[string]any {
	idx := map[string]int{"cpu": 1, "mem": 2, "load": 6}[metric]
	from := now.AddDate(0, 0, -7*weeks).UnixMilli()
	byT := map[int64][2]float64{} // час → сумма, сколько серверов
	for _, s := range m.store.List() {
		if server != "" && s.ID != server {
			continue
		}
		sm := m.metrics.get(s.ID)
		sm.mu.Lock()
		for _, p := range sm.Hour {
			t := int64(p[0])
			if t < from {
				continue
			}
			v := p[3] + p[4]
			if idx > 0 {
				v = p[idx]
			}
			x := byT[t]
			byT[t] = [2]float64{x[0] + v, x[1] + 1}
		}
		sm.mu.Unlock()
	}
	var sum, cnt [7][24]float64
	for t, x := range byT {
		v := x[0]
		if metric != "net" && x[1] > 0 {
			v /= x[1]
		}
		tm := time.UnixMilli(t).In(now.Location())
		d := (int(tm.Weekday()) + 6) % 7 // понедельник — 0
		sum[d][tm.Hour()] += v
		cnt[d][tm.Hour()]++
	}
	grid := make([][]*float64, 7)
	for d := 0; d < 7; d++ {
		grid[d] = make([]*float64, 24)
		for h := 0; h < 24; h++ {
			if cnt[d][h] > 0 {
				v := sum[d][h] / cnt[d][h]
				grid[d][h] = &v
			}
		}
	}
	// самое тихое и самое занятое окно в 3 часа (по всем дням: обычная неделя)
	type win struct {
		Day, Hour int
		V         float64
	}
	var quiet, busy *win
	for d := 0; d < 7; d++ {
		for h := 0; h < 24; h++ {
			s, n := 0.0, 0
			for k := 0; k < 3; k++ {
				dd, hh := d, h+k
				if hh >= 24 {
					dd, hh = (d+1)%7, hh-24
				}
				if g := grid[dd][hh]; g != nil {
					s += *g
					n++
				}
			}
			if n < 3 {
				continue
			}
			w := &win{d, h, s / 3}
			if quiet == nil || w.V < quiet.V {
				quiet = w
			}
			if busy == nil || w.V > busy.V {
				busy = w
			}
		}
	}
	return map[string]any{"grid": grid, "quiet": quiet, "busy": busy, "weeks": weeks, "metric": metric, "points": len(byT)}
}

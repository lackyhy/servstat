package main

// История метрик в хабе: из опросов агентов (раз в 3 с) копятся минутные точки за 14 дней и часовые
// за 400 дней по каждому серверу, плюс трафик по дням без ограничения срока. Хранится в
// <данные>/metrics/<id>.json.gz. При первом подключении история подтягивается у агента (до 30 дней).
// По ней строятся общие графики: суммарный трафик, сравнение серверов, тренды за месяцы.

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	minKeep  = 14 * 24 * 60 // минутные точки — 14 дней
	hourKeep = 400 * 24     // часовые — 400 дней
	nMetric  = 6            // cpu, mem, rx, tx, disk, load
)

var metricIdx = map[string]int{"cpu": 0, "mem": 1, "rx": 2, "tx": 3, "disk": 4, "load": 5}

// mpt — точка: [время мс, cpu %, mem %, rx Б/с, tx Б/с, диск %, LA1]
type mpt [nMetric + 1]float64

type macc struct {
	start int64
	n     int
	sum   [nMetric]float64
}

func (a *macc) add(v [nMetric]float64) {
	a.n++
	for i := range v {
		a.sum[i] += v[i]
	}
}

func (a *macc) point() mpt {
	var p mpt
	p[0] = float64(a.start)
	for i := 0; i < nMetric; i++ {
		p[i+1] = math.Round(a.sum[i]/float64(max(a.n, 1))*100) / 100
	}
	return p
}

type srvMetrics struct {
	mu         sync.Mutex
	Min        []mpt                `json:"min"`
	Hour       []mpt                `json:"hour"`
	Days       map[string][2]uint64 `json:"days"` // 2006-01-02 → [rx, tx] байт (по данным агента)
	am, ah     macc
	dirty      bool
	Backfilled bool      `json:"backfilled,omitempty"` // история агента уже подтянута
	tried      time.Time // последняя попытка — повторяем не чаще раза в 2 минуты (агент мог перезапускаться)
	gap        int64     // мс: с этого момента у хаба нет точек (был выключен) — дописать из истории агента
}

type metricStore struct {
	mu  sync.Mutex
	dir string
	m   map[string]*srvMetrics
}

func newMetricStore(dataDir string) *metricStore {
	d := filepath.Join(dataDir, "metrics")
	os.MkdirAll(d, 0o700)
	ms := &metricStore{dir: d, m: map[string]*srvMetrics{}}
	go func() {
		for range time.Tick(5 * time.Minute) {
			ms.saveAll()
		}
	}()
	return ms
}

func (ms *metricStore) get(id string) *srvMetrics {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if s, ok := ms.m[id]; ok {
		return s
	}
	s := &srvMetrics{Days: map[string][2]uint64{}}
	if f, err := os.Open(filepath.Join(ms.dir, id+".json.gz")); err == nil {
		if zr, err := gzip.NewReader(f); err == nil {
			json.NewDecoder(zr).Decode(s)
		}
		f.Close()
		if s.Days == nil {
			s.Days = map[string][2]uint64{}
		}
	}
	// пропуски за последние сутки, оставшиеся с прошлых запусков, — тоже дописать у агента
	day := time.Now().Add(-24 * time.Hour).UnixMilli()
	for i := 1; i < len(s.Min); i++ {
		if a := int64(s.Min[i-1][0]); a >= day && int64(s.Min[i][0])-a > 3*60e3 {
			s.gap = a
			break
		}
	}
	ms.m[id] = s
	return s
}

func (ms *metricStore) saveAll() {
	ms.mu.Lock()
	ids := make([]string, 0, len(ms.m))
	for id := range ms.m {
		ids = append(ids, id)
	}
	ms.mu.Unlock()
	for _, id := range ids {
		s := ms.get(id)
		s.mu.Lock()
		if !s.dirty {
			s.mu.Unlock()
			continue
		}
		s.dirty = false
		tmp := filepath.Join(ms.dir, id+".json.gz.tmp")
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err == nil {
			zw := gzip.NewWriter(f)
			err = json.NewEncoder(zw).Encode(s)
			zw.Close()
			f.Close()
		}
		s.mu.Unlock()
		if err == nil {
			os.Rename(tmp, filepath.Join(ms.dir, id+".json.gz"))
		}
	}
}

// feed — очередной успешный опрос агента.
func (ms *metricStore) feed(id string, sum *Summary, now time.Time) {
	s := ms.get(id)
	v := [nMetric]float64{sum.CPU, sum.Mem, sum.Rx, sum.Tx, sum.DiskMax, sum.Load[0]}
	s.mu.Lock()
	defer s.mu.Unlock()
	min := now.Truncate(time.Minute).UnixMilli()
	// пропуск: последняя точка старше 3 минут — хаб не опрашивал агента (выключен, сон, нет связи)
	last := int64(0)
	if s.am.n > 0 {
		last = s.am.start
	} else if len(s.Min) > 0 {
		last = int64(s.Min[len(s.Min)-1][0])
	}
	if last > 0 && min-last > 3*60e3 && (s.gap == 0 || last < s.gap) {
		s.gap = last
	}
	if s.am.n > 0 && s.am.start != min {
		p := s.am.point()
		s.Min = append(s.Min, p)
		if len(s.Min) > minKeep {
			s.Min = s.Min[len(s.Min)-minKeep:]
		}
		hour := time.UnixMilli(int64(p[0])).Truncate(time.Hour).UnixMilli()
		if s.ah.n > 0 && s.ah.start != hour {
			s.Hour = append(s.Hour, s.ah.point())
			if len(s.Hour) > hourKeep {
				s.Hour = s.Hour[len(s.Hour)-hourKeep:]
			}
			s.ah = macc{}
		}
		if s.ah.n == 0 {
			s.ah.start = hour
		}
		var pv [nMetric]float64
		copy(pv[:], p[1:])
		s.ah.add(pv)
		s.am = macc{}
		s.dirty = true
	}
	if s.am.n == 0 {
		s.am.start = min
	}
	s.am.add(v)
	for _, d := range sum.Usage { // байты по дням: агент — источник истины, храним дольше него
		if cur, ok := s.Days[d.D]; !ok || cur[0] != d.Rx || cur[1] != d.Tx {
			s.Days[d.D] = [2]uint64{d.Rx, d.Tx}
			s.dirty = true
		}
	}
}

// backfillFrom — дописать из истории агента то, чего у хаба нет: при первом подключении — всё, что агент
// накопил, потом — каждый пропуск (хаб был выключен, компьютер спал, не было связи). У агента минутные
// точки за сутки и 10-минутные за 30 дней. Пропуск замечает feed (gap), повтор — не чаще раза в 2 минуты.
func (ms *metricStore) backfillFrom(id string, port int) {
	s := ms.get(id)
	s.mu.Lock()
	if (s.Backfilled && s.gap == 0) || time.Since(s.tried) < 2*time.Minute {
		s.mu.Unlock()
		return
	}
	s.tried = time.Now()
	needLong := !s.Backfilled || (s.gap > 0 && time.Since(time.UnixMilli(s.gap)) > 23*time.Hour)
	s.mu.Unlock()
	type hp struct {
		T                      int64
		CPU, Mem, Rx, Tx, Load float64
	}
	fetch := func(rng string) ([]hp, bool) {
		resp, err := (&http.Client{Timeout: 60 * time.Second}).Get(fmt.Sprintf("http://127.0.0.1:%d/api/history?range=%s", port, rng))
		if err != nil {
			log.Printf("история метрик %s: агент не отдал историю (%s): %v", id, rng, err)
			return nil, false
		}
		defer resp.Body.Close()
		var r struct{ Points []hp }
		if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&r); err != nil {
			return nil, false
		}
		return r.Points, true
	}
	day, ok := fetch("24h")
	if !ok {
		return
	}
	var long []hp
	if needLong {
		if long, ok = fetch("720h"); !ok {
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// диск агент в историю не пишет — берём последнее известное значение до точки
	diskAt := func(src []mpt, t int64) float64 {
		k := sort.Search(len(src), func(i int) bool { return int64(src[i][0]) > t })
		if k > 0 {
			return src[k-1][5]
		}
		if len(src) > 0 {
			return src[0][5]
		}
		return 0
	}
	// минутные: только минуты, которых нет; текущую (ещё копится) не трогаем
	have := make(map[int64]bool, len(s.Min))
	for _, p := range s.Min {
		have[time.UnixMilli(int64(p[0])).Truncate(time.Minute).UnixMilli()] = true
	}
	var mins []mpt
	for _, p := range day {
		m := time.UnixMilli(p.T).Truncate(time.Minute).UnixMilli()
		if have[m] || (s.am.n > 0 && m >= s.am.start) {
			continue
		}
		have[m] = true
		mins = append(mins, mpt{float64(m), p.CPU, p.Mem, p.Rx, p.Tx, diskAt(s.Min, m), p.Load})
	}
	if len(mins) > 0 {
		s.Min = append(s.Min, mins...)
		sort.Slice(s.Min, func(a, b int) bool { return s.Min[a][0] < s.Min[b][0] })
		if len(s.Min) > minKeep {
			s.Min = s.Min[len(s.Min)-minKeep:]
		}
	}
	// часовые: из 10-минутных агента и из только что добавленных минутных — для часов, которых нет
	haveH := make(map[int64]bool, len(s.Hour))
	for _, p := range s.Hour {
		haveH[int64(p[0])] = true
	}
	acc := map[int64]*macc{}
	add := func(t int64, v [nMetric]float64) {
		h := time.UnixMilli(t).Truncate(time.Hour).UnixMilli()
		if haveH[h] || (s.ah.n > 0 && h >= s.ah.start) || h >= time.Now().Truncate(time.Hour).UnixMilli() {
			return
		}
		a := acc[h]
		if a == nil {
			a = &macc{start: h}
			acc[h] = a
		}
		a.add(v)
	}
	for _, p := range long {
		add(p.T, [nMetric]float64{p.CPU, p.Mem, p.Rx, p.Tx, diskAt(s.Min, p.T), p.Load})
	}
	if len(long) == 0 {
		for _, p := range mins {
			var v [nMetric]float64
			copy(v[:], p[1:])
			add(int64(p[0]), v)
		}
	}
	var hours []mpt
	for _, a := range acc {
		hours = append(hours, a.point())
	}
	if len(hours) > 0 {
		s.Hour = append(s.Hour, hours...)
		sort.Slice(s.Hour, func(a, b int) bool { return s.Hour[a][0] < s.Hour[b][0] })
		if len(s.Hour) > hourKeep {
			s.Hour = s.Hour[len(s.Hour)-hourKeep:]
		}
	}
	s.dirty, s.Backfilled, s.gap = true, true, 0
	if len(mins)+len(hours) > 0 {
		log.Printf("история метрик %s: дописано у агента %d минутных и %d часовых точек", id, len(mins), len(hours))
	}
}

type seriesOut struct {
	ID     string       `json:"id"`
	Name   string       `json:"name"`
	Points [][2]float64 `json:"points"`
}

// Series — значения метрики за период, не больше maxPts точек на сервер (средние по корзинам).
func (ms *metricStore) Series(id, metric string, from, to int64, maxPts int) [][2]float64 {
	k, ok := metricIdx[metric]
	net := metric == "net"
	if !ok && !net {
		return nil
	}
	s := ms.get(id)
	s.mu.Lock()
	src := s.Min
	if from >= time.Now().Add(-47*time.Hour).UnixMilli() && len(s.Min) > 0 && int64(s.Min[0][0]) > from+3600e3 {
		// минутных не хватает на начало периода — впереди часовые до первой минутной
		first := int64(s.Min[0][0])
		var pre []mpt
		for _, p := range s.Hour {
			if int64(p[0])+3600e3 <= first {
				pre = append(pre, p)
			}
		}
		src = append(pre, s.Min...)
	} else if from < time.Now().Add(-47*time.Hour).UnixMilli() || len(s.Min) == 0 {
		src = s.Hour
		// хвост, который ещё не собрался в часы, — из минутных
		if len(s.Hour) > 0 {
			last := int64(s.Hour[len(s.Hour)-1][0]) + 3600e3
			for _, p := range s.Min {
				if int64(p[0]) >= last {
					src = append(append([]mpt{}, s.Hour...), p)
				}
			}
		} else {
			src = s.Min
		}
	}
	var pts [][2]float64
	for _, p := range src {
		if t := int64(p[0]); t >= from && t <= to {
			v := p[k+1]
			if net {
				v = p[3] + p[4]
			}
			pts = append(pts, [2]float64{p[0], v})
		}
	}
	s.mu.Unlock()
	if len(pts) <= maxPts || maxPts <= 0 {
		return pts
	}
	// по корзинам времени
	span := float64(to-from) / float64(maxPts)
	var out [][2]float64
	var bt, bs float64
	var bn int
	cur := -1
	for _, p := range pts {
		b := int((p[0] - float64(from)) / span)
		if b != cur && bn > 0 {
			out = append(out, [2]float64{bt / float64(bn), bs / float64(bn)})
			bt, bs, bn = 0, 0, 0
		}
		cur = b
		bt += p[0]
		bs += p[1]
		bn++
	}
	if bn > 0 {
		out = append(out, [2]float64{bt / float64(bn), bs / float64(bn)})
	}
	return out
}

// Monthly — трафик по месяцам: 2006-01 → [rx, tx].
func (ms *metricStore) Monthly(id string) map[string][2]uint64 {
	s := ms.get(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string][2]uint64{}
	for d, v := range s.Days {
		if len(d) >= 7 {
			m := out[d[:7]]
			out[d[:7]] = [2]uint64{m[0] + v[0], m[1] + v[1]}
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	k := make([]string, 0, len(m))
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}

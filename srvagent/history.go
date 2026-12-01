package main

// Долгая история метрик и учёт трафика по дням.
// Короткая история (10 мин, шаг 2 с) живёт в SysMon; здесь — средние за минуту (сутки)
// и за 10 минут (30 дней), плюс байты по дням для лимитов тарифа VPS.
// Всё сохраняется в /var/lib/srvagent/history.json и переживает перезапуск и обновления.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	histPath  = "/var/lib/srvagent/history.json"
	h1Max     = 24 * 60     // минутные точки за сутки
	h10Max    = 30 * 24 * 6 // 10-минутные за 30 дней
	usageDays = 400
)

type HPoint struct {
	T    int64   `json:"t"`
	CPU  float64 `json:"cpu"`
	Mem  float64 `json:"mem"`
	Rx   float64 `json:"rx"`
	Tx   float64 `json:"tx"`
	DR   float64 `json:"dr"`
	DW   float64 `json:"dw"`
	Load float64 `json:"load"`
	CPUx float64 `json:"cpuMax,omitempty"` // пик за интервал — чтобы короткие всплески не терялись в среднем
	RxX  float64 `json:"rxMax,omitempty"`
	TxX  float64 `json:"txMax,omitempty"`
}

type DayUsage struct {
	D  string `json:"d"` // 2006-01-02 (часовой пояс сервера)
	Rx uint64 `json:"rx"`
	Tx uint64 `json:"tx"`
}

type accum struct {
	start int64
	n     int
	sum   HPoint
	max   HPoint
}

func (a *accum) add(s Sample) {
	a.n++
	a.sum.CPU += s.CPU
	a.sum.Mem += s.Mem
	a.sum.Rx += s.Rx
	a.sum.Tx += s.Tx
	a.sum.DR += s.DR
	a.sum.DW += s.DW
	a.sum.Load += s.Load
	a.max.CPU = max(a.max.CPU, s.CPU)
	a.max.Rx = max(a.max.Rx, s.Rx)
	a.max.Tx = max(a.max.Tx, s.Tx)
}

func (a *accum) point() HPoint {
	n := float64(max(a.n, 1))
	return HPoint{T: a.start, CPU: r1(a.sum.CPU / n), Mem: r1(a.sum.Mem / n), Rx: r1(a.sum.Rx / n), Tx: r1(a.sum.Tx / n),
		DR: r1(a.sum.DR / n), DW: r1(a.sum.DW / n), Load: r2(a.sum.Load / n), CPUx: r1(a.max.CPU), RxX: r1(a.max.Rx), TxX: r1(a.max.Tx)}
}

func (a *accum) addPoint(p HPoint) { // для 10-минутного уровня из минутных точек
	a.n++
	a.sum.CPU += p.CPU
	a.sum.Mem += p.Mem
	a.sum.Rx += p.Rx
	a.sum.Tx += p.Tx
	a.sum.DR += p.DR
	a.sum.DW += p.DW
	a.sum.Load += p.Load
	a.max.CPU = max(a.max.CPU, p.CPUx)
	a.max.Rx = max(a.max.Rx, p.RxX)
	a.max.Tx = max(a.max.Tx, p.TxX)
}

func r1(f float64) float64 { return float64(int64(f*10+0.5)) / 10 }
func r2(f float64) float64 { return float64(int64(f*100+0.5)) / 100 }

type LongHist struct {
	mu    sync.Mutex
	H1    []HPoint            `json:"h1"`
	H10   []HPoint            `json:"h10"`
	Usage []DayUsage          `json:"usage"`
	Xray  map[string]XrayDays `json:"xray,omitempty"` // email → трафик по дням (снимки счётчиков 3x-ui)
	a1    accum
	a10   accum
	dirty bool
}

var hist = loadHist()

func loadHist() *LongHist {
	h := &LongHist{}
	if b, err := os.ReadFile(histPath); err == nil {
		json.Unmarshal(b, h)
	}
	if h.Xray == nil {
		h.Xray = map[string]XrayDays{}
	}
	return h
}

func (h *LongHist) Save() {
	h.mu.Lock()
	if !h.dirty {
		h.mu.Unlock()
		return
	}
	b, err := json.Marshal(h)
	h.dirty = false
	h.mu.Unlock()
	if err != nil {
		return
	}
	os.MkdirAll(filepath.Dir(histPath), 0o755)
	tmp := histPath + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, histPath)
	}
}

func (h *LongHist) SaveLoop() {
	for range time.Tick(5 * time.Minute) {
		h.Save()
	}
}

// addSample — каждые 2 с из SysMon; dRx/dTx — байты на «внешних» интерфейсах с прошлого замера.
func (h *LongHist) addSample(s Sample, dRx, dTx uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := time.UnixMilli(s.T)
	if dRx > 0 || dTx > 0 {
		d := t.Format("2006-01-02")
		if n := len(h.Usage); n == 0 || h.Usage[n-1].D != d {
			h.Usage = append(h.Usage, DayUsage{D: d})
			if len(h.Usage) > usageDays {
				h.Usage = h.Usage[len(h.Usage)-usageDays:]
			}
		}
		h.Usage[len(h.Usage)-1].Rx += dRx
		h.Usage[len(h.Usage)-1].Tx += dTx
		h.dirty = true
	}
	minute := t.Truncate(time.Minute).UnixMilli()
	if h.a1.n > 0 && h.a1.start != minute {
		p := h.a1.point()
		h.H1 = append(h.H1, p)
		if len(h.H1) > h1Max {
			h.H1 = h.H1[len(h.H1)-h1Max:]
		}
		ten := time.UnixMilli(p.T).Truncate(10 * time.Minute).UnixMilli()
		if h.a10.n > 0 && h.a10.start != ten {
			h.H10 = append(h.H10, h.a10.point())
			if len(h.H10) > h10Max {
				h.H10 = h.H10[len(h.H10)-h10Max:]
			}
			h.a10 = accum{}
		}
		if h.a10.n == 0 {
			h.a10.start = ten
		}
		h.a10.addPoint(p)
		h.a1 = accum{}
		h.dirty = true
	}
	if h.a1.n == 0 {
		h.a1.start = minute
	}
	h.a1.add(s)
}

// Range — точки за период: до суток минутные, дальше 10-минутные.
func (h *LongHist) Range(d time.Duration) []HPoint {
	h.mu.Lock()
	defer h.mu.Unlock()
	src := h.H1
	if d > 24*time.Hour {
		src = h.H10
	}
	from := time.Now().Add(-d).UnixMilli()
	out := []HPoint{}
	for _, p := range src {
		if p.T >= from {
			out = append(out, p)
		}
	}
	return out
}

func (h *LongHist) Days(n int) []DayUsage {
	h.mu.Lock()
	defer h.mu.Unlock()
	u := h.Usage
	if len(u) > n {
		u = u[len(u)-n:]
	}
	return append([]DayUsage{}, u...)
}

// внешний интерфейс: всё, кроме lo, docker, мостов, veth и прочих виртуальных
var virtIfPrefixes = []string{"lo", "docker", "br-", "veth", "virbr", "cni", "flannel", "cali", "vxlan", "kube", "lxc", "lxd", "podman", "cilium", "weave", "dummy", "tun", "tap", "wg", "tailscale", "zt"}

func countedIf(name string) bool {
	for _, p := range virtIfPrefixes {
		if strings.HasPrefix(name, p) {
			return false
		}
	}
	return true
}

package main

// Адреса серверов в реестре блокировок РКН. Раз в сутки хаб скачивает выгрузку реестра
// (antifilter.download: отдельные IP и подсети) и проверяет все адреса всех серверов.

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var rkn = struct {
	sync.Mutex
	dir   string
	ips   map[netip.Addr]bool
	nets  []netip.Prefix
	at    time.Time // когда списки обновлены
	err   string
	since map[string]int64 // «id ip» → когда впервые увидели в реестре
}{since: map[string]int64{}}

var rknLists = map[string]string{
	"ip":     "https://antifilter.download/list/ip.lst",
	"subnet": "https://antifilter.download/list/subnet.lst",
}

func rknInit(dir string) {
	rkn.dir = dir
	rknLoad() // что скачано раньше — сразу, не дожидаясь сети
}

func rknFile(kind string) string { return filepath.Join(rkn.dir, "rkn-"+kind+".lst") }

func rknLoad() {
	ips := map[netip.Addr]bool{}
	var nets []netip.Prefix
	var at time.Time
	for kind := range rknLists {
		f, err := os.Open(rknFile(kind))
		if err != nil {
			continue
		}
		if st, err := f.Stat(); err == nil && (at.IsZero() || st.ModTime().Before(at)) {
			at = st.ModTime()
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			l := strings.TrimSpace(sc.Text())
			if l == "" || l[0] == '#' {
				continue
			}
			if strings.Contains(l, "/") {
				if p, err := netip.ParsePrefix(l); err == nil {
					if p.Bits() == p.Addr().BitLen() {
						ips[p.Addr()] = true
					} else {
						nets = append(nets, p.Masked())
					}
				}
			} else if a, err := netip.ParseAddr(l); err == nil {
				ips[a] = true
			}
		}
		f.Close()
	}
	rkn.Lock()
	if len(ips) > 0 || len(nets) > 0 {
		rkn.ips, rkn.nets, rkn.at = ips, nets, at
	}
	rkn.Unlock()
}

func rknFetch() error {
	cl := &http.Client{Timeout: 2 * time.Minute}
	for kind, u := range rknLists {
		resp, err := cl.Get(u)
		if err != nil {
			return err
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			return fmt.Errorf("%s: %s", u, resp.Status)
		}
		tmp := rknFile(kind) + ".tmp"
		f, err := os.Create(tmp)
		if err != nil {
			resp.Body.Close()
			return err
		}
		n, err := io.Copy(f, io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		f.Close()
		if err != nil || n < 10 {
			os.Remove(tmp)
			return fmt.Errorf("%s: пустой ответ", u)
		}
		if err := os.Rename(tmp, rknFile(kind)); err != nil {
			return err
		}
	}
	rknLoad()
	return nil
}

func (m *Manager) rknLoop() {
	for {
		rkn.Lock()
		stale := time.Since(rkn.at) > 20*time.Hour
		rkn.Unlock()
		if stale {
			err := rknFetch()
			rkn.Lock()
			rkn.err = ""
			if err != nil {
				rkn.err = err.Error()
			}
			rkn.Unlock()
		}
		time.Sleep(time.Hour)
	}
}

// rknCheck — какие адреса сервера в реестре: «1.2.3.4» (сам адрес) или «1.2.3.4 в 1.2.0.0/16»
func rknCheck(id string, addrs []string) []string {
	rkn.Lock()
	defer rkn.Unlock()
	if rkn.ips == nil && rkn.nets == nil {
		return nil
	}
	var res []string
	seen := map[string]bool{}
	for _, s := range addrs {
		a, err := netip.ParseAddr(s)
		if err != nil || seen[s] || !a.IsGlobalUnicast() || a.IsPrivate() {
			continue
		}
		seen[s] = true
		hit := ""
		if rkn.ips[a] {
			hit = s
		} else {
			for _, p := range rkn.nets {
				if p.Contains(a) {
					hit = s + " в подсети " + p.String()
					break
				}
			}
		}
		k := id + " " + s
		if hit == "" {
			delete(rkn.since, k)
			continue
		}
		if rkn.since[k] == 0 {
			rkn.since[k] = time.Now().UnixMilli()
		}
		res = append(res, hit)
	}
	return res
}

// serverAddrs — внешние адреса сервера: с интерфейсов и тот, к которому подключается хаб
func (n *Node) serverAddrs() []string {
	var res []string
	if n.sum != nil {
		for _, ip := range n.sum.IPs {
			if ip.Public {
				res = append(res, ip.IP)
			}
		}
	}
	if n.pingIP != "" && net.ParseIP(n.pingIP) != nil {
		res = append(res, n.pingIP)
	}
	return res
}

func (a *API) rknRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/rkn", func(w http.ResponseWriter, r *http.Request) {
		rkn.Lock()
		out := map[string]any{"updated": rkn.at.UnixMilli(), "ips": len(rkn.ips), "nets": len(rkn.nets), "err": rkn.err}
		rkn.Unlock()
		writeJSON(w, out)
	})
}

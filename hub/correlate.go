package main

// Общая причина у нескольких инцидентов. Если за пару минут пропало несколько серверов одного
// хостера — это, скорее всего, хостер; если почти все серверы разных хостеров — интернет у этого
// компьютера; если порты не открываются с серверов одной страны — блокировка со стороны этой страны.
// Такие инциденты приходят одним сообщением с причиной в заголовке, а не россыпью.
// Чтобы соседи успели появиться, новые «нет связи» ждут до отправки 90 секунд (блокировки и так
// приходят пачкой — по итогам одного круга проверки связности).

import (
	"fmt"
	"html"
	"sort"
	"strings"
	"time"
)

const incHold = 90 * time.Second

var holdRules = map[string]bool{"offline": true}

type incGroup struct {
	cause string // HTML: заголовок с причиной
	incs  []*Incident
}

// correlate — разложить новые инциденты на группы с общей причиной и остальные.
// geo — где стоит сервер (nil, если неизвестно), total — сколько серверов включено.
func correlate(fresh []*Incident, geo func(id string) *SrvGeo, total int) (groups []incGroup, rest []*Incident) {
	used := map[*Incident]bool{}
	take := func(cause string, xs []*Incident) {
		sort.Slice(xs, func(i, j int) bool { return xs[i].Text < xs[j].Text })
		for _, x := range xs {
			used[x] = true
		}
		groups = append(groups, incGroup{cause, xs})
	}
	isp := func(id string) string {
		if g := geo(id); g != nil {
			if g.ISP != "" {
				return g.ISP
			}
			return g.AS
		}
		return ""
	}
	var off []*Incident
	for _, x := range fresh {
		if x.Rule == "offline" {
			off = append(off, x)
		}
	}
	// почти все серверы разных хостеров сразу — дело в этом компьютере
	hosters := map[string]bool{}
	for _, x := range off {
		hosters[isp(x.Server)] = true
	}
	if len(off) >= 3 && len(hosters) >= 2 && float64(len(off)) >= 0.6*float64(total) {
		take(fmt.Sprintf("недоступны %d из %d серверов у разных хостеров — вероятно, пропал интернет или VPN у этого компьютера, а не у серверов", len(off), total), off)
	} else {
		byISP := map[string][]*Incident{}
		for _, x := range off {
			if h := isp(x.Server); h != "" {
				byISP[h] = append(byISP[h], x)
			}
		}
		for _, h := range sortedKeys(byISP) {
			if xs := byISP[h]; len(xs) >= 2 {
				take(fmt.Sprintf("недоступны %d сервера у хостера %s — вероятно, проблема у хостера", len(xs), html.EscapeString(h)), xs)
			}
		}
	}
	// блокировки: с серверов одной страны (два и больше источника) или с одного сервера на многие
	byCC, bySrc := map[string][]*Incident{}, map[string][]*Incident{}
	srcs := map[string]map[string]bool{}
	for _, x := range fresh {
		if x.Rule != "mesh" || used[x] {
			continue
		}
		src := x.Meta["srcId"]
		if src == "" || src == "hub" {
			continue
		}
		bySrc[src] = append(bySrc[src], x)
		if g := geo(src); g != nil && g.CC != "" {
			cc := g.CC
			if g.Country != "" {
				cc = g.Country
			}
			byCC[cc] = append(byCC[cc], x)
			if srcs[cc] == nil {
				srcs[cc] = map[string]bool{}
			}
			srcs[cc][src] = true
		}
	}
	for _, cc := range sortedKeys(byCC) {
		var xs []*Incident
		for _, x := range byCC[cc] {
			if !used[x] {
				xs = append(xs, x)
			}
		}
		if len(xs) >= 2 && len(srcs[cc]) >= 2 {
			take("с серверов в стране «"+html.EscapeString(cc)+"» не открываются серверы в других странах — похоже на блокировку на стороне этой страны", xs)
		}
	}
	for _, src := range sortedKeys(bySrc) {
		var xs []*Incident
		for _, x := range bySrc[src] {
			if !used[x] {
				xs = append(xs, x)
			}
		}
		if len(xs) >= 2 {
			take(fmt.Sprintf("с сервера %s не открываются %d других — похоже, проблема с сетью у него или блокируют на его стороне", html.EscapeString(xs[0].Meta["src"]), len(xs)), xs)
		}
	}
	for _, x := range fresh {
		if !used[x] {
			rest = append(rest, x)
		}
	}
	return
}

// groupMsg — одно сообщение на группу инцидентов с общей причиной
func groupMsg(g incGroup) string {
	var b strings.Builder
	b.WriteString("<b>Похоже, общая причина</b>: " + g.cause)
	for _, inc := range g.incs {
		b.WriteString("\n• " + inc.Text)
	}
	b.WriteString("\n<i>подробности и кнопки — /incidents</i>")
	return b.String()
}

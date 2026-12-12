package main

// Где находится IP и чей он: страна, регион, город, координаты, часовой пояс, провайдер,
// тип адреса (хостинг, прокси/VPN, мобильный) — ip-api.com, запасной ipwho.is;
// владелец сети, даты регистрации и abuse-контакт — RDAP (rdap.org → нужный регистратор).
// Запросы делает сам сервер и спрашивает только про свои адреса; кэш вместе с остальными сведениями — 6 часов.
// Плюс часы сервера: системный часовой пояс и синхронизация времени.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type IPGeo struct {
	Country     string  `json:"country,omitempty"`
	CountryCode string  `json:"countryCode,omitempty"`
	Region      string  `json:"region,omitempty"`
	City        string  `json:"city,omitempty"`
	Zip         string  `json:"zip,omitempty"`
	Lat         float64 `json:"lat,omitempty"`
	Lon         float64 `json:"lon,omitempty"`
	TZ          string  `json:"tz,omitempty"`
	ISP         string  `json:"isp,omitempty"`
	Org         string  `json:"org,omitempty"`
	AS          string  `json:"as,omitempty"` // «AS24940 Hetzner Online GmbH»
	Domain      string  `json:"domain,omitempty"`
	Hosting     *bool   `json:"hosting,omitempty"`
	Proxy       *bool   `json:"proxy,omitempty"`
	Mobile      *bool   `json:"mobile,omitempty"`
	Source      string  `json:"source"`
}

type IPNetInfo struct {
	Name       string `json:"name,omitempty"`   // имя сети у регистратора
	Handle     string `json:"handle,omitempty"` // например, 203.0.113.0 - 203.0.113.255
	Range      string `json:"range,omitempty"`
	Owner      string `json:"owner,omitempty"`
	Country    string `json:"country,omitempty"`
	Registered string `json:"registered,omitempty"`
	Changed    string `json:"changed,omitempty"`
	Abuse      string `json:"abuse,omitempty"`
	Source     string `json:"source,omitempty"`
}

var geoHTTP = &http.Client{Timeout: 12 * time.Second}

func getJSON(ctx context.Context, url string, v any) error {
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	req.Header.Set("User-Agent", "servstat-agent")
	req.Header.Set("Accept", "application/json, application/rdap+json")
	resp, err := geoHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(v)
}

func lookupGeo(ctx context.Context, ip string) *IPGeo {
	var a struct {
		Status, Message, Country, CountryCode, RegionName, City, Zip, Timezone, ISP, Org, AS, ASName string
		Lat, Lon                                                                                     float64
		Mobile, Proxy, Hosting                                                                       bool
	}
	if err := getJSON(ctx, "http://ip-api.com/json/"+ip+"?lang=ru&fields=status,message,country,countryCode,regionName,city,zip,lat,lon,timezone,isp,org,as,asname,mobile,proxy,hosting", &a); err == nil && a.Status == "success" {
		return &IPGeo{Country: a.Country, CountryCode: a.CountryCode, Region: a.RegionName, City: a.City, Zip: a.Zip,
			Lat: a.Lat, Lon: a.Lon, TZ: a.Timezone, ISP: a.ISP, Org: a.Org, AS: a.AS,
			Hosting: &a.Hosting, Proxy: &a.Proxy, Mobile: &a.Mobile, Source: "ip-api.com"}
	}
	var b struct {
		Success                       bool
		Country, Region, City, Postal string
		CountryCode                   string `json:"country_code"`
		Latitude, Longitude           float64
		Connection                    struct {
			ASN              int
			Org, ISP, Domain string
		}
		Timezone struct{ ID string }
	}
	if err := getJSON(ctx, "https://ipwho.is/"+ip+"?lang=ru", &b); err == nil && b.Success {
		g := &IPGeo{Country: b.Country, CountryCode: b.CountryCode, Region: b.Region, City: b.City, Zip: b.Postal,
			Lat: b.Latitude, Lon: b.Longitude, TZ: b.Timezone.ID, ISP: b.Connection.ISP, Org: b.Connection.Org,
			Domain: b.Connection.Domain, Source: "ipwho.is"}
		if b.Connection.ASN > 0 {
			g.AS = fmt.Sprintf("AS%d %s", b.Connection.ASN, b.Connection.Org)
		}
		return g
	}
	return nil
}

// RDAP: сеть, владелец, даты и abuse-адрес (abuse-контакт часто вложен в запись владельца)
func lookupRDAP(ctx context.Context, ip string) *IPNetInfo {
	type entity struct {
		Roles    []string          `json:"roles"`
		VCard    []json.RawMessage `json:"vcardArray"`
		Entities []json.RawMessage `json:"entities"`
		Handle   string            `json:"handle"`
	}
	var r struct {
		Name         string `json:"name"`
		Handle       string `json:"handle"`
		StartAddress string `json:"startAddress"`
		EndAddress   string `json:"endAddress"`
		Country      string `json:"country"`
		Port43       string `json:"port43"`
		Events       []struct {
			Action string `json:"eventAction"`
			Date   string `json:"eventDate"`
		} `json:"events"`
		Entities []json.RawMessage `json:"entities"`
		Remarks  []struct {
			Description []string `json:"description"`
		} `json:"remarks"`
	}
	if err := getJSON(ctx, "https://rdap.org/ip/"+ip, &r); err != nil {
		return nil
	}
	n := &IPNetInfo{Name: r.Name, Handle: r.Handle, Country: r.Country, Source: r.Port43}
	if r.StartAddress != "" {
		n.Range = r.StartAddress + " – " + r.EndAddress
	}
	for _, e := range r.Events {
		d := e.Date
		if len(d) >= 10 {
			d = d[:10]
		}
		switch e.Action {
		case "registration":
			n.Registered = d
		case "last changed":
			n.Changed = d
		}
	}
	// vcard: ["vcard", [["fn",{},"text","Имя"], ["email",{},"text","abuse@…"], …]]
	vfield := func(vc []json.RawMessage, key string) string {
		if len(vc) < 2 {
			return ""
		}
		var props [][]any
		if json.Unmarshal(vc[1], &props) != nil {
			return ""
		}
		for _, p := range props {
			if len(p) >= 4 && p[0] == key {
				if s, ok := p[3].(string); ok {
					return s
				}
			}
		}
		return ""
	}
	var walk func(raw []json.RawMessage, depth int)
	walk = func(raw []json.RawMessage, depth int) {
		if depth > 3 {
			return
		}
		for _, x := range raw {
			var e entity
			if json.Unmarshal(x, &e) != nil {
				continue
			}
			for _, role := range e.Roles {
				switch role {
				case "abuse":
					if n.Abuse == "" {
						n.Abuse = vfield(e.VCard, "email")
					}
				case "registrant":
					if n.Owner == "" {
						n.Owner = vfield(e.VCard, "fn")
					}
				}
			}
			walk(e.Entities, depth+1)
		}
	}
	walk(r.Entities, 0)
	return n
}

// часы сервера: системный часовой пояс и синхронизация времени (NTP)
type ClockInfo struct {
	Now    int64  `json:"now"`
	TZ     string `json:"tz,omitempty"`
	Offset int    `json:"offset"` // секунд к UTC
	Abbr   string `json:"abbr,omitempty"`
	NTP    string `json:"ntp,omitempty"` // yes / no / пусто — неизвестно
}

func clockInfo() ClockInfo {
	now := time.Now()
	abbr, off := now.Zone()
	c := ClockInfo{Now: now.UnixMilli(), Offset: off, Abbr: abbr}
	if b, err := os.ReadFile("/etc/timezone"); err == nil {
		c.TZ = strings.TrimSpace(string(b))
	}
	if c.TZ == "" {
		if l, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
			if i := strings.Index(l, "zoneinfo/"); i >= 0 {
				c.TZ = l[i+len("zoneinfo/"):]
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "timedatectl", "show", "-p", "NTPSynchronized", "--value").Output(); err == nil {
		c.NTP = strings.TrimSpace(string(out))
	}
	return c
}

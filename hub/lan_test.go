package main

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLANGuard(t *testing.T) {
	lan.Lock()
	lan.s = LANSettings{User: "servstat", Password: "pa-ss", Port: 9443}
	lan.sessions, lan.fails = map[string]time.Time{}, map[string][]time.Time{}
	lan.Unlock()
	mux := http.NewServeMux()
	mux.HandleFunc("/x", func(w http.ResponseWriter, r *http.Request) {
		if !fromLAN(r) {
			t.Error("fromLAN false")
		}
		w.Write([]byte("ok"))
	})
	h := lanGuard(mux)
	do := func(path string, f func(*http.Request)) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "192.168.1.50:5555"
		if f != nil {
			f(r)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := do("/x", nil); w.Code != 401 || !strings.Contains(w.Header().Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("без пароля: %d", w.Code)
	}
	w := do("/x", func(r *http.Request) { r.SetBasicAuth("servstat", "pa-ss") })
	if w.Code != 200 {
		t.Fatalf("с паролем: %d", w.Code)
	}
	ck := w.Result().Cookies()
	if len(ck) != 1 || !ck[0].Secure || !ck[0].HttpOnly {
		t.Fatalf("cookie: %+v", ck)
	}
	if w := do("/x", func(r *http.Request) { r.AddCookie(ck[0]) }); w.Code != 200 {
		t.Fatalf("по cookie: %d", w.Code)
	}
	if w := do("/api/lan", func(r *http.Request) { r.AddCookie(ck[0]) }); w.Code != 403 {
		t.Fatalf("/api/lan из сети: %d", w.Code)
	}
	for i := 0; i < 10; i++ {
		do("/x", func(r *http.Request) { r.SetBasicAuth("servstat", "bad") })
	}
	if w := do("/x", func(r *http.Request) { r.SetBasicAuth("servstat", "pa-ss") }); w.Code != 429 {
		t.Fatalf("после 10 ошибок: %d", w.Code)
	}
}

func TestLANServe(t *testing.T) {
	dir := t.TempDir()
	mux := http.NewServeMux()
	mux.HandleFunc("/x", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	lan.Lock()
	lan.fp, lan.srv = "", nil
	lan.Unlock()
	initLAN(dir, mux)
	lan.Lock()
	lan.s.Port = 19443
	lan.s.Enabled = true
	lanStartLocked()
	pass, fp, e := lan.s.Password, lan.fp, lan.err
	lan.Unlock()
	defer func() { lan.Lock(); lanStopLocked(); lan.Unlock() }()
	if e != "" || len(pass) != 19 || len(fp) != 64 {
		t.Fatalf("старт: err=%q pass=%q fp=%q", e, pass, fp)
	}
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, Timeout: 5 * time.Second}
	req, _ := http.NewRequest("GET", "https://127.0.0.1:19443/x", nil)
	req.SetBasicAuth("servstat", pass)
	resp, err := c.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("https: %v %v", err, resp)
	}
	resp.Body.Close()
	q, err := qrEncode(lanAppLink("192.168.1.5"))
	if err != nil || q.size < 21 {
		t.Fatal(err)
	}
}

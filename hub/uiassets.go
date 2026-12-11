package main

// Веб-интерфейс собирается из ui/: index.html (разметка), app.css и ui/js/NN-имя.js.
// Скрипты склеиваются по порядку имён в один app.js — в браузере это тот же единый скрипт,
// что и раньше, поэтому функции из разных файлов видят друг друга как прежде.
// К ссылкам добавляется отпечаток содержимого (?v=…), чтобы после обновления не брался старый кэш.

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"sort"
	"strings"
)

//go:embed ui
var uiFS embed.FS

type uiBundle struct {
	index, js, css []byte
	hash           string
}

var ui = buildUI()

func buildUI() uiBundle {
	var b uiBundle
	b.css, _ = uiFS.ReadFile("ui/app.css")
	names, _ := fs.Glob(uiFS, "ui/js/*.js")
	sort.Strings(names)
	var js bytes.Buffer
	for _, n := range names {
		src, _ := uiFS.ReadFile(n)
		js.WriteString("// ---- " + strings.TrimPrefix(n, "ui/js/") + "\n")
		js.Write(src)
		if !bytes.HasSuffix(src, []byte("\n")) {
			js.WriteByte('\n')
		}
	}
	b.js = js.Bytes()
	idx, _ := uiFS.ReadFile("ui/index.html")
	h := sha256.New()
	h.Write(idx)
	h.Write(b.css)
	h.Write(b.js)
	b.hash = hex.EncodeToString(h.Sum(nil))[:12]
	b.index = bytes.ReplaceAll(idx, []byte("{{v}}"), []byte(b.hash))
	return b
}

func serveUI(mux *http.ServeMux) {
	send := func(ct string, body []byte) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Cache-Control", "no-store")
			w.Write(body)
		}
	}
	mux.HandleFunc("GET /{$}", send("text/html; charset=utf-8", ui.index))
	mux.HandleFunc("GET /assets/app.js", send("text/javascript; charset=utf-8", ui.js))
	mux.HandleFunc("GET /assets/app.css", send("text/css; charset=utf-8", ui.css))
}

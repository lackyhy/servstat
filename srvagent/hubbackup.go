package main

// Хранилище резервных копий хаба: хаб раз в сутки присылает зашифрованный архив своих данных
// (зашифрован паролем на стороне хаба — агент содержимое не видит и расшифровать не может).
// Лежат в /var/lib/srvagent/hub-backup, хранятся последние 7.

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"syscall"
	"time"
)

const (
	hubBackupDir  = "/var/lib/srvagent/hub-backup"
	hubBackupKeep = 7
	hubBackupMax  = 512 << 20
)

var hubBackupName = regexp.MustCompile(`^servstat-[0-9]{8}-[0-9]{4,6}\.ssb$`)

type hubBackupFile struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

func hubBackupList() []hubBackupFile {
	out := []hubBackupFile{}
	es, _ := os.ReadDir(hubBackupDir)
	for _, e := range es {
		if !hubBackupName.MatchString(e.Name()) {
			continue
		}
		if fi, err := e.Info(); err == nil {
			out = append(out, hubBackupFile{e.Name(), fi.Size(), fi.ModTime().UnixMilli()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out
}

func hubBackupStore(name string, r io.Reader) (hubBackupFile, error) {
	if !hubBackupName.MatchString(name) {
		return hubBackupFile{}, fmt.Errorf("неверное имя копии")
	}
	if err := os.MkdirAll(hubBackupDir, 0o700); err != nil {
		return hubBackupFile{}, err
	}
	tmp := filepath.Join(hubBackupDir, "."+name+".tmp")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return hubBackupFile{}, err
	}
	n, err := io.Copy(f, io.LimitReader(r, hubBackupMax+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > hubBackupMax {
		err = fmt.Errorf("копия больше %d МБ", hubBackupMax>>20)
	}
	if err != nil {
		os.Remove(tmp)
		return hubBackupFile{}, err
	}
	dst := filepath.Join(hubBackupDir, name)
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return hubBackupFile{}, err
	}
	// старые — прочь, остаются последние 7
	for i, x := range hubBackupList() {
		if i >= hubBackupKeep {
			os.Remove(filepath.Join(hubBackupDir, x.Name))
		}
	}
	return hubBackupFile{name, n, time.Now().UnixMilli()}, nil
}

func hubBackupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/hubbackup", func(w http.ResponseWriter, r *http.Request) {
		var free uint64
		var st syscall.Statfs_t
		if syscall.Statfs("/var/lib", &st) == nil {
			free = st.Bavail * uint64(st.Bsize)
		}
		writeJSON(w, map[string]any{"files": hubBackupList(), "dir": hubBackupDir, "free": free})
	})
	mux.HandleFunc("POST /api/hubbackup", func(w http.ResponseWriter, r *http.Request) {
		f, err := hubBackupStore(r.URL.Query().Get("name"), r.Body)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, f)
	})
	mux.HandleFunc("GET /api/hubbackup/file", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("name")
		if !hubBackupName.MatchString(name) {
			writeErr(w, 400, "неверное имя копии")
			return
		}
		f, err := os.Open(filepath.Join(hubBackupDir, name))
		if err != nil {
			writeErr(w, 404, "копии нет")
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		io.Copy(w, f)
	})
}

package main

// Фоновые задания агента (продление сертификатов, перезапуски): вывод построчно, результат.

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

type Job struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Lines []string `json:"lines"`
	Done  bool     `json:"done"`
	OK    bool     `json:"ok"`
	Err   string   `json:"err,omitempty"`
	Start int64    `json:"start"`
	mu    sync.Mutex
}

var jobs = struct {
	sync.Mutex
	m map[string]*Job
}{m: map[string]*Job{}}

func (j *Job) Log(s string) {
	j.mu.Lock()
	j.Lines = append(j.Lines, time.Now().Format("15:04:05")+"  "+s)
	if len(j.Lines) > 3000 {
		j.Lines = j.Lines[len(j.Lines)-3000:]
	}
	j.mu.Unlock()
}

func (j *Job) Logf(f string, a ...any) { j.Log(fmt.Sprintf(f, a...)) }

func StartJob(title string, fn func(*Job) error) *Job {
	b := make([]byte, 4)
	rand.Read(b)
	j := &Job{ID: hex.EncodeToString(b), Title: title, Lines: []string{}, Start: time.Now().UnixMilli()}
	jobs.Lock()
	jobs.m[j.ID] = j
	for id, o := range jobs.m { // старые задания не копим
		if time.Since(time.UnixMilli(o.Start)) > 6*time.Hour {
			delete(jobs.m, id)
		}
	}
	jobs.Unlock()
	go func() {
		err := fn(j)
		j.mu.Lock()
		j.Done, j.OK = true, err == nil
		if err != nil {
			j.Err = err.Error()
		}
		j.mu.Unlock()
		if err != nil {
			j.Log("✗ " + err.Error())
		} else {
			j.Log("✓ готово")
		}
		certCache.Lock() // сертификаты могли поменяться
		certCache.at = time.Time{}
		certCache.Unlock()
	}()
	return j
}

func GetJob(id string) (map[string]any, bool) {
	jobs.Lock()
	j := jobs.m[id]
	jobs.Unlock()
	if j == nil {
		return nil, false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return map[string]any{"id": j.ID, "title": j.Title, "lines": append([]string{}, j.Lines...), "done": j.Done, "ok": j.OK, "err": j.Err}, true
}

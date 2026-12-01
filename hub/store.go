package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type Server struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Host      string   `json:"host"` // user@host или алиас из ~/.ssh/config
	Port      int      `json:"port"` // SSH-порт (0 = из ssh config / 22)
	AgentPort int      `json:"agentPort"`
	LocalPort int      `json:"localPort"`
	Tags      []string `json:"tags"`
	Added     int64    `json:"added"`
	Disabled  bool     `json:"disabled"`

	// лимит трафика тарифа VPS
	TrafficLimitGB  float64 `json:"trafficLimitGb,omitempty"`  // 0 — без лимита
	TrafficResetDay int     `json:"trafficResetDay,omitempty"` // число месяца, когда тариф обнуляет счётчик (0 = 1-е)
	TrafficMode     string  `json:"trafficMode,omitempty"`     // что считает хостер: sum (приём+отдача), out, in, max
}

type Store struct {
	mu      sync.Mutex
	path    string
	servers []Server
	mtime   time.Time // время файла, который мы видели/записали последним
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.\-]*(@[A-Za-z0-9_.\-:]+)?$`)

func LoadStore(path string) (*Store, error) {
	s := &Store{path: path}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.servers); err != nil {
		return nil, err
	}
	if st, err := os.Stat(path); err == nil {
		s.mtime = st.ModTime()
	}
	return s, nil
}

// ReloadIfChanged перечитывает servers.json, если его поменяли снаружи (скопировали с другой машины, правка руками).
func (s *Store) ReloadIfChanged() bool {
	st, err := os.Stat(s.path)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if st.ModTime().Equal(s.mtime) {
		return false
	}
	b, err := os.ReadFile(s.path)
	if err != nil {
		return false
	}
	var list []Server
	if json.Unmarshal(b, &list) != nil {
		return false // файл записывается или сломан — попробуем в следующий раз
	}
	s.servers, s.mtime = list, st.ModTime()
	return true
}

func (s *Store) saveLocked() error {
	b, _ := json.MarshalIndent(s.servers, "", "  ")
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	if st, err := os.Stat(s.path); err == nil {
		s.mtime = st.ModTime()
	}
	return nil
}

func (s *Store) List() []Server {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]Server(nil), s.servers...)
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

func (s *Store) Get(id string) (Server, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.servers {
		if x.ID == id {
			return x, true
		}
	}
	return Server{}, false
}

func newID() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func normalize(x *Server) error {
	x.Host = strings.TrimSpace(x.Host)
	x.Name = strings.TrimSpace(x.Name)
	if !hostRe.MatchString(x.Host) {
		return errors.New("неверный адрес: нужно user@host, host или алиас из ~/.ssh/config")
	}
	if x.Port < 0 || x.Port > 65535 {
		return errors.New("неверный SSH-порт")
	}
	if x.AgentPort == 0 {
		x.AgentPort = 9300
	}
	if x.AgentPort < 1 || x.AgentPort > 65535 {
		return errors.New("неверный порт агента")
	}
	if x.TrafficLimitGB < 0 || x.TrafficLimitGB > 1e7 {
		return errors.New("неверный лимит трафика")
	}
	if x.TrafficResetDay < 0 || x.TrafficResetDay > 31 {
		return errors.New("день сброса трафика: 1–31")
	}
	switch x.TrafficMode {
	case "", "sum", "out", "in", "max":
	default:
		return errors.New("неверный режим учёта трафика")
	}
	if x.Name == "" {
		x.Name = x.Host
		if i := strings.IndexByte(x.Name, '@'); i >= 0 {
			x.Name = x.Name[i+1:]
		}
	}
	var tags []string
	for _, t := range x.Tags {
		if t = strings.TrimSpace(t); t != "" {
			tags = append(tags, t)
		}
	}
	x.Tags = tags
	return nil
}

func (s *Store) Add(x Server) (Server, error) {
	if err := normalize(&x); err != nil {
		return x, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.servers {
		if o.Host == x.Host && o.Port == x.Port && o.AgentPort == x.AgentPort {
			return x, errors.New("этот сервер уже добавлен: " + o.Name)
		}
	}
	x.ID = newID()
	x.Added = time.Now().Unix()
	x.LocalPort = s.freePortLocked(0)
	s.servers = append(s.servers, x)
	return x, s.saveLocked()
}

func (s *Store) Update(id string, fn func(*Server) error) (Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.servers {
		if s.servers[i].ID == id {
			c := s.servers[i]
			if err := fn(&c); err != nil {
				return c, err
			}
			if err := normalize(&c); err != nil {
				return c, err
			}
			s.servers[i] = c
			return c, s.saveLocked()
		}
	}
	return Server{}, errors.New("сервер не найден")
}

func (s *Store) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.servers {
		if s.servers[i].ID == id {
			s.servers = append(s.servers[:i], s.servers[i+1:]...)
			return s.saveLocked()
		}
	}
	return errors.New("сервер не найден")
}

// ReassignPort выдаёт серверу новый свободный локальный порт (если старый занят чужим процессом).
func (s *Store) ReassignPort(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.servers {
		if s.servers[i].ID == id {
			s.servers[i].LocalPort = s.freePortLocked(s.servers[i].LocalPort)
			s.saveLocked()
			return s.servers[i].LocalPort
		}
	}
	return 0
}

func (s *Store) freePortLocked(avoid int) int {
	used := map[int]bool{avoid: true}
	for _, x := range s.servers {
		used[x.LocalPort] = true
	}
	for p := 19301; p < 19999; p++ {
		if !used[p] && portFree(p) {
			return p
		}
	}
	return 19301
}

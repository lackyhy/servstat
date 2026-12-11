package main

// Настройки хаба (<данные>/hub-settings.json): автообновление агентов и частота бэкапов.
// Внешний вид (тема, акцент) хранится в браузере — это настройка экрана, а не хаба.

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type HubSettings struct {
	AutoUpdateAgents bool `json:"autoUpdateAgents"` // после обновления хаба обновлять агентов самому
	BackupHours      int  `json:"backupHours"`      // как часто бэкапить конфиги; 0 — не бэкапить автоматически
}

var hubSet = struct {
	sync.Mutex
	s    HubSettings
	path string
}{s: HubSettings{BackupHours: 24}}

func loadHubSettings(dataDir string) {
	hubSet.Lock()
	defer hubSet.Unlock()
	hubSet.path = filepath.Join(dataDir, "hub-settings.json")
	if b, err := os.ReadFile(hubSet.path); err == nil {
		json.Unmarshal(b, &hubSet.s)
	}
}

func getHubSettings() HubSettings {
	hubSet.Lock()
	defer hubSet.Unlock()
	return hubSet.s
}

func saveHubSettings(s HubSettings) error {
	if s.BackupHours < 0 || s.BackupHours > 24*30 {
		s.BackupHours = 24
	}
	hubSet.Lock()
	defer hubSet.Unlock()
	hubSet.s = s
	b, _ := json.MarshalIndent(s, "", " ")
	return os.WriteFile(hubSet.path, b, 0o600)
}

func backupInterval() time.Duration {
	h := getHubSettings().BackupHours
	if h <= 0 {
		return 0
	}
	return time.Duration(h) * time.Hour
}

// autoUpdateLoop — если включено, раз в 15 минут обновляет устаревших агентов на серверах на связи, по одному.
func (m *Manager) autoUpdateLoop() {
	time.Sleep(90 * time.Second)
	for {
		if getHubSettings().AutoUpdateAgents {
			av := agentVersion()
			for _, s := range m.store.List() {
				n := m.node(s.ID)
				if n == nil || s.Disabled {
					continue
				}
				st := n.Status(s, av)
				if st.State != "online" || !st.Outdated || st.Busy != "" {
					continue
				}
				log.Printf("[%s] автообновление агента %s → %s", s.Name, st.Sum.Version, av)
				j := m.RunInstall(s)
				for i := 0; i < 120 && !j.IsDone(); i++ { // ждём, пока поставится, — по одному серверу за раз
					time.Sleep(2 * time.Second)
				}
			}
		}
		time.Sleep(15 * time.Minute)
	}
}

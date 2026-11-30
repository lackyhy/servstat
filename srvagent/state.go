package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Состояние, которое должно переживать перезапуск агента (обновления через хаб перезапускают его).
const statePath = "/var/lib/srvagent/state.json"

type agentState struct {
	Capture bool   `json:"capture"`
	Iface   string `json:"iface"`
}

func loadState() (agentState, bool) {
	var s agentState
	b, err := os.ReadFile(statePath)
	if err != nil || json.Unmarshal(b, &s) != nil {
		return s, false
	}
	return s, true
}

func saveState(s agentState) {
	os.MkdirAll(filepath.Dir(statePath), 0o755)
	b, _ := json.Marshal(s)
	tmp := statePath + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		os.Rename(tmp, statePath)
	}
}

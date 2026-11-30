// servstat-tray — значок в трее Linux (StatusNotifierItem: KDE, GNOME c AppIndicator, XFCE, waybar, sway, Quickshell…)
// и Windows (область уведомлений).
// Запускает хаб srvhub, если он ещё не работает, и показывает состояние всех серверов.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"fyne.io/systray"
)

const (
	hubPort  = 9400
	poolSize = 40
)

var (
	hubURL = fmt.Sprintf("http://127.0.0.1:%d", hubPort)
	webURL = fmt.Sprintf("http://localhost:%d", hubPort)
)

// ---------- модель /api/fleet ----------

type Sum struct {
	Hostname, OS, Version string
	Uptime                float64
	NumCPU                int
	Load                  []float64
	CPU, Mem, Rx, Tx      float64
	DiskMax               float64
	DiskMount             string
	Public                int
}

type Srv struct {
	ID, Name, Host   string
	Port             int
	State, Err, Busy string
	Sum              *Sum
	Alerts           []string
	Outdated         bool
}

type Fleet struct {
	Servers      []Srv
	AgentVersion string
}

var stateNames = map[string]string{"online": "на связи", "connecting": "подключаюсь…", "noagent": "агент не отвечает", "error": "нет SSH", "disabled": "отключён", "busy": "занят"}

// ---------- форматирование ----------

func fBitsShort(bps float64) string {
	n := bps * 8
	u := []string{"", "K", "M", "G"}
	i := 0
	for n >= 1000 && i < len(u)-1 {
		n /= 1000
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f", n)
	}
	if n < 10 {
		return fmt.Sprintf("%.1f%s", n, u[i])
	}
	return fmt.Sprintf("%.0f%s", n, u[i])
}

func fDur(s float64) string {
	t := int(math.Max(0, s))
	d, h, m := t/86400, t%86400/3600, t%3600/60
	switch {
	case d > 0:
		return fmt.Sprintf("%dд %dч", d, h)
	case h > 0:
		return fmt.Sprintf("%dч %dм", h, m)
	}
	return fmt.Sprintf("%dм", m)
}

// ---------- хаб ----------

type Hub struct {
	mu        sync.Mutex
	cmd       *exec.Cmd
	lastStart time.Time
	logPath   string
}

func findHub() string {
	if exe, err := os.Executable(); err == nil {
		if p := filepath.Join(filepath.Dir(exe), "srvhub"+exeSuffix); fileExists(p) {
			return p
		}
	}
	if p, err := exec.LookPath("srvhub"); err == nil {
		return p
	}
	return ""
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func (h *Hub) ensure() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cmd != nil || time.Since(h.lastStart) < 5*time.Second {
		return
	}
	bin := findHub()
	if bin == "" {
		log.Printf("srvhub не найден рядом с трейем и в PATH")
		return
	}
	h.lastStart = time.Now()
	os.MkdirAll(filepath.Dir(h.logPath), 0o700)
	lf, _ := os.OpenFile(h.logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	cmd := exec.Command(bin, "-listen", fmt.Sprintf("127.0.0.1:%d", hubPort))
	cmd.Stdout, cmd.Stderr = lf, lf
	detach(cmd)
	if err := cmd.Start(); err != nil {
		log.Printf("не удалось запустить хаб: %v", err)
		return
	}
	h.cmd = cmd
	go func() {
		cmd.Wait()
		if lf != nil {
			lf.Close()
		}
		h.mu.Lock()
		if h.cmd == cmd {
			h.cmd = nil
		}
		h.mu.Unlock()
	}()
}

func (h *Hub) stop() {
	h.mu.Lock()
	cmd := h.cmd
	h.cmd = nil
	h.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	// просим хаб закрыть свои SSH-туннели и выйти; на Unix дублируем сигналом
	if req, err := http.NewRequest("POST", hubURL+"/api/shutdown", nil); err == nil {
		req.Header.Set("X-Agent", "1")
		if resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req); err == nil {
			resp.Body.Close()
		}
	}
	politeStop(cmd.Process)
	done := make(chan struct{})
	go func() { cmd.Process.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		cmd.Process.Kill()
	}
}

// ---------- иконки ----------

var (
	cGreen  = color.RGBA{0x45, 0xc0, 0x8a, 0xff}
	cBlue   = color.RGBA{0x5a, 0xa9, 0xff, 0xff}
	cOrange = color.RGBA{0xf0, 0xa0, 0x4b, 0xff}
	cGrey   = color.RGBA{0x8a, 0x93, 0x9e, 0xff}
	cRed    = color.RGBA{0xff, 0x63, 0x63, 0xff}
	cAlert  = color.RGBA{0xff, 0xb0, 0x20, 0xff}
)

func makeIcon(bars [3]color.RGBA, badge *color.RGBA) []byte {
	const S = 64
	img := image.NewRGBA(image.Rect(0, 0, S, S))
	rrect := func(x0, y0, x1, y1, r int, c color.RGBA) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				cx, cy := x, y
				if x < x0+r {
					cx = x0 + r
				} else if x >= x1-r {
					cx = x1 - r - 1
				}
				if y < y0+r {
					cy = y0 + r
				} else if y >= y1-r {
					cy = y1 - r - 1
				}
				if dx, dy := float64(x-cx), float64(y-cy); dx*dx+dy*dy <= float64(r*r) {
					img.SetRGBA(x, y, c)
				}
			}
		}
	}
	rrect(6, 8, 58, 22, 4, bars[0])
	rrect(6, 25, 58, 39, 4, bars[1])
	rrect(6, 42, 58, 56, 4, bars[2])
	if badge != nil {
		for y := 0; y < S; y++ {
			for x := 0; x < S; x++ {
				dx, dy := float64(x-48), float64(y-48)
				d := math.Sqrt(dx*dx + dy*dy)
				if d <= 15 {
					img.SetRGBA(x, y, color.RGBA{0x1a, 0x1f, 0x26, 0xff})
				}
				if d <= 12 {
					img.SetRGBA(x, y, *badge)
				}
			}
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return iconBytes(b.Bytes())
}

var (
	iconOK    = makeIcon([3]color.RGBA{cGreen, cBlue, cOrange}, nil)
	iconAlert = makeIcon([3]color.RGBA{cGreen, cBlue, cOrange}, &cAlert)
	iconDown  = makeIcon([3]color.RGBA{cGreen, cBlue, cOrange}, &cRed)
	iconNoHub = makeIcon([3]color.RGBA{cGrey, cGrey, cGrey}, &cRed)
)

// ---------- меню ----------

type slot struct {
	root, info, errItem, open, traffic, procs, ports, services, logs, security, reconnect, share *systray.MenuItem
	alerts                                                                                       []*systray.MenuItem
}

type App struct {
	hub       *Hub
	mu        sync.Mutex
	ids       [poolSize]string
	slots     []*slot
	header    *systray.MenuItem
	empty     *systray.MenuItem
	more      *systray.MenuItem
	autostart *systray.MenuItem
	curIcon   string
	failed    int
	client    *http.Client
}

func openURL(path string) {
	openBrowser(webURL + "/" + path)
}

func (a *App) post(path string) {
	req, _ := http.NewRequest("POST", hubURL+path, nil)
	req.Header.Set("X-Agent", "1")
	if resp, err := a.client.Do(req); err == nil {
		resp.Body.Close()
	}
}

// copyShare кладёт код сервера в буфер обмена; если не вышло — открывает окно «Поделиться» в хабе.
func (a *App) copyShare(id string) {
	resp, err := a.client.Get(hubURL + "/api/servers/" + id + "/share")
	if err == nil {
		var r struct{ Code string }
		err = json.NewDecoder(resp.Body).Decode(&r)
		resp.Body.Close()
		if err == nil && r.Code != "" && copyToClipboard(r.Code) == nil {
			return
		}
	}
	openURL("#/share/" + id)
}

func (a *App) slotID(i int) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ids[i]
}

func (a *App) onReady() {
	systray.SetIcon(iconNoHub)
	systray.SetTitle("servstat")
	systray.SetTooltip("servstat: запуск…")
	systray.SetOnTapped(func() { openURL("#/") })

	a.header = systray.AddMenuItem("servstat: подключаюсь к хабу…", "")
	a.header.Disable()
	mDash := systray.AddMenuItem("Открыть дашборд", "http://localhost:9400")
	systray.AddSeparator()
	a.empty = systray.AddMenuItem("Серверов пока нет", "")
	a.empty.Disable()
	a.empty.Hide()

	for i := 0; i < poolSize; i++ {
		s := &slot{root: systray.AddMenuItem("", "")}
		s.info = s.root.AddSubMenuItem("", "")
		s.info.Disable()
		s.errItem = s.root.AddSubMenuItem("", "")
		s.errItem.Disable()
		for k := 0; k < 4; k++ {
			al := s.root.AddSubMenuItem("", "")
			al.Disable()
			s.alerts = append(s.alerts, al)
		}
		s.open = s.root.AddSubMenuItem("Открыть панель", "")
		s.traffic = s.root.AddSubMenuItem("   Трафик", "")
		s.procs = s.root.AddSubMenuItem("   Процессы", "")
		s.ports = s.root.AddSubMenuItem("   Порты", "")
		s.services = s.root.AddSubMenuItem("   Сервисы", "")
		s.logs = s.root.AddSubMenuItem("   Логи", "")
		s.security = s.root.AddSubMenuItem("   Безопасность", "")
		s.reconnect = s.root.AddSubMenuItem("Переподключить туннель", "")
		s.share = s.root.AddSubMenuItem("Скопировать конфиг, чтобы поделиться", "код servstat:… без ключей и паролей")
		s.root.Hide()
		a.slots = append(a.slots, s)
		go a.handleSlot(i, s)
	}
	a.more = systray.AddMenuItem("…ещё серверы — в дашборде", "")
	a.more.Hide()

	systray.AddSeparator()
	mAdd := systray.AddMenuItem("Добавить сервер…", "")
	mImport := systray.AddMenuItem("Импорт серверов…", "вставить коды servstat:…")
	a.autostart = systray.AddMenuItemCheckbox("Запускать при входе", "", autostartEnabled())
	mRestart := systray.AddMenuItem("Перезапустить хаб", "")
	mLog := systray.AddMenuItem("Логи хаба", a.hub.logPath)
	systray.AddSeparator()
	mQuit := systray.AddMenuItem("Выход", "")

	go func() {
		for {
			select {
			case <-mDash.ClickedCh:
				openURL("#/")
			case <-mAdd.ClickedCh:
				openURL("#/add")
			case <-mImport.ClickedCh:
				openURL("#/import")
			case <-a.autostart.ClickedCh:
				setAutostart(!autostartEnabled())
				if autostartEnabled() {
					a.autostart.Check()
				} else {
					a.autostart.Uncheck()
				}
			case <-mRestart.ClickedCh:
				a.hub.stop()
				a.hub.mu.Lock()
				a.hub.lastStart = time.Time{}
				a.hub.mu.Unlock()
				a.hub.ensure()
			case <-mLog.ClickedCh:
				openBrowser(a.hub.logPath)
			case <-mQuit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()

	go func() {
		a.tick()
		for range time.Tick(3 * time.Second) {
			a.tick()
		}
	}()
}

func (a *App) handleSlot(i int, s *slot) {
	tab := func(t string) {
		if id := a.slotID(i); id != "" {
			openURL("#/s/" + id + t)
		}
	}
	for {
		select {
		case <-s.root.ClickedCh:
			tab("")
		case <-s.open.ClickedCh:
			tab("")
		case <-s.traffic.ClickedCh:
			tab("/traffic")
		case <-s.procs.ClickedCh:
			tab("/procs")
		case <-s.ports.ClickedCh:
			tab("/ports")
		case <-s.services.ClickedCh:
			tab("/services")
		case <-s.logs.ClickedCh:
			tab("/logs")
		case <-s.security.ClickedCh:
			tab("/security")
		case <-s.reconnect.ClickedCh:
			if id := a.slotID(i); id != "" {
				go a.post("/api/servers/" + id + "/reconnect")
			}
		case <-s.share.ClickedCh:
			if id := a.slotID(i); id != "" {
				go a.copyShare(id)
			}
		}
	}
}

func (a *App) setIcon(name string, b []byte) {
	if a.curIcon != name {
		a.curIcon = name
		systray.SetIcon(b)
	}
}

func (a *App) tick() {
	var f Fleet
	resp, err := a.client.Get(hubURL + "/api/fleet")
	if err == nil {
		err = json.NewDecoder(resp.Body).Decode(&f)
		resp.Body.Close()
	}
	if err != nil {
		a.failed++
		a.hub.ensure()
		if a.failed > 2 {
			a.setIcon("nohub", iconNoHub)
			systray.SetTooltip("servstat: хаб не отвечает")
			a.header.SetTitle("servstat: хаб не отвечает — запускаю…")
			for _, s := range a.slots {
				s.root.Hide()
			}
			a.empty.Hide()
		}
		return
	}
	a.failed = 0

	var online, problems int
	var rx, tx float64
	for _, s := range f.Servers {
		if s.State == "online" {
			online++
			if s.Sum != nil {
				rx += s.Sum.Rx
				tx += s.Sum.Tx
			}
		}
		if len(s.Alerts) > 0 {
			problems++
		}
	}
	down := len(f.Servers) - online
	switch {
	case down > 0:
		a.setIcon("down", iconDown)
	case problems > 0:
		a.setIcon("alert", iconAlert)
	default:
		a.setIcon("ok", iconOK)
	}
	tip := fmt.Sprintf("servstat: на связи %d из %d · ↓%s ↑%s", online, len(f.Servers), fBitsShort(rx), fBitsShort(tx))
	if problems > 0 {
		tip += fmt.Sprintf(" · проблемы: %d", problems)
	}
	systray.SetTooltip(tip)
	systray.SetTitle(fmt.Sprintf("↓%s ↑%s", fBitsShort(rx), fBitsShort(tx)))
	a.header.SetTitle(label(fmt.Sprintf("servstat · серверов %d · на связи %d", len(f.Servers), online) + map[bool]string{true: fmt.Sprintf(" · ⚠ %d", problems), false: ""}[problems > 0]))

	if len(f.Servers) == 0 {
		a.empty.Show()
	} else {
		a.empty.Hide()
	}
	if len(f.Servers) > poolSize {
		a.more.Show()
	} else {
		a.more.Hide()
	}

	for i, s := range a.slots {
		if i >= len(f.Servers) {
			a.mu.Lock()
			a.ids[i] = ""
			a.mu.Unlock()
			s.root.Hide()
			continue
		}
		sv := f.Servers[i]
		a.mu.Lock()
		a.ids[i] = sv.ID
		a.mu.Unlock()

		// без эмодзи: обычные символы, одинаково выглядят в любом трее
		dot := map[string]string{"online": "●", "connecting": "◌", "busy": "◌", "noagent": "◐", "disabled": "○", "error": "✕"}[sv.State]
		if sv.State == "online" && len(sv.Alerts) > 0 {
			dot = "▲"
		}
		if dot == "" {
			dot = "○"
		}
		val := stateNames[sv.State]
		if sv.Busy != "" {
			val = sv.Busy + "…"
		}
		if sv.State == "online" && sv.Sum != nil {
			x := sv.Sum
			val = fmt.Sprintf("CPU %.0f%% · RAM %.0f%% · ↓%s ↑%s", x.CPU, x.Mem, fBitsShort(x.Rx), fBitsShort(x.Tx))
		}
		s.root.SetTitle(label(fmt.Sprintf("%s  %s  —  %s", dot, sv.Name, val)))
		info := sv.Host
		if sv.Port > 0 {
			info += fmt.Sprintf(":%d", sv.Port)
		}
		if sv.Sum != nil {
			info += fmt.Sprintf(" · %s · up %s · агент %s", sv.Sum.OS, fDur(sv.Sum.Uptime), sv.Sum.Version)
			if sv.Outdated {
				info += " (есть " + f.AgentVersion + ")"
			}
		}
		s.info.SetTitle(label(info))
		if sv.Err != "" && sv.State != "online" {
			s.errItem.SetTitle(label("✗ " + sv.Err))
			s.errItem.Show()
		} else {
			s.errItem.Hide()
		}
		for k, al := range s.alerts {
			if k < len(sv.Alerts) {
				al.SetTitle(label("⚠ " + sv.Alerts[k]))
				al.Show()
			} else {
				al.Hide()
			}
		}
		s.root.Show()
	}
}

func main() {
	a := &App{
		hub:    &Hub{logPath: filepath.Join(stateDir(), "servstat", "hub.log")},
		client: &http.Client{Timeout: 2500 * time.Millisecond},
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() { <-sig; systray.Quit() }()
	systray.Run(a.onReady, func() { a.hub.stop() })
}

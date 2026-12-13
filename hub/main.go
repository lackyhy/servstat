// srvhub — хаб servstat: держит SSH-туннели к серверам с srvagent, ставит/обновляет агентов,
// показывает сводный дашборд и проксирует полную панель каждого сервера.
package main

import (
	"embed"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

//go:embed agents
var agentsFS embed.FS

const hubVersion = "1.0.42"

func agentVersion() string {
	b, err := agentsFS.ReadFile("agents/VERSION")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func agentBinary(arch string) ([]byte, error) {
	return agentsFS.ReadFile("agents/srvagent-linux-" + arch)
}

func main() {
	if askpassMain() { // хаб запущен ssh как SSH_ASKPASS — только напечатать пароль
		return
	}
	listen := flag.String("listen", "127.0.0.1:9400", "адрес веб-интерфейса хаба")
	cfgDir := flag.String("data", "", "каталог данных (по умолчанию ~/Library/Application Support/servstat или ~/.config/servstat)")
	restore := flag.String("restore", "", "восстановить данные хаба из резервной копии .ssb и выйти (пароль — SERVSTAT_BACKUP_PASS или с клавиатуры)")
	flag.Parse()

	dir := *cfgDir
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			base = filepath.Join(os.Getenv("HOME"), ".config")
		}
		dir = filepath.Join(base, "servstat")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Fatal(err)
	}
	if *restore != "" {
		restoreMain(dir, *restore)
		return
	}
	initSecrets(dir)
	hbInit(dir)
	recInit(dir)
	knownInit(dir)
	vpnChkInit(dir)
	reachInit(dir)
	rknInit(dir)
	fbanInit(dir)

	host, _, err := net.SplitHostPort(*listen)
	if err != nil {
		log.Fatalf("неверный -listen: %v", err)
	}
	loopback := host == "localhost"
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		loopback = true
	}
	if !loopback {
		log.Printf("ВНИМАНИЕ: хаб слушает %s — пароля нет, через него можно управлять всеми серверами!", *listen)
	}

	store, err := LoadStore(filepath.Join(dir, "servers.json"))
	if err != nil {
		log.Fatal(err)
	}
	mgr := NewManager(store, filepath.Join(dir, "tunnels.pid"))
	mgr.Start()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		<-sig
		mgr.StopAll()
		os.Exit(0)
	}()

	mux := http.NewServeMux()
	serveUI(mux)
	(&API{m: mgr}).routes(mux)
	(&API{m: mgr}).lanRoutes(mux)
	(&API{m: mgr}).hubBackupRoutes(mux)
	(&API{m: mgr}).statsRoutes(mux)
	(&API{m: mgr}).securityRoutes(mux)
	(&API{m: mgr}).vpnRoutes(mux)
	(&API{m: mgr}).vpnCheckRoutes(mux)
	(&API{m: mgr}).reachRoutes(mux)
	(&API{m: mgr}).rknRoutes(mux)
	(&API{m: mgr}).sniRoutes(mux)
	(&API{m: mgr}).fbanRoutes(mux)
	go mgr.hbLoop()
	go mgr.reachLoop()
	go mgr.rknLoop()
	go mgr.fbanLoop()
	initLAN(dir, mux)

	log.Printf("servstat hub %s (агент %s): http://%s, данные: %s", hubVersion, agentVersion(), *listen, dir)
	srv := &http.Server{Addr: *listen, Handler: guard(mux, loopback), ReadHeaderTimeout: 10 * time.Second}
	if err := srv.ListenAndServe(); err != nil {
		mgr.StopAll()
		log.Fatal(err)
	}
}

func guard(next http.Handler, loopback bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if loopback {
			h := r.Host
			if hh, _, err := net.SplitHostPort(h); err == nil {
				h = hh
			}
			h = strings.Trim(h, "[]")
			if h != "localhost" && h != "127.0.0.1" && h != "::1" && !strings.HasSuffix(h, ".localhost") {
				http.Error(w, "forbidden host", http.StatusForbidden)
				return
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Agent") != "1" {
			http.Error(w, "missing X-Agent header", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

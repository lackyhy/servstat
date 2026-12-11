// srvagent — лёгкий агент мониторинга сервера: процессы, порты, трафик, сервисы, логи.
// Веб-интерфейс слушает только 127.0.0.1, доступ — через SSH-туннель.
package main

import (
	_ "embed"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

//go:embed ui/index.html
var indexHTML []byte

const version = "0.5.14"

func main() {
	listen := flag.String("listen", "127.0.0.1:9300", "адрес веб-интерфейса (держите на 127.0.0.1 и ходите через SSH-туннель)")
	iface := flag.String("iface", "", "интерфейс для захвата трафика (пусто = все)")
	nocap := flag.Bool("nocapture", false, "не включать захват трафика при старте")
	deep := flag.Bool("deep", true, "захватывать пакеты целиком и разбирать TLS/QUIC/HTTP/DNS (false — только заголовки)")
	flag.Parse()

	host, _, err := net.SplitHostPort(*listen)
	if err != nil {
		log.Fatalf("неверный -listen: %v", err)
	}
	loopback := host == "localhost"
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		loopback = true
	}
	if !loopback {
		log.Printf("ВНИМАНИЕ: интерфейс слушает %s, а не loopback — доступ без пароля открыт всем, кто достучится до порта!", *listen)
	}

	if !*deep {
		snapLen = headSnap
	}
	sys := NewSysMon()
	go sys.Run()
	go hist.SaveLoop()
	go func() { // сохранить историю при остановке (обновление агента, перезагрузка)
		c := make(chan os.Signal, 1)
		signal.Notify(c, syscall.SIGTERM, syscall.SIGINT)
		<-c
		hist.Save()
		os.Exit(0)
	}()
	socks := NewSockCache()
	// выбор пользователя (захват выкл., интерфейс) переживает перезапуски и обновления агента
	startCap := !*nocap
	if st, ok := loadState(); ok {
		startCap = startCap && st.Capture
		if *iface == "" {
			*iface = st.Iface
		}
	}
	capt := NewCapture(*iface, socks)
	go capt.Ticker()
	if !startCap {
		log.Printf("захват трафика выключен (сохранённое состояние или -nocapture)")
	} else {
		if err := capt.Start(); err != nil {
			log.Printf("захват трафика не запущен: %v", err)
		}
	}

	a := &API{docker: NewDocker(), sys: sys, socks: socks, cap: capt, rdns: NewRDNS()}
	// фон: xray (учёт трафика клиентов по дням идёт, даже когда панель никто не открывает),
	// сертификаты (раз в 10 мин — внутри кэш) и сведения об IP (раз в 6 ч)
	go func() {
		time.Sleep(5 * time.Second)
		for {
			Xray(socks.Get(3 * time.Second))
			Certs(false)
			IPInfos(false)
			Domains(false)
			time.Sleep(60 * time.Second)
		}
	}()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(indexHTML)
	})
	a.routes(mux)

	log.Printf("srvagent %s: http://%s", version, *listen)
	srv := &http.Server{Addr: *listen, Handler: guard(mux, loopback), ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

// guard защищает от DNS-rebinding (проверка Host) и CSRF (POST только с заголовком X-Agent).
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
		if r.Method != http.MethodGet && r.Header.Get("X-Agent") != "1" {
			http.Error(w, "missing X-Agent header", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

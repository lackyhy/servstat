package main

// Подозрительные процессы: майнеры и чужие программы. Раз в минуту:
//  - известные имена майнеров и зловредов (xmrig, kinsing, kdevtmpfsi…);
//  - запущен из временного каталога (/tmp, /var/tmp, /dev/shm) или файл программы уже удалён;
//  - исходящие соединения на порты майнинговых пулов (3333, 4444, 14444…);
//  - долго ест процессор (≥ 80% ядра 10 минут подряд) и не из пакета ОС, не контейнер и не из списка своих.

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Suspect struct {
	PID  int     `json:"pid"`
	Name string  `json:"name"`
	Exe  string  `json:"exe,omitempty"`
	Why  string  `json:"why"`
	CPU  float64 `json:"cpu,omitempty"`
	User string  `json:"user,omitempty"`
}

var minerRe = regexp.MustCompile(`(?i)^(xmrig|xmr-stak|minerd|cpuminer|ccminer|nanominer|t-rex|lolminer|phoenixminer|nbminer|srbminer|teamredminer|gminer|kinsing|kdevtmpfsi|kthreaddi|kworkerds|sysupdate|networkservice|dbused|xmrigdaemon|solrd|watchbog|tsunami)`)

// порты пулов: stratum
var poolPorts = map[int]bool{3333: true, 3334: true, 4444: true, 5555: true, 6666: true, 7777: true, 14433: true, 14444: true, 45560: true, 45700: true, 20535: true, 20580: true, 10128: true, 10343: true}

// свои долгоиграющие программы, которым можно много CPU
var cpuOK = regexp.MustCompile(`(?i)^(xray|x-ui|sing-box|hysteria|v2ray|nginx|caddy|haproxy|srvagent|srvhub|dockerd|containerd|python|node|java|php|postgres|mysqld|mariadbd|redis|clickhouse|ffmpeg|apt|dpkg|unattended|gzip|xz|zstd|tar|rsync|borg|restic|go|gcc|cc1|make|cargo|rustc|kswapd|kworker|ksoftirqd|systemd|journald|fail2ban|wireguard|openvpn|tor|telegram|mtproto|bot)`)

var susp = struct {
	sync.Mutex
	hot  map[int]int     // pid → минут подряд с высоким CPU
	pkg  map[string]bool // путь программы → из пакета ОС
	list []Suspect
}{hot: map[int]int{}, pkg: map[string]bool{}}

func fromPackage(exe string) bool {
	susp.Lock()
	v, ok := susp.pkg[exe]
	susp.Unlock()
	if ok {
		return v
	}
	res := false
	if _, err := exec.LookPath("dpkg"); err == nil {
		_, err := run(5*time.Second, "dpkg", "-S", exe)
		res = err == nil
		if !res && strings.HasPrefix(exe, "/usr/") { // merged-usr: dpkg знает /bin/bash, а не /usr/bin/bash
			_, err = run(5*time.Second, "dpkg", "-S", strings.TrimPrefix(exe, "/usr"))
			res = err == nil
		}
	} else if _, err := exec.LookPath("rpm"); err == nil {
		_, err := run(5*time.Second, "rpm", "-qf", exe)
		res = err == nil
	}
	susp.Lock()
	susp.pkg[exe] = res
	susp.Unlock()
	return res
}

// sysPath — каталоги, которыми владеет пакетный менеджер
func sysPath(p string) bool {
	for _, d := range []string{"/usr/bin/", "/usr/sbin/", "/usr/lib/", "/usr/libexec/", "/usr/share/", "/bin/", "/sbin/", "/lib/", "/lib64/", "/usr/lib64/"} {
		if strings.HasPrefix(p, d) {
			return true
		}
	}
	return false
}

func inContainer(pid int) bool {
	cg := readStr("/proc/" + itoa(pid) + "/cgroup")
	return strings.Contains(cg, "docker") || strings.Contains(cg, "containerd") || strings.Contains(cg, "kubepods") || strings.Contains(cg, "lxc")
}

func scanSuspects(procs []Proc, snap *SockSnap) []Suspect {
	var res []Suspect
	seen := map[int]bool{}
	add := func(p Proc, exe, why string) {
		if seen[p.PID] {
			for i := range res {
				if res[i].PID == p.PID && !strings.Contains(res[i].Why, why) {
					res[i].Why += "; " + why
				}
			}
			return
		}
		seen[p.PID] = true
		res = append(res, Suspect{PID: p.PID, Name: p.Name, Exe: exe, Why: why, CPU: p.CPU, User: p.User})
	}
	self := os.Getpid()
	alive := map[int]bool{}
	for _, p := range procs {
		if p.Kthread || p.PID == self {
			continue
		}
		alive[p.PID] = true
		exe, _ := os.Readlink("/proc/" + itoa(p.PID) + "/exe")
		deleted := strings.HasSuffix(exe, " (deleted)")
		exe = strings.TrimSuffix(exe, " (deleted)")
		if minerRe.MatchString(p.Name) || minerRe.MatchString(filepath.Base(exe)) {
			add(p, exe, "имя как у майнера или известного зловреда")
		}
		for _, d := range []string{"/tmp/", "/var/tmp/", "/dev/shm/", "/run/user/"} {
			if strings.HasPrefix(exe, d) {
				add(p, exe, "запущен из временного каталога "+strings.TrimSuffix(d, "/"))
			}
		}
		own := cpuOK.MatchString(p.Name) || cpuOK.MatchString(filepath.Base(exe))
		if deleted && exe != "" && !strings.HasPrefix(exe, "/memfd:") && !sysPath(exe) && !inContainer(p.PID) {
			// после обновления пакета старые процессы тоже «удалены» — системные каталоги не считаем
			if !fromPackage(exe) && !own {
				add(p, exe, "файл программы удалён, а процесс работает")
			}
		}
		if strings.HasPrefix(exe, "/memfd:") {
			add(p, exe, "запущен из памяти (memfd) — без файла на диске")
		}
		// долгий высокий CPU
		susp.Lock()
		if p.CPU >= 80 {
			susp.hot[p.PID]++
		} else {
			delete(susp.hot, p.PID)
		}
		hot := susp.hot[p.PID]
		susp.Unlock()
		if hot >= 10 && exe != "" && !own && !inContainer(p.PID) && !fromPackage(exe) {
			add(p, exe, "давно грузит процессор и не из пакета ОС")
		}
	}
	if snap != nil {
		byPid := map[int]Proc{}
		for _, p := range procs {
			byPid[p.PID] = p
		}
		for _, s := range snap.Socks {
			if s.Listen || s.State != "ESTABLISHED" || !poolPorts[s.RPort] || s.PID == 0 {
				continue
			}
			if p, ok := byPid[s.PID]; ok {
				exe, _ := os.Readlink("/proc/" + itoa(p.PID) + "/exe")
				if cpuOK.MatchString(p.Name) || cpuOK.MatchString(filepath.Base(strings.TrimSuffix(exe, " (deleted)"))) {
					continue // прокси и свои сервисы ходят на любые порты
				}
				add(p, strings.TrimSuffix(exe, " (deleted)"), "соединение на порт майнингового пула "+itoa(s.RPort))
			}
		}
	}
	susp.Lock()
	for pid := range susp.hot {
		if !alive[pid] {
			delete(susp.hot, pid)
		}
	}
	susp.Unlock()
	return res
}

func (a *API) suspectLoop() {
	for {
		l := scanSuspects(a.sys.Procs(), a.socks.Get(5*time.Second))
		susp.Lock()
		susp.list = l
		susp.Unlock()
		time.Sleep(time.Minute)
	}
}

func Suspects() []Suspect {
	susp.Lock()
	defer susp.Unlock()
	return append([]Suspect(nil), susp.list...)
}

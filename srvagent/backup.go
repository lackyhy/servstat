package main

// Архив конфигов сервера для бэкапа в хаб: nginx, caddy, xray/3x-ui (с копией базы),
// sing-box, hysteria, wireguard, haproxy, ssh, fail2ban, свои systemd-юниты, cron, sysctl, hosts.
// Закрытые ключи сертификатов не берём (их легко перевыпустить, а светить незачем);
// ключи внутри конфигов xray/wireguard остаются — бэкап хранится только на вашем компьютере (0600).

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var backupGlobs = []string{
	"/etc/nginx", "/etc/caddy", "/etc/haproxy", "/etc/sing-box", "/etc/hysteria", "/etc/wireguard", "/etc/xray",
	"/usr/local/etc/xray", "/usr/local/x-ui/bin/config.json", "/etc/x-ui/x-ui.db",
	"/etc/ssh/sshd_config", "/etc/ssh/sshd_config.d", "/etc/fail2ban/jail.local", "/etc/fail2ban/jail.d", "/etc/fail2ban/filter.d/*.local",
	"/etc/systemd/system/*.service", "/etc/systemd/system/*.timer", "/etc/systemd/system/*.d",
	"/etc/crontab", "/etc/cron.d", "/var/spool/cron/crontabs",
	"/etc/sysctl.conf", "/etc/sysctl.d", "/etc/hosts", "/etc/resolv.conf", "/etc/netplan", "/etc/network/interfaces",
	"/etc/ufw/user.rules", "/etc/ufw/user6.rules", "/etc/nftables.conf", "/etc/iptables",
	"/etc/letsencrypt/renewal", "/root/.acme.sh/account.conf", "/etc/docker/daemon.json",
	"/opt/*/docker-compose.yml", "/opt/*/docker-compose.yaml", "/opt/*/compose.yml", "/opt/*/compose.yaml", "/opt/*/.env",
	"/root/*/docker-compose.yml", "/root/*/compose.yml",
}

const backupFileMax = 8 << 20

func skipBackup(p string, fi os.FileInfo) bool {
	b := filepath.Base(p)
	switch {
	case strings.HasSuffix(b, ".key"), strings.HasPrefix(b, "privkey"), strings.HasSuffix(b, ".dat"),
		strings.HasSuffix(b, ".log"), strings.HasSuffix(b, "-wal"), strings.HasSuffix(b, "-shm"):
		return true
	case !fi.Mode().IsRegular():
		return true
	case fi.Size() > backupFileMax:
		return true
	}
	return false
}

func ServeBackup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="servstat-config-`+time.Now().Format("20060102-1504")+`.tar.gz"`)
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	defer func() { tw.Close(); gz.Close() }()

	addFile := func(src, name string) {
		fi, err := os.Stat(src)
		if err != nil || skipBackup(src, fi) {
			return
		}
		f, err := os.Open(src)
		if err != nil {
			return
		}
		defer f.Close()
		hdr, _ := tar.FileInfoHeader(fi, "")
		hdr.Name = strings.TrimPrefix(name, "/")
		if tw.WriteHeader(hdr) == nil {
			io.Copy(tw, io.LimitReader(f, fi.Size()))
		}
	}
	seen := map[string]bool{}
	for _, g := range backupGlobs {
		m, _ := filepath.Glob(g)
		for _, root := range m {
			filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
				if err != nil || seen[p] {
					return nil
				}
				seen[p] = true
				if fi.IsDir() {
					return nil
				}
				if p == xuiDB {
					// живая база в WAL-режиме: целостную копию делает sqlite через backup API
					if tmp := snapshotXUI(); tmp != "" {
						addFile(tmp, p)
						os.Remove(tmp)
					}
					return nil
				}
				addFile(p, p)
				return nil
			})
		}
	}
}

func snapshotXUI() string {
	py, err := exec.LookPath("python3")
	if err != nil {
		return ""
	}
	tmp := filepath.Join(os.TempDir(), "servstat-xui-"+time.Now().Format("150405.000")+".db")
	const script = `import sqlite3,sys
s=sqlite3.connect('file:'+sys.argv[1]+'?mode=ro',uri=True,timeout=5); d=sqlite3.connect(sys.argv[2]); s.backup(d); d.close()`
	if _, err := run(20*time.Second, py, "-c", script, xuiDB, tmp); err != nil {
		os.Remove(tmp)
		return ""
	}
	os.Chmod(tmp, 0o600)
	return tmp
}

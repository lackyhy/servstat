package main

// Откуда сервис: штатный (базовая система: systemd, cloud-init, apport, cron…) или поставлен
// пользователем (nginx, docker, fail2ban, x-ui, свои юниты в /etc/systemd/system, /opt…).
// Признаки: где лежит юнит-файл и какому пакету он принадлежит (dpkg / rpm / pacman).

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type svcOrigin struct {
	Origin string // system, user
	Pkg    string
	Path   string
}

var svcOriginCache struct {
	sync.Mutex
	m  map[string]svcOrigin
	at time.Time
}

// базовые пакеты дистрибутивов (Ubuntu/Debian server и cloud-образы, RHEL/Alma/Rocky minimal, Arch base)
var basePkgs = map[string]bool{}

func init() {
	for _, p := range strings.Fields(`systemd systemd-sysv systemd-timesyncd systemd-resolved systemd-oomd systemd-hwe-hwdb udev libpam-systemd
		cloud-init cloud-guest-utils cloud-initramfs-copymods cloud-initramfs-dyn-netconf apport apport-symptoms modemmanager snapd
		cron cronie cronie-anacron anacron rsyslog logrotate man-db apt unattended-upgrades update-notifier-common ubuntu-advantage-tools ubuntu-pro-client
		ubuntu-release-upgrader-core motd-news-config pollinate landscape-common popularity-contest
		grub-common grub2-common grub-pc grub-efi-amd64-signed grub-efi-arm64-signed shim-signed grub2-tools initramfs-tools finalrd
		console-setup keyboard-setup kbd setvtrgb plymouth plymouth-theme-ubuntu-text e2fsprogs lvm2 dmsetup mdadm multipath-tools open-iscsi
		btrfs-progs xfsprogs fwupd fwupd-signed secureboot-db apparmor ufw iptables nftables firewalld netfilter-persistent iptables-persistent
		openssh-server openssh-client ssh openssh dbus dbus-broker dbus-daemon dbus-user-session polkitd policykit-1 polkit accountsservice
		udisks2 upower packagekit networkd-dispatcher netplan.io ifupdown network-manager NetworkManager wpasupplicant isc-dhcp-client dhcpcd
		open-vm-tools qemu-guest-agent hyperv-daemons linux-cloud-tools-common walinuxagent google-guest-agent amazon-ssm-agent xe-guest-utilities
		irqbalance thermald tuned chrony ntp ntpsec ntpdate haveged rng-tools rng-tools5 sysstat lxd-agent-loader ubuntu-drivers-common
		kmod procps util-linux util-linux-extra mount sudo base-files base-passwd bash coreutils sysvinit-utils initscripts lsb-base
		blk-availability dmeventd libblockdev-mdraid2 bolt usbmuxd pcscd bluez alsa-utils avahi-daemon cups-daemon
		audit selinux-policy kdump-tools kexec-tools crash dracut microcode_ctl firewalld-filesystem rpcbind nfs-common
		gpu-manager tpm-udev tpm2-tools e2scrub ubuntu-minimal ubuntu-server ubuntu-standard ubuntu-server-minimal
		linux-base pciutils usbutils iputils-ping systemd-container at rsync ubuntu-fan open-iscsi lxd-installer`) {
		basePkgs[p] = true
	}
}

// штатные юниты по имени — когда пакет определить не удалось (сгенерированные, из initramfs, без менеджера пакетов)
var baseUnitPrefixes = []string{"systemd-", "getty@", "serial-getty@", "user@", "user-runtime-dir@", "dbus", "emergency", "rescue",
	"kmod", "modprobe@", "initrd-", "plymouth", "console-", "keyboard-setup", "setvtrgb", "rc-local", "cloud-", "apparmor", "apport",
	"ModemManager", "snapd", "snap.", "cron", "crond", "rsyslog", "logrotate", "man-db", "apt-", "unattended-upgrades", "ua-", "ubuntu-",
	"motd-news", "pollinate", "grub-", "e2scrub", "finalrd", "gpu-manager", "lvm2-", "dm-event", "blk-availability", "mdmonitor", "mdadm",
	"multipathd", "multipath-tools", "iscsi", "iscsid", "syslog", "atd", "open-iscsi", "networkd-dispatcher", "networking", "ifup@", "NetworkManager", "wpa_supplicant", "ssh", "sshd",
	"polkit", "udisks2", "upower", "packagekit", "accounts-daemon", "irqbalance", "thermald", "chrony", "ntp", "haveged", "fstrim",
	"secureboot-db", "fwupd", "ufw", "netfilter-persistent", "firewalld", "nftables", "vmtoolsd", "open-vm-tools", "qemu-guest-agent",
	"lxd-agent", "dmesg", "sysstat", "tuned", "auditd", "kdump", "dracut", "microcode", "lvm2", "rpcbind", "nfs-", "rpc-", "getty", "autovt@",
	"hv-", "walinuxagent", "google-", "amazon-ssm-agent", "e2fsck", "quotaon", "tpm-", "pcscd", "bolt", "bluetooth", "alsa-", "avahi-", "cups"}

func baseUnit(unit string) bool {
	for _, p := range baseUnitPrefixes {
		if strings.HasPrefix(unit, p) {
			return true
		}
	}
	return false
}

// unitOwners — юнит-файл → пакет (dpkg читаем сами, rpm/pacman — одной командой на все файлы).
func unitOwners(paths []string) map[string]string {
	own := map[string]string{}
	want := map[string]bool{}
	for _, p := range paths {
		want[p] = true
		// /lib и /usr/lib — одно и то же на merged-usr, а пакет может записать любой из путей
		if strings.HasPrefix(p, "/usr/lib/") {
			want[strings.TrimPrefix(p, "/usr")] = true
		} else if strings.HasPrefix(p, "/lib/") {
			want["/usr"+p] = true
		}
	}
	norm := func(p string) string { return strings.TrimPrefix(p, "/usr") }
	if lists, _ := filepath.Glob("/var/lib/dpkg/info/*.list"); len(lists) > 0 {
		for _, f := range lists {
			pkg := strings.SplitN(strings.TrimSuffix(filepath.Base(f), ".list"), ":", 2)[0]
			fh, err := os.Open(f)
			if err != nil {
				continue
			}
			sc := bufio.NewScanner(fh)
			for sc.Scan() {
				l := sc.Text()
				if strings.Contains(l, "/systemd/system/") && want[l] {
					own[norm(l)] = pkg
				}
			}
			fh.Close()
		}
		return own
	}
	var cmd []string
	if _, err := exec.LookPath("rpm"); err == nil {
		cmd = []string{"rpm", "-qf", "--qf", "%{NAME}\n"}
	} else if _, err := exec.LookPath("pacman"); err == nil {
		cmd = []string{"pacman", "-Qqo"}
	}
	if cmd == nil || len(paths) == 0 {
		return own
	}
	out, _ := run(20*time.Second, cmd[0], append(cmd[1:], paths...)...)
	lines := splitLines(out)
	if len(lines) == len(paths) { // по строке на файл, в том же порядке
		for i, l := range lines {
			if l = strings.TrimSpace(l); l != "" && !strings.Contains(l, " ") {
				own[norm(paths[i])] = l
			}
		}
	}
	return own
}

// serviceOrigins — для всех сервисов: штатный или пользовательский. Кэш 10 минут.
func serviceOrigins(units []string) map[string]svcOrigin {
	svcOriginCache.Lock()
	defer svcOriginCache.Unlock()
	if svcOriginCache.m != nil && time.Since(svcOriginCache.at) < 10*time.Minute {
		miss := false
		for _, u := range units {
			if _, ok := svcOriginCache.m[u]; !ok {
				miss = true
				break
			}
		}
		if !miss {
			return svcOriginCache.m
		}
	}
	res := map[string]svcOrigin{}
	if len(units) == 0 {
		return res
	}
	paths := map[string]string{}
	for i := 0; i < len(units); i += 200 {
		batch := units[i:min(i+200, len(units))]
		out, _ := run(20*time.Second, "systemctl", append([]string{"show", "--no-pager", "-p", "Id,FragmentPath"}, batch...)...)
		for _, block := range strings.Split(out, "\n\n") {
			kv := map[string]string{}
			for _, l := range strings.Split(block, "\n") {
				if k, v, ok := strings.Cut(l, "="); ok {
					kv[k] = v
				}
			}
			if kv["Id"] != "" {
				paths[kv["Id"]] = kv["FragmentPath"]
			}
		}
	}
	// синонимы (iscsi → open-iscsi, syslog → rsyslog) — ссылки: пакет ищем по настоящему файлу
	realOf := map[string]string{}
	var pkgPaths []string
	for _, p := range paths {
		r := p
		if x, err := filepath.EvalSymlinks(p); err == nil {
			r = x
		}
		realOf[p] = r
		for _, q := range []string{p, r} {
			if strings.HasPrefix(q, "/lib/systemd/") || strings.HasPrefix(q, "/usr/lib/systemd/") {
				pkgPaths = append(pkgPaths, q)
			}
		}
	}
	own := unitOwners(pkgPaths)
	for _, u := range units {
		p := paths[u]
		name := strings.TrimSuffix(u, ".service")
		real := realOf[p]
		if real == "" {
			real = p
		}
		o := svcOrigin{Path: p, Pkg: own[strings.TrimPrefix(real, "/usr")]}
		if o.Pkg == "" {
			o.Pkg = own[strings.TrimPrefix(p, "/usr")]
		}
		o.Origin = classifyUnit(name, p, real, o.Pkg)
		res[u] = o
	}
	svcOriginCache.m, svcOriginCache.at = res, time.Now()
	return res
}

// пакеты, которые точно ставит пользователь, даже если имя юнита похоже на штатное
func userPkg(p string) bool {
	for _, x := range []string{"nginx", "apache", "docker", "containerd", "fail2ban", "caddy", "postgres", "mysql", "mariadb", "redis", "mongodb", "x-ui", "xray", "sing-box", "wireguard", "openvpn", "nodejs", "php"} {
		if strings.Contains(p, x) {
			return true
		}
	}
	return false
}

// classifyUnit — штатный (system) или поставлен пользователем (user): по пути юнита, настоящему файлу и пакету.
func classifyUnit(name, path, real, pkg string) string {
	yes := func(b bool) string {
		if b {
			return "system"
		}
		return "user"
	}
	switch {
	case path == "" || strings.HasPrefix(path, "/run/systemd/generator"):
		// сгенерирован systemd (fstab, rc-local и т.п.) или файла нет
		return yes(path != "" || baseUnit(name))
	case strings.HasPrefix(name, "snap."):
		// сервисы snap-пакетов: lxd и core — из образа Ubuntu Server, остальное ставили вы
		return yes(strings.HasPrefix(name, "snap.lxd.") || strings.HasPrefix(name, "snap.core"))
	case strings.HasPrefix(real, "/etc/") || strings.HasPrefix(real, "/usr/local/") || strings.HasPrefix(real, "/opt/") ||
		strings.HasPrefix(real, "/home/") || strings.HasPrefix(real, "/root/") || strings.HasPrefix(real, "/srv/"):
		return "user" // написан руками или установщиком (x-ui, srvagent, скрипты)
	case pkg != "":
		return yes(basePkgs[pkg] || strings.HasPrefix(pkg, "linux-") || strings.HasPrefix(pkg, "systemd") || baseUnit(name) && !userPkg(pkg))
	}
	// в /lib, но ни одному пакету не принадлежит — положили вручную, если это не известный штатный юнит
	return yes(baseUnit(name))
}

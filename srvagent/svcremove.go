package main

// Удаление сервиса: остановить, убрать из автозапуска, unit-файл и его drop-in — не стереть, а
// переложить в /var/lib/srvagent/removed-units/<имя>-<время>/ (вернуть — положить обратно и
// systemctl daemon-reload). Юниты из пакетов не трогаем — их удаляют пакетом; штатные и сам
// агент не удаляем.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const removedUnitsDir = "/var/lib/srvagent/removed-units"

// svcRemove — вернуть журнал шагов или ошибку, почему нельзя
func svcRemove(unit string) (string, error) {
	if !strings.Contains(unit, ".") {
		unit += ".service"
	}
	name := strings.TrimSuffix(unit, ".service")
	if strings.HasPrefix(name, "srvagent") {
		return "", errors.New("это сам агент — удалить его можно только с хаба («Удалить агент»)")
	}
	if baseUnit(unit) {
		return "", errors.New("штатный сервис системы — удалять нельзя (можно остановить и выключить автозапуск)")
	}
	show, _ := run(15*time.Second, "systemctl", "show", unit, "-p", "FragmentPath", "-p", "DropInPaths", "-p", "LoadState", "-p", "UnitFileState")
	prop := map[string]string{}
	for _, l := range strings.Split(show, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			prop[k] = v
		}
	}
	frag := prop["FragmentPath"]
	if prop["LoadState"] == "not-found" && frag == "" {
		// юнита уже нет — осталась только запись «failed»
		run(15*time.Second, "systemctl", "reset-failed", unit)
		return "unit-файла уже нет — убрал запись о сбое (reset-failed)", nil
	}
	if strings.Contains(unit, "@") && !strings.Contains(filepath.Base(frag), strings.SplitN(name, "@", 2)[1]) {
		// экземпляр шаблона (ifup@ens3): файл общий — выключаем только этот экземпляр
		var log []string
		for _, a := range []string{"stop", "disable"} {
			out, err := run(60*time.Second, "systemctl", a, unit)
			log = append(log, fmt.Sprintf("systemctl %s %s%s", a, unit, errSuffix(out, err)))
		}
		run(15*time.Second, "systemctl", "reset-failed", unit)
		log = append(log, "это экземпляр шаблона "+filepath.Base(frag)+" — общий файл не трогаю, экземпляр остановлен и выключен")
		return strings.Join(log, "\n"), nil
	}
	if frag != "" {
		if pkg := unitOwners([]string{frag})[frag]; pkg != "" {
			return "", fmt.Errorf("unit-файл из пакета %s — удаляйте пакетом (apt remove %s / dnf remove %s), иначе пакет вернёт файл при обновлении", pkg, pkg, pkg)
		}
		if !strings.HasPrefix(frag, "/etc/systemd/") && !strings.HasPrefix(frag, "/usr/local/lib/systemd/") && !strings.HasPrefix(frag, "/lib/systemd/system/") && !strings.HasPrefix(frag, "/usr/lib/systemd/system/") {
			return "", fmt.Errorf("unit-файл в необычном месте (%s) — удалите вручную", frag)
		}
	}
	var log []string
	for _, a := range []string{"stop", "disable"} {
		out, err := run(60*time.Second, "systemctl", a, unit)
		log = append(log, fmt.Sprintf("systemctl %s %s%s", a, unit, errSuffix(out, err)))
	}
	dst := filepath.Join(removedUnitsDir, fmt.Sprintf("%s-%s", name, time.Now().Format("20060102-150405")))
	files := []string{}
	if frag != "" {
		files = append(files, frag)
	}
	for _, p := range strings.Fields(prop["DropInPaths"]) {
		if strings.HasPrefix(p, "/etc/systemd/") {
			files = append(files, p)
		}
	}
	if len(files) > 0 {
		if err := os.MkdirAll(dst, 0o700); err != nil {
			return strings.Join(log, "\n"), err
		}
		for _, f := range files {
			to := filepath.Join(dst, strings.ReplaceAll(strings.TrimPrefix(f, "/"), "/", "__"))
			if err := moveFile(f, to); err != nil {
				log = append(log, "не удалось убрать "+f+": "+err.Error())
				continue
			}
			log = append(log, "убран "+f)
		}
		// пустая папка drop-in
		os.Remove(filepath.Join("/etc/systemd/system", unit+".d"))
		os.WriteFile(filepath.Join(dst, "README.txt"), []byte("Вернуть: положите файлы на место (имена — пути, где «__» = «/»), затем systemctl daemon-reload\n"), 0o600)
		log = append(log, "копия — в "+dst)
	}
	out, err := run(30*time.Second, "systemctl", "daemon-reload")
	log = append(log, "systemctl daemon-reload"+errSuffix(out, err))
	run(15*time.Second, "systemctl", "reset-failed", unit)
	return strings.Join(log, "\n"), nil
}

func errSuffix(out string, err error) string {
	if err == nil {
		return ": ok"
	}
	return ": " + strings.TrimSpace(strings.TrimSpace(out)+" "+err.Error())
}

// moveFile — rename, а между файловыми системами — копия и удаление
func moveFile(from, to string) error {
	if err := os.Rename(from, to); err == nil {
		return nil
	}
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.WriteFile(to, b, 0o600); err != nil {
		return err
	}
	return os.Remove(from)
}

# servstat

Мониторинг своих серверов: лёгкий агент на каждом Linux-сервере и хаб на вашем компьютере,
который собирает всё в одном дашборде. Наружу ничего не открывается — хаб ходит к агентам через SSH-туннели.

- **Дашборд по всем серверам**: CPU, память, диск, трафик, проблемы (нет связи, перегрузка, упавшие сервисы).
- **Полная панель сервера**: процессы (списком и деревом), порты, трафик с разбором TLS/QUIC/HTTP/DNS,
  Docker, systemd, логи, fail2ban, SSH-атаки, файрвол.
- **Установка агентов в один клик**: хаб сам заходит по SSH, ставит и обновляет агента.
- **Значок в трее** на macOS, Linux и Windows.

```
servstat/
├── srvagent/        агент для Linux-серверов (Go, без зависимостей)
├── hub/             хаб srvhub: SSH-туннели, установка/обновление агентов, общий дашборд
├── tray/macos/      Servstat.app — строка меню macOS (Swift, хаб внутри)
├── tray/desktop/    servstat-tray — трей Linux (StatusNotifierItem) и Windows
├── packaging/arch/  PKGBUILD для Arch Linux
└── build.sh         сборка всего: build/ и готовые архивы в dist/
```

## Установка

Готовые сборки — на странице [Releases](../../releases):

| Система | Что скачать | Как запустить |
|---|---|---|
| macOS | `servstat-*-macos-arm64.zip` | распаковать, перенести `Servstat.app` в «Программы», открыть |
| Windows | `servstat-*-windows-amd64.zip` | распаковать в любую папку, запустить `servstat-tray.exe` |
| Linux | `servstat-*-linux-amd64.tar.gz` | распаковать, запустить `./servstat-tray` |
| Arch Linux | `servstat-*-x86_64.pkg.tar.zst` | `sudo pacman -U servstat-*.pkg.tar.zst` (или `makepkg -si` в `packaging/arch`) |

В каждом релизе также лежат отдельные бинарники (`srvagent-linux-*` для серверов, `srvhub-*` для всех систем,
`servstat-tray-*`), готовый пакет для Arch (`servstat-*.pkg.tar.zst`, ставится через `sudo pacman -U`) и `SHA256SUMS`.

Дальше — значок в трее → «Открыть дашборд» (http://localhost:9400) → «+ Сервер».

**Требования к серверу:** Linux + systemd, amd64 или arm64, вход по SSH-ключу без пароля, root или sudo без пароля.
Хаб использует системный `ssh`, поэтому работают алиасы и ключи из `~/.ssh/config`.

### Windows

Нужен встроенный клиент OpenSSH (`ssh.exe`, есть в Windows 10 1809+ и Windows 11; проверка: `ssh -V` в PowerShell)
и SSH-ключ в `%USERPROFILE%\.ssh`. `servstat-tray.exe` и `srvhub.exe` должны лежать в одной папке.
Трей запускает хаб без консольного окна; «Запускать при входе» в меню трея прописывает автозапуск в реестр (HKCU\…\Run).
Данные хаба — в `%APPDATA%\servstat`, лог — `%LOCALAPPDATA%\servstat\hub.log`.

**Если Windows не даёт запустить.** Сборки servstat не подписаны сертификатом издателя (подпись Authenticode
платная и требует проверки личности), поэтому:
- обычный SmartScreen («Windows защитила ваш компьютер») пропускает по кнопке «Подробнее → Выполнить в любом случае»;
- **Smart App Control** (Windows 11) блокирует любые неподписанные программы, и исключений для отдельных файлов у него нет.
  Варианты: дождаться, пока Microsoft проверит файл (бывает, что через время блокировка снимается), или выключить
  Smart App Control: «Безопасность Windows → Управление приложениями и браузером → Smart App Control → Выключено».
  Учтите: включить его обратно Windows разрешает только после переустановки системы.

### Arch Linux

`makepkg -si` в `packaging/arch` ставит `srvhub`, `servstat-tray`, автозапуск трея (`/etc/xdg/autostart`), ярлык и иконку.
Значок работает в KDE, XFCE, waybar/sway, Hyprland с Quickshell/waybar; в GNOME нужно расширение AppIndicator.
Если композитор не обрабатывает XDG-автозапуск (голый Hyprland), запускайте `servstat-tray` из его конфига.
Хаб без графики: `systemctl --user enable --now servstat-hub`.

### Сборка из исходников

```bash
./build.sh              # Go 1.25+; на macOS ещё swiftc — соберёт и Servstat.app
./build.sh install      # macOS: положить Servstat.app в ~/Applications и запустить
```

## Хаб

- дашборд: карточки или таблица, теги, поиск, сортировка; блок «Требует внимания» (сворачивается)
  — нет связи, CPU/память/диск > 90%, высокий LA, упавшие systemd-сервисы, ошибки захвата;
- полная панель любого сервера внутри хаба (`#/s/<id>/traffic` и т.д.);
- установка, обновление («обновить агентов»), удаление агента с сервера;
- **поделиться сервером**: «⇪ Поделиться конфигом» в меню карточки или «Скопировать конфиг» в трее дают код
  `servstat:…` и ссылку `http://localhost:9400/#/import/…`. Внутри только название, адрес, порты и теги — без ключей
  и паролей. Получатель вставляет код в «+ Сервер» (поле «Код или ссылка») или открывает ссылку — форма заполнится сама;
  подключиться он сможет только со своим SSH-доступом к серверу;
- список серверов — `servers.json` в каталоге данных (macOS: `~/Library/Application Support/servstat`,
  Linux: `~/.config/servstat`, Windows: `%APPDATA%\servstat`); изменения файла подхватываются на лету,
  так что его можно просто скопировать на другую машину;
- без трея: `srvhub -listen 127.0.0.1:9400`.

Безопасность: хаб и агенты слушают только loopback, Host-заголовок проверяется (DNS-rebinding),
изменяющие запросы требуют `X-Agent: 1` (CSRF). Пароля нет — доступ = доступ к вашей машине и SSH-ключам.

## Агент srvagent

Один статический Go-бинарник, веб-интерфейс вшит внутрь. Слушает только `127.0.0.1:9300`.

| Вкладка | Что внутри |
|---|---|
| Обзор | CPU/память/нагрузка/сеть/диск с графиками за 10 мин, интерфейсы, ФС, топ процессов, порты, открытые наружу |
| Процессы | список или дерево (сворачивается, у свёрнутых веток Σ CPU/RSS); CPU, RSS, потоки, слушающие порты, соединения, systemd-unit; карточка процесса и сигналы TERM/KILL/HUP/STOP/CONT |
| Порты | слушающие сокеты (наружу / локально) и все соединения с процессом-владельцем |
| Трафик | захват всех интерфейсов (AF_PACKET + TPACKET_V3); разбор начала потоков: TLS (SNI, ALPN, версии, шифр, JA3/JA4, ECH), QUIC/HTTP3 (расшифровка Initial → SNI), HTTP/1.x, DNS, SSH; клик по потоку/пакету — заголовки по слоям и hex; топы, live-лента, фильтры |
| Сервисы | systemd-юниты: состояние, автозапуск, память, рестарты; status и start/stop/restart/reload/enable/disable |
| Контейнеры | Docker: CPU/память/сеть, compose-проекты, start/stop/restart/pause/kill/remove, логи, exec, образы |
| Логи | journald (unit, уровень, период, regex, «следить») и файлы из /var/log |
| Безопасность | fail2ban (jail'ы, баны, история, бан/разбан), SSH-атаки и входы, активные сессии, порты наружу, nft/iptables/ufw |

### Фильтры трафика

```
tcp port 443 and not host 1.2.3.4       in and port 80,443,8000-8100
remote net 10.0.0.0/8                   proc nginx   iface tun*   len > 1k
syn and not ack                         (tcp or udp) and !port 22
tls   quic   dns   http                 sni youtube
http1.1   h2   xray                     ← любое слово: поиск по домену, протоколу и процессу
```
Клик по IP/порту/процессу/домену добавляет условие в фильтр, Shift+клик — исключает.

### Без хаба

```bash
HOST=root@1.2.3.4 srvagent/deploy.sh                  # сборка + установка systemd-сервиса
HOST=root@1.2.3.4 SSH_PORT=2222 ARCH=arm64 srvagent/deploy.sh
HOST=root@1.2.3.4 srvagent/deploy.sh uninstall
ssh -N -L 9300:127.0.0.1:9300 root@1.2.3.4           # затем http://localhost:9300
```

На сервере: `/opt/srvagent/srvagent`, юнит `srvagent.service` (root, CPUQuota=50%, MemoryMax=256M),
состояние (захват вкл/выкл) — `/var/lib/srvagent/state.json`.
Флаги: `-listen 127.0.0.1:9300`, `-iface eth0`, `-nocapture`, `-deep=false` (только заголовки пакетов, меньше CPU).

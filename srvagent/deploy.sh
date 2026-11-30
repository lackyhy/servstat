#!/usr/bin/env bash
# Сборка и установка srvagent на сервер как systemd-сервис.
#   HOST=root@1.2.3.4 ./deploy.sh
#   HOST=root@1.2.3.4 SSH_PORT=2222 ./deploy.sh
#   ./deploy.sh uninstall             # удалить с сервера
set -euo pipefail
cd "$(dirname "$0")"

HOST="${HOST:?укажите сервер: HOST=root@1.2.3.4 ./deploy.sh}"
SSH_PORT="${SSH_PORT:-22}"
LISTEN="${LISTEN:-127.0.0.1:9300}"
ARCH="${ARCH:-amd64}"
SSH=(ssh -p "$SSH_PORT" "$HOST")

if [[ "${1:-}" == "uninstall" ]]; then
  "${SSH[@]}" 'systemctl disable --now srvagent 2>/dev/null; rm -f /etc/systemd/system/srvagent.service; rm -rf /opt/srvagent; systemctl daemon-reload; echo removed'
  exit 0
fi

echo "→ сборка linux/$ARCH"
GOOS=linux GOARCH="$ARCH" CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o build/srvagent .

echo "→ загрузка на $HOST"
"${SSH[@]}" 'mkdir -p /opt/srvagent'
scp -q -P "$SSH_PORT" build/srvagent "$HOST:/opt/srvagent/srvagent.new"

"${SSH[@]}" "LISTEN='$LISTEN' bash -s" <<'REMOTE'
set -e
mv /opt/srvagent/srvagent.new /opt/srvagent/srvagent
chmod 755 /opt/srvagent/srvagent
cat > /etc/systemd/system/srvagent.service <<UNIT
[Unit]
Description=srvagent - мониторинг сервера (процессы, порты, трафик)
After=network-online.target

[Service]
ExecStart=/opt/srvagent/srvagent -listen ${LISTEN}
Restart=always
RestartSec=3
Nice=10
CPUQuota=50%
MemoryMax=256M

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable --now srvagent >/dev/null 2>&1 || true
systemctl restart srvagent
sleep 1
systemctl --no-pager --lines=5 status srvagent | head -12
REMOTE

PORT="${LISTEN##*:}"
echo
echo "Готово. Открыть туннель:"
echo "  ssh -p $SSH_PORT -N -L $PORT:127.0.0.1:$PORT $HOST"
echo "и зайти на http://localhost:$PORT"

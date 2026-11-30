#!/usr/bin/env bash
# Сборка servstat целиком:
#   1) srvagent для linux/amd64 и linux/arm64 (встраивается в хаб, чтобы ставить его на серверы)
#   2) srvhub — хаб для macOS, Linux и Windows
#   3) servstat-tray — значок в трее для Linux и Windows
#   4) Servstat.app — значок в строке меню macOS со встроенным хабом (только при сборке на Mac)
#   5) dist/ — готовые архивы для каждой платформы
#
#   ./build.sh            # собрать всё в build/ и dist/
#   ./build.sh install    # (macOS) + положить Servstat.app в ~/Applications и запустить
#
# Для Arch Linux удобнее пакет: cd packaging/arch && makepkg -si
set -euo pipefail
cd "$(dirname "$0")"
ROOT="$PWD"
OUT="$ROOT/build"
DIST="$ROOT/dist"
mkdir -p "$OUT" "$DIST" hub/agents
export CGO_ENABLED=0
LDF="-s -w"

# AGENT_VER — версия агента (встраивается в хаб, по ней хаб понимает, кого обновлять);
# VER — версия выпуска для имён архивов (в CI берётся из тега: RELEASE_VERSION=0.4.6)
AGENT_VER=$(sed -n 's/^const version = "\(.*\)"/\1/p' srvagent/main.go)
VER="${RELEASE_VERSION:-$AGENT_VER}"
echo "→ srvagent $AGENT_VER"
for arch in amd64 arm64; do
  (cd srvagent && GOOS=linux GOARCH=$arch go build -trimpath -ldflags "$LDF" -o "$ROOT/hub/agents/srvagent-linux-$arch" .)
done
echo "$AGENT_VER" > hub/agents/VERSION

echo "→ srvhub"
build_hub() { # os arch out
  (cd hub && GOOS=$1 GOARCH=$2 go build -trimpath -ldflags "$LDF" -o "$3" .)
}
build_hub "$(go env GOHOSTOS)" "$(go env GOHOSTARCH)" "$OUT/srvhub"
for arch in amd64 arm64; do
  build_hub linux   $arch "$OUT/srvhub-linux-$arch"
  build_hub windows $arch "$OUT/srvhub-windows-$arch.exe"
  build_hub darwin  $arch "$OUT/srvhub-darwin-$arch"
done

echo "→ servstat-tray (Linux, Windows)"
for arch in amd64 arm64; do
  (cd tray/desktop && GOOS=linux   GOARCH=$arch go build -trimpath -ldflags "$LDF" -o "$OUT/servstat-tray-linux-$arch" .)
  (cd tray/desktop && GOOS=windows GOARCH=$arch go build -trimpath -ldflags "$LDF -H windowsgui" -o "$OUT/servstat-tray-windows-$arch.exe" .)
done

echo "→ архивы"
rm -f "$DIST"/*
for arch in amd64 arm64; do
  d=$(mktemp -d)
  mkdir "$d/servstat"
  cp "$OUT/srvhub-windows-$arch.exe" "$d/servstat/srvhub.exe"
  cp "$OUT/servstat-tray-windows-$arch.exe" "$d/servstat/servstat-tray.exe"
  cp README.md "$d/servstat/"
  (cd "$d" && zip -qr "$DIST/servstat-$VER-windows-$arch.zip" servstat)
  rm -rf "$d"

  d=$(mktemp -d)
  mkdir "$d/servstat"
  cp "$OUT/srvhub-linux-$arch" "$d/servstat/srvhub"
  cp "$OUT/servstat-tray-linux-$arch" "$d/servstat/servstat-tray"
  cp README.md packaging/arch/servstat-hub.service packaging/arch/servstat.svg "$d/servstat/"
  tar -czf "$DIST/servstat-$VER-linux-$arch.tar.gz" -C "$d" servstat
  rm -rf "$d"
done

# отдельные бинарники — тоже в релиз
cp hub/agents/srvagent-linux-amd64 hub/agents/srvagent-linux-arm64 "$DIST/"
for f in "$OUT"/srvhub-*-* "$OUT"/servstat-tray-*; do cp "$f" "$DIST/"; done

if [[ "$(uname)" == "Darwin" ]]; then
  echo "→ Servstat.app"
  APP="$OUT/Servstat.app"
  rm -rf "$APP"
  mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
  swiftc -O -swift-version 5 -target "$(uname -m)-apple-macos13.0" -o "$APP/Contents/MacOS/Servstat" tray/macos/main.swift
  cp "$OUT/srvhub" "$APP/Contents/Resources/srvhub"
  cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key><string>com.servstat.app</string>
  <key>CFBundleName</key><string>Servstat</string>
  <key>CFBundleExecutable</key><string>Servstat</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$VER</string>
  <key>CFBundleVersion</key><string>$VER</string>
  <key>LSMinimumSystemVersion</key><string>13.0</string>
  <key>LSUIElement</key><true/>
  <key>NSAppTransportSecurity</key><dict><key>NSAllowsLocalNetworking</key><true/></dict>
</dict></plist>
PLIST
  codesign --force --deep --sign - "$APP" >/dev/null 2>&1 || true
  (cd "$OUT" && ditto -c -k --keepParent Servstat.app "$DIST/servstat-$VER-macos-$(uname -m).zip")
fi

ls -lh "$DIST" | awk 'NR>1{print "   " $5 "\t" $9}'

if [[ "${1:-}" == "install" && "$(uname)" == "Darwin" ]]; then
  pkill -x Servstat 2>/dev/null || true
  sleep 1
  mkdir -p "$HOME/Applications"
  rm -rf "$HOME/Applications/Servstat.app"
  cp -R "$OUT/Servstat.app" "$HOME/Applications/"
  open "$HOME/Applications/Servstat.app"
  echo "установлено и запущено: ~/Applications/Servstat.app  (дашборд: http://localhost:9400)"
fi

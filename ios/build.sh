#!/bin/bash
# Сборка servstat для iPhone без проекта Xcode.
#   ./build.sh          — dist/servstat.ipa (неподписанный — для LiveContainer, SideStore, AltStore, TrollStore)
#   ./build.sh sim      — build/sim/Servstat.app для симулятора
set -euo pipefail
cd "$(dirname "$0")"
VERSION=1.0.0
BUILD=$(git rev-list --count HEAD 2>/dev/null || echo 1)
MODE=${1:-ipa}

if [ "$MODE" = sim ]; then
  SDK=iphonesimulator; TARGET=arm64-apple-ios16.0-simulator; PLAT=iPhoneSimulator; OUT=build/sim
else
  SDK=iphoneos; TARGET=arm64-apple-ios16.0; PLAT=iPhoneOS; OUT=build/ipa/Payload
fi
APP=$OUT/Servstat.app
rm -rf "$APP"; mkdir -p "$APP" build/icons dist

[ -f build/icons/AppIcon1024.png ] || swift icon.swift build/icons
cp build/icons/AppIcon60x60@2x.png build/icons/AppIcon60x60@3x.png build/icons/AppIcon76x76@2x~ipad.png build/icons/AppIcon76x76~ipad.png "$APP/"

xcrun -sdk $SDK swiftc -parse-as-library -swift-version 5 -target $TARGET -O \
  -o "$APP/Servstat" Sources/*.swift

sed -e "s/__VERSION__/$VERSION/" -e "s/__BUILD__/$BUILD/" -e "s/__PLATFORM__/$PLAT/" \
    -e "s/__PLATFORM_LC__/$(echo $SDK)/" Info.plist > "$APP/Info.plist"
plutil -lint -s "$APP/Info.plist"
printf 'APPL????' > "$APP/PkgInfo"

# подпись «ad-hoc»: симулятору нужна, LiveContainer всё равно переподпишет своим сертификатом
codesign --force --sign - --timestamp=none "$APP" >/dev/null

if [ "$MODE" = sim ]; then
  echo "собрано: $APP"
else
  (cd build/ipa && rm -f ../../dist/servstat.ipa && zip -qry ../../dist/servstat.ipa Payload)
  echo "собрано: $(pwd)/dist/servstat.ipa ($(du -h dist/servstat.ipa | cut -f1))"
fi

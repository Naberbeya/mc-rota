#!/usr/bin/env bash
# Sitedeki "İndir" düğmeleri için ajan uygulamasını üretir: apps/web/public/indir/
#   scripts/build-agent.sh [panel-adresi]
# Backend adresi ve anon anahtarı (herkese açık anahtar) kök .env'den okunur.
set -euo pipefail
cd "$(dirname "$0")/.."
PANEL="${1:-http://localhost:3000}"
# shellcheck disable=SC1091
set -a; source .env; set +a
OUT="$PWD/apps/web/public/indir"
rm -rf "$OUT" && mkdir -p "$OUT"
LDF="-s -w -X main.defaultBackend=$SUPABASE_URL -X main.defaultAnonKey=$SUPABASE_ANON_KEY -X main.defaultPanel=$PANEL"
build() { (cd apps/agent && GOOS=$1 GOARCH=$2 go build -trimpath -ldflags "$LDF $3" -o "$4" ./cmd/mcrota-agent); }

TMP=$(mktemp -d)
# macOS menü çubuğu simgesi (olay döngüsü) cgo ister: Mac'te clang ile, iki mimari ayrı derlenir.
CGO_ENABLED=1 CC="clang -arch arm64" build darwin arm64 "" "$TMP/arm64"
CGO_ENABLED=1 CC="clang -arch x86_64" build darwin amd64 "" "$TMP/amd64"
export CGO_ENABLED=0
APP="$TMP/MC Rota.app"
mkdir -p "$APP/Contents/MacOS"
lipo -create -output "$APP/Contents/MacOS/mcrota-agent" "$TMP/arm64" "$TMP/amd64"
cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleName</key><string>MC Rota</string>
  <key>CFBundleIdentifier</key><string>app.mcrota.agent</string>
  <key>CFBundleExecutable</key><string>mcrota-agent</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>1.0</string>
  <key>LSMinimumSystemVersion</key><string>11.0</string>
  <key>LSUIElement</key><true/>
</dict></plist>
PLIST
codesign --force --deep -s - "$APP" 2>/dev/null || true
(cd "$TMP" && ditto -c -k --keepParent "MC Rota.app" MC-Rota-macOS.zip)
mv "$TMP/MC-Rota-macOS.zip" "$OUT/"
build windows amd64 "-H windowsgui" "$OUT/MC-Rota-Windows.exe"
build linux amd64 "" "$OUT/MC-Rota-Linux"
rm -rf "$TMP"
ls -la "$OUT"

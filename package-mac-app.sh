#!/bin/sh
# Package an existing Mirador binary as a macOS .app bundle.
#
# Usage:
#   ./package-mac-app.sh mirador-darwin-arm64   # downloaded release binary
#   ./package-mac-app.sh ./mirador              # your own build
#
# Writes Mirador.app in the current directory. Needs no Go and no Xcode —
# only a binary and (optionally) the icon next to this script.
# Version is already embedded in the binary via build-time ldflags.

set -e

# Preflight: detect and stop running Mirador on the default port
if lsof -ti :8080 >/dev/null 2>&1; then
  echo "==> Mirador appears to be running on port 8080. Stopping it..."
  # Kill the specific PID holding port 8080
  lsof -ti :8080 | xargs -r kill 2>/dev/null
  sleep 1
  # If still there, force kill
  if lsof -ti :8080 >/dev/null 2>&1; then
    lsof -ti :8080 | xargs -r kill -9 2>/dev/null
    sleep 1
  fi
  if lsof -ti :8080 >/dev/null 2>&1; then
    echo "    Could not stop existing process. Please quit Mirador manually." >&2
    exit 1
  fi
  echo "    Stopped."
fi

BIN="${1:-}"
APP_NAME="Mirador"
HERE=$(cd "$(dirname "$0")" && pwd)
ICON="$HERE/internal/static/icons/mirador.icns"

if [ -z "$BIN" ] || [ ! -f "$BIN" ]; then
  echo "Usage: $0 <path-to-mirador-binary>" >&2
  echo "Example: $0 mirador-darwin-arm64" >&2
  exit 1
fi

echo "==> Creating $APP_NAME.app from $BIN"
rm -rf "$APP_NAME.app"
mkdir -p "$APP_NAME.app/Contents/MacOS" "$APP_NAME.app/Contents/Resources"
cp "$BIN" "$APP_NAME.app/Contents/MacOS/mirador"
chmod +x "$APP_NAME.app/Contents/MacOS/mirador"

if [ -f "$ICON" ]; then
  cp "$ICON" "$APP_NAME.app/Contents/Resources/mirador.icns"
else
  echo "==> No icon at $ICON, bundling without one"
fi

cat > "$APP_NAME.app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleExecutable</key><string>mirador</string>
	<key>CFBundleIdentifier</key><string>com.jplassnibatt.mirador</string>
	<key>CFBundleName</key><string>Mirador</string>
	<key>CFBundleDisplayName</key><string>Mirador</string>
	<key>CFBundleIconFile</key><string>mirador</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>NSHighResolutionCapable</key><true/>
	<key>LSUIElement</key><true/>
</dict>
</plist>
PLIST

# Ad-hoc signing only exists on macOS; skip it silently elsewhere.
codesign --sign - --force --deep "$APP_NAME.app" 2>/dev/null || true

echo "==> Done: $PWD/$APP_NAME.app"

open "$PWD/$APP_NAME.app"

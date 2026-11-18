#!/bin/sh
# Build Mirador from source and package it as a macOS .app bundle.
#
# Usage:
#   ./build-mac-app.sh [arm64 | amd64] [version]
# Example:
#  ./build-mac-app.sh arm64 1.1.0   # Apple Silicon, custom version
#
# Requires Go 1.22+ and a C compiler (Xcode Command Line Tools:
# `xcode-select --install`), because the SQLite driver uses CGO.
# No Go? Download a release binary and run ./package-mac-app.sh instead.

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

ARCH="${1:-arm64}"
VERSION="${2:-1.0.0}"
HERE=$(cd "$(dirname "$0")" && pwd)

case "$ARCH" in
  arm64|amd64) ;;
  *)
    echo "Usage: $0 [arm64|amd64] [version]" >&2
    exit 1
    ;;
esac

if ! command -v go >/dev/null 2>&1; then
  echo "Go not found. Install it (brew install go, or https://go.dev/dl), or" >&2
  echo "download a release binary and run ./package-mac-app.sh instead." >&2
  exit 1
fi
if ! command -v cc >/dev/null 2>&1; then
  echo "C compiler not found. On macOS run: xcode-select --install" >&2
  exit 1
fi

if [ "$(uname -s)" != "Darwin" ]; then
  echo "Build the .app on macOS. The SQLite driver needs CGO, so cross-building" >&2
  echo "elsewhere silently produces a binary that cannot open the database." >&2
  exit 1
fi
if [ "$(go env CGO_ENABLED)" != "1" ]; then
  echo "CGO is disabled, but the SQLite driver needs it." >&2
  echo "Rebuild without CGO_ENABLED=0 (or install the Xcode command line tools)." >&2
  exit 1
fi

echo "==> Building mirador (darwin/$ARCH, version $VERSION)"
GOOS=darwin GOARCH="$ARCH" go build \
  -ldflags "-X main.version=$VERSION" \
  -o mirador-build .

sh "$HERE/package-mac-app.sh" mirador-build
rm -f mirador-build

echo "==> Launching Mirador.app..."
open "$PWD/Mirador.app"

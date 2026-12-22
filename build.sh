#!/usr/bin/env bash
# Builds the plugin and Tonebench.exe into dist/. Works on Linux and in Git Bash
# on Windows. Needs Go and MinGW-w64 (gcc + windres).
set -euo pipefail
cd "$(dirname "$0")"
P=""; command -v x86_64-w64-mingw32-gcc >/dev/null && P=x86_64-w64-mingw32-
WINDRES="${P}windres"; command -v "$WINDRES" >/dev/null || WINDRES=windres
VERSION="$(tr -d ' \r\n' < app/VERSION)"
IFS=.- read -r MA MI PA _ BETA <<< "$VERSION"
mkdir -p dist app/assets

"${P}gcc" -O2 -Wall -Wno-unused-function -shared -static-libgcc -s -Wl,--kill-at,--no-insert-timestamp \
  -o app/assets/TonebenchDynamics.dll plugin/vstplugin.c plugin/exports.def -lm
[ "${1:-}" = plugin ] && exit 0

sed -e "s/@NUM@/$MA,$MI,$PA,${BETA:-0}/g" -e "s/@VERSION@/$VERSION/g" app/app.rc.in > app/app.rc
(cd app && "$WINDRES" -O coff -o rsrc_windows_amd64.syso app.rc &&
  GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-s -w -H=windowsgui" -o ../dist/Tonebench.exe .)
echo "Built dist/Tonebench.exe $VERSION"

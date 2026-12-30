#!/usr/bin/env bash
# Builds the plugin, the mixer and Tonebench.exe into dist/. Works on Linux and in Git Bash
# on Windows. Needs Go and MinGW-w64 (gcc, g++ and windres).
set -euo pipefail
cd "$(dirname "$0")"
P=""; command -v x86_64-w64-mingw32-gcc >/dev/null && P=x86_64-w64-mingw32-
WINDRES="${P}windres"; command -v "$WINDRES" >/dev/null || WINDRES=windres
VERSION="$(tr -d ' \r\n' < app/VERSION)"
IFS=.- read -r MA MI PA _ BETA <<< "$VERSION"
mkdir -p dist app/assets

"${P}gcc" -O2 -Wall -Wno-unused-function -shared -static-libgcc -s -Wl,--kill-at,--no-insert-timestamp \
  -o app/assets/TonebenchDynamics.dll plugin/vstplugin.c plugin/exports.def -lm
sed -e "s/@NUM@/$MA,$MI,$PA,${BETA:-0}/g" -e "s/@VERSION@/$VERSION/g" -e 's/^1 ICON.*/1 ICON "app\/icon.ico"/' -e '/app.manifest/d' \
  -e 's/"FileDescription", "Tonebench"/"FileDescription", "Tonebench Mixer"/' -e 's/Tonebench.exe/TonebenchMixer.exe/' app/app.rc.in > dist/mixer.rc
"$WINDRES" -O coff -o dist/mixer.res dist/mixer.rc
"${P}g++" -std=c++17 -O2 -Wall -Wno-unused-function -static -s -Wl,--no-insert-timestamp \
  -o app/assets/TonebenchMixer.exe mixer/mixer.cpp dist/mixer.res -lole32 -lavrt -lversion
rm -f dist/mixer.rc dist/mixer.res
[ "${1:-}" = plugin ] && exit 0

sed -e "s/@NUM@/$MA,$MI,$PA,${BETA:-0}/g" -e "s/@VERSION@/$VERSION/g" app/app.rc.in > app/app.rc
(cd app && "$WINDRES" -O coff -o rsrc_windows_amd64.syso app.rc &&
  GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-s -w -H=windowsgui" -o ../dist/Tonebench.exe .)
echo "Built dist/Tonebench.exe $VERSION"

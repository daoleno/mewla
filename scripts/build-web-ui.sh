#!/usr/bin/env bash
# Package the Mewla client for the browser and stage it for embedding in the
# mewla daemon.
#
# `nsh package --target web` writes content-hashed files; each is stored
# gzip-only in daemon/webui/dist and the daemon serves the compressed bytes
# directly. Run before `go build ./cmd/mewla`. Uses the pinned NSH in $NSH_HOME
# (default ~/.nsh; client/scripts/fetch-nsh.sh installs it when missing), never
# another nsh on PATH: the package carries NSH's web runtime, which must be the
# version the app is built and tested with.
#
# Usage:
#   ./scripts/build-web-ui.sh

set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT="$ROOT/daemon/webui/dist"
STAGE="$(mktemp -d "${TMPDIR:-/tmp}/web-ui.XXXXXX")"
trap 'rm -rf "$STAGE"' EXIT

"$ROOT/client/scripts/fetch-nsh.sh" >/dev/null
NSH="${NSH_HOME:-$HOME/.nsh}/bin/nsh"

python3 -I "$ROOT/scripts/nsh-strict.py" "$NSH" package --target web -o "$STAGE/package" "$ROOT/client/ui"
# The package is one folder named after the app.
APP="$(dirname "$(find "$STAGE/package" -mindepth 2 -maxdepth 2 -name index.html | head -1)")"
test -f "$APP/index.html"
# Every pet image the app names is in the package, where index.html's asset map sends it.
python3 "$ROOT/client/scripts/check-pet-assets.py" web "$APP"
# While the runtime downloads (minutes through a slow tunnel), the page is Mewla's: the app's background and its pet.
python3 -I "$ROOT/scripts/web-splash.py" "$APP" "$ROOT"
# Every file the page names is at the site's root (nsh.json web.base "/"), where the daemon serves
# them, so a deep link such as /sessions/<id> loads them when it is reloaded or opened.
python3 -I "$ROOT/scripts/web-page-root.py" "$APP/index.html"
# The web terminal's page (an NSH web view) loads these from <origin>/terminal/: its script, its VT
# (libghostty-vt with the phones' packer and glyphs, WebAssembly; built once, then cached) and the
# phones' face (client/native/terminal/fonts, SIL OFL 1.1).
mkdir -p "$APP/terminal"
cp "$ROOT/client/ui/web/terminal/terminal.js" "$APP/terminal/terminal.js"
# An assignment, so a failed build stops here (pipefail); its last line is the module's path.
VT_WASM="$("$ROOT/scripts/build-libghostty-web.sh" | tail -1)"
cp "$VT_WASM" "$APP/terminal/mewla-vt.wasm"
for file in MapleMono-NF-Regular.ttf MapleMono-NF-SemiBold.ttf MapleMono-NF-Italic.ttf MapleMono-NF-SemiBoldItalic.ttf; do
  cp "$ROOT/client/native/terminal/fonts/$file" "$APP/terminal/$file"
done
# Agents' UI cards run in no browser for now (client/ui/web/host.js WEB_CARDS: what would turn them on is written
# there), so the web UI carries no card runtime (about 5 MB). With MEWLA_WEB_CARDS=1 (and WEB_CARDS on) they run in
# sandboxed frames (`mewla.genuiCard`) on a runtime linked with all a card may import (client/genui-web), fetched by the
# page when the first card shows: /card/runtime.wasm, beside the frame's script. The frames import the app's own NSH
# web runtime, so both packages must carry the same one.
if [ "${MEWLA_WEB_CARDS:-0}" = 1 ]; then
  "$NSH" package --target web -o "$STAGE/card" "$ROOT/client/genui-web"
  CARD="$(dirname "$(find "$STAGE/card" -mindepth 2 -maxdepth 2 -name index.html | head -1)")"
  APP_RUNTIME="$(cd "$APP" && ls nsh.*.js | grep -v -e prefetch -e start)"
  CARD_RUNTIME="$(cd "$CARD" && ls nsh.*.js | grep -v -e prefetch -e start)"
  if [ "$APP_RUNTIME" != "$CARD_RUNTIME" ]; then
    echo "build-web-ui: the card runtime's NSH web runtime ($CARD_RUNTIME) is not the app's ($APP_RUNTIME)" >&2
    exit 1
  fi
  mkdir -p "$APP/card"
  cp "$(ls "$CARD"/nsh.*.wasm | head -1)" "$APP/card/runtime.wasm"
  cp "$ROOT/client/ui/web/card/frame.js" "$APP/card/frame.js"
fi
# NSH writes .gz and .br beside some files: keep one gzip of every file.
find "$APP" -type f \( -name '*.gz' -o -name '*.br' \) -delete
find "$APP" -type f -exec gzip -9 -n {} +

# A dev daemon serves $OUT from disk while this runs (mewla-dev), so the new
# package replaces the old one in one rename, never file by file.
NEXT="$OUT.next.$$"
OLD="$OUT.old.$$"
rm -rf "$NEXT"
mkdir -p "$NEXT"
cp -R "$APP/." "$NEXT/"
if [ -f "$OUT/.gitkeep" ]; then cp "$OUT/.gitkeep" "$NEXT/.gitkeep"; fi
if [ -d "$OUT" ]; then mv "$OUT" "$OLD"; fi
mv "$NEXT" "$OUT"
rm -rf "$OLD"
echo "Web UI staged in $OUT ($(du -sh "$OUT" | cut -f1) gzip)"

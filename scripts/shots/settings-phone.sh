#!/usr/bin/env bash
# Settings, or any page a scene names, in the phone's and the window's layout, no device: an `nsh dev` server of
# client/ui/fixture/SettingsApp.tsx (never port 8790, the owner's phone's) and Playwright Chromium. One picture a scene
# (settings-phone.mjs says what a scene holds), in OUTDIR.
#   scripts/shots/settings-phone.sh SCENES.json [OUTDIR]        PORT=8843 by default
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
nsh="${NSH:-${NSH_HOME:-$HOME/.nsh}/bin/nsh}"
port="${PORT:-8843}"
[[ "$port" != 8790 ]] || { echo "settings-phone.sh: 8790 is the owner's phone's dev server" >&2; exit 1; }
scenes="$(realpath "$1")"
out="${2:-$(mktemp -d "${TMPDIR:-/tmp}/settings-phone.XXXXXX")}"
mkdir -p "$out"; out="$(cd "$out" && pwd)"
# Playwright as the terminal corpus pins and caches it: never in the repository.
cache="${CORPUS_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/mewla/terminal-corpus}"
version="$(tr -d '[:space:]' < "$repo/scripts/terminal-corpus/playwright-version.txt")"
mkdir -p "$cache"
if [[ "$(python3 -I -c 'import json,sys;print(json.load(open(sys.argv[1])).get("version",""))' "$cache/node_modules/playwright-core/package.json" 2>/dev/null || true)" != "$version" ]]; then
  [[ -f "$cache/package.json" ]] || echo '{"private":true}' > "$cache/package.json"
  (cd "$cache" && timeout 300 bun add "playwright-core@$version" > /dev/null)
fi
core="$cache/node_modules/playwright-core"
export PLAYWRIGHT_BROWSERS_PATH="${PLAYWRIGHT_BROWSERS_PATH:-$cache/browsers}"
compgen -G "$PLAYWRIGHT_BROWSERS_PATH/chromium-*/INSTALLATION_COMPLETE" > /dev/null || timeout 600 bun "$core/cli.js" install chromium >&2
(cd "$repo/client/ui" && exec "$nsh" dev --release --server-only --host 127.0.0.1 --port "$port" fixture/SettingsApp.tsx) > "$out/dev.log" 2>&1 &
dev=$!
trap 'kill "$dev" 2>/dev/null || true' EXIT
for _ in $(seq 1 120); do grep -q "dev server" "$out/dev.log" && break; sleep 0.5; done
node "$here/settings-phone.mjs" "$core" "http://127.0.0.1:$port/" "$out" "$scenes"
echo "$out"

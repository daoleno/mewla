#!/usr/bin/env bash
# Settings › Permissions in the phone's layout, no device: an `nsh dev` server of client/ui/fixture/PermissionsApp.tsx
# (never port 8790, the owner's phone's) and Playwright Chromium as a touch phone 393x852 (permissions-phone.mjs).
# Writes ONE image, light | dark for each step (computer page, then the Permissions it opens), and prints its path.
#   scripts/shots/permissions-phone.sh [OUTDIR]        PORT=8797 by default
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
nsh="${NSH:-${NSH_HOME:-$HOME/.nsh}/bin/nsh}"
port="${PORT:-8797}"
[[ "$port" != 8790 ]] || { echo "permissions-phone.sh: 8790 is the owner's phone's dev server" >&2; exit 1; }
out="${1:-$(mktemp -d "${TMPDIR:-/tmp}/permissions-phone.XXXXXX")}"
mkdir -p "$out"; out="$(cd "$out" && pwd)"
# Playwright as the terminal corpus pins and caches it (as product-shots.sh's web-phone lane): never in the repository.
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
(cd "$repo/client/ui" && exec "$nsh" dev --release --server-only --host 127.0.0.1 --port "$port" fixture/PermissionsApp.tsx) > "$out/dev.log" 2>&1 &
dev=$!
trap 'kill "$dev" 2>/dev/null || true' EXIT
for _ in $(seq 1 120); do grep -q "dev server" "$out/dev.log" && break; sleep 1; done
node "$here/permissions-phone.mjs" "$core" "http://127.0.0.1:$port/" "$out" 393 852
python3 -I - "$out" <<'PY'
import sys, pathlib
from PIL import Image
out = pathlib.Path(sys.argv[1])
steps = ["1-computer", "2-permissions"]
ims = [Image.open(out / f"{s}-{k}.png").convert("RGB") for s in steps for k in ("light", "dark")]
ims = [im.resize((im.width // 3, im.height // 3)) for im in ims]
canvas = Image.new("RGB", (sum(i.width for i in ims) + 20 * (len(ims) - 1), max(i.height for i in ims)), (60, 60, 60))
x = 0
for im in ims:
    canvas.paste(im, (x, 0)); x += im.width + 20
canvas.save(out / "permissions-phone.png")
PY
echo "$out/permissions-phone.png"

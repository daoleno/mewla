#!/usr/bin/env bash
# Moving between computers in a real browser, no device (scripts/shots/quick-switch.mjs): an `nsh dev` server of
# client/ui/fixture/QuickSwitchApp.tsx (never port 8790, the owner's phone's) and Playwright Chromium, as a touch phone and
# as a desktop window. Checks each way, and writes one picture (all.png) and a video of the phone's gesture.
#   scripts/shots/quick-switch.sh [OUTDIR]        PORT=8798 by default
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
nsh="${NSH:-${NSH_HOME:-$HOME/.nsh}/bin/nsh}"
port="${PORT:-8798}"
[[ "$port" != 8790 ]] || { echo "quick-switch.sh: 8790 is the owner's phone's dev server" >&2; exit 1; }
out="${1:-$(mktemp -d "${TMPDIR:-/tmp}/quick-switch.XXXXXX")}"
mkdir -p "$out"; out="$(cd "$out" && pwd)"
# Playwright as permissions-phone.sh caches it (run that, or product-shots.sh, once to install it).
cache="${CORPUS_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/mewla/terminal-corpus}"
core="$cache/node_modules/playwright-core"
[[ -d "$core" ]] || { echo "quick-switch.sh: no playwright-core in $cache; scripts/shots/permissions-phone.sh installs it" >&2; exit 1; }
export PLAYWRIGHT_BROWSERS_PATH="${PLAYWRIGHT_BROWSERS_PATH:-$cache/browsers}"
(cd "$repo/client/ui" && exec "$nsh" dev --release --server-only --host 127.0.0.1 --port "$port" fixture/QuickSwitchApp.tsx) > "$out/dev.log" 2>&1 &
dev=$!
trap 'kill "$dev" 2>/dev/null || true' EXIT
for _ in $(seq 1 240); do grep -q "dev server" "$out/dev.log" && break; sleep 0.25; done
status=0
node "$here/quick-switch.mjs" "$core" "http://127.0.0.1:$port/" "$out" || status=$?
python3 -I - "$out" <<'PY'
import sys, pathlib
from PIL import Image
out = pathlib.Path(sys.argv[1])
rows = [[f"phone-{n}-{k}" for k in ("light", "dark") for n in ("1-hold", "2-slide", "3-there")], [f"desktop-{n}-{k}" for k in ("light", "dark") for n in ("2-menu", "3-held")]]
made = []
for row, height in zip(rows, (844, 560)):
    ims = [Image.open(p).convert("RGB") for name in row if (p := out / f"{name}.png").exists()]
    if not ims: continue
    ims = [im.resize((im.width * height // im.height, height)) for im in ims]
    line = Image.new("RGB", (sum(i.width for i in ims) + 16 * (len(ims) - 1), height), (60, 60, 60)); x = 0
    for im in ims: line.paste(im, (x, 0)); x += im.width + 16
    made.append(line)
canvas = Image.new("RGB", (max(i.width for i in made), sum(i.height for i in made) + 16 * (len(made) - 1)), (60, 60, 60)); y = 0
for line in made: canvas.paste(line, (0, y)); y += line.height + 16
canvas.save(out / "all.png"); print(out / "all.png")
PY
exit "$status"

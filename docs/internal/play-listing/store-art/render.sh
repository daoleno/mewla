#!/usr/bin/env bash
# The Play listing's graphics in one command: docs/internal/play-listing/store-art/render.sh
# renders phone-1..8-*.png (1080x1920), tablet7-1..7-*.png and tablet10-1..6-*.png (1920x1080) and feature-1024x500.png into docs/internal/play-listing/ from captures/
# (raw screenshots of the Android app; capture.sh retakes them on the lane phone). Headless Chrome via playwright-core:
# PLAYWRIGHT_CORE=/path/to/node_modules/playwright-core, else the global npm one; CHROME=/path (default google-chrome-stable).
#   render.sh [plan tray ... feature tablet7 tablet10]   only these (a phone frame by name, a tablet set by its name)
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
out="$(dirname "$here")"
if [[ -z "${PLAYWRIGHT_CORE:-}" ]]; then
  PLAYWRIGHT_CORE="$(npm root -g 2>/dev/null)/playwright-core"
  [[ -d "$PLAYWRIGHT_CORE" ]] || { echo "render.sh: set PLAYWRIGHT_CORE to a playwright-core directory" >&2; exit 1; }
  export PLAYWRIGHT_CORE
fi
node "$here/render.mjs" "$out" "$@"

#!/usr/bin/env bash
# The store listings' pictures in one command, from the landing page's own tokens, fonts and cats (site/paper.css,
# site/landing) and the captures here: change the landing, run this again.
#   render.sh [set...]   appstore (docs/internal/app-store-listing), phone, tablet7, tablet10, feature (docs/internal/play-listing)
# Captures: scripts/shots/product-shots.sh appstore (a Mac) and play (the lane phone), copied into captures/.
# Headless Chrome (CHROME) through playwright-core (PLAYWRIGHT_CORE; default the copy product-shots.sh web-phone keeps), ImageMagick.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
export PLAYWRIGHT_CORE="${PLAYWRIGHT_CORE:-${CORPUS_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/mewla/terminal-corpus}/node_modules/playwright-core}"
[[ -d "$PLAYWRIGHT_CORE" ]] || { echo "render.sh: no playwright-core; run scripts/shots/product-shots.sh web-phone once, or set PLAYWRIGHT_CORE" >&2; exit 1; }
exec node "$here/render.mjs" "$@"

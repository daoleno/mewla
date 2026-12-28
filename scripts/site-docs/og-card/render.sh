#!/bin/sh
# Render the link-preview card to site/mewla-agent-card.jpg. Needs Google Chrome and ImageMagick.
# Headless Chrome's window is taller than its page, so render tall and crop the top 630 px.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
chrome=${CHROME:-google-chrome-stable}
"$chrome" --headless=new --no-sandbox --user-data-dir="$tmp/profile" --allow-file-access-from-files \
  --hide-scrollbars --force-device-scale-factor=1 --window-size=1200,900 --virtual-time-budget=4000 \
  --screenshot="$tmp/card.png" "file://$here/index.html" >/dev/null 2>&1
magick "$tmp/card.png" -crop 1200x630+0+0 +repage -strip -quality 88 "$here/../../../site/mewla-agent-card.jpg"
# The addresses of links shared before show the same card.
cp "$here/../../../site/mewla-agent-card.jpg" "$here/../../../site/mewla-card.jpg"
magick "$here/../../../site/mewla-agent-card.jpg" -strip "$here/../../../site/og-card.png"

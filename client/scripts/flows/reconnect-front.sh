#!/usr/bin/env bash
# The app in front comes back within seconds after its computer does (craft plan 12-06 V15: it took 27.6 s, its retries
# having grown to 30 s while the computer was away; in front they now stop at 5 s, core/transport.ts
# `foregroundMaxRetryMs`). The lane daemon stops for 70 s with Brain open in front, then starts again; the header must be
# back to how it looked connected within 7 s (5 s at most between retries, plus the handshake and a screenshot's time).
# lane-only: stops and starts the lane's own test daemon (never the live one).
set -euo pipefail
scratch="$(mktemp -d "${TMPDIR:-/tmp}/reconnect.XXXXXX")"
header() { ANDROID_SERIAL="${ANDROID_SERIAL:-emulator-5584}" python3 -I "$(dirname "${BASH_SOURCE[0]}")/../lib/screencap.py" png "$scratch/$1.png"; }
# The share of the header's pixels (the top 320 px: status bar excluded) that differ from the connected shot.
differs() {
  python3 -I - "$scratch/connected.png" "$scratch/$1.png" <<'PY'
import sys
from PIL import Image, ImageChops
a, b = (Image.open(p).convert("L").crop((0, 90, 1080, 320)) for p in sys.argv[1:3])
d = ImageChops.difference(a, b).point(lambda v: 255 if v > 24 else 0)
print(f"{1 - d.histogram()[0] / (a.width * a.height):.4f}")
PY
}

sleep 4
header connected
"$PHONE" daemon-down
sleep 70
header away
away=$(differs away)
python3 -I -c "import sys; sys.exit(0 if float('$away') > 0.01 else 1)" || { echo "the header did not change while the computer was away ($away)"; exit 1; }
"$PHONE" daemon-up
started=$(date +%s.%N)
for _ in $(seq 1 60); do
  header now
  share=$(differs now)
  if python3 -I -c "import sys; sys.exit(0 if float('$share') < 0.005 else 1)"; then
    took=$(python3 -I -c "import time; print(f'{time.time() - $started:.1f}')")
    python3 -I -c "import sys; sys.exit(0 if $took <= 7 else 1)" || { echo "back after ${took} s (more than 7)"; exit 1; }
    echo "in front, back ${took} s after the computer"
    exit 0
  fi
  sleep 0.3
done
echo "the header did not come back within the flow's time"
exit 1

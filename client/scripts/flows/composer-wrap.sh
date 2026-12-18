#!/usr/bin/env bash
# A wrapped draft's box is as tall as its text (owner 12-17 23:59, a 3-line Chinese draft with a blank line under it).
# The Android input draws its lines at the font's own pitch; the frame is sized at the style's leading, so a leading
# larger than the pitch left a blank strip that grew with every line. The draft arrives whole (a share into the composer),
# as a long paste does, then the last ink in the field is measured against the field's bottom edge.
set -euo pipefail
dir="$(mktemp -d "${TMPDIR:-/tmp}/composer-wrap.XXXXXX")"
# The draft must not outlive the flow: the next flow's reset waits for Brain's empty composer ("Tell Brain"), and a draft
# left in it fails that wait for good (v0.4.90 release run: the flow after this one died in it, silently).
cleanup() {
  for _ in 1 2 3; do
    "$PHONE" shows '^Tell Brain$' 2 >/dev/null 2>&1 && return 0
    "$PHONE" tap '^composer$' 5 >/dev/null 2>&1 || { adb shell input keyevent KEYCODE_BACK; continue; }
    adb shell input keycombination KEYCODE_CTRL_LEFT KEYCODE_A
    adb shell input keyevent KEYCODE_DEL
    # The end of the whole text (MOVE_END alone is the end of the caret's wrapped line: on the release emulator's narrower
    # screen the draft wrapped over more lines, and what lay after the caret's line stayed).
    adb shell input keycombination KEYCODE_CTRL_LEFT KEYCODE_MOVE_END
    for _ in $(seq 1 120); do adb shell input keyevent KEYCODE_DEL; done
    adb shell input keyevent KEYCODE_BACK
  done
  echo "composer-wrap: the draft is still in the composer:" >&2
  "$PHONE" dump >&2 || true
}
trap cleanup EXIT
"$PHONE" tap '^Tell Brain$' >/dev/null
adb shell input keyevent KEYCODE_BACK
line="我记得之前有一个让你看 Skydrift 实现原理的，逆向得任务，这个最后的结论是啥？"
"$PHONE" share-text "$line"$'\n'"$line"
for _ in $(seq 1 20); do "$PHONE" dump | grep -q '^composer-tools$' && break; sleep 0.5; done
"$PHONE" dump | grep -q '^composer-tools$' || { echo "composer-wrap: the shared draft did not open the composer" >&2; exit 1; }
sleep 1
"$PHONE" shot "$dir/shot.png" >/dev/null
adb shell rm -f /sdcard/l.xml
adb shell uiautomator dump /sdcard/l.xml >/dev/null 2>&1
adb shell cat /sdcard/l.xml > "$dir/l.xml"
# The device's own density (the lane phone is 420, a release emulator may not be).
dpi="$(adb shell wm density | grep -oE '[0-9]+' | tail -1)"
python3 -I - "$dir/l.xml" "$dir/shot.png" "${dpi:-420}" <<'PY'
import re, sys
from PIL import Image
xml, png = sys.argv[1:3]
density = int(sys.argv[3]) / 160
text = open(xml, encoding="utf-8").read()
box = None
for n in re.finditer(r"<node [^>]*>", text):
    s = n.group(0)
    if 'resource-id="composer"' in s:
        box = tuple(map(int, re.search(r'bounds="\[(\d+),(\d+)\]\[(\d+),(\d+)\]"', s).groups()))
assert box, "no composer node"
x1, y1, x2, y2 = box
im = Image.open(png).convert("L")
ink = [y for y in range(y1, y2) if min(im.getpixel((x, y)) for x in range(x1 + 20, x2 - 20, 2)) < 110]
assert ink, "no text ink in the composer"
gap = (y2 - ink[-1]) / density
lines = (ink[-1] - ink[0]) / density
print(f"composer-wrap: input {(y2 - y1) / density:.0f} dp, ink to the bottom edge {gap:.1f} dp")
# 14 (the pad under a closed field's text) + 4 per line over four lines was the bug (about 32); now 6 + the font's own descent (about 17).
if gap > 24:
    sys.exit(f"composer-wrap: {gap:.1f} dp of blank under the last line (more than 24): the frame is taller than its text")
PY
echo "composer-wrap ok"

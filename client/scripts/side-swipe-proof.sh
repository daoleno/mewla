#!/usr/bin/env bash
# Brain's sideways swipes on the lane phone (owner 12-17, round 2: a finger moving right pulls the cat's page in from the
# left, where the cat is; one moving left pulls Work in from the right, where its control is; each goes back the way it
# came; never while reading back through Brain's history). Runs on first-run.sh's rig (a fresh pair to an isolated daemon
# whose Codex Brain answers from lib/mock-responses.py), so Brain's replies hold what scrolls sideways (a long code
# line, a wide table). With gesture navigation on, it shows, one frame each in OUT:
#   a finger moving right mid-thread pulls the page (the cat's face) and opens the cat's page; a finger moving left
#   and the system's back gesture each close it; a finger moving left opens Work from the right (its state's dot);
#   a finger moving right and the back gesture each close it;
#   long vertical drags with sideways drift scroll the thread and open nothing; a sideways drag on a code block
#   scrolls the code and opens nothing; a drag from either screen edge is the system's, never Brain's.
#   client/scripts/side-swipe-proof.sh OUT
set -euo pipefail
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  here="$(cd "$(dirname "$0")" && pwd)"
  THEN="$here/side-swipe-proof.sh" exec "$here/first-run.sh" "$@"
fi

# Sourced by first-run.sh once Brain answered: $S, $pkg, $out, phone, shot, log and fail are its.
xml() { adb -s "$S" exec-out uiautomator dump /dev/tty 2>/dev/null; }
has() { xml | grep -q "resource-id=\"$1\""; }
# Bounds "l t r b" of the first node with this resource id that is on the screen.
bounds() {
  xml | python3 -I -c '
import re, sys
xml, rid = sys.stdin.read(), sys.argv[1]
for m in re.finditer(r"<node [^>]*>", xml):
    if f"resource-id=\"{rid}\"" in m.group(0):
        l, t, r, b = map(int, re.search(r"bounds=\"\[(\d+),(\d+)\]\[(\d+),(\d+)\]\"", m.group(0)).groups())
        if b - t > 40:
            print(l, t, r, b); break' "$1"
}
# A finger from (x, y) to (x2, y2) in N moves, a frame NAME taken halfway with the finger still down.
finger() {
  local x=$1 y=$2 x2=$3 y2=$4 n=${5:-10} name=${6:-} i
  adb -s "$S" shell input motionevent DOWN "$x" "$y"
  for i in $(seq 1 "$n"); do
    adb -s "$S" shell input motionevent MOVE "$((x + (x2 - x) * i / n))" "$((y + (y2 - y) * i / n))"
    if [[ -n "$name" && $i -eq $((n * 6 / 10)) ]]; then shot "$name"; fi
  done
  adb -s "$S" shell input motionevent UP "$x2" "$y2"
  sleep 1.5
}
nothing_opened() {
  local dump; dump="$(xml)"
  if grep -q 'resource-id="tray-overlay"' <<< "$dump"; then fail "$1: Work opened"; fi
  if grep -q 'resource-id="cat-panel"' <<< "$dump"; then fail "$1: the cat's page opened"; fi
  grep -q 'resource-id="brain-chat"' <<< "$dump" || fail "$1: Brain is not on the screen"
}
# Bounds "l t r b" of the first node whose text is exactly TEXT.
text_bounds() {
  xml | python3 -I -c '
import re, sys
xml, text = sys.stdin.read(), sys.argv[1]
for m in re.finditer(r"<node [^>]*>", xml):
    if f"text=\"{text}\"" in m.group(0):
        print(*re.search(r"bounds=\"\[(\d+),(\d+)\]\[(\d+),(\d+)\]\"", m.group(0)).groups()); break' "$1"
}
crop_sum() { # a checksum of the screen's rows t..b (what moved there)
  local raw="${TMPDIR:-/tmp}/side-swipe.$$.raw"
  ANDROID_SERIAL="$S" python3 -I "$(dirname "${BASH_SOURCE[0]}")/lib/screencap.py" raw "$raw" || return 1
  python3 -I -c '
import hashlib, struct, sys
d = open(sys.argv[3], "rb").read(); w, h = struct.unpack("<II", d[:8]); t, b = int(sys.argv[1]), int(sys.argv[2])
off = len(d) - w * h * 4
print(hashlib.sha1(d[off + t * w * 4: off + b * w * 4]).hexdigest()[:12])' "$1" "$2" "$raw"
}

read -r W H < <(adb -s "$S" shell wm size | grep -o '[0-9]*x[0-9]*' | tail -1 | tr x ' ')
nav="$(adb -s "$S" shell settings get secure navigation_mode | tr -d '\r')"
if [[ "$nav" != 2 ]]; then
  adb -s "$S" shell cmd overlay enable-exclusive --category com.android.internal.systemui.navbar.gestural > /dev/null
  sleep 3
fi
nav="$(adb -s "$S" shell settings get secure navigation_mode | tr -d '\r')"
[[ "$nav" == 2 ]] || fail "gesture navigation is not on (navigation_mode=$nav)"
log "5. gesture navigation on, ${W}x${H}; Brain gets a history with a code block and a table"
for _ in 1 2; do
  word="$(od -An -N4 -tx1 /dev/urandom | tr -d ' \n')"
  phone type "wide-$word" || fail "no composer"
  phone tap '^send$' > /dev/null || fail "no send button"
  # The reply is longer than the screen: its last line is the one in view.
  phone shows "Line 13 of a long reply about $word" 180 || { shot fail-no-reply; fail "no wide reply within 3 min"; }
done
sleep 2; shot 5-history
mid=$((H * 45 / 100))

log "6. a finger moving right mid-thread: the page follows, the cat's face shows at the left, the cat's page opens"
finger $((W / 4)) "$mid" $((W * 3 / 4)) "$mid" 10 6-pull-right
phone shows 'Computers' 10 || fail "the cat's page did not open"
has computer-page || fail "no computer-page"
has cat-panel || fail "the cat's page is not the left panel"
shot 7-cat-page
log "7. the way back: a finger moving left closes the cat's page; so does the system's back gesture from the left edge"
finger $((W * 3 / 4)) "$mid" $((W / 4)) "$mid" 10 8-close-left
has cat-panel && fail "a finger moving left did not close the cat's page"
has brain-chat || fail "not back on Brain"
shot 8a-back-to-brain
finger $((W / 4)) "$mid" $((W * 3 / 4)) "$mid" 10
has cat-panel || fail "the cat's page did not open again"
adb -s "$S" shell input swipe 2 "$mid" $((W / 2)) "$mid" 250
sleep 2
has cat-panel && fail "the back gesture did not close the cat's page"
has brain-chat || fail "not back on Brain"
shot 8b-back-gesture

log "8. a finger moving left mid-thread: Work comes in from the right (its dot); right closes it, so does Back"
finger $((W * 3 / 4)) "$mid" $((W / 4)) "$mid" 10 9-pull-left
sleep 1; has tray-overlay || fail "Work did not open"
shot 10-work
finger $((W / 4)) "$mid" $((W * 3 / 4)) "$mid" 10 10b-close-right
has tray-overlay && fail "a finger moving right did not close Work"
shot 11-work-closed
finger $((W * 3 / 4)) "$mid" $((W / 4)) "$mid" 10
sleep 1; has tray-overlay || fail "Work did not open again"
adb -s "$S" shell input swipe $((W - 2)) "$mid" $((W / 2)) "$mid" 250
sleep 2; has tray-overlay && fail "the back gesture from the right edge did not close Work"
shot 11b-work-back-gesture

log "9. reading back: long drags up and down with sideways drift scroll the thread and open nothing"
before="$(crop_sum $((H / 5)) $((H * 3 / 5)))"
for drift in 90 -90 120 -60; do
  adb -s "$S" shell input swipe $((W / 2)) $((H * 30 / 100)) $((W / 2 + drift)) $((H * 70 / 100)) 450
  sleep 0.8
  nothing_opened "a drag down with drift $drift"
done
shot 12-read-back
after="$(crop_sum $((H / 5)) $((H * 3 / 5)))"
[[ "$before" != "$after" ]] || fail "the thread did not scroll"
for drift in -100 80; do
  adb -s "$S" shell input swipe $((W / 2)) $((H * 70 / 100)) $((W / 2 + drift)) $((H * 30 / 100)) 450
  sleep 0.8
  nothing_opened "a drag up with drift $drift"
done

log "10. a sideways drag on a code block scrolls the code and opens nothing"
for _ in $(seq 1 12); do
  read -r cl ct cr cb < <(bounds code-block) || true
  if [[ -n "${cb:-}" && $ct -gt $((H / 6)) && $cb -lt $((H * 4 / 5)) ]]; then break; fi
  cb=""
  adb -s "$S" shell input swipe $((W / 2)) $((H * 35 / 100)) $((W / 2)) $((H * 60 / 100)) 400
  sleep 0.8
done
[[ -n "${cb:-}" ]] || fail "no code block on the screen"
cy=$(((ct + cb) / 2 + 30))
# At rest a code block shows its start: a drag to the right has nothing to scroll there, and is still not Brain's.
finger $((cl + 120)) "$cy" $((cr - 120)) "$cy" 10 13a-code-drag-right-at-start
nothing_opened "a drag right on a code block at its start"
if read -r tl tt tr tb < <(text_bounds "cell 1.1"); then
  ty=$(((tt + tb) / 2))
  finger $((tl + 20)) "$ty" $((W - 120)) "$ty" 10 13b-table-drag-right-at-start
  nothing_opened "a drag right on a table at its start"
else
  log "no table cell on the screen for the table drag"
fi
code_before="$(crop_sum "$ct" "$cb")"
finger $((cr - 120)) "$cy" $((cl + 120)) "$cy" 10 13-code-drag
code_after="$(crop_sum "$ct" "$cb")"
nothing_opened "a drag left on the code block"
[[ "$code_before" != "$code_after" ]] || fail "the code block did not scroll"
finger $((cl + 120)) "$cy" $((cr - 120)) "$cy" 10
nothing_opened "a drag right on the code block (scrolled back)"
shot 14-code-scrolled-back

log "11. a drag from the left edge on Brain is the system's back, not Work"
adb -s "$S" shell input swipe 2 "$mid" $((W / 2)) "$mid" 250
sleep 2
has tray-overlay && fail "an edge drag opened Work"
shot 15-edge-is-system
adb -s "$S" shell am start -n "$pkg/com.daoleno.mewla.MainActivity" > /dev/null 2>&1 || true
log "PASS: side swipes open the cat's page (from the left) and Work (from the right) and go back the way they came; reading, code blocks and the system's edges keep theirs"

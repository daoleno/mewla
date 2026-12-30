#!/usr/bin/env bash
# After a held message's Select text (12-28: the hold itself lifts the message), a long press on a word in it selects
# that word, Copy puts exactly it on the clipboard, and a long press held
# and dragged to the message's end copies from that word to the end, as Chrome does (owner 11-29: Copy gave one word
# or letter, the line's first, and the highlight covered the whole line; NSH 0.7.2 on Android 15, fixed by
# longbridge/nsh #3595). The handles dragged over the whole message copy it whole, and the copy pasted into the composer
# sends as a message of the same text. The clipboard is read back by pasting it into the composer.
set -euo pipefail
id="copy$RANDOM"
dir="$(mktemp -d "${TMPDIR:-/tmp}/copy-word.XXXXXX")"
screencap="$(dirname "${BASH_SOURCE[0]}")/../lib/screencap.py"

# Bounds [l, t, r, b] of the last node with this resource id (and text, when given).
bounds() {
  adb exec-out uiautomator dump /dev/tty 2>/dev/null | python3 -I -c '
import re, sys
xml, rid, text = sys.stdin.read(), sys.argv[1], sys.argv[2]
found = [m for m in re.finditer(r"<node [^>]*>", xml) if f"resource-id=\"{rid}\"" in m.group(0) and text in m.group(0)]
print(*re.search(r"bounds=\"\[(\d+),(\d+)\]\[(\d+),(\d+)\]\"", found[-1].group(0)).groups())' "$1" "${2:-}"
}

# An empty composer (a reset keeps the draft a failed run left).
read -r l t r b < <(bounds composer)
adb shell input tap "$((r - (r - l) / 4))" "$(((t + b) / 2))"
sleep 1
adb shell input keycombination 113 29
adb shell input keyevent 67
adb shell input keyevent 4
sleep 1
# The middle line is the widest, so the text's centre is on "centreword", not on its line's first word.
"$PHONE" share-text "$id
left centreword right
end"
"$PHONE" tap '^send$'
"$PHONE" shows "$id"

# A finger down at (x, y), held HOLD seconds (1: a long press; 0.2: grabbing a handle), moved to (x2, y2), lifted.
finger() {
  local x=$1 y=$2 x2=$3 y2=$4 hold=$5
  adb shell input motionevent DOWN "$x" "$y"
  sleep "$hold"
  for i in 1 2 3 4 5 6 7 8; do adb shell input motionevent MOVE "$((x + (x2 - x) * i / 8))" "$((y + (y2 - y) * i / 8))"; done
  adb shell input motionevent UP "$x2" "$y2"
  sleep 1.2
}

# Select text at (x, y). A tap first ends a selection left from before (on blank thread space beside the bubble).
take_at() {
  adb shell input tap "$((sw / 20))" "$2"
  sleep 1
  finger "$1" "$2" "$1" "$2" 1
  "$PHONE" tap '^hold-select$'
  sleep 1
}

# Then a long press there, dragged to (x2, y2) when given.
select_at() {
  take_at "$1" "$2"
  finger "$1" "$2" "${3:-$1}" "${4:-$2}" 1
}

# The selection's highlight on the line centred at y (lh: a line's height): its left and right edges, read on the
# line box's top rows, above the glyphs, where only the highlight's grey is.
highlight() {
  python3 -I "$screencap" raw "$dir/hl.raw" || return 1
  python3 -I -c '
import struct, sys
data = open(sys.argv[1], "rb").read()
w, h = struct.unpack("<II", data[:8])
px = data[len(data) - w * h * 4:]
y = int(sys.argv[2]) - int(sys.argv[3]) // 2 + 4
xs = [x for x in range(w) if (lambda c: max(c) - min(c) < 6 and 160 < c[0] < 190)(px[(y * w + x) * 4:(y * w + x) * 4 + 3])]
print(min(xs), max(xs)) if xs else sys.exit("no highlight")
' "$dir/hl.raw" "$1" "$2"
}

# Taps word WHICH (0 Reply, 1 Copy, 2 Select all) of the selection's toolbar (not in a uiautomator dump: found by its
# colour; y: the selection's top row).
toolbar() {
  local y=$1 which=$2
  python3 -I "$screencap" raw "$dir/shot.raw" || return 1  # set -e is off inside $(…)
  local at
  at="$(python3 -I -c '
import struct, sys
data = open(sys.argv[1], "rb").read()
w, h = struct.unpack("<II", data[:8])
px = data[len(data) - w * h * 4:]  # RGBA after a header of 12 or 16 bytes
top = int(sys.argv[2])
def bar(y):  # where row y has the toolbar: its colour over 40 % of the width
    xs = [x for x in range(0, w, 4) if sum(abs(px[(y * w + x) * 4 + k] - v) for k, v in enumerate((227, 226, 233))) < 6]
    return xs if len(xs) > w // 4 * 0.4 else []
for y in range(max(0, top - h // 5), top, 2):
    xs = bar(y)
    if xs:
        end = next((row for row in range(y, top) if not bar(row)), top)
        # Its words, in the middle half of its height: columns with ink, a new word after a gap of 4 % of the width.
        rows, words, last = range(y + (end - y) // 4, end - (end - y) // 4), [], None
        for x in range(min(xs), max(xs) + 1):
            if any(px[(row * w + x) * 4] < 130 for row in rows):
                if last is None or x - last > w // 25: words.append([x, x])
                words[-1][1] = last = x
        which = int(sys.argv[3])
        if len(words) > which: print(sum(words[which]) // 2, (y + end) // 2)
        break
' "$dir/shot.raw" "$y" "$which")"
  [[ -n "$at" ]] || { echo "no selection toolbar above $y" >&2; return 1; }
  adb shell input tap $at
  sleep 1
}

# Copies from the toolbar over y, pastes into the composer and prints what the composer holds, then empties it (unless KEEP=1).
copy_paste() {
  toolbar "$1" 1 || return 1
  # Android's "copied" preview (the ClipboardOverlay window, about 6 s) sits over the composer's left and its quick
  # actions take a tap there: on the 320x640 phone of the release's emulator that is where the tap below lands (0.4.44
  # candidate), on a 1080-wide one it is clear. Wait until it is gone.
  for _ in $(seq 1 40); do
    adb shell dumpsys window windows | grep -q 'u0 ClipboardOverlay' || break
    sleep 0.5
  done
  read -r l t r b < <(bounds composer)
  adb shell input tap "$((r - (r - l) / 4))" "$(((t + b) / 2))"
  sleep 1
  adb shell input keyevent 279  # paste
  sleep 1.2
  adb exec-out uiautomator dump /dev/tty 2>/dev/null | python3 -I -c '
import html, re, sys
xml = sys.stdin.read()
node = re.search(r"<node [^>]*resource-id=\"composer\"[^>]*>(.*?)</node>", xml, re.S)
texts = re.findall(r"text=\"([^\"]*)\"", node.group(0)) if node else []
print(html.unescape(next((t for t in texts if t), "")).replace("&#10;", "\n"))'
  [[ -z "${KEEP:-}" ]] || return 0
  adb shell input keycombination 113 29  # select all
  adb shell input keyevent 67
  adb shell input keyevent 4  # the keyboard down (the paste opened it)
  sleep 1
}

# The keyboard down first (a tap would close it and move the thread under the finger), then the bubble's place
# once it stays put: the composer shrinks after the send and the thread scrolls with it.
if adb shell dumpsys input_method | grep -q 'mInputShown=true'; then adb shell input keyevent 4; fi
# The thread to its end, so the bubble is whole on screen (uiautomator clips a node's bounds to what shows).
read -r sw sh < <(adb shell wm size | grep -o '[0-9]*x[0-9]*' | tail -1 | tr x ' ')
adb shell input swipe "$((sw / 2))" "$((sh * 55 / 100))" "$((sw / 2))" "$((sh * 30 / 100))" 300
where="" last=""
for _ in $(seq 1 20); do
  where="$(bounds user-message-text "$id")"
  [[ "$where" == "$last" ]] && break
  last="$where"
  sleep 0.7
done
read -r l t r b <<< "$where"
cx=$(((l + r) / 2)) cy=$(((t + b) / 2)) lh=$(((b - t) / 3))
select_at "$cx" "$cy"
word="$(copy_paste "$cy")"
[[ "$word" == "centreword" ]] || { echo "a long press on centreword copied [$word]" >&2; exit 1; }
select_at "$cx" "$cy" "$((r - 4))" "$((b - 4))"
span="$(copy_paste "$cy")"
[[ "$span" == "centreword right"*"end" ]] || { echo "a long press on centreword dragged to the end copied [$span]" >&2; exit 1; }

# Select text takes the line held and nothing else (owner 12-30). Its end handle drawn away from it at once goes on into
# the next line, though held still a second first (NSH 0.12 keeps "all" selected until an end moves); drawn back in and
# then up, it goes to the line before; and Select all takes the message.
line="left centreword right"
take_at "$cx" "$cy"
one="$(copy_paste "$cy")"
[[ "$one" == "$line" ]] || { echo "Select text on the middle line copied [$one]" >&2; exit 1; }
take_at "$cx" "$cy"
read -r hl hr < <(highlight "$cy" "$lh")
finger "$((hr + lh * 4 / 10))" "$((cy + lh * 9 / 10))" "$((r + lh * 4 / 10))" "$((b - lh / 2 + lh * 9 / 10))" 1
out="$(copy_paste "$cy")"
[[ "$out" == "$line"$'\n'"end" ]] || { echo "the end handle drawn out of the line at once copied [$out]" >&2; exit 1; }
take_at "$cx" "$cy"
read -r hl hr < <(highlight "$cy" "$lh")
finger "$((hl - lh * 4 / 10))" "$((cy + lh * 9 / 10))" "$cx" "$((cy + lh * 9 / 10))" 0.2
read -r hl hr < <(highlight "$cy" "$lh")
finger "$((hl - lh * 4 / 10))" "$((cy + lh * 9 / 10))" "$((l + 2 - lh * 4 / 10))" "$((t + lh / 2 + lh * 9 / 10))" 0.2
up="$(copy_paste "$t")"
[[ "$up" == "$id"$'\n'"$line" ]] || { echo "the start handle drawn in and then up copied [$up]" >&2; exit 1; }
take_at "$cx" "$cy"
toolbar "$cy" 2
sleep 1
every="$(copy_paste "$t")"
[[ "$every" == "$id"$'\n'"$line"$'\n'"end" ]] || { echo "Select all copied [$every]" >&2; exit 1; }

# The handles: a long press on centreword, lifted; then its start handle (hanging below the word's left edge) dragged
# to the message's first line and its end handle to past "end". Copy gives the whole message.
select_at "$cx" "$cy"
read -r hl hr < <(highlight "$cy" "$lh")
finger "$((hl - lh * 4 / 10))" "$((cy + lh * 9 / 10))" "$((l + 2 - lh * 4 / 10))" "$((t + lh / 2 + lh * 9 / 10))" 0.2
finger "$((hr + lh * 4 / 10))" "$((cy + lh * 9 / 10))" "$((r + lh * 4 / 10))" "$((b - lh / 2 + lh * 9 / 10))" 0.2
whole="$(KEEP=1 copy_paste "$t")"
want="$id
left centreword right
end"
[[ "$whole" == "$want" ]] || { echo "the handles dragged over the whole message copied [$whole]" >&2; exit 1; }

# The next step: the pasted copy sent as a message of its own, which shows as that text.
"$PHONE" tap '^send$'
sleep 2
[[ "$(adb exec-out uiautomator dump /dev/tty 2>/dev/null | python3 -I -c '
import html, re, sys
print(sum(html.unescape(t) == sys.argv[1] for t in re.findall(r"text=\"([^\"]*)\" resource-id=\"user-message-text\"", sys.stdin.read())))' "$want")" == 2 ]] \
  || { echo "the pasted copy did not arrive as a second message of the same text" >&2; exit 1; }

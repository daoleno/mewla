#!/usr/bin/env bash
# A message held in Brain's chat: Reply takes it as the composer's quote and the sent message carries it, an emoji stands
# on it and is taken back, and the back gesture closes the menu with nothing done (12-28).
set -euo pipefail
id="held$RANDOM"
bounds() {
  adb exec-out uiautomator dump /dev/tty 2>/dev/null | python3 -I -c '
import re, sys
found = [m.group(0) for m in re.finditer(r"<node [^>]*>", sys.stdin.read()) if "resource-id=\"user-message-text\"" in m.group(0) and f"text=\"{sys.argv[1]}\"" in m.group(0)]
print(*re.search(r"bounds=\"\[(\d+),(\d+)\]\[(\d+),(\d+)\]\"", found[-1]).groups())' "$1"
}
gone() { for _ in $(seq 1 10); do "$PHONE" shows "$1" 1 > /dev/null 2>&1 || return 0; sleep 0.3; done; echo "$1 is still there" >&2; return 1; }
hold() {
  local l t r b
  read -r l t r b < <(bounds "$id")
  adb shell "input motionevent DOWN $(((l + r) / 2)) $(((t + b) / 2)); sleep 0.7; input motionevent UP $(((l + r) / 2)) $(((t + b) / 2))"
  "$PHONE" shows '"Select text"'
}
"$PHONE" type "$id"
"$PHONE" tap '^send$'
"$PHONE" shows "$id"
if adb shell dumpsys input_method | grep -q 'mInputShown=true'; then adb shell input keyevent 4; fi
sleep 1.5

hold
adb shell input keyevent 4
gone '"Select text"'
"$PHONE" shows "$id"

hold
"$PHONE" tap '^hold-emoji-1$'
"$PHONE" shows '"Your emoji '
sleep 1
hold
"$PHONE" tap '^hold-emoji-1$'
gone '"Your emoji '

hold
"$PHONE" tap '^hold-reply$'
"$PHONE" shows '"Remove the quote"'
adb shell input text "answer$id"
"$PHONE" tap '^send$'
"$PHONE" shows "In reply to You: $id"
gone '"Remove the quote"'

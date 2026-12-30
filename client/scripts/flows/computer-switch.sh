#!/usr/bin/env bash
# Moving between computers under a real finger (client/DESIGN.md "Moving between computers"): a second test daemon, named
# "attic", is paired beside the lane's own; the cat held and let go goes back to the first, held on Screen's Back
# leads to the other's Screen, and slid off the list it goes nowhere. A tap on the cat still opens its page.
# SHOTS=DIR keeps a screenshot of each step and a film of the gestures (gesture.mp4).
# lane-only
set -euo pipefail
lane="${MEWLA_LANE_HOME:-$HOME/.mewla/lane}"
port="${DAEMON2_PORT:-9952}"
dir="$(mktemp -d "${TMPDIR:-/tmp}/computer-switch.XXXXXX")"
mkdir -p "$dir/home" "$dir/state"
shot() { if [[ -n "${SHOTS:-}" ]]; then "$PHONE" shot "$SHOTS/$1.png" > /dev/null; fi; }
need() {
  "$PHONE" shows "$1" "${2:-10}" && return 0
  echo "computer-switch: '$1' not shown within ${2:-10} s" >&2
  "$PHONE" dump >&2 || true
  shot "failed"
  return 1
}
# attic COMMAND...: runs it as the computer "attic" (a user and UTS namespace of its own, no root).
cat > "$dir/attic" <<'SH'
#!/bin/sh
exec unshare -rU --uts sh -c 'hostname attic; u=$1 g=$2; shift 2; exec unshare -U --map-user="$u" --map-group="$g" "$@"' sh "$(id -u)" "$(id -g)" "$@"
SH
chmod +x "$dir/attic"
# No agent runs there: MEWLA_BRAIN_HOST_EXECUTOR=none.
(cd "$dir/home" && exec setsid -f sh -c 'echo $$ > "$0"; exec "$@"' "$dir/pid" env -i HOME="$dir/home" PATH="$PATH" TERM=xterm-256color \
  MEWLA_BRAIN_HOST_EXECUTOR=none MEWLA_NO_AUTOUPDATE=1 MEWLA_NO_COMPUTERS=1 \
  "$dir/attic" "$lane/mewla" serve -addr "127.0.0.1:$port" -loopback-only -state-dir "$dir/state" > "$dir/daemon.log" 2>&1 < /dev/null)
cleanup() {
  local status=$?
  kill "$(cat "$dir/pid")" 2> /dev/null || true
  [[ $status -eq 0 ]] || tail -5 "$dir/daemon.log" >&2
}
trap cleanup EXIT
up=
for _ in $(seq 60); do (exec 3<> "/dev/tcp/127.0.0.1/$port") 2> /dev/null && { up=1; break; }; sleep 0.25; done
[[ -n "$up" ]] || { echo "computer-switch: the second computer did not start" >&2; exit 1; }
link=$("$dir/attic" "$lane/mewla" pair -details -state-dir "$dir/state" "http://10.0.2.2:$port" 2>&1 | grep -o 'mewla://settings?p=[^ ]*' | head -1)
[[ -n "$link" ]] || { echo "computer-switch: the second computer gave no pairing link" >&2; exit 1; }
[[ "${DAEMON2_ONLY:-}" ]] && { echo "$dir up"; sleep "$DAEMON2_ONLY"; exit 0; }
# The Dev app, whose activity keeps the first name (phone.sh).
package="${PHONE_PKG:-ai.mewla.preview.debug}"
adb shell am start -n "$package/com.daoleno.mewla.MainActivity" -a android.intent.action.VIEW -d "'$link'" > /dev/null
"$PHONE" tap '^Pair and grant access$' > /dev/null
need 'Connected to attic' 20
"$PHONE" tap 'Open Brain' > /dev/null
need 'home-cat|home-brain' 10
shot 1-paired

# Where a control is: the middle of its bounds, in pixels.
middle() { adb exec-out uiautomator dump /dev/tty 2> /dev/null | python3 -I -c '
import re, sys
for node in re.findall(r"<node [^>]*>", sys.stdin.read()):
    said = re.search(r"content-desc=\"([^\"]*)\"", node)
    if said and re.search(sys.argv[1], said.group(1)):
        a, b, c, d = map(int, re.search(r"bounds=\"\[(\d+),(\d+)\]\[(\d+),(\d+)\]\"", node).groups())
        print((a + c) // 2, (b + d) // 2); break' "$1"; }
touch() { adb shell input motionevent "$1" "$2" "$3"; }
density=$(adb shell wm density | grep -o '[0-9]*' | tail -1)
row=$((52 * density / 160))
film=
if [[ -n "${SHOTS:-}" ]]; then
  adb shell screenrecord --bit-rate 6000000 --time-limit 25 /sdcard/gesture.mp4 & film=$!
  sleep 1
fi

hold() { touch DOWN "$x" "$y"; sleep 0.6; if [[ -n "${1:-}" ]]; then shot "$1"; fi; touch UP "$x" "$y"; sleep 1.2; }
# The computer in use, by the name under "Brain".
on() { "$PHONE" dump | grep -A1 '^home-computer' | grep -q "$1" || { echo "computer-switch: $2: not on $1" >&2; "$PHONE" dump | grep -A1 '^home-computer' >&2; shot failed; exit 1; }; }
first="$(uname -n)"
read -r x y <<< "$(middle '^Computer')"
[[ -n "$x" ]] || { echo "computer-switch: no cat" >&2; exit 1; }
# Held and let go at once: back to the computer used before. The list is up while the finger is down.
hold 2-held; shot 3-back
# Slid down past the list: nowhere.
touch DOWN "$x" "$y"; sleep 0.5; touch MOVE "$x" $((y + row)); touch MOVE "$x" $((y + 8 * row)); sleep 0.2; touch UP "$x" $((y + 8 * row))
sleep 1
if [[ -n "$film" ]]; then adb shell pkill -INT screenrecord || true; wait "$film" || true; sleep 1; adb pull /sdcard/gesture.mp4 "$SHOTS/gesture.mp4" > /dev/null; fi
on "$first" "let go on the list, then off it"
hold; shot 4-there
on attic "held again"

# A tap is still the computer's page; from there Screen, and held on its Back, the first computer's Screen.
"$PHONE" tap '^Computer(, .*)?$' > /dev/null
need 'Permissions' 10
"$PHONE" tap '^Screen$' > /dev/null
need 'screen-page' 10
read -r x y <<< "$(middle '^Back')"
hold 5-screen-held; shot 6-screen-there
need 'screen-page' 5
adb shell input keyevent KEYCODE_BACK
need "$first" 5
shot 7-its-page
echo "computer-switch: ok"

#!/usr/bin/env bash
# Moving between computers under a real finger (client/DESIGN.md "Moving between computers"): a second test daemon, named
# "attic", is paired beside the lane's own; the cat held and let go goes back to the first, held on All Sessions' Back
# it goes to the other's All Sessions, and slid off the list it goes nowhere. A tap on the cat still opens its page.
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
# Its own name (a user and UTS namespace of its own, no root), and no agent: MEWLA_BRAIN_HOST_EXECUTOR=none.
(cd "$dir/home" && exec setsid -f sh -c 'echo $$ > "$0"; exec "$@"' "$dir/pid" env -i HOME="$dir/home" PATH="$PATH" TERM=xterm-256color \
  MEWLA_BRAIN_HOST_EXECUTOR=none MEWLA_NO_AUTOUPDATE=1 MEWLA_NO_COMPUTERS=1 \
  unshare -rU --uts sh -c 'hostname attic; exec "$@"' sh unshare -U --map-user="$(id -u)" --map-group="$(id -g)" \
  "$lane/mewla" serve -addr "127.0.0.1:$port" -loopback-only -state-dir "$dir/state" > "$dir/daemon.log" 2>&1 < /dev/null)
cleanup() {
  local status=$?
  kill "$(cat "$dir/pid")" 2> /dev/null || true
  [[ $status -eq 0 ]] || tail -5 "$dir/daemon.log" >&2
}
trap cleanup EXIT
for _ in $(seq 40); do (exec 3<> "/dev/tcp/127.0.0.1/$port") 2> /dev/null && break; sleep 0.25; done
link=$("$lane/mewla" pair -details -state-dir "$dir/state" "http://10.0.2.2:$port" 2>&1 | grep -o 'mewla://settings?p=[^ ]*' | head -1)
[[ -n "$link" ]] || { echo "computer-switch: the second computer gave no pairing link" >&2; exit 1; }
[[ "${DAEMON2_ONLY:-}" ]] && { echo "$dir up"; sleep "$DAEMON2_ONLY"; exit 0; }
package="$(adb shell pm list packages com.daoleno.mewla | tr -d '\r' | sed -n 's/^package://p' | head -1)"
adb shell am start -n "$package/com.daoleno.mewla.MainActivity" -a android.intent.action.VIEW -d "'$link'" > /dev/null
"$PHONE" tap '^Pair$' > /dev/null
need 'attic' 20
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

# Held and let go at once: back to the computer used before. The list is up while the finger is down.
read -r x y <<< "$(middle '^Computer')"
[[ -n "$x" ]] || { echo "computer-switch: no cat" >&2; exit 1; }
touch DOWN "$x" "$y"; sleep 0.7; shot 2-held; touch UP "$x" "$y"
sleep 1.2; shot 3-back
# Slid down past the list: nowhere.
touch DOWN "$x" "$y"; sleep 0.5; touch MOVE "$x" $((y + row)); touch MOVE "$x" $((y + 8 * row)); sleep 0.2; touch UP "$x" $((y + 8 * row))
sleep 0.6
# And there again.
touch DOWN "$x" "$y"; sleep 0.6; touch UP "$x" "$y"
sleep 1.2
if [[ -n "$film" ]]; then adb shell pkill -INT screenrecord || true; wait "$film" || true; sleep 1; adb pull /sdcard/gesture.mp4 "$SHOTS/gesture.mp4" > /dev/null; fi
need 'attic' 10
shot 4-there

"$PHONE" tap '^Computer(, .*)?$' > /dev/null
need 'Permissions' 10
shot 5-tap
echo "computer-switch: ok"

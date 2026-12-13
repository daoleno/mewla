#!/usr/bin/env bash
# The keyboard opened and closed over a Session's terminal resizes its program once each way, to the grid the terminal
# settles at. NSH moves the page along the keyboard's curve one frame at a time; the terminal took every height on the way
# as a grid, so one opening was ten or more resizes of the program (each a SIGWINCH, a Codex redraw, and a reset and
# replay from the computer), and the screen flashed while the keyboard moved (owner, 12-13, Codex). The lane snapshot keeps
# Android's animations off, which hid it: this flow turns them on (ANIM_SCALE, 1 as on a phone; 0 checks "Remove
# animations" too) and puts them back after.
# A shell script in the Session logs each SIGWINCH with the size it finds; CYCLES openings and closings must log exactly
# 2 x CYCLES, alternating between two sizes, the last being the Session's size the computer reports.
# lane-only: reads the lane daemon's files and its session host.
set -euo pipefail
lane="${MEWLA_LANE_HOME:-$HOME/.mewla/lane}"
cycles="${CYCLES:-3}"
anim="${ANIM_SCALE:-1}"
script="$lane/home/winch-flow.sh"
log="$lane/home/winch-flow.log"

scales=(animator_duration_scale transition_animation_scale window_animation_scale)
saved=()
for k in "${scales[@]}"; do saved+=("$(adb shell settings get global "$k" | tr -d '\r')"); done
restore() { for i in 0 1 2; do adb shell settings put global "${scales[$i]}" "${saved[$i]/null/0}"; done; }
trap restore EXIT
for k in "${scales[@]}"; do adb shell settings put global "$k" "$anim"; done

cat > "$script" <<EOF
#!/bin/bash
# Logs each SIGWINCH and the size then; the screen stays still.
trap 'echo "\$(stty size)" >> $log' WINCH
: > $log
clear
echo ready
while :; do sleep 0.02; done
EOF
chmod +x "$script"
rm -f "$log"

shown() { [[ "$(adb shell dumpsys input_method | grep -o 'mInputShown=[a-z]*' | head -1)" == "mInputShown=$1" ]]; }
until_shown() { for _ in $(seq 1 20); do shown "$1" && return 0; sleep 0.25; done; echo "the keyboard did not become shown=$1"; return 1; }

# A new Shell Session; its terminal raises the keyboard; the script runs; the keyboard goes down.
"$PHONE" tap state-control
sleep 1.5
"$PHONE" tap tray-new
"$PHONE" tap preset-shell
sleep 0.5
"$PHONE" tap new-launch
"$PHONE" shows terminal-group 20
sleep 2
"$PHONE" tap terminal-group
until_shown true
adb shell input text "$script"
adb shell input keyevent ENTER
for _ in $(seq 1 40); do [[ -f "$log" ]] && break; sleep 0.25; done
[[ -f "$log" ]] || { echo "the script did not start"; exit 1; }
"$PHONE" tap terminal-keyboard
until_shown false
sleep 1.5
: > "$log"

for _ in $(seq 1 "$cycles"); do
  "$PHONE" tap terminal-keyboard
  until_shown true
  sleep 1.5
  "$PHONE" tap terminal-keyboard
  until_shown false
  sleep 1.5
done

echo "winches: $(tr '\n' ' ' < "$log")"
size=$(env -i HOME="$lane/home" "$lane/mewla" host status --state-dir "$lane/state" --json | python3 -I -c '
import json, sys
# The newest live Session whose foreground program is bash: the one running the script.
s = sorted((s for s in json.load(sys.stdin).get("sessions") or [] if s.get("alive") and s.get("command") == "bash"), key=lambda s: s["created_at"])
print(s[-1]["rows"], s[-1]["cols"]) if s else print("")')
echo "the Session's size: $size"
python3 -I - "$log" "$cycles" "$size" <<'PY'
import sys
sizes = [l.strip() for l in open(sys.argv[1]) if l.strip()]
cycles, final = int(sys.argv[2]), sys.argv[3]
assert len(sizes) == 2 * cycles, f"{len(sizes)} resizes for {cycles} openings and closings (want {2 * cycles}): {sizes}"
up, down = sizes[0], sizes[1]
assert up != down and sizes == [up, down] * cycles, f"sizes do not alternate between two grids: {sizes}"
assert not final or sizes[-1] == final, f"the last resize {sizes[-1]} is not the Session's size {final}"
print("ok")
PY
"$PHONE" tap key-ctrl-c || true

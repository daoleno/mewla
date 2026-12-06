#!/usr/bin/env bash
# The craft tour on the lane phone (craft plan 12-06): the fixture computer (ui/fixture/FixtureApp.tsx, the soft-final
# mock's scenario) in the Dev app's phone layout, one PNG per stop, light and dark. Each craft wave re-shoots it for
# its before/after sheet; `web 390` is not the phone layout.
#
#   client/scripts/craft-phone.sh OUT [STOP...]     stops: home jump tray tray-frames computer screen settings calendar dark gfx compose send-frames
#                                                   session work-missing
#
# `gfx` scrolls Brain's thread up and down 6 times each and prints dumpsys gfxinfo's janky share and p50/p95/p99 (the
# plan's S22 baseline: janky 5.2 %, p99 73 ms). The lane phone draws with SwiftShader: compare runs, not absolutes.
# `compose` types into Brain's composer (the keyboard comes up); `send-frames` then records the send (SEND_X/SEND_Y: the
# send button above the keyboard) as 60 fps frames, for the scroll to the new message (craft V05). `session` opens the
# mock's Session (its header); `work-missing` a link to a Work the computer does not have (craft V10).
#
# It brings the lane phone up (phone.sh up) and down again, serves the fixture on 8897 (never 8790, the owner's), and sets
# the emulator's animation scales to 1 for the run (the snapshot keeps them at 0, which makes every move a cut), back to
# 0 at the end. Taps are coordinates on the 1080x2400 lane phone: NSH draws no uiautomator nodes.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
client="$(cd "$here/.." && pwd)"
out="${1:?usage: craft-phone.sh OUT [STOP...]}"; shift
mkdir -p "$out"; out="$(cd "$out" && pwd)"
stops=("$@"); ((${#stops[@]})) || stops=(home jump tray tray-frames computer screen settings calendar dark)
S="${SERIAL:-emulator-5584}"
port="${CRAFT_PORT:-8897}"
nsh="${NSH_HOME:-$HOME/.nsh}/bin/nsh"
log() { echo "[$(date +%T)] craft-phone: $*" >&2; }

"$here/phone.sh" up
dev_pid=""
cleanup() {
  adb -s "$S" shell 'cmd uimode night no; settings put global animator_duration_scale 0; settings put global transition_animation_scale 0; settings put global window_animation_scale 0' >/dev/null 2>&1 || true
  [[ -n "$dev_pid" ]] && kill "$dev_pid" 2>/dev/null || true
  "$here/phone.sh" down >/dev/null 2>&1 || true
}
trap cleanup EXIT
adb -s "$S" shell 'settings put global animator_duration_scale 1; settings put global transition_animation_scale 1; settings put global window_animation_scale 1'
(cd "$client/ui" && exec "$nsh" dev --release --server-only --port "$port" fixture/FixtureApp.tsx) > "$out/dev.log" 2>&1 &
dev_pid=$!
for _ in $(seq 1 60); do grep -q "dev server" "$out/dev.log" && break; sleep 1; done

tap() { adb -s "$S" shell input tap "$1" "$2"; sleep "${3:-1.5}"; }
back() { adb -s "$S" shell input keyevent 4; sleep 1.2; }
shot() { adb -s "$S" exec-out screencap -p > "$out/$1.png"; log "$1.png"; }
# A recording of one action, cut into 60 fps frames: `frames NAME CMD...`.
frames() {
  local n="$1"; shift
  adb -s "$S" shell screenrecord --time-limit 3 --size 540x1200 "/sdcard/$n.mp4" & local rp=$!
  sleep 0.8; "$@"; wait "$rp" || true
  adb -s "$S" pull -q "/sdcard/$n.mp4" "$out/$n.mp4"; adb -s "$S" shell rm "/sdcard/$n.mp4"
  mkdir -p "$out/$n"; ffmpeg -loglevel error -y -i "$out/$n.mp4" -vf fps=60 "$out/$n/f%04d.png"
}
link() { adb -s "$S" shell am start -a android.intent.action.VIEW -d "$1" com.daoleno.mewla.preview.debug >/dev/null; sleep 3; }
to_end() { adb -s "$S" shell input swipe 540 1500 540 400 200; sleep 0.6; adb -s "$S" shell input swipe 540 1500 540 400 200; sleep 1.5; }

adb -s "$S" shell am start -a android.intent.action.VIEW -d "mewla-dev://start?server=ws://10.0.2.2:$port/ws" com.daoleno.mewla.preview.debug >/dev/null
sleep 6
tap 894 1344 9   # "Load Mewla Dev from 10.0.2.2:8897?" › Load
for stop in "${stops[@]}"; do
  case "$stop" in
    home) to_end; shot home ;;
    jump) to_end; adb -s "$S" shell input swipe 540 1200 540 1500 400; sleep 2; shot jump; to_end ;;
    tray) tap 790 150 2; shot tray; back ;;
    tray-frames) frames tray-open adb -s "$S" shell input tap 790 150; sleep 1; frames tray-close adb -s "$S" shell input keyevent 4 ;;
    computer) tap 88 150 3; shot computer; back ;;
    screen) tap 88 150 3; tap 270 1544 7; shot screen; back; back ;;
    settings) tap 88 150 3; tap 270 2192 3; shot settings; back; back ;;
    calendar) tap 88 150 3; tap 270 1396 3; shot calendar; back; back ;;
    compose) to_end; tap 400 2230 2; adb -s "$S" shell input text "When%sdoes%sit%sship"; sleep 1; shot compose ;;
    send-frames) frames send adb -s "$S" shell input tap "${SEND_X:-990}" "${SEND_Y:-1400}"; sleep 2; shot sent; back ;;
    gfx)
      pkg=com.daoleno.mewla.preview.debug
      adb -s "$S" shell dumpsys gfxinfo "$pkg" reset >/dev/null
      for _ in 1 2 3 4 5 6; do adb -s "$S" shell input swipe 540 700 540 1700 250; sleep 0.5; done
      for _ in 1 2 3 4 5 6; do adb -s "$S" shell input swipe 540 1700 540 700 250; sleep 0.5; done
      adb -s "$S" shell dumpsys gfxinfo "$pkg" > "$out/gfxinfo.txt"
      grep -E "Total frames rendered|Janky frames:|50th percentile|95th percentile|99th percentile" "$out/gfxinfo.txt" | head -5 | tee "$out/gfx-summary.txt" >&2 ;;
    session) link "mewla://sessions/pricing"; shot session; back ;;
    work-missing) link "mewla://brain/work/nope-404"; shot work-missing; back ;;
    dark) adb -s "$S" shell cmd uimode night yes >/dev/null; sleep 4; to_end; shot home-dark; tap 790 150 2; shot tray-dark; back; adb -s "$S" shell cmd uimode night no >/dev/null; sleep 2 ;;
    *) log "unknown stop $stop" ;;
  esac
done
log "done: $out"

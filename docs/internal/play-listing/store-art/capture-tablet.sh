#!/usr/bin/env bash
# Retakes captures/tablet7 and captures/tablet10 from the Android app on the lane phone (client/scripts/phone.sh), run as a tablet:
# the panel's 1080x2400 is made a 1920x1080 landscape screen with `wm size 1080x1920` and landscape rotation (the picture is 1:1, no
# scaling), at density 320 (960x540 dp: a 7" held wide) or 240 (1280x720 dp: a 10"). Both are over the wide layout's gate
# (client/core/web/places.ts isWide), so the tray stands beside the page. The app runs the fixture computer (client/ui/fixture), as
# capture.sh does, in dark mode with the demo-mode status bar and the evening time zone. Taps are coordinates of each density's
# layout; look at each picture before trusting them. The sets keep what the wide layout shows: no lock screen. (The 10" set once
# left out the providers frame for the detail's clipped title and showed grey bands beside Brain; both are fixed in the app, 12-08.)
#   capture-tablet.sh 7 | 10     (takes the lane lock for a few minutes, then phone.sh down)
# The captures in the repo were driven by hand, one picture at a time (7" and 10"); this file is that journey written down and has not been run end to end.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../../.." && pwd)"
phone="$repo/client/scripts/phone.sh"
lane="${MEWLA_LANE_HOME:-$HOME/.mewla/lane}"
pkg=ai.mewla.preview.debug
set_="${1:?usage: capture-tablet.sh 7|10}"
cap="$here/captures/tablet$set_"
mkdir -p "$cap"
A() { adb -s emulator-5584 shell "$@"; }
demo() { A am broadcast -a com.android.systemui.demo -e command "$@" > /dev/null; }
clock() { demo clock -e hhmm "$(A date +%H%M | tr -d '\r')"; }
snap() { clock; sleep 0.5; adb -s emulator-5584 exec-out screencap -p > "$cap/$1.png"; echo "captures/tablet$set_/$1.png"; }
tap() { A input tap "$1" "$2"; sleep "${3:-2}"; }
landscape() { A wm user-rotation lock 1; sleep 3; }   # an app start turns it back to upright
serve() { # ENTRY: the dev server the Dev app loads
  kill "$(cat "$lane/dev.pid")" 2>/dev/null || true; sleep 1
  (exec setsid -f sh -c 'exec 9>&-; echo $$ > "$0"; exec "$@"' "$lane/dev.pid" "$HOME/.nsh/bin/nsh" dev --release --server-only --port 8899 "$1" \
    > "$lane/dev.log" 2>&1 < /dev/null)
  timeout 90 bash -c 'until (exec 3<>/dev/tcp/127.0.0.1/8899) 2>/dev/null; do sleep 1; done'
}
launch() { A am force-stop $pkg; A monkey -p $pkg -c android.intent.category.LAUNCHER 1 > /dev/null 2>&1; sleep 16; landscape; }
restore() { A wm size reset; A wm density reset; A wm set-ignore-orientation-request false; A wm user-rotation free; demo exit; "$phone" down; }
trap restore EXIT
"$phone" up
adb -s emulator-5584 install -r -g "$repo/client/android/app/build/outputs/apk/preview/debug/app-preview-debug.apk" > /dev/null
A cmd alarm set-timezone Pacific/Auckland
A cmd uimode night yes
A settings put global sysui_demo_allowed 1
demo enter; demo battery -e level 100 -e plugged false; demo network -e wifi show -e level 4 -e fully true
demo network -e mobile hide; demo notifications -e visible false
A wm size 1080x1920; A wm set-ignore-orientation-request true
A wm density "$([[ $set_ == 7 ]] && echo 320 || echo 240)"
if [[ $set_ == 7 ]]; then tray=(300 690) menu=(1843 100) find=(1445 218) list=(1748 220) closefind=(1835 220) cat=(65 115) cal=(1300 810) card=(1700 386)
else tray=(300 505) menu=(1773 75) find=(1480 163) list=(1701 165) closefind=(1767 165) cat=(50 85) cal=(1200 803) card=(1700 471); fi

serve "$repo/client/ui/fixture/FixtureApp.tsx"
A am start -a android.intent.action.VIEW -d "'mewla-dev://start?server=ws://10.0.2.2:8899/ws'" $pkg > /dev/null
sleep 4; "$phone" tap '^Load$'; sleep 25
launch
snap tray                                                                  # the Approve card under "3 need you", the tray beside it
for _ in 1 2 3 4 5 6 7 8; do A input swipe 1300 300 1300 900 150; sleep 0.3; done   # the thread's start
[[ $set_ == 7 ]] && A input swipe 1300 800 1300 500 400                    # (7": a screen further down, so the request is whole)
[[ $set_ == 7 ]] && A input swipe 1300 500 1300 640 500
sleep 2; snap plan
tap "${menu[0]}" "${menu[1]}"; tap "${find[0]}" "${find[1]}"; A input text deploy; sleep 2; A input keyevent KEYCODE_BACK; sleep 1.5
tap "${list[0]}" "${list[1]}" 2.5; snap find-list                           # Find, hits by day
tap "${closefind[0]}" "${closefind[1]}" 1.5
tap "${cat[0]}" "${cat[1]}" 3
[[ $set_ == 7 ]] && A input swipe 1300 800 1300 560 500                    # (7": Calendar and Screen come into view)
snap computers
tap "${cal[0]}" "${cal[1]}" 7; snap calendar                               # (10": let "Connecting…" finish before the picture)
launch                                                                     # back to Brain
tap "${card[0]}" "${card[1]}" 4; snap session                              # the Approve card's Session (header tap on the card)
if [[ $set_ == 7 ]]; then
  serve "$repo/client/ui/fixture/ProvidersApp.tsx"; launch
  A am start -a android.intent.action.VIEW -d "'mewla://settings/model-providers'" $pkg > /dev/null; sleep 4; snap providers
fi

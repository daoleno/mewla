#!/usr/bin/env bash
# Retakes captures/ from the Android app on the lane phone (client/scripts/phone.sh: AVD mewla-lane, a Pixel 6 at 1080x2400).
# The app runs the fixture computer (client/ui/fixture: the "workbench" sample content) served to the Dev app by nsh dev,
# in dark mode, with Android's demo-mode status bar (clock at the device's time, full Wi-Fi and battery, no icons) and the
# phone's time zone set so it is evening. The lock screen comes from the real app on the lane's test daemon: one Work
# asks the pricing question, the phone is locked, and the closed notification is taken. Taps are coordinates on that
# screen (uiautomator reads a stale tree in the Dev app); look at each picture before using it.
# After it: the carrier label on the lock screen ("T-Mobile", the emulator's SIM) was blended out of captures/lock.png.
#   capture.sh            (takes the lane lock for a few minutes, then phone.sh down)
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../../.." && pwd)"
phone="$repo/client/scripts/phone.sh"
lane="${MEWLA_LANE_HOME:-$HOME/.mewla/lane}"
pkg=ai.mewla.preview.debug
cap="$here/captures"
A() { adb -s emulator-5584 shell "$@"; }
demo() { A am broadcast -a com.android.systemui.demo -e command "$@" > /dev/null; }
clock() { demo clock -e hhmm "$(A date +%H%M | tr -d '\r')"; }
snap() { clock; sleep 0.5; adb -s emulator-5584 exec-out screencap -p > "$cap/$1.png"; echo "captures/$1.png"; }
tap() { A input tap "$1" "$2"; sleep "${3:-2}"; }
launch() { A am force-stop $pkg; A monkey -p $pkg -c android.intent.category.LAUNCHER 1 > /dev/null 2>&1; sleep "${1:-14}"; }
serve() { # ENTRY: the dev server the Dev app loads (phone.sh's own, on its port)
  kill "$(cat "$lane/dev.pid")" 2>/dev/null || true; sleep 1
  (exec setsid -f sh -c 'exec 9>&-; echo $$ > "$0"; exec "$@"' "$lane/dev.pid" "$HOME/.nsh/bin/nsh" dev --release --server-only --port 8899 "$1" \
    > "$lane/dev.log" 2>&1 < /dev/null)
  timeout 90 bash -c 'until (exec 3<>/dev/tcp/127.0.0.1/8899) 2>/dev/null; do sleep 1; done'
}
trap '"$phone" down' EXIT
"$phone" up
adb -s emulator-5584 install -r -g "$repo/client/android/app/build/outputs/apk/preview/debug/app-preview-debug.apk" > /dev/null
A cmd alarm set-timezone Pacific/Auckland     # evening while the host has afternoon (CST + 5 h)
A cmd uimode night yes
A settings put global sysui_demo_allowed 1
demo enter; demo battery -e level 100 -e plugged false; demo network -e wifi show -e level 4 -e fully true
demo network -e mobile hide; demo notifications -e visible false

serve "$repo/client/ui/fixture/FixtureApp.tsx"
A am start -a android.intent.action.VIEW -d "'mewla-dev://start?server=ws://10.0.2.2:8899/ws'" $pkg > /dev/null
sleep 4; "$phone" tap '^Load$'; sleep 20
launch
for _ in 1 2 3 4 5 6 7 8; do A input swipe 540 900 540 2000 150; sleep 0.3; done   # the thread's start
A input swipe 540 1600 540 1100 400; sleep 2                                         # the header comes back
snap plan
tap 795 150; snap tray; A input keyevent KEYCODE_BACK; sleep 1.5                     # the "3 need you" tray
tap 990 150 1.5; tap 200 1803; A input text deploy; sleep 2; A input keyevent KEYCODE_BACK; sleep 1.5
tap 990 2283; snap find-list                                                          # Find, hits by day
launch 6; tap 84 150 2.5; snap computers                                              # the cat: the computer page
tap 300 1395 2.5; snap calendar; A input keyevent KEYCODE_BACK; sleep 1.2; A input keyevent KEYCODE_BACK; sleep 1.5
tap 870 1353 3.5; snap session                                                       # the Approve card's Session
serve "$repo/client/ui/fixture/ProvidersApp.tsx"; launch
A am start -a android.intent.action.VIEW -d "'mewla://settings/model-providers'" $pkg > /dev/null; sleep 3; snap providers

# The lock screen: the real app, paired to the lane's test daemon, asked one question.
serve "$repo/client/ui"; launch 15
"$phone" pair; sleep 4; tap 540 2088 6; tap 540 2088 4
id=$("$lane/mewla" brain work create -state-dir "$lane/state" -new-thing "Pricing page rework" -title "Pricing page rework" -objective "Ship the pricing page rework on landing-site" -status running |
  python3 -I -c 'import json,sys; d=json.load(sys.stdin); print((d.get("brain_work") or d).get("work_id") or "")')
"$lane/mewla" brain work update -state-dir "$lane/state" -id "$id" -question "The pricing copy promises a 14-day trial. Billing is set to 7. Which one ships?" \
  -choice "14 days, fix billing" -choice "7 days, fix the copy" > /dev/null
sleep 6   # "1 needs you": close any other open question on the lane daemon first (brain work list)
A locksettings set-disabled false
A input keyevent KEYCODE_SLEEP; sleep 2; A input keyevent KEYCODE_WAKEUP; sleep 3
snap lock
"$lane/mewla" brain work close -state-dir "$lane/state" -id "$id" -status cancelled -actor store-art -reason "capture done" > /dev/null 2>&1 || true

#!/usr/bin/env bash
# Extensions, Phone: a permission Mewla gives back is never one the person just gave. Android notes a give-back and takes the
# permission when the process ends, however much later; what was connected meanwhile lost it. Also: a question from the computer
# does not hold back a calendar alert.
#   A  the first Connect, page one allowed at once, then ten seconds on page two.
#   B  Disconnect, five seconds away, back, Connect: then the process ends.
#   C  Disconnect and away for longer: the permission is gone, and Connect asks again.
#   D  Back in the second between: Connect says to wait, and after that works.
# lane-only: it reads permissions, ends the app and plays pushes as root. ONLY="A B" runs some. Needs a Dev app from `phone.sh install`.
set -euo pipefail
lane="${MEWLA_LANE_HOME:-$HOME/.mewla/lane}" pkg="${PHONE_PKG:-ai.mewla.preview.debug}" only="${ONLY:-A B C D push}"
adb() { command adb -s "${ANDROID_SERIAL:?}" "$@"; }
if ! adb shell dumpsys package "$pkg" | grep -q 'permission.health.READ_STEPS'; then echo "SKIP: this Dev app has no phone data in it; run phone.sh install first"; exit 0; fi
trap 'adb unroot > /dev/null 2>&1 || true' EXIT
said() { echo "$(date +%T) $*"; }
fail() { said "FAIL $*"; adb logcat -d -s MewlaPhoneData | tail -8; exit 1; }
wants() { [[ " $only " == *" $1 "* ]]; }
granted() { adb shell dumpsys package "$pkg" | grep -c 'permission.health.*granted=true' || true; }
pid() { adb shell pidof "$pkg" || true; }
front() { adb shell am start -W -n "$pkg/com.daoleno.mewla.MainActivity" > /dev/null; }
away() { adb shell input keyevent HOME; }
page() { front; "$PHONE" shows 'home-cat|service-page' 20; if ! "$PHONE" shows service-page 0; then "$PHONE" tap home-cat; "$PHONE" tap-scroll '^Extensions$'; "$PHONE" shows service- 5 || "$PHONE" tap-scroll '^Extensions$'; "$PHONE" tap-scroll service-phone; fi; "$PHONE" shows 'health-connect|phone-health-state' 15; }
revoke() { for p in $(adb shell dumpsys package "$pkg" | grep -oE 'android\.permission\.(health\.[A-Z_]+|READ_MEDIA_[A-Z_]+|ACCESS_MEDIA_LOCATION): granted=true' | cut -d: -f1 | sort -u); do adb shell pm revoke "$pkg" "$p"; done; }
disconnect() { "$PHONE" tap 'phone-health$'; "$PHONE" tap health-disconnect; "$PHONE" tap '^Disconnect$|id/button1'; "$PHONE" shows health-connect; }
# Where a node is: the taps of a quick person, faster than looking each time.
at() { adb shell uiautomator dump /sdcard/at.xml > /dev/null 2>&1; adb shell cat /sdcard/at.xml | python3 -I -c '
import re,sys
for n in re.findall(r"<node [^>]*>", sys.stdin.read()):
    if any(re.search(sys.argv[1], v) for v in re.findall(r"(?:text|resource-id)=\"([^\"]*)\"", n)):
        a,b,c,d=map(int,re.search(r"bounds=\"\[(\d+),(\d+)\]\[(\d+),(\d+)\]",n).groups()); print((a+c)//2,(b+d)//2); break' "$1"; }
sheet() { # allow everything, both pages; $1: how long the person reads page two
  "$PHONE" tap 'Allow all'; "$PHONE" tap 'id/allow$|^Allow$'
  "$PHONE" shows 'additional access' 8; sleep "${1:-0}"
  "$PHONE" tap 'Access past data'; "$PHONE" tap 'Access data in the background'; "$PHONE" tap 'id/allow$|^Allow$'
}
connected() { # $1: after what. Still so once the process ended, which is when Android acts.
  "$PHONE" shows phone-health-state 10 || fail "$1: not connected"
  away; sleep 9; [[ -n "$(pid)" ]] || fail "$1: Mewla ended with a permission in use"
  adb shell am kill "$pkg"; sleep 2
  [[ "$(granted)" == 9 ]] || fail "$1: connected, but Android took the permission ($(granted) of 9 left)"
  page; "$PHONE" shows phone-health-state 10 || fail "$1: connected is gone after reopening"
  said "ok $1"
}

revoke; page
if "$PHONE" shows phone-health-state 0; then disconnect; fi
if wants A; then
  "$PHONE" tap health-connect; if "$PHONE" shows get_started_button 4; then "$PHONE" tap get_started_button; fi
  "$PHONE" shows 'Allow all' 10; all="$(at '^Allow all$')"; adb shell input tap $all; sleep 1; allow="$(at '^Allow$')"
  adb shell input keyevent BACK; "$PHONE" shows health-connect 10; connect="$(at '^health-connect$|^Connect$')"
  adb shell input tap $connect; sleep 1.2; adb shell input tap $all; sleep 0.3; adb shell input tap $allow
  "$PHONE" shows 'additional access' 8 || fail "A: no second page"
  sleep 10; [[ -n "$(pid)" && "$(granted)" -ge 7 ]] || fail "A: Mewla or its permission went while the sheet was open ($(granted) left)"
  "$PHONE" tap 'Access past data'; "$PHONE" tap 'Access data in the background'; "$PHONE" tap 'id/allow$|^Allow$'
  connected "A, ten seconds on page two"
else
  "$PHONE" tap health-connect; if "$PHONE" shows get_started_button 4; then "$PHONE" tap get_started_button; fi; sheet; "$PHONE" shows phone-health-state 10
fi
if wants B; then
  disconnect; away; sleep 5; page
  "$PHONE" tap health-connect; if "$PHONE" shows 'Allow all' 4; then sheet; fi
  connected "B, connected again after five seconds away"
fi
if wants C; then
  disconnect; away; sleep 12
  [[ "$(granted)" == 0 && -z "$(pid)" ]] || fail "C: twelve seconds after Disconnect $(granted) permissions are left, process '$(pid)'"
  page; "$PHONE" tap health-connect; "$PHONE" shows 'Allow all' 10 || fail "C: Connect did not ask again"
  sheet; connected "C, given back and allowed again"
fi
if wants D; then
  # The second is hard to hit: tried a few times.
  for try in 1 2 3 4 5 6; do
    page; disconnect; adb logcat -c; away
    for _ in $(seq 60); do adb logcat -d -s MewlaPhoneData | grep -q 'permission given back' && break; sleep 0.1; done
    front; sleep 2
    if [[ -n "$(pid)" ]] && ! adb logcat -d -s MewlaPhoneData | grep -q 'ending'; then break; fi
    said "D: try $try was too late"; page; "$PHONE" tap health-connect; sheet; "$PHONE" shows phone-health-state 10
  done
  "$PHONE" tap health-connect; "$PHONE" shows 'still taking back' 5 || fail "D: Connect did not say that the permission is on its way back"
  away; sleep 11; page; "$PHONE" tap health-connect; "$PHONE" shows 'Allow all' 10 || fail "D: Connect did not ask after the wait"
  sheet; connected "D, told to wait, then connected"
fi
if wants push; then
  away; sleep 2; adb shell am kill "$pkg"; adb root > /dev/null; sleep 2
  ref="$(adb shell cat "/data/data/$pkg/shared_prefs/mewla_live.xml" | sed -n 's/.*name="server_ref">\([^<]*\)<.*/\1/p' | tr -d '\r')"
  push() { adb shell am broadcast --receiver-foreground -n "$pkg/com.google.firebase.iid.FirebaseInstanceIdReceiver" -a com.google.android.c2dm.intent.RECEIVE --es google.message_id "m$RANDOM" --es from 1 "$@" > /dev/null; }
  adb logcat -c; adb shell cmd deviceidle tempwhitelist -d 20000 "$pkg" > /dev/null
  push --es mewla_ask 1 --es server_ref "'$ref'"; sleep 1.5
  push --es mewla_calendar 1 --es calendar_id flow --es alert_at "$(($(date +%s) * 1000))" --es title Flow --es body Flow
  for i in $(seq 40); do adb logcat -d -s MewlaPush | grep -q 'calendar alert push' && break; sleep 0.25; done
  adb logcat -d -s MewlaPush MewlaPhoneData | grep -E 'calendar alert push|link online' | tail -3
  adb logcat -d -s MewlaPush | grep -q 'calendar alert push' || fail "push: the calendar alert waits behind the question"
  said "ok push, the alert came while the question was open"
  adb shell am force-stop "$pkg" # its banner lies over the top of the screen, and stays while the screen is read
fi
page; disconnect

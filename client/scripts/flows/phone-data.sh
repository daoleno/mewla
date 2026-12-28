#!/usr/bin/env bash
# Extensions, Phone, Health: connected through Android's own sheet, invented records shared by a stand-in band app, then the
# computer's question answered with Mewla open and again with its process gone (the push receiver wakes it; Google's delivery
# is not part of this). Disconnect ends it, and the computer's copy with it.
# lane-only: it plays the push as root and reads the app's own files.
# Needs a Dev app with the phone's data in it (`phone.sh install` once; the snapshot's may be older): without, it says so and stops.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
lane="${MEWLA_LANE_HOME:-$HOME/.mewla/lane}" pkg="${PHONE_PKG:-ai.mewla.preview.debug}"
adb() { command adb -s "${ANDROID_SERIAL:?}" "$@"; }
if ! adb shell dumpsys package "$pkg" | grep -q 'permission.health.READ_STEPS'; then
  echo "SKIP: this Dev app has no phone data in it; run phone.sh install first"; exit 0
fi
ctl() { env -i HOME="$lane/home" PATH="$PATH" "$lane/mewla" connections "$1" --state-dir "$lane/state" "${@:2}"; }
account() { ctl list | python3 -I -c 'import json,sys; print(next((a["id"] for a in json.load(sys.stdin)["connections"]["accounts"] if a["integration"]=="phone" and a["status"]=="connected"), ""))'; }
# Prints "live 6240" or "copy 6240": where the answer came from and the last day's steps.
steps() { ctl invoke --id "$(account)" --tool health --args '{"kinds":["steps"]}' | python3 -I -c 'import json,sys; r=json.load(sys.stdin)["connections"]["result"]; print("copy" if r.get("from_copy") else "live", r["days"][-1]["steps"])'; }
allow() { "$PHONE" tap 'Allow all'; "$PHONE" tap 'id/allow$|^Allow$'; }
cleanup() { adb uninstall com.mi.health > /dev/null 2>&1 || true; adb unroot > /dev/null 2>&1 || true; }
trap cleanup EXIT

stub="$(mktemp -d "${TMPDIR:-/tmp}/phone-data.XXXXXX")/stub.apk"
"$here/health-stub/build.sh" "$stub"
adb install -r "$stub" > /dev/null

# `phone.sh install` grants everything (adb install -g), and then Android has nothing to ask: taken back first. It ends the app.
# Photos' too: allowed and not connected, Mewla gives them back when it is left, and ends for that.
for permission in $(adb shell dumpsys package "$pkg" | grep -oE 'android\.permission\.(health\.[A-Z_]+|READ_MEDIA_[A-Z_]+|ACCESS_MEDIA_LOCATION): granted=true' | cut -d: -f1 | sort -u); do
  adb shell pm revoke "$pkg" "$permission"
done
adb shell am start -W -n "$pkg/com.daoleno.mewla.MainActivity" > /dev/null
"$PHONE" shows home-cat 20

"$PHONE" tap home-cat
"$PHONE" tap-scroll '^Extensions$'
"$PHONE" tap-scroll service-phone
"$PHONE" tap health-connect
if "$PHONE" shows get_started_button 5; then "$PHONE" tap get_started_button; fi
allow
if "$PHONE" shows 'additional access' 5; then
  "$PHONE" tap 'Access past data'; "$PHONE" tap 'Access data in the background'; "$PHONE" tap 'id/allow$|^Allow$'
fi
"$PHONE" shows phone-health-state

# The band app has shared nothing yet: the row says so, and Health's sheet leads to where it is allowed to.
"$PHONE" shows 'No data yet' 10 || { echo "Health Connect already holds records from an earlier run: phone.sh restore first" >&2; exit 1; }
"$PHONE" tap 'phone-health$'
"$PHONE" tap 'Open sharing for'
allow
sleep 4
adb shell am start -W -n "$pkg/com.daoleno.mewla.MainActivity" > /dev/null
"$PHONE" shows 'shared-com.mi.health' 15
[[ "$(steps)" == live\ * ]] || { echo "no live answer with Mewla open" >&2; exit 1; }

# Closed: the link goes a few seconds after leaving, then the process.
adb shell input keyevent HOME
sleep 6
adb shell am kill "$pkg"
[[ "$(steps)" == copy\ * ]] || { echo "the computer did not answer from its copy" >&2; exit 1; }
adb root > /dev/null; sleep 2
ref="$(adb shell cat "/data/data/$pkg/shared_prefs/mewla_live.xml" | sed -n 's/.*name="server_ref">\([^<]*\)<.*/\1/p' | tr -d '\r')"
adb shell cmd deviceidle tempwhitelist -d 20000 "$pkg" > /dev/null
adb shell am broadcast --receiver-foreground -n "$pkg/com.google.firebase.iid.FirebaseInstanceIdReceiver" -a com.google.android.c2dm.intent.RECEIVE \
  --es google.message_id "m$RANDOM" --es from 1 --es mewla_ask 1 --es server_ref "'$ref'" > /dev/null
answered=""
for _ in 1 2 3 4 5 6 7 8; do sleep 1; if [[ "$(steps)" == live\ * ]]; then answered=yes; break; fi; done
[[ -n "$answered" ]] || { echo "the push did not wake the phone" >&2; exit 1; }

adb shell am start -W -n "$pkg/com.daoleno.mewla.MainActivity" > /dev/null
"$PHONE" shows home-cat 15 && "$PHONE" tap home-cat
"$PHONE" tap-scroll '^Extensions$'
"$PHONE" tap-scroll service-phone
"$PHONE" tap 'phone-health$'
"$PHONE" tap health-disconnect
"$PHONE" tap '^Disconnect$|id/button1'
"$PHONE" shows health-connect
[[ -z "$(account)" ]] || { echo "the computer still has the phone connected" >&2; exit 1; }

#!/usr/bin/env bash
# A closed app still hears its computer after the computer restarts (12-03: the daemon kept push tokens in memory only,
# so after each restart a phone whose app the system had stopped got no notification and a frozen live notification and
# widgets until the app was opened). The app registers; the test daemon restarts; the app's process is killed as the
# system kills it; Brain asks a question. The live notification and the widgets' cache must show it, the app never opened.
# lane-only: restarts the lane daemon, reads the app's private files and needs the push service.
set -euo pipefail
lane="${MEWLA_LANE_HOME:-$HOME/.mewla/lane}"
pkg="${PHONE_PKG:-ai.mewla.preview.debug}"
log="$lane/daemon.log"
adb_() { adb -s "${ANDROID_SERIAL:-emulator-5584}" "$@"; }
wait_for() { # SECS CMD...: until CMD succeeds
  local until=$(( $(date +%s) + $1 )); shift
  until "$@"; do (( $(date +%s) < until )) || return 1; sleep 1; done
}

# 1. The app (just started by the flow runner) registers for pushes and live state.
# The lane daemon logs at debug (phone.sh daemon_up): a registration is routine, not a line a person needs.
registered() { grep -q '"msg":"push registered".*"live_state":"true".*"has_token":"true"' "$log"; }
wait_for 60 registered || { echo "the app never registered for pushes"; exit 1; }

# 2. The app is closed the way the system closes it: sent home, then its process killed (not force-stopped, which
#    would also block its pushes; a person swiping it away or the system reclaiming memory does not).
adb_ shell input keyevent KEYCODE_HOME
sleep 2
adb_ shell am kill "$pkg"
wait_for 10 sh -c "! adb -s ${ANDROID_SERIAL:-emulator-5584} shell pidof $pkg > /dev/null" || { echo "the app's process did not stop"; exit 1; }
# 3. The computer restarts. Its new log has no registration in it: only what it kept can reach the phone.
"$PHONE" daemon-down
"$PHONE" daemon-up
sleep 5
grep -q 'push registered' "$log" && { echo "the app registered again: this proves nothing"; exit 1; }

# 4. Brain asks a question on a Work.
title="Push proof $(date +%s)"
id=$("$lane/mewla" brain work create -state-dir "$lane/state" -new-thing "$title" -title "$title" -objective "Prove a closed app hears its computer" -status running |
  python3 -I -c 'import json,sys; d=json.load(sys.stdin); print((d.get("brain_work") or d).get("work_id") or "")')
[[ -n "$id" ]] || { echo "no Work was created"; exit 1; }
"$lane/mewla" brain work update -state-dir "$lane/state" -id "$id" -question "Ship it?" -choice Ship -choice Wait > /dev/null

# 5. The push wakes the app's service: the live notification says it, and the widgets' cache holds it.
shown() { adb_ shell dumpsys notification --noredact | grep -q "$title"; }
wait_for 90 shown || { echo "no live notification after the restart"; grep -a 'live-state\|push' "$log" | tail -5; exit 1; }
cached() { adb_ shell run-as "$pkg" cat shared_prefs/mewla_live.xml | grep -q "$title"; }
wait_for 30 cached || { echo "the widgets' cache did not take the state"; exit 1; }
# Only a push could have brought it: the app never connected to the restarted computer.
grep -q 'push registered' "$log" && { echo "the app connected meanwhile: the state may have come by its socket"; exit 1; }
"$lane/mewla" brain work close -state-dir "$lane/state" -id "$id" -status cancelled -actor lane-flow -reason "push proof done" > /dev/null 2>&1 || true
echo "closed app: live notification and widget cache updated after a restart, by push"

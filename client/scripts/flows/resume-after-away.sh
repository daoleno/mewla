#!/usr/bin/env bash
# Back from another app, the link is up within seconds (owner 12-10 23:09: "Offline since 23:03" after switching back,
# the computer up all along). The app goes home for AWAY seconds (default 60); meanwhile the lane daemon can restart
# RESTARTS times (the live dev daemon hot-restarts on every Go save: 5 in 2.5 min that evening) and the phone's network
# can drop and come back (NET=1, airplane mode on for 10 s). Then the app is brought to the front and the time until the
# computer has its new connection is measured: the app's own drop report (`link_drop`, logged at debug by the lane
# daemon) says `since_back`, the time from the app back in front to the socket up. LIMIT (default 3 s) is the pass bound.
# lane-only: restarts the lane's own test daemon and toggles the emulator's airplane mode.
set -euo pipefail
lane="${MEWLA_LANE_HOME:-$HOME/.mewla/lane}"
pkg="${PHONE_PKG:-ai.mewla.preview.debug}"
log="$lane/daemon.log"
away="${AWAY:-60}"
restarts="${RESTARTS:-0}"
net="${NET:-}"
limit="${LIMIT:-3}"
adb_() { adb -s "${ANDROID_SERIAL:-emulator-5584}" "$@"; }

sleep 3
adb_ shell input keyevent KEYCODE_HOME
went=$(date +%s)
sleep 5
pid=$(adb_ shell pidof "$pkg" | tr -d '\r')
frozen=$(adb_ shell "cat /proc/$pid/cgroup 2>/dev/null; dumpsys activity processes 2>/dev/null | grep -A3 ' $pid:' | grep -o 'isFrozen=[a-z]*\|frozen' | head -1" | tr -d '\r' | grep -o 'isFrozen=[a-z]*\|frozen' | head -1 || true)

# The daemon restarts spread over the first part of the time away.
for i in $(seq 1 "$restarts"); do
  "$PHONE" daemon-down
  sleep 3
  "$PHONE" daemon-up
  sleep 5
done
if [[ -n "$net" ]]; then
  adb_ shell cmd connectivity airplane-mode enable
  sleep 10
  adb_ shell cmd connectivity airplane-mode disable
fi
left=$(( away - ($(date +%s) - went) ))
(( left > 0 )) && sleep "$left"

lines=$(grep -c 'link_drop' "$log" || true)
front=$(date +%s.%N)
adb_ shell am start -n "$pkg/com.daoleno.mewla.MainActivity" > /dev/null
for _ in $(seq 1 300); do
  if (( $(grep -c 'link_drop' "$log" || true) > lines )); then
    wall=$(python3 -I -c "import time; print(f'{time.time() - $front:.1f}')")
    line=$(grep 'link_drop' "$log" | tail -1)
    since=$(grep -o 'since_back=[0-9.]*s' <<< "$line" | head -1 | tr -dc '0-9.')
    detail=$(grep -o 'why=[^ ]*\|age=[^ ]*\|down=[^ ]*\|attempts=[^ ]*\|away=[^ ]*\|network_changes=[^ ]*\|since_back=[^ ]*' <<< "$line" | tr '\n' ' ')
    echo "away=${away}s restarts=$restarts net=${net:-0} frozen=${frozen:-?} wall=${wall}s $detail"
    [[ -n "$since" ]] || { echo "the drop report says no since_back: the socket was lost in front, not while away"; exit 1; }
    python3 -I -c "import sys; sys.exit(0 if float('$since') <= $limit else 1)" || { echo "back after ${since} s (more than $limit)"; exit 1; }
    exit 0
  fi
  sleep 0.2
done
echo "away=${away}s restarts=$restarts net=${net:-0} frozen=${frozen:-?}: no new connection within 60 s of coming back (the old socket was kept, or no attempt got through)"
exit 1

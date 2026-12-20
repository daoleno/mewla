#!/usr/bin/env bash
# Phones and apps, edited where they are listed (owner 12-20). A browser is let in (as add-browser.sh does; curl speaks for
# a Firefox on Linux), three "removed by Brain" rows are seeded into the lane daemon's device file (a Session's removal;
# the daemon merges them at its next save, which the list's own signed request causes). On the cat's page: the removed
# rows show and one Clear takes them off; the browser's detail shows which browser, where from and when last seen; Rename
# in place; Revoke asks first and offers Undo, which brings the device back; a last Revoke leaves the lane clean.
# SHOTS=DIR keeps a screenshot of each step.
# lane-only
set -euo pipefail
base="http://127.0.0.1:${DAEMON_PORT:-9951}"
lane="${MEWLA_LANE_HOME:-$HOME/.mewla/lane}"
ua="Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0"
dir="$(mktemp -d "${TMPDIR:-/tmp}/devices-edit.XXXXXX")"
shot() { if [[ -n "${SHOTS:-}" ]]; then "$PHONE" shot "$SHOTS/$1.png" >/dev/null; fi; }
need() {
  "$PHONE" shows "$(plain "$1")" "${2:-10}" && return 0
  echo "devices-edit: '$1' not shown within ${2:-10} s" >&2
  "$PHONE" dump >&2 || true
  shot "failed-$(printf '%s' "$1" | tr -c 'A-Za-z0-9' '-')"
  return 1
}
gone() {
  for _ in $(seq 1 "${2:-10}"); do "$PHONE" shows "$(plain "$1")" 1 >/dev/null 2>&1 || return 0; done
  echo "devices-edit: '$1' is still shown" >&2
  return 1
}
cleanup() {
  [[ $? -eq 0 ]] && return
  adb shell input keyevent KEYCODE_BACK
  "$PHONE" tap '^Deny$' 3 >/dev/null 2>&1 || adb shell input keyevent KEYCODE_BACK
}
trap cleanup EXIT
# The cat's page now lists the computer's phones and apps: a row below the fold comes in by scrolling.
# `shows` greps the screen's XML: its pattern has no anchors (`tap` matches one node's whole text, and wants them).
plain() { local p="${1//^/}"; printf '%s' "${p//\$/}"; }
tap_scroll() {
  for _ in 1 2 3 4 5 6; do
    if "$PHONE" shows "$(plain "$1")" 1 >/dev/null 2>&1; then "$PHONE" tap "$1" > /dev/null; return 0; fi
    "$PHONE" scroll > /dev/null
  done
  # Not below: above (a row that moved up while the list was read again).
  for _ in 1 2 3 4 5 6 7 8; do
    adb shell input swipe 540 700 540 1900 150
    if "$PHONE" shows "$(plain "$1")" 1 >/dev/null 2>&1; then "$PHONE" tap "$1" > /dev/null; return 0; fi
  done
  echo "tap_scroll: '$1' not found" >&2
  "$PHONE" dump >&2 || true
  return 1
}
see() {
  for _ in 1 2 3 4 5 6 7 8; do
    "$PHONE" shows "$(plain "$1")" 1 >/dev/null 2>&1 && return 0
    "$PHONE" scroll > /dev/null
  done
  echo "see: '$1' not found" >&2
  "$PHONE" dump >&2 || true
  return 1
}
# The cat's page, from wherever the phone is: the app started again (Brain), then the cat. (The screen's XML keeps the
# page's nodes while Brain is shown, so no `shows` tells where the phone is.)
cat_page() {
  "$PHONE" reset > /dev/null 2>&1
  "$PHONE" tap '^Computer(, .*)?$' > /dev/null
}
field() { python3 -I -c 'import json,sys;print(json.load(open(sys.argv[1]))[sys.argv[2]])' "$dir/answer.json" "$1"; }

# A browser is let in through Add a browser.
"$PHONE" tap '^Computer(, .*)?$' > /dev/null
tap_scroll '^Add a browser$'
need 'Waiting for a browser'
python3 -I -c 'import json,os,sys;print(json.dumps({"device_id":"lane-"+os.urandom(4).hex(),"device_name":"Mewla Web","platform":"web","origin":sys.argv[1],"device_public_key":os.urandom(32).hex()}))' "$base" > "$dir/ask.json"
curl -s -A "$ua" -o "$dir/answer.json" -H 'content-type: application/json' --data-binary @"$dir/ask.json" "$base/enrollment/request" > /dev/null
code=$(field code)
need 'Firefox on Linux'
"$PHONE" tap '^Browser code$' > /dev/null
adb shell input text "$code"
adb shell input keyevent KEYCODE_ENTER
for _ in $(seq 1 20); do
  answer=$(curl -s "$base/enrollment/status?id=$(field request_id)&secret=$(field secret)")
  [[ "$answer" == *'"approved"'* ]] && break
  sleep 0.5
done
[[ "$answer" == *'"approved"'* ]] || { echo "devices-edit: the browser was not let in: $answer" >&2; exit 1; }
adb shell input keyevent KEYCODE_BACK
# The other devices hear of it with New device paired; this phone is one of them.
"$PHONE" tap "^It's mine$" 6 > /dev/null 2>&1 || true
cat_page
need '^Phones and apps$' 15

# Three removals by a Session, as the daemon's file keeps them; the next signed request (the list's own) merges them.
python3 -I - "$lane/state/trusted-devices.json" <<'PY'
import datetime, json, sys
path = sys.argv[1]
data = json.load(open(path))
now = datetime.datetime.now(datetime.timezone.utc)
data["removed"] = [r for r in data.get("removed", []) if not r["id"].startswith("lane-gone-")] + [
    {"id": f"lane-gone-{n}", "name": "Mewla Web", "removed_at": (now - datetime.timedelta(minutes=10 + n)).isoformat().replace("+00:00", "Z"), "removed_by": {"session": "mh-lane", "name": "Brain"}}
    for n in (1, 2, 3)
]
json.dump(data, open(path, "w"), indent=2)
PY
cat_page
see '^Clear 3 removed'
shot 1-removed-rows
tap_scroll '^Clear 3 removed'
gone '^Clear 3 removed'
gone '^removed by Brain$'
shot 2-cleared

# Its detail: which browser, where it paired from, when last seen.
tap_scroll '^Firefox on Linux'
need '^Firefox on Linux$|^Browser$'
see '^Last seen '
see 'from 127.0.0.1'
shot 3-detail

# Rename in place.
tap_scroll '^Rename Firefox on Linux$'
tap_scroll '^Name of Firefox on Linux$'
adb shell input text "Office%slaptop"
shot 4-rename
# Enter on the keyboard saves (its Save button sits below the keyboard).
adb shell input keyevent KEYCODE_ENTER
gone 'Name of Firefox on Linux'
need '^Office laptop' 10

# Revoke asks first, takes effect at once, and Undo brings the device back.
tap_scroll '^Revoke Office laptop$'
need 'Revoke Office laptop\?'
tap_scroll '^Revoke$'
need '^Revoked Office laptop' 10
shot 5-revoked-undo
tap_scroll '^Undo revoking Office laptop$'
need '^Office laptop' 10
gone '^Revoked Office laptop'
shot 6-undone

# Left clean: a last Revoke, kept.
tap_scroll '^Revoke Office laptop$'
tap_scroll '^Revoke$'
need '^Revoked Office laptop' 10
echo "devices-edit: ok"

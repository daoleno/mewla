#!/usr/bin/env bash
# Add a browser (security report 12-20). While it is closed a browser's ask is refused. The cat's page › Add a browser
# opens the computer's window; a browser asks (curl speaks for it, as Chrome on macOS: the same requests the page
# sends) and gets a code; the phone shows who asks, never the code; the code typed on the phone (Enter) lets the browser
# in, and the window is closed again. The address on the sheet copies and opens the share sheet. SHOTS=DIR keeps a screenshot of each step.
# lane-only
set -euo pipefail
base="http://127.0.0.1:${DAEMON_PORT:-9951}"
ua="Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
dir="$(mktemp -d "${TMPDIR:-/tmp}/add-browser.XXXXXX")"
shot() { if [[ -n "${SHOTS:-}" ]]; then "$PHONE" shot "$SHOTS/$1.png" >/dev/null; fi; }
need() {
  "$PHONE" shows "$1" "${2:-10}" && return 0
  echo "add-browser: '$1' not shown within ${2:-10} s" >&2
  "$PHONE" dump >&2 || true
  shot "failed-$(printf '%s' "$1" | tr -c 'A-Za-z0-9' '-')"
  return 1
}
# A failed run closes the window (Deny), or it stays open its five minutes and the next run's first check fails.
cleanup() {
  [[ $? -eq 0 ]] && return
  adb shell input keyevent KEYCODE_BACK
  "$PHONE" tap '^Deny$' 3 >/dev/null 2>&1 || adb shell input keyevent KEYCODE_BACK
}
trap cleanup EXIT
ask() {
  python3 -I -c 'import json,os,sys;print(json.dumps({"device_id":"lane-"+os.urandom(4).hex(),"device_name":"Mewla Web","platform":"web","origin":sys.argv[1],"device_public_key":os.urandom(32).hex()}))' "$base" > "$dir/ask.json"
  curl -s -A "$ua" -o "$dir/answer.json" -w '%{http_code}' -H 'content-type: application/json' --data-binary @"$dir/ask.json" "$base/enrollment/request"
}
field() { python3 -I -c 'import json,sys;print(json.load(open(sys.argv[1]))[sys.argv[2]])' "$dir/answer.json" "$1"; }

status=$(ask)
[[ "$status" == 403 ]] || { echo "add-browser: an ask while closed answered $status, want 403" >&2; exit 1; }

"$PHONE" tap '^Computer(, .*)?$' > /dev/null
"$PHONE" tap-scroll '^Add a browser$' > /dev/null
need 'Waiting for a browser'
shot 1-open
# The address is a link with copy and share beside it, and the code field's hint is not a code.
need 'Open http'
"$PHONE" dump | grep -qF '123 456' && { echo "add-browser: the code field still hints 123 456" >&2; exit 1; }
"$PHONE" tap '^Copy http' > /dev/null
need 'Copied'
shot 1b-copied
"$PHONE" tap '^Share http' > /dev/null
need 'intentresolver|chooser|android:id/resolver' 10
shot 1c-share
adb shell input keyevent KEYCODE_BACK
need 'Waiting for a browser'

status=$(ask)
[[ "$status" == 201 ]] || { echo "add-browser: an ask while open answered $status, want 201" >&2; exit 1; }
code=$(field code)
need 'Chrome on macOS'
"$PHONE" dump | grep -qF "$code" && { echo "add-browser: the phone shows the browser's code" >&2; exit 1; }
shot 2-asking

"$PHONE" tap '^add-browser-code$' > /dev/null
adb shell input text "$code"
shot 3-typed
adb shell input keyevent KEYCODE_ENTER
for _ in $(seq 1 20); do
  answer=$(curl -s "$base/enrollment/status?id=$(field request_id)&secret=$(field secret)")
  [[ "$answer" == *'"approved"'* ]] && break
  sleep 0.5
done
[[ "$answer" == *'"approved"'* ]] || { echo "add-browser: the browser was not let in: $answer" >&2; exit 1; }
shot 4-approved
status=$(ask)
[[ "$status" == 403 ]] || { echo "add-browser: the window stayed open after the approval ($status)" >&2; exit 1; }
adb shell input keyevent KEYCODE_BACK
echo "add-browser: ok"

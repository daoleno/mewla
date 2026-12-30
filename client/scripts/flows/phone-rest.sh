#!/usr/bin/env bash
# Extensions, Phone: calls, audio, camera, microphone, now playing, alarms and Do Not Disturb. All are behind the page's More.
# Each is connected as Android wants it, asked once from the computer, and what it would do is answered on the phone.
# lane-only: it asks as the computer, through the lane's daemon. Needs a Dev app with these kinds in it (`phone.sh install`): without,
# it says so and stops. KEEP=DIR keeps pictures. ONLY="camera" runs some.
set -euo pipefail
lane="${MEWLA_LANE_HOME:-$HOME/.mewla/lane}" pkg="${PHONE_PKG:-ai.mewla.preview.debug}" only="${ONLY:-calling audio camera microphone now_playing alarms quiet}"
adb() { command adb -s "${ANDROID_SERIAL:?}" "$@"; }
if ! adb shell dumpsys package "$pkg" | grep -q 'permission.CALL_PHONE'; then echo "SKIP: this Dev app has no camera and calls in it; run phone.sh install first"; exit 0; fi
ctl() { env -i HOME="$lane/home" PATH="$PATH" "$lane/mewla" connections "$1" --state-dir "$lane/state" "${@:2}"; }
account() { ctl list | python3 -I -c 'import json,sys; print(next((a["id"] for a in json.load(sys.stdin)["connections"]["accounts"] if a["integration"]=="phone" and a["status"]=="connected"), ""))'; }
ask() { ctl invoke --id "$(account)" --tool "$1" --args "$2"; }
is() { python3 -I -c 'import json,sys
r=json.loads(sys.argv[2])["connections"]["result"]
if not eval(sys.argv[1]): sys.exit("not so: " + sys.argv[1] + "\n" + json.dumps(r, ensure_ascii=False)[:1500])' "$1" "$2"; }
of() { python3 -I -c 'import json,sys; r=json.loads(sys.argv[2])["connections"]["result"]; print(eval(sys.argv[1]))' "$1" "$2"; }
fail() { echo "$*" >&2; picture "failed"; exit 1; }
wants() { [[ " $only " == *" $1 "* ]]; }
picture() { [[ -z "${KEEP:-}" ]] || "$PHONE" shot "$KEEP/$1.png" > /dev/null; }
# A step that fails says which one, with a picture of that moment: the cleanup below ends the app.
set -E; trap 'echo "stopped at line $LINENO: $BASH_COMMAND" >&2; picture failed' ERR
# begin TOOL ARGS PICTURE BUTTON: asks and answers the question; end: waits for the tool's answer, in $said.
begin() { out="$(mktemp)"; (trap - ERR; ask "$1" "$2") > "$out" & asked=$!; "$PHONE" shows "id/button1" 15 || fail "$1: the phone did not ask: $(cat "$out")"; picture "$3"; sleep 1; "$PHONE" tap "$4"; }
end() { wait $asked; said="$(cat "$out")"; rm "$out"; }
decide() { begin "$@"; end; }
front() { adb shell am start -W -n "$pkg/com.daoleno.mewla.MainActivity" > /dev/null; "$PHONE" shows service-page 15; }
no='id/button2' yes='id/button1' folder=/sdcard/Recordings/MewlaFlow
off() { adb shell cmd notification disallow_listener "$pkg/com.daoleno.mewla.phonedata.NotificationListener" > /dev/null; adb shell cmd notification disallow_dnd "$pkg" > /dev/null; }
cleanup() { off; adb shell rm -rf "$folder"; adb shell content call --uri content://media --method scan_volume --arg external_primary > /dev/null; }
trap cleanup EXIT
off; sleep 3 # Android ends the app for a switch taken away, a moment later
w="$(mktemp -d "${TMPDIR:-/tmp}/phone-rest.XXXXXX")"
python3 -I - "$w/memo.wav" <<'PY'
import math, struct, sys, wave
with wave.open(sys.argv[1], "wb") as f:
    f.setnchannels(1); f.setsampwidth(2); f.setframerate(8000)
    f.writeframes(b"".join(struct.pack("<h", int(8000 * math.sin(i / 5))) for i in range(24000)))
PY
adb shell mkdir -p "$folder"; adb push "$w/memo.wav" "$folder/shopping memo.wav" > /dev/null
adb shell content call --uri content://media --method scan_volume --arg external_primary > /dev/null

"$PHONE" ungrant
front_() { adb shell am start -W -n "$pkg/com.daoleno.mewla.MainActivity" > /dev/null; }
front_
"$PHONE" shows 'home-cat|home-brain' 20
"$PHONE" tap 'home-cat|home-brain'
"$PHONE" tap-scroll '^Extensions$'
"$PHONE" tap-scroll service-phone
"$PHONE" shows service-page
"$PHONE" tap-scroll '^phone-more$'
# KIND ANDROID'S-YES ("" when it asks nothing)
connect() {
  "$PHONE" tap-scroll "^$1-connect$"
  if [[ -n "$2" ]] && ! "$PHONE" shows "phone-$1-state" 1; then picture "$1-asks"; "$PHONE" tap "$2"; fi
  "$PHONE" shows "phone-$1-state" 10
}
# Back from Android's settings, however deep: never one step more, which would leave the Phone page.
back() { local top; for _ in 1 2 3 4; do top="$(adb shell dumpsys activity activities | grep topResumedActivity || true)"; [[ "$top" != *"$pkg/"* ]] || return 0; adb shell input keyevent BACK; sleep 1; done; }
# KIND SWITCH [SWITCH]: a page of Android's settings, then back. Do Not Disturb is a list of apps first, and the switch on the next page.
switch() {
  "$PHONE" tap-scroll "^$1-connect$"; sleep 1; picture "$1-asks"; "$PHONE" tap "$2"; if [[ -n "${3:-}" ]]; then sleep 1; "$PHONE" tap "$3"; fi
  if "$PHONE" shows 'text="Allow"|id/button1' 6; then picture "$1-confirm"; "$PHONE" tap '^Allow$|id/button1'; sleep 1; fi
  back; "$PHONE" shows "phone-$1-state" 10 || fail "$1: switched on, and the page does not say so"; picture "$1-on"
}
allow='^Allow$|allow_button$'

if wants audio; then
  connect audio "$allow"
  found="$(ask audio_find '{"recordings":true,"query":"shopping"}')"
  is 'r["total"]==1 and r["audio"][0]["recording"] and r["audio"][0]["seconds"]==3' "$found"
  cmp "$(of 'r["files"][0]["path"]' "$(ask audio_get "{\"ids\":[\"$(of 'r["audio"][0]["id"]' "$found")\"]}")")" "$w/memo.wav" || fail "the recording is not the phone's"
fi
if wants camera; then
  connect camera 'While using the app'
  decide camera_photo '{"of":"The label on the router"}' camera-question "$no"
  is 'r["done"] is False' "$said"
  begin camera_photo '{"of":"The label on the router"}' camera-question "$yes"
  if "$PHONE" shows '^NEXT$|^Next$' 4; then "$PHONE" tap '^NEXT$|^Next$'; fi
  "$PHONE" tap 'shutter_button|Shutter|Take photo' ; "$PHONE" tap 'done_button|^Done$|OK' ; end
  file="$(of 'r["path"]' "$said")"; [[ "$(head -c 3 "$file" | xxd -p)" == ffd8ff ]] || fail "no picture came: $said"
fi
if wants microphone; then
  connect microphone 'While using the app'
  begin microphone_record '{"of":"Say the address","seconds":20}' microphone-question "$yes"
  "$PHONE" shows 'Recording' 5; picture microphone-recording; sleep 2; "$PHONE" tap 'id/button1'; end
  file="$(of 'r["path"]' "$said")"; [[ "$(stat -c %s "$file")" -gt 1000 && "$file" == *.m4a ]] || fail "no recording came: $said"
fi
if wants alarms; then
  connect alarms ""
  decide phone_alarm_set '{"time":"07:35","label":"Flow"}' alarms-question "$no"; is 'r["done"] is False' "$said"
  decide phone_alarm_set '{"time":"07:35","label":"Flow"}' alarms-question "$yes"; is 'r["done"] is True' "$said"
  front; is 'r["next"] and "T07:35" in r["next"]' "$(ask phone_alarm_next '{}')"
fi
if wants quiet; then
  switch quiet 'Mewla' 'Allow Do Not Disturb|android:id/switch_widget'
  decide do_not_disturb_set '{"on":true}' quiet-question "$yes"; is 'r["on"] is True' "$said"
  decide do_not_disturb_set '{"on":false}' quiet-off "$yes"; is 'r["on"] is False' "$said"
fi
if wants now_playing; then
  switch now_playing 'Allow notification access|android:id/switch_widget'
  is 'not any(p["playing"] for p in r["playing"])' "$(ask now_playing '{}')" # Google's app may stand there with nothing on
  if ask notifications_find '{}' > /dev/null 2>&1; then fail "now playing brought the notifications along"; fi
fi
if wants calling; then
  connect calling "$allow"
  if ask call_place '{"to":"*21#"}' > /dev/null 2>&1; then fail "a code was called"; fi
  decide call_place '{"to":"+1 555 010 0123"}' calling-question "$no"; is 'r["done"] is False' "$said"
  decide call_place '{"to":"+1 555 010 0123"}' calling-question "$yes"; is 'r["done"] is True' "$said"
  sleep 2; adb shell dumpsys telecom | grep -qE 'state: (DIALING|ACTIVE)|DIALING|ACTIVE' || fail "no call"; picture calling-call
  # With the call over already, the same key darkens the screen.
  adb shell "input keyevent KEYCODE_ENDCALL; sleep 1; input keyevent KEYCODE_WAKEUP; wm dismiss-keyguard"; front
fi
picture 9-page
for kind in $only; do
  "$PHONE" tap-scroll "phone-$kind$"; "$PHONE" tap "$kind-disconnect"; "$PHONE" tap '^Disconnect$|id/button1'; "$PHONE" shows "$kind-connect"
done
[[ -z "$(adb shell run-as "$pkg" ls cache/phone-capture 2> /dev/null)" ]] || fail "a picture or a recording stayed on the phone"
[[ -z "$(account)" ]] || fail "the computer still has the phone connected"
if wants microphone; then
  # Disconnected on the computer while it records: the sheet goes, and nothing stays.
  "$PHONE" tap-scroll '^microphone-connect$'; "$PHONE" shows phone-microphone-state 10
  begin microphone_record '{"of":"Say the address","seconds":60}' microphone-again "$yes"; "$PHONE" shows 'Recording' 5
  ctl disconnect --id "$(account)" > /dev/null
  if wait $asked; then fail "a recording came after its Disconnect"; fi
  if "$PHONE" shows 'Recording' 1; then fail "still recording after the Disconnect"; fi
  [[ -z "$(adb shell run-as "$pkg" ls cache/phone-capture 2> /dev/null)" ]] || fail "the recording stayed on the phone"
fi
for left in phone-audio phone-camera phone-recordings; do [[ ! -e "$lane/state/$left" ]] || fail "$left stayed on the computer"; done

#!/usr/bin/env bash
# Extensions, Phone, Photos: connected through Android's own question; invented pictures found by place, day and folder, one
# looked at, one copied byte for byte, one moved to the trash after Android asked (no first, then yes). Disconnect deletes what came.
# lane-only: it asks as the computer, through the lane's daemon.
# Needs a Dev app with photos in it (`phone.sh install`) and Python with Pillow: without, it says so and stops.
set -euo pipefail
lane="${MEWLA_LANE_HOME:-$HOME/.mewla/lane}" pkg="${PHONE_PKG:-ai.mewla.preview.debug}"
adb() { command adb -s "${ANDROID_SERIAL:?}" "$@"; }
if ! adb shell dumpsys package "$pkg" | grep -q 'READ_MEDIA_IMAGES'; then echo "SKIP: this Dev app has no photos in it; run phone.sh install first"; exit 0; fi
python3 -I -c 'import PIL' 2> /dev/null || { echo "SKIP: no Pillow for the invented pictures"; exit 0; }
ctl() { env -i HOME="$lane/home" PATH="$PATH" "$lane/mewla" connections "$1" --state-dir "$lane/state" "${@:2}"; }
account() { ctl list | python3 -I -c 'import json,sys; print(next((a["id"] for a in json.load(sys.stdin)["connections"]["accounts"] if a["integration"]=="phone" and a["status"]=="connected"), ""))'; }
ask() { ctl invoke --id "$(account)" --tool "$1" --args "$2"; }
# read PYTHON: r is the tool's result.
read_() { python3 -I -c 'import json,sys; r=json.load(sys.stdin)["connections"]["result"]; print(eval(sys.argv[1]))' "$1"; }
fail() { echo "$*" >&2; exit 1; }
w="$(mktemp -d "${TMPDIR:-/tmp}/phone-photos.XXXXXX")" on=/sdcard/DCIM/MewlaFlow shots=/sdcard/Pictures/Screenshots/MewlaFlow
scan() { adb shell content call --uri content://media --method scan_volume --arg external_primary > /dev/null; }
cleanup() { adb shell rm -rf "$on" "$shots"; scan || true; }
trap cleanup EXIT

python3 -I - "$w" <<'PY'
import sys
from PIL import Image, ImageDraw
def picture(name, words, size, taken=None, place=None):
    image = Image.effect_noise(size, 40).convert("RGB")
    draw = ImageDraw.Draw(image)
    draw.rectangle([size[0] // 8, size[1] // 8, size[0] * 7 // 8, size[1] * 7 // 8], fill="white")
    for i, line in enumerate(words):
        draw.text((size[0] // 6, size[1] // 5 + i * size[1] // 9), line, fill="black", font_size=size[1] // 14)
    exif = Image.Exif()
    if taken: # with its time zone, or Android has no date for it
        exif.get_ifd(0x8769)[0x9003], exif.get_ifd(0x8769)[0x9011] = taken, "+09:00"
    if place:
        dms = lambda v: (float(int(v)), float(int(v % 1 * 60)), round(v * 60 % 1 * 60, 2))
        gps = exif.get_ifd(0x8825)
        gps[1], gps[2], gps[3], gps[4] = "N", dms(place[0]), "E", dms(place[1])
    image.save(f"{sys.argv[1]}/{name}", quality=90, exif=exif)
picture("kyoto.jpg", ["TEAHOUSE MENU", "Matcha 700", "Soba 1200", "Tofu set 1800"], (4000, 3000), "2025:11:03 12:30:00", (35.0037, 135.7788))
picture("osaka.jpg", ["OSAKA CASTLE"], (1600, 1200), "2025:11:04 15:00:00", (34.6873, 135.5262))
# These two have only their names, as after a move to a new phone.
picture("IMG_20251105_090000.jpg", ["WHITEBOARD", "1 ship the page", "2 call the plumber"], (3000, 4000))
picture("Screenshot_20251105-100000.jpg", ["SCREENSHOT"], (1080, 2400))
PY
adb shell mkdir -p "$on" "$shots"
adb push "$w/kyoto.jpg" "$w/osaka.jpg" "$w/IMG_20251105_090000.jpg" "$on/" > /dev/null
adb push "$w/Screenshot_20251105-100000.jpg" "$shots/" > /dev/null
scan

# `phone.sh install` grants everything (adb install -g), and then Android has nothing to ask: taken back first. It ends the app.
for permission in READ_MEDIA_IMAGES READ_MEDIA_VIDEO READ_MEDIA_VISUAL_USER_SELECTED ACCESS_MEDIA_LOCATION; do adb shell pm revoke "$pkg" "android.permission.$permission"; done
adb shell am start -W -n "$pkg/com.daoleno.mewla.MainActivity" > /dev/null
"$PHONE" shows home-cat 20
"$PHONE" tap home-cat
"$PHONE" tap-scroll '^Extensions$'
"$PHONE" tap-scroll service-phone
"$PHONE" tap-scroll photos-connect
"$PHONE" tap '^Allow all$'
"$PHONE" shows phone-photos-state

kept() { ls "$lane/state/phone-photos" 2> /dev/null || true; }
before="$(kept)"
near='{"from":"2025-11-01","to":"2025-11-30","near":{"lat":35.0116,"lon":135.7681,"radius_km":20}}'
found="$(ask photos_find "$near")"
[[ "$(read_ '[i["album"] for i in r["items"]]' <<< "$found")" == "['MewlaFlow']" ]] || fail "Kyoto: $found"
menu="$(read_ 'r["items"][0]["id"]' <<< "$found")"
[[ "$(ask photos_find '{"from":"2025-11-05","to":"2025-11-05","kind":"screenshots"}' | read_ 'len(r["items"]), r["total"]')" == "(1, 1)" ]] || fail "the screenshot was not found by its day"
board="$(ask photos_find '{"from":"2025-11-05","to":"2025-11-05","kind":"photos"}' | read_ 'r["items"][0]["id"]')"
[[ "$(kept)" == "$before" ]] || fail "finding copied something"

small="$(ask photos_look "{\"ids\":[\"$menu\"]}" | read_ 'r["pictures"][0]["path"]')"
[[ "$(python3 -I -c 'import sys; from PIL import Image; print(Image.open(sys.argv[1]).size)' "$small")" == "(1280, 960)" ]] || fail "the small copy is not small"
if [[ -n "${KEEP:-}" ]]; then cp "$small" "$KEEP"; fi
original="$(ask photos_original "{\"ids\":[\"$menu\"]}" | read_ 'r["files"][0]["path"]')"
cmp "$original" "$w/kyoto.jpg" || fail "the original is not the file on the phone"

# Android asks; the person says no, then yes.
ask photos_delete "{\"ids\":[\"$board\"]}" > "$w/no" & "$PHONE" tap 'Deny|Don.t allow|^Cancel$'; wait $!
[[ "$(read_ 'r["moved"]' < "$w/no")" == 0 ]] || fail "moved after a no: $(cat "$w/no")"
ask photos_delete "{\"ids\":[\"$board\"]}" > "$w/yes" & sleep 2; [[ -z "${KEEP:-}" ]] || "$PHONE" shot "$KEEP.question.png" > /dev/null; "$PHONE" tap '^Allow$|^Move to trash$|^Move$'; wait $!
[[ "$(read_ 'r["moved"]' < "$w/yes")" == 1 ]] || fail "not moved after a yes: $(cat "$w/yes")"
[[ "$(ask photos_find '{"from":"2025-11-05","to":"2025-11-05","kind":"photos"}' | read_ 'len(r["items"])')" == 0 ]] || fail "the trashed photo is still found"

"$PHONE" tap 'phone-photos$'
"$PHONE" tap photos-disconnect
"$PHONE" tap '^Disconnect$|id/button1'
"$PHONE" shows photos-connect
[[ ! -e "$lane/state/phone-photos" ]] || fail "the pictures stayed on the computer"

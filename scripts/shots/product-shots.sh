#!/usr/bin/env bash
# Every picture of the app that the site (mewla.ai, its Gallery and Get pages) and the README show, made from the layout the
# app really has on each device, and written straight to where the page reads it, with scripts/shots/manifest.json.
#
# Why (owner 12-12): the phone layout (the capsule header: cat, "Brain" over the computer's name, "● N need you", "⋯") is
# the phone idiom (onPhoneLayout, client/ui/shell/layout.ts), which a desktop browser never measures at any width: a phone
# picture drawn by a desktop browser at 390 px shows the desktop header. Phones and foldables are therefore shot on a phone
# (or, for the iPhone without a Mac, in a browser that is a touch phone):
#
#   scripts/shots/product-shots.sh android  the lane phone (client/scripts/phone.sh, AVD mewla-lane 1080x2400): the Mewla Dev app,
#                                           Mewla's own Android host, loads the fixture computer (client/ui/fixture/FixtureApp.tsx)
#                                           from an `nsh dev` server of this checkout. Android phone (Brain, Work), the foldable
#                                           (the same phone at 2208x1840, wide two-pane), docs/assets/mewla-phone-*, the Get
#                                           Android page's first run (FirstRunApp.tsx, FirstRunAskApp.tsx), and the link-preview
#                                           card (site/mewla-agent-card.jpg, scripts/site-docs/og-card). Light and dark.
#                                           Also keeps, in $PROOF, the real app (App.tsx on the lane's test daemon) beside the
#                                           fixture for the header comparison. About 4 minutes. Run it under the heavy lock:
#                                           mewla heavy run -lock /tmp/0g-android.heavy.lock -wait 120m -- scripts/shots/product-shots.sh android
#   scripts/shots/product-shots.sh android first-run  only the Get Android page's four pictures, about a minute
#   scripts/shots/product-shots.sh ios      on a Mac with Xcode: the fixture in NSH's iOS development host in the iOS simulator
#                                           (`nsh test --target ios` of client/ui/fixture/ProductShots.test.tsx, IOS_DEVICE, default
#                                           "iPhone 17"): the Gallery's iPhone.
#   scripts/shots/product-shots.sh appstore on a Mac with Xcode: the iPhone in the App Store's pictures, raw simulator captures
#                                           of client/ui/fixture/store/StoreShots.test.tsx (IOS_DEVICE, default "iPhone 17 Pro
#                                           Max") in $PROOF/appstore, for docs/internal/store-art/captures/ios.
#   scripts/shots/product-shots.sh play     the Android phone, 7" and 10" tablets in Google Play's pictures, on the lane phone:
#                                           the same store scenes (client/ui/fixture/store/*App.tsx) in $PROOF/play, for
#                                           docs/internal/store-art/captures. `play goal` takes only that entry's.
#   scripts/shots/product-shots.sh home     the homepage's five pictures (site/shots/home) on the lane phone, light and dark: the
#                                           store scenes `venues`, `ask` and the computer page, and `day` and `tickets`. Cut to
#                                           what the page's words are about. About 3 minutes; `home day` takes only that one.
#   scripts/shots/product-shots.sh web-phone  the Gallery's iPhone without a Mac: Mewla web as a phone's browser shows it
#                                           (scripts/shots/web-phone.mjs, Playwright Chromium as a touch phone 393x852: NSH
#                                           measures the phone idiom, so the app takes the phone's layout). No status bar
#                                           and Linux fonts; the ios lane is the iPhone's own look and stays the default.
#   scripts/shots/product-shots.sh web      headless Chrome, the desktop idiom (`nsh test --target web`): the Gallery's wide
#                                           browser and README's docs/assets/mewla-brain-wide-*.
#   scripts/shots/product-shots.sh scenes   only client/ui/fixture/shotScenes.json: what each shot's scene renders now (the
#                                           phone lanes write it first; ShotScenes.test.tsx fails while it is out of date)
#   scripts/shots/product-shots.sh check    the guard the site build runs (scripts/shots/manifest.py check): a picture not in
#                                           the manifest, replaced by hand, or of a scene the app now renders differently
#
# The Mac app's pictures (Gallery mac-*) and the Android widgets (site/shots/widget-*) are native captures listed in the
# manifest with lane "mac-manual" / "android-widget-manual": no phone header in them, retaken by hand on those devices.
# Demo data only: the fixture's made-up computer "workbench" and its projects (atlas-api, landing-site, shop-web, ...).
# Environment: PROOF (a directory for the raw captures; default a fresh one under $TMPDIR), SHOTS_PORT (first of four dev
# server ports, 8893; never 8790, the owner's), NSH (the nsh binary), IOS_DEVICE, SHOTS_COMMIT (the app commit to record when
# the checkout has no .git). Needs python3 with Pillow.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
client="$repo/client"
nsh="${NSH:-${NSH_HOME:-$HOME/.nsh}/bin/nsh}"
proof="${PROOF:-$(mktemp -d "${TMPDIR:-/tmp}/product-shots.XXXXXX")}"
mkdir -p "$proof"; proof="$(cd "$proof" && pwd)"
port="${SHOTS_PORT:-8893}"
log() { echo "[$(date +%T)] product-shots: $*" >&2; }
die() { log "$*"; exit 1; }
[[ "$port" != 8790 && "$port" != 8789 && "$port" != 8788 ]] || die "8790 is the owner's dev server"

# convert SRC DEST WIDTH: a capture to the page's size and format (webp for the site, png for docs/assets).
convert() {
  python3 -I - "$1" "$2" "$3" <<'PY'
import os, sys
from PIL import Image
src, dest, width = sys.argv[1], sys.argv[2], int(sys.argv[3])
os.makedirs(os.path.dirname(dest), exist_ok=True)
im = Image.open(src).convert("RGB")
im = im.resize((width, round(im.height * width / im.width)), Image.LANCZOS)
if dest.endswith(".webp"):
    im.save(dest, "WEBP", quality=84, method=6)
else:
    im.save(dest, "PNG", optimize=True)
PY
}
record() { python3 -I "$here/manifest.py" record "$@"; }
# What each shot's scene renders now (client/ui/fixture/shotScenes.json): written before a lane records, so its pictures
# carry the fingerprint of the app they show.
scenes() { NSH="$nsh" python3 -I "$here/manifest.py" scenes >&2; }

# ---- android: the lane phone, the Mewla Dev app ---------------------------------------------------------------------
android_up() { # the lane phone ready for pictures: its helpers, its status bar, and everything put back at exit
  local S="${SERIAL:-emulator-5584}"
  phone="$client/scripts/phone.sh" dev=""   # global: the EXIT trap reads them
  export ANDROID_SERIAL="$S"
  cap() { adb exec-out screencap -p > "$proof/$1.png"; log "captured $1"; }
  # settle: until two captures a second apart are the same picture (an animation, a reload has ended), at most 25 s.
  settle() {
    local a b i; sleep "${1:-2}"
    for i in $(seq 1 25); do
      a=$(adb exec-out screencap -p | md5sum); sleep 1; b=$(adb exec-out screencap -p | md5sum)
      [[ "$a" == "$b" ]] && return 0
    done
    log "the screen did not settle in 25 s"
  }
  scheme() { adb shell cmd uimode night "$([[ $1 == dark ]] && echo yes || echo no)" >/dev/null; settle 3; }
  serve() { # serve ENTRY PORT: the Dev app loads ENTRY from this checkout
    [[ -n "$dev" ]] && kill "$dev" 2>/dev/null; dev=""
    (cd "$client/ui" && exec "$nsh" dev --release --server-only --port "$2" "$1") > "$proof/dev-$2.log" 2>&1 &
    dev=$!
    local i; for i in $(seq 1 120); do grep -q "dev server" "$proof/dev-$2.log" && break; sleep 1; done
    adb shell am start -a android.intent.action.VIEW -d "mewla-dev://start?server=ws://10.0.2.2:$2/ws" ai.mewla.preview.debug >/dev/null
    sleep 6
    adb shell input tap 894 1344   # "Load Mewla Dev from 10.0.2.2:PORT?" › Load (the Dev app's dialog on the 1080x2400 lane phone)
    settle 10
  }
  statusbar() { # a product picture's: 9:41, full battery, Wi-Fi, no notifications (System UI demo mode). Again after a new screen size: the icons double.
    adb shell 'settings put global sysui_demo_allowed 1; am broadcast -a com.android.systemui.demo -e command exit;
      am broadcast -a com.android.systemui.demo -e command enter;
      am broadcast -a com.android.systemui.demo -e command clock -e hhmm 0941;
      am broadcast -a com.android.systemui.demo -e command battery -e level 100 -e plugged false;
      am broadcast -a com.android.systemui.demo -e command network -e wifi show -e level 4 -e fully true -e mobile hide;
      am broadcast -a com.android.systemui.demo -e command notifications -e visible false' >/dev/null
  }
  both() { # both NAME: the screen as it is, light and dark
    scheme light; cap "$1-light"; scheme dark; cap "$1-dark"; scheme light
  }
  trap 'adb shell cmd uimode night no >/dev/null 2>&1; adb shell wm size reset >/dev/null 2>&1; adb shell wm density reset >/dev/null 2>&1;
        adb shell wm set-ignore-orientation-request false >/dev/null 2>&1; adb shell wm user-rotation free >/dev/null 2>&1;
        adb shell am broadcast -a com.android.systemui.demo -e command exit >/dev/null 2>&1; [[ -n "$dev" ]] && kill "$dev" 2>/dev/null;
        "$phone" down >/dev/null 2>&1 || true' EXIT
  "$phone" up
  statusbar
}

android_lane() {
  android_up
  if [[ "${1:-}" != first-run ]]; then
  # The real app as the snapshot opens it (App.tsx on the lane's test daemon): the header the fixture's must match.
  settle 3; both real-app
  adb shell wm size 2208x1840; adb shell wm density 420; settle 6; both real-app-fold
  adb shell wm size reset; adb shell wm density reset; settle 6
  serve fixture/FixtureApp.tsx "$port"
  both android-brain
  adb shell am start -a android.intent.action.VIEW -d "mewla://sessions" ai.mewla.preview.debug >/dev/null
  settle 3; both android-work
  adb shell input keyevent 4; settle 2
  # The foldable open: the same phone at an unfolded inner screen's size (2208x1840 at 420 dpi, 841x701 dp), the wide layout.
  adb shell wm size 2208x1840; adb shell wm density 420; settle 6
  both fold-brain
  adb shell wm size reset; adb shell wm density reset; settle 6
  fi
  serve fixture/FirstRunApp.tsx "$((port + 1))"
  both first-run-welcome
  serve fixture/FirstRunAskApp.tsx "$((port + 2))"
  both first-run-confirm

  local s
  for s in light dark; do
    convert "$proof/first-run-welcome-$s.png" "$repo/site/get/android/welcome-$s.webp" 540
    convert "$proof/first-run-confirm-$s.png" "$repo/site/get/android/confirm-$s.webp" 540
    local device="Android phone (lane AVD mewla-lane, API 35, 1080x2400 420 dpi)" host="Mewla Dev app (ai.mewla.preview.debug)"
    record --lane android --device "$device" --idiom phone --host "$host" --scene first-run --scheme "$s" --render "android-first-run-$s" "$repo/site/get/android/welcome-$s.webp"
    record --lane android --device "$device" --idiom phone --host "$host" --scene pair-ask --scheme "$s" --render "android-pair-ask-$s" "$repo/site/get/android/confirm-$s.webp"
    [[ "${1:-}" != first-run ]] || continue
    convert "$proof/android-work-$s.png" "$repo/site/shots/gallery/android-$s.webp" 720
    convert "$proof/fold-brain-$s.png" "$repo/site/shots/gallery/fold-$s.webp" 1440
    convert "$proof/android-brain-$s.png" "$repo/docs/assets/mewla-phone-$s.png" 720
    record --lane android --device "$device" --idiom phone --host "$host" --scene work --scheme "$s" --render "android-phone-work-$s" "$repo/site/shots/gallery/android-$s.webp"
    record --lane android --device "$device" --idiom phone --host "$host" --scene brain --scheme "$s" --render "android-phone-brain-$s" "$repo/docs/assets/mewla-phone-$s.png"
    record --lane android --device "Android foldable, open (lane AVD at 2208x1840 420 dpi)" --idiom "phone, wide" --host "$host" \
      --scene brain --scheme "$s" --render "android-fold-brain-$s" "$repo/site/shots/gallery/fold-$s.webp"
  done
  [[ "${1:-}" != first-run ]] || return 0
  # The header comparison: the real app | the fixture's Brain, per scheme.
  python3 -I - "$proof" <<'PY'
import sys, pathlib
from PIL import Image
d = pathlib.Path(sys.argv[1])
for real, shot in (("real-app", "android-brain"), ("real-app-fold", "fold-brain")):
    for s in ("light", "dark"):
        ims = [Image.open(d / f"{n}-{s}.png").convert("RGB") for n in (real, shot)]
        canvas = Image.new("RGB", (sum(i.width for i in ims) + 40, max(i.height for i in ims)), (128, 128, 128))
        canvas.paste(ims[0], (0, 0)); canvas.paste(ims[1], (ims[0].width + 40, 0))
        canvas.save(d / f"compare-{real}-vs-{shot}-{s}.png")
PY
}

# ---- play: the Android phone and tablets in Google Play's pictures ------------------------------------------------------
# The store scenes (client/ui/fixture/store) on the lane phone, each at three sizes: the phone itself, and the same panel
# made a 1920x1080 landscape tablet at 320 dpi (960x540 dp, 7") and 240 dpi (1280x720 dp, 10"), both in the wide layout.
# Into $proof/play/{phone,tablet7,tablet10}/NAME.png, for docs/internal/store-art/captures: look at each first. About 3 minutes.
play_lane() {
  local only=" ${*:-morning goal ask venues session} "
  mkdir -p "$proof/play/phone" "$proof/play/tablet7" "$proof/play/tablet10"
  android_up
  size() { # size phone|tablet7|tablet10
    if [[ $1 == phone ]]; then
      adb shell 'wm size reset; wm density reset; wm set-ignore-orientation-request false; wm user-rotation lock 0'
    else
      adb shell "wm size 1080x1920; wm density $([[ $1 == tablet7 ]] && echo 320 || echo 240); wm set-ignore-orientation-request true; wm user-rotation lock 1"
    fi
    sleep 2; statusbar; sleep 1
  }
  go() { adb shell am start -a android.intent.action.VIEW -d "mewla://$1" ai.mewla.preview.debug >/dev/null; sleep 2.5; }
  three() { # three NAME [tap the cat first]
    local at name="$1" cat=()
    for at in phone tablet7 tablet10; do
      size "$at"
      if [[ -n "${2:-}" ]]; then
        go brain
        case "$at" in phone) cat=(84 150) ;; tablet7) cat=(65 115) ;; tablet10) cat=(50 85) ;; esac
        adb shell input tap "${cat[@]}"; sleep 5   # a new screen size can drop the connection for a moment, and this page says so
      fi
      cap "play/$at/$name"
    done
    size phone
  }
  local entry
  for entry in Morning Goal Ask Venues Session; do
    [[ "$only" == *" ${entry,,} "* ]] || continue
    serve "fixture/store/${entry}App.tsx" "$port"
    case "$entry" in
      Session) go sessions/server; three session ;;
      Goal)
        three goal
        three computers cat
        go calendar; adb shell cmd uimode night yes >/dev/null; three calendar; adb shell cmd uimode night no >/dev/null ;;
      *) three "${entry,,}" ;;
    esac
  done
}

# ---- home: the homepage's pictures, on the lane phone --------------------------------------------------------------------
home_lane() {
  local only=" ${*:-day venues tickets ask computer} " row name entry height s
  android_up
  for row in day:Day:1290 venues:Venues:1440 tickets:Tickets:1130 ask:Ask:1540 computer:Goal:1500; do   # NAME:ENTRY:HEIGHT kept, of 2400
    IFS=: read -r name entry height <<< "$row"
    [[ "$only" == *" $name "* ]] || continue
    serve "fixture/store/${entry}App.tsx" "$port"
    if [[ $name == computer ]]; then adb shell input tap 84 150; settle 3; fi   # the cat
    both "home-$name"
    for s in light dark; do
      python3 -I - "$proof/home-$name-$s.png" "$proof/home-$name-$s-cut.png" "$height" <<'PY'
import sys
from PIL import Image
im = Image.open(sys.argv[1]).convert("RGB")
im.crop((0, 0, im.width, int(sys.argv[3]))).save(sys.argv[2])
PY
      convert "$proof/home-$name-$s-cut.png" "$repo/site/shots/home/$name-$s.webp" 720
      record --lane android --device "Android phone (lane AVD mewla-lane, API 35, 1080x2400 420 dpi)" --idiom phone \
        --host "Mewla Dev app (ai.mewla.preview.debug)" --scene "$name" --scheme "$s" --render "android-phone-$name-$s" "$repo/site/shots/home/$name-$s.webp"
    done
  done
}

# ---- ios: NSH's iOS development host in the simulator (a Mac) ------------------------------------------------------------
ios_lane() {
  [[ "$(uname -s)" == Darwin ]] || die "ios: run it on a Mac with Xcode's iOS simulator"
  local name="${IOS_DEVICE:-iPhone 17}" udid
  udid=$(xcrun simctl list devices available -j | python3 -I -c 'import json,sys
name = sys.argv[1]
for runtime, devices in sorted(json.load(sys.stdin)["devices"].items(), reverse=True):
    for d in devices:
        if d["name"] == name:
            print(d["udid"]); sys.exit(0)
sys.exit(1)' "$name") || die "no simulator named $name"
  xcrun simctl boot "$udid" 2>/dev/null || true
  xcrun simctl bootstatus "$udid" -b >/dev/null
  xcrun simctl status_bar "$udid" override --time 9:41 --dataNetwork wifi --wifiMode active --wifiBars 3 --cellularMode notSupported \
    --batteryState discharging --batteryLevel 100
  xcrun simctl ui "$udid" appearance light
  # client/ui/fixture/ProductShots.test.tsx opens the fixture with a phone host, waits for the capsule header connected, writes
  # ios-ready.png here and holds still 40 s while this shell shoots the simulator's screen (status bar and all).
  rm -f "$proof/ios-ready.png"
  (cd "$proof" && "$nsh" test --target ios --device "$udid" "$client/ui/fixture/ProductShots.test.tsx") > "$proof/ios-test.log" 2>&1 &
  local test=$! i
  for i in $(seq 1 300); do [[ -f "$proof/ios-ready.png" ]] && break; kill -0 "$test" 2>/dev/null || break; sleep 1; done
  [[ -f "$proof/ios-ready.png" ]] || { cat "$proof/ios-test.log" >&2; die "ios: the app did not show the capsule header, connected"; }
  sleep 1
  xcrun simctl io "$udid" screenshot "$proof/iphone-brain-light.png" >/dev/null
  xcrun simctl ui "$udid" appearance dark; sleep 4
  xcrun simctl io "$udid" screenshot "$proof/iphone-brain-dark.png" >/dev/null
  xcrun simctl ui "$udid" appearance light
  wait "$test" || true
  xcrun simctl status_bar "$udid" clear
  local s
  for s in light dark; do
    convert "$proof/iphone-brain-$s.png" "$repo/site/shots/gallery/iphone-$s.webp" 720
    record --lane ios --device "$name (iOS simulator)" --idiom phone --host "NSH iOS development host (nsh test --target ios)" \
      --scene brain --scheme "$s" --render "ios-phone-brain-$s" "$repo/site/shots/gallery/iphone-$s.webp"
  done
}

# ---- appstore: the App Store's 6.9" iPhone set (a Mac) -------------------------------------------------------------------
# Raw simulator captures of client/ui/fixture/store/StoreShots.test.tsx's scenes, light, at the simulator's own size
# (iPhone 17 Pro Max: 1320x2868), into $proof/appstore/NAME.png.
appstore_lane() {
  [[ "$(uname -s)" == Darwin ]] || die "appstore: run it on a Mac with Xcode's iOS simulator"
  local name="${IOS_DEVICE:-iPhone 17 Pro Max}" udid
  udid=$(xcrun simctl list devices available -j | python3 -I -c 'import json,sys
name = sys.argv[1]
for runtime, devices in sorted(json.load(sys.stdin)["devices"].items(), reverse=True):
    for d in devices:
        if d["name"] == name:
            print(d["udid"]); sys.exit(0)
sys.exit(1)' "$name") || die "no simulator named $name"
  xcrun simctl boot "$udid" 2>/dev/null || true
  xcrun simctl bootstatus "$udid" -b >/dev/null
  xcrun simctl status_bar "$udid" override --time 9:41 --dataNetwork wifi --wifiMode active --wifiBars 3 --cellularMode notSupported \
    --batteryState discharging --batteryLevel 100
  xcrun simctl ui "$udid" appearance light
  mkdir -p "$proof/appstore"
  rm -f "$proof"/store-*.ready.png
  # The app's zone is UTC, as the engine's own formatting has it here: the Calendar's times then agree with the 9:41 above them.
  (cd "$proof" && SIMCTL_CHILD_TZ=UTC "$nsh" test --target ios --device "$udid" "$client/ui/fixture/store/StoreShots.test.tsx") > "$proof/appstore-test.log" 2>&1 &
  local test=$! scene i
  for scene in morning goal work computers calendar session ask venues; do   # StoreShots.test.tsx's order
    for i in $(seq 1 1500); do [[ -f "$proof/store-$scene.ready.png" ]] && break; kill -0 "$test" 2>/dev/null || break; sleep 0.2; done
    [[ -f "$proof/store-$scene.ready.png" ]] || { cat "$proof/appstore-test.log" >&2; die "appstore: scene $scene did not open"; }
    # The Calendar is the set's one dark picture (the cat asleep on the moon).
    [[ "$scene" != calendar ]] || { xcrun simctl ui "$udid" appearance dark; sleep 1.5; }
    sleep 0.5
    xcrun simctl io "$udid" screenshot "$proof/appstore/$scene.png" >/dev/null
    [[ "$scene" != calendar ]] || xcrun simctl ui "$udid" appearance light
    log "appstore: $scene"
  done
  wait "$test" || { cat "$proof/appstore-test.log" >&2; die "appstore: the scenes test failed"; }
  xcrun simctl status_bar "$udid" clear
}

# ---- web-phone: Mewla web in a phone's browser (the phone's layout, no Mac needed) ---------------------------------------
web_phone_lane() {
  # Playwright as the terminal corpus pins and caches it (scripts/terminal-corpus/run.sh): never in the repository.
  local cache="${CORPUS_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/mewla/terminal-corpus}" version core
  version="$(tr -d '[:space:]' < "$repo/scripts/terminal-corpus/playwright-version.txt")"
  mkdir -p "$cache"
  if [[ "$(python3 -I -c 'import json,sys;print(json.load(open(sys.argv[1])).get("version",""))' "$cache/node_modules/playwright-core/package.json" 2>/dev/null || true)" != "$version" ]]; then
    [[ -f "$cache/package.json" ]] || echo '{"private":true}' > "$cache/package.json"
    (cd "$cache" && timeout 300 bun add "playwright-core@$version" > /dev/null)
  fi
  core="$cache/node_modules/playwright-core"
  export PLAYWRIGHT_BROWSERS_PATH="${PLAYWRIGHT_BROWSERS_PATH:-$cache/browsers}"
  compgen -G "$PLAYWRIGHT_BROWSERS_PATH/chromium-*/INSTALLATION_COMPLETE" > /dev/null || timeout 600 bun "$core/cli.js" install chromium >&2
  local p=$((port + 3))
  (cd "$client/ui" && exec "$nsh" dev --release --server-only --host 127.0.0.1 --port "$p" fixture/FixtureApp.tsx) > "$proof/dev-$p.log" 2>&1 &
  web_dev=$!   # global: the EXIT trap reads it
  trap 'kill "$web_dev" 2>/dev/null || true' EXIT
  local i; for i in $(seq 1 120); do grep -q "dev server" "$proof/dev-$p.log" && break; sleep 1; done
  node "$here/web-phone.mjs" "$core" "http://127.0.0.1:$p/" "$proof" 393 852
  local s
  for s in light dark; do
    convert "$proof/web-phone-brain-$s.png" "$repo/site/shots/gallery/iphone-$s.webp" 720
    record --lane web-phone --device "phone browser 393x852 @3x (Playwright Chromium, touch)" --idiom phone \
      --host "Mewla web (NSH web runtime, phone idiom)" --scene brain --scheme "$s" --render "web-phone-brain-$s" \
      "$repo/site/shots/gallery/iphone-$s.webp"
  done
}

# ---- web: the desktop idiom in headless Chrome ---------------------------------------------------------------------------
web_lane() {
  local browser="${BROWSER:-}" c
  for c in google-chrome-stable google-chrome chromium chromium-browser microsoft-edge; do [[ -n "$browser" ]] || browser="$(command -v "$c" || true)"; done
  [[ -n "$browser" ]] || die "web: no Chrome, Edge or Chromium (BROWSER=/path)"
  local steps
  read -r -d '' steps <<JS || true
await app.waitFor("id:work-card", { timeout: 30000 });
// Brain's thread at its end, as the app opens it: a thread still loading can be left at its top, so its jump control takes it down.
const toEnd = async () => {
  await app.wait(1200);
  for (let i = 0; i < 5; i++) {
    const jump = app.shows("id:jump-latest") ? "id:jump-latest" : app.shows("id:jump-requests") ? "id:jump-requests" : null;
    if (!jump) return;
    await app.press(jump); await app.wait(1200);
  }
};
for (const [w, h, name] of [[1600, 1060, "web-brain"], [1600, 1000, "web-brain-readme"]]) {
  for (const scheme of ["light", "dark"]) {
    await app.setViewport(w, h); await app.setColorScheme(scheme); await toEnd();
    await app.screenshot("$proof/" + name + "-" + scheme + ".png");
  }
}
JS
  (cd "$client/ui" && printf '%s\n' "$steps" | "$nsh" test --target web --browser "$browser" fixture/FixtureApp.tsx) 2>&1 | grep -v -E '^\[[0-9]+:[0-9]+:' >&2
  local s
  for s in light dark; do
    convert "$proof/web-brain-$s.png" "$repo/site/shots/gallery/web-$s.webp" 1600
    convert "$proof/web-brain-readme-$s.png" "$repo/docs/assets/mewla-brain-wide-$s.png" 1600
    record --lane web --device "desktop browser 1600x1060 (headless Chrome)" --idiom desktop --host "NSH web host (nsh test --target web)" \
      --scene brain --scheme "$s" "$repo/site/shots/gallery/web-$s.webp"
    record --lane web --device "desktop browser 1600x1000 (headless Chrome)" --idiom desktop --host "NSH web host (nsh test --target web)" \
      --scene brain --scheme "$s" "$repo/docs/assets/mewla-brain-wide-$s.png"
  done
}

case "${1:-}" in
  android) scenes; android_lane "${2:-}" ;;
  ios) scenes; ios_lane ;;
  appstore) appstore_lane ;;
  play) shift; play_lane "$@" ;;
  home) shift; scenes; home_lane "$@" ;;
  web) web_lane ;;
  web-phone) scenes; web_phone_lane ;;
  scenes) scenes ;;
  check) exec python3 -I "$here/manifest.py" check ;;
  -h|--help|"") sed -n 2,47p "$0"; exit 0 ;;
  *) die "unknown lane $1 (android, ios, appstore, play, home, web-phone, web, scenes, check)" ;;
esac
log "done; captures in $proof"

#!/usr/bin/env bash
# OTA updates on a phone, end to end (docs/ci-release.md#ota-updates): a Release build with throwaway keys and a feed on
# this computer's loopback takes a newer package, goes back from one that throws at load and does not fetch it again,
# never asks for another native key's feed, gives a trial cut short one more try, takes over in place when the app comes
# back from the background (and goes back in place from one that throws), and refuses a package signed by another root. Run it after a change to the update path or a new NSH.
#
#   ota-proof.sh make DIR                 the keys, the app's nsh-updater.json (DIR/nsh-updater.json) and the packages (PLATFORM=android|ios)
#   ota-proof.sh build DIR                the app with that nsh-updater.json; prints its path (PLATFORM; ios: SIM; android: PROOF_ABI, x86_64)
#   ota-proof.sh walk DIR APP             install it and walk every case; pictures and logs in DIR/out (ios: SIM; android: ANDROID_SERIAL)
#
# Which code runs is what it says itself: each proof package asks the loopback server for /ran/<name> as it loads. What was
# fetched is the server's access log. No release key is read: the keys are made here and removed at the end of `make`.
set -euo pipefail
repo="$(cd "$(dirname "$0")/../.." && pwd)"
nsh="${NSH:-${NSH_HOME:-$HOME/.nsh}/bin/nsh}"
port="${PROOF_PORT:-8797}"
away_s="${AWAY_S:-4}"
platform="${PLATFORM:?PLATFORM=android or ios}"
verb="${1:?make, build or walk}"
dir="$(mkdir -p "${2:?a directory}" && cd "$2" && pwd)"
feed="ota-$platform-$(python3 "$repo/scripts/lib/ota.py" key "$platform")"
other="ota-$platform-000000000000"
out="$dir/out"

say() { echo "[$(date +%T)] $*"; }
die() { say "FAIL: $*" >&2; exit 1; }

# ---- the keys, the config, the packages ----------------------------------------------------------------------

# package NAME BUILD FEED CODE: DIR/offers/NAME, a feed's files: client/ui with its headline and CODE at the end of App.tsx.
package() {
  local name="$1" build="$2" at="$3" code="$4" src="$dir/src/$1" offer="$dir/offers/$1" signer="${5:-release}" root="${6:-root}"
  mkdir -p "$src" "$offer" "$dir/entry/$name"
  (cd "$repo" && git ls-files -z --cached --others --exclude-standard client/ui client/core | tar --null -T - -cf -) | tar -xf - -C "$src"
  [[ ! -d "$repo/node_modules" ]] || ln -s "$repo/node_modules" "$src/node_modules"
  python3 - "$src/client/core/onboarding.ts" "$name" <<'PY'
import re, sys
path, name = sys.argv[1:]
text = open(path, encoding="utf-8").read()
text, n = re.subn(r'(WELCOME_TITLE = )"[^"]*"', rf'\1"Updated over the air: {name}"', text)
assert n == 1, "no WELCOME_TITLE"
open(path, "w", encoding="utf-8").write(text)
PY
  # A look elsewhere of a minute is `AWAY_S` here.
  python3 - "$src/client/core/update/packageUpdate.ts" "$away_s" <<'PY'
import re, sys
path, away = sys.argv[1:]
text = open(path, encoding="utf-8").read()
text, n = re.subn(r"(AWAY_BEFORE_RESTART_MS = )[^;]+;", rf"\g<1>{int(away) * 1000};", text)
assert n == 1, "no AWAY_BEFORE_RESTART_MS"
open(path, "w", encoding="utf-8").write(text)
PY
  # The app reads its version from its nsh.json; the early feed's say so in it.
  local version="0.0.$build"; [[ "$at" != *-early ]] || version="0.0.1-early.$((build % 100))"
  python3 - "$src/client/ui/nsh.json" "$version" <<'PY'
import json, sys
path, version = sys.argv[1:]
manifest = json.load(open(path, encoding="utf-8"))
json.dump({**manifest, "version": version}, open(path, "w", encoding="utf-8"))
PY
  printf '\nvoid fetch("http://127.0.0.1:%s/ran/%s").catch(() => {});\n%s\n' "$port" "$name" "$code" >> "$src/client/ui/App.tsx"
  "$nsh" publish --key "$keys/$signer.secret" --cert "$keys/$signer.cert" --app-version "$version" --build "$build" \
    --source-map none -o "$offer/$name.nshpkg" "$src/client/ui"
  # `nsh update-manifest` checks the package against the roots it is given, so a forged one is given its own.
  updater "$at" "$version" "$build" "$root" > "$dir/entry/$name/config.json"
  python3 - "$dir/entry/$name" <<'PY'
import json, pathlib, sys
entry = pathlib.Path(sys.argv[1])
c = json.loads((entry / "config.json").read_text())
app = {k: c.pop(k) for k in ("id", "name", "version", "build")}
(entry / "nsh.json").write_text(json.dumps({**app, "updater": c}))
(entry / "App.tsx").write_text("export default function App() { return null; }\n")
PY
  "$nsh" update-manifest --entry "$dir/entry/$name" --package "$offer/$name.nshpkg" --key "$keys/update.secret" \
    --base-url "http://127.0.0.1:$port/$at" --out "$offer"
}

# updater FEED VERSION BUILD [ROOT]: nsh-updater.json as the app's build writes it, with the proof's feed and keys.
updater() {
  python3 - "$repo" "$platform" "http://127.0.0.1:$port/$1/latest.json" "$2" "$3" "$keys/update.pub" "$keys/${4:-root}.pub" <<'PY'
import json, pathlib, sys
repo, platform, url, version, build, update, root = sys.argv[1:]
sys.path.insert(0, repo + "/scripts/lib")
import ota
config = ota.config(platform, root=pathlib.Path(repo))
config["url"] = url
config["publicKey"] = pathlib.Path(update).read_text().strip()
config["packages"]["roots"] = [pathlib.Path(root).read_text().strip()]
if version:
    config.update(version=version, build=int(build))
print(json.dumps(config))
PY
}

make_all() {
  [[ ! -e "$dir/offers" ]] || die "$dir holds a proof already: give an empty directory"
  keys="$(mktemp -d)"
  trap 'rm -rf "${keys:?}"' EXIT
  local id shipped name
  id="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["id"])' "$repo/client/ui/nsh.json")"
  (
    cd "$keys"
    for name in root release update otherroot other; do "$nsh" keygen "$name" > /dev/null; done
    "$nsh" certify --root root.secret --key release.pub --apps "$id" --days 2 -o release.cert > /dev/null
    "$nsh" certify --root otherroot.secret --key other.pub --apps "$id" --days 2 -o other.cert > /dev/null
  )
  updater "$feed" "" "" > "$dir/nsh-updater.json"
  shipped="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["build"])' "$dir/nsh-updater.json")"
  # Independent builds: together, each with its own log.
  local pids=()
  package one $((shipped + 1)) "$feed" "" > "$dir/one.log" 2>&1 & pids+=($!)
  package broken $((shipped + 2)) "$feed" 'throw new Error("ota-proof: this package does not load");' > "$dir/broken.log" 2>&1 & pids+=($!)
  package elsewhere $((shipped + 3)) "$other" "" > "$dir/elsewhere.log" 2>&1 & pids+=($!)
  package three $((shipped + 4)) "$feed" "" > "$dir/three.log" 2>&1 & pids+=($!)
  package four $((shipped + 5)) "$feed" "" > "$dir/four.log" 2>&1 & pids+=($!)
  package five $((shipped + 6)) "$feed" "" > "$dir/five.log" 2>&1 & pids+=($!)
  package torn $((shipped + 7)) "$feed" 'throw new Error("ota-proof: this package does not load");' > "$dir/torn.log" 2>&1 & pids+=($!)
  package forged $((shipped + 8)) "$feed" "" other otherroot > "$dir/forged.log" 2>&1 & pids+=($!)
  if [[ "$platform" == android ]]; then
    # Settings > Labs > Early updates, on and off, as the switch does it (client/ui/more/settings/Settings.tsx).
    local use='import { keepEarlyUpdates as proofKeep } from "./update/early"; import { earlyUpdatesChanged as proofChanged } from "./update/packageUpdate";'
    package six $((shipped + 9)) "$feed" "$use void proofKeep(true).then(() => proofChanged(true));" > "$dir/six.log" 2>&1 & pids+=($!)
    package ahead $((shipped + 10)) "$feed-early" "$use setTimeout(() => void proofKeep(false).then(() => proofChanged(false)), 13_000);" > "$dir/ahead.log" 2>&1 & pids+=($!)
  fi
  local pid failed=0
  for pid in "${pids[@]}"; do wait "$pid" || failed=1; done
  ((failed == 0)) || { tail -n 5 "$dir"/*.log >&2; die "a package was not made"; }
  rm -rf "${dir:?}/src"
  ls -l "$dir"/offers/*/*.nshpkg
}

# ---- the app ------------------------------------------------------------------------------------------------

build() {
  if [[ "$platform" == ios ]]; then
    (cd "$repo/client/ios" && xcodebuild build -project Mewla.xcodeproj -scheme Mewla -configuration Release -destination "id=${SIM:?a simulator}" \
      -derivedDataPath "$dir/dd" CODE_SIGN_STYLE=Manual CODE_SIGN_IDENTITY=- DEVELOPMENT_TEAM= MEWLA_OTA_CONFIG="$dir/nsh-updater.json") > "$dir/build.log" 2>&1 || {
      grep -E -A3 "error:|Undefined symbols|ld: " "$dir/build.log" | head -60 >&2; die "xcodebuild (see $dir/build.log)"; }
    echo "$dir/dd/Build/Products/Release-iphonesimulator/Mewla.app"
  else
    (cd "$repo/client/android" && ./gradlew --no-daemon --console=plain assemblePreviewRelease -Pmewla.abis="${PROOF_ABI:-x86_64}" -Pmewla.otaConfig="$dir/nsh-updater.json") \
      > "$dir/build.log" 2>&1 || { tail -40 "$dir/build.log" >&2; die "gradle (see $dir/build.log)"; }
    ls "$repo"/client/android/app/build/outputs/apk/preview/release/*.apk
  fi
}

# ---- the phone ----------------------------------------------------------------------------------------------

if [[ "$platform" == ios ]]; then
  app=ai.mewla
  phone_install() { xcrun simctl uninstall "$SIM" "$app" 2>/dev/null || true; xcrun simctl install "$SIM" "$1"; }
  phone_start() { xcrun simctl launch --terminate-running-process "$SIM" "$app" > /dev/null; }
  phone_stop() { xcrun simctl terminate "$SIM" "$app" 2>/dev/null || true; }
  # Another app in front, then this one again, as a person looks elsewhere and comes back.
  phone_leave() { xcrun simctl launch "$SIM" com.apple.Preferences > /dev/null; }
  phone_back() { xcrun simctl launch "$SIM" "$app" > /dev/null; }
  phone_pid() { xcrun simctl spawn "$SIM" launchctl list | awk -v app="UIKitApplication:$app[" 'index($3, app) == 1 { print $1 }'; }
  # NSH's reload removes every old view on iOS, and simctl reads no accessibility tree.
  phone_nodes() { echo 0; }
  phone_shot() { sleep 2; xcrun simctl io "$SIM" screenshot "$out/$1.png" > /dev/null 2>&1; }
  packages() { ls "$(xcrun simctl get_app_container "$SIM" "$app" data)/Library/Application Support/nsh/com.daoleno.mewla/updates" 2>/dev/null || true; }
  phone_log() { xcrun simctl spawn "$SIM" log show --last 5m --style compact --predicate 'process == "Mewla" AND (eventMessage CONTAINS "Mewla:" OR eventMessage CONTAINS "updates:" OR eventMessage CONTAINS "[ota]")' > "$out/phone.log" 2>/dev/null || true; }
else
  app=ai.mewla.preview
  phone_install() { adb root > /dev/null; adb wait-for-device; adb reverse "tcp:$port" "tcp:$port" > /dev/null; adb uninstall "$app" > /dev/null 2>&1 || true; adb install "$1" > /dev/null; adb logcat -c; }
  phone_start() { phone_stop; adb shell am start -W -n "$app/com.daoleno.mewla.MainActivity" > /dev/null; }
  phone_stop() { adb shell am force-stop "$app"; }
  phone_leave() { adb shell input keyevent HOME; }
  phone_back() { adb shell am start -W -n "$app/com.daoleno.mewla.MainActivity" > /dev/null; }
  phone_pid() { adb shell pidof "$app" | tr -d '\r'; }
  # What a screen reader finds: the old screen must be gone from it after a restart in place, though it shows either way.
  phone_nodes() {
    local file=/data/local/tmp/ota-proof.xml found
    for _ in 1 2 3 4 5; do
      adb shell rm -f "$file" < /dev/null
      adb shell uiautomator dump "$file" > /dev/null 2>&1 < /dev/null || true
      found="$(adb shell cat "$file" 2>/dev/null < /dev/null | grep -o "<node " | wc -l || true)"
      ((found > 0)) && { echo "$found"; return; }
      sleep 1
    done
    echo "unreadable"
  }
  phone_shot() { adb exec-out screencap -p > "$out/$1.png"; }
  packages() { adb shell ls "/data/data/$app/files/nsh/com.daoleno.mewla/updates" 2>/dev/null | tr -d '\r' || true; }
  phone_log() { adb logcat -d | grep -iE "mewla|updates:|\[ota\]|nsh" > "$out/phone.log" || true; }
fi

# ---- the walk -----------------------------------------------------------------------------------------------

asked() { grep -c "GET $1 " "$out/access.log" || true; }
has() { packages | grep -qx "$1"; }
# within SECS WHAT COMMAND..: waits for it.
within() {
  local until=$((SECONDS + $1)) what="$2"
  shift 2
  until "$@"; do
    ((SECONDS < until)) || { phone_shot failed || true; phone_log; tail -20 "$out/access.log" >&2; packages >&2; die "$what"; }
    sleep 0.5
  done
  say "ok: $what"
}
more_than() { (($(asked "$1") > $2)); }
gone() { ! has "$1"; }
offer() { mkdir -p "$dir/feed/$2"; cp "$dir/offers/$1/"* "$dir/feed/$2/"; say "the feed $2 offers $1"; }
# Starts the app and waits until it has looked at its feed, which is after it settled what came of the last package.
start_and_look() {
  local before; before=$(asked "/$feed/latest.json")
  phone_start
  within 40 "$1" more_than "/$feed/latest.json" "$before"
}
# NAME's code ran in this start and nothing after it.
last_ran() { [[ "$(grep -oE "GET /ran/[a-z]+" "$out/access.log" | tail -1)" == "GET /ran/$1" ]]; }

# Early updates turned on by package six and off again by the early package itself, 13 s after it started.
early_walk() {
  local pid before
  [[ "$(grep -c "$feed-early" "$out/access.log" || true)" == 0 ]] || die "the early feed was read before it was chosen"
  offer ahead "$feed-early"
  offer six "$feed"
  start_and_look "a package that turns early updates on"
  within 40 "waits" has next.nshpkg
  phone_start
  within 30 "and runs" more_than /ran/six 0
  within 40 "the early feed is read and its package waits" more_than "/$feed-early/ahead.nshpkg" 0
  within 40 "after the running one's trial" gone trying.nshpkg
  within 40 "early package on disk" has next.nshpkg
  pid="$(phone_pid)"
  phone_leave; sleep "$((away_s + 1))"; phone_back
  within 20 "back from another app, the early package runs" more_than /ran/ahead 0
  sleep 4; phone_shot 7-early
  before=$(asked "/$feed/latest.json")
  within 40 "early updates off: every package goes" gone current.nshpkg
  within 40 "the app's own code looks at the released feed" more_than "/$feed/latest.json" "$before"
  phone_shot 8-released-line
  [[ "$(phone_pid)" == "$pid" ]] || die "the app was started anew"
  before="$(asked "/$feed-early/latest.json")"
  within 40 "and takes the released package" has next.nshpkg
  [[ "$(asked "/$feed-early/latest.json")" == "$before" ]] || die "the early feed was still read"
  # The app's own code with a package waiting, as at the first start.
  [[ "$(phone_nodes)" == "$own_nodes" ]] || die "back on the released line a screen reader finds $(phone_nodes) views, at the first start $own_nodes"
  say "ok: back on the released line in the same process, the same $own_nodes views for a screen reader"
}

walk() {
  local start=$SECONDS before
  mkdir -p "$out" "$dir/feed/$feed"
  : > "$out/access.log"; : > "$out/phone.log"
  # Not `python3 -m http.server`: it looks its own address up by name before it listens, which a CI Mac can take
  # longer over than any wait here.
  python3 -I - "$dir/feed" "$port" > /dev/null 2> "$out/access.log" <<'PY' &
import functools, http.server, socketserver, sys
class Feed(http.server.ThreadingHTTPServer):
    server_name = "127.0.0.1"
    def server_bind(self):
        socketserver.TCPServer.server_bind(self)
        self.server_port = self.server_address[1]
class Files(http.server.SimpleHTTPRequestHandler):
    # Asked every time, as GitHub's feed is (its answer is a `no-cache` redirect). With only a Last-Modified an iPhone keeps
    # the feed for a tenth of its age, and a start within those seconds takes its own copy: nothing here saw it look.
    def end_headers(self):
        self.send_header("Cache-Control", "no-cache")
        super().end_headers()
handler = functools.partial(Files, directory=sys.argv[1])
Feed(("127.0.0.1", int(sys.argv[2])), handler).serve_forever()
PY
  server=$!
  trap 'kill "$server" 2>/dev/null || true' EXIT
  within 60 "the feed answers" curl -s -m 5 -o /dev/null "http://127.0.0.1:$port/"
  phone_install "$1"

  offer one "$feed"
  start_and_look "the app looks at its own feed"
  within 40 "it downloads package one" has next.nshpkg
  phone_shot 1-shipped
  [[ "$platform" == ios ]] || own_nodes="$(phone_nodes)"
  phone_start
  within 30 "package one runs from the next start" more_than /ran/one 0
  within 40 "and is installed after its trial" has current.nshpkg
  phone_shot 2-one

  offer broken "$feed"
  start_and_look "the app finds the broken package"
  within 40 "and downloads it" has next.nshpkg
  before=$(asked /ran/one)
  start_and_look "the broken package does not load: the app starts again on the code before it"
  within 20 "which is package one, in the same start" more_than /ran/one "$before"
  phone_shot 3-back-on-one
  start_and_look "a second start"
  start_and_look "and a third"
  sleep 3
  [[ "$(asked "/$feed/broken.nshpkg")" == 1 ]] || die "the broken package was fetched $(asked "/$feed/broken.nshpkg") times"
  gone next.nshpkg || die "the broken package waits again"
  say "ok: the broken package was fetched once in all"

  offer elsewhere "$other"
  start_and_look "a newer package is in another native key's feed"
  sleep 3
  [[ "$(grep -c "$other" "$out/access.log" || true)" == 0 ]] || die "the app asked for another native key's feed"
  last_ran one || die "it runs something else"
  say "ok: the app never asks for it"

  offer three "$feed"
  start_and_look "the release after the broken one is offered"
  within 40 "and downloaded" has next.nshpkg
  phone_start
  within 30 "package three runs" more_than /ran/three 0
  phone_stop
  start_and_look "closed within its trial, the app is back on package one"
  last_ran one || die "it runs something else"
  within 40 "and gets package three once more" has next.nshpkg
  phone_start
  within 30 "it runs again" more_than /ran/three 1
  within 40 "and is on trial or installed" gone next.nshpkg
  within 40 "installed after its trial" gone trying.nshpkg
  phone_shot 4-three

  offer four "$feed"
  start_and_look "a newer package is offered while package three runs"
  within 40 "and waits" has next.nshpkg
  local pid; pid="$(phone_pid)"
  [[ -n "$pid" ]] || die "no process of the app"
  # Offered while the person is away: what waits runs on their return, and finds this one itself.
  phone_leave
  offer five "$feed"
  sleep "$((away_s + 1))"
  phone_back
  within 20 "back from another app, package four runs" more_than /ran/four 0
  within 40 "finds package five while on its own trial" has next.nshpkg
  [[ "$(asked /ran/five)" == 0 ]] || die "package five ran over the trial"
  within 40 "and is installed after it" gone trying.nshpkg
  phone_shot 5-four
  phone_leave; sleep "$((away_s + 1))"; phone_back
  within 20 "back again, package five runs" more_than /ran/five 0
  within 40 "installed after its trial" gone trying.nshpkg
  [[ "$(phone_pid)" == "$pid" ]] || die "the app was started anew ($pid, now $(phone_pid))"
  say "ok: both in the same process, $pid"
  local nodes cold; nodes="$(phone_nodes)"

  offer torn "$feed"
  start_and_look "a package that does not load is offered"
  within 40 "and waits" has next.nshpkg
  # The same screen of the same package, from a cold start.
  cold="$(phone_nodes)"
  [[ "$nodes" == "$cold" && "$cold" != unreadable ]] || die "after two restarts in place a screen reader finds $nodes views, after a cold start $cold"
  say "ok: a screen reader finds the same $cold views after two restarts in place as after a cold start"
  pid="$(phone_pid)"; before=$(asked /ran/five)
  phone_leave; sleep "$((away_s + 1))"; phone_back
  within 20 "back from another app, it does not load and package five is back" more_than /ran/five "$before"
  [[ "$(phone_pid)" == "$pid" ]] || die "the app was started anew"
  sleep 1
  nodes="$(phone_nodes)"
  [[ "$nodes" == "$cold" ]] || die "after going back in place a screen reader finds $nodes views, not $cold"
  phone_shot 6-back-on-five

  offer forged "$feed"
  start_and_look "a package signed by another root is offered"
  within 40 "it is fetched" more_than "/$feed/forged.nshpkg" 0
  sleep 2
  gone next.nshpkg || die "it was accepted"
  start_and_look "the next start"
  last_ran five || die "it runs something else"
  say "ok: it is refused, and package five runs"

  if [[ "$platform" == android ]]; then early_walk; fi

  phone_stop
  phone_log
  packages > "$out/packages.txt"
  [[ "$(asked /ran/forged)$(asked /ran/elsewhere)" == 00 ]] || die "a package that may not run did"
  say "PASS in $((SECONDS - start)) s: $out"
}

case "$verb" in
  make) make_all ;;
  build) build ;;
  walk) walk "${3:?the app}" ;;
  *) die "make, build or walk" ;;
esac

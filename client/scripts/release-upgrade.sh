#!/usr/bin/env bash
# The release upgrade check on an Android emulator that is already booted (adb sees one device): what a
# person on the previous release gets when they install this one. The two APKs name their own packages
# (aapt2), and what the person gets depends on them:
#   same package (every release after the move to ai.mewla): the app installs over the old one.
#     1. the previous release's app (OLD_APK) pairs with the previous release's daemon (MEWLA) and keeps a
#        typed draft in Brain's composer;
#     2. this release's app (NEW_APK, same signing key, a higher versionCode) installs over it with
#        `install -r`;
#     3. it opens without pairing, shows the computer Connected, signs in with the same device key (the
#        daemon lists one device, seen again after the upgrade) and holds the draft, in the UI and in storage;
#   another package (the first ai.mewla release over com.daoleno.mewla, 0.4.58 and older): nothing can
#   update across, so the old app stays and the new one is a second app. The old app's pointer to it (a
#   card and a Settings row, core/update/moved.ts) is dormant until site/get/moved.json says the download is
#   real, and reads the live mewla.ai: its logic is core's unit test, not this script's.
#     1. as above;
#     2. NEW_APK installs beside the old app (`adb install`, no -r) and the old app is left as it was;
#     3. the new app is not paired: it pairs once, by a link of the same daemon, and shows the computer
#        Connected; the daemon lists the old device and a second one;
#     3b. the old app still holds its pairing and its draft (the person removes it when they choose);
#   4. the new app's scanner runs in this release build: the camera prompt, then the camera looking for a code.
# upgrade.yml runs it on main's schedule, from the latest release. Inputs: OLD_APK, NEW_APK, MEWLA (daemon
# binary), OUT (evidence directory); MEWLA_UPGRADE_SAME_VERSION_OK=1 accepts an equal versionCode (a
# build-only candidate; same-package only). Exit 0 only if all of it holds.
set -euo pipefail
: "${OLD_APK:?}" "${NEW_APK:?}" "${MEWLA:?}" "${OUT:?}"
# The packages the two APKs say they are: a hard-coded one is what made this check die silently when the
# previous release was another package than main's (the install said Success, then the old package had no
# versionCode to read).
aapt2="$(command -v aapt2 || find "${ANDROID_HOME:-${ANDROID_SDK_ROOT:-/nonexistent}}/build-tools" -type f -name aapt2 2>/dev/null | sort -V | tail -1)"
[[ -n "$aapt2" ]] || { echo "aapt2 not found: Android build-tools are needed to read the APKs' packages" >&2; exit 2; }
OLD_PKG="$("$aapt2" dump packagename "$OLD_APK")"
NEW_PKG="$("$aapt2" dump packagename "$NEW_APK")"
[[ -n "$OLD_PKG" && -n "$NEW_PKG" ]] || { echo "could not read the package of $OLD_APK or $NEW_APK" >&2; exit 2; }
moved=0
[[ "$OLD_PKG" == "$NEW_PKG" ]] || moved=1
PKG="$OLD_PKG" # the app under test: the old one until the new one is installed over it (same package) or beside it
PORT="${PORT:-9942}"
DRAFT="release upgrade draft"
mkdir -p "$OUT"
state="$(mktemp -d)"
log() { echo "[$(date +%T)] $*" | tee -a "$OUT/upgrade.log"; }
fail() { log "FAIL: $*"; shot fail; why; exit 1; }
# Why the app is gone, if it is: the system's record of its last exits and every log buffer. The pairing
# link is a credential, so any mewla:// URI is cut out before the file is written.
why() {
  { adb shell dumpsys activity exit-info "$OLD_PKG"; [[ "$NEW_PKG" == "$OLD_PKG" ]] || adb shell dumpsys activity exit-info "$NEW_PKG"; } > "$OUT/exit-info.txt" 2>&1 || true
  adb shell dumpsys activity activities > "$OUT/activities.txt" 2>&1 || true
  adb logcat -d -b all -v threadtime 2>/dev/null | sed -E 's#mewla://[^ "}]*#mewla://<cut>#g; s#([?&]p=)[^ &"}]*#\1<cut>#g' > "$OUT/logcat.txt" || true
}
screen() {
  # A failed dump leaves the previous file: remove it first so a stale screen is never read.
  adb shell rm -f /sdcard/ui.xml
  adb shell uiautomator dump /sdcard/ui.xml > /dev/null 2>&1 || true
  adb exec-out cat /sdcard/ui.xml 2>/dev/null || true
}
shot() { adb exec-out screencap -p > "$OUT/$1.png" 2>/dev/null || true; screen > "$OUT/$1.xml" || true; }
# The centre of the last node whose text, content-desc or resource-id is exactly $1 (covered pages of a
# navigation stack come first in the dump), else of the last one that contains it, case-insensitive;
# "re:<pattern>" matches the pattern instead.
find_node() {
  python3 -I -c '
import re, sys
xml, want = sys.stdin.read(), sys.argv[1]
exact, partial = None, None
for node in re.finditer(r"<node [^>]*>", xml):
    n = node.group(0)
    values = [v for k, v in re.findall(r"\b(text|content-desc|resource-id)=\"([^\"]*)\"", n)]
    box = re.search(r"bounds=\"\[(\d+),(\d+)\]\[(\d+),(\d+)\]\"", n)
    if not box:
        continue
    x1, y1, x2, y2 = map(int, box.groups())
    at = f"{(x1 + x2) // 2} {(y1 + y2) // 2}"
    if want.startswith("re:"):
        if any(re.search(want[3:], v) for v in values):
            exact = at
    elif want in values:
        exact = at
    elif any(want.lower() in v.lower() for v in values):
        partial = at
if exact or partial:
    print(exact or partial)
' "$1"
}
# Taps the node $1 names, waiting up to $2 s for it.
tap() {
  local deadline=$((SECONDS + ${2:-20})) at
  while ((SECONDS < deadline)); do
    at=$(screen | find_node "$1")
    if [[ -n "$at" ]]; then adb shell input tap $at; return 0; fi
    sleep 1
  done
  return 1
}
# Waits up to $2 s for a node $1 names.
shows() {
  local deadline=$((SECONDS + ${2:-1}))
  while ((SECONDS < deadline)); do
    [[ -n "$(screen | find_node "$1")" ]] && return 0
    sleep 1
  done
  return 1
}
# The versionCode of package $1, or a failure that says so (a grep that finds nothing must not end the script unseen).
version_code() {
  local out code
  out=$(adb shell dumpsys package "$1" 2>&1) || true
  code=$(grep -m1 -o 'versionCode=[0-9]*' <<< "$out" | cut -d= -f2 || true)
  [[ -n "$code" ]] || fail "package $1 has no versionCode: it is not installed" >&2
  echo "$code"
}
# Package $1's NSH storage as one JSON object {key: value}. NSH 0.10 keeps it as an append-only
# storage.log, one JSON array per line (["set", key, value], ["remove", key], ["clear"]), and replays it
# on start; before that it was a storage.json object. Needs adb root (the app is not debuggable).
storage_of() {
  local dir="/data/data/$1/files/nsh/*" log json
  log=$(adb shell "cat $dir/storage.log" 2>/dev/null | tr -d '\r' || true)
  json=$(adb shell "cat $dir/storage.json" 2>/dev/null | tr -d '\r' || true)
  python3 -I -c '
import json, sys
log, legacy = sys.argv[1], sys.argv[2]
data = json.loads(legacy) if legacy.strip() else {}
for line in log.splitlines():
    if not line.strip():
        continue
    op = json.loads(line)
    if op[0] == "set":
        data[op[1]] = op[2]
    elif op[0] == "remove":
        data.pop(op[1], None)
    elif op[0] == "clear":
        data.clear()
    else:
        sys.exit(f"storage.log: unknown op {op[0]!r}")
if not data and not log.strip() and not legacy.strip():
    sys.exit("no storage.log or storage.json under files/nsh: is adb root on?")
print(json.dumps(data))
' "$log" "$json"
}
# A fresh pairing link of the daemon; the link is a credential, so it only goes into a variable.
pair_link() { env -i HOME="$state/home" PATH="$PATH" "$MEWLA" pair -details -state-dir "$state/mewla" "http://10.0.2.2:$PORT" 2>&1 | grep -o 'mewla://settings?p=[^ ]*' | head -1 || true; }
device_count() { devices | python3 -c 'import json,sys; print(len(json.load(sys.stdin)["devices"] or []))'; }
devices() { env -i HOME="$state/home" PATH="$PATH" "$MEWLA" devices list -json -state-dir "$state/mewla"; }

log "old app $OLD_PKG, new app $NEW_PKG: $([[ $moved == 1 ]] && echo 'another package, installed beside' || echo 'same package, installed over')"
log "emulator ABIs: $(adb shell getprop ro.product.cpu.abilist | tr -d '\r'); daemon: $("$MEWLA" version 2>/dev/null | head -1)"
mkdir -p "$state/home" "$state/bin"
# A daemon of its own: own state, nothing from this shell, and an inert Brain host:
# a grok that answers nothing, so Brain starts (its composer shows) and never replies.
printf '#!/bin/sh\n[ "$1" = --version ] && { echo 0.0.0-upgrade; exit 0; }\nexec sleep 86400\n' > "$state/bin/grok"
# No systemd-run: the daemon's session host is then its own child, never a mewla-session-host-* user unit.
printf '#!/bin/sh\necho "systemd-run is off for the release upgrade daemon" >&2\nexit 1\n' > "$state/bin/systemd-run"
chmod +x "$state/bin/grok" "$state/bin/systemd-run"
# The Brain host runs the stub by its absolute path: by name, a login shell's PATH can find the owner's real
# grok first (0.4.28 gate: a real agent ran signed out and wrote into the scratch state).
mkdir -p "$state/mewla"
printf '[[executors]]\nname = "grok"\ncommand = "%s"\nkind = "grok"\n' "$state/bin/grok" > "$state/mewla/executors.toml"
# On loopback: the emulator reaches it as 10.0.2.2. MEWLA_NO_AUTOUPDATE: a released daemon older than
# Latest would update itself and restart in the middle of the check.
env -i HOME="$state/home" PATH="$state/bin:$PATH" TERM=xterm-256color MEWLA_BRAIN_HOST_EXECUTOR=grok MEWLA_NO_AUTOUPDATE=1 MEWLA_NO_COMPUTERS=1 \
  "$MEWLA" serve -addr "127.0.0.1:$PORT" -state-dir "$state/mewla" > "$OUT/daemon.log" 2>&1 &
daemon=$!
# The session host outlives its daemon: stop it and its Sessions by the pids it reports.
stop_host() {
  env -i HOME="$state/home" PATH="$PATH" "$MEWLA" host status --state-dir "$state/mewla" --json > "$state/host.json" 2>/dev/null || return 0
  python3 -c 'import json, sys
d = json.load(open(sys.argv[1]))
print(" ".join(str(s["pid"]) for s in d.get("sessions") or []), (d.get("host") or {}).get("pid", ""))' "$state/host.json" 2>/dev/null
}
# The trap's last status becomes the script's: a cleanup that trips must not turn a PASS into a failure.
trap 'host_pids=$(stop_host); kill "$daemon" 2>/dev/null || true; wait "$daemon" 2>/dev/null || true; [[ -n "${host_pids// }" ]] && kill $host_pids 2>/dev/null; rm -rf "$state" 2>/dev/null || true' EXIT
for _ in $(seq 1 60); do (exec 3<>"/dev/tcp/127.0.0.1/$PORT") 2>/dev/null && break; sleep 1; done
# The link is a credential: it never reaches a file or the log.
link=$(pair_link)
[[ -n "$link" ]] || fail "the daemon gave no pairing link"

# A fresh emulator can have no network for its first seconds after boot: a link opened then cannot reach
# the daemon, the app says so for 8 s and is back on Welcome. Pair once the system has a validated network.
net_wait=$SECONDS
until adb shell dumpsys connectivity 2>/dev/null | grep -q 'VALIDATED' && adb shell ping -c 1 -W 2 10.0.2.2 > /dev/null 2>&1; do
  ((SECONDS - net_wait < 120)) || fail "the emulator had no validated network after 120 s"
  sleep 1
done
log "network validated after $((SECONDS - net_wait)) s"
log "1. the previous release pairs and keeps a draft"
# Room for the whole run in every log buffer, from a clean start, for why().
adb logcat -G 16M > /dev/null 2>&1 || true
adb logcat -c -b all > /dev/null 2>&1 || true
for p in "$OLD_PKG" "$NEW_PKG"; do adb uninstall "$p" > /dev/null 2>&1 || true; done
adb install "$OLD_APK" | tail -1 | tee -a "$OUT/upgrade.log"
old_code=$(version_code "$OLD_PKG")
adb shell pm grant "$PKG" android.permission.POST_NOTIFICATIONS 2>/dev/null || true
adb shell am start -W -a android.intent.action.VIEW -d "'$link'" "$PKG" > /dev/null
unset link
tap "Pair and grant access" 60 || fail "the previous release did not ask to pair"
tap "Open Brain" 60 || fail "pairing did not reach Open Brain"
for _ in $(seq 1 60); do [[ "$(device_count)" == 1 ]] && break; sleep 1; done
before=$(devices)
device_id=$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["devices"][0]["id"])' "$before")
log "paired as device $device_id (versionCode $old_code)"
sleep 3
shot 1-paired
# Brain can still be settling when the composer first takes focus, and the typed text is lost: type it
# again until the composer shows it.
for attempt in 1 2 3; do
  tap "composer" 30 || fail "no composer to type the draft in"
  sleep 1
  adb shell input text "${DRAFT// /%s}"
  shows "$DRAFT" 5 && break
  log "the draft did not land in the composer (try $attempt)"
done
shows "$DRAFT" 5 || fail "the previous release's composer did not take the draft"
sleep 3 # the draft is written 400 ms after typing stops
shot 1-draft
adb shell am force-stop "$PKG"
sleep 2

if ((moved)); then
  log "2. the new app installs beside it"
  install=$(adb install "$NEW_APK" 2>&1 | tail -1 || true)
  log "install: $install"
  [[ "$install" == Success* ]] || fail "the new app did not install beside the old one"
  packages=$(adb shell pm list packages)
  grep -qx "package:$OLD_PKG" <<< "$packages" || fail "the old app $OLD_PKG is gone after the new one installed"
  grep -qx "package:$NEW_PKG" <<< "$packages" || fail "the new app $NEW_PKG is not installed"
  [[ "$(version_code "$OLD_PKG")" == "$old_code" ]] || fail "the old app's versionCode changed when the new one installed"
  new_code=$(version_code "$NEW_PKG")
  log "$OLD_PKG stays at versionCode $old_code, $NEW_PKG is versionCode $new_code"

  log "3. the new app is not paired: it pairs once and shows the computer Connected"
  link=$(pair_link)
  [[ -n "$link" ]] || fail "the daemon gave no second pairing link"
  adb shell pm grant "$NEW_PKG" android.permission.POST_NOTIFICATIONS 2>/dev/null || true
  adb shell am start -W -a android.intent.action.VIEW -d "'$link'" "$NEW_PKG" > /dev/null
  unset link
  PKG="$NEW_PKG"
  tap "Pair and grant access" 60 || fail "the new app did not ask to pair (it must start unpaired)"
  tap "Open Brain" 60 || fail "pairing the new app did not reach Open Brain"
  for _ in $(seq 1 60); do [[ "$(device_count)" == 2 ]] && break; sleep 1; done
  after=$(devices)
  python3 - "$after" "$device_id" <<'PY' | tee -a "$OUT/upgrade.log"
import json, sys
after, device_id = json.loads(sys.argv[1]), sys.argv[2]
ids = [d["id"] for d in after["devices"]]
assert len(ids) == 2 and device_id in ids, f"devices after the new app paired: {ids}, expected {device_id} and one new"
print(f"the daemon lists the old device {device_id} and the new app's own: {[i for i in ids if i != device_id][0]}")
PY
  sleep 3
  shot 3-new-paired
  tap "re:home-cat|home-brain" 30 || fail "the new app's home has no cat to open the computer page"
  shows "re:^Connected" 30 || { shot 3-computer; fail "the new app's computer page does not say Connected"; }
  shot 3-computer
  log "the new app's computer page says Connected"
  tap "page-back" 10 || adb shell input keyevent KEYCODE_BACK

  log "3b. the old app is as the person left it"
  adb root > /dev/null 2>&1 || true
  sleep 2
  storage_of "$OLD_PKG" | python3 -I -c '
import json, sys
data = json.load(sys.stdin)
drafts = [v for k, v in data.items() if k.startswith("mewla.draft.v1:")]
assert any(sys.argv[1] in v for v in drafts), "the old app lost its draft"
servers = data["mewla:v3:servers"]
servers = json.loads(servers) if isinstance(servers, str) else servers
assert len(servers) == 1, f"{len(servers)} computers in the old app, expected 1"
print("storage: the old app still holds its draft and its computer")
' "$DRAFT" | tee -a "$OUT/upgrade.log"
  adb shell monkey -p "$OLD_PKG" -c android.intent.category.LAUNCHER 1 > /dev/null 2>&1
  shows "$DRAFT" 30 || { shot 3-old-no-draft; fail "the old app does not show its draft"; }
  shot 3-old-draft
  log "the old app opens with its draft"
  adb shell am force-stop "$OLD_PKG"
  # The new app is what the scanner check opens.
  adb shell monkey -p "$NEW_PKG" -c android.intent.category.LAUNCHER 1 > /dev/null 2>&1
  sleep 3
else
  log "2. this release installs over it"
  install=$(adb install -r "$NEW_APK" 2>&1 | tail -1 || true)
  log "install -r: $install"
  [[ "$install" == Success* ]] || fail "install over the previous release refused (UPDATE_INCOMPATIBLE: another signing key; VERSION_DOWNGRADE: not a newer versionCode)"
  new_code=$(version_code "$NEW_PKG")
  if [[ "${MEWLA_UPGRADE_SAME_VERSION_OK:-}" == 1 ]]; then
    # A build-only candidate carries main's tracked version, which can be the previous release's own.
    ((new_code >= old_code)) || fail "versionCode $old_code -> $new_code goes back"
  else
    ((new_code > old_code)) || fail "versionCode $old_code -> $new_code is not an upgrade"
  fi
  log "versionCode $old_code -> $new_code"
  seen_before=$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["devices"][0].get("last_seen_at",""))' "$before")
  sleep 2

  log "3. it opens paired, Connected, with the same key and the draft"
  adb shell monkey -p "$PKG" -c android.intent.category.LAUNCHER 1 > /dev/null 2>&1
  sleep 10
  shot 3-opened
  shows "Pair a computer" && fail "this release asks to pair again"
  tap "re:home-cat|home-brain" 30 || fail "home has no cat to open the computer page"
  shows "re:^Connected" 30 || { shot 3-computer; fail "the computer page does not say Connected"; }
  shot 3-computer
  log "the computer page says Connected"
  tap "page-back" 10 || adb shell input keyevent KEYCODE_BACK
  shows "$DRAFT" 30 || { shot 3-no-draft; fail "Brain's composer lost the draft"; }
  shot 3-draft
  log "Brain's composer shows the draft"
  after=$(devices)
  python3 - "$before" "$after" "$seen_before" "$device_id" <<'PY' | tee -a "$OUT/upgrade.log"
import json, sys
before, after, seen_before, device_id = json.loads(sys.argv[1]), json.loads(sys.argv[2]), sys.argv[3], sys.argv[4]
ids = [d["id"] for d in after["devices"]]
assert ids == [device_id], f"devices after the upgrade: {ids}, expected only {device_id}"
seen_after = after["devices"][0].get("last_seen_at", "")
assert seen_after > seen_before, f"device not seen again after the upgrade ({seen_before} -> {seen_after})"
print(f"same device {device_id}, seen again at {seen_after}")
PY
  adb root > /dev/null 2>&1 || true
  sleep 2
  storage_of "$PKG" | python3 -I -c '
import json, sys
data = json.load(sys.stdin)
drafts = [v for k, v in data.items() if k.startswith("mewla.draft.v1:")]
assert any(sys.argv[1] in v for v in drafts), "the draft is not in storage"
servers = data["mewla:v3:servers"]
servers = json.loads(servers) if isinstance(servers, str) else servers
assert len(servers) == 1, f"{len(servers)} computers in storage, expected 1"
print("storage: the draft and the one computer came over")
' "$DRAFT" | tee -a "$OUT/upgrade.log"
fi

# A release build can lose a code path to R8 (the M1 preview died on its first "Scan code"): open the
# scanner, answer the camera prompt, and the app must stay up with the camera looking for a code.
log "4. the scanner runs in this release build"
adb logcat -c
tap "re:home-cat|home-brain" 20 || fail "home has no cat to open the computer page"
tap "Pair a computer" 20 || fail "the computer page has no Pair a computer"
tap "While using the app" 20 || fail "the scanner did not ask for the camera"
shows "qr-camera" 20 || true
sleep 3
shot 4-scanner
if [[ -z "$(adb shell pidof "$PKG" | tr -d '\r')" ]]; then
  adb logcat -d -b crash > "$OUT/scanner-crash.txt"
  fail "the app died with the scanner open (scanner-crash.txt)"
fi
shows "qr-camera" 5 || fail "the scanner is not looking for a code"
log "the scanner runs: camera allowed, app up, looking for a code"
log "PASS"

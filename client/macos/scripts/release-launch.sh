#!/usr/bin/env bash
# The release's Mac launch smoke, on the runner that just signed and notarized it (macos-release.yml `sign`, a release or
# a candidate): the .dmg as a person downloads it (quarantined) passes Gatekeeper and its notary ticket, the app is
# installed from it into /Applications, opened the way a double-click opens it (the first-launch question answered with
# Open), and its daemon answers /health with this version. The same steps as `verify`, the proof's checks on a clean
# Mac, without its update from A to B (main's macos-app.yml proves the updater) and without a paired device.
#   release-launch.sh DMG VERSION OUT     (LAUNCH_WAIT: seconds for its daemon, default 240)
set -euo pipefail
dmg=$1; version=$2; out=$3
# The app's data stays off the evidence (OUT is uploaded): only its logs are copied there.
data="$(mktemp -d)"
mkdir -p "$out"
log() { echo "[$(date +%T)] $*"; }
keep_logs() { mkdir -p "$out/logs"; cp "$data"/logs/* "$out/logs/" 2>/dev/null || true; }
started="$(date '+%Y-%m-%d %H:%M:%S')"
# The installed app's id names its daemon's jobs (<id>.daemon, <id>.installed-daemon): ai.mewla since the move to
# Mewla's own team, com.daoleno.mewla for a release before it.
app_id() { /usr/libexec/PlistBuddy -c "Print :CFBundleIdentifier" /Applications/Mewla.app/Contents/Info.plist 2>/dev/null || echo ai.mewla; }
# What launchd, smd and Background Task Management said about Mewla's jobs since this began: why a job did not start
# (EX_CONFIG says only that launchd could not set it up).
diagnose() {
  local lsr=/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister
  launchctl print "gui/$(id -u)/$(app_id).daemon" > "$out/launchd-job.txt" 2>&1 || true
  log show --start "$started" --style compact --info --debug \
    --predicate '(process IN {"launchd", "smd", "backgroundtaskmanagementd", "Mewla"} OR subsystem BEGINSWITH "com.apple.xpc" OR subsystem == "com.apple.backgroundtaskmanagement") AND eventMessage CONTAINS[c] "mewla"' \
    > "$out/launchd.log" 2>&1 || true
  sudo -n sfltool dumpbtm > "$out/btm-all.txt" 2>&1 || true
  "$lsr" -dump 2>/dev/null | grep -E '^(path|identifier):' | grep -B1 -A1 -i 'mewla' > "$out/lsregister.txt" || true
}
fail() {
  log "FAIL: $*"
  screencapture -x "$out/fail.png" 2>/dev/null || true
  keep_logs
  diagnose
  tail -60 "$out"/logs/* 2>/dev/null || true
  echo "--- launchctl print"; cat "$out/launchd-job.txt"
  echo "--- launchd/smd/BTM on mewla (last 80)"; tail -80 "$out/launchd.log"
  exit 1
}

copy="$(mktemp -d)/$(basename "$dmg")"
cp "$dmg" "$copy"
# What a browser does to a download.
xattr -w com.apple.quarantine "0083;$(printf '%x' "$(date +%s)");Safari;$(uuidgen)" "$copy"
spctl -a -t open --context context:primary-signature -vv "$copy" || fail "Gatekeeper refuses the .dmg"
xcrun stapler validate "$copy" || fail "the .dmg carries no notary ticket"

# Double-clicking the image: LaunchServices mounts it (Gatekeeper judges it first).
open "$copy"
for _ in $(seq 1 60); do [ -d /Volumes/Mewla/Mewla.app ] && break; sleep 1; done
if [ ! -d /Volumes/Mewla/Mewla.app ]; then
  log "the image did not mount through open; hdiutil attach instead"
  hdiutil attach -nobrowse "$copy"
fi
[ -d /Volumes/Mewla/Mewla.app ] || fail "the .dmg holds no Mewla.app"
spctl -a -t exec -vv /Volumes/Mewla/Mewla.app || fail "Gatekeeper refuses the app in the image"
xcrun stapler validate /Volumes/Mewla/Mewla.app || fail "the app carries no notary ticket"
# Dragging the app onto Applications (the Finder's copy keeps the image's quarantine).
rm -rf /Applications/Mewla.app
ditto /Volumes/Mewla/Mewla.app /Applications/Mewla.app
hdiutil detach /Volumes/Mewla || hdiutil detach -force /Volumes/Mewla || true
xattr -p com.apple.quarantine /Applications/Mewla.app > /dev/null 2>&1 ||
  xattr -w com.apple.quarantine "0083;$(printf '%x' "$(date +%s)");Safari;$(uuidgen)" /Applications/Mewla.app
spctl -a -t exec -vv /Applications/Mewla.app || fail "Gatekeeper refuses the installed app"
codesign --verify --deep --strict --verbose=2 /Applications/Mewla.app || fail "the installed app's signature does not verify"
plist_version="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' /Applications/Mewla.app/Contents/Info.plist)"
[ "$plist_version" = "$version" ] || fail "the app says version $plist_version, want $version"
log "Gatekeeper, the notary ticket and the signature accept the .dmg and the app ($plist_version)"

# A person's double-click; the one thing set is the log directory, so this can read it. An app from a download asks once
# ("Mewla is an app downloaded from the Internet. Are you sure you want to open it?"): the person presses Open; so does this.
# MEWLA_APP_PROOF_REFUSE_BUNDLE_JOB (fallback | refuse), proof only: the app takes its bundle job for one launchd
# refused (client/macos agent.rs), as no real refusal can be brought about on purpose.
proof=()
[ -z "${MEWLA_APP_PROOF_REFUSE_BUNDLE_JOB:-}" ] || proof=(--env "MEWLA_APP_PROOF_REFUSE_BUNDLE_JOB=$MEWLA_APP_PROOF_REFUSE_BUNDLE_JOB")
open -n --env MEWLA_APP_DATA_DIR="$data" ${proof[@]+"${proof[@]}"} /Applications/Mewla.app > "$out/open.out" 2>&1 &
pressed=""
for i in $(seq 1 90); do
  state=$(ps -o state= -p "$(pgrep -f '/Applications/Mewla.app/Contents/MacOS/Mewla$' | head -1)" 2>/dev/null | tr -d ' ' || true)
  [ -n "$state" ] && [[ "$state" != T* ]] && break
  if [ -z "$pressed" ] && [ "$i" -ge 4 ]; then
    said=$(osascript <<'OSA' 2>&1 || true
tell application "System Events"
  repeat with p in (every process)
    try
      if (count of windows of p) > 0 then
        set b to {}
        try
          set b to name of every button of window 1 of p
        end try
        if b contains "Open" then
          click button "Open" of window 1 of p
          return (name of p) & " :: pressed"
        end if
      end if
    end try
  end repeat
end tell
return ""
OSA
)
    [[ "$said" == *"::"* ]] && { pressed=1; log "the first-launch question: $said Open"; }
  fi
  sleep 1
done
pgrep -f '/Applications/Mewla.app/Contents/MacOS/Mewla$' > /dev/null || fail "the app is not running after its first launch"

# The daemon runs from the app's job: the bundle's (its program found through the app, `program identifier`), or, when
# launchd refused that one, the installed job (its program by path; agent.rs `Registered::RefusedInApplications`).
job=""
which_job() {
  local domain id; domain="gui/$(id -u)"; id="$(app_id)"
  if launchctl print "$domain/$id.daemon" 2>/dev/null | grep -q "program identifier = Contents/MacOS/Mewla"; then
    echo bundle
  elif launchctl print "$domain/$id.installed-daemon" 2>/dev/null | grep -q $'^\tprogram = /Applications/Mewla.app/Contents/MacOS/Mewla$'; then
    echo installed
  fi
}
health=""
for _ in $(seq 1 "${LAUNCH_WAIT:-240}"); do
  health=$(curl -fsS http://127.0.0.1:9876/health 2>/dev/null || true)
  job=$(which_job)
  [ -n "$health" ] && [ -n "$job" ] && [[ "$health" == *"\"version\":\"$version\""* ]] && break
  sleep 1
done
[ -n "$health" ] || fail "the app's daemon never answered /health"
echo "$health" > "$out/health.json"
[[ "$health" == *"$version"* ]] || fail "/health does not report $version: $health"
[ -n "$job" ] || fail "/health answers, but from no job of this app's"
echo "$job" > "$out/job.txt"
log "the app is up and its daemon answers /health as $version (the $job job)"
screencapture -x "$out/launched.png" 2>/dev/null || true
keep_logs
log "PASS"

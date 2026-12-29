#!/usr/bin/env bash
# The release's journeys on the exact signed APK, on an Android emulator that is already booted (adb sees one device): the
# flow files of the local phone lane (flows/*.sh: send a message, open Calendar, share a picture in) replayed against the
# release build, paired to a test daemon of its own.
#   1. a daemon of its own (the release's own Linux binary), loopback, own state, and a Brain host: inert (a grok that answers
#      nothing, so Brain's composer shows), or with BRAIN=reply a real Codex Brain host whose model is a stand-in on loopback
#      (lib/mock-responses.py; needs `codex` on PATH);
#   2. the APK installs on a fresh device and pairs by its link (Pair and grant access, Open Brain): the pipeline a scanned code
#      takes too (client/ui/pairing.ts pairFromText, camera or link);
#   3. with BRAIN=reply, the first message typed into Brain gets Brain's reply on the screen ("ping-<word>" -> "pong-<word>");
#   4. `phone.sh flow NAME` for each of FLOWS (default all) with PHONE_EXTERNAL=1: each flow after the app is stopped and started again, PASS or
#      FAIL per flow.
# An emulator that is lost on the way (lib/fresh-emulator.sh: adb's link to it, not the app) is replaced once: this script runs again
# on the fresh one, with a daemon and a pairing of its own, for the flows still to run.
# release-artifacts.yml runs it after release-launch.sh (fresh install, the first-run screen, the scanner) on each of its Android
# shards. Inputs: OUT (evidence directory); MEWLA (the daemon binary) or DAEMON_ARTIFACT (this run's artifact holding
# mewla-linux-amd64) with DAEMON_JOB; APK, or ARTIFACT with BUILD_JOB (see release-launch.sh; GH_TOKEN, GITHUB_REPOSITORY,
# GITHUB_RUN_ID); PKG (default ai.mewla), PORT (9943), BRAIN (inert or reply), FLOWS (flow names; all; none; or rest:
# every flow not named in FLOWS_ELSEWHERE, so a new flow file runs on a release without a workflow edit).
set -euo pipefail
: "${OUT:?}"
PKG="${PKG:-ai.mewla}"
PORT="${PORT:-9943}"
BRAIN="${BRAIN:-inert}"
FLOWS="${FLOWS:-all}"
[[ "$BRAIN" == inert || "$BRAIN" == reply ]] || { echo "BRAIN is inert or reply, not $BRAIN" >&2; exit 2; }
here="$(cd "$(dirname "$0")" && pwd)"
mkdir -p "$OUT"
state="$(mktemp -d)"
log() { echo "[$(date +%T)] $*" | tee -a "$OUT/flows.log"; }
fail() {
  local why
  trap - ERR
  log "FAIL: $*"
  if why=$(emulator_lost); then go_on_fresh "$why"; fi
  stop
}
stop() {
  adb exec-out screencap -p > "$OUT/fail.png" 2>/dev/null || true
  adb logcat -d -b crash > "$OUT/crash.txt" 2>/dev/null || true
  exit 1
}
# shellcheck source=lib/adbui.sh
source "$here/lib/adbui.sh"
# shellcheck source=lib/artifact.sh
source "$here/lib/artifact.sh"
# shellcheck source=lib/fresh-emulator.sh
source "$here/lib/fresh-emulator.sh"
# The same script again on a fresh emulator, for what is left (LEFT); returns when there is no other emulator to have. What the
# first emulator settled goes along: the flows that failed on it (FLOWS_FAILED), and Brain's reply (BRAIN_REPLIED).
LEFT="$FLOWS"
go_on_fresh() {
  fresh_emulator "$1" || return 0
  trap - EXIT
  cleanup
  FLOWS="$LEFT" FLOWS_FAILED="${FLOWS_FAILED:-}" BRAIN_REPLIED="${BRAIN_REPLIED:-}" exec "$here/release-flows.sh"
}
# A command that fails outside a check ends the script too: through `fail`, which asks after the emulator.
trap 'fail "line $LINENO: a command failed"' ERR

if [[ -z "${MEWLA:-}" ]]; then
  : "${DAEMON_ARTIFACT:?}" "${DAEMON_JOB:?}"
  fetch_artifact "$DAEMON_ARTIFACT" "$DAEMON_JOB" "$state/daemon"
  MEWLA="$(find "$state/daemon" -name mewla-linux-amd64 -print -quit)"
  [[ -n "$MEWLA" ]] || fail "$DAEMON_ARTIFACT holds no mewla-linux-amd64"
  chmod +x "$MEWLA"
fi

home="$state/home"
# Codex refuses a home under /tmp (and the daemon's sockets want the short state path): its home is beside the runner's own.
[[ "$BRAIN" != reply ]] || home="$(mktemp -d "${RUNNER_TEMP:-${XDG_CACHE_HOME:-$HOME/.cache}}/mewla-release-home.XXXXXX")"
mkdir -p "$home" "$state/bin"
# A daemon of its own: own state, nothing from this shell, and no systemd-run (the session host is then its own child, never
# a user unit).
printf '#!/bin/sh\necho "systemd-run is off for the release flows daemon" >&2\nexit 1\n' > "$state/bin/systemd-run"
chmod +x "$state/bin/systemd-run"
mkdir -p "$state/mewla"
denv=(HOME="$home" TERM=xterm-256color MEWLA_NO_AUTOUPDATE=1 MEWLA_NO_COMPUTERS=1)
mock=""
if [[ "$BRAIN" == reply ]]; then
  # A real Codex Brain host; its model is lib/mock-responses.py on loopback (Codex's custom model provider, an API key of
  # its own), so its turns answer without a sign-in and never reach a real model.
  codex="$(command -v codex)" || fail "BRAIN=reply needs codex on PATH"
  log "codex: $("$codex" --version 2>&1 | head -1)"
  mport=$((PORT + 1))
  python3 -I "$here/lib/mock-responses.py" "$mport" "$OUT/model.log" > /dev/null 2>&1 &
  mock=$!
  mkdir -p "$home/.codex"
  printf 'model = "mock-model"\nmodel_provider = "release"\n[model_providers.release]\nname = "release"\nbase_url = "http://127.0.0.1:%s/v1"\nwire_api = "responses"\nenv_key = "MEWLA_RELEASE_MODEL_KEY"\n' "$mport" > "$home/.codex/config.toml"
  printf '[[executors]]\nname = "codex"\ncommand = "%s"\nkind = "codex"\n' "$codex" > "$state/mewla/executors.toml"
  # The daemon leaves this home's agent config alone: no takeover routes Codex through its gateway.
  denv+=(MEWLA_BRAIN_HOST_EXECUTOR=codex MEWLA_RELEASE_MODEL_KEY=release-gate MEWLA_NO_CONFIG_TAKEOVER=1)
  path="$state/bin:$(dirname "$codex"):$(dirname "$(command -v node)"):$PATH"
else
  # An inert Brain host (a grok that answers nothing, so Brain starts and its composer shows). The Brain host runs the stub
  # by its absolute path: by name, a login shell's PATH can find the owner's real grok first (0.4.28 gate: a real agent ran
  # signed out and wrote into the scratch state).
  printf '#!/bin/sh\n[ "$1" = --version ] && { echo 0.0.0-flows; exit 0; }\nexec sleep 86400\n' > "$state/bin/grok"
  chmod +x "$state/bin/grok"
  printf '[[executors]]\nname = "grok"\ncommand = "%s"\nkind = "grok"\n' "$state/bin/grok" > "$state/mewla/executors.toml"
  denv+=(MEWLA_BRAIN_HOST_EXECUTOR=grok)
  path="$state/bin:$PATH"
fi
env -i "${denv[@]}" PATH="$path" \
  "$MEWLA" serve -addr "127.0.0.1:$PORT" -loopback-only -state-dir "$state/mewla" >> "$OUT/daemon.log" 2>&1 &
daemon=$!
stop_host() {
  env -i HOME="$home" PATH="$PATH" "$MEWLA" host status --state-dir "$state/mewla" --json > "$state/host.json" 2>/dev/null || return 0
  python3 -I -c 'import json, sys
d = json.load(open(sys.argv[1]))
print(" ".join(str(s["pid"]) for s in d.get("sessions") or []), (d.get("host") or {}).get("pid", ""))' "$state/host.json" 2>/dev/null
}
# Everything this run started carries its own HOME: the Brain host's agent too (codex), stopped with it.
own_pids() { local p; for p in $(pgrep -u "$(id -u)" . 2>/dev/null); do { tr '\0' '\n' < "/proc/$p/environ"; } 2>/dev/null | grep -qx "HOME=$home" && echo "$p"; done; }
cleanup() {
  local host_pids rest
  unwatch_device
  host_pids=$(stop_host) || true
  kill "$daemon" 2>/dev/null || true
  wait "$daemon" 2>/dev/null || true
  [[ -z "${host_pids// }" ]] || kill $host_pids 2>/dev/null || true
  rest=$(own_pids) || true
  [[ -z "$rest" ]] || kill -9 $rest 2>/dev/null || true
  [[ -z "$mock" ]] || kill "$mock" 2>/dev/null || true
  rm -rf "$state" "$home" 2>/dev/null || true
}
trap cleanup EXIT
for _ in $(seq 1 60); do (exec 3<>"/dev/tcp/127.0.0.1/$PORT") 2>/dev/null && break; sleep 1; done
# The link is a credential: it never reaches a file or the log.
link=$(env -i HOME="$home" PATH="$PATH" "$MEWLA" pair -details -state-dir "$state/mewla" "http://10.0.2.2:$PORT" 2>&1 | grep -o 'mewla://settings?p=[^ ]*' | head -1)
[[ -n "$link" ]] || fail "the daemon gave no pairing link"

# The daemon (and its Brain host's first turn) started before the APK is waited for: the Linux binary is ready minutes
# before the APK is built, so Brain is up by the time the app pairs.
if [[ -z "${APK:-}" ]]; then
  : "${ARTIFACT:?}" "${BUILD_JOB:?}"
  fetch_artifact "$ARTIFACT" "$BUILD_JOB" "$state/apk"
  APK="$(find "$state/apk" -name '*.apk' -print -quit)"
  [[ -n "$APK" ]] || fail "$ARTIFACT holds no APK"
fi

net_wait=$SECONDS
until adb shell dumpsys connectivity 2>/dev/null | grep -q 'VALIDATED' && adb shell ping -c 1 -W 2 10.0.2.2 > /dev/null 2>&1; do
  ((SECONDS - net_wait < 120)) || fail "the emulator had no validated network after 120 s"
  sleep 1
done

log "1. the release build installs and pairs"
adb uninstall "$PKG" > /dev/null 2>&1 || true
log "install: $(adb install "$APK" 2>&1 | tail -1)"
adb shell pm grant "$PKG" android.permission.POST_NOTIFICATIONS 2>/dev/null || true
adb shell am start -W -a android.intent.action.VIEW -d "'$link'" "$PKG" > /dev/null
unset link
tap "Pair and grant access" 60 || fail "the app did not ask to pair"
tap "Open Brain" 60 || fail "pairing did not reach Open Brain"
log "paired"

# No system error dialog (ANR, crash of another app) is drawn over the app under test; phone.sh and adbui.sh also answer a
# "isn't responding" dialog with Wait if one still appears.
adb shell settings put global hide_error_dialogs 1 > /dev/null 2>&1 || true
adb unroot > /dev/null 2>&1 || true # a share started by a root adb is refused
# The lane's phone navigates by gesture. On a 3-button bar an NSH Menu sheet on Android runs its last row under the bar (the
# sheet is not inset by it), and a flow that taps that row's centre taps Back (provider-fallback, 0.4.33 candidate). The replay
# pins the lane's mode so a flow does not depend on the image's default.
adb shell cmd overlay enable com.android.internal.systemui.navbar.gestural > /dev/null 2>&1 || true
sleep 2
adb wait-for-device
watch_device
# A phone that stalls would hold an adb call for ever: no step here takes minutes, so one is stopped after eight.
phone() { PHONE_EXTERNAL=1 PHONE_PKG="$PKG" MEWLA_LANE_HOME="$OUT/lane" MEWLA_CONTROL_SOCK="$state/mewla/run/control.sock" timeout -k 10 "${FLOW_SECONDS:-480}" "$here/phone.sh" "$@"; }

if [[ "$BRAIN" == reply && -z "${BRAIN_REPLIED:-}" ]]; then
  log "2. Brain answers the first message"
  word="$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')"
  # "Brain is home." comes in with its button: a tap while it moves in can be lost, so it is pressed until Brain's page opens.
  for _ in 1 2 3 4 5; do
    shows '^Tell Brain$' 5 && break
    tap "Open Brain" 5 || true
  done
  phone type "ping-$word" || fail "no composer on Brain's page"
  phone tap '^send$' || fail "no send button"
  phone shows "ping-$word" 30 || fail "the sent message is not on the screen"
  phone shows "pong-$word" 180 || fail "no reply from Brain within 3 min (model.log, daemon.log)"
  adb exec-out screencap -p > "$OUT/brain-reply.png" 2>/dev/null || true
  log "Brain replied: pong-$word"
  BRAIN_REPLIED=1
fi

[[ "$FLOWS" != none ]] || { log "PASS"; exit 0; }
if [[ "$FLOWS" == rest || "$FLOWS" == all ]]; then
  [[ "$FLOWS" == rest ]] || FLOWS_ELSEWHERE=""
  FLOWS=""
  for f in "$here"/flows/*.sh; do
    name="$(basename "$f" .sh)"
    [[ " ${FLOWS_ELSEWHERE:-} " == *" $name "* ]] || FLOWS="$FLOWS $name"
  done
  FLOWS="${FLOWS# }"
  [[ -n "$FLOWS" ]] || { log "PASS (no flow left for this shard)"; exit 0; }
fi
log "3. the flows: $FLOWS"
# One at a time, so that a lost emulator is seen at the flow it ended and the rest goes on from there.
# provider-fallback reads the daemon's Providers over its control socket: this daemon's, not a lane's.
LEFT="$FLOWS"
for name in $FLOWS; do
  watch_device
  code=0
  phone flow "$name" 2>&1 | tee -a "$OUT/flows.log" || code=$?
  if ((code != 0)); then
    ((code != 124 && code != 137)) || log "FAIL $name (stopped after ${FLOW_SECONDS:-480} s)"
    if why=$(emulator_lost "$OUT/lane/flow-$name.log"); then
      cp "$OUT/lane/flow-$name.log" "$OUT/lost-flow-$name.log" 2>/dev/null || true
      go_on_fresh "$why"
      # No phone any more: the flows after this one would each wait for it in vain.
      log "FAIL: the emulator was lost in $name; not run after it:${LEFT#"$name"}"
      stop
    fi
    FLOWS_FAILED="${FLOWS_FAILED:-} $name"
  fi
  LEFT="${LEFT#"$name"}"; LEFT="${LEFT# }"
done
unwatch_device
for f in "$OUT"/lane/flow-*.log; do [[ -f "$f" ]] && cp "$f" "$OUT/"; done
# Each was judged as it failed (the emulator or the app): no other emulator for them here.
[[ -z "${FLOWS_FAILED:-}" ]] || { log "FAIL: a flow failed:$FLOWS_FAILED (flow-*.log)"; stop; }
log "PASS"

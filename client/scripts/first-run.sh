#!/usr/bin/env bash
# The first run on the lane phone, as a fresh install meets it, with this checkout's UI (craft plan 12-06, its last proof):
# the Dev app's data cleared (no computer, no storage, notifications not allowed), its UI loaded from this working tree,
# then a pairing link opened, "Pair this phone?" (the app's own step) answered with Pair and grant access, Brain is home,
# Open Brain, and a first message that Brain answers.
#
#   client/scripts/first-run.sh OUT
#   APK=client/android/app/build/outputs/apk/preview/debug/app-preview-debug.apk client/scripts/first-run.sh OUT
#                                     the Dev app uninstalled and that APK installed first (a fresh install, not a clear)
#
# Brain is the release gate's (release-flows.sh BRAIN=reply): a real Codex Brain host whose model is lib/mock-responses.py
# on loopback ("ping-<word>" -> "pong-<word>"), under a daemon of its own (own state and HOME, loopback, no systemd-run),
# never the live one and not the lane's inert one. Needs codex and node on PATH. OUT gets a PNG per step and the logs.
# It brings the lane phone up (phone.sh up) and down again; the Dev app is left cleared (phone.sh restore brings back the
# snapshot's paired one).
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
out="${1:?usage: first-run.sh OUT}"
mkdir -p "$out"; out="$(cd "$out" && pwd)"
lane="${MEWLA_LANE_HOME:-$HOME/.mewla/lane}"
S="${SERIAL:-emulator-5584}"
pkg=ai.mewla.preview.debug
port="${FIRST_RUN_PORT:-9961}"
mport=$((port + 1))
log() { echo "[$(date +%T)] first-run: $*" >&2; }
fail() { log "FAIL: $*"; exit 1; }
codex="$(command -v codex)" || fail "needs codex on PATH"
node_bin="$(dirname "$(command -v node)")" || fail "needs node on PATH"
[[ -x "$lane/mewla" ]] || fail "no lane daemon binary: phone.sh daemon-build"

# Codex refuses a home under /tmp: the daemon's home is under the cache, its state beside it.
home="$(mktemp -d "${XDG_CACHE_HOME:-$HOME/.cache}/mewla-first-run.XXXXXX")"
state="$home/state"
mkdir -p "$home/.codex" "$state" "$home/bin"
printf '#!/bin/sh\necho "systemd-run is off for the first-run daemon" >&2\nexit 1\n' > "$home/bin/systemd-run"
chmod +x "$home/bin/systemd-run"
printf 'model = "mock-model"\nmodel_provider = "release"\n[model_providers.release]\nname = "release"\nbase_url = "http://127.0.0.1:%s/v1"\nwire_api = "responses"\nenv_key = "MEWLA_RELEASE_MODEL_KEY"\n' "$mport" > "$home/.codex/config.toml"
printf '[[executors]]\nname = "codex"\ncommand = "%s"\nkind = "codex"\n' "$codex" > "$state/executors.toml"

mock="" daemon=""
own_pids() { local p; for p in $(pgrep -u "$(id -u)" . 2>/dev/null); do { tr '\0' '\n' < "/proc/$p/environ"; } 2>/dev/null | grep -qx "HOME=$home" && echo "$p"; done; }
cleanup() {
  local rest
  [[ -n "$daemon" ]] && kill "$daemon" 2>/dev/null || true
  [[ -n "$mock" ]] && kill "$mock" 2>/dev/null || true
  rest=$(own_pids) || true
  [[ -z "${rest// }" ]] || kill $rest 2>/dev/null || true
  "$here/phone.sh" down > /dev/null 2>&1 || true
}
trap cleanup EXIT

python3 -I "$here/lib/mock-responses.py" "$mport" "$out/model.log" > /dev/null 2>&1 &
mock=$!
env -i HOME="$home" PATH="$home/bin:$(dirname "$codex"):$node_bin:/usr/bin:/bin" TERM=xterm-256color \
  MEWLA_BRAIN_HOST_EXECUTOR=codex MEWLA_RELEASE_MODEL_KEY=release-gate MEWLA_NO_CONFIG_TAKEOVER=1 MEWLA_NO_AUTOUPDATE=1 MEWLA_NO_COMPUTERS=1 \
  "$lane/mewla" serve -addr "127.0.0.1:$port" -loopback-only -state-dir "$state" > "$out/daemon.log" 2>&1 &
daemon=$!
for _ in $(seq 1 60); do (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null && break; sleep 1; done

"$here/phone.sh" up
phone() { "$here/phone.sh" "$@"; }
shot() { adb -s "$S" exec-out screencap -p > "$out/$1.png"; log "$1.png"; }
adb -s "$S" reverse --remove-all > /dev/null 2>&1 || true

if [[ -n "${APK:-}" ]]; then
  log "1. a fresh install: the Dev app uninstalled, $(basename "$APK") installed, notifications not allowed"
  adb -s "$S" uninstall "$pkg" > /dev/null 2>&1 || true
  adb -s "$S" install "$APK" 2>&1 | tail -1 >&2
else
  log "1. a fresh install's state: the Dev app's data cleared, notifications not allowed"
  adb -s "$S" shell pm clear "$pkg" > /dev/null
fi
adb -s "$S" shell pm revoke "$pkg" android.permission.POST_NOTIFICATIONS > /dev/null 2>&1 || true
phone dev-link
sleep 5
# "Load Mewla Dev from 10.0.2.2:…?": by its text, else where craft-phone.sh taps it on the 1080x2400 lane phone.
phone tap '^Load$' > /dev/null 2>&1 || adb -s "$S" shell input tap 894 1344
phone shows 'Scan the code' 60 || fail "no welcome screen"
shot 1-welcome

log "2. a pairing link: the app's own Pair this phone?"
link="$(env -i HOME="$home" PATH="/usr/bin:/bin" "$lane/mewla" pair -details -state-dir "$state" "http://10.0.2.2:$port" 2>&1 | grep -o 'mewla://settings?p=[^ ]*' | head -1)"
[[ -n "$link" ]] || fail "no pairing link from the daemon"
adb -s "$S" shell am start -n "$pkg/com.daoleno.mewla.MainActivity" -a android.intent.action.VIEW -d "'$link'" > /dev/null
unset link
phone shows 'Pair and grant access' 30 || fail "the app did not ask to pair"
sleep 1; shot 2-pair-this-phone
phone tap 'Pair and grant access' > /dev/null

log "3. Brain is home, and no system question over it"
phone shows 'Open Brain' 60 || fail "pairing did not reach Open Brain"
sleep 2; shot 3-brain-is-home
if PHONE_KEEP_DIALOGS=1 phone shows 'Allow|Don.t allow' 2; then fail "a system question came over Brain is home"; fi
for _ in 1 2 3 4 5; do
  phone shows '^Tell Brain$' 5 && break
  phone tap 'Open Brain' > /dev/null 2>&1 || true
done

log "4. the first message, and Brain's reply"
word="$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')"
phone type "ping-$word" || fail "no composer on Brain's page"
phone tap '^send$' > /dev/null || fail "no send button"
phone shows "ping-$word" 30 || fail "the sent message is not on the screen"
phone shows "pong-$word" 180 || fail "no reply from Brain within 3 min (model.log, daemon.log)"
sleep 1; shot 4-first-reply
log "PASS: fresh install, paired, Brain answered"
# A journey that needs a Brain that answers carries on from here, on this rig (side-swipe-proof.sh).
if [[ -n "${THEN:-}" ]]; then source "$THEN"; fi

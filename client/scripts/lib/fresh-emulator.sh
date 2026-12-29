# One fresh emulator for a job whose emulator went away (release-flows.sh, release-launch.sh): `source` it.
# The release's emulator can lose its adb link in the middle of a flow while the app is right (v0.5.36 and twice v0.5.41, in
# copy-word: a cut screenshot, an empty one, "device offline"; the same APK passed on the next emulator). That must not
# cost a release, and must not hide an app that fails: only a lost link starts a fresh emulator, once per job (the mark
# is $OUT/fresh-emulator), and it is said in the run's annotations. Needs OUT and the caller's `log`.
ANDROID_SERIAL="${ANDROID_SERIAL:-emulator-5554}"
export ANDROID_SERIAL
# The arguments the emulator runs with, read while it runs, so the fresh one is the same phone.
emulator_pid() { pgrep -f -- "qemu-system.* -port ${ANDROID_SERIAL#emulator-}( |\$)" | head -1; }
emulator_bin="" emulator_args=()
if emulator_was=$(emulator_pid) && [[ -n "$emulator_was" ]]; then
  # <sdk>/emulator/qemu/<platform>/qemu-system-… is started by <sdk>/emulator/emulator.
  emulator_bin="$(dirname "$(readlink "/proc/$emulator_was/exe")")/../../emulator"
  mapfile -d '' -t emulator_args < "/proc/$emulator_was/cmdline"
  emulator_args=("${emulator_args[@]:1}")
fi

# A phone that stalls would hold an adb call for ever; the caller's are given up after half a minute (an install after three).
adb() {
  local limit="${ADB_SECONDS:-30}"
  [[ "$1" != install ]] || limit=180
  timeout "$limit" adb "$@"
}

# adb's own account of the device from here on, in $OUT/adb-state.txt: a link that dropped and came back is seen too.
watching=""
rm -f "$OUT/adb-state.txt" # an earlier script's
watch_device() {
  unwatch_device
  : > "$OUT/adb-state.txt"
  command adb track-devices > "$OUT/adb-state.txt" 2> /dev/null &
  watching=$!
}
unwatch_device() { [[ -z "$watching" ]] || { kill "$watching" && wait "$watching"; } 2> /dev/null || true; watching=""; }

# Whether the emulator, not the app, ended what just failed; says how. $1: that flow's log. A stalled phone stays "device"
# for adb, so it is asked something.
emulator_lost() {
  local answer
  answer=$(timeout "${EMULATOR_ANSWER_SECONDS:-15}" adb shell echo up 2>&1 | tr -d '\r') || true
  if [[ "$answer" != up ]]; then echo "the phone does not answer (${answer:-nothing})"
  elif grep -qE "$ANDROID_SERIAL[[:space:]]+offline" "$OUT/adb-state.txt" 2> /dev/null; then echo "adb lost the phone for a moment"
  elif grep -qsE "device offline|device '[^']*' not found|the emulator gave no picture" "${1:-/dev/null}"; then echo "the phone went away: $(grep -m1 -E "device offline|not found|no picture" "$1")"
  else return 1; fi
}

# Stops the emulator and starts it again, wiped, booted and set as the workflow's action sets it. $1: why.
fresh_emulator() {
  if [[ -e "$OUT/fresh-emulator" ]]; then log "the emulator was lost a second time ($1): no other one"; return 1; fi
  if [[ -z "$emulator_bin" ]]; then log "the emulator was lost ($1), and how it was started is not known"; return 1; fi
  local pid was=gone deadline scale
  pid=$(emulator_pid) || true
  [[ -z "$pid" ]] || was="still running"
  echo "$1; its process was $was" > "$OUT/fresh-emulator"
  log "THE EMULATOR WAS LOST: $1; its process was $was. Going on once on a fresh one."
  [[ -z "${GITHUB_ACTIONS:-}" ]] || echo "::warning title=Fresh emulator::The emulator was lost ($1; its process was $was). The job went on once on a fresh one."
  unwatch_device
  if [[ -n "$pid" ]]; then
    kill "$pid" 2> /dev/null || true
    for _ in $(seq 1 20); do kill -0 "$pid" 2> /dev/null || break; sleep 1; done
    kill -9 "$pid" 2> /dev/null || true
  fi
  setsid "$emulator_bin" "${emulator_args[@]}" -wipe-data > "$OUT/emulator.log" 2>&1 < /dev/null &
  deadline=$((SECONDS + ${EMULATOR_BOOT_SECONDS:-300}))
  until [[ "$(timeout 10 adb shell getprop sys.boot_completed 2> /dev/null | tr -d '\r')" == 1 ]]; do
    ((SECONDS < deadline)) || { log "the fresh emulator did not boot"; return 1; }
    sleep 2
  done
  adb shell input keyevent 82 || return 1
  for scale in window_animation_scale transition_animation_scale animator_duration_scale; do
    adb shell settings put global "$scale" 0.0 || return 1
  done
  log "the fresh emulator is up"
}

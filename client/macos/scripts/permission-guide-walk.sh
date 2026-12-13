#!/usr/bin/env bash
# The permission guide walked from the person's own buttons on a CI Mac (macos-permission-guide.yml), on a fresh Mewla
# that macOS has never listed (the owner's case after the move to ai.mewla): which way each press goes, what macOS then
# lists, what is on screen, and the panel beside System Settings. It never writes TCC.db (only reads it), never presses
# a button of macOS's own dialogs, and never turns a switch on: what a person gives stays theirs. The one change to TCC
# is the panel's Reset, pressed as a person would (tccutil for Mewla's own id, the product's own way).
#   client/macos/scripts/permission-guide-walk.sh <Mewla.app> <out dir>
# Writes <out>/walk.txt (each step and its verdict), <out>/summary.txt (the verdicts), <out>/NN-*.png, <out>/walk.mov
# (a recording while it runs, where the runner allows one), the windows on screen at each step, the app's log lines.
# GitHub's Macs run with SIP off: whether a dialog shows there says nothing sure about a person's Mac.
set -uo pipefail
[[ "${GITHUB_ACTIONS:-}" == true ]] || { echo "a CI Mac only: it installs into /Applications" >&2; exit 2; }
src="${1:?Mewla.app}"
out="${2:?out dir}"
mkdir -p "$out"
out="$(cd "$out" && pwd)"
here="$(cd "$(dirname "$0")" && pwd)"
work="$(mktemp -d)"
movie=""
trap '[[ -n "$movie" ]] && kill -INT "$movie" 2>/dev/null; sleep 2; rm -rf "$work"' EXIT
db="/Library/Application Support/com.apple.TCC/TCC.db"
app=/Applications/Mewla.app
cli="$app/Contents/Helpers/mewla"
data="$work/data"
mkdir -p "$data"
walk="$out/walk.txt"
summary="$out/summary.txt"
: > "$walk"
: > "$summary"
say() { echo "== $*" | tee -a "$walk"; }
verdict() { echo "$1 $2" | tee -a "$summary" "$walk"; }
n=0
shot() { n=$((n + 1)); screencapture -x "$out/$(printf %02d $n)-$1.png" 2>/dev/null || true; }

sudo rm -rf "$app"
ditto "$src" "$app"
id=$(/usr/libexec/PlistBuddy -c "Print :CFBundleIdentifier" "$app/Contents/Info.plist" 2>/dev/null || echo ai.mewla)
# Read only: Mewla's rows (service, auth 0 off / 2 on, why).
rows() { sudo sqlite3 -readonly "$db" "select service, auth_value, auth_reason from access where client = '$id';" 2>/dev/null | tr '\n' ' '; }
listed_for() { sudo sqlite3 -readonly "$db" "select count(*) from access where client = '$id' and service = '$1';" 2>/dev/null || echo "?"; }

swiftc -O "$here/ax.swift" -o "$work/ax" 2>>"$walk" || say "ax.swift did not build"
swiftc -O "$here/windows.swift" -o "$work/windows" 2>>"$walk" || say "windows.swift did not build"
windows() { "$work/windows" 2>/dev/null | grep -v '|0 0 0 0$' | grep -vE '^(Window Server|Dock|Control Center|SystemUIServer|Spotlight|Wallpaper|Notification Center)\|' || true; }
note_windows() { say "windows on screen ($1):"; windows | tee "$out/windows-$1.txt" | sed 's/^/   /' | tee -a "$walk"; }
app_log() { cat "$data"/logs/* 2>/dev/null || true; }
guide_lines() { app_log | grep -E "permission guide|dev script: (allow|given|grants|fix)" | tail -"${1:-8}" | sed 's/^/   /' | tee -a "$walk"; }
grants() { "$cli" agent-use status --json 2>/dev/null | python3 -I -c 'import json,sys
try: s=json.load(sys.stdin)
except Exception: print("(no answer)"); sys.exit()
c=s.get("computer") or {}
print(" ".join(g["id"]+"="+g["state"] for g in c.get("permissions") or []), "| fix:", c.get("fix",""), c.get("permission",""))'; }
note() { say "daemon: $(grants) | TCC rows for $id: $(rows)"; }
gui_pid() { pgrep -f "^$app/Contents/MacOS/Mewla$" || true; }
quit_settings() { osascript -e 'tell application id "com.apple.systempreferences" to quit' >/dev/null 2>&1 || true; sleep 2; }
settings_up() { windows | grep -q '^System Settings|0|'; }
panel_up() { windows | grep -qE "^(Mewla|Mewla Dev)\|(3|8)\|"; }
open_gui() { # devScript JSON
  osascript -e "tell application id \"$id\" to quit" >/dev/null 2>&1 || true
  for _ in $(seq 1 40); do [[ -z "$(gui_pid)" ]] && break; sleep 0.5; done
  open --env "MEWLA_APP_DATA_DIR=$data" --env "MEWLA_APP_DEV_SCRIPT=$1" "$app"
  for _ in $(seq 1 120); do app_log | grep -q "dev script: connected" && return 0; sleep 1; done
  say "the app did not connect"
}
# The button a person presses, through Accessibility (as VoiceOver and Full Keyboard Access press it).
press() { "$work/ax" press "$id" "$1" >/dev/null 2>&1 || { at=$("$work/ax" find "$id" "$1" 2>/dev/null) && "$work/ax" click "$id" $at; }; }
wait_text() { for _ in $(seq 1 "${2:-60}"); do "$work/ax" texts "$id" 2>/dev/null | grep -qF "$1" && return 0; sleep 1; done; return 1; }
# The Fix of the Screen recording row (Chrome's row has a Fix too).
press_fix() {
  if "$work/ax" press-near "$id" Fix "Screen recording not allowed" 2>&1 | tee -a "$walk"; then return 0; fi
  local fixes; fixes=$("$work/ax" texts "$id" 2>/dev/null | grep -c ': Fix$' || true)
  if [[ "$fixes" == 1 ]]; then press Fix; return 0; fi
  verdict NOT "could not tell the Screen recording row's Fix ($fixes buttons titled Fix)"; return 1
}
# The Allow of a Privacy & access row (its title, or its accessible name).
press_allow() { "$work/ax" press-near "$id" Allow "$1" 2>&1 | tee -a "$walk" || "$work/ax" press "$id" "Allow $1" >/dev/null 2>&1; }
# Windows on screen now that are neither Mewla's, System Settings' nor the desktop's own (macOS's dialog, if any).
others() { windows | grep -vE '^(Mewla|Mewla Dev|System Settings|Finder|Terminal|screencapture|Screenshot|loginwindow|TextInputMenuAgent|universalaccessd)\|' || true; }

log stream --style compact --predicate 'process == "tccd"' > "$out/tccd-stream.log" 2>&1 &
# A recording of the screen while it walks (where the runner lets the shell record).
screencapture -v -x -V 600 "$out/walk.mov" >/dev/null 2>&1 &
movie=$!
say "install: $(defaults read "$app/Contents/Info.plist" CFBundleShortVersionString) ($id), SIP: $(csrutil status 2>/dev/null)"
say "before anything: TCC rows for $id: $(rows)"

# 1. The computer page, as the owner saw it: "Screen recording not allowed" and Fix.
open_gui '{"open":"computer"}'
for _ in $(seq 1 90); do "$cli" agent-use status --json >/dev/null 2>&1 && break; sleep 1; done
note
if wait_text "Screen recording not allowed" 60; then verdict ok "the computer page shows Screen recording not allowed with Fix"; else verdict NOT "no Screen recording row on the computer page"; fi
shot computer-page
note_windows 1-before-fix
"$work/ax" texts "$id" 2>/dev/null > "$out/ax-1-computer-page.txt"
say "the page's buttons titled Fix: $(grep -c ': Fix$' "$out/ax-1-computer-page.txt" || true); its rows: $(grep -E 'not allowed|missing|install' "$out/ax-1-computer-page.txt" | tr '\n' ';')"

# 2. Fix, the first time: macOS's own request from Mewla.app; nothing else opens beside its dialog.
before=$(listed_for kTCCServiceScreenCapture)
others > "$work/others-before.txt"
press_fix
sleep 1; shot fix-1s
sleep 2; shot fix-3s
note_windows 2-after-fix
guide_lines 6
after=$(listed_for kTCCServiceScreenCapture)
say "Screen Recording rows for $id: $before before Fix, $after after"
if app_log | grep -q "asking macOS for ScreenRecording"; then verdict ok "Fix made macOS's own Screen Recording request from Mewla.app"; else verdict NOT "Fix did not ask macOS"; fi
others > "$work/others-after.txt"
dialog=$(comm -13 <(sort "$work/others-before.txt") <(sort "$work/others-after.txt") | tr '\n' ';')
if app_log | grep -qE "ScreenRecording .*: Asked"; then
  say "macOS listed Mewla after the request (row $after)"
  settings_up && verdict NOT "System Settings opened beside macOS's dialog" || verdict ok "Mewla opened no System Settings under macOS's dialog"
  if [[ -n "$dialog" ]]; then
    verdict ok "a window of macOS's own came up after Fix (its dialog): $dialog"
  else
    verdict NOT "macOS listed Mewla but put no dialog on screen (this runner): the panel must come up by itself"
  fi
  # While macOS's dialog is up the panel stays away (never over its Deny).
  sleep 9
  panel_up && verdict NOT "the panel came up over macOS's dialog" || verdict ok "the panel stays away while macOS's dialog is on screen"
  shot dialog-alone
  # A press again while the dialog is still up (the row says "No prompt? Press again."): nothing opens under it.
  press_fix
  sleep 4
  shot fix-under-dialog
  guide_lines 2
  if settings_up || panel_up; then verdict NOT "a press while macOS's dialog was up opened something under it"
  else verdict ok "a press while macOS's dialog is up opens nothing under it"; fi
  # The person's way on: the dialog's own Open System Settings (navigation, not a grant), pressed through Accessibility.
  dialog_owner=$(echo "$dialog" | cut -d'|' -f1)
  if [[ -n "$dialog_owner" ]]; then
    "$work/ax" press "$dialog_owner" "Open System Settings" >/dev/null 2>&1 \
      || { at=$("$work/ax" find "$dialog_owner" "Open System Settings" 2>/dev/null) && "$work/ax" click "$dialog_owner" $at; } \
      || say "could not press the dialog's Open System Settings"
  fi
  for _ in $(seq 1 20); do settings_up && break; sleep 0.5; done
  sleep 6
  shot dialog-open-settings
  note_windows 2b-dialog-open-settings
  settings_up && verdict ok "the dialog's Open System Settings opened System Settings" || verdict NOT "no System Settings after the dialog's Open System Settings"
  others | grep -q "^$dialog_owner|" && verdict NOT "macOS's dialog still on screen" || true
  panel_up && verdict ok "the panel came up beside System Settings once the dialog led there" || verdict NOT "no panel beside System Settings after the dialog"
  "$work/ax" texts com.apple.systempreferences 2>/dev/null > "$out/ax-settings-screen-recording.txt"
  say "System Settings' Screen Recording pane, as Accessibility reads it: $(grep -cE 'Mewla' "$out/ax-settings-screen-recording.txt" || true) lines name Mewla, $(wc -l < "$out/ax-settings-screen-recording.txt") texts in all"
  grep -E "Mewla|Recording|Allow|bash|Terminal" "$out/ax-settings-screen-recording.txt" | head -12 | sed 's/^/   AX: /' | tee -a "$walk"
  say "Screen Recording clients in TCC.db (read only): $(sudo sqlite3 -readonly "$db" "select client || ':' || auth_value from access where service = 'kTCCServiceScreenCapture';" 2>/dev/null | tr '\n' ' ')"
  quit_settings
elif app_log | grep -qE "ScreenRecording .*: Add"; then
  verdict info "macOS did not list Mewla after the request (this runner): System Settings opened with the panel to add it"
fi
sleep 1; shot fix-wait
if wait_text "then turn on Mewla" 5 || wait_text "into the list in System Settings" 5 || wait_text "Turn on Mewla in System Settings" 5; then
  verdict ok "the row says what is left, not that it worked"
else verdict NOT "no line under the row"; fi
note

# 3. Fix again later (the dialog answered or ignored): System Settings on the list, the panel beside it.
sleep 2
press_fix
for _ in $(seq 1 20); do settings_up && break; sleep 0.5; done
sleep 3
shot fix-again
note_windows 3-fix-again
guide_lines 4
settings_up && verdict ok "the second Fix opened System Settings on the list" || verdict NOT "the second Fix opened no System Settings"
if panel_up; then
  verdict ok "the panel is on screen beside System Settings"
  python3 -I - "$out/windows-3-fix-again.txt" <<'PY' | tee -a "$walk" "$summary"
import sys
rows = [line.rstrip("\n").split("|") for line in open(sys.argv[1]) if line.count("|") == 2]
settings = [list(map(float, r[2].split())) for r in rows if r[0] == "System Settings" and r[1] == "0"]
panel = [list(map(float, r[2].split())) for r in rows if r[0] in ("Mewla", "Mewla Dev") and r[1] in ("3", "8")]
if settings and panel:
    s, p = settings[0], panel[0]
    right = abs(p[0] - (s[0] + s[2] + 12)) < 2
    left = abs(p[0] + p[2] + 12 - s[0]) < 2
    # No room either side: over the window's sidebar, clear of the list's right half (Mewla's switch).
    sidebar = abs(p[0] - (s[0] + 12)) < 2 and p[0] + p[2] < s[0] + s[2] / 2 + 100
    where = "right of" if right else "left of" if left else "over the sidebar of" if sidebar else "away from"
    print(("ok" if right or left or sidebar else "NOT"), f"the panel sits {where} System Settings (settings {s}, panel {p})")
PY
else verdict NOT "no panel on screen"; fi
"$work/ax" texts "$id" 2>/dev/null | grep -E "into the list|in the list|location|entry|drag" | sed 's/^/   AX: /' | tee -a "$walk"
# The way in without a drag, pressed as VoiceOver or the keyboard presses it.
if "$work/ax" texts "$id" 2>/dev/null | grep -q "location"; then
  "$work/ax" press "$id" "Copy Mewla's location" >/dev/null 2>&1 || "$work/ax" press "$id" "Copy Mewla Dev's location" >/dev/null 2>&1 || true
  sleep 1
  [[ "$(pbpaste)" == "$app" ]] && verdict ok "Copy put Mewla's location on the clipboard: $(pbpaste)" || verdict NOT "Copy gave '$(pbpaste)'"
  shot copied
fi

# 4. System Settings closed: the panel goes with it.
quit_settings
sleep 3
panel_up && verdict NOT "the panel stayed after System Settings closed" || verdict ok "the panel closed with System Settings"
note_windows 4-settings-closed

# 5. Accessibility, from Settings › Privacy & access's Allow (the same guide): the first press asks macOS; the second, in
# the same run, opens the list. A row macOS's request made just now offers no Reset.
open_gui '{"settings":"access","allow":"accessibility"}'
for _ in $(seq 1 30); do app_log | grep -q "dev script: allow accessibility" && break; sleep 1; done
sleep 2; shot accessibility-allow
note_windows 5-accessibility-allow
guide_lines 4
if app_log | grep -q "Accessibility from Off"; then
  verdict info "Accessibility already had a row before its first press (TCC wrote it when Mewla started: $(rows)): the list, no request, as for any row there"
else
  app_log | grep -q "asking macOS for Accessibility" && verdict ok "Allow made macOS's own Accessibility request from Mewla.app" || verdict NOT "Allow did not ask macOS for Accessibility"
fi
say "Accessibility rows for $id: $(listed_for kTCCServiceAccessibility)"
sleep 4
press_allow "Accessibility (click and type)"
for _ in $(seq 1 20); do settings_up && break; sleep 0.5; done
sleep 3; shot accessibility-allow-again
note_windows 6-accessibility-again
guide_lines 4
"$work/ax" texts "$id" 2>/dev/null > "$out/ax-6-accessibility-again.txt"
if [[ "$(listed_for kTCCServiceAccessibility)" != 0 ]] && app_log | grep -q "Accessibility after macOS's request: Off"; then
  grep -q "entry" "$out/ax-6-accessibility-again.txt" && verdict NOT "Reset offered for the row macOS's request just made" || verdict ok "no Reset for the row macOS's request just made"
fi
quit_settings

# Mewla started again with that row there (as after a Mewla of another signature): Allow opens the list and the panel
# offers Reset; pressed, it resets Mewla's own entry only, and asks macOS again.
open_gui '{"settings":"access","allow":"accessibility"}'
for _ in $(seq 1 20); do settings_up && break; sleep 0.5; done
sleep 3; shot accessibility-row-before
note_windows 7-accessibility-row-before
guide_lines 3
if "$work/ax" texts "$id" 2>/dev/null | grep -q "entry"; then
  verdict ok "with a row there before, the panel offers Reset Mewla's entry"
  "$work/ax" press "$id" "Reset Mewla's entry" >/dev/null 2>&1 || true
  sleep 4
  guide_lines 4
  app_log | grep -q "the person resets" && verdict ok "Reset ran only on the press, for $id alone, and asked macOS again" || verdict NOT "Reset did not run"
  shot accessibility-reset
else
  say "no Reset on the panel (Accessibility rows: $(listed_for kTCCServiceAccessibility))"
fi
quit_settings

# 6. Another computer's Fix (the daemon's own way, as a phone's Fix reaches it): asked already, so the list.
"$cli" agent-use fix open_settings >/dev/null 2>&1 || true
sleep 4
note_windows 8-daemon-fix
grep -h "permission:" "$HOME/.mewla/logs/"*.log 2>/dev/null | tail -6 | sed 's/^/   /' | tee -a "$walk"
shot daemon-fix
quit_settings

say "TCC rows for $id at the end: $(rows)"
note
log show --last 30m --style compact --predicate 'process == "tccd" AND eventMessage CONTAINS[c] "mewla"' 2>/dev/null | tail -400 > "$out/tccd.log" || true
app_log | grep -E "permission guide|dev script" > "$out/app-guide.log" || true
cp "$HOME/.mewla/logs/"*.log "$out/" 2>/dev/null || true
osascript -e "tell application id \"$id\" to quit" >/dev/null 2>&1 || true
say "summary:"; cat "$summary"
exit 0

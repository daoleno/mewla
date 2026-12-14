#!/usr/bin/env bash
# The permission guide walked from the person's own buttons on a CI Mac (macos-permission-guide.yml), on a fresh Mewla
# that macOS has never listed (the owner's case after the move to ai.mewla): which way each press goes, what macOS then
# lists, what is on screen, and the panel beside System Settings. It never writes TCC.db (only reads it), never presses
# a button of macOS's own dialogs but Open System Settings (navigation), and never turns a switch on: what a person
# gives stays theirs. It changes nothing in TCC: the panel's Reset is shown and cancelled (its Cancel, Return, Escape),
# never confirmed. Mewla's location is compared, never printed (the run's logs are public).
#   client/macos/scripts/permission-guide-walk.sh <Mewla.app> <out dir>
# WALK_ENTRY=settings (default): the request from Settings › Permissions' Allow in the Settings window, then the whole
# walk. WALK_ENTRY=main: the same request from the main window alone (devScript allow; the Settings window never
# opened), then the dialog's Open System Settings and the panel, and it ends there. macOS shows its dialog once per app
# on a Mac, so each entry needs a fresh Mac (the workflow's matrix). Both time the dialog from the request.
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
swiftc -O "$here/mousedrag.swift" -o "$work/mousedrag" 2>>"$walk" || say "mousedrag.swift did not build"
swiftc -O "$here/droptarget.swift" -o "$work/droptarget" 2>>"$walk" || say "droptarget.swift did not build"
swiftc -O "$here/key.swift" -o "$work/key" 2>>"$walk" || say "key.swift did not build"
# System Settings open on another page first (General), as a person may have it.
settings_elsewhere() { open "x-apple.systempreferences:com.apple.systempreferences.GeneralSettings" >/dev/null 2>&1; sleep 4; }
# The pane System Settings shows now, by its window's title (Accessibility reads it).
settings_pane() { "$work/ax" texts com.apple.systempreferences 2>/dev/null | grep -m1 '^AXWindow: ' | cut -d' ' -f2-; }
windows() { "$work/windows" 2>/dev/null | grep -v '|0 0 0 0$' | grep -vE '^(Window Server|Dock|Control Center|SystemUIServer|Spotlight|Wallpaper|Notification Center)\|' || true; }
note_windows() { say "windows on screen ($1):"; windows | tee "$out/windows-$1.txt" | sed 's/^/   /' | tee -a "$walk"; }
app_log() { cat "$data"/logs/* 2>/dev/null || true; }
# The app's log lines since `mark` (the log spans every start of the app in this walk: a check reads only its own step's).
mark() { mark_at=$(app_log | wc -l); }
since() { app_log | tail -n +$((${mark_at:-0} + 1)); }
# Seconds since the epoch, to the millisecond; the app log's ISO time of its last "asking macOS for <service>".
now() { python3 -c 'import time; print(f"{time.time():.3f}")'; }
asked_at() {
  local t; t=$(app_log | grep "asking macOS for $1" | tail -1 | grep -oE '[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+Z' | head -1)
  [[ -n "$t" ]] && python3 -c "import sys, datetime; print('%.3f' % datetime.datetime.strptime(sys.argv[1], '%Y-%m-%dT%H:%M:%S.%fZ').replace(tzinfo=datetime.timezone.utc).timestamp())" "$t"
}
front_app() { lsappinfo info -only name "$(lsappinfo front 2>/dev/null)" 2>/dev/null | sed -n 's/.*"LSDisplayName"="\(.*\)".*/\1/p'; }
# The walk's end: what TCC and the daemon say, the logs kept, the app quit, the verdicts.
finish() {
  say "TCC rows for $id at the end: $(rows)"
  note
  log show --last 30m --style compact --predicate 'process == "tccd" AND eventMessage CONTAINS[c] "mewla"' 2>/dev/null | tail -400 > "$out/tccd.log" || true
  app_log | grep -E "permission guide|dev script" > "$out/app-guide.log" || true
  cp "$HOME/.mewla/logs/"*.log "$out/" 2>/dev/null || true
  osascript -e "tell application id \"$id\" to quit" >/dev/null 2>&1 || true
  say "summary:"; cat "$summary"
  exit 0
}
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
  mark
  open --env "MEWLA_APP_DATA_DIR=$data" --env "MEWLA_APP_DEV_SCRIPT=$1" "$app"
  for _ in $(seq 1 120); do since | grep -q "dev script: connected" && return 0; sleep 1; done
  say "the app did not connect"
}
# The button a person presses, through Accessibility (as VoiceOver and Full Keyboard Access press it).
press() { "$work/ax" press "$id" "$1" >/dev/null 2>&1 || { at=$("$work/ax" find "$id" "$1" 2>/dev/null) && "$work/ax" click "$id" $at; }; }
wait_text() { for _ in $(seq 1 "${2:-60}"); do "$work/ax" texts "$id" 2>/dev/null | grep -qF "$1" && return 0; sleep 1; done; return 1; }
# The Allow of a Permissions row (its title, or its accessible name).
press_allow() { "$work/ax" press-near "$id" Allow "$1" 2>&1 | tee -a "$walk" || "$work/ax" press "$id" "Allow $1" >/dev/null 2>&1; }
# The Screen recording row's Allow in Settings › Permissions, where the computer page's Open goes (it was the computer
# page's own Fix before Permissions).
press_fix() {
  if press_allow "Screen recording"; then return 0; fi
  verdict NOT "could not press the Screen recording row's Allow in Permissions"; return 1
}
daemon_lines() { grep -rh "permission: " "$HOME/.mewla/logs/" 2>/dev/null | tail -"${1:-4}" | sed 's/^/   daemon: /' | tee -a "$walk"; }
# The panel's place against System Settings' window (windows-<step>.txt): beside it, or over its sidebar only, never
# over the list (Mewla's row, its switch and + start about 223 pt in), and on the screen.
check_place() {
  python3 -I - "$out/windows-$1.txt" "$1" <<'PY' | tee -a "$walk" "$summary"
import sys
rows = [line.rstrip("\n").split("|") for line in open(sys.argv[1]) if line.count("|") == 2]
settings = [list(map(float, r[2].split())) for r in rows if r[0] == "System Settings" and r[1] == "0"]
panel = [list(map(float, r[2].split())) for r in rows if r[0] in ("Mewla", "Mewla Dev") and r[1] in ("3", "8")]
if settings and panel:
    s, p = settings[0], panel[0]
    right = p[0] >= s[0] + s[2]
    left = p[0] + p[2] <= s[0]
    sidebar = not right and not left and p[0] + p[2] <= s[0] + 224
    where = "right of" if right else "left of" if left else "over the sidebar of" if sidebar else "OVER THE LIST of"
    print(("ok" if right or left or sidebar else "NOT"), f"{sys.argv[2]}: the panel sits {where} System Settings, clear of Mewla's row, switch and + (settings {s}, panel {p})")
else:
    print("info", f"{sys.argv[2]}: no panel and System Settings both on screen to compare")
PY
}
# "Can't find Mewla?" on the panel for <name>: pressed as VoiceOver or the keyboard presses it (where Mewla is in the
# list it is one press away; where not, open already), then Copy (compared with this app's own bundle, never printed),
# then a drag from the panel's icon onto a window that writes what it got (System Settings' list is never dropped on:
# that would add Mewla for the person).
help_checks() {
  "$work/ax" texts "$id" 2>/dev/null > "$out/ax-panel-$1.txt"
  if grep -qF "Copy Mewla's location" "$out/ax-panel-$1.txt"; then
    say "$1: the panel's help is open by itself (Mewla not in the list)"
  elif "$work/ax" press "$id" "Can't find Mewla?" >/dev/null 2>&1; then
    verdict ok "$1: the panel offers Can't find Mewla?, pressed through Accessibility"
    sleep 1
  else
    verdict NOT "$1: no Can't find Mewla? on the panel"; return
  fi
  "$work/ax" texts "$id" 2>/dev/null > "$out/ax-panel-$1-help.txt"
  local list="the Accessibility list"
  [[ "$1" == screen-recording ]] && list="the top list, Screen & System Audio Recording"
  if grep -qF "Drag Mewla's icon above into $list." "$out/ax-panel-$1-help.txt" && grep -qF "Copy Mewla's location" "$out/ax-panel-$1-help.txt" \
    && grep -qF "No drag? Copy, then add it with + under that list." "$out/ax-panel-$1-help.txt"; then
    verdict ok "$1: help open, one next step: drag into $list; Copy the other way"
  else verdict NOT "$1: the help's step or Copy is not as expected"; fi
  # With the help open the ways in come first, the quiet ones last (REVIEW-919a184d9): in the panel's Accessibility
  # order (its own window's lines, the first block), Copy before Open the list and before Hide help.
  local panel_ax; panel_ax=$(awk 'NR>1 && /^AXWindow: /{exit} {print}' "$out/ax-panel-$1-help.txt")
  local at_copy at_open at_hide
  at_copy=$(grep -nF "AXButton: Copy Mewla's location" <<<"$panel_ax" | head -1 | cut -d: -f1)
  at_open=$(grep -nF "AXButton: Open the list in System Settings" <<<"$panel_ax" | head -1 | cut -d: -f1)
  at_hide=$(grep -nF "AXButton: Hide help" <<<"$panel_ax" | head -1 | cut -d: -f1)
  if [[ -n "$at_copy" && -n "$at_open" && -n "$at_hide" && "$at_copy" -lt "$at_open" && "$at_copy" -lt "$at_hide" ]]; then
    verdict ok "$1: help open, Accessibility reads Copy before Open the list and Hide help (the ways in first)"
  else verdict NOT "$1: help open, the panel's order is not the ways in first (Copy $at_copy, Open $at_open, Hide $at_hide)"; fi
  # The switch step, in the panel's words, which the main window's row says too (REVIEW-8b48a13f0 2): with the help
  # open neither says it. The row follows the panel's status at the guide's next read (1.5 s): up to 4 s.
  [[ $(grep -cF "Turn on Mewla in $list." "$out/ax-panel-$1.txt") -ge 2 ]] && verdict ok "$1: before the help, the panel and the main window's row say the same switch step, naming $list" \
    || verdict info "$1: before the help, the switch step shows $(grep -cF "Turn on Mewla in $list." "$out/ax-panel-$1.txt") time(s) (panel and row)"
  local settled=""
  for _ in $(seq 1 8); do
    "$work/ax" texts "$id" 2>/dev/null > "$out/ax-panel-$1-help-settled.txt"
    grep -qF "Turn on Mewla in $list." "$out/ax-panel-$1-help-settled.txt" || { settled=1; break; }
    sleep 0.5
  done
  [[ -n "$settled" ]] && verdict ok "$1: help open, neither the panel nor the main window's row says the switch step" \
    || verdict NOT "$1: help open, the switch step still shows after 4 s"
  grep -qF "From the panel beside System Settings, add Mewla to $list." "$out/ax-panel-$1-help-settled.txt" \
    && verdict ok "$1: help open, the main window's row points to the panel's way in, naming $list" \
    || verdict NOT "$1: help open, the main window's row does not point to the panel's way in"
  shot "help-$1"
  printf 'nothing yet' | pbcopy
  mark
  "$work/ax" press "$id" "Copy Mewla's location" >/dev/null 2>&1 || say "$1: could not press Copy"
  sleep 1
  [[ "$(pbpaste)" == "$app" ]] && verdict ok "$1: Copy put this app's own location on the clipboard (compared with the installed bundle: the same)"     || verdict NOT "$1: the clipboard after Copy is not this app's location"
  if wait_text "Click + under $list, press ⇧⌘G, paste with ⌘V, press Return, then Open." 3 && wait_text "Mewla's location is copied." 1; then
    verdict ok "$1: after Copy the + steps for $list replace the drag, with a short note that it is copied"
  else verdict NOT "$1: no next step after Copy"; fi
  "$work/ax" texts "$id" 2>/dev/null > "$out/ax-panel-$1-copied.txt"
  grep -qF "Drag Mewla's icon above" "$out/ax-panel-$1-copied.txt" && verdict NOT "$1: the drag step still shows after Copy" || true
  since | grep -q "read back the same: true" && verdict ok "$1: the app read the clipboard back the same" || verdict NOT "$1: the app did not read its Copy back"
  shot "copied-$1"
  # The drag: from the icon's middle (as Accessibility places it) onto the drop target, as a hand drags.
  local at drop="$work/dropped-$1.txt"
  at=$("$work/ax" find "$id" "Mewla, drag into the list" 2>/dev/null || true)
  if [[ -z "$at" ]]; then say "$1: the panel's icon not found"; return; fi
  rm -f "$drop"
  "$work/droptarget" "$drop" 4 300 100 160 & local target=$!
  sleep 2
  "$work/mousedrag" $at 54 380 1 300 >/dev/null 2>&1 || say "$1: the drag did not run"
  sleep 2
  kill "$target" 2>/dev/null; wait "$target" 2>/dev/null
  if [[ -s "$drop" ]]; then
    [[ "$(head -1 "$drop")" == "$app" ]] && verdict ok "$1: the panel's icon dragged carries this app's own file (compared, the same)"       || verdict NOT "$1: the drag carried another file"
  else
    verdict info "$1: nothing reached the drop target (the runner's event stream may not drag): drag not proven here"
    # A drag the synthetic events left open (run 49154098085: a full-screen drag window of Mewla's stayed, and the app
    # could not be quit after) is ended the way a person would: Escape, then the button let go.
    "$work/key" 53
    "$work/mousedrag" 54 380 54 380 0 40 >/dev/null 2>&1 || true
    sleep 1
    windows | grep -qE '^(Mewla|Mewla Dev)\|500\|' && say "$1: a drag window is still up after Escape" || say "$1: no drag left open"
  fi
  shot "dragged-$1"
}
# Windows on screen now that are neither Mewla's, System Settings' nor the desktop's own (macOS's dialog, if any).
others() { windows | grep -vE '^(Mewla|Mewla Dev|System Settings|Finder|Terminal|screencapture|Screenshot|loginwindow|TextInputMenuAgent|universalaccessd)\|' || true; }

log stream --style compact --predicate 'process == "tccd"' > "$out/tccd-stream.log" 2>&1 &
# A recording of the screen while it walks (where the runner lets the shell record).
screencapture -v -x -V 600 "$out/walk.mov" >/dev/null 2>&1 &
movie=$!
say "install: $(defaults read "$app/Contents/Info.plist" CFBundleShortVersionString) ($id), SIP: $(csrutil status 2>/dev/null)"
say "before anything: TCC rows for $id: $(rows)"

entry="${WALK_ENTRY:-settings}"
say "entry: $entry (where the first request comes from)"
if [[ "$entry" == main ]]; then
# 1m. The main window alone (the computer page; the Settings window never opened): the same request as Allow
# (guidePermission, devScript allow), made 12 s after the app connects, once the screen has been read.
open_gui '{"open":"computer","allow":"screen_recording","allowAfter":12}'
note
shot computer-page
note_windows 1-before-fix
else
# 1. The computer page, as the owner sees it: Needs fixing names what is off ("Screen recording off", or with the others
# off) and its Open, which opens Settings › Permissions in the Settings window, at Screen recording.
open_gui '{"open":"computer"}'
for _ in $(seq 1 90); do "$cli" agent-use status --json >/dev/null 2>&1 && break; sleep 1; done
note
off=""
for _ in $(seq 1 60); do off=$("$work/ax" texts "$id" 2>/dev/null | sed -n 's/^[^:]*: \(Screen recording.* off\)$/\1/p' | head -1); [[ -n "$off" ]] && break; sleep 1; done
if [[ -n "$off" ]]; then verdict ok "the computer page's Needs fixing says '$off' with Open"; else verdict NOT "no Screen recording in Needs fixing on the computer page"; fi
shot computer-page
note_windows 1-before-fix
"$work/ax" texts "$id" 2>/dev/null > "$out/ax-1-computer-page.txt"
say "the page's buttons titled Fix: $(grep -c ': Fix$' "$out/ax-1-computer-page.txt" || true) (none expected); its rows: $(grep -E ' off$|not allowed|missing|install' "$out/ax-1-computer-page.txt" | tr '\n' ';')"
[[ -n "$off" ]] && "$work/ax" press-near "$id" Open "$off" 2>&1 | tee -a "$walk"
if wait_text "Agents can use this Mac" 20; then verdict ok "Open opened Settings › Permissions of this Mac"; else verdict NOT "Open did not open Settings › Permissions"; fi
shot permissions-page
"$work/ax" texts "$id" 2>/dev/null > "$out/ax-1-permissions.txt"

fi

# 2. Fix, the first time: macOS's own request from Mewla.app; nothing else opens beside its dialog.
before=$(listed_for kTCCServiceScreenCapture)
others > "$work/others-before.txt"
if [[ "$entry" == main ]]; then
  for _ in $(seq 1 120); do app_log | grep -q "asking macOS for ScreenRecording" && break; sleep 0.25; done
else
  press_fix
fi
front=$(front_app)
note_windows 2-at-request
# macOS's dialog, timed from the app's request (its log line), looked for every 0.25 s for up to 60 s.
dialog=""; seen=""
for _ in $(seq 1 240); do
  others > "$work/others-after.txt"
  dialog=$(comm -13 <(sort "$work/others-before.txt") <(sort "$work/others-after.txt") | tr '\n' ';')
  [[ -n "$dialog" ]] && { seen=$(now); break; }
  sleep 0.25
done
asked=$(asked_at ScreenRecording)
if [[ -n "$seen" && -n "$asked" ]]; then
  verdict info "dialog timing ($entry): macOS's dialog on screen $(python3 -c "print(f'{$seen - $asked:.2f}')") s after the request (frontmost app at the request: ${front:-?})"
else
  verdict info "dialog timing ($entry): no dialog within 60 s of the request (asked: ${asked:-never}; frontmost app at the request: ${front:-?})"
fi
shot fix-dialog
note_windows 2-after-fix
guide_lines 6
after=$(listed_for kTCCServiceScreenCapture)
say "Screen Recording rows for $id: $before before Fix, $after after"
if app_log | grep -q "asking macOS for ScreenRecording"; then verdict ok "Fix made macOS's own Screen Recording request from Mewla.app"; else verdict NOT "Fix did not ask macOS"; fi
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
  if [[ "$entry" != main ]]; then
    # A press again while the dialog is still up (the row says "No prompt? Press again."): nothing opens under it.
    press_fix
    sleep 4
    shot fix-under-dialog
    guide_lines 2
    if settings_up || panel_up; then verdict NOT "a press while macOS's dialog was up opened something under it"
    else verdict ok "a press while macOS's dialog is up opens nothing under it"; fi
  fi
  # Another computer's Fix (the daemon's own way, a phone's) while the dialog is still up: nothing opens or is asked.
  "$cli" agent-use fix open_settings >/dev/null 2>&1 || true
  sleep 4
  shot daemon-fix-under-dialog
  daemon_lines 3
  settings_up && verdict NOT "the daemon's Fix opened System Settings under macOS's dialog" || verdict ok "the daemon's Fix opens nothing while macOS's dialog is up"
  grep -rhq "macOS's dialog is up" "$HOME/.mewla/logs/" 2>/dev/null && verdict ok "the daemon saw macOS's dialog by its window" || verdict NOT "the daemon did not see macOS's dialog"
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
  check_place 2b-dialog-open-settings
  "$work/ax" texts com.apple.systempreferences 2>/dev/null > "$out/ax-settings-screen-recording.txt"
  say "System Settings' Screen Recording pane, as Accessibility reads it: $(grep -cE 'Mewla' "$out/ax-settings-screen-recording.txt" || true) lines name Mewla, $(wc -l < "$out/ax-settings-screen-recording.txt") texts in all"
  grep -E "Mewla|Recording|Allow|bash|Terminal" "$out/ax-settings-screen-recording.txt" | head -12 | sed 's/^/   AX: /' | tee -a "$walk"
  say "Screen Recording clients in TCC.db (read only): $(sudo sqlite3 -readonly "$db" "select client || ':' || auth_value from access where service = 'kTCCServiceScreenCapture';" 2>/dev/null | tr '\n' ' ')"
  quit_settings
elif app_log | grep -qE "ScreenRecording .*: Add"; then
  verdict info "macOS did not list Mewla after the request (this runner): System Settings opened with the panel to add it"
fi
# The main window's entry ends here: what follows walks the Settings window's rows.
[[ "$entry" == main ]] && finish
sleep 1; shot fix-wait
# System Settings was just closed without the grant: the row says so (the guide read the host's guide ended).
if wait_text "System Settings closed before Mewla was allowed. Press again to open it." 8; then
  verdict ok "System Settings closed without the grant: the row says so and that a press opens it again"
elif wait_text "then turn on Mewla" 2 || wait_text "Turn on Mewla in System Settings" 2; then
  verdict NOT "the row still says the earlier step after System Settings closed"
else verdict NOT "no line under the row"; fi
note

# 3. Fix again later (the dialog answered or ignored), System Settings open on another page: the list, the panel beside it.
sleep 2
settings_elsewhere
say "System Settings before Fix: $(settings_pane)"
press_fix
for _ in $(seq 1 20); do settings_up && break; sleep 0.5; done
sleep 3
shot fix-again
note_windows 3-fix-again
guide_lines 4
settings_up && verdict ok "the second Fix opened System Settings on the list" || verdict NOT "the second Fix opened no System Settings"
pane=$(settings_pane)
[[ "$pane" == "Screen & System Audio Recording" ]] && verdict ok "System Settings open on General before: Fix moved it to Screen & System Audio Recording" \
  || verdict NOT "System Settings open elsewhere before: after Fix it shows '$pane'"
"$work/ax" texts "$id" 2>/dev/null | grep -qF "Open the list in System Settings" && verdict ok "the panel keeps Open the list in System Settings while System Settings is open" \
  || verdict NOT "no Open the list in System Settings on the panel"
if panel_up; then
  verdict ok "the panel is on screen beside System Settings"
  check_place 3-fix-again
  help_checks screen-recording
else verdict NOT "no panel on screen"; fi

# 4. System Settings closed: the panel goes with it.
quit_settings
sleep 3
panel_up && verdict NOT "the panel stayed after System Settings closed" || verdict ok "the panel closed with System Settings"
note_windows 4-settings-closed

# 5. Accessibility, from Settings › Permissions's Allow (the same guide): the first press asks macOS; the second, in
# the same run, opens the list. A row macOS's request made just now offers no Reset.
open_gui '{"settings":"permissions","allow":"accessibility"}'
for _ in $(seq 1 30); do since | grep -q "dev script: allow accessibility" && break; sleep 1; done
sleep 2; shot accessibility-allow
note_windows 5-accessibility-allow
guide_lines 4
if since | grep -q "Accessibility from Off"; then
  verdict info "Accessibility already had a row before its first press (TCC wrote it when Mewla started: $(rows)): the list, no request, as for any row there"
else
  since | grep -q "asking macOS for Accessibility" && verdict ok "Allow made macOS's own Accessibility request from Mewla.app" || verdict NOT "Allow did not ask macOS for Accessibility"
fi
say "Accessibility rows for $id: $(listed_for kTCCServiceAccessibility)"
sleep 4
press_allow "Accessibility"
for _ in $(seq 1 20); do settings_up && break; sleep 0.5; done
sleep 3; shot accessibility-allow-again
note_windows 6-accessibility-again
guide_lines 4
check_place 6-accessibility-again
made_now=$(since | grep -c "Accessibility after macOS's request: Off" || true)
"$work/ax" texts com.apple.systempreferences 2>/dev/null > "$out/ax-settings-accessibility.txt"
grep -qE "AXWindow: Accessibility$" "$out/ax-settings-accessibility.txt" && grep -qx "AXStaticText: Mewla" "$out/ax-settings-accessibility.txt" \
  && verdict ok "System Settings shows the Accessibility list with Mewla in it, the list the panel speaks of" \
  || verdict NOT "System Settings is not on the Accessibility list with Mewla in it"
# Its help open (where Reset would be), then what the panel offers.
panel_up && help_checks accessibility
"$work/ax" texts "$id" 2>/dev/null > "$out/ax-6-accessibility-again.txt"
if [[ "$(listed_for kTCCServiceAccessibility)" != 0 && "$made_now" != 0 ]]; then
  grep -qF "Reset Mewla's entry…" "$out/ax-6-accessibility-again.txt" && verdict NOT "Reset offered for the row macOS's request just made" || verdict ok "no Reset for the row macOS's request just made, help open"
fi
quit_settings

# Mewla started again with that row there (as after a Mewla of another signature), System Settings open on another page:
# Allow opens the Accessibility list and the panel offers Reset in its help. Shown and cancelled only: never confirmed.
settings_elsewhere
open_gui '{"settings":"permissions","allow":"accessibility"}'
for _ in $(seq 1 20); do settings_up && break; sleep 0.5; done
sleep 3; shot accessibility-row-before
pane=$(settings_pane)
[[ "$pane" == "Accessibility" ]] && verdict ok "System Settings open on General before: Allow moved it to Accessibility" \
  || verdict NOT "System Settings open elsewhere before: after Allow it shows '$pane'"
note_windows 7-accessibility-row-before
guide_lines 3
check_place 7-accessibility-row-before
"$work/ax" texts "$id" 2>/dev/null > "$out/ax-7-panel.txt"
grep -qF "Reset Mewla's entry…" "$out/ax-7-panel.txt" && verdict NOT "Reset is on the panel before the person opens its help" || verdict ok "plain Off: no Reset among the panel's first buttons"
"$work/ax" press "$id" "Can't find Mewla?" >/dev/null 2>&1 || say "could not press Can't find Mewla?"
sleep 1
if wait_text "Reset Mewla's entry…" 3; then
  verdict ok "with a row there before, Reset Mewla's entry… is in the help, under switched on but still not allowed"
  shot reset-offered
  "$work/ax" press "$id" "Reset Mewla's entry…" >/dev/null 2>&1 || say "could not press Reset"
  if wait_text "Reset Mewla's Accessibility entry?" 5; then
    verdict ok "Reset asks first: what it removes (this Mac's Accessibility list, $id only) and what to do after"
    "$work/ax" texts "$id" 2>/dev/null | grep -E "removes|turn it on" | sed 's/^/   AX: /' | tee -a "$walk"
    # macOS may not list Mewla again (the entry the person could not find): the sheet never promises it, it says how.
    sheet=$("$work/ax" texts "$id" 2>/dev/null)
    if grep -qF "If it doesn't, add Mewla from this panel" <<<"$sheet" && ! grep -qF "macOS then lists" <<<"$sheet"; then
      verdict ok "Reset's sheet says what to do if macOS does not list Mewla again, and promises nothing"
    else verdict NOT "Reset's sheet still promises macOS lists Mewla again, or says no way in"; fi
    shot reset-confirm
    rows_before=$(rows)
    mark
    "$work/ax" press-near "$id" Cancel "Reset Mewla's Accessibility entry?" 2>&1 | tee -a "$walk" || say "could not press the sheet's Cancel"
    sleep 3
    [[ "$(rows)" == "$rows_before" ]] && verdict ok "Cancel changed nothing in TCC" || verdict NOT "Cancel changed TCC: $rows_before -> $(rows)"
    since | grep -q "cancelled Reset" && verdict ok "Cancel is logged as the person's" || verdict NOT "no Cancel in the app's log"
    since | grep -q "the person resets" && verdict NOT "Reset ran on Cancel" || true
    # The keyboard: Return (Cancel is the default button) and Escape, each on a sheet shown again. Reset has no key.
    for key in "36 Return" "53 Escape"; do
      set -- $key
      mark
      "$work/ax" press "$id" "Reset Mewla's entry…" >/dev/null 2>&1 || say "could not press Reset again"
      if wait_text "Reset Mewla's Accessibility entry?" 5; then
        since | grep -o "the panel is key: [a-z]*" | tail -1 | sed "s/^/   $2: /" | tee -a "$walk"
        "$work/key" "$1"
        sleep 2
        shot "reset-$2"
        if ! "$work/ax" texts "$id" 2>/dev/null | grep -qF "Reset Mewla's Accessibility entry?" && since | grep -q "cancelled Reset"; then
          verdict ok "$2 reached Reset's sheet and cancelled it"
        else verdict NOT "$2 did not cancel Reset's sheet"; fi
        [[ "$(rows)" == "$rows_before" ]] && verdict ok "$2: nothing changed in TCC" || verdict NOT "$2 changed TCC: $rows_before -> $(rows)"
        # A sheet left up (a key that went elsewhere) is cancelled by its button, never by Reset.
        "$work/ax" texts "$id" 2>/dev/null | grep -qF "Reset Mewla's Accessibility entry?" \
          && "$work/ax" press-near "$id" Cancel "Reset Mewla's Accessibility entry?" >/dev/null 2>&1
      else verdict NOT "Reset's sheet did not come up again for $2"; fi
    done
    app_log | grep -q "the person resets" && verdict NOT "a reset ran in this walk" || verdict ok "no reset ran in this walk: shown and cancelled only"
  else verdict NOT "Reset ran or vanished without asking first"; fi
else
  say "no Reset in the help (Accessibility rows: $(listed_for kTCCServiceAccessibility))"
fi
quit_settings

# 7b. A, then B, then A again, from Permissions: each press replaces the guide before; only the last one's panel
# stays, for its own permission. Then the person closes that panel: what the app reads after resumes nothing of it.
open_gui '{"settings":"permissions"}'
sleep 3
mark
press_allow "Screen recording"; sleep 1
press_allow "Accessibility"; sleep 1
press_allow "Screen recording"
for _ in $(seq 1 20); do settings_up && break; sleep 0.5; done
sleep 4
shot a-b-a
note_windows 7b-a-b-a
guide_lines 8
replaced=$(since | grep -cE "permission guide: (panel [0-9]+ replaced|[0-9]+ for [A-Za-z]+ decided after a later press)" || true)
last=$(since | grep -oE "permission guide: panel [0-9]+ for [A-Za-z]+" | tail -1)
[[ "$last" == *ScreenRecording ]] && verdict ok "A, B, A: the last press's panel is Screen Recording's ($last); $replaced earlier guides replaced" \
  || verdict NOT "A, B, A: the last panel is not Screen Recording's ($last)"
"$work/ax" texts com.apple.systempreferences 2>/dev/null | grep -qE "Screen (& System Audio )?Recording" && verdict ok "A, B, A: System Settings shows Screen Recording's list, where the panel's words point" \
  || verdict info "A, B, A: could not read System Settings' pane title"
mark
"$work/ax" close-small "$id" 2>&1 | tee -a "$walk"
sleep 3
since | grep -qE "permission guide: panel [0-9]+ closed" && verdict ok "the person's close ends that guide (closed)" || verdict NOT "no close of the panel in the app's log"
panel_up && verdict NOT "the panel came back after the person closed it" || verdict ok "the panel stays closed"
shot panel-closed
quit_settings

# 7c. The bridge as the app calls it (devScript.bridge, client/ui/mac/bridgeProof.ts): two guides for Accessibility (A,
# then B), a late given for A, invalid calls, B's help opened on the panel, given for B, a third guide closed by its id.
# Each call and its raw reply is in the app's log; nothing is granted or reset (given is only the app's word).
open_gui '{"bridge":true}'
bridge() { since | grep -F "dev script: bridge $1 " | tail -1; }
for _ in $(seq 1 60); do since | grep -qE "dev script: bridge (waiting for help|failed)" && break; sleep 1; done
sleep 1
shot bridge-b
note_windows 7c-bridge-b
[[ "$(bridge "late given A")" == *"-> reply null" ]] && verdict ok "bridge: a late given for guide A is taken as a given (reply null), not as A's status" \
  || verdict NOT "bridge: a late given for A was answered otherwise: $(bridge "late given A")"
[[ "$(bridge "status B after late given A")" == *'"state":"shown"'* ]] && verdict ok "bridge: B's panel stays after A's late given" \
  || verdict NOT "bridge: B after A's late given: $(bridge "status B after late given A")"
errors=$(since | grep -F "dev script: bridge invalid " | grep -c -- "-> error " || true)
[[ "$errors" == 6 ]] && verdict ok "bridge: each of 6 invalid or unknown calls is an error" || verdict NOT "bridge: $errors of 6 invalid calls were errors"
[[ "$(bridge "status B after invalid")" == *'"state":"shown"'* ]] && verdict ok "bridge: B's panel stays after the invalid calls" \
  || verdict NOT "bridge: B after the invalid calls: $(bridge "status B after invalid")"
panel_up && verdict ok "bridge: B's panel on screen before its help" || verdict NOT "bridge: no panel on screen for B"
mark_help=$(app_log | wc -l)
"$work/ax" press "$id" "Can't find Mewla?" >/dev/null 2>&1 || say "could not press Can't find Mewla?"
for _ in $(seq 1 40); do since | grep -qE "dev script: bridge (done|failed)" && break; sleep 1; done
shot bridge-done
guide_lines 14
[[ "$(bridge "status B with help")" == *'"help":true'* ]] && verdict ok "bridge: with the panel's help open, B's status says help (the app's line leaves the switch)" \
  || verdict NOT "bridge: B's status with help: $(bridge "status B with help")"
[[ "$(bridge "given B")" == *"-> reply null" && "$(bridge "status B after given B")" == *'"state":"given"'* ]] \
  && verdict ok "bridge: given for B, by its id, ends B given" || verdict NOT "bridge: given B: $(bridge "given B") / $(bridge "status B after given B")"
[[ "$(bridge "status C after close C")" == *'"state":"closed"'* ]] && verdict ok "bridge: close by C's id closes C" \
  || verdict NOT "bridge: close C: $(bridge "status C after close C")"
sleep 2
panel_up && verdict NOT "bridge: a panel is still on screen at the end" || verdict ok "bridge: no panel left on screen"
app_log | tail -n +$((mark_help + 1)) | grep -q "permission guide: help opened" && verdict ok "bridge: the panel logged its help opened by the press" || verdict info "bridge: no help line in the app's log"
since | grep -F "dev script: bridge" > "$out/bridge.log" || true
app_log | grep -q "the person resets" && verdict NOT "a reset ran in this walk" || verdict ok "bridge: no reset ran"
note
quit_settings

# 6. Another computer's Fix (the daemon's own way, as a phone's Fix reaches it): asked already, so the list.
say "the daemon's logs: $(ls "$HOME/.mewla/logs" 2>/dev/null | tr '\n' ' ')"
"$cli" agent-use fix open_settings >/dev/null 2>&1 || true
sleep 4
note_windows 8-daemon-fix
daemon_lines 6
shot daemon-fix
quit_settings

# 6b. A Restart Mewla that left a grant waiting: the row's step asks the daemon for System Settings on that grant's list
# (macOS lists Mewla there already, so the host's guide has nothing to open), the grant named, not the status's first.
for want in "accessibility|Accessibility" "screen_recording|Screen & System Audio Recording"; do
  perm=${want%%|*}; title=${want#*|}
  settings_elsewhere
  "$cli" agent-use fix "open_settings:$perm" >/dev/null 2>&1 || say "agent-use fix open_settings:$perm failed"
  for _ in $(seq 1 20); do settings_up && break; sleep 0.5; done
  sleep 3
  shot "restart-step-$perm"
  pane=$(settings_pane)
  [[ "$pane" == "$title" ]] && verdict ok "after a restart, the step for $perm opens System Settings on $title"     || verdict NOT "after a restart, the step for $perm shows '$pane', not $title"
  quit_settings
done

finish

#!/usr/bin/env bash
# lane-only
# A Codex turn whose cells call a stored helper reads, on the phone, as what Codex ran, never "Use Tool" (owner 12-15:
# "Performed 4 other actions" opened onto four bare "Use Tool" rows). The Dev app loads the fixture
# client/ui/fixture/CodexHelperApp.tsx (the invented turn daemon/work/testdata/codexhelper/helper.jsonl as the daemon
# sends it, with a fake daemon of its own) from an `nsh dev` server of this checkout: the run's line keeps its failure
# count beside it, opens onto steps that name what they did, "Run code ×2" opens onto its two calls, and the opened
# GitHub API step shows its command with the token as •••. Light and dark pictures go to $OUT (default a fresh
# directory). The app is pointed back at the lane's dev server at the end.
#
#   client/scripts/phone.sh run flow codex-helper
set -euo pipefail
here="$(cd "$(dirname "$0")/.." && pwd)"
port="${CODEX_HELPER_PORT:-8897}"
lane_dev_port="${DEV_PORT:-8899}"
pkg="ai.mewla.preview.debug"
out="${OUT:-$(mktemp -d "${TMPDIR:-/tmp}/codex-helper-phone.XXXXXX")}"
mkdir -p "$out"
[[ "$port" != 8790 && "$port" != "$lane_dev_port" ]] || { echo "port $port is taken (8790 is the owner's)"; exit 1; }

# The screen's nodes as "id | text | description | x y" lines. uiautomator puts a value that holds a double quote in
# single quotes, so each attribute is read up to its own closing quote and the next attribute's name.
nodes() {
  local xml i
  for i in 1 2 3; do # a dump is now and then cut short: read a whole one
    xml=$(adb exec-out uiautomator dump /dev/tty 2> /dev/null || true)
    [[ "$xml" == *"</hierarchy>"* ]] && break
  done
  printf '%s' "$xml" | python3 -I -c '
import re, sys
def attr(n, name, after):
    m = re.search(r" " + name + r"=([\"\x27])(.*?)\1 " + after + r"=", n, re.S)
    return m.group(2).replace("\n", " ") if m else ""
for n in re.findall(r"<node index=.*?bounds=\"\[\d+,\d+\]\[\d+,\d+\]\"", sys.stdin.read(), re.S):
    x1, y1, x2, y2 = map(int, re.search(r"bounds=\"\[(\d+),(\d+)\]\[(\d+),(\d+)\]\"", n).groups())
    print(" | ".join((attr(n, "resource-id", "class"), attr(n, "text", "resource-id"), attr(n, "content-desc", "checkable"), f"{(x1 + x2) // 2} {(y1 + y2) // 2}")))'
}
# shows REGEX [SECS]: until a node matches.
shows() {
  local deadline=$((SECONDS + ${2:-15}))
  until nodes | grep -qE "$1"; do ((SECONDS < deadline)) || { echo "not shown: $1"; nodes > "$out/screen.txt"; exit 1; }; sleep 1; done
}
# lacks REGEX: no node matches.
lacks() { if nodes | grep -qE "$1"; then echo "shown, but must not be: $1"; nodes > "$out/screen.txt"; exit 1; fi; }
# tap REGEX: the last node that matches (the row itself, not its outer group); a row below the fold is scrolled in.
tap() {
  local at="" i
  for i in 1 2 3 4; do
    at=$(nodes | grep -E "$1" | tail -1 | awk -F' \\| ' '{print $NF}' || true)
    [[ -n "$at" ]] && break
    adb shell input swipe 540 1500 540 900 300; sleep 1
  done
  [[ -n "$at" ]] || { echo "nothing to tap: $1"; nodes > "$out/screen.txt"; exit 1; }
  adb shell input tap $at; sleep 1.5
}
load() { # load PORT: the Dev app loads what the dev server on PORT serves
  adb shell am start -a android.intent.action.VIEW -d "'mewla-dev://start?server=ws://10.0.2.2:$1/ws'" "$pkg" > /dev/null
  local deadline=$((SECONDS + 20))
  until nodes | grep -qE '\| Load \|'; do ((SECONDS < deadline)) || return 1; sleep 1; done
  tap '\| Load \|'
}
shot() { adb exec-out screencap -p > "$out/$1.png"; }

dev=""
trap 'adb shell cmd uimode night no > /dev/null 2>&1; [[ -n "$dev" ]] && kill "$dev" 2> /dev/null; load "$lane_dev_port" || true' EXIT
(cd "$here/../ui" && exec "${NSH_HOME:-$HOME/.nsh}/bin/nsh" dev --release --server-only --port "$port" fixture/CodexHelperApp.tsx) > "$out/dev.log" 2>&1 &
dev=$!
for _ in $(seq 1 120); do grep -q "dev server" "$out/dev.log" && break; sleep 1; done
load "$port"

# Folded: one line that counts what was done, with its failures beside it, not cut off.
shows '^ledger-run-failed \|.*3 failed' 60
shows '^activity \|.*Edited 1 file, ran 9 commands, read 2 files, 3 failed'
lacks 'Use Tool|other actions'
shot closed-light

# Open: each step says what it did to what; failures stay apart.
tap '^activity \|.*Edited 1 file'
shows '\| Read README\.md \|'
shows '\| Check run 4576, gh run view 4576'
shows '^ledger-step-failed \|.*Test cart, npm test -- cart, exit 1, failed'
shows '\| Navigate http://localhost:4173/cart'
shows '^ledger-step-failed \|.*Run code, failed'
shows '^ledger-step-failed \|.*Wait, failed'
shows '\| Run code, 2 times \|'
lacks 'Use Tool|eval\(load|store\('

# ×2 opens onto its two calls, and closes again.
tap '\| Run code, 2 times \|'
shows '^ledger-step-repeat-list'
[[ $(nodes | grep -cE '^ledger-step-row \|.*\| Run code \|') -eq 2 ]] || { echo "×2 did not open onto two calls"; exit 1; }
tap '\| Run code, 2 times \|'
lacks '^ledger-step-repeat-list'

# The GitHub API step opened: its command, the token masked.
tap '\| Call the GitHub API'
shows 'Bearer •••.*repos/acme/shop/actions/runs'
lacks 'abcdefghijklmnopqrstu'
shot open-light
adb shell cmd uimode night yes > /dev/null; sleep 3
shows 'Bearer •••'
shot open-dark
echo "pictures: $out"

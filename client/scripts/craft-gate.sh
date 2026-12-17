#!/usr/bin/env bash
# The craft gate's look (craft plan 12-06 §6.3): the fixed craft scenes (scripts/shots/craft.js) drawn headless, each
# beside the soft-final mock where the mock drew it (craft/mock/), and diffed against a baseline run (main's last, in CI).
# It never fails on a difference: it writes pairs.jpg, the diff images and report.md for a person to look at. It fails
# only when the scenes did not draw (the fixture app broke), which is a real fault.
#
#   client/scripts/craft-gate.sh OUT [BASELINE_DIR]
#
# The token lint (core/uiTokens.test.ts), the state matrix (core/stateMatrix.test.ts) and the budgets (nsh test's
# *Budget tests) are the blocking half of the gate; they run with the other tests.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
out="${1:?usage: craft-gate.sh OUT [BASELINE_DIR]}"
base="${2:-}"
mkdir -p "$out/shots"; out="$(cd "$out" && pwd)"
# One scene a run: `nsh test` ends a run at 30 s, and a hosted runner takes two to three times a laptop's time (12-17: brain and
# tray together were 14 s here and 31 s there). Each run starts the fixture afresh, so a scene never inherits another's page; a run
# that fails is tried once more (a stalled runner is not a broken fixture; one that fails twice is).
for scene in brain tray work sessions session computer calendar; do
  for attempt in 1 2; do
    if "$here/shots.sh" -o "$out/shots" -e "const SCENES = [\"$scene\"];
$(cat "$here/shots/craft.js")" > "$out/shots-$scene.log" 2>&1; then break; fi
    if ((attempt == 2)); then tail -20 "$out/shots-$scene.log" >&2; exit 1; fi
  done
done
count=$(find "$out/shots" -name '*.png' -not -name '*.sheet.png' | wc -l)
if ((count < 30)); then echo "craft-gate: only $count scene images drew (33 expected)" >&2; exit 1; fi
python3 -I "$here/craft-gate.py" "$out/shots" "$here/craft/mock" "$out" ${base:+"$base"}

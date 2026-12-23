#!/usr/bin/env bash
# Screen's keyboard and clipboard, end to end, on this Linux machine: the web app against an isolated daemon's agent
# screen, as a PC, as a Mac and as a phone, side by side (about a minute). The live daemon is never touched: each run
# has its own state, and a private network, so all can use the same port.
#
#   scripts/screen-keys/run.sh MEWLA [desktop|mac|phone ...]
#
# MEWLA is a build with the web app in it: scripts/build-web-ui.sh, then `go build -tags ghosttyvt` in daemon/
# (scripts/bench/agent-use/wav/vscreen.sh has the flags). Needs what vscreen.sh needs. Pictures and logs: OUT
# (default: a new temporary directory, printed).
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
VSCREEN="$HERE/../bench/agent-use/wav/vscreen.sh"
if [ "${1:-}" = --inside ]; then
  kind=$2
  ip link set lo up
  # WebRTC wants an address other than this machine's own loopback.
  ip link add d0 type dummy; ip addr add 10.9.9.9/24 dev d0; ip link set d0 up; ip route add default dev d0
  export V="$OUT/v-$kind" PWCORE="$HOME/.mewla/agent-use/playwright-mcp/node_modules/playwright-core"
  python3 -I -m http.server 8765 --bind 127.0.0.1 --directory "$OUT/site" >/dev/null 2>&1 & SITE=$!
  trap 'cp "$V/daemon.log" "$OUT/$kind.daemon.log" 2>/dev/null || true; kill $SITE; "$VSCREEN" stop "$V"' EXIT
  "$VSCREEN" start "$V" 1
  timeout 100 node "$HERE/check.mjs" "$kind"
  exit
fi
export VS_MEWLA=$(realpath "${1:?a mewla build with the web app}"); shift
[ $# -gt 0 ] || set -- desktop mac phone
export OUT=${OUT:-$(mktemp -d)}
mkdir -p "$OUT/site"; cp "$HERE/page.html" "$OUT/site/index.html"
pids=()
for kind in "$@"; do unshare --map-current-user --keep-caps -n "$0" --inside "$kind" >"$OUT/$kind.txt" 2>&1 & pids+=($!); done
bad=0
for pid in "${pids[@]}"; do wait "$pid" || bad=1; done
for kind in "$@"; do echo "== $kind: $(tail -1 "$OUT/$kind.txt")"; grep "^FAIL" "$OUT/$kind.txt" || true; done
echo "$OUT"
exit $bad

#!/usr/bin/env bash
# The computer restarts in place (what the dev runner does on every Go save, and `mewla update` on a daemon nothing
# supervises: control request daemon_upgrade) while the app is in front: how long the phone is without its connection,
# split into the daemon's part (its socket to the phone closed -> the new process answering /health again) and the
# app's part (answering again -> the phone connected). The owner's live dev daemon restarted 62 times on 12-09, so each
# second here is felt. LIMIT (default 3 s) bounds the app's part; the flow prints both.
# lane-only: restarts the lane's own test daemon.
set -euo pipefail
lane="${MEWLA_LANE_HOME:-$HOME/.mewla/lane}"
log="$lane/daemon.log"
port="${DAEMON_PORT:-9951}"
limit="${LIMIT:-3}"

sleep 3
lines=$(grep -c 'link_drop' "$log" || true)
asked=$(date +%s.%N)
python3 -I - "$lane/state/run/control.sock" <<'PY'
import json, socket, sys
s = socket.socket(socket.AF_UNIX)
s.settimeout(30)
s.connect(sys.argv[1])
s.sendall(json.dumps({"type": "daemon_upgrade"}).encode() + b"\n")
reply = json.loads(s.makefile().readline())
if not reply.get("ok"):
    sys.exit(f"daemon_upgrade refused: {reply}")
PY
# The daemon's part: from the moment its socket to the phone closes until /health answers on the new process.
closed=""; up=""
for _ in $(seq 1 1200); do
  now=$(date +%s.%N)
  if [[ -z "$closed" ]] && ! (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then closed=$now; fi
  if [[ -n "$closed" ]] && curl -s -o /dev/null -m 1 "http://127.0.0.1:$port/health"; then up=$(date +%s.%N); break; fi
  sleep 0.05
done
[[ -n "$up" ]] || { echo "the daemon did not answer again within the flow's time"; exit 1; }
for _ in $(seq 1 600); do
  if (( $(grep -c 'link_drop' "$log" || true) > lines )); then break; fi
  sleep 0.05
done
back=$(date +%s.%N)
line=$(grep 'link_drop' "$log" | tail -1)
python3 -I - "$asked" "$closed" "$up" "$back" "$limit" "$line" <<'PY'
import sys
asked, closed, up, back, limit = map(float, sys.argv[1:6])
line = sys.argv[6]
fields = dict(f.split("=", 1) for f in line.split('"detail":"', 1)[-1].rstrip('"}\n').split() if "=" in f)
app = back - up
print(f"drain={closed - asked:.1f}s daemon_down={up - closed:.1f}s app_redial={app:.1f}s phone_down={fields.get('down', '?')} "
      f"why={fields.get('why', '?')} attempts={fields.get('attempts', '?')}")
sys.exit(0 if app <= limit else f"the app came back {app:.1f}s after the daemon (more than {limit:g})")
PY

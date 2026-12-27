#!/usr/bin/env bash
# What is left of Mewla Dev's daemon when macos-app.yml's "Mewla Dev runs and shows its windows" fails: on 12-27 a start
# never reached its daemon, nothing said why, and it could not be made to happen again. To be taken while the app runs:
# it does not wait for its daemon, so one that ended stays a zombie, whose status only `ps` still has.
# Anyone can read the artifact this goes into: of the runner's processes only the program's name, arguments only of what
# runs from the state's folder, without its settings and tokens, and nobody's environment.
# Usage: daemon-evidence.sh <state root> <host:port> <out dir>. It never fails the step that asks.
set -uo pipefail
state=$1
port=${2##*:}
out=$3
mkdir -p "$out"

# Every process, with the exit or stop status (`xstat`, hex: 100 is exit code 1, 9 is SIGKILL) of the ended ones.
ps -axo pid,ppid,stat,xstat,lstart,etime,comm > "$out/processes.txt" 2>&1
own() {
  local pids
  pids=$(pgrep -f "$1" | paste -sd, -)
  [ -n "$pids" ] || { echo "none runs"; return; }
  ps -ww -o pid,ppid,stat,xstat,etime,command -p "$pids" |
    sed -E 's/(--settings[= ]).*/\1(left out)/; s/([Tt]oken|TOKEN|[Ss]ecret|SECRET|[Pp]assword|KEY|[Kk]ey)([A-Za-z_]*["=: ]+)[^ ,"]+/\1\2(left out)/g'
}
{
  echo "== the daemon"
  serving=$(pgrep -f "mewla serve -addr [^ ]*:$port" || true)
  own "mewla serve -addr [^ ]*:$port"
  echo "== what else runs from its folder"
  own "$(dirname "$state")/"
  echo "== ended, not waited for (stat Z), with their status"
  awk 'NR == 1 || $3 ~ /^Z/' "$out/processes.txt"
  echo "== port $port"
  sudo -n lsof -nP -iTCP:"$port" 2>&1 || echo "nobody has it"
  echo "== the state's locks"
  find "$state" -name "*.lock" -exec sudo -n lsof -nP {} + 2>&1 || echo "nobody holds one"
} > "$out/state.txt" 2>&1
# One that runs and does not listen: where it stands.
for pid in ${serving:-}; do sample "$pid" 2 -file "$out/sample-$pid.txt" > /dev/null 2>&1; done
cp -R "$state/logs" "$out/logs" 2>/dev/null || echo "no log in $state/logs" >> "$out/state.txt"
for dir in "$HOME/Library/Logs/DiagnosticReports" /Library/Logs/DiagnosticReports; do
  find "$dir" -iname "*mewla*" -mmin -60 -exec cp {} "$out/" \; 2>/dev/null
done

cut -c1-240 "$out/state.txt"
echo "== the daemon's last lines"
tail -n 60 "$state/logs/app-daemon.log" 2>/dev/null | cut -c1-400
exit 0

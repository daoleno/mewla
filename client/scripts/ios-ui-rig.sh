#!/usr/bin/env bash
# The daemon the iOS UI tests pair with (client/ios/UITests/CardFlowUITests.swift): an isolated `mewla serve` on
# loopback with cards on (Labs), a stub Claude (client/ios/UITests/stub-agent.c) and one Session, "Cards", whose
# reply is a module card (client/ios/Tests/GenuiCardFixture.card, the guide's calculator before answers). The stub answers every
# message it is sent with "Got it: <its first line>", so a press on the card shows the agent going on.
#
#   client/scripts/ios-ui-rig.sh up MEWLA DIR PORT [ADDRESS]   start it; prints the pairing link (also DIR/pair-link)
#   client/scripts/ios-ui-rig.sh watch DIR                     while it runs: where the daemon stands, every 5 s, in DIR/stood
#   client/scripts/ios-ui-rig.sh down DIR                      stop what `up` started (by the pids it wrote)
#
# MEWLA is a mewla built with the terminal (-tags ghosttyvt); DIR a new directory outside a temporary one (a
# delegated Session refuses a volatile folder); ADDRESS what the phone dials (default http://127.0.0.1:PORT, which a
# Simulator on the same Mac reaches). It writes nothing outside DIR and never touches another daemon.
set -euo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"

case "${1:-}" in
  up)
    mewla="$(cd "$(dirname "$2")" && pwd)/$(basename "$2")"; dir="$3"; port="$4"; address="${5:-http://127.0.0.1:$4}"
    mkdir -p "$dir"
    dir="$(cd "$dir" && pwd)"
    mkdir -p "$dir/home" "$dir/state" "$dir/bin" "$dir/run" "$dir/work"
    chmod 700 "$dir/run"
    cc -O2 -Wall -Werror -o "$dir/bin/claude" "$root/client/ios/UITests/stub-agent.c"
    echo "127.0.0.1:$((port + 1))" > "$dir/debug-addr"
    # Linux only: a daemon without systemd-run keeps its Sessions in its own process tree.
    printf '#!/bin/sh\nexit 1\n' > "$dir/bin/systemd-run"
    chmod +x "$dir/bin/systemd-run"
    # Brain's host is a grok that answers nothing (as phone.sh's): Brain has its composer and says nothing back.
    printf '#!/bin/sh\n[ "$1" = --version ] && { echo 0.0.0-rig; exit 0; }\nexec sleep 86400\n' > "$dir/bin/grok"
    chmod +x "$dir/bin/grok"
    printf '[[executors]]\nname = "%s"\ncommand = "%s"\nkind = "%s"\n' claude "$dir/bin/claude" claude grok "$dir/bin/grok" grok > "$dir/state/executors.toml"
    echo '{"enabled":true}' > "$dir/state/genui.json"
    : > "$dir/home/.zshrc"
    reply="$dir/home/stub-reply.md"
    {
      printf 'Here is how $10,000 grows. Move the rate and the years:\n\n```mewla-ui\n'
      cat "$root/client/ios/Tests/GenuiCardFixture.card"
      printf '```\n\nPick the plan you like.\n'
    } > "$reply"
    grep -q 'Use this plan' "$reply" || { echo "ios-ui-rig: the card has no \"Use this plan\"" >&2; exit 1; }
    run() { env -i HOME="$dir/home" PATH="$dir/bin:/usr/bin:/bin:/usr/sbin:/sbin" TERM=xterm-256color "$@"; }
    (
      cd "$dir/home"
      run XDG_RUNTIME_DIR="$dir/run" MEWLA_BRAIN_HOST_EXECUTOR=grok MEWLA_NO_AUTOUPDATE=1 MEWLA_NO_COMPUTERS=1 \
        MEWLA_NO_CONFIG_TAKEOVER=1 MEWLA_USAGE_URL=http://127.0.0.1:9 MEWLA_PPROF_ADDR="127.0.0.1:$((port + 1))" \
        "$mewla" serve -addr "127.0.0.1:$port" -loopback-only -state-dir "$dir/state" > "$dir/daemon.log" 2>&1 < /dev/null &
      echo $! > "$dir/daemon.pid"
    )
    for _ in $(seq 1 90); do
      (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null && break
      sleep 1
    done
    (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null || { tail -20 "$dir/daemon.log" >&2; echo "ios-ui-rig: the daemon did not listen" >&2; exit 1; }
    run "$mewla" worker spawn -state-dir "$dir/state" -new-thing Cards -name Cards -executor claude -cwd "$dir/work" -profile quick > "$dir/spawn.json"
    grep -q '"ok": true' "$dir/spawn.json" || { cat "$dir/spawn.json" >&2; exit 1; }
    # The stub writes the first exchange as it starts.
    for _ in $(seq 1 60); do
      ls "$dir/home/.claude/projects/"*/*.jsonl > /dev/null 2>&1 && break
      sleep 1
    done
    ls "$dir/home/.claude/projects/"*/*.jsonl > /dev/null 2>&1 || { echo "ios-ui-rig: the stub agent wrote no transcript" >&2; exit 1; }
    run "$mewla" pair -json -state-dir "$dir/state" "$address" > "$dir/pair.json"
    python3 -I -c 'import json,sys; print(json.load(open(sys.argv[1]))["phone_link"])' "$dir/pair.json" > "$dir/pair-link"
    cat "$dir/pair-link"
    ;;
  watch)
    # On 12-28 the daemon took two minutes to hand a press on, was done before the test had ended, and its log did not
    # say what it had waited for. So its goroutines are read while the test runs, with the programs that run then (names
    # only); a daemon that does not answer in 4 s is a finding too.
    dir="$2"; stood="$dir/stood"; addr="$(cat "$dir/debug-addr")"; daemon="$(cat "$dir/daemon.pid")"
    mkdir -p "$stood"
    while kill -0 "$daemon" 2>/dev/null; do
      at="$(date -u +%H%M%S)"
      curl -sf -m 4 "http://$addr/debug/pprof/goroutine?debug=2" > "$stood/$at-goroutines.txt" || echo "no answer in 4 s" >> "$stood/$at-goroutines.txt"
      ps -axo pid,ppid,stat,etime,comm > "$stood/$at-processes.txt" 2>&1 || true
      sleep 5
    done
    ;;
  down)
    dir="$2"
    [ -f "$dir/daemon.pid" ] && kill "$(cat "$dir/daemon.pid")" 2>/dev/null || true
    # The Session host and the stub outlive `serve`: every process this rig started runs a program from DIR.
    for pid in $(pgrep -f "$dir/" || true); do
      [ "$pid" != "$$" ] && [ "$pid" != "$PPID" ] && kill "$pid" 2>/dev/null || true
    done
    ;;
  *)
    sed -n '2,14p' "$0" >&2
    exit 2
    ;;
esac

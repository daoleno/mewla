#!/usr/bin/env bash
# The daemon the iOS UI test pairs with (client/ios/UITests/CardFlowUITests.swift): an isolated `mewla serve` on
# loopback with cards on (Labs), a stub Claude (client/ios/UITests/stub-agent.c) and one Session, "Cards", whose
# reply is the guide's first card (daemon/genui/guide.md, "Calculator with a live chart"). The stub answers every
# message it is sent with "Got it: <its first line>", so a press on the card shows the agent going on.
#
#   client/scripts/ios-ui-rig.sh up MEWLA DIR PORT [ADDRESS]   start it; prints the pairing link (also DIR/pair-link)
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
    # Linux only: a daemon without systemd-run keeps its Sessions in its own process tree.
    printf '#!/bin/sh\nexit 1\n' > "$dir/bin/systemd-run"
    chmod +x "$dir/bin/systemd-run"
    printf '[[executors]]\nname = "claude"\ncommand = "%s"\nkind = "claude"\n' "$dir/bin/claude" > "$dir/state/executors.toml"
    echo '{"enabled":true}' > "$dir/state/genui.json"
    : > "$dir/home/.zshrc"
    reply="$dir/home/stub-reply.md"
    {
      printf 'Here is how $10,000 grows. Move the rate and the years:\n\n```mewla-ui\n'
      awk '/^1\. Calculator/{f=1;next} f&&/^```mewla-ui/{g=1;next} g&&/^```/{exit} g{print}' "$root/daemon/genui/guide.md"
      printf '```\n\nPick the plan you like.\n'
    } > "$reply"
    grep -q 'Use this plan' "$reply" || { echo "ios-ui-rig: the guide's first card has no \"Use this plan\"" >&2; exit 1; }
    run() { env -i HOME="$dir/home" PATH="$dir/bin:/usr/bin:/bin:/usr/sbin:/sbin" TERM=xterm-256color "$@"; }
    (
      cd "$dir/home"
      run XDG_RUNTIME_DIR="$dir/run" MEWLA_BRAIN_HOST_EXECUTOR=none MEWLA_NO_AUTOUPDATE=1 MEWLA_NO_COMPUTERS=1 \
        MEWLA_NO_CONFIG_TAKEOVER=1 MEWLA_USAGE_URL=http://127.0.0.1:9 \
        "$mewla" serve -addr "127.0.0.1:$port" -loopback-only -state-dir "$dir/state" > "$dir/daemon.log" 2>&1 < /dev/null &
      echo $! > "$dir/daemon.pid"
    )
    for _ in $(seq 1 90); do
      (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null && break
      sleep 1
    done
    (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null || { tail -20 "$dir/daemon.log" >&2; echo "ios-ui-rig: the daemon did not listen" >&2; exit 1; }
    run "$mewla" worker spawn -state-dir "$dir/state" -name Cards -executor claude -cwd "$dir/work" -profile quick > "$dir/spawn.json"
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
  down)
    dir="$2"
    [ -f "$dir/daemon.pid" ] && kill "$(cat "$dir/daemon.pid")" 2>/dev/null || true
    # The Session host and the stub outlive `serve`: every process this rig started runs a program from DIR.
    for pid in $(pgrep -f "$dir/" || true); do
      [ "$pid" != "$$" ] && [ "$pid" != "$PPID" ] && kill "$pid" 2>/dev/null || true
    done
    ;;
  *)
    sed -n '2,13p' "$0" >&2
    exit 2
    ;;
esac

#!/usr/bin/env bash
# Latency gate: the Mewla-owned waits a person feels, on an invented Brain.
#
#   scripts/bench/latency/run.sh [mewla-binary ...]
#
# With no binary it builds this checkout's daemon. Each binary gets its own
# isolated daemon (scratch HOME, state dir and port, no Brain host, no update,
# no config takeover, no systemd) on the same invented fixture
# (daemon/brain/latency_bench_test.go: only counts and ratios follow a
# long-lived Brain), and the script prints p50/p95 per path plus idle CPU and
# memory. Pass two binaries (old new) to compare them side by side.
#
# Store-level numbers: cd daemon && go test ./brain -run '^$' -bench Latency
#
# Never touches the live daemon: no shared socket, port, HOME or tmux.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../../.." && pwd)"
RUNS="${MEWLA_LATENCY_RUNS:-25}"
IDLE_SECONDS="${MEWLA_LATENCY_IDLE:-20}"

scratch="$(mktemp -d /tmp/mlb.XXXXXX)"
pids=()
cleanup() {
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  # The session host outlives serve; stop the ones this run started.
  for f in "$scratch"/*/home/host-pids; do
    [[ -f "$f" ]] && xargs -r kill <"$f" 2>/dev/null || true
  done
  rm -rf -- "$scratch"
}
trap cleanup EXIT

binaries=("$@")
if [[ ${#binaries[@]} -eq 0 ]]; then
  echo "building daemon…" >&2
  (cd "$ROOT/daemon" && CGO_ENABLED=0 go build -o "$scratch/mewla" ./cmd/mewla)
  binaries=("$scratch/mewla")
fi

echo "writing invented Brain fixture…" >&2
fixture="$scratch/fixture"
mkdir -p "$fixture"
(cd "$ROOT/daemon" && MEWLA_LATENCY_FIXTURE_DIR="$fixture/brain" \
  go test ./brain -run '^TestWriteLatencyFixture$' -count=1 >/dev/null)

# The web UI row needs a built web UI (scripts/build-web-ui.sh).
for dir in "${MEWLA_DEV_WEB_UI_DIR:-}" "$ROOT/daemon/webui/dist"; do
  if [[ -n "$dir" && -f "$dir/index.html.gz" ]]; then export MEWLA_DEV_WEB_UI_DIR="$dir"; break; fi
done

python3 -I "$ROOT/scripts/bench/latency/measure.py" \
  --scratch "$scratch" --fixture "$fixture" --runs "$RUNS" --idle "$IDLE_SECONDS" \
  "${binaries[@]}"

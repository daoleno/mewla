#!/usr/bin/env bash
# Model-check the TLA+ specs in spec/tla with the pinned TLC.
#
#   spec/check.sh              every config in spec/tla
#   spec/check.sh NAME...      only these configs (file names without .cfg)
#
# Each config's first line says what it expects: "must hold" (no error) or
# "must find" (a pre-fix switch is on and TLC must report the counterexample
# the fix removed). Either surprise fails the run. TLC runs with TLC_WORKERS
# workers (default 2: the dev machine is shared) under nice.
#
# The Go-level checks of the same invariants run with `go test ./...`
# (daemon/lifecycle/lifecycle_model_test.go, daemon/calendar/calendar_model_test.go);
# spec/INVARIANTS.md maps each invariant to its checks.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
version=1.7.4
sha=936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88
cache=${XDG_CACHE_HOME:-$HOME/.cache}/mewla/spec
jar=${TLA2TOOLS_JAR:-$cache/tla2tools-$version.jar}

if [ ! -f "$jar" ] || ! echo "$sha  $jar" | sha256sum -c --status; then
  mkdir -p "$cache"
  tmp=$(mktemp "$cache/tla2tools.XXXXXX")
  curl -fsSL --retry 3 -o "$tmp" "https://github.com/tlaplus/tlaplus/releases/download/v$version/tla2tools.jar"
  echo "$sha  $tmp" | sha256sum -c --status || { rm -f "$tmp"; echo "tla2tools.jar checksum mismatch" >&2; exit 1; }
  mv "$tmp" "$jar"
fi

cd "$here/tla"
if [ $# -gt 0 ]; then
  configs=("$@")
else
  configs=()
  for cfg in *.cfg; do configs+=("${cfg%.cfg}"); done
fi

failed=0
for name in "${configs[@]}"; do
  cfg=$name.cfg
  module=${name%%_*}
  expect=hold
  head -1 "$cfg" | grep -q "must find" && expect="find"
  meta=$(mktemp -d "${TMPDIR:-/tmp}/tlc.XXXXXX")
  start=$(date +%s)
  set +e
  out=$(nice -n 19 java -XX:+UseParallelGC -Xmx"${TLC_HEAP:-3g}" -cp "$jar" tlc2.TLC \
    -workers "${TLC_WORKERS:-2}" -metadir "$meta" -config "$cfg" "$module.tla" 2>&1)
  code=$?
  set -e
  rm -rf "$meta"
  secs=$(( $(date +%s) - start ))
  states=$(echo "$out" | grep -oE '[0-9]+ distinct states found' | tail -1)
  if echo "$out" | grep -qE 'is violated|properties were violated'; then
    got="find"
  elif [ $code -eq 0 ] && echo "$out" | grep -q 'No error has been found'; then
    got=hold
  else
    echo "$out" | tail -20
    echo "FAIL $name: TLC exited $code without a verdict" >&2
    failed=1
    continue
  fi
  if [ "$got" = "$expect" ]; then
    echo "ok   $name ($expect; ${states:-?}; ${secs}s)"
  else
    echo "$out" | grep -E 'Error|violated|^State [0-9]+:' | head -40
    echo "FAIL $name: expected it to $expect, TLC says $got" >&2
    failed=1
  fi
done
exit $failed

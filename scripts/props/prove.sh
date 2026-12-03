#!/usr/bin/env bash
# prove.sh SHA TESTFILE RUNREGEX [PATCH]
# Runs the property test at SHA^ (with optional seam patch applied) and at the C worktree.
# PRE: scratch worktree dir for the parent (created on first use). Rows go to $PROOFS (default $TMPDIR/proofs.tsv).
set -u
SHA=$1 TESTFILE=$2 RUN=$3 PATCH=${4:+$(realpath "$4")}
C=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
PRE=${PRE:?set PRE to your own scratch dir}
PROOFS=${PROOFS:-$TMPDIR/proofs.tsv}
LOG=${PRE}.logs; mkdir -p "$LOG"
if [ ! -e "$PRE/.git" ]; then git -C "$C" worktree add --detach "$PRE" "$SHA^" >/dev/null 2>&1 || exit 2; fi
git -C "$PRE" checkout -q --force --detach "$SHA^" && git -C "$PRE" clean -qfdx -e node_modules
mkdir -p "$PRE/$(dirname "$TESTFILE")"
cp "$C/$TESTFILE" "$PRE/$TESTFILE"
if [ -n "$PATCH" ]; then git -C "$PRE" apply --3way "$PATCH" 2>"$LOG/$SHA.patch.err" || git -C "$PRE" apply "$PATCH" || { echo "patch failed"; exit 3; }; fi
run() { # dir -> status
  local dir=$1 out=$2
  case "$TESTFILE" in
    daemon/*)
      local pkg=./$(dirname "${TESTFILE#daemon/}")
      ( cd "$dir/daemon" && { grep -q pgregory.net/rapid go.mod || GOFLAGS=-mod=mod go get pgregory.net/rapid@v1.2.0 >/dev/null 2>&1; } && nice -n 19 timeout 900 go test -count=1 -run "$RUN" "$pkg" ) >"$out" 2>&1 ;;
    client/ui/*)
      # NSH app tests (nsh/test, fast-check from the root node_modules); the same ~/.nsh/bin/nsh in both trees.
      [ -e "$dir/node_modules" ] || ln -s "$C/node_modules" "$dir/node_modules"
      ( cd "$dir/client/ui" && nice -n 19 timeout 600 "$HOME/.nsh/bin/nsh" test "${TESTFILE#client/ui/}" --filter "$RUN" ) >"$out" 2>&1 ;;
    client/*)
      [ -e "$dir/node_modules" ] || ln -s "$C/node_modules" "$dir/node_modules"
      ( cd "$dir/client" && nice -n 19 timeout 600 bun test "${TESTFILE#client/}" -t "$RUN" ) >"$out" 2>&1 ;;
  esac
  echo $?
}
pre=$(run "$PRE" "$LOG/$SHA.pre.log"); now=$(run "$C" "$LOG/$SHA.now.log")
# A build failure at the parent is not a fails-before.
kind=fail
if [ "$pre" != 0 ] && grep -qE '\[build failed\]|cannot find|undefined:|SyntaxError|Cannot find module|Export named|MISSING_EXPORT|Module not found|building .* failed' "$LOG/$SHA.pre.log"; then kind=BUILD; fi
verdict="✗"; [ "$pre" != 0 ] && [ "$kind" = fail ] && [ "$now" = 0 ] && verdict="✓"
printf '%s\t%s\t%s\tpre=%s(%s)\tnow=%s\t%s\n' "$SHA" "$TESTFILE" "$RUN" "$pre" "$kind" "$now" "$verdict" | tee -a "$PROOFS"
echo "logs: $LOG/$SHA.pre.log $LOG/$SHA.now.log"

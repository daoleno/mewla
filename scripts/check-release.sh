#!/usr/bin/env bash
# CI's "Release identity and scripts" job, run before every push (AGENTS.md): the version
# sources agree, What's New and its copies are current, no two names differ only in letter
# case, and the release scripts' tests pass.
# About 5 s, no network, no token.
set -euo pipefail

cd "$(dirname "$0")/.."
export PYTHONDONTWRITEBYTECODE=1
export MEWLA_BUILD_TMPDIR="${MEWLA_BUILD_TMPDIR:-${TMPDIR:-/tmp}/mewla-build}"
mkdir -p "$MEWLA_BUILD_TMPDIR"

./scripts/verify-release-identity.sh
python3 scripts/release-notes.py --check
python3 scripts/check-path-case.py
python3 -m unittest discover -s scripts/tests -p 'test_*.py'

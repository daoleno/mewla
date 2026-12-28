#!/usr/bin/env bash
# The app builds with no unknown class (scripts/nsh-strict.py), on the phones' type table and on the Mac's.
# Android's and iOS's build files run NSH themselves, and editing them would end over-the-air updates until the next
# app release (scripts/lib/ota.py native_key), so their UI is held here, in CI, on the same client/ui they build.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
nsh="${NSH:-${NSH_HOME:-$HOME/.nsh}/bin/nsh}"
work="$(mktemp -d "${TMPDIR:-/tmp}/check-classes.XXXXXX")"
trap 'rm -rf "$work"' EXIT
build() { python3 -I "$root/scripts/nsh-strict.py" "$nsh" build --release -o "$@"; }

echo "== the phones' type table (Android, iOS, web, over-the-air packages)"
build "$work/phone" "$root/client/ui"
echo "== the Mac's type table"
mkdir -p "$work/src"
rsync -a --exclude .nsh --exclude node_modules "$root/client/core" "$root/client/ui" "$work/src/"
python3 -I "$root/client/macos/scripts/mac-ui-config.py" "$work/src/ui/nsh.json" "$root/client/macos/density.json"
build "$work/mac" "$work/src/ui"

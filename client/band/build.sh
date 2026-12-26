#!/usr/bin/env bash
# Builds the band app: build.sh <out.rpk>. The tool cannot leave a package unsigned, so it signs with a key made here and thrown away;
# sign.mjs puts ours in its place, where the tool never runs. Needs `npm ci --ignore-scripts` in this folder, node and openssl.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd); out=$(realpath -m "$1"); work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
cp -r "$here/src" "$here/package.json" "$work/"; ln -s "$here/node_modules" "$work/node_modules"
mkdir -p "$work/sign"
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj "/CN=thrown away" -keyout "$work/sign/private.pem" -out "$work/sign/certificate.pem" 2>/dev/null
(cd "$work" && node node_modules/aiot-toolkit/lib/bin.js release > build.log 2>&1) || { cat "$work/build.log" >&2; exit 1; }
cp "$work"/dist/ai.mewla.release.*.rpk "$out"
[ -z "${KEEP_KEY:-}" ] || cp "$work"/sign/*.pem "$KEEP_KEY/"   # sign.test.mjs: the same key again must give the same bytes

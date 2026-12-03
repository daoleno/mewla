#!/usr/bin/env bash
# Signs a Mewla Dev build on the Mac that runs it with that Mac's one Mewla Dev identity, so every rebuild keeps the
# grants given to the first (Accessibility, Screen Recording: one Touch ID per Mac, ever).
#
#   client/macos/scripts/dev-sign.sh "/path/to/Mewla Dev.app"
#
# Why: in CI package.sh signs ad hoc (a runner has no identity), and an ad hoc build's designated requirement is its
# own cdhash, which every build changes; TCC then sees a new app and the grants are gone. Signed here, the requirement
# is `identifier "com.daoleno.mewla.dev" and certificate leaf = H"…"`, the same for every build this Mac signs.
# `package.sh --dev` run on a Mac outside CI calls this itself; a Mewla Dev from a CI artifact is signed with it by hand.
#
# The identity is made the first time: a self-signed code signing certificate ("Mewla Dev Code Signing", 10 years)
# in a keychain of its own (~/Library/Keychains/mewla-dev-signing.keychain-db, not in the search list), its random
# password in ~/.config/mewla-dev-signing/password (0600). Nothing else is touched: not the login keychain, not the
# installed Mewla.app, not TCC. Mewla Dev only: the release is signed with Developer ID.
set -euo pipefail
app="${1:?usage: dev-sign.sh \"/path/to/Mewla Dev.app\"}"
[[ "$(uname)" == Darwin ]] || { echo "dev-sign.sh runs on a Mac" >&2; exit 2; }
id="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "$app/Contents/Info.plist")"
[[ "$id" == com.daoleno.mewla.dev ]] || { echo "dev-sign.sh signs Mewla Dev only, not $id" >&2; exit 2; }

name="Mewla Dev Code Signing"
keychain="$HOME/Library/Keychains/mewla-dev-signing.keychain-db"
dir="$HOME/.config/mewla-dev-signing"
pass="$dir/password"
if [[ ! -f "$keychain" ]]; then
  mkdir -p "$dir"; chmod 700 "$dir"
  ( umask 077; head -c 24 /dev/urandom | base64 > "$pass" )
  work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
  cat > "$work/cert.cnf" <<EOF
[req]
distinguished_name=dn
x509_extensions=ext
prompt=no
[dn]
CN=$name
[ext]
keyUsage=critical,digitalSignature
extendedKeyUsage=critical,codeSigning
basicConstraints=critical,CA:false
EOF
  openssl req -x509 -newkey rsa:2048 -nodes -keyout "$work/key.pem" -out "$work/cert.pem" -days 3650 -config "$work/cert.cnf" 2>/dev/null
  openssl pkcs12 -export -inkey "$work/key.pem" -in "$work/cert.pem" -out "$work/id.p12" -passout pass:dev -name "$name" 2>/dev/null
  security create-keychain -p "$(cat "$pass")" "$keychain"
  security set-keychain-settings "$keychain"
  security import "$work/id.p12" -k "$keychain" -P dev -T /usr/bin/codesign >/dev/null
  security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$(cat "$pass")" "$keychain" >/dev/null
  echo "made the identity \"$name\" in $keychain"
fi
security unlock-keychain -p "$(cat "$pass")" "$keychain"
# As package.sh: the daemon helper with its own identifier, then the bundle.
codesign --force --sign "$name" --keychain "$keychain" --identifier "$id.daemon" "$app/Contents/Helpers/mewla"
codesign --force --sign "$name" --keychain "$keychain" "$app"
codesign --verify --deep --strict "$app"
codesign -d -r- "$app" 2>&1 | sed -n 's/^#* *designated => /designated => /p'

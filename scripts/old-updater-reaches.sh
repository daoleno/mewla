#!/usr/bin/env bash
# old-updater-reaches.sh OLD_TAG NEW_VERSION [STAGE_DIR]
# The phones people have take this release: the OLD release's own Android update reader (its client/core/update/appUpdate.ts
# with its built-in release key) runs on the NEW release's signed manifest, then the APK that reader would download is
# checked: same sha256 and size as the manifest says, same package, higher versionCode, same signing certificate as OLD's APK.
# When NEW is another package than OLD (the first ai.mewla release over com.daoleno.mewla: a phone cannot update one id into the
# other), the old reader must read the manifest as no update at all, without a failure: the old app points at the new one
# instead (core/update/moved.ts), and that is what is checked.
# STAGE_DIR: the staged release (release-manifest.json, .sig, mewla-android-arm64-vNEW.apk) before it is published, as the
# release's stage job runs it; without it they are fetched from the GitHub release vNEW. OLD's APK comes from its release.
# Run from a mewla checkout that has OLD_TAG (fetched if missing). Needs bun, gh (GH_TOKEN), and the Android build-tools
# (ANDROID_HOME, else ~/Android/Sdk). Exit 0 = the old app's Update button reaches NEW.
set -euo pipefail
old=$1; new=$2; stage=${3:-}
repo=$(git rev-parse --show-toplevel)
gh_repo=${GITHUB_REPOSITORY:-daoleno/mewla}
t=$(mktemp -d); trap 'rm -rf -- "$t"' EXIT
mkdir -p "$t/rel" "$t/old"
git -C "$repo" rev-parse -q --verify "refs/tags/$old" > /dev/null ||
  git -C "$repo" fetch --no-tags --depth=1 origin "+refs/tags/$old:refs/tags/$old"
# All of OLD's client/core, whatever its reader imports: named files stopped v0.5.14, once v0.5.13's reader imported one more.
git -C "$repo" archive "$old" client/core | tar -xf - -C "$t" --strip-components=1
apk="mewla-android-arm64-v$new.apk"
gh_dl() { gh release download "$1" --repo "$gh_repo" -p "$2" -D "$3" --clobber; }
if [ -n "$stage" ]; then cp "$stage/release-manifest.json" "$stage/release-manifest.json.sig" "$stage/$apk" "$t/rel/"
else for f in release-manifest.json release-manifest.json.sig "$apk"; do gh_dl "v$new" "$f" "$t/rel"; done; fi
gh_dl "$old" "mewla-android-arm64-$old.apk" "$t/old"
cat > "$t/check.ts" <<'TS'
import { readFileSync } from "node:fs";
import { verifyAndroidUpdateManifest } from "./core/update/appUpdate";
const [dir] = process.argv.slice(2);
const a = await verifyAndroidUpdateManifest(readFileSync(`${dir}/release-manifest.json`), readFileSync(`${dir}/release-manifest.json.sig`));
if (!a) { console.log("NONE"); process.exit(0); }
console.log(JSON.stringify(a));
TS
art=$(cd "$t" && bun run check.ts "$t/rel")
echo "old $old reader: $art"
bt=$(ls -d "${ANDROID_HOME:-$HOME/Android/Sdk}"/build-tools/* | sort -V | tail -1)
badge() { "$bt/aapt" dump badging "$1" 2>/dev/null | sed -n "s/^package: name='\([^']*\)' versionCode='\([0-9]*\)'.*/\1 \2/p"; }
read -r npkg ncode <<<"$(badge "$t/rel/$apk")"; read -r opkg ocode <<<"$(badge "$t/old/mewla-android-arm64-$old.apk")"
cert() { "$bt/apksigner" verify --print-certs "$1" | grep -m1 "certificate SHA-256 digest"; }
if [ "$art" = NONE ]; then
  [ -n "$npkg" ] && [ -n "$opkg" ] && [ "$npkg" != "$opkg" ] || { echo "STOP: the old reader finds no Android APK in this manifest, and the package did not move ($opkg -> $npkg)"; exit 1; }
  # The key still has to be the same across the move: GitHub and Play installs update each other by it.
  [ "$(cert "$t/rel/$apk")" = "$(cert "$t/old/mewla-android-arm64-$old.apk")" ] || { echo "STOP: signing certificate differs"; exit 1; }
  echo "OK: $old's reader finds no update in $new's manifest, as it must: $opkg moved to $npkg (an app of another id installs beside it; the old app points at the new one)"
  exit 0
fi
py() { python3 -I -c "import json,sys; print(json.loads(sys.argv[1])[sys.argv[2]])" "$art" "$1"; }
[ "$(py fileName)" = "$apk" ] || { echo "STOP: old reader wants $(py fileName)"; exit 1; }
[ "$(py url)" = "https://github.com/$gh_repo/releases/download/v$new/$apk" ] || { echo "STOP: url $(py url)"; exit 1; }
[ "$(sha256sum "$t/rel/$apk" | cut -d' ' -f1)" = "$(py sha256)" ] || { echo "STOP: APK sha256 differs from the manifest"; exit 1; }
[ "$(stat -c %s "$t/rel/$apk")" = "$(py size)" ] || { echo "STOP: APK size differs from the manifest"; exit 1; }
[ "$npkg" = "$opkg" ] && [ "$ncode" -gt "$ocode" ] && [ "$ncode" = "$(py versionCode)" ] || { echo "STOP: package/versionCode $npkg $ncode vs old $opkg $ocode, manifest $(py versionCode)"; exit 1; }
[ "$(cert "$t/rel/$apk")" = "$(cert "$t/old/mewla-android-arm64-$old.apk")" ] || { echo "STOP: signing certificate differs"; exit 1; }
echo "OK: $old's Update button reaches $new ($npkg $ocode -> $ncode, $(cert "$t/rel/$apk" | sed 's/.*: //' | cut -c1-16)…, sha $(py sha256 | cut -c1-12))"

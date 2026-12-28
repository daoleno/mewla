#!/usr/bin/env bash
# Archive the iOS app under one marketing version, export the signed IPA and verify it: <directory>/Mewla.ipa.
#
#   ios-archive.sh <marketing version> <empty directory>
#
# ios-release.yml runs it in the checkout of the release, once for TestFlight and once more for the App Store
# (docs/ios-ci-release.md). From the environment: MEWLA_APPLE_TEAM_ID, PROFILE_NAME, LIVE_PROFILE_NAME,
# MEWLA_IOS_BUNDLE_ID, MEWLA_IOS_BUILD_NUMBER, MEWLA_APP_VERSION, MEWLA_IOS_DISTRIBUTION.
set -euo pipefail

MARKETING="$1"
OUT="$2"
mkdir -p "$OUT"
ARCHIVE_PATH="$OUT/Mewla.xcarchive"
EXPORT_PATH="$OUT/export"
EXPORT_OPTIONS="$OUT/ExportOptions.plist"

python3 - "$EXPORT_OPTIONS" "$MEWLA_APPLE_TEAM_ID" "$PROFILE_NAME" "$LIVE_PROFILE_NAME" <<'PY'
import os, plistlib, sys
options = {
    "method": "app-store-connect",
    "destination": "export",
    "signingStyle": "manual",
    "signingCertificate": "Apple Distribution",
    "teamID": sys.argv[2],
    "provisioningProfiles": {
        os.environ["MEWLA_IOS_BUNDLE_ID"]: sys.argv[3],
        os.environ["MEWLA_IOS_BUNDLE_ID"] + ".live": sys.argv[4],
    },
    "manageAppVersionAndBuildNumber": False,
    "stripSwiftSymbols": True,
    "uploadSymbols": True,
}
with open(sys.argv[1], "wb") as output:
    plistlib.dump(options, output)
PY

# Xcode's phase bundles client/ui with $NSH: a class the app would draw without fails the archive. This script may be
# newer than the checkout it builds (.release-automation), so the gate is the checkout's own, where it has one.
GATE=()
[[ -x scripts/nsh-gate ]] && GATE=(NSH="$PWD/scripts/nsh-gate")
# Build settings on the command line apply to every target: the app and its extension share the identity,
# version and build. Each target takes its own profile (client/ios/project.yml: MEWLA_APP_PROFILE,
# MEWLA_LIVE_PROFILE).
xcodebuild \
  -project client/ios/Mewla.xcodeproj \
  -scheme Mewla \
  -configuration Release \
  -destination 'generic/platform=iOS' \
  -archivePath "$ARCHIVE_PATH" \
  ${GATE[@]+"${GATE[@]}"} \
  DEVELOPMENT_TEAM="$MEWLA_APPLE_TEAM_ID" \
  CODE_SIGN_STYLE=Manual \
  CODE_SIGN_IDENTITY='Apple Distribution' \
  MEWLA_APP_ID="$MEWLA_IOS_BUNDLE_ID" \
  MEWLA_APP_PROFILE="$PROFILE_NAME" \
  MEWLA_LIVE_PROFILE="$LIVE_PROFILE_NAME" \
  MARKETING_VERSION="$MARKETING" \
  CURRENT_PROJECT_VERSION="$MEWLA_IOS_BUILD_NUMBER" \
  MEWLA_APP_VERSION="$MEWLA_APP_VERSION" \
  MEWLA_IOS_DISTRIBUTION="$MEWLA_IOS_DISTRIBUTION" \
  archive
ARCHIVED_APP="$ARCHIVE_PATH/Products/Applications/Mewla.app"
DISTRIBUTION="$(/usr/libexec/PlistBuddy -c 'Print :MewlaDistribution' "$ARCHIVED_APP/Info.plist")"
[[ "$DISTRIBUTION" == "$MEWLA_IOS_DISTRIBUTION" ]] || {
  echo "error: archived MewlaDistribution is $DISTRIBUTION; expected $MEWLA_IOS_DISTRIBUTION" >&2
  exit 1
}
ARCHIVED_RELEASE="$(/usr/libexec/PlistBuddy -c 'Print :MewlaVersion' "$ARCHIVED_APP/Info.plist")"
[[ "$ARCHIVED_RELEASE" == "$MEWLA_APP_VERSION" ]] || {
  echo "error: archived MewlaVersion is $ARCHIVED_RELEASE; expected $MEWLA_APP_VERSION" >&2
  exit 1
}

xcodebuild \
  -exportArchive \
  -archivePath "$ARCHIVE_PATH" \
  -exportPath "$EXPORT_PATH" \
  -exportOptionsPlist "$EXPORT_OPTIONS"
shopt -s nullglob
IPAS=("$EXPORT_PATH"/*.ipa)
[[ ${#IPAS[@]} -eq 1 ]] || {
  echo "error: expected exactly one exported IPA, found ${#IPAS[@]}" >&2
  exit 1
}
MEWLA_IOS_VERSION="$MARKETING" ./scripts/verify-ios-artifact.sh ipa "${IPAS[0]}"
mv "${IPAS[0]}" "$OUT/Mewla.ipa"

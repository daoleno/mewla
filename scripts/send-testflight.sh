#!/usr/bin/env bash
# Sends a release's iPhone builds to TestFlight: dispatches ios-release.yml at the tag for the friend team's Preview,
# until its testers have moved, and for Mewla's own app (ai.mewla) once MEWLA_ASC_APP_ID names its record.
#   send-testflight.sh vX.Y.Z        in a checkout of the tag; GH_TOKEN with actions: write; PRODUCTION_APP_ID may be empty
# Sending a tag twice is harmless: its runs queue behind each other, and the second finds the build already uploaded.
set -euo pipefail
tag=$1
build="$(python3 "$(dirname "$0")/lib/release_identity.py" ios_build_number)"
identities=(preview)
if [[ -n "${PRODUCTION_APP_ID:-}" ]]; then identities+=(production); fi
for identity in "${identities[@]}"; do
  gh workflow run ios-release.yml --ref "$tag" -f "ref=$tag" -f "build_number=$build" \
    -f "app_identity=$identity" -f "destination=testflight"
  echo "ios-release.yml dispatched for $tag, $identity, build $build"
done

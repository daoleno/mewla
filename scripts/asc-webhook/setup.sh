#!/usr/bin/env bash
# Deploy the App Store Connect webhook receiver and point App Store Connect at it, in one go.
#
#   CLOUDFLARE_API_TOKEN=...    # "Edit Cloudflare Workers" token for the account that holds mewla.ai
#                               # (unset: wrangler asks you to log in in a browser)
#   GITHUB_DISPATCH_TOKEN=...   # fine-grained: repository daoleno/mewla, Actions: read and write
#                               # (unset: the Worker keeps the GITHUB_TOKEN it has)
#   scripts/asc-webhook/setup.sh --app-id 6821246662 --key-id <ASC key id> --key-path <AuthKey.p8>
#   scripts/asc-webhook/setup.sh --app-id 6846463285 --key-id <Team key id> --key-path <AuthKey.p8> --issuer-id <issuer>
#
# The first is the friend team's Preview (Individual key, secret ASC_WEBHOOK_SECRET); the second, with a Team key's
# issuer, is ai.mewla on Mewla's own team (secret ASC_WEBHOOK_SECRET_OWN). One Worker serves both.
# Re-running it rotates that app's webhook secret and updates the same Worker and webhook in place.
# Runbook: docs/ios-ci-release.md, "App Store Connect webhook".
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
APP_ID="" KEY_ID="" KEY_PATH="" ISSUER_ID=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --app-id) APP_ID="$2"; shift 2 ;;
    --key-id) KEY_ID="$2"; shift 2 ;;
    --key-path) KEY_PATH="$2"; shift 2 ;;
    --issuer-id) ISSUER_ID="$2"; shift 2 ;;
    *) echo "error: unknown argument $1" >&2; exit 2 ;;
  esac
done
[[ "$APP_ID" =~ ^[1-9][0-9]*$ && -n "$KEY_ID" && -f "$KEY_PATH" ]] || {
  echo "usage: $0 --app-id <app id> --key-id <ASC key id> --key-path <AuthKey.p8> [--issuer-id <Team key issuer>]" >&2
  exit 2
}
SECRET_NAME=ASC_WEBHOOK_SECRET
[[ -z "$ISSUER_ID" ]] || SECRET_NAME=ASC_WEBHOOK_SECRET_OWN

WRANGLER=(npx --yes wrangler@4)
command -v npx >/dev/null || WRANGLER=(bunx wrangler@4)

# The token must be able to run the workflow the receiver dispatches.
if [[ -n "${GITHUB_DISPATCH_TOKEN:-}" ]]; then
  STATUS="$(curl -sS -o /dev/null -w '%{http_code}' \
    -H "Authorization: Bearer $GITHUB_DISPATCH_TOKEN" -H "Accept: application/vnd.github+json" \
    https://api.github.com/repos/daoleno/mewla/actions/workflows/ios-testflight-review.yml)"
  [[ "$STATUS" == 200 ]] || { echo "error: GITHUB_DISPATCH_TOKEN cannot read the workflow (HTTP $STATUS)" >&2; exit 1; }
fi

cd "$HERE"
DEPLOY_LOG="$(mktemp)"
trap 'rm -f "$DEPLOY_LOG"' EXIT
"${WRANGLER[@]}" deploy | tee "$DEPLOY_LOG"
BASE="$(grep -oE 'https://mewla-asc-webhook\.[A-Za-z0-9-]+\.workers\.dev' "$DEPLOY_LOG" | head -1)"
[[ -n "$BASE" ]] || { echo "error: no workers.dev URL in the deploy output" >&2; exit 1; }

SECRET="$(openssl rand -hex 32)"
printf '%s' "$SECRET" | "${WRANGLER[@]}" secret put "$SECRET_NAME" >/dev/null
echo "Worker secret set ($SECRET_NAME)"
if [[ -n "${GITHUB_DISPATCH_TOKEN:-}" ]]; then
  printf '%s' "$GITHUB_DISPATCH_TOKEN" | "${WRANGLER[@]}" secret put GITHUB_TOKEN >/dev/null
  echo "Worker secret set (GITHUB_TOKEN)"
fi

ASC_WEBHOOK_SECRET="$SECRET" python3 "$HERE/register.py" \
  --app-id "$APP_ID" --key-id "$KEY_ID" --key-path "$KEY_PATH" ${ISSUER_ID:+--issuer-id "$ISSUER_ID"} \
  --url "$BASE/app-store-connect" --ping

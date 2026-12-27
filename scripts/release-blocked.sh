#!/usr/bin/env bash
# A release that did not reach Latest says so where people look: one open issue per version, "Release blocked: vX.Y.Z",
# opened (or commented on, for each further attempt) with the run and what failed; Brain's release watch reads the open
# ones and tells the owner in Chat. When the version is released, the issue is closed with a link to the release.
#   release-blocked.sh block VERSION RUN_URL WHAT [android] [iphone]     what was sent out ahead of the release
#   release-blocked.sh released VERSION
# Needs gh with GH_TOKEN (issues: write) and GH_REPO or GITHUB_REPOSITORY. Never fails its caller's run for itself: a
# report that cannot be written is a warning in the run.
set -uo pipefail
action=$1; version=${2#v}
repo="${GH_REPO:-${GITHUB_REPOSITORY:-daoleno/mewla}}"
title="Release blocked: v$version"
existing="$(gh issue list --repo "$repo" --state open --search "\"$title\" in:title" --json number,title \
  --jq ".[] | select(.title == \"$title\") | .number" 2>/dev/null | head -1)"
case "$action" in
  block)
    run=$3; what=$4
    public="Nothing of this attempt is public."
    [[ "${5:-}" != android ]] || public="Android is not held by this: its package was sent to the phones' feed and its build to Play testing (the runs of ota-release.yml and android-play.yml say whether they arrived). Nothing else of this attempt is public."
    [[ "${6:-}" != iphone ]] || public="$public The iPhone builds were sent to TestFlight (the runs of ios-release.yml)."
    body="$(printf 'v%s was not published: %s.\n\nRun: %s\n\n%s Fix the cause on main, then release again (one dispatch, docs/ci-release.md); this issue closes when v%s is released.\n' "$version" "$what" "$run" "$public" "$version")"
    if [[ -n "$existing" ]]; then
      gh issue comment "$existing" --repo "$repo" --body "$body" || echo "::warning::could not comment on issue #$existing"
    else
      gh issue create --repo "$repo" --title "$title" --body "$body" || echo "::warning::could not open the blocked-release issue"
    fi
    echo "::error::$title — $what ($run)"
    ;;
  released)
    [[ -z "$existing" ]] && exit 0
    gh issue close "$existing" --repo "$repo" --comment "v$version is released: https://github.com/$repo/releases/tag/v$version" ||
      echo "::warning::could not close issue #$existing"
    ;;
  *) echo "usage: release-blocked.sh block VERSION RUN_URL WHAT [android] [iphone] | released VERSION" >&2; exit 2 ;;
esac
exit 0

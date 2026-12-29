#!/usr/bin/env bash
# A release that did not reach Latest says so where people look: one open issue per version, "Release blocked: vX.Y.Z",
# opened (or commented on, for each further attempt) with the run and what failed; Brain's release watch reads the open
# ones and tells the owner in Chat. When the version is released, the issue is closed with a link to the release, and so are
# those a stable release takes the place of: an older version's, and "vnext" (a dispatch refused before it had a version)
# if nothing was refused since the release was prepared. A version older than Latest is no longer reported.
#   release-blocked.sh block VERSION RUN_URL WHAT [android] [iphone]     what was sent out ahead of the release
#   release-blocked.sh released VERSION
# Needs gh with GH_TOKEN (issues: write) and GH_REPO or GITHUB_REPOSITORY. Never fails its caller's run for itself: a
# report that cannot be written is a warning in the run.
set -uo pipefail
action=$1; version=${2#v}
repo="${GH_REPO:-${GITHUB_REPOSITORY:-daoleno/mewla}}"
title="Release blocked: v$version"
# Listed, not searched: GitHub's search does not know an issue opened a moment ago.
open="$(gh issue list --repo "$repo" --state open --limit 500 --json number,title,updatedAt 2>/dev/null)" || open=
[[ -n "$open" ]] || open='[]'
existing="$(jq -r --arg title "$title" '[.[] | select(.title == $title) | .number] | min // empty' <<<"$open")"
# X.Y.Z or X.Y.Z-beta.N as numbers that sort; a stable version after its betas. Anything else is null.
key='def key: (capture("^v?(?<a>[0-9]+)\\.(?<b>[0-9]+)\\.(?<c>[0-9]+)(-beta\\.(?<n>[0-9]+))?$")
  | [.a, .b, .c, .n // "1000000000"] | map(tonumber)) // null;'
case "$action" in
  block)
    run=$3; what=$4
    latest="$(gh api "repos/$repo/releases/latest" --jq .tag_name 2>/dev/null)" || latest=
    if jq -en --arg version "$version" --arg latest "$latest" "$key"' ($version | key) as $v | ($latest | key) as $l | $v != null and $l != null and $v < $l' >/dev/null; then
      echo "::notice::v$version was not published ($what), and $latest has taken its place: no issue ($run)"
      exit 0
    fi
    public="Nothing of this attempt is public."
    [[ "${5:-}" != android ]] || public="Android is not held by this: its package was sent to the phones' feed and its build to Play testing (the runs of ota-release.yml and android-play.yml say whether they arrived). Nothing else of this attempt is public."
    [[ "${6:-}" != iphone ]] || public="$public The iPhone builds were sent to TestFlight (the runs of ios-release.yml)."
    closes="when v$version or a later version is released"
    [[ "$version" != next ]] || closes="with the next release"
    body="$(printf 'v%s was not published: %s.\n\nRun: %s\n\n%s Fix the cause on main, then release again (one dispatch, docs/ci-release.md); this issue closes %s.\n' "$version" "$what" "$run" "$public" "$closes")"
    if [[ -n "$existing" ]]; then
      gh issue comment "$existing" --repo "$repo" --body "$body" || echo "::warning::could not comment on issue #$existing"
    else
      gh issue create --repo "$repo" --title "$title" --body "$body" || echo "::warning::could not open the blocked-release issue"
    fi
    echo "::error::$title — $what ($run)"
    ;;
  released)
    url="https://github.com/$repo/releases/tag/v$version"
    # When its "Prepare" commit was made: what was refused after that is about the next release.
    prepared="$(gh api "repos/$repo/commits/v$version" --jq .commit.committer.date 2>/dev/null)" || prepared=
    jq -r --arg version "$version" --arg prepared "$prepared" "$key"'
      ($version | key) as $new | .[]
      | (.title | capture("^Release blocked: v(?<version>[0-9A-Za-z.-]+)$").version) as $old
      | if $old == $version then "\(.number) \($old)"
        elif $version | contains("-") then empty
        elif $old == "next" then select(.updatedAt < $prepared) | "\(.number) \($old)"
        else select(($old | key) as $o | $o != null and $o < $new) | "\(.number) \($old)" end' <<<"$open" |
    while read -r number old; do
      if [[ "$old" == "$version" ]]; then reason=completed; why="v$version is released: $url"
      else reason="not planned"; why="v$old was not published; v$version is, and takes its place: $url"; fi
      gh issue close "$number" --repo "$repo" --reason "$reason" --comment "$why" </dev/null ||
        echo "::warning::could not close issue #$number"
    done
    ;;
  *) echo "usage: release-blocked.sh block VERSION RUN_URL WHAT [android] [iphone] | released VERSION" >&2; exit 2 ;;
esac
exit 0

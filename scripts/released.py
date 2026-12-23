#!/usr/bin/env python3
"""Is vX.Y.Z released? The one definition (docs/ci-release.md#released), checked before anyone is told.

  released.py --tag vX.Y.Z [--repo OWNER/NAME]

A release counts only when all of these hold:
  1. the tag is an annotated tag whose commit is on main (an ancestor of origin/main);
  2. that commit passed CI on main, or is the version change on top of one that did
     (scripts/release-green.py; a run cancelled by the next push is not a pass);
  3. the GitHub release is public and carries every asset, none empty (a stable one with Mewla for Mac's five files);
  4. a stable tag is marked Latest and is the highest stable version published (or a higher
     release has since taken the mark); a beta is a prerelease.
  5. every store channel got this version, from CHANNELS_SINCE on (docs/ci-release.md#channels): the iPhone build
     (ios-release.yml at the tag: uploaded, processed, in the Mewla Preview group, submitted for beta review)
     and, for a stable tag, the Android build on the Google Play testing track (android-play.yml, destination
     alpha, whose upload reads the track back and fails unless it shows the versionCode). Each is its newest run
     for the tag, and it must have succeeded: a run still going, red, or missing is NOT released. Mewla for Mac
     is check 3 (its files are in the release). --skip-channels leaves 5 out: the release's own last job runs
     before the dispatched channels have, and says so.
Then, for a stable tag, one App Store line (on sale, in review, waiting for its turn, held after a rejection),
from the newest app-store-status artifact of ios-testflight-review.yml (scripts/app-store-release.py). It is
information: Apple's review never holds a release.
Prints each check; exits 1 if any fails. GH_TOKEN reads the release and the runs.
"""

from __future__ import annotations

import argparse
import importlib.util
import json
import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
STABLE = re.compile(r"^v(\d+)\.(\d+)\.(\d+)$")
TAG = re.compile(r"^v\d+\.\d+\.\d+(-beta\.\d+)?$")


# The first release with Mewla for Mac: the stable releases before it carry no Mac files.
MAC_SINCE = (0, 4, 22)
# The first stable release with the APK under a name without a version (the site's Android page links to it).
APK_ALIAS_SINCE = (0, 4, 59)


# The first release whose store channels all follow it by themselves (Play joined the iPhone build and the Mac app).
CHANNELS_SINCE = (0, 4, 60)


def channel_runs(runs: list[dict], tag: str, workflow: str) -> dict | None:
    """The newest run of a channel workflow for this tag. Its title names it (run-name in the workflow: "iOS signed
    release vX.Y.Z preview testflight", "Android Google Play vX.Y.Z alpha"), so a recovery dispatched from main counts."""
    title = {"ios-release.yml": f"iOS signed release {tag} preview testflight",
             "android-play.yml": f"Android Google Play {tag} alpha"}[workflow]
    mine = [r for r in runs if r["displayTitle"] == title]
    return max(mine, key=lambda r: r["createdAt"], default=None)


def channel_checks(tag: str, runs_by_workflow: dict[str, list[dict]]) -> list[tuple[bool, str]]:
    """What each store channel says about this tag, from the runs `gh run list` returned."""
    version = tuple(int(x) for x in tag.removeprefix("v").split("-")[0].split("."))
    if version < CHANNELS_SINCE:
        return []
    wanted = [("ios-release.yml", "iPhone build on TestFlight (processed, in review)")]
    if STABLE.match(tag):
        wanted.append(("android-play.yml", "Android build on the Google Play testing track"))
    checks = []
    for workflow, what in wanted:
        run = channel_runs(runs_by_workflow.get(workflow, []), tag, workflow)
        if run is None:
            checks.append((False, f"{what}: no {workflow} run for {tag}"))
        elif run["status"] != "completed":
            checks.append((False, f"{what}: {workflow} run {run['databaseId']} is {run['status']}"))
        else:
            checks.append((run["conclusion"] == "success", f"{what}: {workflow} run {run['databaseId']} {run['conclusion']}"))
    return checks


def assets(version: str, stable: bool = True) -> list[str]:
    """What a public release carries. A stable release from MAC_SINCE on also carries Mewla for Mac's five files
    (macos-release.yml): the update zip and its signed manifest the installed apps read from releases/latest, the .dmg
    people install from, and that .dmg again under a name without a version, which the site's download links to. A
    beta carries none: the apps look at the Latest release. From APK_ALIAS_SINCE a stable release also carries the APK
    under a name without a version (mewla-android-arm64.apk), which the site's Android page links to."""
    files = [
        "mewla-linux-amd64.tar.gz",
        "mewla-linux-arm64.tar.gz",
        "mewla-darwin-arm64.tar.gz",
        "mewla-windows-amd64.zip",
        f"mewla-android-arm64-v{version}.apk",
        "SHA256SUMS",
        "release-manifest.json",
        "release-manifest.json.sig",
    ]
    if stable and tuple(int(x) for x in version.split("-")[0].split(".")) >= MAC_SINCE:
        files += [
            f"Mewla-{version}-macos-aarch64.zip",
            f"Mewla-{version}-macos-arm64.dmg",
            "Mewla-macos-arm64.dmg",
            "latest.json",
            "latest.json.sig",
        ]
    if stable and tuple(int(x) for x in version.split("-")[0].split(".")) >= APK_ALIAS_SINCE:
        files.append("mewla-android-arm64.apk")
    return sorted(files)


def app_store_line(tag: str, status: dict | None) -> str:
    """Where this stable release stands on the App Store, from scripts/app-store-release.py's record. A version
    carries every release before its own, so a later release on sale or in review covers this one."""
    if status is None:
        return "no record yet (ios-testflight-review.yml writes it)"
    mine = tuple(int(x) for x in tag.removeprefix("v").split("."))

    def covers(row: dict | None) -> bool:
        return bool(row and row.get("release")) and tuple(int(x) for x in row["release"].split("-")[0].split(".")) >= mine

    def named(row: dict) -> str:
        which = "" if row["release"] == tag.removeprefix("v") else f"inside {row['release']}, "
        return f"{which}App Store version {row['version']}"

    on_sale, current, stamp = status.get("on_sale"), status.get("current"), status.get("checked_at", "?")
    if covers(on_sale):
        return f"on sale ({named(on_sale)}; as of {stamp})"
    if covers(current):
        state = current.get("state", "")
        if state.endswith("REJECTED") or state == "INVALID_BINARY":
            return f"held: {state} ({named(current)}; as of {stamp})"
        if state not in ("PREPARE_FOR_SUBMISSION", "READY_FOR_REVIEW"):
            return f"in review: {state} ({named(current)}; as of {stamp})"
    behind = f"behind {current['release']}, {current['state']}" if current and not covers(current) else "not sent yet"
    if status.get("action") == "held":
        behind = status.get("reason", behind)
    return f"waiting for its turn ({behind}; as of {stamp})"


def app_store_status(repo: str) -> dict | None:
    """The newest app-store-status artifact; None when there is none or it cannot be read."""
    try:
        runs = json.loads(gh("run", "list", "--repo", repo, "--workflow", "ios-testflight-review.yml", "--branch", "main",
                             "--limit", "10", "--json", "databaseId,status"))
        for run in runs:
            if run["status"] != "completed":
                continue
            with tempfile.TemporaryDirectory() as into:
                try:
                    gh("run", "download", str(run["databaseId"]), "--repo", repo, "-n", "app-store-status", "-D", into)
                    return json.loads((Path(into) / "app-store-status.json").read_text(encoding="utf-8"))
                except (subprocess.CalledProcessError, OSError, ValueError):
                    continue
    except (subprocess.SubprocessError, OSError, ValueError, KeyError):
        return None
    return None


def git(*args: str, check: bool = True) -> subprocess.CompletedProcess:
    return subprocess.run(["git", "-C", str(ROOT), *args], check=check, capture_output=True, text=True)


def gh(*args: str) -> str:
    return subprocess.run(["gh", *args], check=True, capture_output=True, text=True, timeout=60).stdout


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("--tag", required=True)
    parser.add_argument("--repo", default=os.environ.get("GITHUB_REPOSITORY", "daoleno/mewla"))
    parser.add_argument("--skip-channels", action="store_true",
                        help="leave out the store channels (the release's own last job: they are dispatched after it)")
    args = parser.parse_args(argv)
    tag, repo = args.tag, args.repo
    if not TAG.match(tag):
        raise SystemExit(f"error: not a release tag: {tag}")
    failed: list[str] = []

    def report(ok: bool, what: str) -> None:
        print(f"{'ok  ' if ok else 'FAIL'} {what}")
        if not ok:
            failed.append(what)

    git("fetch", "--quiet", "--no-tags", "origin", "+refs/heads/main:refs/remotes/origin/main", check=False)
    annotated = git("cat-file", "-t", f"refs/tags/{tag}", check=False).stdout.strip() == "tag"
    on_main = annotated and git("merge-base", "--is-ancestor", f"{tag}^{{commit}}", "origin/main", check=False).returncode == 0
    report(annotated and on_main, f"{tag} is an annotated tag on main")

    spec = importlib.util.spec_from_file_location("release_green", ROOT / "scripts/release-green.py")
    green = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(green)
    try:
        result = green.check(repo, git("rev-parse", f"{tag}^{{commit}}").stdout.strip(), wait_minutes=0)
        report(True, f"CI passed on main: run {result['run']} on {result['commit'][:12]}")
    except (green.NotGreen, subprocess.CalledProcessError) as exc:
        report(False, f"CI passed on main ({exc})")

    try:
        release = json.loads(gh("api", f"repos/{repo}/releases/tags/{tag}"))
    except subprocess.CalledProcessError:
        release = None
    report(release is not None and not release["draft"], f"{tag} is published")
    if release is not None:
        have = sorted(a["name"] for a in release["assets"] if a["size"] > 0)
        want = assets(tag.removeprefix("v"), stable=bool(STABLE.match(tag)))
        report(have == want, f"every asset, none empty ({len(have)}/{len(want)})")
        if STABLE.match(tag):
            published = [r["tag_name"] for r in json.loads(gh("api", f"repos/{repo}/releases?per_page=100"))
                         if not r["draft"] and not r["prerelease"] and STABLE.match(r["tag_name"])]
            highest = max(published, key=lambda t: tuple(int(x) for x in STABLE.match(t).groups()))
            latest = json.loads(gh("api", f"repos/{repo}/releases/latest"))["tag_name"]
            newer = "" if tag == highest else f"; {tag} was since superseded"
            report(latest == highest and tag in published, f"Latest is {latest}, the highest stable is {highest}{newer}")
        else:
            report(release["prerelease"], f"{tag} is a prerelease")

    if not args.skip_channels:
        runs = {}
        for workflow in ("ios-release.yml", "android-play.yml"):
            try:
                runs[workflow] = json.loads(gh("run", "list", "--repo", repo, "--workflow", workflow, "--limit", "100",
                                               "--json", "databaseId,headBranch,displayTitle,status,conclusion,createdAt"))
            except subprocess.CalledProcessError:
                runs[workflow] = []
        for ok, what in channel_checks(tag, runs):
            report(ok, what)
        if STABLE.match(tag):
            print(f"--   App Store: {app_store_line(tag, app_store_status(repo))}")

    print(f"{tag}: {'released' if not failed else 'NOT released'}")
    return 1 if failed else 0


if __name__ == "__main__":
    raise SystemExit(main())

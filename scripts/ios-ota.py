#!/usr/bin/env python3
"""What the iPhone's update feed may carry (docs/ci-release.md#ota-updates).

App Review 2.5.2 refuses downloaded code that introduces or changes features, so a stable release's package goes
into the iPhone feed only when
  - Apple has approved that release's build for the App Store, or
  - the release dispatch declared it fix-only (a line in its annotated tag), and so did every release back to one
    Apple approved: a package carries everything since then, not only its own release's commits.
A rejected release never goes. A release is matched by its build number, never by the App Store's version string
(up to 0.5.16 a train: 0.5.11 is on sale as "0.5.9").

  ios-ota.py gate --tag vX.Y.Z    may this release go now? prints publish=true|false for ota-release.yml
  ios-ota.py pending              the releases that may go and are not in their feed yet: prints tags=... (or tags=none) for
                                  ios-testflight-review.yml, which sends them to ota-release.yml

Both only read: App Store Connect, this checkout's tags and the repository's releases.
"""

from __future__ import annotations

import argparse
import importlib.util
import pathlib
import re
import subprocess
import sys
import tempfile
from typing import Any, Callable

HERE = pathlib.Path(__file__).resolve().parent


def _load(name: str, file: str) -> Any:
    spec = importlib.util.spec_from_file_location(name, HERE / file)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


store = _load("app_store_release", "app-store-release.py")
sys.path.insert(0, str(HERE / "lib"))
import ota  # noqa: E402
import release_identity  # noqa: E402

# appVersionState once Apple has said yes: on sale, sold before, or approved and on its way there. Not ACCEPTED:
# Apple documents no meaning for it, and the state that follows brings the webhook again.
APPROVED = store.DONE | {"PENDING_APPLE_RELEASE", "PENDING_DEVELOPER_RELEASE", "PROCESSING_FOR_DISTRIBUTION"}
# The first release whose iPhone app takes packages, and whose tag says whether it was fix-only.
SINCE = (0, 5, 9)
PACKAGE_BUILD = re.compile(r"-(\d+)\.nshpkg$")
STABLE_TAG = re.compile(r"^v(\d+\.\d+\.\d+)$")


def verdicts(versions: list[dict[str, Any]]) -> tuple[set[str], set[str]]:
    """The releases Apple approved and the ones it (or a person) said no to, from the App Store's versions."""
    def named(states: frozenset[str]) -> set[str]:
        return {release for v in versions if v["state"] in states
                if (release := store.release_of(v.get("build_number")))}
    return named(APPROVED), named(store.HELD)


def may_go(release: str, tags: set[str], approved: set[str], rejected: set[str],
           fix_only: set[str]) -> tuple[bool, str]:
    """Whether the release's package may be in the iPhone feed, and why. tags: every stable release tagged."""
    if store.parts(release) < SINCE:
        return False, f"the iPhone app of {release} takes no update packages"
    if release in rejected:
        return False, "Apple rejected it"
    if release in approved:
        return True, "Apple approved it for the App Store"
    if release not in fix_only:
        return False, "waiting for Apple to approve it (it was not released as fix-only)"
    for older in sorted((t for t in tags if store.parts(t) < store.parts(release)), key=store.parts, reverse=True):
        if older in approved:
            return True, f"released as fix-only, like everything since {older}, which Apple approved"
        if older in rejected or older not in fix_only:
            return False, (f"released as fix-only, but it also carries {older}, "
                           "which Apple has not approved and which was not fix-only")
    return False, "released as fix-only, but Apple has approved no release before it"


def candidates(published: set[str], tags: set[str], approved: set[str], rejected: set[str],
               fix_only: set[str]) -> list[str]:
    """The releases iPhones should have, older first: the newest that may go, and the newest Apple approved
    (the same one, or on another native key, whose apps the newest cannot reach)."""
    allowed = sorted((r for r in published if may_go(r, tags, approved, rejected, fix_only)[0]), key=store.parts)
    sold = [r for r in allowed if r in approved]
    return sorted(set(allowed[-1:] + sold[-1:]), key=store.parts)


def in_feed(assets: list[str], build: int) -> bool:
    """Whether a feed with these files already has this build, complete, or a newer one."""
    builds = [int(match.group(1)) for name in assets if (match := PACKAGE_BUILD.search(name))]
    if any(found > build for found in builds):
        return True
    return build in builds and {"latest.json", "latest.json.sig"} <= set(assets)


def missing(releases: list[str], feed_of: Callable[[str], str], assets_of: Callable[[str], list[str]]) -> list[str]:
    """Of these releases (older first), the ones to send: per feed the newest, unless the feed has it."""
    newest = {feed_of(release): release for release in releases}
    return [release for feed, release in newest.items()
            if not in_feed(assets_of(feed), release_identity.build_code(release))]


# --- This checkout and GitHub ------------------------------------------------------------------


def git(root: pathlib.Path, *args: str) -> str:
    return subprocess.run(["git", "-C", str(root), *args], check=True, capture_output=True, text=True).stdout


def stable_tags(root: pathlib.Path) -> tuple[set[str], set[str]]:
    """Every stable release tagged here, and the ones whose tag says fix-only."""
    tags = {match.group(1) for name in git(root, "tag", "--list", "v*").split() if (match := STABLE_TAG.match(name))}
    return tags, {r for r in tags if store.parts(r) >= SINCE and ota.declared_fix_only(f"v{r}", root)}


def feed_of(release: str, root: pathlib.Path) -> str:
    """The iPhone feed of a release, computed by its own tag's code, as ota-release.yml does."""
    with tempfile.TemporaryDirectory() as scratch:
        tree = pathlib.Path(scratch) / "tag"
        git(root, "worktree", "add", "--quiet", "--detach", str(tree), f"refs/tags/v{release}")
        try:
            return subprocess.run([sys.executable, "-B", str(tree / "scripts/lib/ota.py"), "feed", "ios"],
                                  check=True, capture_output=True, text=True).stdout.strip()
        finally:
            git(root, "worktree", "remove", "--force", str(tree))


def feed_assets(repo: str, feed: str, api: Callable[[str], Any] = store.gh_api) -> list[str]:
    try:
        release = api(f"repos/{repo}/releases/tags/{feed}")
    except subprocess.CalledProcessError as exc:
        if "HTTP 404" in (exc.stderr or ""):
            return []  # no feed yet for this native key
        raise
    return [asset["name"] for asset in release.get("assets", [])]


# --- Command -----------------------------------------------------------------------------------


def run(args: argparse.Namespace, client: Any, api: Callable[[str], Any] = store.gh_api) -> tuple[str, list[str]]:
    """The output line for the workflow, and what the run's summary says."""
    reader = store.queue.ReadOnly(client)
    store.check_app(reader, args.app_id)
    approved, rejected = verdicts(store.store_versions(reader, args.app_id))
    tags, fix_only = stable_tags(args.root)
    said = ["## iPhone update", "", f"Apple approved: {', '.join(sorted(approved, key=store.parts)) or 'none'}"]
    if args.command == "gate":
        match = STABLE_TAG.match(args.tag)
        if not match or match.group(1) not in tags:
            raise RuntimeError(f"{args.tag} is not a stable release tag of this checkout")
        yes, why = may_go(match.group(1), tags, approved, rejected, fix_only)
        said.append(f"{args.tag} {'goes to' if yes else 'stays out of'} the iPhone feed: {why}.")
        return f"publish={'true' if yes else 'false'}", said
    published = store.published_releases(args.repo, api)
    wanted = candidates(published, tags, approved, rejected, fix_only)
    send = missing(wanted, lambda r: feed_of(r, args.root), lambda f: feed_assets(args.repo, f, api))
    for release in wanted:
        said.append(f"v{release}: {may_go(release, tags, approved, rejected, fix_only)[1]}; "
                    f"{'to be sent' if release in send else 'already in its feed'}.")
    if not wanted:
        said.append("No release may go to the iPhone feed yet.")
    # "none", never empty: an output GitHub dropped must not read as "nothing to send".
    return "tags=" + (" ".join(f"v{r}" for r in send) or "none"), said


def parse(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="What the iPhone's update feed may carry")
    parser.add_argument("command", choices=("gate", "pending"))
    parser.add_argument("--tag", help="gate: the release's tag")
    parser.add_argument("--app-id", required=True)
    parser.add_argument("--key-id", required=True)
    parser.add_argument("--key-path", required=True, type=pathlib.Path)
    parser.add_argument("--issuer-id", default="", help="a Team key's issuer ID")
    parser.add_argument("--repo", default="daoleno/mewla")
    parser.add_argument("--root", type=pathlib.Path, default=HERE.parent)
    parser.add_argument("--summary", type=pathlib.Path)
    args = parser.parse_args(argv)
    if args.command == "gate" and not args.tag:
        parser.error("gate needs --tag")
    return args


def main(argv: list[str] | None = None) -> int:
    args = parse(argv)
    try:
        client = store.asc_upload.AppStoreConnectClient(args.key_id, args.key_path, issuer_id=args.issuer_id)
        output, said = run(args, client)
    except (RuntimeError, ValueError, OSError, subprocess.CalledProcessError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1
    text = "\n".join(said) + "\n"
    print(text, file=sys.stderr)
    if args.summary:
        with args.summary.open("a", encoding="utf-8") as summary:
            summary.write(text)
    print(output)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

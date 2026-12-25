#!/usr/bin/env python3
"""The two version numbers a release of ai.mewla goes to Apple under (docs/ios-ci-release.md).

Beta App Review fully reviews only the first TestFlight build of a version (its train), and a version sent to
App Store review takes no more uploads at or below it (ITMS-90062 / ITMS-90186). One build for both would close
the train with nearly every release, so there are two builds, with the same build number:

- TestFlight's, under a train above everything the App Store has or this release is: the next X.9.0 (0.9.0 for
  every release below 0.9.0). No App Store version reaches it, so it stays open.
- the App Store's, under the release's own version. None for a beta, or when the App Store is already there
  (an older release run again): Apple would refuse it.

Prints both. --github-env appends MEWLA_IOS_MARKETING_VERSION and MEWLA_IOS_STORE_VERSION to that file. The
Preview has no App Store versions and does not use this: its train is client/ios/project.yml's.
"""

from __future__ import annotations

import argparse
import importlib.util
import pathlib
import re
import sys
import urllib.parse
from typing import Any, Iterable

_SPEC = importlib.util.spec_from_file_location(
    "asc_upload", pathlib.Path(__file__).with_name("app-store-connect-upload.py")
)
asc_upload = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(asc_upload)
sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent / "lib"))
import release_identity  # noqa: E402

VERSION = re.compile(r"^\d+(\.\d+){0,2}$")
# Store versions that have not gone to review: they close nothing yet.
OPEN_STATES = frozenset({"PREPARE_FOR_SUBMISSION"})


def parse(version: Any) -> tuple[int, int, int] | None:
    if not isinstance(version, str) or not VERSION.match(version):
        return None
    parts = [int(p) for p in version.split(".")]
    return tuple(parts + [0] * (3 - len(parts)))  # type: ignore[return-value]


def closed(store_versions: Iterable[dict[str, Any]]) -> tuple[int, int, int]:
    """The highest App Store version that has gone to review (any state but PREPARE_FOR_SUBMISSION): a submitted
    one counts, so an approval landing during a release cannot refuse its upload."""
    floor = (0, 0, 0)
    for row in store_versions:
        attributes = row.get("attributes", {})
        states = {attributes.get("appStoreState"), attributes.get("appVersionState")} - {None}
        version = parse(attributes.get("versionString"))
        if version is not None and states and not states <= OPEN_STATES:
            floor = max(floor, version)
    return floor


def choose(release: str, store_versions: Iterable[dict[str, Any]]) -> tuple[str, str | None]:
    """(TestFlight's version, the App Store's or None) for this release."""
    major, minor, patch, beta = release_identity.parse(release)
    own, floor = (major, minor, patch), closed(store_versions)
    top = max(own, floor)
    train = f"{top[0] if top < (top[0], 9, 0) else top[0] + 1}.9.0"
    return train, None if beta is not None or own <= floor else release


def app_store_versions(client: Any, app_id: str) -> list[dict[str, Any]]:
    return client.api_request(
        "GET",
        f"/apps/{app_id}/appStoreVersions?"
        + urllib.parse.urlencode({
            "filter[platform]": "IOS",
            "fields[appStoreVersions]": "versionString,appStoreState,appVersionState",
            "limit": "200",
        }),
    ).get("data", [])


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--app-id", required=True)
    parser.add_argument("--key-id", required=True)
    parser.add_argument("--key-path", required=True, type=pathlib.Path)
    parser.add_argument("--issuer-id", default="", help="a Team key's issuer ID; empty for an Individual key")
    parser.add_argument("--release", required=True, help="this release's X.Y.Z or X.Y.Z-beta.N")
    parser.add_argument("--github-env", type=pathlib.Path)
    args = parser.parse_args()
    if not re.match(r"^[1-9]\d*$", args.app_id):
        raise SystemExit("error: --app-id must be numeric")
    client = asc_upload.AppStoreConnectClient(args.key_id, args.key_path, issuer_id=args.issuer_id or None)
    store = app_store_versions(client, args.app_id)
    train, own = choose(args.release, store)
    print(f"Release {args.release}: TestFlight {train}; App Store {own or 'no build'} "
          f"(highest version gone to its review: {'.'.join(map(str, closed(store)))})")
    if args.github_env:
        with args.github_env.open("a", encoding="utf-8") as env:
            env.write(f"MEWLA_IOS_MARKETING_VERSION={train}\nMEWLA_IOS_STORE_VERSION={own or ''}\n")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (KeyError, RuntimeError, ValueError, asc_upload.AppStoreConnectHTTPError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        sys.exit(1)

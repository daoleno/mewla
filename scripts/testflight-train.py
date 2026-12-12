#!/usr/bin/env python3
"""The marketing version (train) a TestFlight upload of this release must carry.

A TestFlight build's marketing version is its train (scripts/lib/release_identity.py): the pinned
MEWLA_TESTFLIGHT_VERSION, so Beta App Review fully reviews only a train's first build. Once a
version has gone to App Store review, Apple closes it: an upload that still carries it, or a lower
one, is refused (ITMS-90062 / ITMS-90186, "must contain a higher version than that of the
previously approved version"). So the train moves by itself, never by hand:

- the floor is the highest appStoreVersion past PREPARE_FOR_SUBMISSION (submitted counts too, so an
  approval landing during a release run cannot refuse its upload);
- the pinned train above the floor is the train, as before (the Preview, which has no App Store
  versions, always is);
- else the highest TestFlight version (preReleaseVersion) above the floor that this release may
  carry (at most this release, or the floor's next patch) keeps one train across releases;
- else this release opens the train with its own version (0.4.9 closed by 0.4.73 → 0.4.73), or,
  when this release is not above the floor, the floor's next patch.

Prints the train. --github-env appends MEWLA_IOS_MARKETING_VERSION=<train> to that file.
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

VERSION = re.compile(r"^\d+(\.\d+){0,2}$")
# Store versions that have not gone to review: they close nothing yet.
OPEN_STATES = frozenset({"PREPARE_FOR_SUBMISSION"})


def parse(version: Any) -> tuple[int, int, int] | None:
    if not isinstance(version, str) or not VERSION.match(version):
        return None
    parts = [int(p) for p in version.split(".")]
    return tuple(parts + [0] * (3 - len(parts)))  # type: ignore[return-value]


def text(version: tuple[int, int, int]) -> str:
    return ".".join(str(p) for p in version)


def closed(store_versions: Iterable[dict[str, Any]]) -> tuple[int, int, int] | None:
    """The highest App Store version that has gone to review (any state but PREPARE_FOR_SUBMISSION)."""
    floor = None
    for row in store_versions:
        attributes = row.get("attributes", {})
        states = {attributes.get("appStoreState"), attributes.get("appVersionState")} - {None}
        version = parse(attributes.get("versionString"))
        if version is None or not states or states <= OPEN_STATES:
            continue
        floor = version if floor is None or version > floor else floor
    return floor


def choose(release: str, pinned: str, store_versions: Iterable[dict[str, Any]], testflight_versions: Iterable[str]) -> str:
    release_v, pinned_v = parse(release), parse(pinned)
    if release_v is None or pinned_v is None:
        raise ValueError(f"release {release!r} and train {pinned!r} must be X.Y.Z")
    floor = closed(store_versions)
    if floor is None or pinned_v > floor:
        return pinned
    bumped = (floor[0], floor[1], floor[2] + 1)
    ceiling = max(release_v, bumped)
    existing = [v for v in (parse(t) for t in testflight_versions) if v is not None and floor < v <= ceiling]
    if existing:
        return text(max(existing))
    return text(release_v if release_v > floor else bumped)


def app_versions(client: Any, app_id: str) -> tuple[list[dict[str, Any]], list[str]]:
    store = client.api_request(
        "GET",
        f"/apps/{app_id}/appStoreVersions?"
        + urllib.parse.urlencode({
            "filter[platform]": "IOS",
            "fields[appStoreVersions]": "versionString,appStoreState,appVersionState",
            "limit": "200",
        }),
    ).get("data", [])
    pre = client.api_request(
        "GET",
        "/preReleaseVersions?"
        + urllib.parse.urlencode({
            "filter[app]": app_id,
            "filter[platform]": "IOS",
            "fields[preReleaseVersions]": "version",
            "limit": "200",
        }),
    ).get("data", [])
    return store, [row.get("attributes", {}).get("version") for row in pre]


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--app-id", required=True)
    parser.add_argument("--key-id", required=True)
    parser.add_argument("--key-path", required=True, type=pathlib.Path)
    parser.add_argument("--issuer-id", default="", help="a Team key's issuer ID; empty for an Individual key")
    parser.add_argument("--release", required=True, help="this release's X.Y.Z")
    parser.add_argument("--pinned", required=True, help="MEWLA_TESTFLIGHT_VERSION")
    parser.add_argument("--github-env", type=pathlib.Path)
    args = parser.parse_args()
    if not re.match(r"^[1-9]\d*$", args.app_id):
        raise SystemExit("error: --app-id must be numeric")
    client = asc_upload.AppStoreConnectClient(args.key_id, args.key_path, issuer_id=args.issuer_id or None)
    store, testflight = app_versions(client, args.app_id)
    train = choose(args.release, args.pinned, store, testflight)
    floor = closed(store)
    print(f"App Store versions gone to review: highest {text(floor) if floor else 'none'}; "
          f"TestFlight versions: {', '.join(sorted(v for v in testflight if v)) or 'none'}; "
          f"pinned train {args.pinned}; release {args.release} → train {train}")
    if args.github_env:
        with args.github_env.open("a", encoding="utf-8") as env:
            env.write(f"MEWLA_IOS_MARKETING_VERSION={train}\n")
    else:
        print(train)
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (KeyError, RuntimeError, ValueError, asc_upload.AppStoreConnectHTTPError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        sys.exit(1)

#!/usr/bin/env python3
"""The Mac apps already installed take this release's update: check its signed manifest before it is published.

  verify-mac-update.py --dir FILES --version X.Y.Z [--previous-key FILE --previous VERSION]

FILES holds what macos-release.yml made for the release: latest.json, latest.json.sig and Mewla-X.Y.Z-macos-aarch64.zip.
A running Mewla for Mac reads releases/latest/download/latest.json and takes the update only when the manifest is
signed by the key built into it (NSH's updater: Ed25519 over "nsh-updater-manifest\\0" and the file's bytes), names its
own app id (or, from the bridge release on, the one app it moves to: daemon/macupdate/move.go), names a newer
version, and its archive's sha256 and size match. The apps people have are the previous stable release's, so
the key is the one that release was built with: client/macos/update-public-key.txt at the highest stable tag below
X.Y.Z (found with git ls-remote and fetched at depth 1), unless --previous-key names it. Exit 0 only if all of it holds.
"""

from __future__ import annotations

import argparse
import base64
import hashlib
import json
import re
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent / "lib"))
import ed25519_verify  # noqa: E402
import release_identity  # noqa: E402

# The app id this release's manifest names, and the move (daemon/macupdate/move.go): apps of LEGACY_ID take a
# manifest of SUCCESSOR_ID only from BRIDGE on; earlier ones would read it as another app's.
APP_ID = release_identity.MAC_BUNDLE_ID
LEGACY_ID = "com.daoleno.mewla"
SUCCESSOR_ID = "ai.mewla"
BRIDGE = (0, 4, 72)
REPO = "daoleno/mewla"
CONTEXT = b"nsh-updater-manifest\0"
KEY_PATH = "client/macos/update-public-key.txt"
STABLE = re.compile(r"^v(\d+)\.(\d+)\.(\d+)$")


class Refused(RuntimeError):
    pass


def key(version: str) -> tuple[int, int, int]:
    match = re.fullmatch(r"(\d+)\.(\d+)\.(\d+)", version)
    if not match:
        raise Refused(f"{version!r} is not X.Y.Z")
    return tuple(int(x) for x in match.groups())  # type: ignore[return-value]


def git(*args: str) -> str:
    return subprocess.run(["git", *args], check=True, capture_output=True, text=True, timeout=120).stdout


def previous_release(version: str) -> tuple[str, bytes]:
    """The highest stable tag below `version` on origin, and the update key it was built with."""
    tags = []
    for line in git("ls-remote", "--tags", "--refs", "origin", "v*").splitlines():
        name = line.split("refs/tags/", 1)[-1]
        match = STABLE.match(name)
        if match and tuple(int(x) for x in match.groups()) < key(version):
            tags.append((tuple(int(x) for x in match.groups()), name))
    if not tags:
        raise Refused(f"no stable release below {version} on origin")
    tag = max(tags)[1]
    git("fetch", "--no-tags", "--depth=1", "origin", f"+refs/tags/{tag}:refs/tags/{tag}")
    return tag[1:], git("show", f"{tag}:{KEY_PATH}").encode()


def takes(previous: str, app_id: str) -> bool:
    """Whether the apps of release `previous` take a manifest of `app_id` (daemon/macupdate Latest)."""
    if app_id == LEGACY_ID:
        return True  # every release before the move, and the bridge, is LEGACY_ID
    return app_id == SUCCESSOR_ID and key(previous) >= BRIDGE


def check(files: Path, version: str, public_key: bytes, previous: str) -> str:
    raw = (files / "latest.json").read_bytes()
    try:
        manifest = json.loads(raw)
    except json.JSONDecodeError as exc:
        raise Refused(f"latest.json is not JSON: {exc}") from exc
    try:
        signature = base64.b64decode((files / "latest.json.sig").read_text(encoding="utf-8").strip(), validate=True)
        trusted = base64.b64decode(public_key.decode("utf-8").strip(), validate=True)
    except (ValueError, UnicodeDecodeError) as exc:
        raise Refused(f"the signature or the key is not base64: {exc}") from exc
    if not ed25519_verify.verify(trusted, CONTEXT + raw, signature):
        raise Refused(f"latest.json is not signed by the key {previous}'s apps carry: they would refuse this update")
    if manifest.get("id") != APP_ID:
        raise Refused(f"latest.json names app {manifest.get('id')!r}, not {APP_ID}")
    if not takes(previous, APP_ID):
        raise Refused(f"{previous}'s apps ({LEGACY_ID}) take {SUCCESSOR_ID} only from the bridge release "
                      f"{'.'.join(map(str, BRIDGE))} on: they would read this update as another app's")
    if manifest.get("version") != version:
        raise Refused(f"latest.json names version {manifest.get('version')!r}, not {version}")
    if key(version) <= key(previous):
        raise Refused(f"{version} is not newer than {previous}: the apps would not update")
    platforms = manifest.get("platforms")
    if not isinstance(platforms, dict) or set(platforms) != {"macos-aarch64"}:
        raise Refused(f"latest.json must name exactly macos-aarch64, not {sorted(platforms or {})}")
    entry = platforms["macos-aarch64"]
    name = f"Mewla-{version}-macos-aarch64.zip"
    url = f"https://github.com/{REPO}/releases/download/v{version}/{name}"
    if entry.get("url") != url:
        raise Refused(f"latest.json points at {entry.get('url')!r}, not {url}")
    archive = files / name
    if not archive.is_file():
        raise Refused(f"{name} is not beside latest.json")
    data = archive.read_bytes()
    if entry.get("size") != len(data):
        raise Refused(f"latest.json says {entry.get('size')} bytes, {name} has {len(data)}")
    digest = hashlib.sha256(data).hexdigest()
    if entry.get("sha256") != digest:
        raise Refused(f"latest.json says sha256 {entry.get('sha256')}, {name} is {digest}")
    return f"OK: Mewla for Mac {previous} takes {version} ({name}, {len(data)} bytes, sha256 {digest[:12]}…)"


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("--dir", required=True, type=Path)
    parser.add_argument("--version", required=True)
    parser.add_argument("--previous-key", type=Path, help="the update key the installed apps carry (default: the previous tag's)")
    parser.add_argument("--previous", help="the installed apps' version, with --previous-key")
    args = parser.parse_args(argv)
    try:
        if args.previous_key:
            if not args.previous:
                raise Refused("--previous-key needs --previous")
            previous, public_key = args.previous, args.previous_key.read_bytes()
        else:
            previous, public_key = previous_release(args.version)
        print(check(args.dir, args.version, public_key, previous))
    except (Refused, OSError, subprocess.CalledProcessError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

#!/usr/bin/env python3
"""Mewla's OTA updates: the phone apps run a newer client/ui as a signed NSH package (docs/ci-release.md#ota-updates).

An installed app runs a package only when it was built from the same native code. That is the native key: a hash
of everything a package cannot change, for one platform (its host's source, the shared terminal code, the
libghostty-vt lock, the NSH pin, client/ota's keys and client/ui/nsh.json, without the version fields that every
"Prepare vX.Y.Z" commit moves; the hosts' tests are no part of an app). The key is in the URL of the feed an app reads, so an app is offered only packages
built for its own native code:

    https://github.com/daoleno/mewla/releases/download/ota-<platform>-<key>/latest.json

(a prerelease per native key, never Latest; NSH reads the signature beside the manifest as latest.json.sig, so each
feed needs a directory of its own). A release that changes native code writes a new key: the apps built before it are
offered nothing until they install the new app.

Early updates (Android, Settings -> Labs; .github/workflows/ota-early.yml) have a feed of their own beside it,
`ota-android-<key>-early`, with the package of each change on main that passed the app's checks. Its version is
X.Y.Z-early.N: X.Y.Z the release after the last one, N the first-parent commits since it. Its build is the one
X.Y.Z-beta.N would have, between the two releases', so the release itself replaces it.

Usage:
  scripts/lib/ota.py key android                 # the native key of this checkout
  scripts/lib/ota.py feed android                # the feed's release tag (ota-android-<key>)
  scripts/lib/ota.py config android --out F      # nsh-updater.json for a release build of the app
  scripts/lib/ota.py entry android --out DIR     # nsh.json for `nsh update-manifest` (and an App.tsx stub)
  scripts/lib/ota.py check android FILE          # FILE, the nsh-updater.json of a built app, is this checkout's
  scripts/lib/ota.py early                       # version=, build=, feed= of this commit's early package, or skip=WHY
"""

from __future__ import annotations

import argparse
import hashlib
import io
import json
import re
import subprocess
import sys
import tarfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import release_identity  # noqa: E402

ROOT = Path(__file__).resolve().parents[2]
REPO = "daoleno/mewla"
KEYS = "client/ota/keys.json"
PLATFORMS = ("android", "ios")
# The one phone whose app may take a feature its store has not reviewed (docs/ci-release.md#ota-updates).
EARLY_PLATFORM = "android"
EARLY_RE = re.compile(r"^(\d+\.\d+\.\d+)-early\.([1-9]\d*)$")
STABLE_TAG = re.compile(r"^v\d+\.\d+\.\d+$")
# What a package cannot change, per platform; paths are git-tracked files under these.
SHARED = ("client/native", "native/terminal-vt", "client/scripts/fetch-nsh.sh", KEYS)
HOSTS = {"android": ("client/android",), "ios": ("client/ios",)}
MANIFEST = "client/ui/nsh.json"
IOS_PROJECT = "client/ios/project.yml"
# project.yml lines a release moves (scripts/prepare-release.py), not native changes.
IOS_VERSION_LINE = re.compile(r"(?m)^\s+(MARKETING_VERSION|CURRENT_PROJECT_VERSION|MEWLA_APP_VERSION|MEWLA_TESTFLIGHT_VERSION): .*$\n?")
# The hosts' tests: in no app, so a change to one is no new feed.
TESTS = re.compile(r"^client/(ios/(Tests|UITests)|android/[^/]+/src/test)/")
KEY_LEN = 12
# The apps of 0.5.21 and 0.5.22 read feeds named when the tests still counted: the same native code keeps those names.
# The next native change to a platform has another key, and its line here can go.
RELEASED = {("ios", "de3456398f99"): "137825716110", ("android", "635bc5ad3271"): "fafce1a4809b"}
# The line release-next-beta.yml writes into a release's annotated tag when its dispatcher declared it fix-only:
# iPhones may then take its package before Apple has approved that version (scripts/ios-ota.py).
FIX_ONLY_LINE = "iPhone-update: fix-only"


def declared_fix_only(tag: str, root: Path = ROOT) -> bool:
    """Whether the tag is annotated and says fix-only; a commit message never counts."""
    out = subprocess.run(["git", "-C", str(root), "for-each-ref", "--format=%(objecttype)%0a%(contents)",
                          f"refs/tags/{tag}"], check=True, capture_output=True, text=True).stdout.splitlines()
    return out[:1] == ["tag"] and FIX_ONLY_LINE in out[1:]


def tracked(root: Path, paths: tuple[str, ...]) -> list[str]:
    out = subprocess.run(["git", "-C", str(root), "ls-files", "-z", "--", *paths], check=True, capture_output=True).stdout
    return sorted(p for p in out.decode().split("\0") if p)


def files_at(root: Path, ref: str, paths: tuple[str, ...]) -> dict[str, bytes]:
    """The files under `paths` in a commit or tag."""
    there = [path for path in paths if git(root, "ls-tree", "--name-only", ref, "--", path)]
    raw = subprocess.run(["git", "-C", str(root), "archive", "--format=tar", ref, "--", *there], check=True, capture_output=True).stdout
    with tarfile.open(fileobj=io.BytesIO(raw)) as archive:
        return {member.name: archive.extractfile(member).read() for member in archive if member.isfile()}


def content(path: str, data: bytes) -> bytes:
    if path == MANIFEST:
        manifest = json.loads(data)
        manifest.pop("version", None)
        manifest.pop("build", None)
        return json.dumps(manifest, sort_keys=True, separators=(",", ":")).encode()
    if path == IOS_PROJECT:
        return IOS_VERSION_LINE.sub("", data.decode()).encode()
    return data


def native_key(platform: str, root: Path = ROOT, ref: str | None = None) -> str:
    """The key of the working tree, or of a commit or tag."""
    if platform not in PLATFORMS:
        raise ValueError(f"platform must be one of {', '.join(PLATFORMS)}, not {platform!r}")
    paths = HOSTS[platform] + SHARED + (MANIFEST,)
    # A file deleted in the working tree is not part of what is built.
    files = files_at(root, ref, paths) if ref else {p: (root / p).read_bytes() for p in tracked(root, paths) if (root / p).is_file()}
    if KEYS not in files or MANIFEST not in files:
        raise ValueError(f"{KEYS} and {MANIFEST} must be tracked")
    digest = hashlib.sha256()
    for path in sorted(p for p in files if not TESTS.match(p)):
        body = content(path, files[path])
        digest.update(f"{path}\0{len(body)}\0".encode())
        digest.update(body)
    key = digest.hexdigest()[:KEY_LEN]
    return RELEASED.get((platform, key), key)


def feed_tag(platform: str, root: Path = ROOT) -> str:
    return f"ota-{platform}-{native_key(platform, root)}"


def feed_url(platform: str, root: Path = ROOT) -> str:
    return f"https://github.com/{REPO}/releases/download/{feed_tag(platform, root)}/latest.json"


def keys(root: Path = ROOT) -> dict:
    data = json.loads((root / KEYS).read_text(encoding="utf-8"))
    if not data.get("roots") or not data.get("publicKey"):
        raise ValueError(f"{KEYS} needs roots and publicKey")
    return data


def updater(platform: str, root: Path = ROOT) -> dict:
    """nsh.json's "updater" for the phone app: its feed, the manifest key, the package roots."""
    pinned = keys(root)
    packages: dict = {"roots": pinned["roots"]}
    if platform == EARLY_PLATFORM:
        # The app may name another feed (the early one); NSH holds it to the same keys.
        packages["source"] = "runtime"
    return {"url": feed_url(platform, root), "publicKey": pinned["publicKey"], "packages": packages}


def build_code(version: str) -> int:
    """The build of a release or, for X.Y.Z-early.N, the one X.Y.Z-beta.N has."""
    return release_identity.build_code(EARLY_RE.sub(r"\1-beta.\2", version))


def git(root: Path, *args: str) -> str:
    return subprocess.run(["git", "-C", str(root), *args], check=True, capture_output=True, text=True).stdout.strip()


def early(root: Path = ROOT) -> dict:
    """This commit's early package, or why there is none. Needs the whole history and its tags."""
    tags = git(root, "tag", "--merged", "HEAD", "--list", "v*", "--sort=-v:refname").splitlines()
    released = next((tag for tag in tags if STABLE_TAG.match(tag)), None)
    if released is None:
        raise ValueError("no stable release in this commit's history (fetch the tags and the whole history)")
    count = int(git(root, "rev-list", "--count", "--first-parent", f"{released}..HEAD"))
    if count == 0:
        return {"skip": f"this commit is in {released}"}
    if count > release_identity.MAX_BETA:
        return {"skip": f"{count} changes since {released}, and a build number holds {release_identity.MAX_BETA}: the next release starts the count again"}
    if native_key(EARLY_PLATFORM, root, "HEAD") != native_key(EARLY_PLATFORM, root, released):
        return {"skip": f"native code changed since {released}, whose apps cannot run it; the next release's can"}
    version = f"{release_identity.next_release(released[1:])}-early.{count}"
    return {"version": version, "build": build_code(version), "feed": f"{feed_tag(EARLY_PLATFORM, root)}-early"}


def config(platform: str, version: str | None = None, root: Path = ROOT) -> dict:
    """nsh-updater.json, as `nsh package` writes it: the app's id, version and build, and its updater."""
    manifest = release_identity.read_manifest(root)
    version = version or release_identity.read_version(root)
    return {"id": manifest["id"], "name": manifest.get("name"), "version": version,
            "build": build_code(version), **updater(platform, root)}


def entry(platform: str, version: str | None = None, root: Path = ROOT) -> dict:
    """The nsh.json `nsh update-manifest` reads the id, version and keys from."""
    built = config(platform, version, root)
    return {"id": built["id"], "name": built["name"], "version": built["version"], "build": built["build"],
            "updater": updater(platform, root)}


def check(platform: str, built: dict, root: Path = ROOT) -> None:
    """The nsh-updater.json out of a built app reads this checkout's feed and trusts its keys, and no others."""
    expected = updater(platform, root)
    for name, value in expected.items():
        if built.get(name) != value:
            raise ValueError(f"the {platform} app's {name} is {built.get(name)!r}, this checkout's is {value!r}")


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Mewla's OTA feed and app configuration")
    parser.add_argument("what", choices=("key", "feed", "url", "config", "entry", "check", "early"))
    parser.add_argument("platform", choices=PLATFORMS, nargs="?")
    parser.add_argument("file", type=Path, nargs="?", help="check: the built app's nsh-updater.json")
    parser.add_argument("--root", type=Path, default=ROOT)
    parser.add_argument("--version", help="the release's version (default: client/ui/nsh.json's)")
    parser.add_argument("--out", type=Path, help="config: the file; entry: the directory")
    args = parser.parse_args(argv)
    if (args.platform is None) != (args.what == "early"):
        parser.error("early takes no platform" if args.platform else f"{args.what} needs a platform")
    try:
        if args.what == "early":
            print("\n".join(f"{name}={value}" for name, value in early(args.root).items()))
        elif args.what == "key":
            print(native_key(args.platform, args.root))
        elif args.what == "feed":
            print(feed_tag(args.platform, args.root))
        elif args.what == "url":
            print(feed_url(args.platform, args.root))
        elif args.what == "check":
            if args.file is None:
                parser.error("check needs the built app's nsh-updater.json")
            check(args.platform, json.loads(args.file.read_text(encoding="utf-8")), args.root)
            print(f"ok: the {args.platform} app reads {feed_tag(args.platform, args.root)}")
        elif args.out is None:
            parser.error(f"{args.what} needs --out")
        elif args.what == "config":
            args.out.parent.mkdir(parents=True, exist_ok=True)
            args.out.write_text(json.dumps(config(args.platform, args.version, args.root)) + "\n", encoding="utf-8")
        else:
            args.out.mkdir(parents=True, exist_ok=True)
            (args.out / "nsh.json").write_text(json.dumps(entry(args.platform, args.version, args.root), indent=2) + "\n", encoding="utf-8")
            # `nsh update-manifest` wants the entry's module beside its nsh.json; a stub stands for the app's.
            (args.out / "App.tsx").write_text("export default function App() { return null; }\n", encoding="utf-8")
    except (ValueError, OSError, subprocess.CalledProcessError, release_identity.IdentityError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

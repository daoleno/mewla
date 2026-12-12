#!/usr/bin/env python3
"""The product screenshots' manifest (scripts/shots/manifest.json) and the guard the site build runs.

Every picture of the app that the site or the README shows comes from scripts/shots/product-shots.sh, which
records each one here: where it was taken (lane, device, idiom, host), what (scene, scheme), from which app
commit, and the picture's sha256. A phone or foldable picture also records the hash of the files that lay out
the phone's header and home (LAYOUT_FILES): when they change, the picture is stale.

  manifest.py record --lane L --device D --idiom I --host H --scene S --scheme light|dark [--commit C --taken DAY] FILE...
                           (product-shots.sh calls it; by hand only for the native captures it cannot make yet:
                           lanes mac-manual and android-widget-manual, which show no phone header)
  manifest.py check        what the site build runs: exit 1 with the reasons when a picture is missing,
                           hand-replaced, or older than the phone layout it shows
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
import subprocess
import sys
from datetime import date
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
MANIFEST = ROOT / "scripts" / "shots" / "manifest.json"
REGENERATE = "scripts/shots/product-shots.sh"

# The pictures of the app: every one of them must be in the manifest. Drawn art (site/landing, icons) is not.
COVERED = ["site/shots/**/*", "site/get/android/*.webp", "site/get/ios/*.webp", "docs/assets/mewla-*", "site/og-*.jpg"]
IMAGE = {".png", ".webp", ".jpg", ".jpeg", ".avif"}

# What draws the phone's header and home: the capsule, the page frame, the layout gates (phone idiom, wide).
LAYOUT_FILES = [
    "client/ui/home/Home.tsx",
    "client/ui/shell/Capsule.tsx",
    "client/core/shell/capsule.ts",
    "client/ui/shell/NavPage.tsx",
    "client/ui/shell/layout.ts",
]
# Lanes that render the phone idiom (the capsule header lives there): the native hosts and a phone's browser.
MOBILE_LANES = {"android", "ios", "web-phone"}


def sha256(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


def layout_hash() -> str:
    digest = hashlib.sha256()
    for name in LAYOUT_FILES:
        digest.update(name.encode() + b"\0" + (ROOT / name).read_bytes() + b"\0")
    return digest.hexdigest()


def covered() -> list[str]:
    found: set[str] = set()
    for pattern in COVERED:
        for path in ROOT.glob(pattern):
            if path.is_file() and path.suffix.lower() in IMAGE:
                found.add(path.relative_to(ROOT).as_posix())
    return sorted(found)


def load() -> dict:
    if MANIFEST.exists():
        return json.loads(MANIFEST.read_text(encoding="utf-8"))
    return {"about": f"Written by {REGENERATE}; checked by scripts/shots/manifest.py check (site build).", "shots": {}}


def save(data: dict) -> None:
    data["shots"] = dict(sorted(data["shots"].items()))
    MANIFEST.write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")


def app_commit() -> str:
    if os.environ.get("SHOTS_COMMIT"):  # a copy of the checkout without .git (a Mac that runs the ios lane)
        return os.environ["SHOTS_COMMIT"]

    def git(*args: str) -> str:
        return subprocess.run(["git", "-C", str(ROOT), *args], capture_output=True, text=True, check=False).stdout.strip()

    commit = git("rev-parse", "--short=12", "HEAD")
    dirty = git("status", "--porcelain", "--", "client/ui", "client/core")
    return commit + ("+dirty" if dirty else "")


def record(args: argparse.Namespace) -> int:
    data = load()
    commit = args.commit or app_commit()
    for name in args.files:
        path = (Path.cwd() / name).resolve()
        rel = path.relative_to(ROOT).as_posix()
        entry = {
            "lane": args.lane,
            "device": args.device,
            "idiom": args.idiom,
            "host": args.host,
            "scene": args.scene,
            "scheme": args.scheme,
            "commit": commit,
            "taken": args.taken or date.today().isoformat(),
            "sha256": sha256(path),
        }
        if args.lane in MOBILE_LANES:
            entry["layout"] = layout_hash()
        data["shots"][rel] = entry
    save(data)
    return 0


def problems() -> list[str]:
    data = load()
    shots = data.get("shots", {})
    out: list[str] = []
    layout = layout_hash()
    for rel in covered():
        entry = shots.get(rel)
        if entry is None:
            out.append(f"{rel}: not made by {REGENERATE} (no manifest entry)")
            continue
        if sha256(ROOT / rel) != entry.get("sha256"):
            out.append(f"{rel}: differs from the picture {REGENERATE} recorded (replaced by hand?)")
        if entry.get("lane") in MOBILE_LANES and entry.get("layout") != layout:
            out.append(f"{rel}: the phone header/home layout changed since it was taken ({', '.join(LAYOUT_FILES)})")
    for rel in shots:
        if not (ROOT / rel).is_file():
            out.append(f"{rel}: in the manifest but missing")
    return out


def check(_: argparse.Namespace) -> int:
    found = problems()
    if found:
        print("product screenshots are stale or not from the pipeline:\n  " + "\n  ".join(found), file=sys.stderr)
        print(f"regenerate them with {REGENERATE} (see its --help)", file=sys.stderr)
        return 1
    print(f"product screenshots: {len(covered())} in the manifest, layout current")
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    sub = parser.add_subparsers(dest="command", required=True)
    rec = sub.add_parser("record")
    for flag in ("lane", "device", "idiom", "host", "scene", "scheme"):
        rec.add_argument(f"--{flag}", required=True)
    rec.add_argument("--commit", help="the app commit (default: HEAD, or SHOTS_COMMIT)")
    rec.add_argument("--taken", help="the day it was taken (default: today)")
    rec.add_argument("files", nargs="+")
    rec.set_defaults(run=record)
    sub.add_parser("check").set_defaults(run=check)
    args = parser.parse_args()
    return args.run(args)


if __name__ == "__main__":
    sys.exit(main())

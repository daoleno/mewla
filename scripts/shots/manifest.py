#!/usr/bin/env python3
"""The product screenshots' manifest (scripts/shots/manifest.json) and the guard the site build runs.

Every picture of the app that the site or the README shows comes from scripts/shots/product-shots.sh, which
records each one here: where it was taken (lane, device, idiom, host), what (scene, scheme), from which app
commit, and the picture's sha256. A phone or foldable picture also records the fingerprint of what its scene renders
(--render, a key of client/ui/fixture/shotScenes.json): when the app renders that scene differently, the picture is stale.

The fingerprints come from client/ui/fixture/ShotScenes.test.tsx, which renders each scene headless (texts, accessibility
tree, where the chrome and each text sit and in which colors) and fails when shotScenes.json is out of date. So an edit
no shot renders (a branch of Home.tsx no shot reaches) changes nothing here, and one that does fails the client's tests
first, then, once the fingerprints are written, the site build until the pictures are retaken.

  manifest.py record --lane L --device D --idiom I --host H --scene S --scheme light|dark [--render KEY]
                     [--commit C --taken DAY] FILE...
                           (product-shots.sh calls it; by hand only for the native captures it cannot make yet:
                           lanes mac-manual and android-widget-manual, which show no phone header)
  manifest.py scenes       write shotScenes.json from what the app renders now, in Etc/UTC (NSH: $NSH or ~/.nsh/bin/nsh)
  manifest.py check        what the site build runs: exit 1 with the reasons when a picture is missing,
                           hand-replaced, or older than what its scene renders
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

SCENES = ROOT / "client" / "ui" / "fixture" / "shotScenes.json"
SCENES_TEST = "fixture/ShotScenes.test.tsx"
# Lanes that render the phone idiom (the capsule header lives there): the native hosts and a phone's browser.
MOBILE_LANES = {"android", "ios", "web-phone"}


def sha256(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


def scene_prints() -> dict[str, str]:
    return json.loads(SCENES.read_text(encoding="utf-8")).get("scenes", {})


def nsh_binary() -> str:
    return os.environ.get("NSH") or str(Path(os.environ.get("NSH_HOME") or Path.home() / ".nsh") / "bin" / "nsh")


def scenes(_: argparse.Namespace) -> int:
    nsh = nsh_binary()
    # The zone the fingerprints are written in (ShotScenes.test.tsx ZONE): the fixture's Calendar is in local wall time.
    env = {**os.environ, "TZ": "Etc/UTC"}
    run = subprocess.run([nsh, "test", SCENES_TEST], cwd=ROOT / "client" / "ui", env=env, capture_output=True, text=True, check=False)
    found = {}
    for line in (run.stdout + run.stderr).splitlines():
        parts = line.split()
        if len(parts) == 3 and parts[0] == "SHOT-SCENE":
            found[parts[1]] = parts[2]
    if not found:
        print(run.stdout + run.stderr, file=sys.stderr)
        print(f"{SCENES_TEST} printed no fingerprints", file=sys.stderr)
        return 1
    version = subprocess.run([nsh, "--version"], capture_output=True, text=True, check=False).stdout.strip()
    old = scene_prints() if SCENES.exists() else {}
    SCENES.write_text(json.dumps({
        "about": f"Written by scripts/shots/manifest.py scenes from client/ui/{SCENES_TEST}; read by its check.",
        "nsh": version,
        "scenes": dict(sorted(found.items())),
    }, indent=2) + "\n", encoding="utf-8")
    changed = sorted(k for k in found.keys() | old.keys() if found.get(k) != old.get(k))
    print(f"{SCENES.relative_to(ROOT)}: {len(found)} scenes" + (f", changed: {', '.join(changed)}" if changed else ", unchanged"))
    return 0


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
            prints = scene_prints()
            if args.render not in prints:
                raise SystemExit(f"--render {args.render!r}: not a scene of {SCENES.relative_to(ROOT)} ({', '.join(prints)})")
            entry["render"] = args.render
            entry["render_print"] = prints[args.render]
        data["shots"][rel] = entry
    save(data)
    return 0


def problems() -> list[str]:
    data = load()
    shots = data.get("shots", {})
    out: list[str] = []
    prints = scene_prints()
    for rel in covered():
        entry = shots.get(rel)
        if entry is None:
            out.append(f"{rel}: not made by {REGENERATE} (no manifest entry)")
            continue
        if sha256(ROOT / rel) != entry.get("sha256"):
            out.append(f"{rel}: differs from the picture {REGENERATE} recorded (replaced by hand?)")
        if entry.get("lane") in MOBILE_LANES:
            render = entry.get("render")
            if render not in prints:
                out.append(f"{rel}: its scene {render!r} is not in {SCENES.relative_to(ROOT)}")
            elif entry.get("render_print") != prints[render]:
                out.append(f"{rel}: the app renders its scene {render} differently since it was taken")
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
    print(f"product screenshots: {len(covered())} in the manifest, every phone scene as taken")
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    sub = parser.add_subparsers(dest="command", required=True)
    rec = sub.add_parser("record")
    for flag in ("lane", "device", "idiom", "host", "scene", "scheme"):
        rec.add_argument(f"--{flag}", required=True)
    rec.add_argument("--render", help="the scene's key in shotScenes.json (phone lanes: android, ios, web-phone)")
    rec.add_argument("--commit", help="the app commit (default: HEAD, or SHOTS_COMMIT)")
    rec.add_argument("--taken", help="the day it was taken (default: today)")
    rec.add_argument("files", nargs="+")
    rec.set_defaults(run=record)
    sub.add_parser("scenes").set_defaults(run=scenes)
    sub.add_parser("check").set_defaults(run=check)
    args = parser.parse_args()
    return args.run(args)


if __name__ == "__main__":
    sys.exit(main())

#!/usr/bin/env python3
"""Google Play's "What's new" (en-US) for a release, written from release-notes/<version>.json.

  play-whats-new.py --version 0.4.60 [--notes-dir release-notes]

The same words the app shows after an update: each highlight (title and line) that is for Android, then the
fixes, one bullet each. Play allows 500 characters: whole bullets are dropped from the end until it fits, never
cut mid-sentence. A beta (0.4.59-beta.1) reads the file of its stable version; a version with no file prints
nothing and exits 0 (Play then shows no notes). Prints the text to stdout.
"""

from __future__ import annotations

import argparse
import json
import pathlib
import sys

LIMIT = 500  # Play's limit for one release note, per language


def bullets(notes: dict) -> list[str]:
    items = []
    for highlight in notes.get("highlights", []):
        platforms = highlight.get("platforms")
        if platforms and "android" not in platforms:
            continue
        items.append(f"• {highlight['title']}: {highlight['line']}")
    items += [f"• {fix}" for fix in notes.get("fixes", [])]
    return items


def compose(notes: dict) -> str:
    kept: list[str] = []
    for item in bullets(notes):
        if len("\n".join(kept + [item])) > LIMIT:
            break
        kept.append(item)
    return "\n".join(kept)


def read_notes(directory: pathlib.Path, version: str) -> dict | None:
    for name in (version, version.split("-")[0]):
        path = directory / f"{name}.json"
        if path.is_file():
            return json.loads(path.read_text(encoding="utf-8"))
    return None


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("--version", required=True)
    parser.add_argument("--notes-dir", type=pathlib.Path, default=pathlib.Path(__file__).resolve().parents[1] / "release-notes")
    args = parser.parse_args(argv)
    notes = read_notes(args.notes_dir, args.version)
    if notes is None:
        print(f"warning: no release-notes file for {args.version}; Play shows no notes", file=sys.stderr)
        return 0
    text = compose(notes)
    if text:
        print(text)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

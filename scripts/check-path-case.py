#!/usr/bin/env python3
"""No two tracked names differ only in letter case: a Mac's disk, and Windows', take them for one.

Two ways: two paths equal but for case (a checkout there holds one of them), and two names an import cannot tell
apart there, the extension being left off: `Band.tsx` beside `band.ts` made `./band` read Band.tsx, and no Mac or
iPhone app could be built while Linux built it fine.
"""
from __future__ import annotations

import subprocess
import sys
from pathlib import Path, PurePosixPath

# What an import finds without its extension.
MODULES = (".ts", ".tsx", ".js", ".jsx")


def collisions(files: list[str]) -> list[list[str]]:
    """The groups of tracked names that differ only in case, each sorted."""
    paths: dict[str, set[str]] = {}
    imports: dict[str, set[str]] = {}
    for file in files:
        path = PurePosixPath(file)
        for part in (path, *path.parents[:-1]):
            paths.setdefault(str(part).lower(), set()).add(str(part))
        if path.suffix in MODULES:
            name = str(path.with_suffix(""))
            imports.setdefault(name.lower(), set()).add(name)
            # A directory with an index is imported by its own name too.
            if path.stem == "index":
                imports.setdefault(str(path.parent).lower(), set()).add(str(path.parent))
    found = [sorted(names) for names in paths.values() if len(names) > 1]
    found += [sorted(names) for names in imports.values() if len(names) > 1 and sorted(names) not in found]
    return sorted(found)


def main() -> int:
    root = Path(__file__).resolve().parents[1]
    listed = subprocess.run(["git", "ls-files", "-z"], cwd=root, check=True, capture_output=True, encoding="utf-8")
    found = collisions([file for file in listed.stdout.split("\0") if file])
    for names in found:
        print(f"error: these differ only in letter case: {' and '.join(names)}", file=sys.stderr)
    return 1 if found else 0


if __name__ == "__main__":
    sys.exit(main())

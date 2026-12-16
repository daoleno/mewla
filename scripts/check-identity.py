#!/usr/bin/env python3
"""No commit in Mewla has a Co-authored-by trailer.

Checks the whole history reachable from each REV (default HEAD). Any author and any committer are
fine; only the trailer fails. Prints one line per bad commit and exits 1; prints the count checked
and exits 0 when all are clean.
"""

from __future__ import annotations

import argparse
import re
import subprocess
import sys

TRAILER = re.compile(r"^co-authored-by:", re.IGNORECASE | re.MULTILINE)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("revs", nargs="*", default=["HEAD"])
    args = parser.parse_args()
    out = subprocess.run(
        ["git", "log", "--format=%H%x1f%B%x1e", *args.revs, "--"],
        capture_output=True, text=True, check=True,
    ).stdout
    checked = bad = 0
    for record in out.split("\x1e"):
        record = record.strip("\n")
        if not record:
            continue
        sha, message = record.split("\x1f", 1)
        checked += 1
        if TRAILER.search(message):
            bad += 1
            print(f"{sha[:12]}: Co-authored-by trailer")
    if bad:
        print(f"{bad} of {checked} commits carry a Co-authored-by trailer. Drop it (git commit --amend), "
              "or squash the PR on github.com with a message without it.", file=sys.stderr)
        return 1
    print(f"{checked} commits, none with a Co-authored-by trailer")
    return 0


if __name__ == "__main__":
    sys.exit(main())

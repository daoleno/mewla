#!/usr/bin/env python3
"""May this stable release's Android go out before the GitHub release is public (docs/ci-release.md#android-first)?

  android-ahead.py floor --tag vX.Y.Z            the app works with a computer people can already get
  android-ahead.py run --tag vX.Y.Z --run ID     and that release run validated the tag and built and walked its APK

`floor`: MIN_COMPUTER_VERSION (client/core/update/version.ts) is no newer than the Latest release. A release that raises
it past that waits for the whole release: its app would ask for a computer update nobody can install yet.
`run`: the run is release-artifacts.yml's own, dispatched at the tag or from main (never another branch or repository),
and each job Android depends on succeeded in it. The run may still be going: its Mac jobs are what is not waited for.
Prints what holds. Exits 3 when the app needs a computer version that is not out, 1 for any other reason, naming it. Needs gh with GH_TOKEN (contents and actions: read).
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
from pathlib import Path

WORKFLOW = ".github/workflows/release-artifacts.yml"
STABLE = re.compile(r"^v(\d+)\.(\d+)\.(\d+)$")
# release-artifacts.yml's job names: the reviewed tag green on main, the signed APK, and its first run and flows.
JOBS = (
    "Validate immutable reviewed tag",
    "Build and verify signed Android",
    "Android first-run on the signed APK",
    "Android flows-a on the signed APK",
    "Android flows-b on the signed APK",
)


class NotYet(Exception):
    pass


class NeedsNewerComputer(NotYet):
    """Android waits for the whole release: an answer, not a fault."""


def key(version: str) -> tuple[int, ...]:
    return tuple(int(part) for part in re.match(r"v?(\d+)\.(\d+)\.(\d+)", version).groups())


def floor(source: str, latest: str) -> str:
    found = re.search(r'export const MIN_COMPUTER_VERSION = "(\d+\.\d+\.\d+)";', source)
    if not found:
        raise NotYet("client/core/update/version.ts names no MIN_COMPUTER_VERSION")
    if key(found[1]) > key(latest):
        raise NeedsNewerComputer(f"the app needs Mewla {found[1]} on the computer, and {latest} is the newest people can get: Android waits for the whole release")
    return f"the app works with computers from {found[1]} on; {latest} is out"


def walked(tag: str, repo: str, run: dict, jobs: list[dict]) -> str:
    if run["path"].split("@")[0] != WORKFLOW:
        raise NotYet(f"run {run['id']} is {run['path']}, not {WORKFLOW}")
    if run["event"] not in ("push", "workflow_dispatch") or (run.get("head_repository") or {}).get("full_name") != repo:
        raise NotYet(f"run {run['id']} is no release run of {repo}")
    if run["head_branch"] not in (tag, "main"):
        raise NotYet(f"run {run['id']} is at {run['head_branch']}, neither {tag} nor main")
    results = {job["name"]: job["conclusion"] or job["status"] for job in jobs}
    bad = [f"{name}: {results.get(name, 'missing')}" for name in JOBS if results.get(name) != "success"]
    if bad:
        raise NotYet(f"run {run['id']} did not pass everything Android needs ({'; '.join(bad)})")
    return f"run {run['id']} validated {tag}, built and signed its APK and walked it"


def gh(path: str) -> dict:
    return json.loads(subprocess.run(["gh", "api", path], check=True, capture_output=True, text=True, timeout=60).stdout)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("what", choices=["floor", "run"])
    parser.add_argument("--tag", required=True)
    parser.add_argument("--run", type=int)
    parser.add_argument("--repo", default=os.environ.get("GITHUB_REPOSITORY", "daoleno/mewla"))
    parser.add_argument("--root", type=Path, default=Path(__file__).resolve().parents[1], help="the tag's checkout")
    args = parser.parse_args(argv)
    try:
        if not STABLE.match(args.tag):
            raise NotYet(f"{args.tag} is not a stable vX.Y.Z tag")
        print(floor((args.root / "client/core/update/version.ts").read_text(encoding="utf-8"), gh(f"repos/{args.repo}/releases/latest")["tag_name"]))
        if args.what == "run":
            if not args.run:
                raise NotYet("--run names the release run")
            base = f"repos/{args.repo}/actions/runs/{args.run}"
            print(walked(args.tag, args.repo, gh(base), gh(f"{base}/jobs?per_page=100")["jobs"]))
    except (NotYet, OSError, KeyError, subprocess.SubprocessError) as exc:
        detail = (exc.stderr or "").strip() if isinstance(exc, subprocess.CalledProcessError) else ""
        print(f"not yet: {exc}{': ' + detail if detail else ''}", file=sys.stderr)
        return 3 if isinstance(exc, NeedsNewerComputer) else 1
    return 0


if __name__ == "__main__":
    sys.exit(main())

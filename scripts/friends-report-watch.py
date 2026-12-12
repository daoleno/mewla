#!/usr/bin/env python3
"""Trigger check: print the Friends reports filed since the last check, or nothing.

Brain's Trigger "Friends report watch" runs this every 15 minutes. It reads the hosted Friends
service's operator route through `mewla friends reports -json`, which signs as this computer's Mewla
account (an operator in config/deploy.yml's -friends-operators). When reports were filed since the
cursor it prints one block per report (what was reported, its link, the reason, how many different
people reported it, whether it is hidden) and then moves the cursor on; with none it prints nothing,
so the Trigger stays quiet. A failed read prints the reason to stderr, exits 1 and keeps the cursor,
so nothing is skipped.

The cursor is in the script's own state file (--state). With no state file the first run starts
from the reports already filed: it records them as seen and prints nothing.
"""

from __future__ import annotations

import argparse
import datetime
import json
import os
import pathlib
import subprocess
import sys

DEFAULT_STATE = pathlib.Path.home() / ".local/state/mewla/friends-report-watch.json"


def read_reports(mewla: str, after: str) -> dict:
    command = [mewla, "friends", "reports", "-json"]
    if after:
        command += ["-after", after]
    result = subprocess.run(command, capture_output=True, text=True, timeout=90)
    if result.returncode != 0:
        raise RuntimeError((result.stderr or result.stdout).strip() or f"exit {result.returncode}")
    return json.loads(result.stdout)


def load_cursor(path: pathlib.Path) -> str | None:
    try:
        return str(json.loads(path.read_text()).get("after", ""))
    except FileNotFoundError:
        return None


def save_cursor(path: pathlib.Path, after: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = path.with_name(path.name + ".tmp")
    temporary.write_text(json.dumps({"after": after}) + "\n")
    os.replace(temporary, path)


def describe(report: dict) -> str:
    at = datetime.datetime.fromtimestamp(report.get("created_at", 0) / 1000, datetime.timezone.utc)
    reporters = report.get("reporters", 0)
    lines = [
        f"- {report.get('kind')} {report.get('target_id')} (report {report.get('id')}, {at:%Y-%m-%d %H:%M} UTC)",
        f"  link: {report.get('link') or 'none, the item is already deleted'}",
        f"  reason: {json.dumps(report.get('reason', ''), ensure_ascii=False)}",
        f"  different people who reported it: {reporters}",
        f"  hidden: {'yes' if report.get('hidden') else 'no'}",
    ]
    if report.get("author") or report.get("text"):
        lines.append(f"  @{report.get('author', '')}: {json.dumps(report.get('text', ''), ensure_ascii=False)}")
    return "\n".join(lines)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--state", type=pathlib.Path, default=DEFAULT_STATE, help="cursor file")
    parser.add_argument("--mewla", default="mewla", help="the mewla command")
    args = parser.parse_args(argv)

    cursor = load_cursor(args.state)
    try:
        page = read_reports(args.mewla, cursor or "")
    except (RuntimeError, ValueError, OSError, subprocess.SubprocessError) as error:
        print(f"friends-report-watch: {error}", file=sys.stderr)
        return 1
    reports = page.get("reports") or []
    after = page.get("next") or (cursor or "")
    if cursor is not None and reports:
        count = len(reports)
        print(f"{count} new Friends report{'s' if count != 1 else ''}:")
        for report in reports:
            print(describe(report))
        if page.get("more"):
            print("More reports are waiting; the next check reads them.")
        sys.stdout.flush()
    if after != cursor:
        save_cursor(args.state, after)
    return 0


if __name__ == "__main__":
    sys.exit(main())

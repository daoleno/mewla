#!/usr/bin/env python3
"""A job GitHub gave no machine ran nothing, so it is run again (docs/ci-release.md#a-job-that-got-no-machine).

GitHub ends such a job as cancelled after about 15 min, with no runner, no step and the annotation "The job was not
acquired by Runner of type hosted even after multiple attempts". .github/workflows/rerun-unacquired.yml runs this on a
run that ended red. It asks GitHub for "Re-run failed jobs", waits for that attempt and looks again, up to
MAX_ATTEMPTS attempts of the run, then fails. One job that failed for itself leaves the whole run as it is, and so does
a newer run that took this one's place.

  rerun-unacquired.py --run ID                          # rerun, wait, look again
  rerun-unacquired.py --run ID --ask-again              # first: an iPhone run whose Mac does not come asks anew
  rerun-unacquired.py --run ID --dry-run [--attempt N]  # say what it would do; sends GET requests only

Needs gh with GH_TOKEN (actions: write, checks: read) and GITHUB_REPOSITORY.
"""

import argparse
import datetime
import json
import os
import re
import subprocess
import sys
import time

NOT_ACQUIRED = "was not acquired by Runner of type hosted"
# The first try and five reruns. 2026-12-22, CI run 51095440065: four attempts in a row got no machine.
MAX_ATTEMPTS = 6
# A Mac comes at once or late. Of 166 requests on 2026-12-24/25, 51 had one within 1 min, 6 more within 3, none between
# 3 and 5 min, and 66 never. A new request made while another had waited over 2 min still got one within 3 min in 39
# of 117; the waiting ones got one in the 3 min that followed in 1 of 110. So a request 2 min old is worth less than a new
# one, and an iPhone run, which is one Mac job and has done nothing without it, is cancelled and asked again.
# Ten times, not five: v0.5.17's two runs got nothing in five; then one had a Mac 3 s after its sixth request, and the
# other waited that one's 15 min for nothing and had one at once with its seventh.
ASK_AFTER = 120
ASK_TIMES = 10
IOS = ".github/workflows/ios-release.yml"
RELEASE = ".github/workflows/release-artifacts.yml"
# Jobs that only judge the results of other jobs: red because of them, never for themselves.
GATES = {(RELEASE, "Every check passed")}
# client/scripts/lib/artifact.sh and the release's stage job, waiting for what another job of the run makes.
WAITED = re.compile(r"^(?P<job>.+) ended without \S+ \(completed cancelled\)$")
EXIT_CODE = re.compile(r"^Process completed with exit code \d+\.$")
VERSION = re.compile(r"\bv\d+\.\d+\.\d+(-beta\.\d+)?")


def never_started(job: dict, notes: list[str]) -> bool:
    return (
        job["conclusion"] in ("cancelled", "failure")
        and not job.get("runner_name")
        and not job.get("steps")
        and any(NOT_ACQUIRED in note for note in notes)
    )


def mac(job: dict) -> bool:
    return any(label.startswith(("macos-", "xcode-")) for label in job["labels"])


def waited_for(job: dict, notes: list[str], lost: set[str]) -> bool:
    """It failed only because a job that never started did not hand it an artifact."""
    own = [note for note in notes if not EXIT_CODE.match(note)]
    waits = [WAITED.match(note) for note in own]
    return job["conclusion"] == "failure" and bool(own) and all(m and m["job"] in lost for m in waits)


def red(jobs: list[dict]) -> list[dict]:
    return [job for job in jobs if job["conclusion"] not in ("success", "skipped", "neutral")]


def no_mac_yet(jobs: list[dict], now: float) -> bool:
    """All the run still waits for is a Mac it asked for over ASK_AFTER ago: nothing in it has started."""
    left = [job for job in jobs if job["status"] != "completed"]
    return bool(left) and all(
        not job.get("runner_name") and job["status"] == "queued"
        and mac(job) and now - when(job["created_at"]) >= ASK_AFTER
        for job in left
    )


def when(stamp: str) -> float:
    return datetime.datetime.fromisoformat(stamp.replace("Z", "+00:00")).timestamp()


def attempts_allowed(path: str) -> int:
    """The quick asks of an iPhone run come on top: the six that wait their full 15 min stay."""
    return MAX_ATTEMPTS + (ASK_TIMES if path == IOS else 0)


def decide(path: str, attempt: int, jobs: list[dict], notes: dict[int, list[str]]) -> tuple[str, list[str]]:
    """What to do with a finished attempt, and one line per red job saying why.

    none: no job went without a machine. leave: one did, but something also failed for itself. exhausted: it keeps
    happening. rerun: every red job is one that never started, or is red only because of one.
    """
    bad = red(jobs)
    lost = {job["name"] for job in bad if never_started(job, notes.get(job["id"], []))}
    lines, real = [], False
    for job in bad:
        said = notes.get(job["id"], [])
        if never_started(job, said):
            why = "got no machine"
        elif lost and waited_for(job, said, lost):
            why = "waited for a job that got no machine"
        elif lost and job["conclusion"] == "failure" and (path, job["name"]) in GATES:
            why = "judges the jobs above"
        else:
            why, real = f"{job['conclusion']} for itself", True
        lines.append(f"{job['name']}: {why}")
    if not lost:
        return "none", lines
    if real:
        return "leave", lines
    return ("exhausted" if attempt >= attempts_allowed(path) else "rerun"), lines


def lane(run: dict) -> tuple:
    """What a newer run of the same workflow shares with this one when it takes its place."""
    if run["path"].split("@")[0] == RELEASE:
        return ()  # a release, or its recovery dispatched from main
    if run["event"] == "workflow_dispatch" and VERSION.search(run["display_title"]):
        return (VERSION.sub("v*", run["display_title"]),)  # iOS: one lane per app, any version
    return (run["head_repository"]["full_name"], run["head_branch"])


def superseded(run: dict, others: list[dict]) -> dict | None:
    """The newer run that makes rerunning this one useless or harmful: a rerun would cancel or queue ahead of it."""
    for other in others:
        if other["run_number"] > run["run_number"] and lane(other) == lane(run):
            if other["event"] == run["event"] or other["status"] != "completed":
                return other
    return None


class GitHub:
    def __init__(self, repo: str, dry_run: bool):
        self.repo, self.dry_run = repo, dry_run

    def call(self, path: str, method: str = "GET"):
        if method != "GET" and self.dry_run:
            raise RuntimeError(f"a dry run sends no {method} ({path})")
        # The API answers 502 now and then. A read is tried again; a write is not sent twice blindly.
        tries = 5 if method == "GET" else 1
        for attempt in range(tries):
            done = subprocess.run(
                ["gh", "api", "-X", method, f"repos/{self.repo}/{path}"], capture_output=True, text=True
            )
            if done.returncode == 0:
                return json.loads(done.stdout) if done.stdout.strip() else {}
            if attempt + 1 < tries:
                time.sleep(5 * 2**attempt)
        raise RuntimeError(f"gh api {method} {path}: {done.stderr.strip()}")

    def run(self, run_id: int, attempt: int | None = None) -> dict:
        return self.call(f"actions/runs/{run_id}" + (f"/attempts/{attempt}" if attempt else ""))

    def jobs(self, run_id: int, attempt: int) -> list[dict]:
        found = self.call(f"actions/runs/{run_id}/attempts/{attempt}/jobs?per_page=100")
        if found["total_count"] > len(found["jobs"]):
            raise RuntimeError(f"run {run_id} has {found['total_count']} jobs, more than one page")
        return found["jobs"]

    def failure_notes(self, job: dict) -> list[str]:
        for again in (False, True):
            found = self.call(f"check-runs/{job['id']}/annotations?per_page=100")
            # A job without a runner can end a moment before its annotation is there.
            if found or job.get("runner_name") or again:
                break
            time.sleep(30)
        return [note["message"] for note in found if note["annotation_level"] == "failure"]

    def newer_run(self, run: dict) -> dict | None:
        recent = self.call(f"actions/workflows/{run['workflow_id']}/runs?per_page=100")["workflow_runs"]
        return superseded(run, recent)


def look(github: GitHub, run: dict) -> str:
    jobs = github.jobs(run["id"], run["run_attempt"])
    notes = {job["id"]: github.failure_notes(job) for job in red(jobs)}
    verdict, lines = decide(run["path"].split("@")[0], run["run_attempt"], jobs, notes)
    print(f"run {run['id']} \"{run['display_title']}\" attempt {run['run_attempt']}: {verdict}")
    for line in lines:
        print(f"  {line}")
    return verdict


def ask_again(github: GitHub, run_id: int) -> None:
    """Up to ASK_TIMES: cancel an iPhone run that still has no Mac after ASK_AFTER, and run it again."""
    for _ask in range(ASK_TIMES):
        while True:
            run = github.run(run_id)
            if run["path"].split("@")[0] != IOS:
                raise RuntimeError(f"only an iPhone release run is asked again, not {run['path']}")
            jobs = github.jobs(run_id, run["run_attempt"])
            if run["status"] == "completed" or any(job.get("runner_name") and mac(job) for job in jobs):
                return
            if no_mac_yet(jobs, time.time()):
                break
            time.sleep(10)
        newer = github.newer_run(run)
        if newer:
            print(f"a newer run ({newer['id']}) has taken its place: not asked again")
            return
        attempt = run["run_attempt"]
        github.call(f"actions/runs/{run_id}/cancel", "POST")
        # From here the run must come back: a cancelled run that stays cancelled is worse than a slow one.
        for _ in range(30):
            time.sleep(10)
            run = github.run(run_id)
            if run["run_attempt"] > attempt:
                break
            if run["status"] == "completed":
                if run["conclusion"] != "cancelled":
                    return  # it ended by itself just before
                try:
                    github.call(f"actions/runs/{run_id}/rerun-failed-jobs", "POST")
                except RuntimeError as exc:
                    print(f"GitHub did not start it again yet: {exc}")
        else:
            raise RuntimeError(f"run {run_id} was cancelled to ask for a new Mac and did not start again: rerun it by hand")
        print(f"no Mac within {ASK_AFTER // 60} min of attempt {attempt}: asked again")


def main(argv: list[str] | None = None, make_github=GitHub) -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--run", type=int, required=True, help="a workflow run id")
    parser.add_argument("--dry-run", action="store_true", help="only say what it would do")
    parser.add_argument("--ask-again", action="store_true", help="an iPhone run without a Mac asks for a new one early")
    parser.add_argument("--attempt", type=int, help="with --dry-run: an earlier attempt of the run")
    args = parser.parse_args(argv)
    if args.attempt and not args.dry_run:
        parser.error("--attempt goes with --dry-run")
    if args.ask_again and args.dry_run:
        parser.error("--ask-again does not go with --dry-run")
    sys.stdout.reconfigure(line_buffering=True)
    github = make_github(os.environ.get("GITHUB_REPOSITORY", "daoleno/mewla"), args.dry_run)
    url = f"{os.environ.get('GITHUB_SERVER_URL', 'https://github.com')}/{github.repo}/actions/runs/{args.run}"

    if args.dry_run:
        run = github.run(args.run, args.attempt)
        if run["status"] != "completed":
            print(f"run {args.run} is {run['status']}: nothing to judge yet")
            return 0
        verdict, newer = look(github, run), github.newer_run(run)
        if newer:
            print(f"  a newer run has taken its place today ({newer['id']}): it would be left")
        elif verdict == "rerun":
            print("  it would ask for Re-run failed jobs")
        return 0

    if args.ask_again:
        ask_again(github, args.run)
    asked = 0  # the attempt whose failed jobs were last asked to run again
    while True:
        run = github.run(args.run)
        if run["status"] != "completed" or run["run_attempt"] <= asked:
            time.sleep(120)
            continue
        verdict = look(github, run)
        if verdict == "none":
            return 0
        if verdict == "leave":
            print(f"::warning::a job of {url} got no machine and was not rerun: another job failed for itself")
            return 0
        newer = github.newer_run(run)
        if newer:
            print(f"a newer run ({newer['id']}) has taken its place: left as it is")
            return 0
        if verdict == "exhausted":
            print(f"::error::{url} still gets no machine after {run['run_attempt']} attempts; rerun it by hand")
            return 1
        asked = run["run_attempt"]
        try:
            github.call(f"actions/runs/{args.run}/rerun-failed-jobs", "POST")
        except RuntimeError:
            now = github.run(args.run)
            if now["run_attempt"] == asked and now["status"] == "completed":
                raise
            print("someone else has already started it again")
        print(f"asked for Re-run failed jobs after attempt {asked} of {attempts_allowed(run['path'].split('@')[0])}")


if __name__ == "__main__":
    sys.exit(main())

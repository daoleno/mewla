"""scripts/rerun-unacquired.py: rerun a run that only went without a machine, never one that failed for itself.

fixtures/rerun-unacquired/*.json are attempts of this repository's runs as GitHub's API gave them (the run, its
jobs, their failure annotations; only the fields the script reads).
"""

import copy
import importlib.util
import io
import json
import re
import unittest
from contextlib import redirect_stdout
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parents[2]
FIXTURES = Path(__file__).resolve().parent / "fixtures/rerun-unacquired"
WORKFLOWS = ROOT / ".github/workflows"
spec = importlib.util.spec_from_file_location("rerun_unacquired", ROOT / "scripts/rerun-unacquired.py")
rerun = importlib.util.module_from_spec(spec)
spec.loader.exec_module(rerun)


def recorded(name):
    data = json.loads((FIXTURES / f"{name}.json").read_text())
    data["notes"] = {int(job): notes for job, notes in data["notes"].items()}
    return data


def decide(data):
    return rerun.decide(data["run"]["path"], data["run"]["run_attempt"], data["jobs"], data["notes"])


def job_named(data, part):
    return next(job for job in data["jobs"] if part in job["name"])


class DecisionTests(unittest.TestCase):
    def test_recorded_runs(self):
        for name, verdict in {
            "release-mac-unacquired": "rerun",
            "ios-unacquired": "rerun",
            "ci-macos-fourth-unacquired": "rerun",
            "release-mac-unacquired-and-android-red": "leave",
            "ci-macos-red": "none",
            "ci-cancelled-by-a-push": "none",
            "window-cancelled-by-a-push": "none",
        }.items():
            with self.subTest(name):
                self.assertEqual(decide(recorded(name))[0], verdict)

    def test_the_releases_red_jobs_are_each_explained_by_the_mac_job(self):
        lines = decide(recorded("release-mac-unacquired"))[1]
        self.assertEqual(
            [line.rsplit(": ", 1)[1] for line in lines],
            ["got no machine", "waited for a job that got no machine", "judges the jobs above"],
        )

    def test_it_stops_at_the_bound(self):
        data = recorded("ci-macos-fourth-unacquired")
        data["run"]["run_attempt"] = rerun.MAX_ATTEMPTS - 1
        self.assertEqual(decide(data)[0], "rerun")
        data["run"]["run_attempt"] = rerun.MAX_ATTEMPTS
        self.assertEqual(decide(data)[0], "exhausted")

    def test_a_waiting_job_with_an_error_of_its_own_is_not_rerun(self):
        data = recorded("release-mac-unacquired")
        stage = job_named(data, "Stage, sign")
        data["notes"][stage["id"]].append("SHA256SUMS does not match")
        self.assertEqual(decide(data)[0], "leave")

    def test_waiting_for_a_job_that_did_run_is_a_failure(self):
        data = recorded("release-mac-unacquired")
        stage = job_named(data, "Stage, sign")
        data["notes"][stage["id"]] = ["Build and run the macOS daemon ended without x (completed cancelled)"]
        self.assertEqual(decide(data)[0], "leave")

    def test_a_job_with_a_step_or_a_runner_started(self):
        for field, value in (("steps", [{"name": "Set up job"}]), ("runner_name", "GitHub Actions 1")):
            data = recorded("ios-unacquired")
            data["jobs"][0][field] = value
            self.assertEqual(decide(data)[0], "none", field)

    def test_a_job_cancelled_with_no_runner_and_no_such_annotation_is_left(self):
        data = recorded("ios-unacquired")
        data["notes"][data["jobs"][0]["id"]] = ["The run was canceled by @someone."]
        self.assertEqual(decide(data)[0], "none")
        lost = recorded("release-mac-unacquired")
        lost["jobs"].append({"id": 1, "name": "Other", "conclusion": "cancelled", "runner_name": "", "steps": []})
        self.assertEqual(decide(lost)[0], "leave")


class SupersededTests(unittest.TestCase):
    def run_(self, number, title="CI", event="push", branch="main", path=".github/workflows/ci.yml", status="completed"):
        return {
            "id": number, "run_number": number, "display_title": title, "event": event, "head_branch": branch,
            "path": path, "status": status, "head_repository": {"full_name": "daoleno/mewla"},
        }

    def test_a_newer_push_takes_an_older_ones_place(self):
        old = self.run_(1, "Fix a thing")
        self.assertIsNone(rerun.superseded(old, [old]))
        self.assertIsNotNone(rerun.superseded(old, [self.run_(2, "Prepare v0.5.3"), old]))
        self.assertIsNone(rerun.superseded(old, [self.run_(2, branch="other")]))

    def test_a_newer_dispatch_counts_only_while_it_could_be_cancelled_or_queued_behind(self):
        old = self.run_(1)
        self.assertIsNone(rerun.superseded(old, [self.run_(2, event="workflow_dispatch")]))
        self.assertIsNotNone(rerun.superseded(old, [self.run_(2, event="workflow_dispatch", status="queued")]))

    def test_each_ios_app_has_its_own_line_across_versions(self):
        def ios(number, version, app):
            title = f"iOS signed release {version} {app} testflight"
            return self.run_(number, title, "workflow_dispatch", version, ".github/workflows/ios-release.yml")

        old = ios(1, "v0.5.3", "preview")
        self.assertIsNone(rerun.superseded(old, [ios(2, "v0.5.3", "production")]))
        self.assertIsNotNone(rerun.superseded(old, [ios(3, "v0.5.4", "preview")]))

    def test_a_newer_release_run_from_any_ref_takes_a_releases_place(self):
        def release(number, branch):
            return self.run_(number, "Release artifacts", "workflow_dispatch", branch, rerun.RELEASE)

        self.assertIsNotNone(rerun.superseded(release(1, "v0.5.3"), [release(2, "main")]))


class FakeGitHub(rerun.GitHub):
    """A run whose attempts are recorded ones; a rerun moves to the next."""

    def __init__(self, attempts, newer=()):
        super().__init__("daoleno/mewla", dry_run=False)
        self.attempts, self.newer, self.now, self.posts = attempts, list(newer), 0, []

    def call(self, path, method="GET"):
        if method != "GET":
            if self.dry_run:
                return super().call(path, method)  # which refuses
            self.posts.append(path)
            self.now += 1
            return {}
        data = self.attempts[min(self.now, len(self.attempts) - 1)]
        run = {**data["run"], "run_attempt": self.now + 1, "status": "completed"}
        if path.startswith("check-runs/"):
            job = int(path.split("/")[1])
            return [{"annotation_level": "failure", "message": m} for m in data["notes"].get(job, [])]
        if "/jobs?" in path:
            return {"total_count": len(data["jobs"]), "jobs": data["jobs"]}
        if path.startswith("actions/workflows/"):
            return {"workflow_runs": self.newer}
        return run


class LoopTests(unittest.TestCase):
    def follow(self, github, *args):
        def make(repo, dry_run):
            github.dry_run = dry_run
            return github

        out = io.StringIO()
        with redirect_stdout(out), mock.patch.object(rerun.time, "sleep"), \
                mock.patch.object(rerun.sys.stdout, "reconfigure", create=True):
            code = rerun.main(["--run", "7", *args], make_github=make)
        return code, out.getvalue()

    def green(self):
        data = copy.deepcopy(recorded("ios-unacquired"))
        data["jobs"][0].update(conclusion="success", runner_name="r", steps=[{"name": "Set up job"}])
        return data

    def test_it_reruns_until_a_machine_comes(self):
        lost = recorded("ios-unacquired")
        github = FakeGitHub([lost, lost, self.green()])
        code, out = self.follow(github)
        self.assertEqual((code, github.posts), (0, ["actions/runs/7/rerun-failed-jobs"] * 2))
        self.assertIn("attempt 3: none", out)

    def test_it_gives_up_visibly(self):
        github = FakeGitHub([recorded("ios-unacquired")])
        code, out = self.follow(github)
        self.assertEqual((code, len(github.posts)), (1, rerun.MAX_ATTEMPTS - 1))
        self.assertIn("::error::", out)

    def test_it_leaves_a_real_failure_and_a_superseded_run(self):
        red = FakeGitHub([recorded("release-mac-unacquired-and-android-red")])
        self.assertEqual((self.follow(red)[0], red.posts), (0, []))
        lost = recorded("ios-unacquired")
        newer = {**lost["run"], "id": 8, "run_number": lost["run"]["run_number"] + 1}
        replaced = FakeGitHub([lost], [newer])
        self.assertEqual((self.follow(replaced)[0], replaced.posts), (0, []))

    def test_a_dry_run_sends_nothing(self):
        github = FakeGitHub([recorded("release-mac-unacquired")])
        code, out = self.follow(github, "--dry-run")
        self.assertEqual((code, github.posts), (0, []))
        self.assertIn("would ask for Re-run failed jobs", out)
        with self.assertRaisesRegex(RuntimeError, "a dry run sends no POST"):
            rerun.GitHub("o/r", dry_run=True).call("actions/runs/1/rerun-failed-jobs", "POST")


class WorkflowContractTests(unittest.TestCase):
    def test_it_watches_every_workflow_with_a_mac_job(self):
        texts = {path.name: path.read_text() for path in WORKFLOWS.glob("*.yml")}
        mac = {name for name, text in texts.items() if re.search(r"runs-on:.*(macos|xcode)", text)}
        mac |= {name for name, text in texts.items() for called in mac if f"uses: ./.github/workflows/{called}" in text}
        names = {re.search(r"^name: (.+)$", texts[name], re.M)[1] for name in mac}
        listed = texts["rerun-unacquired.yml"].split("    workflows:\n")[1].split("    types:")[0]
        self.assertEqual(set(re.findall(r'- "(.+)"', listed)), names)

    def test_the_runs_a_token_dispatched_ask_the_watcher_themselves(self):
        ask = 'gh workflow run rerun-unacquired.yml --ref main -f "run_id=$GITHUB_RUN_ID" -f dry_run=false ||'
        release = (WORKFLOWS / "release-artifacts.yml").read_text()
        self.assertIn(ask, release.split("\n  report:\n")[1])
        ios = (WORKFLOWS / "ios-release.yml").read_text().split("\n  rerun-if-unacquired:\n")[1]
        self.assertIn("if: always() && needs.archive.result != 'success'", ios)
        self.assertIn("actions: write", ios)
        self.assertIn(ask, ios)

    def test_the_messages_it_reads_are_the_ones_the_release_writes(self):
        helper = (ROOT / "client/scripts/lib/artifact.sh").read_text()
        self.assertIn('fail "$job ended without $name ($state)"', helper)
        release = (WORKFLOWS / "release-artifacts.yml").read_text()
        self.assertIn('fail() { echo "::error::$*"; exit 1; }', release)
        for path, name in rerun.GATES:
            self.assertIn(f"    name: {name}\n", (ROOT / path).read_text())


if __name__ == "__main__":
    unittest.main()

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
        # An iPhone run may spend its quick asks and still has six full waits; any other run has the six.
        for name, attempts in (("ios-unacquired", 11), ("ci-macos-fourth-unacquired", 6)):
            github = FakeGitHub([recorded(name)])
            code, out = self.follow(github)
            self.assertEqual((code, len(github.posts)), (1, attempts - 1), name)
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


class Clock:
    def __init__(self):
        self.now = rerun.when("2026-12-25T05:26:15Z")

    def sleep(self, seconds):
        self.now += seconds


class MacQueue(rerun.GitHub):
    """An iPhone run on a clock: attempt N gets its Mac comes[N-1] seconds after it was asked for (None: never)."""

    def __init__(self, clock, comes, newer=(), refuse=0):
        super().__init__("daoleno/mewla", dry_run=False)
        self.clock, self.comes, self.newer, self.refuse = clock, comes, list(newer), refuse
        self.attempt, self.asked, self.cancelled, self.posts = 1, clock.now, None, []
        self.base = recorded("ios-unacquired")["run"]

    def call(self, path, method="GET"):
        if method == "POST":
            self.posts.append(path.rsplit("/", 1)[1])
            if path.endswith("/cancel"):
                self.cancelled = self.clock.now
            elif self.refuse:
                self.refuse -= 1
                raise RuntimeError("HTTP 502")
            else:
                self.attempt, self.asked, self.cancelled = self.attempt + 1, self.clock.now, None
            return {}
        if path.startswith("actions/workflows/"):
            return {"workflow_runs": self.newer}
        waited = self.clock.now - self.asked
        comes = self.comes[min(self.attempt, len(self.comes)) - 1]
        got = comes is not None and waited >= comes
        done = self.cancelled is not None and self.clock.now - self.cancelled >= 10
        if "/jobs?" in path:
            stamp = rerun.datetime.datetime.fromtimestamp(self.asked, rerun.datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
            archive = {"id": 1, "name": "Signed archive and IPA", "labels": ["xcode-27"], "created_at": stamp, "steps": [],
                       "status": "completed" if done else "in_progress" if got else "queued",
                       "conclusion": "cancelled" if done else None, "runner_name": "Mac" if got else ""}
            watch = {"id": 2, "name": "Watch for a Mac", "labels": ["ubuntu-latest"], "created_at": stamp, "steps": [],
                     "status": "completed", "conclusion": "success", "runner_name": "Linux"}
            return {"total_count": 2, "jobs": [archive, watch]}
        return {**self.base, "run_attempt": self.attempt, "status": "completed" if done else "in_progress",
                "conclusion": "cancelled" if done else None}


class AskAgainTests(unittest.TestCase):
    def ask(self, comes, **kwargs):
        clock = Clock()
        github = MacQueue(clock, comes, **kwargs)
        out = io.StringIO()
        with redirect_stdout(out), mock.patch.object(rerun.time, "sleep", clock.sleep), \
                mock.patch.object(rerun.time, "time", lambda: clock.now):
            rerun.ask_again(github, 7)
        return github, out.getvalue(), clock.now - rerun.when("2026-12-25T05:26:15Z")

    def test_a_mac_that_comes_in_time_is_left_alone(self):
        for seconds in (0, 40, 110):
            self.assertEqual([], self.ask([seconds])[0].posts, seconds)

    def test_a_request_two_minutes_old_is_asked_again_until_a_mac_comes(self):
        github, out, took = self.ask([None, None, 5])
        self.assertEqual(["cancel", "rerun-failed-jobs"] * 2, github.posts)
        self.assertEqual(3, github.attempt)
        self.assertLess(took, 6 * 60)
        self.assertIn("no Mac within 2 min of attempt 2: asked again", out)

    def test_it_asks_five_times_at_most_and_then_waits_like_any_job(self):
        github, _, _ = self.ask([None])
        self.assertEqual((rerun.ASK_TIMES, 6), (github.posts.count("cancel"), github.attempt))

    def test_a_cancelled_run_is_brought_back_though_github_refuses_at_first(self):
        github, _, _ = self.ask([None, 0], refuse=3)
        self.assertEqual((1, 4, 2), (github.posts.count("cancel"), github.posts.count("rerun-failed-jobs"), github.attempt))
        with self.assertRaisesRegex(RuntimeError, "rerun it by hand"):
            self.ask([None], refuse=99)

    def test_a_newer_run_of_the_same_app_is_not_held_up(self):
        base = recorded("ios-unacquired")["run"]
        newer = {**base, "id": 8, "run_number": base["run_number"] + 1}
        self.assertEqual([], self.ask([None], newer=[newer])[0].posts)

    def test_only_a_run_that_waits_for_nothing_but_a_mac(self):
        def job(status="queued", label="xcode-27", runner="", created="2026-12-25T05:26:15Z"):
            return {"status": status, "labels": [label], "runner_name": runner, "created_at": created}

        now = rerun.when("2026-12-25T05:28:20Z")
        self.assertTrue(rerun.no_mac_yet([job()], now))
        self.assertTrue(rerun.no_mac_yet([job(), job("completed", "ubuntu-latest", "Linux")], now))
        for name, jobs in {
            "another job at work": [job(), job("in_progress", "ubuntu-latest", "Linux")],
            "another job queued": [job(), job(label="ubuntu-latest")],
            "a Mac": [job("in_progress", runner="Mac")],
            "too early": [job(created="2026-12-25T05:26:30Z")],
            "nothing left": [job("completed", runner="Mac")],
        }.items():
            self.assertFalse(rerun.no_mac_yet(jobs, now), name)

    def test_any_other_run_is_refused(self):
        clock = Clock()
        github = MacQueue(clock, [None])
        github.base = {**github.base, "path": ".github/workflows/ci.yml"}
        with mock.patch.object(rerun.time, "sleep", clock.sleep), self.assertRaisesRegex(RuntimeError, "only an iPhone"):
            rerun.ask_again(github, 7)
        self.assertEqual([], github.posts)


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
        ios = (WORKFLOWS / "ios-release.yml").read_text().split("\n  watch-for-mac:\n")[1]
        self.assertIn("actions: write", ios)
        self.assertIn(ask.replace(" ||", " -f ask_again=true ||"), ios)
        # Beside the archive, not after it: it has to act while the archive waits.
        self.assertNotIn("needs:", ios)
        self.assertIn('--run "$RUN_ID" --ask-again', (WORKFLOWS / "rerun-unacquired.yml").read_text())

    def test_the_messages_it_reads_are_the_ones_the_release_writes(self):
        helper = (ROOT / "client/scripts/lib/artifact.sh").read_text()
        self.assertIn('fail "$job ended without $name ($state)"', helper)
        release = (WORKFLOWS / "release-artifacts.yml").read_text()
        self.assertIn('fail() { echo "::error::$*"; exit 1; }', release)
        for path, name in rerun.GATES:
            self.assertIn(f"    name: {name}\n", (ROOT / path).read_text())


if __name__ == "__main__":
    unittest.main()

"""Android of a stable release goes out once its own checks passed, without the Mac jobs, and never on less."""

import importlib.util
import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("android_ahead", ROOT / "scripts/android-ahead.py")
ahead = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ahead)

RELEASE = (ROOT / ".github/workflows/release-artifacts.yml").read_text(encoding="utf-8")
OTA = (ROOT / ".github/workflows/ota-release.yml").read_text(encoding="utf-8")
REPO = "daoleno/mewla"


def job(workflow, name):
    return re.search(rf"(?ms)^  {re.escape(name)}:\n(.*?)(?=^  [a-z][\w-]*:\n|\Z)", workflow).group(1)


def run(**over):
    return {"id": 7, "path": ahead.WORKFLOW, "event": "workflow_dispatch", "head_branch": "v0.5.12", "head_repository": {"full_name": REPO}, **over}


def jobs(**over):
    named = {name: "success" for name in ahead.JOBS} | {"Mewla for Mac": None} | over
    return [{"name": name, "status": "completed" if result else "queued", "conclusion": result} for name, result in named.items()]


class ReadyTests(unittest.TestCase):
    def test_a_run_whose_mac_jobs_still_wait_is_enough(self):
        self.assertIn("run 7 validated v0.5.12", ahead.walked("v0.5.12", REPO, run(), jobs()))
        ahead.walked("v0.5.12", REPO, run(head_branch="main"), jobs())

    def test_every_job_android_depends_on_must_have_passed(self):
        for name in ahead.JOBS:
            for result in ("failure", "cancelled", "skipped", None):
                with self.subTest(name=name, result=result), self.assertRaisesRegex(ahead.NotYet, re.escape(name)):
                    ahead.walked("v0.5.12", REPO, run(), jobs(**{name: result}))
            with self.subTest(missing=name), self.assertRaisesRegex(ahead.NotYet, "missing"):
                ahead.walked("v0.5.12", REPO, run(), [j for j in jobs() if j["name"] != name])

    def test_another_workflow_branch_or_repository_never_counts(self):
        for other in ({"path": ".github/workflows/ci.yml"}, {"head_branch": "some-branch"}, {"head_branch": "v0.5.11"}, {"event": "pull_request"},
                      {"head_repository": {"full_name": "someone/mewla"}}, {"head_repository": None}):
            with self.subTest(other=other), self.assertRaises(ahead.NotYet):
                ahead.walked("v0.5.12", REPO, run(**other), jobs())

    def test_an_app_that_needs_a_computer_not_out_yet_waits_for_the_whole_release(self):
        source = 'export const MIN_COMPUTER_VERSION = "0.5.12";'
        ahead.floor(source, "v0.5.12")
        ahead.floor(source, "v0.6.0")
        with self.assertRaises(ahead.NeedsNewerComputer):
            ahead.floor(source, "v0.5.11")
        # Not knowing is a fault, never a quiet wait.
        with self.assertRaises(ahead.NotYet) as unknown:
            ahead.floor("", "v0.5.11")
        self.assertNotIsInstance(unknown.exception, ahead.NeedsNewerComputer)
        ahead.floor((ROOT / "client/core/update/version.ts").read_text(encoding="utf-8"), "v99.0.0")


class WorkflowTests(unittest.TestCase):
    def test_the_jobs_checked_are_the_releases_own(self):
        shards = re.findall(r"- \{ name: ([\w-]+), launch:", job(RELEASE, "android-launch"))
        names = [re.search(r"    name: (.+)", job(RELEASE, name)).group(1) for name in ("validate", "android")]
        self.assertEqual(sorted(ahead.JOBS), sorted(names + [f"Android {shard} on the signed APK" for shard in shards]))

    def test_android_waits_for_its_own_checks_and_no_mac(self):
        send = job(RELEASE, "android-ahead")
        self.assertIn("needs: [validate, android, android-launch]\n", send)
        self.assertIn("needs.validate.outputs.publish == 'true' && needs.validate.outputs.mode == 'release' && !contains(needs.validate.outputs.tag, '-beta.')", send)
        for override in ("always()", "failure()", "cancelled()", "secrets.", "contents: write"):
            self.assertNotIn(override, send)
        self.assertIn('-f platforms=android -f "run=$GITHUB_RUN_ID"', send)
        self.assertIn("gh workflow run android-play.yml", send)
        # It decides nothing about the release itself.
        self.assertNotIn("android-ahead", job(RELEASE, "release-ready"))
        self.assertNotIn("android-ahead", job(RELEASE, "publish"))

    def test_only_android_may_go_before_the_release_is_public(self):
        validate = job(OTA, "validate")
        self.assertIn('[[ "$PLATFORMS" == android ]] ||', validate)
        self.assertIn('android-ahead.py run --tag "$TAG" --run "$RUN"', validate)
        self.assertIn('[[ "$state" == "false false" ]]', validate)
        self.assertIn("if: ${{ inputs.platforms != 'android' }}", job(OTA, "ios-gate"))
        package = job(OTA, "ota-package")
        self.assertIn("IOS: ${{ inputs.platforms != 'android' && (", package)
        self.assertIn('./scripts/verify-apk-release.sh "$APK"', package)
        # The run's artifact names the APK by its build (…-v0.5.12-<commit>-<hash>.apk), the feed as the release does.
        self.assertIn('''mv "$BUILT" "$APK"''', package)


if __name__ == "__main__":
    unittest.main()

"""scripts/ios-ota.py and the workflows around it: a release reaches the iPhone feed only after Apple approved it,
or as a declared fix on top of an approved one, and the feed only moves forward."""

from pathlib import Path
import hashlib
import importlib.util
import json
import os
import subprocess
import sys
import tempfile
import textwrap
import unittest

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("ios_ota", ROOT / "scripts/ios-ota.py")
ios_ota = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ios_ota)
ota = ios_ota.ota
build = ios_ota.release_identity.build_code

OTA = (ROOT / ".github/workflows/ota-release.yml").read_text(encoding="utf-8")
REVIEW = (ROOT / ".github/workflows/ios-testflight-review.yml").read_text(encoding="utf-8")
PREPARATION = (ROOT / ".github/workflows/release-next-beta.yml").read_text(encoding="utf-8")

TAGS = {"0.5.8", "0.5.9", "0.5.10", "0.5.11"}
GIT_ENV = {**os.environ, "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_NOSYSTEM": "1",
           "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
           "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com"}


def git(root, *args):
    return subprocess.run(["git", "-C", str(root), *args], check=True, capture_output=True, text=True, env=GIT_ENV).stdout


def step_script(workflow: str, name: str) -> str:
    """The `run: |` block of a step, as the runner would get it."""
    step = workflow[workflow.index(f"- name: {name}\n"):]
    lines = step[step.index("run: |\n") + len("run: |\n"):].splitlines()
    indent = len(lines[0]) - len(lines[0].lstrip())
    block = []
    for line in lines:
        if line.strip() and len(line) - len(line.lstrip()) < indent:
            break
        block.append(line[indent:])
    return "\n".join(block) + "\n"


def job(workflow: str, name: str) -> str:
    lines = workflow[workflow.index(f"\n  {name}:\n") + 1:].splitlines()
    body = [lines[0]]
    for line in lines[1:]:
        if line.startswith("  ") and not line.startswith("   ") and line.strip():
            break
        body.append(line)
    return "\n".join(body)


class GateTests(unittest.TestCase):
    def may(self, release, approved=(), rejected=(), fix_only=()):
        return ios_ota.may_go(release, TAGS, set(approved), set(rejected), set(fix_only))[0]

    def test_an_approved_release_goes_and_one_waiting_for_apple_does_not(self):
        self.assertTrue(self.may("0.5.9", approved={"0.5.9"}))
        self.assertFalse(self.may("0.5.9", approved={"0.5.8"}))

    def test_a_rejected_release_never_goes(self):
        self.assertFalse(self.may("0.5.9", approved={"0.5.8"}, rejected={"0.5.9"}))
        self.assertFalse(self.may("0.5.9", approved={"0.5.8"}, rejected={"0.5.9"}, fix_only={"0.5.9"}))
        # Nor inside a fix on top of it.
        self.assertFalse(self.may("0.5.10", approved={"0.5.8"}, rejected={"0.5.9"}, fix_only={"0.5.10"}))

    def test_a_fix_only_release_goes_at_once_on_top_of_an_approved_one(self):
        self.assertTrue(self.may("0.5.9", approved={"0.5.8"}, fix_only={"0.5.9"}))
        self.assertTrue(self.may("0.5.10", approved={"0.5.8"}, fix_only={"0.5.9", "0.5.10"}))

    def test_a_fix_only_release_does_not_carry_unapproved_features_along(self):
        yes, why = ios_ota.may_go("0.5.10", TAGS, {"0.5.8"}, set(), {"0.5.10"})
        self.assertFalse(yes)
        self.assertIn("also carries 0.5.9", why)
        # Once Apple approved the release with the features, the fix on top of it goes.
        self.assertTrue(self.may("0.5.10", approved={"0.5.8", "0.5.9"}, fix_only={"0.5.10"}))
        self.assertFalse(self.may("0.5.10", fix_only={"0.5.10"}))

    def test_releases_before_the_iphone_took_packages_stay_out(self):
        self.assertFalse(self.may("0.5.8", approved={"0.5.8"}))

    def test_a_release_is_named_by_its_build_not_by_the_store_version(self):
        def version(state, number, train="0.5.0"):
            return {"version": train, "state": state, "build_number": str(number) if number else None}
        approved, rejected = ios_ota.verdicts([
            version("READY_FOR_DISTRIBUTION", build("0.5.9")), version("PENDING_APPLE_RELEASE", build("0.5.10")),
            version("REPLACED_WITH_NEW_VERSION", build("0.5.3")), version("WAITING_FOR_REVIEW", build("0.5.11")),
            version("IN_REVIEW", build("0.5.12")), version("REJECTED", build("0.5.13")),
            version("METADATA_REJECTED", build("0.5.14")), version("PREPARE_FOR_SUBMISSION", None)])
        self.assertEqual(approved, {"0.5.3", "0.5.9", "0.5.10"})
        self.assertEqual(rejected, {"0.5.13", "0.5.14"})


class FeedTests(unittest.TestCase):
    MANIFEST = ["latest.json", "latest.json.sig"]

    def test_a_feed_has_a_build_only_when_it_is_complete_or_a_newer_one_is_there(self):
        package = lambda n: f"com.daoleno.mewla-{n}.nshpkg"
        self.assertFalse(ios_ota.in_feed([], 50999))
        self.assertFalse(ios_ota.in_feed([package(50899), *self.MANIFEST], 50999))
        self.assertFalse(ios_ota.in_feed([package(50999), "latest.json"], 50999))
        self.assertTrue(ios_ota.in_feed([package(50999), *self.MANIFEST], 50999))
        self.assertTrue(ios_ota.in_feed([package(51099), *self.MANIFEST], 50999))

    def test_the_newest_of_each_feed_is_sent_and_an_older_one_never_after_it(self):
        published, approved, fix = TAGS, {"0.5.9"}, {"0.5.10", "0.5.11"}
        wanted = ios_ota.candidates(published, TAGS, approved, set(), fix)
        self.assertEqual(wanted, ["0.5.9", "0.5.11"])
        self.assertEqual(ios_ota.missing(wanted, lambda r: "ota-ios-a", lambda f: []), ["0.5.11"])
        # Native code changed in between: the apps of the approved build have a feed of their own.
        feeds = {"0.5.9": "ota-ios-a", "0.5.11": "ota-ios-b"}
        self.assertEqual(ios_ota.missing(wanted, feeds.get, lambda f: []), ["0.5.9", "0.5.11"])
        # An approval that arrives after a newer package is in the feed sends nothing.
        newer = [f"com.daoleno.mewla-{build('0.5.11')}.nshpkg", *self.MANIFEST]
        self.assertEqual(ios_ota.missing(["0.5.9"], lambda r: "ota-ios-a", lambda f: newer), [])

    def test_a_blocked_tag_is_never_sent(self):
        self.assertEqual(ios_ota.candidates({"0.5.9"}, TAGS, {"0.5.9", "0.5.10"}, set(), set()), ["0.5.9"])


class Store:
    """App Store Connect as scripts/app-store-release.py reads it."""

    def __init__(self, *versions):
        self.versions = versions

    def api_request(self, method, path, body=None):
        assert method == "GET", "this only reads"
        if path == "/apps/1":
            return {"data": {"attributes": {"bundleId": ios_ota.release_identity.PACKAGE}}}
        rows, included = [], []
        for index, (state, release) in enumerate(self.versions):
            rows.append({"id": str(index), "attributes": {"versionString": "0.5.0", "appVersionState": state},
                         "relationships": {"build": {"data": {"id": f"b{index}"}}}})
            included.append({"type": "builds", "id": f"b{index}", "attributes": {"version": str(build(release))}})
        return {"data": rows, "included": included}


class RunTests(unittest.TestCase):
    """gate and pending over a real tagged checkout, with a stand-in App Store and GitHub."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        (self.root / "scripts/lib").mkdir(parents=True)
        # Each tag computes its own feed with its own code; this one reads it from the tree.
        (self.root / "scripts/lib/ota.py").write_text(
            "from pathlib import Path\nprint((Path(__file__).parents[2] / 'native').read_text())\n")
        git(self.root, "init", "-q")
        for release, native, fix in (("0.5.8", "a", False), ("0.5.9", "a", False), ("0.5.10", "a", True)):
            (self.root / "native").write_text(f"ota-ios-{native}")
            (self.root / "version").write_text(release)
            git(self.root, "add", ".")
            git(self.root, "commit", "-qm", release)
            git(self.root, "tag", "-a", f"v{release}", "-m", f"Mewla v{release}",
                *(["-m", ota.FIX_ONLY_LINE] if fix else []))
        self.feeds = {}

    def tearDown(self):
        self.tmp.cleanup()

    def api(self, path):
        if path.endswith("/releases?per_page=100"):
            return [{"tag_name": f"v{r}", "draft": False, "prerelease": False} for r in ("0.5.8", "0.5.9", "0.5.10")]
        feed = path.rsplit("/", 1)[1]
        if feed not in self.feeds:
            raise subprocess.CalledProcessError(1, "gh", stderr="gh: Not Found (HTTP 404)")
        return {"assets": [{"name": name} for name in self.feeds[feed]]}

    def output(self, store, *command):
        args = ios_ota.parse([*command, "--app-id", "1", "--key-id", "k", "--key-path", "p", "--root", str(self.root)])
        return ios_ota.run(args, store, self.api)[0]

    def test_waiting_approved_and_rejected(self):
        waiting = Store(("READY_FOR_DISTRIBUTION", "0.5.8"), ("WAITING_FOR_REVIEW", "0.5.9"))
        self.assertEqual(self.output(waiting, "gate", "--tag", "v0.5.9"), "publish=false")
        # The fix on top of the waiting release waits with it.
        self.assertEqual(self.output(waiting, "gate", "--tag", "v0.5.10"), "publish=false")
        self.assertEqual(self.output(waiting, "pending"), "tags=none")
        rejected = Store(("READY_FOR_DISTRIBUTION", "0.5.8"), ("REJECTED", "0.5.9"))
        self.assertEqual(self.output(rejected, "gate", "--tag", "v0.5.9"), "publish=false")
        self.assertEqual(self.output(rejected, "pending"), "tags=none")
        approved = Store(("REPLACED_WITH_NEW_VERSION", "0.5.8"), ("READY_FOR_DISTRIBUTION", "0.5.9"))
        self.assertEqual(self.output(approved, "gate", "--tag", "v0.5.9"), "publish=true")
        # The approval releases the fix too: it is the newest, so it is what gets sent.
        self.assertEqual(self.output(approved, "pending"), "tags=v0.5.10")
        self.feeds["ota-ios-a"] = [f"com.daoleno.mewla-{build('0.5.10')}.nshpkg", "latest.json", "latest.json.sig"]
        self.assertEqual(self.output(approved, "pending"), "tags=none")

    def test_only_an_annotated_tag_declares_fix_only(self):
        self.assertTrue(ota.declared_fix_only("v0.5.10", self.root))
        self.assertFalse(ota.declared_fix_only("v0.5.9", self.root))
        git(self.root, "commit", "-qm", ota.FIX_ONLY_LINE, "--allow-empty")
        git(self.root, "tag", "v0.5.11")
        self.assertFalse(ota.declared_fix_only("v0.5.11", self.root))
        self.assertFalse(ota.declared_fix_only("v9.9.9", self.root))


class DispatchTests(unittest.TestCase):
    """release-next-beta.yml's own tagging step, run as written."""

    def tag(self, declared: str) -> Path:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        repo, temp = Path(tmp.name) / "repo", Path(tmp.name) / "temp"
        repo.mkdir()
        temp.mkdir()
        git(repo, "init", "-q")
        (repo / "version").write_text("1")
        git(repo, "add", ".")
        git(repo, "commit", "-qm", "start")
        (repo / "version").write_text("2")
        (temp / "mewla-release-paths").write_text("version\n")
        subprocess.run(["bash", "-c", step_script(PREPARATION, "Commit and annotate exact prepared release")],
                       cwd=repo, check=True, capture_output=True,
                       env={**GIT_ENV, "NEXT_TAG": "v0.5.9", "IPHONE_FIX_ONLY": declared, "RUNNER_TEMP": str(temp),
                            "GITHUB_STEP_SUMMARY": str(temp / "summary")})
        return repo

    def test_fix_only_is_off_by_default_and_written_into_the_tag_when_declared(self):
        declaration = PREPARATION[PREPARATION.index("      iphone_fix_only:"):PREPARATION.index("\nconcurrency:")]
        self.assertIn("default: false", declaration)
        self.assertIn("type: boolean", declaration)
        for value in ("false", ""):
            self.assertFalse(ota.declared_fix_only("v0.5.9", self.tag(value)))
        self.assertTrue(ota.declared_fix_only("v0.5.9", self.tag("true")))


GH = r'''#!/usr/bin/env python3
import os, pathlib, shutil, sys
feeds = pathlib.Path(os.environ["STAND_IN"])
_, verb, feed, *rest = sys.argv[1:]
here = feeds / feed
if verb == "view":
    if not here.is_dir():
        sys.exit(1)
    if "--json" in rest:
        print("\n".join(sorted(p.name for p in here.iterdir())))
elif verb == "create":
    here.mkdir()
elif verb == "upload":
    for name in rest:
        if name != "--clobber":
            shutil.copy(name, here / pathlib.Path(name).name)
elif verb == "delete-asset":
    (here / rest[0]).unlink()
'''
CURL = r'''#!/usr/bin/env python3
import os, pathlib, shutil, sys
url, out = sys.argv[2], sys.argv[4]
shutil.copy(pathlib.Path(os.environ["STAND_IN"]).joinpath(*url.split("/")[-2:]), out)
'''


class FeedDryRun(unittest.TestCase):
    """ota-release.yml's publish step, run as written, against a feed that is a directory."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        for name, text in (("gh", GH), ("curl", CURL)):
            path = self.root / "bin" / name
            path.parent.mkdir(exist_ok=True)
            path.write_text(text)
            path.chmod(0o755)
        (self.root / "feeds").mkdir()

    def tearDown(self):
        self.tmp.cleanup()

    def publish(self, release: str, platform: str = "ios", dry_run: bool = False, apk: str = "") -> str:
        work = Path(tempfile.mkdtemp(dir=self.root))
        out = work / "ota" / platform
        out.mkdir(parents=True)
        package = f"com.daoleno.mewla-{build(release)}.nshpkg"
        (out / package).write_text(release)
        url = f"https://github.com/o/r/releases/download/ota-{platform}-0123456789ab/{package}"
        (out / "latest.json").write_text(json.dumps({"version": release, "package": {"url": url, "sha256": hashlib.sha256(release.encode()).hexdigest()}}))
        (out / "latest.json.sig").write_text(f"signature of {release}")
        if apk:
            (out / f"mewla-android-arm64-v{release}.apk").write_text(apk)
        done = subprocess.run(
            ["bash", "-c", step_script(OTA, "Upload to the feed and check it is live")], cwd=work, check=True,
            capture_output=True, text=True,
            env={**os.environ, "PATH": f"{self.root / 'bin'}{os.pathsep}{os.environ['PATH']}",
                 "STAND_IN": str(self.root / "feeds"), "GH_REPO": "o/r", "PLATFORM": platform,
                 "SHA": "0" * 40, "TAG": f"v{release}", "DRY_RUN": "true" if dry_run else "false",
                 "GITHUB_STEP_SUMMARY": str(work / "summary")})
        return done.stdout

    def live(self, platform: str = "ios") -> str:
        return json.loads((self.root / "feeds" / f"ota-{platform}-0123456789ab" / "latest.json").read_text())["version"]

    def test_a_dry_run_names_the_feed_and_writes_nothing(self):
        for platform in ("android", "ios"):
            self.assertIn(f"would go to ota-{platform}-0123456789ab", self.publish("0.5.9", platform, dry_run=True))
        self.assertEqual(list((self.root / "feeds").iterdir()), [])

    def test_the_iphone_feed_only_moves_forward(self):
        self.publish("0.5.9")
        self.publish("0.5.11")
        self.assertIn("left as it is", self.publish("0.5.10"))
        self.assertEqual(self.live(), "0.5.11")
        self.publish("0.5.11")  # a rerun is harmless
        self.assertEqual(self.live(), "0.5.11")
        self.publish("0.5.12")
        self.assertEqual(sorted(p.name for p in (self.root / "feeds/ota-ios-0123456789ab").glob("*.nshpkg")),
                         [f"com.daoleno.mewla-{build(r)}.nshpkg" for r in ("0.5.11", "0.5.12")])

    def test_an_upload_that_stopped_before_the_manifest_still_holds_back_older_ones(self):
        self.publish("0.5.9")
        feed = self.root / "feeds/ota-ios-0123456789ab"
        (feed / f"com.daoleno.mewla-{build('0.5.11')}.nshpkg").write_text("0.5.11")
        self.assertIn("left as it is", self.publish("0.5.10"))
        self.publish("0.5.11")
        self.assertEqual(self.live(), "0.5.11")

    def test_the_android_feed_only_moves_forward_too(self):
        # A release that waited for its Mac files can be published after the next one went out ahead.
        self.publish("0.5.11", "android")
        self.assertIn("left as it is", self.publish("0.5.10", "android"))
        self.assertEqual(self.live("android"), "0.5.11")

    def test_what_android_got_ahead_of_the_release_is_not_replaced_and_a_broken_feed_is(self):
        feed = self.root / "feeds/ota-android-0123456789ab"
        self.publish("0.5.10", "android", apk="signed 0.5.10")
        said = self.publish("0.5.11", "android", apk="signed 0.5.11")
        self.assertIn("releases/download/ota-android-0123456789ab/mewla-android-arm64-v0.5.11.apk", said)
        self.assertEqual([p.name for p in feed.glob("*.apk")], ["mewla-android-arm64-v0.5.11.apk"])
        before = {p.name: p.stat().st_mtime_ns for p in feed.iterdir()}
        self.assertIn("is on the Android feed already", self.publish("0.5.11", "android"))
        self.assertEqual({p.name: p.stat().st_mtime_ns for p in feed.iterdir()}, before)
        package = f"com.daoleno.mewla-{build('0.5.11')}.nshpkg"
        for broken in (lambda: (feed / package).write_text("half"), lambda: (feed / "latest.json").unlink(), lambda: (feed / "latest.json.sig").write_text("")):
            broken()
            self.publish("0.5.11", "android")
            self.assertEqual((feed / package).read_text(), "0.5.11")
            self.assertEqual(self.live("android"), "0.5.11")
            self.assertEqual((feed / "latest.json.sig").read_text(), "signature of 0.5.11")


def run_step(workflow: str, name: str, **env: str) -> subprocess.CompletedProcess:
    return subprocess.run(["bash", "-c", step_script(workflow, name)], capture_output=True, text=True,
                          env={**os.environ, **env})


class OutputTests(unittest.TestCase):
    """GitHub drops a job output that holds part of a secret; the release certificate is JSON."""

    def test_the_package_job_hands_on_feed_names_only(self):
        package = job(OTA, "ota-package")
        outputs = package[package.index("    outputs:\n"):package.index("    steps:\n")]
        self.assertEqual(outputs.split(), ["outputs:", "platforms:", "${{", "steps.build.outputs.platforms", "}}"])
        self.assertEqual([line.strip() for line in package.splitlines() if "GITHUB_OUTPUT" in line],
                         ['echo "platforms=${PLATFORMS[*]}" >> "$GITHUB_OUTPUT"'])

    def test_the_workflow_writes_each_matrix_itself(self):
        publish = job(OTA, "ota-publish")
        for names, matrix in (("android ios", '["android","ios"]'), ("android", '["android"]'), ("ios", '["ios"]')):
            self.assertIn(f"needs.ota-package.outputs.platforms == '{names}' && '{matrix}'", publish)
        self.assertIn("|| '[\"none\"]') }}", publish)

    def test_an_output_that_did_not_arrive_fails_with_a_sentence(self):
        for workflow, step, env in (
            (OTA, "The package job named its feeds", {"PLATFORM": "none"}),
            (OTA, "The gate's answer arrived", {"PUBLISH": ""}),
            (OTA, "The release was named", {"TAG": "", "VERSION": ""}),
            (REVIEW, "Dispatch the OTA workflow for the iPhone feed", {"TAGS": ""}),
        ):
            done = run_step(workflow, step, **env)
            self.assertEqual(done.returncode, 1, step)
            self.assertRegex(done.stdout, r"^::error::.+ did not arrive .+\.\n$", step)
        for step, env in (("The package job named its feeds", {"PLATFORM": "android"}),
                          ("The gate's answer arrived", {"PUBLISH": "false"}),
                          ("The release was named", {"TAG": "v0.5.9", "VERSION": "0.5.9"})):
            self.assertEqual(run_step(OTA, step, **env).returncode, 0, step)


class WorkflowTests(unittest.TestCase):
    def test_the_gate_holds_the_store_key_and_nothing_else(self):
        gate = job(OTA, "ios-gate")
        self.assertIn("environment: apple-release", gate)
        self.assertIn("scripts/ios-ota.py gate", gate)
        self.assertNotIn("MEWLA_OTA_", gate)
        self.assertNotIn(": write", gate)
        self.assertIn("refs/tags/v*:refs/tags/v*", gate)

    def test_a_failed_or_refusing_gate_never_holds_android_back(self):
        package = job(OTA, "ota-package")
        self.assertIn("needs: [validate, ios-gate]", package)
        self.assertIn("!cancelled() && needs.validate.result == 'success' && "
                      "(inputs.platforms != 'ios' || needs.ios-gate.outputs.publish == 'true' || inputs.dry_run)", package)
        self.assertIn('if [[ "$IOS" == true ]]; then PLATFORMS+=(ios); fi', package)
        self.assertIn("IOS: ${{ inputs.platforms != 'android' && (needs.ios-gate.outputs.publish == 'true' || inputs.dry_run) }}", package)
        self.assertIn("!cancelled() && needs.ota-package.result == 'success'", job(OTA, "ota-publish"))
        self.assertIn("queue: max", OTA)

    def test_an_approval_sends_the_iphone_feed_and_only_it(self):
        check, send = job(REVIEW, "iphone-update"), job(REVIEW, "iphone-update-send")
        self.assertIn("scripts/ios-ota.py pending", check)
        self.assertIn("environment: apple-release", check)
        self.assertNotIn(": write", check)
        self.assertIn("actions: write", send)
        self.assertNotIn("secrets.", send)
        self.assertIn("inputs.dry_run != true", send)
        self.assertIn('gh workflow run ota-release.yml --ref main -f "ref=$tag" -f platforms=ios', send)


if __name__ == "__main__":
    unittest.main()

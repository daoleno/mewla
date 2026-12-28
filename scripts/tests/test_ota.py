"""scripts/lib/ota.py: the native key gates which apps a package reaches; the release workflow keeps OTA keys apart."""

from pathlib import Path
import importlib.util
import json
import re
import subprocess
import tempfile
import unittest
from unittest import mock

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("ota", ROOT / "scripts/lib/ota.py")
ota = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ota)
RELEASE = (ROOT / ".github/workflows/release-artifacts.yml").read_text(encoding="utf-8")
OTA = (ROOT / ".github/workflows/ota-release.yml").read_text(encoding="utf-8")


def git(root, *args):
    subprocess.run(["git", "-C", str(root), *args], check=True, capture_output=True)


class Fixture:
    """A small repository with one file of each kind the key reads."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        files = {
            "client/ui/nsh.json": json.dumps({"id": "com.daoleno.mewla", "name": "Mewla", "version": "0.4.90", "build": 1}),
            "client/ui/App.tsx": "export default 1\n",
            "client/ota/keys.json": json.dumps({"roots": ["r"], "publicKey": "p"}),
            "client/android/app/Main.kt": "fun main() {}\n",
            "client/android/app/src/test/java/MainTest.kt": "fun test() {}\n",
            "client/ios/Sources/Main.swift": "let a = 1\n",
            "client/ios/Tests/MainTests.swift": "let t = 1\n",
            "client/ios/UITests/stub.c": "int t;\n",
            "client/ios/project.yml": 'settings:\n  base:\n    MARKETING_VERSION: "0.4.90"\n    CURRENT_PROJECT_VERSION: "49099"\n    MEWLA_APP_VERSION: "0.4.90"\n    MEWLA_TESTFLIGHT_VERSION: "0.4.9"\n    OTHER: "x"\n',
            "client/native/terminal/a.cpp": "int a;\n",
            "native/terminal-vt/native.lock.json": "{}\n",
            "client/scripts/fetch-nsh.sh": 'version="v0.11.0"\n',
        }
        for path, text in files.items():
            (self.root / path).parent.mkdir(parents=True, exist_ok=True)
            (self.root / path).write_text(text)
        git(self.root, "init", "-q")
        # A test of many commits set off git's own cleanup in the background, still writing while tearDown removes the folder.
        git(self.root, "config", "maintenance.auto", "false")
        git(self.root, "add", ".")

    def tearDown(self):
        self.tmp.cleanup()

    def edit(self, path, old, new):
        p = self.root / path
        p.write_text(p.read_text().replace(old, new))



class NativeKeyTests(Fixture, unittest.TestCase):
    def test_a_release_version_bump_keeps_the_key(self):
        android, ios = ota.native_key("android", self.root), ota.native_key("ios", self.root)
        self.edit("client/ui/nsh.json", "0.4.90", "0.4.91")
        self.edit("client/ios/project.yml", "0.4.90", "0.4.91")
        self.edit("client/ios/project.yml", "49099", "49199")
        # A minor bump opens a TestFlight train.
        self.edit("client/ios/project.yml", 'MEWLA_TESTFLIGHT_VERSION: "0.4.9"', 'MEWLA_TESTFLIGHT_VERSION: "0.5.0"')
        self.assertEqual(ota.native_key("android", self.root), android)
        self.assertEqual(ota.native_key("ios", self.root), ios)

    def test_ui_code_is_not_native(self):
        key = ota.native_key("android", self.root)
        self.edit("client/ui/App.tsx", "1", "2")
        self.assertEqual(ota.native_key("android", self.root), key)

    def test_native_changes_move_the_key(self):
        for path, old, new in (
            ("client/android/app/Main.kt", "main", "main2"),
            ("client/native/terminal/a.cpp", "a;", "b;"),
            ("native/terminal-vt/native.lock.json", "{}", '{"x":1}'),
            ("client/scripts/fetch-nsh.sh", "0.11.0", "0.12.0"),
            ("client/ota/keys.json", '"r"', '"r2"'),
            ("client/ui/nsh.json", '"name": "Mewla"', '"name": "Mewla", "schemes": ["m"]'),
        ):
            with self.subTest(path=path):
                key = ota.native_key("android", self.root)
                self.edit(path, old, new)
                self.assertNotEqual(ota.native_key("android", self.root), key)

    def test_a_hosts_tests_are_no_part_of_its_app(self):
        before = {platform: ota.native_key(platform, self.root) for platform in ota.PLATFORMS}
        self.edit("client/android/app/src/test/java/MainTest.kt", "test", "test2")
        self.edit("client/ios/Tests/MainTests.swift", "1", "2")
        (self.root / "client/ios/UITests/stub.c").unlink()
        (self.root / "client/ios/UITests/NewTests.swift").write_text("let n = 1\n")
        git(self.root, "add", ".")
        self.assertEqual({platform: ota.native_key(platform, self.root) for platform in ota.PLATFORMS}, before)
        # Only the hosts' own test folders: the same names elsewhere count.
        for path in ("client/native/src/test/a.cpp", "client/ios/Sources/Tests/a.swift", "client/android/app/src/testing/a.kt"):
            with self.subTest(path=path):
                keys = [ota.native_key(platform, self.root) for platform in ota.PLATFORMS]
                (self.root / path).parent.mkdir(parents=True)
                (self.root / path).write_text("a\n")
                git(self.root, "add", ".")
                self.assertNotEqual([ota.native_key(platform, self.root) for platform in ota.PLATFORMS], keys)

    def test_the_released_apps_native_code_keeps_its_feeds_name_until_it_changes(self):
        key = ota.native_key("ios", self.root)
        with mock.patch.object(ota, "RELEASED", {("ios", key): "0123456789ab"}):
            self.assertEqual(ota.native_key("ios", self.root), "0123456789ab")
            self.assertTrue(ota.config("ios", "0.4.91", self.root)["url"].endswith("/ota-ios-0123456789ab/latest.json"))
            self.edit("client/ios/Tests/MainTests.swift", "1", "2")
            self.assertEqual(ota.native_key("ios", self.root), "0123456789ab")
            self.edit("client/ios/Sources/Main.swift", "1", "2")
            self.assertNotIn(ota.native_key("ios", self.root), ("0123456789ab", key))

    def test_each_platform_has_its_own_host(self):
        android = ota.native_key("android", self.root)
        self.edit("client/ios/project.yml", 'OTHER: "x"', 'OTHER: "y"')
        self.assertEqual(ota.native_key("android", self.root), android)

    def test_the_apps_config_names_its_own_feed_and_pins_the_keys(self):
        config = ota.config("android", "0.4.91", self.root)
        key = ota.native_key("android", self.root)
        self.assertEqual(config["id"], "com.daoleno.mewla")
        self.assertEqual(config["build"], 40000 + 9100 + 99)
        self.assertEqual(config["url"], f"https://github.com/daoleno/mewla/releases/download/ota-android-{key}/latest.json")
        self.assertEqual(config["publicKey"], "p")
        # Android's app may read the early feed too, by the same keys; an iPhone only the released one.
        self.assertEqual(config["packages"], {"roots": ["r"], "source": "runtime"})
        self.assertEqual(ota.config("ios", "0.4.91", self.root)["packages"], {"roots": ["r"]})

    def test_a_built_app_is_checked_against_its_own_feed_and_keys(self):
        for platform in ota.PLATFORMS:
            built = ota.config(platform, "0.4.91", self.root)
            ota.check(platform, built, self.root)
            other = "ios" if platform == "android" else "android"
            for wrong in (
                ota.config(other, "0.4.91", self.root),
                {**built, "url": "http://127.0.0.1:8797/latest.json"},
                {**built, "publicKey": "proof"},
                {**built, "packages": {"roots": ["r", "proof"]}},
                {},
            ):
                with self.subTest(platform=platform, wrong=wrong), self.assertRaises(ValueError):
                    ota.check(platform, wrong, self.root)


class EarlyTests(Fixture, unittest.TestCase):
    """X.Y.Z-early.N of a commit on main: a build between the last release's and the next one's."""

    def commit(self, subject, *args):
        git(self.root, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-am", subject, *args)

    def setUp(self):
        super().setUp()
        git(self.root, "checkout", "-q", "-b", "main")
        self.commit("Prepare v0.4.90")
        git(self.root, "tag", "v0.4.90")

    def test_each_change_since_the_release_is_one_build_on(self):
        self.assertEqual(list(ota.early(self.root)), ["skip"])
        self.edit("client/ui/App.tsx", "1", "2")
        self.commit("one")
        first = ota.early(self.root)
        self.assertEqual(first, {"version": "0.4.91-early.1", "build": 49101, "feed": ota.feed_tag("android", self.root) + "-early"})
        # A branch of several commits, merged, is one change.
        git(self.root, "checkout", "-q", "-b", "work")
        self.commit("a")
        self.commit("b")
        git(self.root, "checkout", "-q", "main")
        git(self.root, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "merge", "-q", "--no-ff", "-m", "merge", "work")
        self.assertEqual(ota.early(self.root)["version"], "0.4.91-early.2")
        self.assertLess(ota.build_code("0.4.90"), first["build"])
        self.assertLess(ota.early(self.root)["build"], ota.build_code("0.4.91"))

    def test_a_release_starts_the_count_again_and_a_beta_does_not(self):
        self.commit("one")
        git(self.root, "tag", "v0.4.91-beta.1")
        self.commit("two")
        self.assertEqual(ota.early(self.root)["version"], "0.4.91-early.2")
        self.edit("client/ui/nsh.json", "0.4.90", "0.4.91")
        self.commit("Prepare v0.4.91")
        git(self.root, "tag", "v0.4.91")
        self.commit("three")
        self.assertEqual(ota.early(self.root)["version"], "0.4.92-early.1")

    def test_native_code_changed_since_the_release_has_none(self):
        self.edit("client/android/app/Main.kt", "main", "main2")
        self.commit("native")
        self.assertIn("native code changed since v0.4.90", ota.early(self.root)["skip"])

    def test_more_changes_than_build_numbers_have_none(self):
        for n in range(ota.release_identity.MAX_BETA):
            self.commit(str(n))
        self.assertEqual(ota.early(self.root)["build"], 49198)
        self.commit("one more")
        self.assertIn("99 changes since v0.4.90", ota.early(self.root)["skip"])

    def test_the_key_of_a_commit_is_that_of_its_checkout(self):
        self.assertEqual(ota.native_key("android", self.root, "HEAD"), ota.native_key("android", self.root))
        self.assertEqual(ota.native_key("ios", self.root, "HEAD"), ota.native_key("ios", self.root))


class EarlyWorkflowTests(unittest.TestCase):
    CI = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
    EARLY = (ROOT / ".github/workflows/ota-early.yml").read_text(encoding="utf-8")

    @staticmethod
    def job(workflow, name):
        return re.search(rf"(?ms)^  {re.escape(name)}:\n(.*?)(?=^  [a-z][\w-]*:\n|\Z)", workflow).group(1)

    def runs(self, workflow, name):
        return re.findall(r"(?m)^ +(?:- )?run: (.+)$", self.job(workflow, name))

    def test_what_must_pass_is_what_ci_asks_of_client_ui(self):
        for ci, early in (("client", "checks"), ("client-ui", "checks-ui")):
            self.assertTrue(self.runs(self.CI, ci))
            # On more machines, and without the tests of Mewla for Mac's own screens.
            self.assertEqual([run.replace("--phone ", "").replace("}}/6", "}}/4") for run in self.runs(self.EARLY, early)], self.runs(self.CI, ci))
        shards = [int(n) for n in re.search(r"shard: \[([\d, ]+)\]", self.EARLY).group(1).split(",")]
        self.assertEqual(shards, list(range(1, 7)))

    def test_nothing_is_published_before_every_check(self):
        self.assertIn("needs: [plan, checks, checks-ui, early-package]", self.job(self.EARLY, "early-publish"))
        self.assertIn("github.ref == 'refs/heads/main'", self.job(self.EARLY, "early-publish"))

    def test_the_keys_and_the_write_token_are_apart(self):
        self.assertNotIn("secrets.", self.job(self.EARLY, "early-publish"))
        package = self.job(self.EARLY, "early-package")
        self.assertIn("contents: read", package)
        self.assertNotIn("contents: write", package)
        self.assertEqual(self.EARLY.count("contents: write"), 1)

    def test_only_mains_code_gets_the_real_keys(self):
        secrets = re.findall(r"\$\{\{([^}]*secrets\.[^}]*)\}\}", self.EARLY)
        self.assertEqual(len(secrets), 3)
        for expression in secrets:
            self.assertRegex(expression, r"^ github\.ref == 'refs/heads/main' && secrets\.\w+ \|\| '' $")


class RepositoryTests(unittest.TestCase):
    def test_a_new_feed_is_tagged_on_main(self):
        # A workflow's token may not tag a commit whose workflow files differ from main's: a merge during a release does that.
        for name in ("ota-release.yml", "ota-early.yml"):
            text = (ROOT / ".github/workflows" / name).read_text(encoding="utf-8")
            create = text[text.index('gh release create "$FEED"'):][:160]
            self.assertIn("--target main ", create, name)

    def test_the_pinned_keys_are_public_halves(self):
        keys = json.loads((ROOT / "client/ota/keys.json").read_text())
        for key in keys["roots"] + [keys["publicKey"]]:
            self.assertRegex(key, r"^[A-Za-z0-9+/]{43}=$")

    def test_the_signing_job_has_no_write_token_and_the_publishing_job_no_secret(self):
        package = OTA[OTA.index("\n  ota-package:\n"):OTA.index("\n  ota-publish:\n")]
        publish = OTA[OTA.index("\n  ota-publish:\n"):]
        self.assertIn("secrets.MEWLA_OTA_RELEASE_KEY", package)
        self.assertNotIn("contents: write", package)
        self.assertIn("contents: write", publish)
        self.assertNotIn("secrets.", publish)
        self.assertNotIn("MEWLA_OTA_ROOT_KEY }}", OTA)
        self.assertIn("--prerelease --latest=false", publish)
        # Only a published stable release on main.
        self.assertIn("./scripts/verify-release-identity.sh --tag", OTA)
        self.assertIn('[[ "$state" == "false false" ]]', OTA)

    def test_both_phones_get_a_feed_and_each_release_app_is_checked_against_its_own(self):
        self.assertIn("PLATFORMS+=(android)", OTA)
        self.assertIn("PLATFORMS+=(ios)", OTA)
        self.assertIn('for platform in "${PLATFORMS[@]}"; do', OTA)
        self.assertIn("platform: ${{ fromJSON(needs.ota-package.outputs.platforms == 'android ios'", OTA)
        self.assertIn("fail-fast: false", OTA)
        # The APK out of the release; the IPA where it is built (verify-ios-artifact.sh, run by ios-release.yml).
        self.assertIn('assets/nsh/assets/nsh-updater.json', OTA)
        self.assertIn("ota.py check android", OTA)
        self.assertIn('ota.py" check ios "${APPS[0]}/nsh/assets/nsh-updater.json"', (ROOT / "scripts/verify-ios-artifact.sh").read_text())

    def test_every_published_stable_release_dispatches_it_and_waits_for_nothing(self):
        job = RELEASE[RELEASE.index("\n  ota:\n"):RELEASE.index("\n  # The Play testing track")]
        self.assertIn("needs: [validate, publish]", job)
        self.assertIn("!contains(needs.validate.outputs.tag, '-beta.')", job)
        self.assertIn('gh workflow run ota-release.yml --ref "$TAG" -f "ref=$TAG"', job)
        self.assertNotIn("secrets.", job)
        gate = RELEASE[RELEASE.index("  release-ready:\n"):RELEASE.index("\n  publish:\n")]
        self.assertNotIn("ota", gate)

    def test_only_release_builds_carry_the_ota_config(self):
        gradle = (ROOT / "client/android/app/build.gradle.kts").read_text()
        self.assertIn('if (variant.buildType == "release")', gradle)
        self.assertIn("mewla.otaConfig is for proof builds: not with the release keystore", gradle)
        self.assertRegex((ROOT / "client/ios/project.yml").read_text(), r'if \[ "\$CONFIGURATION" = Release \]; then python3 [^\n]*ota\.py" config ios')
        # A proof's feed and keys only in the Simulator.
        self.assertIn('[ "$PLATFORM_NAME" = iphonesimulator ] || { echo "error: MEWLA_OTA_CONFIG is for proof builds', (ROOT / "client/ios/project.yml").read_text())


if __name__ == "__main__":
    unittest.main()

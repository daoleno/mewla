"""scripts/lib/ota.py: the native key gates which apps a package reaches; the release workflow keeps OTA keys apart."""

from pathlib import Path
import importlib.util
import json
import re
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("ota", ROOT / "scripts/lib/ota.py")
ota = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ota)
RELEASE = (ROOT / ".github/workflows/release-artifacts.yml").read_text(encoding="utf-8")
OTA = (ROOT / ".github/workflows/ota-release.yml").read_text(encoding="utf-8")


def git(root, *args):
    subprocess.run(["git", "-C", str(root), *args], check=True, capture_output=True)


class NativeKeyTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        files = {
            "client/ui/nsh.json": json.dumps({"id": "com.daoleno.mewla", "name": "Mewla", "version": "0.4.90", "build": 1}),
            "client/ui/App.tsx": "export default 1\n",
            "client/ota/keys.json": json.dumps({"roots": ["r"], "publicKey": "p"}),
            "client/android/app/Main.kt": "fun main() {}\n",
            "client/ios/project.yml": 'settings:\n  base:\n    MARKETING_VERSION: "0.4.90"\n    CURRENT_PROJECT_VERSION: "49099"\n    MEWLA_APP_VERSION: "0.4.90"\n    MEWLA_TESTFLIGHT_VERSION: "0.4.9"\n    OTHER: "x"\n',
            "client/native/terminal/a.cpp": "int a;\n",
            "native/terminal-vt/native.lock.json": "{}\n",
            "client/scripts/fetch-nsh.sh": 'version="v0.11.0"\n',
        }
        for path, text in files.items():
            (self.root / path).parent.mkdir(parents=True, exist_ok=True)
            (self.root / path).write_text(text)
        git(self.root, "init", "-q")
        git(self.root, "add", ".")

    def tearDown(self):
        self.tmp.cleanup()

    def edit(self, path, old, new):
        p = self.root / path
        p.write_text(p.read_text().replace(old, new))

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
        self.assertEqual(config["packages"], {"roots": ["r"]})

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


class RepositoryTests(unittest.TestCase):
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

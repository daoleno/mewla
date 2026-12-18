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
            "client/ios/project.yml": 'settings:\n  base:\n    MARKETING_VERSION: "0.4.90"\n    CURRENT_PROJECT_VERSION: "49099"\n    MEWLA_APP_VERSION: "0.4.90"\n    OTHER: "x"\n',
            "client/native/terminal/a.cpp": "int a;\n",
            "native/terminal-vt/native.lock.json": "{}\n",
            "client/scripts/fetch-nsh.sh": 'version="v0.10.1"\n',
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
            ("client/scripts/fetch-nsh.sh", "0.10.1", "0.11.0"),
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
        # The feed it publishes is the one the release's APK reads.
        self.assertIn('assets/nsh/assets/nsh-updater.json', OTA)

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



spec_pkg = importlib.util.spec_from_file_location("ota_package", ROOT / "scripts/lib/ota_package.py")
ota_package = importlib.util.module_from_spec(spec_pkg)
spec_pkg.loader.exec_module(ota_package)


def package(header):
    import struct
    encoded = json.dumps(header).encode()
    return b"NSHP" + struct.pack("<HHI", 1, 0, len(encoded)) + encoded + b"files" + bytes(64)


class StripPartsTests(unittest.TestCase):
    # A throwaway Ed25519 seed (all sevens), never a real key.
    SECRET = __import__("base64").b64encode(bytes([7]) * 32).decode()

    @unittest.skipUnless(
        subprocess.run(["openssl", "version"], capture_output=True, text=True).stdout.startswith("OpenSSL 3"),
        "signing needs OpenSSL 3 (the release runs on ubuntu-latest; macOS ships LibreSSL)",
    )
    def test_drops_only_the_unreported_parts_and_signs_again(self):
        out = ota_package.strip_parts(package({"app": {"build": 2}, "parts": ["diff", "zlib"]}), self.SECRET, ota_package.CHECKED_NSH)
        prefix, header, files = ota_package.split(out)
        self.assertEqual(header, {"app": {"build": 2}})
        self.assertEqual(files, b"files")
        self.assertNotEqual(out[-64:], bytes(64))

    def test_refuses_other_parts_nshm_or_another_nsh(self):
        for header, nsh in (
            ({"parts": ["diff", "plot"]}, ota_package.CHECKED_NSH),
            ({"requires": {"acme": {"version": "1.0.0"}}}, ota_package.CHECKED_NSH),
            ({"parts": ["zlib"]}, "v0.11.0"),
        ):
            with self.subTest(header=header, nsh=nsh), self.assertRaises(ota_package.PackageError):
                ota_package.strip_parts(package(header), self.SECRET, nsh)

    def test_the_pin_is_the_checked_nsh(self):
        # A new NSH pin fails here first. Check both workarounds against it, then move CHECKED_NSH:
        # - its Android download profile (does it still leave out diff and zlib? else drop the strip-parts step);
        # - client/android/app/src/main/java/com/longbridge/nsh/MewlaLaunch.java's call of NshView's package-private
        #   loadAssetBundle(String, boolean) (still the packaged-app launcher? a public API now? then use that).
        self.assertEqual(ota_package.pinned_nsh(), ota_package.CHECKED_NSH,
                         "new NSH pin: re-check ota_package.py's strip-parts and MewlaLaunch.java (docs/ci-release.md#ota-updates)")

    def test_the_release_strips_before_the_manifest(self):
        ota = (ROOT / ".github/workflows/ota-release.yml").read_text(encoding="utf-8")
        self.assertLess(ota.index("ota_package.py strip-parts"), ota.index("nsh\" verify"))
        self.assertLess(ota.index("ota_package.py strip-parts"), ota.index("update-manifest"))


if __name__ == "__main__":
    unittest.main()

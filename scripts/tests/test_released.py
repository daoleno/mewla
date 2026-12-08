"""scripts/released.py: what a public release carries, and that the release track uploads exactly that."""

import importlib.util
import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("released", ROOT / "scripts/released.py")
released = importlib.util.module_from_spec(spec)
spec.loader.exec_module(released)

RELEASE = (ROOT / ".github/workflows/release-artifacts.yml").read_text(encoding="utf-8")
MAC_FILES = [
    "Mewla-0.4.22-macos-aarch64.zip",
    "Mewla-0.4.22-macos-arm64.dmg",
    "Mewla-macos-arm64.dmg",
    "latest.json",
    "latest.json.sig",
]


class ReleasedAssetsTests(unittest.TestCase):
    def test_a_stable_release_carries_the_mac_files_and_a_beta_does_not(self):
        stable = released.assets("0.4.22", stable=True)
        beta = released.assets("0.4.22", stable=False)
        for name in MAC_FILES:
            self.assertIn(name, stable)
            self.assertNotIn(name, beta)
        self.assertEqual(sorted(set(stable) - set(beta)), sorted(MAC_FILES))
        self.assertEqual(len(beta), 8)
        self.assertEqual(len(stable), 13)

    def test_a_stable_release_from_the_alias_on_carries_the_apk_without_a_version(self):
        alias = "mewla-android-arm64.apk"
        self.assertNotIn(alias, released.assets("0.4.58", stable=True))
        self.assertIn(alias, released.assets("0.4.59", stable=True))
        self.assertIn(alias, released.assets("0.4.60", stable=True))
        self.assertNotIn(alias, released.assets("0.4.60", stable=False))
        self.assertEqual(len(released.assets("0.4.59", stable=True)), 14)
        # publish copies the versioned APK to that name and lists it in the stable block, and nowhere in SHA256SUMS' list.
        self.assertIn('cp "stage/mewla-android-arm64-v${VERSION}.apk" stage/mewla-android-arm64.apk', RELEASE)
        self.assertIn("assets+=(mewla-android-arm64.apk)", RELEASE)

    def test_a_stable_release_before_the_mac_app_carries_no_mac_files(self):
        self.assertEqual(released.assets("0.4.21", stable=True), released.assets("0.4.21", stable=False))
        self.assertEqual(len(released.assets("0.4.21")), 8)

    def test_publish_uploads_the_files_released_checks_for(self):
        # The Mac files of publish's asset list are the ones released.py requires, version for version.
        block = RELEASE[RELEASE.index("mac=(\n"):]
        block = block[: block.index("\n            )")]
        listed = re.findall(r'"?(Mewla[^"\n ]*|latest\.json(?:\.sig)?)"?\s*$', block, flags=re.M)
        listed = [name.replace("${VERSION}", "0.4.22") for name in listed]
        self.assertEqual(sorted(listed), sorted(MAC_FILES))
        self.assertEqual(sorted(listed), sorted(set(released.assets("0.4.22")) - set(released.assets("0.4.22", stable=False))))


if __name__ == "__main__":
    unittest.main()

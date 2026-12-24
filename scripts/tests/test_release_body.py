"""scripts/release-body.py: a release's notes, written at release time from its commits."""

import importlib.util
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("release_body", ROOT / "scripts/release-body.py")
release_body = importlib.util.module_from_spec(spec)
spec.loader.exec_module(release_body)


class ReleaseBodyTests(unittest.TestCase):
    def test_the_notes_list_the_changes_how_to_get_it_and_how_to_verify(self):
        cert = release_body.certificate()
        notes = release_body.body("v9.9.2", "v9.9.1", ["Brain answers faster", "Fix a crash"], cert)
        self.assertTrue(notes.startswith("# Mewla 9.9.2\n\n## Fixed\n\n- Fix a crash\n\n## Changes\n\n- Brain answers faster\n\n## Get it"))
        for marker in (
            "## Get it",
            "Run `mewla update`",
            "mewla-darwin-arm64.tar.gz",
            "mewla-linux-amd64.tar.gz",
            "mewla-linux-arm64.tar.gz",
            "mewla-windows-amd64.zip",
            "mewla-android-arm64-v9.9.2.apk",
            "unknown sources",
            "/compare/v9.9.1...v9.9.2",
            "SHA256SUMS",
            f"```text\n{cert}\n```",
        ):
            self.assertIn(marker, notes)

    def test_a_subject_that_says_something_no_longer_happens_is_a_fix(self):
        notes = release_body.body("v9.9.2", "v9.9.1", ["The app no longer crashes when Firebase gives it no push token"], "AA")
        self.assertIn("## Fixed\n\n- The app no longer crashes", notes)
        self.assertNotIn("## Changes", notes)
        self.assertFalse(release_body.is_fix("Fixtures for the calendar test"))
        # v0.4.12: the notes commit itself quoted the words after its colon.
        self.assertFalse(release_body.is_fix("Release notes list fixes under Fixed: a subject that says something no longer happens"))

    def test_a_fix_only_release_says_so(self):
        notes = release_body.body("v9.9.2", "v9.9.1", ["Fix a crash"], "AA", fix_only=True)
        self.assertIn(f"# Mewla 9.9.2\n\n{release_body.IPHONE_FIX_ONLY}\n\n## Fixed", notes)
        self.assertNotIn(release_body.IPHONE_FIX_ONLY, release_body.body("v9.9.2", "v9.9.1", [], "AA"))

    def test_release_preparation_commits_are_not_changes(self):
        self.assertTrue(release_body.PREPARE.match("Prepare v0.4.10"))
        self.assertFalse(release_body.PREPARE.match("Prepare the release notes"))
        self.assertIn("- Maintenance release.", release_body.body("v9.9.2", "v9.9.1", [], "AA"))


if __name__ == "__main__":
    unittest.main()

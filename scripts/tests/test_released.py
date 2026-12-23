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


def run(id, branch, title, status="completed", conclusion="success", at="2026-12-09T00:00:00Z"):
    return {"databaseId": id, "headBranch": branch, "displayTitle": title, "status": status, "conclusion": conclusion, "createdAt": at}


IOS = "iOS signed release v0.4.61 preview testflight"


class ReleasedChannelsTests(unittest.TestCase):
    PLAY = "Android Google Play v0.4.61 alpha"

    def checks(self, tag, ios, play):
        return released.channel_checks(tag, {"ios-release.yml": ios, "android-play.yml": play})

    def test_a_stable_release_needs_testflight_and_the_play_track(self):
        ok = self.checks("v0.4.61", [run(1, "v0.4.61", IOS)], [run(2, "main", self.PLAY)])
        self.assertEqual([c[0] for c in ok], [True, True])

    def test_a_missed_channel_is_not_released(self):
        self.assertEqual([c[0] for c in self.checks("v0.4.61", [run(1, "v0.4.61", IOS)], [])], [True, False])
        failed = run(1, "v0.4.61", IOS, conclusion="failure")
        self.assertEqual([c[0] for c in self.checks("v0.4.61", [failed], [run(2, "main", self.PLAY)])], [False, True])
        going = run(2, "main", self.PLAY, status="in_progress", conclusion=None)
        self.assertEqual([c[0] for c in self.checks("v0.4.61", [run(1, "v0.4.61", IOS)], [going])], [True, False])

    def test_the_newest_run_decides_and_other_tags_and_tracks_do_not_count(self):
        redo = [run(1, "v0.4.61", IOS, conclusion="failure", at="2026-12-09T00:00:00Z"),
                run(3, "v0.4.61", IOS, at="2026-12-09T02:00:00Z")]
        other = [run(4, "main", "Android Google Play v0.4.60 alpha"), run(5, "main", "Android Google Play v0.4.61 internal")]
        self.assertEqual([c[0] for c in self.checks("v0.4.61", redo, other)], [True, False])

    def test_a_beta_needs_only_testflight_and_older_releases_need_neither(self):
        self.assertEqual(len(self.checks("v0.4.61-beta.1", [run(1, "main", "iOS signed release v0.4.61-beta.1 preview testflight")], [])), 1)
        self.assertEqual(self.checks("v0.4.59", [], []), [])

    def test_the_release_run_leaves_channels_out_because_it_dispatches_them(self):
        self.assertIn('python3 scripts/released.py --tag "$TAG" --skip-channels', RELEASE)



class AppStoreLineTests(unittest.TestCase):
    STATUS = {"checked_at": "2026-12-23T01:00:00Z",
              "on_sale": {"version": "0.5.0", "release": "0.5.3", "build_number": "50399"},
              "current": {"version": "0.5.4", "release": "0.5.6", "build_number": "50699", "state": "IN_REVIEW"}}

    def line(self, tag, **changes):
        return released.app_store_line(tag, {**self.STATUS, **changes})

    def test_on_sale_in_review_and_waiting(self):
        self.assertTrue(self.line("v0.5.3").startswith("on sale (App Store version 0.5.0"))
        self.assertTrue(self.line("v0.5.1").startswith("on sale (inside 0.5.3, "))
        self.assertTrue(self.line("v0.5.4").startswith("in review: IN_REVIEW (inside 0.5.6, App Store version 0.5.4"))
        self.assertTrue(self.line("v0.5.7").startswith("waiting for its turn (behind 0.5.6, IN_REVIEW"))
        self.assertTrue(self.line("v0.5.4", current=None).startswith("waiting for its turn (not sent yet"))

    def test_a_rejection_and_an_unsent_draft_are_not_in_review(self):
        current = self.STATUS["current"]
        self.assertTrue(self.line("v0.5.4", current={**current, "state": "METADATA_REJECTED"}).startswith("held: "))
        self.assertTrue(self.line("v0.5.4", current={**current, "state": "PREPARE_FOR_SUBMISSION"}).startswith("waiting"))
        held = self.line("v0.5.4", current={**current, "state": "PREPARE_FOR_SUBMISSION"}, action="held",
                         reason="not sent: a legal answer")
        self.assertIn("not sent: a legal answer", held)

    def test_no_record_is_said_not_failed(self):
        self.assertIn("no record yet", released.app_store_line("v0.5.3", None))

if __name__ == "__main__":
    unittest.main()

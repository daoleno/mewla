import importlib.util
import pathlib
import unittest

SCRIPT = pathlib.Path(__file__).parents[1] / "testflight-train.py"
SPEC = importlib.util.spec_from_file_location("tf_train", SCRIPT)
tf = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(tf)


def store(version, state):
    """An /v1/apps/{id}/appStoreVersions item as Apple returns it."""
    return {"type": "appStoreVersions", "id": f"v{version}",
            "attributes": {"versionString": version, "appStoreState": state, "appVersionState": state}}


# ai.mewla on 2026-12-13: Apple's default store version, never submitted, and the first train.
TODAY = [store("1.0", "PREPARE_FOR_SUBMISSION")]


class TrainTest(unittest.TestCase):
    def test_nothing_submitted_keeps_the_pinned_train(self):
        self.assertEqual(tf.choose("0.4.73", "0.4.9", TODAY, ["0.4.9"]), "0.4.9")
        self.assertEqual(tf.choose("0.4.73", "0.4.9", [], ["0.4.9"]), "0.4.9", "the Preview has no store versions")

    def test_a_submitted_store_version_closes_its_train_and_the_release_opens_the_next(self):
        for state in ("WAITING_FOR_REVIEW", "IN_REVIEW", "PENDING_DEVELOPER_RELEASE", "READY_FOR_SALE", "REJECTED"):
            with self.subTest(state=state):
                self.assertEqual(tf.choose("0.4.73", "0.4.9", [store("0.4.9", state)], ["0.4.9"]), "0.4.73")

    def test_the_opened_train_carries_the_next_releases_until_it_closes(self):
        approved = [store("0.4.9", "READY_FOR_SALE")]
        self.assertEqual(tf.choose("0.4.75", "0.4.9", approved, ["0.4.9", "0.4.73"]), "0.4.73")
        self.assertEqual(tf.choose("0.4.80", "0.4.9", approved + [store("0.4.73", "IN_REVIEW")], ["0.4.9", "0.4.73"]), "0.4.80")

    def test_a_train_above_this_release_is_not_reused(self):
        # A re-run of an older release after a newer one opened a train: its own version, still above the floor.
        self.assertEqual(tf.choose("0.4.74", "0.4.9", [store("0.4.9", "READY_FOR_SALE")], ["0.4.9", "0.4.76"]), "0.4.74")

    def test_a_pinned_train_above_the_floor_wins(self):
        # A minor bump pins its own train (prepare-release.py): above every closed 0.4.x one.
        self.assertEqual(tf.choose("0.5.0", "0.5.0", [store("0.4.73", "READY_FOR_SALE")], ["0.4.73"]), "0.5.0")

    def test_a_store_version_above_this_release_moves_the_train_one_patch_above_it(self):
        closed = [store("1.0", "READY_FOR_SALE")]
        self.assertEqual(tf.choose("0.4.73", "0.4.9", closed, ["0.4.9"]), "1.0.1")
        self.assertEqual(tf.choose("0.4.74", "0.4.9", closed, ["0.4.9", "1.0.1"]), "1.0.1")

    def test_unreadable_rows_are_ignored(self):
        rows = [store("next", "READY_FOR_SALE"), {"attributes": {"versionString": "0.4.9"}}]
        self.assertEqual(tf.choose("0.4.73", "0.4.9", rows, [None, "0.4.9"]), "0.4.9")


if __name__ == "__main__":
    unittest.main()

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


# ai.mewla on 2026-12-25: 0.5.8 on sale, 0.5.9 waiting for review.
TODAY = [store("0.5.8", "READY_FOR_SALE"), store("0.5.9", "WAITING_FOR_REVIEW")]


class TrainTest(unittest.TestCase):
    def test_testflight_stays_on_one_open_train_while_the_app_store_takes_each_release(self):
        self.assertEqual(tf.choose("0.5.17", TODAY), ("0.9.0", "0.5.17"))
        sent = TODAY + [store("0.5.17", "READY_FOR_SALE")]
        self.assertEqual(tf.choose("0.5.18", sent), ("0.9.0", "0.5.18"))
        self.assertEqual(tf.choose("0.8.99", sent), ("0.9.0", "0.8.99"))

    def test_the_train_is_above_the_release_and_everything_the_store_has(self):
        self.assertEqual(tf.choose("0.9.0", TODAY), ("1.9.0", "0.9.0"))
        self.assertEqual(tf.choose("1.0.0", TODAY), ("1.9.0", "1.0.0"))
        self.assertEqual(tf.choose("1.9.0", TODAY), ("2.9.0", "1.9.0"))
        self.assertEqual(tf.choose("0.5.17", [store("0.9.0", "READY_FOR_SALE")]), ("1.9.0", None))

    def test_a_release_at_or_below_the_store_or_a_beta_has_no_store_build(self):
        self.assertEqual(tf.choose("0.5.9", TODAY), ("0.9.0", None))
        self.assertEqual(tf.choose("0.5.8", TODAY), ("0.9.0", None))
        self.assertEqual(tf.choose("0.6.0-beta.1", TODAY), ("0.9.0", None))

    def test_any_state_past_the_draft_counts(self):
        for state in ("WAITING_FOR_REVIEW", "IN_REVIEW", "PENDING_DEVELOPER_RELEASE", "READY_FOR_SALE", "REJECTED"):
            with self.subTest(state=state):
                self.assertEqual(tf.choose("0.5.17", [store("0.5.17", state)]), ("0.9.0", None))
        draft = [store("1.0", "PREPARE_FOR_SUBMISSION")]
        self.assertEqual(tf.choose("0.5.17", draft), ("0.9.0", "0.5.17"))

    def test_unreadable_rows_are_ignored(self):
        rows = [store("next", "READY_FOR_SALE"), {"attributes": {"versionString": "0.6.0"}}]
        self.assertEqual(tf.choose("0.5.17", rows), ("0.9.0", "0.5.17"))


if __name__ == "__main__":
    unittest.main()

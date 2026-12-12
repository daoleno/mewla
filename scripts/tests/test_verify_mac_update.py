import importlib.util
import pathlib
import unittest

SCRIPT = pathlib.Path(__file__).parents[1] / "verify-mac-update.py"
SPEC = importlib.util.spec_from_file_location("verify_mac_update", SCRIPT)
vmu = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(vmu)


class MoveTest(unittest.TestCase):
    def test_the_manifest_names_the_release_identity(self):
        self.assertEqual(vmu.APP_ID, "ai.mewla")

    def test_apps_before_the_bridge_do_not_take_the_moved_app(self):
        self.assertFalse(vmu.takes("0.4.71", "ai.mewla"))
        self.assertTrue(vmu.takes("0.4.72", "ai.mewla"), "the bridge takes its one successor")
        self.assertTrue(vmu.takes("0.4.80", "ai.mewla"), "a moved app takes its own id")
        self.assertTrue(vmu.takes("0.4.71", "com.daoleno.mewla"))
        self.assertFalse(vmu.takes("0.4.80", "ai.mewla.other"))


if __name__ == "__main__":
    unittest.main()

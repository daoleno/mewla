"""client/scripts/phone.sh: the lane phone is its starter's. Another Worker neither joins nor stops it (12-23)."""
import os
import pathlib
import subprocess
import tempfile
import time
import unittest

PHONE = pathlib.Path(__file__).resolve().parents[2] / "client/scripts/phone.sh"


@unittest.skipUnless(os.path.isdir("/proc/self"), "reads /proc")
class LaneOwner(unittest.TestCase):
    def setUp(self):
        self.lane = tempfile.TemporaryDirectory()
        self.addCleanup(self.lane.cleanup)
        self.start({"LANE_OWNER": "mh-one"})

    def start(self, owner):
        """Stands in for the emulator: a process that says who started it. An AVD name of its own (`run_as`), so the
        machine's real lane phone is never looked at."""
        self.phone = subprocess.Popen(["sleep", "60"], env={"PATH": os.environ["PATH"], **owner})
        self.addCleanup(self.phone.wait)
        self.addCleanup(self.phone.kill)
        pathlib.Path(self.lane.name, "emulator.pid").write_text(str(self.phone.pid))
        time.sleep(0.05)

    def run_as(self, worker, *verb, **more):
        env = {k: v for k, v in os.environ.items() if k not in ("MEWLA_WORKER_ID", "LANE_FORCE", "PHONE_EXTERNAL")}
        env.update(MEWLA_LANE_HOME=self.lane.name, LANE_AVD="mewla-lane-owner-test", SERIAL_PORT="5998", **more)
        if worker:
            env["MEWLA_WORKER_ID"] = worker
        return subprocess.run(["bash", str(PHONE), *verb], env=env, capture_output=True, text=True, timeout=60)

    def up(self):
        return self.phone.poll() is None

    def test_another_worker_neither_joins_nor_stops_it(self):
        for who in ("mh-two", None):
            for verb in (["up"], ["reset"], ["tap", "x"], ["down"], ["run", "reset"]):
                out = self.run_as(who, *verb)
                self.assertNotEqual(out.returncode, 0, verb)
                self.assertIn("in use by mh-one", out.stderr, verb)
                self.assertTrue(self.up(), verb)

    def test_status_says_whose_it_is(self):
        self.assertIn("started by mh-one", self.run_as("mh-two", "status").stdout)

    def test_who_started_it_stops_it(self):
        self.reap()
        self.assertEqual(self.run_as("mh-one", "down").returncode, 0)
        self.assertFalse(self.up())

    def test_one_started_by_an_older_script_is_its_workers_too(self):
        self.phone.kill()
        self.phone.wait()
        self.start({"MEWLA_WORKER_ID": "mh-one"})
        self.assertIn("in use by mh-one", self.run_as("mh-two", "down").stderr)
        self.assertTrue(self.up())
        self.reap()
        self.assertEqual(self.run_as("mh-one", "down").returncode, 0)

    def test_a_left_over_one_can_be_taken(self):
        self.reap()
        self.assertEqual(self.run_as("mh-two", "down", LANE_FORCE="1").returncode, 0)
        self.assertFalse(self.up())

    def reap(self):
        """The stand-in is this test's child: reaped as it ends, or it stays a zombie that still answers `kill -0`."""
        import threading
        threading.Thread(target=self.phone.wait, daemon=True).start()


if __name__ == "__main__":
    unittest.main()

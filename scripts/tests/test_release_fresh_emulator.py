"""client/scripts/release-flows.sh when the emulator is lost in a flow (release run 52581415004): once, a fresh one, and on
from the flow it ended; a flow that fails while the phone answers stays a failure and starts nothing."""
import os
import pathlib
import shutil
import signal
import subprocess
import tempfile
import unittest

SCRIPTS = pathlib.Path(__file__).resolve().parents[2] / "client/scripts"
PORT = str(60000 + os.getpid() % 5000)  # its own: these tests may run beside each other
SERIAL = f"emulator-{PORT}"

ADB = """#!/usr/bin/env bash
[[ $1 != -s ]] || shift 2
if [[ $1 == track-devices ]]; then exec tail -n +1 -f "$FAKE/link"; fi
[[ ! -e "$FAKE/offline" ]] || { echo "adb: device offline" >&2; exit 1; }
case "$*" in
  "shell echo up") echo up ;;
  *"dumpsys connectivity") echo VALIDATED ;;
  "shell getprop sys.boot_completed") echo 1 ;;
  install*) echo Success; echo install >> "$FAKE/log" ;;
  *"cat /sdcard/"*) echo '<node text="Pair and grant access" bounds="[0,0][9,9]"><node text="Open Brain" bounds="[0,0][9,9]"><node text="Tell Brain" bounds="[0,0][9,9]">' ;;
esac
"""
MEWLA = """#!/usr/bin/env bash
case "$1" in pair) echo 'mewla://settings?p=x' ;; esac
"""
EMULATOR = """#!/usr/bin/env bash
echo "start $*" >> "$FAKE/log"
rm -f "$FAKE/offline"
: > "$FAKE/link"
"""


@unittest.skipUnless(os.path.isdir("/proc/self"), "reads /proc")
class FreshEmulator(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dir = pathlib.Path(tmp.name)
        self.scripts = self.dir / "scripts"
        shutil.copytree(SCRIPTS, self.scripts, ignore=shutil.ignore_patterns("flows"))
        (self.scripts / "flows").mkdir()
        # The emulator's process: a copy of bash under the name qemu has, the port in its arguments.
        qemu = self.dir / "sdk/emulator/qemu/linux-x86_64/qemu-system-x86_64-headless"
        qemu.parent.mkdir(parents=True)
        shutil.copy(shutil.which("bash"), qemu)
        (self.dir / "bin").mkdir()
        for path, body in (("bin/adb", ADB), ("bin/sleep", "#!/bin/sh\n"), ("mewla", MEWLA), ("sdk/emulator/emulator", EMULATOR)):
            (self.dir / path).write_text(body)
            (self.dir / path).chmod(0o755)
        for empty in ("link", "log", "app.apk"):
            (self.dir / empty).touch()
        self.phone = subprocess.Popen([qemu, "-c", "read _", "x", "-port", PORT, "-avd", "fake"],
                                      stdin=subprocess.PIPE)
        self.addCleanup(self.phone.stdin.close)
        self.addCleanup(self.phone.wait)
        self.addCleanup(self.phone.kill)
        self.flow("a")
        self.flow("c")

    def flow(self, name, body=""):
        (self.scripts / f"flows/{name}.sh").write_text(f'set -e\necho {name} >> "$FAKE/log"\n{body}\n')

    def replay(self):
        env = {k: v for k, v in os.environ.items() if not k.startswith(("GITHUB_", "PHONE", "MEWLA", "FLOW", "BRAIN"))}
        env.update(PATH=f"{self.dir}/bin{os.pathsep}{os.environ['PATH']}", FAKE=str(self.dir), OUT=str(self.dir / "out"),
                   TMPDIR=str(self.dir), ANDROID_SERIAL=SERIAL, MEWLA=str(self.dir / "mewla"), APK=str(self.dir / "app.apk"),
                   PORT="1", FLOWS="a b c", GITHUB_ACTIONS="true")
        run = subprocess.run(["bash", str(self.scripts / "release-flows.sh")], env=env, capture_output=True, text=True, timeout=60)
        return run, (self.dir / "log").read_text().splitlines()

    def test_a_lost_emulator_is_replaced_once_and_the_flow_runs_again(self):
        self.flow("b", '[[ -e "$FAKE/lost" ]] || { touch "$FAKE/lost" "$FAKE/offline"; adb shell input tap 1 1; }')
        run, did = self.replay()
        self.assertEqual(run.returncode, 0, run.stdout + run.stderr)
        started = [line for line in did if line.startswith("start ")]
        self.assertEqual(did, ["install", "a", "b", *started, "install", "b", "c"])
        # The same phone, wiped; the old process stopped.
        self.assertEqual(started, [f"start -c read _ x -port {PORT} -avd fake -wipe-data"])
        self.assertEqual(self.phone.wait(5), -signal.SIGTERM)
        self.assertIn("::warning title=Fresh emulator::", run.stdout)
        self.assertIn("device offline", (self.dir / "out/lost-flow-b.log").read_text())

    def test_a_second_loss_is_a_failure(self):
        self.flow("b", 'touch "$FAKE/offline"; adb shell input tap 1 1')
        run, did = self.replay()
        self.assertEqual(run.returncode, 1)
        self.assertEqual(sum(line.startswith("start ") for line in did), 1)
        self.assertIn("lost a second time", run.stdout)
        self.assertNotIn("c", did)  # no phone, no more flows

    def test_a_link_that_dropped_and_came_back_counts_as_lost(self):
        self.flow("b", f'[[ -e "$FAKE/lost" ]] || {{ touch "$FAKE/lost"; printf "0017{SERIAL}\\toffline\\n" >> "$FAKE/link"; '
                       'until grep -q offline "$OUT/adb-state.txt"; do read -t 0.05 < <(:) || true; done; exit 1; }')
        run, did = self.replay()
        self.assertEqual(run.returncode, 0, run.stdout + run.stderr)
        self.assertEqual(sum(line.startswith("start ") for line in did), 1)

    def test_a_flow_that_fails_while_the_phone_answers_starts_nothing(self):
        self.flow("b", "echo 'expected 2 ready chips, saw 1' >&2; exit 1")
        run, did = self.replay()
        self.assertEqual(run.returncode, 1)
        self.assertEqual(did, ["install", "a", "b", "c"])
        self.assertIn("a flow failed: b", run.stdout)

    def test_a_failure_before_the_loss_is_not_forgotten(self):
        self.flow("a", "exit 1")
        self.flow("b", '[[ -e "$FAKE/lost" ]] || { touch "$FAKE/lost" "$FAKE/offline"; exit 1; }')
        run, did = self.replay()
        self.assertEqual(run.returncode, 1)
        self.assertEqual(did[-2:], ["b", "c"])
        self.assertIn("a flow failed: a", run.stdout)


if __name__ == "__main__":
    unittest.main()

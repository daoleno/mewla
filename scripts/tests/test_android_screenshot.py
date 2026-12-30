"""A screenshot the Android flows read (client/scripts/lib/screencap.py): an empty or cut one is taken again, none at all
says so, and copy-word still fails when the selection toolbar is really not there (release run 52581415004)."""
import os
import pathlib
import struct
import subprocess
import sys
import tempfile
import unittest

SCRIPTS = pathlib.Path(__file__).resolve().parents[2] / "client/scripts"
NO_PICTURE = "the emulator gave no picture"
W, H = 320, 640

# screencap answers with the next of $FAKE/shot.N (the last one from then on); uiautomator shows a message to hold.
ADB = """#!/usr/bin/env bash
case "$*" in
  "exec-out screencap"*)
    n=$(cat "$FAKE/taken" 2>/dev/null || echo 0); echo $((n + 1)) > "$FAKE/taken"
    while [[ ! -f "$FAKE/shot.$n" ]]; do n=$((n - 1)); done
    cat "$FAKE/shot.$n" ;;
  "exec-out uiautomator"*)
    echo '<node resource-id="composer" bounds="[0,560][320,620]">'
    echo '<node resource-id="user-message-text" text="'"$(cat "$FAKE/said")"'" bounds="[40,450][280,510]">' ;;
  "shell wm size") echo "Physical size: 320x640" ;;
esac
"""


def raw(toolbar=False, header=16):
    pixels = bytearray(W * H * 4)
    if toolbar:  # one row of the toolbar's colour, at y = 400, and below it the ink of its first two words, Reply and Copy
        pixels[400 * W * 4:401 * W * 4] = bytes((227, 226, 233, 255)) * W
        for y in range(401, 440):
            pixels[y * W * 4:(y + 1) * W * 4] = bytes((227, 226, 233, 255)) * W
        for x in (*range(20, 60), *range(90, 130)):
            pixels[(413 * W + x) * 4:(413 * W + x) * 4 + 4] = bytes((20, 20, 20, 255))
    return struct.pack("<II", W, H) + bytes(header - 8) + bytes(pixels)


# The flow shares a message of its own id; the screen then shows it.
PHONE = """#!/usr/bin/env bash
[[ $1 != share-text ]] || head -1 <<< "$2" > "$FAKE/said"
"""

PNG = b"\x89PNG\r\n\x1a\n" + bytes(20) + b"IEND\xaeB`\x82"


class Screenshot(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dir = pathlib.Path(tmp.name)
        # `sleep` too: the flow's waits are for a real phone.
        for name, body in (("adb", ADB), ("sleep", "#!/bin/sh\n"), ("phone", PHONE)):
            (self.dir / name).write_text(body)
            (self.dir / name).chmod(0o755)
        self.env = {**os.environ, "PATH": f"{self.dir}{os.pathsep}{os.environ['PATH']}", "FAKE": str(self.dir),
                    "PHONE": str(self.dir / "phone"), "TMPDIR": str(self.dir)}

    def shots(self, *pictures):
        for n, picture in enumerate(pictures):
            (self.dir / f"shot.{n}").write_bytes(picture)

    def take(self, kind):
        out = self.dir / "picture"
        run = subprocess.run([sys.executable, "-I", str(SCRIPTS / "lib/screencap.py"), kind, str(out)],
                             env=self.env, capture_output=True, text=True, timeout=30)
        return run, out

    def taken(self):
        return int((self.dir / "taken").read_text())

    def test_an_empty_or_cut_picture_is_taken_again(self):
        for kind, good in (("raw", raw()), ("raw", raw(header=12)), ("png", PNG)):
            (self.dir / "taken").unlink(missing_ok=True)
            self.shots(b"", good[:-7], good)
            run, out = self.take(kind)
            self.assertEqual(run.returncode, 0, run.stderr)
            self.assertEqual(out.read_bytes(), good)
            self.assertEqual(self.taken(), 3)

    def test_no_picture_is_said_as_that(self):
        self.shots(b"")
        run, out = self.take("raw")
        self.assertNotEqual(run.returncode, 0)
        self.assertIn(NO_PICTURE, run.stderr)
        self.assertEqual(self.taken(), 5)
        self.assertFalse(out.exists())

    def copy_word(self):
        return subprocess.run(["bash", str(SCRIPTS / "flows/copy-word.sh")], env=self.env, capture_output=True,
                              text=True, timeout=60)

    def test_copy_word_without_a_picture_does_not_blame_the_toolbar(self):
        self.shots(b"")
        run = self.copy_word()
        self.assertNotEqual(run.returncode, 0)
        self.assertIn(NO_PICTURE, run.stderr)
        self.assertNotIn("toolbar", run.stderr)
        self.assertNotIn("Traceback", run.stderr)

    def test_copy_word_still_fails_on_a_missing_toolbar(self):
        self.shots(b"", raw())
        run = self.copy_word()
        self.assertNotEqual(run.returncode, 0)
        self.assertIn("no selection toolbar above", run.stderr)
        self.assertNotIn(NO_PICTURE, run.stderr)

    def test_copy_word_finds_the_toolbar_after_an_empty_picture(self):
        self.shots(b"", raw(toolbar=True))
        run = self.copy_word()
        # Past the toolbar: the fake composer holds nothing, so the flow stops at what was copied.
        self.assertIn("a long press on centreword copied []", run.stderr)


if __name__ == "__main__":
    unittest.main()

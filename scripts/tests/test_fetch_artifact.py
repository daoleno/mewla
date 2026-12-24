"""client/scripts/lib/artifact.sh: a walk takes the running release's artifact, also when GitHub lists it before it can be downloaded."""

import os
import subprocess
import tempfile
import unittest
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
GH = """#!/usr/bin/env bash
case "$2" in
  *artifacts?name=*) echo 7 ;;
  */artifacts/7/zip)
    n=$(($(cat "$STUB/n" 2>/dev/null || echo 0) + 1)); echo "$n" > "$STUB/n"
    [[ "$n" -gt "$NOT_YET" ]] || { echo "gh: Not Found (HTTP 404)" >&2; exit 1; }
    cat "$STUB/a.zip" ;;
esac
"""


class FetchArtifactTests(unittest.TestCase):
    def fetch(self, not_yet):
        with tempfile.TemporaryDirectory() as tmp:
            stub = Path(tmp, "gh")
            stub.write_text(GH, encoding="utf-8")
            stub.chmod(0o755)
            with zipfile.ZipFile(Path(tmp, "a.zip"), "w") as archive:
                archive.writestr("mewla", "the daemon")
            env = {**os.environ, "PATH": f"{tmp}:{os.environ['PATH']}", "STUB": tmp, "NOT_YET": str(not_yet),
                   "GITHUB_REPOSITORY": "o/r", "GITHUB_RUN_ID": "1", "ARTIFACT_RETRY_SECONDS": "0"}
            script = (f'log() {{ :; }}; fail() {{ echo "FAIL: $1"; exit 1; }}; source "{ROOT}/client/scripts/lib/artifact.sh"; '
                      f'fetch_artifact daemon "Build" "{tmp}/out" && cat "{tmp}/out/mewla"')
            done = subprocess.run(["bash", "-c", script], env=env, capture_output=True, text=True, timeout=30)
            return done.returncode, done.stdout

    def test_a_listed_artifact_that_is_not_there_yet_is_asked_for_again(self):
        self.assertEqual(self.fetch(0), (0, "the daemon"))
        self.assertEqual(self.fetch(3), (0, "the daemon"))

    def test_one_that_never_comes_fails(self):
        code, out = self.fetch(99)
        self.assertEqual(code, 1)
        self.assertIn("downloading artifact 7 failed", out)


if __name__ == "__main__":
    unittest.main()

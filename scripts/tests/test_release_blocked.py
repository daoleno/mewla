"""scripts/release-blocked.sh against a gh that answers from a list and writes down what it was asked to do."""
import json
import os
import subprocess
import tempfile
import unittest
from pathlib import Path

SCRIPT = Path(__file__).resolve().parents[1] / "release-blocked.sh"
GH = """#!/usr/bin/env python3
import json, os, sys
a = sys.argv[1:]
state = json.load(open(os.environ["STATE"]))
if a[:2] == ["issue", "list"]:
    print(json.dumps(state["open"]))
elif a[0] == "api":
    answer = state["latest"] if a[1].endswith("/releases/latest") else state["prepared"].get(a[1].rsplit("/", 1)[1])
    if not answer:
        sys.exit("gh: Not Found (HTTP 404)")
    print(answer)
else:
    with open(os.environ["DONE"], "a") as done:
        done.write(json.dumps(a) + "\\n")
"""


def issue(number, name, updated="2026-12-28T17:00:00Z"):
    return {"number": number, "title": name, "updatedAt": updated}


class ReleaseBlocked(unittest.TestCase):
    def run_script(self, *args, issues=(), latest="v0.5.32", prepared="2026-12-29T00:26:00Z"):
        with tempfile.TemporaryDirectory() as tmp:
            gh, state, done = Path(tmp, "gh"), Path(tmp, "state.json"), Path(tmp, "done")
            gh.write_text(GH, encoding="utf-8")
            gh.chmod(0o755)
            state.write_text(json.dumps({"open": list(issues), "latest": latest, "prepared": {f"v{args[1].lstrip('v')}": prepared}}))
            done.touch()
            env = {**os.environ, "PATH": f"{tmp}:{os.environ['PATH']}", "STATE": str(state), "DONE": str(done), "GH_REPO": "o/r"}
            out = subprocess.run([str(SCRIPT), *args], env=env, capture_output=True, text=True, timeout=30)
            self.assertEqual((out.returncode, out.stderr), (0, ""))
            return [json.loads(line) for line in done.read_text().splitlines()], out.stdout

    def closed(self, version, issues, **more):
        calls, _ = self.run_script("released", version, issues=issues, **more)
        self.assertTrue(all(call[:2] == ["issue", "close"] for call in calls))
        return {int(call[2]): (call[call.index("--reason") + 1], call[call.index("--comment") + 1]) for call in calls}

    def test_a_release_closes_its_own_issue_and_those_it_takes_the_place_of(self):
        closed = self.closed("0.5.33", [
            issue(275, "Release blocked: vnext"), issue(283, "Release blocked: v0.5.30"), issue(284, "Release blocked: v0.5.30"),
            issue(285, "Release blocked: v0.5.33-beta.2"), issue(286, "Release blocked: v0.4.99"),
            issue(295, "Release blocked: v0.5.33", "2026-12-29T00:38:46Z")])
        self.assertEqual(sorted(closed), [275, 283, 284, 285, 286, 295])
        self.assertEqual(closed[295], ("completed", "v0.5.33 is released: https://github.com/o/r/releases/tag/v0.5.33"))
        self.assertEqual(closed[283], ("not planned", "v0.5.30 was not published; v0.5.33 is, and takes its place: https://github.com/o/r/releases/tag/v0.5.33"))

    def test_what_is_still_blocked_stays_open(self):
        self.assertEqual(self.closed("0.5.33", [
            issue(1, "Release blocked: v0.5.34"), issue(2, "Release blocked: v0.5.100"), issue(3, "Release blocked: v0.6.0-beta.1"),
            # Refused after this release was prepared: about the next one.
            issue(4, "Release blocked: vnext", "2026-12-29T00:40:00Z"),
            issue(5, "Upgrade blocked: v0.5.30"), issue(6, "Release blocked: v0.5.30 $(touch x)"), issue(7, "Why was Release blocked: v0.5.30")]), {})
        self.assertEqual(self.closed("0.5.33", [issue(4, "Release blocked: vnext")], prepared=None), {})

    def test_a_beta_takes_no_stable_versions_place(self):
        self.assertEqual(sorted(self.closed("0.5.34-beta.1", [
            issue(1, "Release blocked: v0.5.33"), issue(2, "Release blocked: vnext"), issue(3, "Release blocked: v0.5.34-beta.1")])), [3])

    def test_a_blocked_release_opens_one_issue_and_then_comments(self):
        calls, out = self.run_script("block", "0.5.33", "https://run", "no Mac", "android")
        self.assertEqual([call[:2] for call in calls], [["issue", "create"]])
        self.assertIn("Release blocked: v0.5.33", calls[0])
        self.assertIn("this issue closes when v0.5.33 or a later version is released.", calls[0][-1])
        self.assertIn("::error::", out)
        calls, _ = self.run_script("block", "0.5.33", "https://run", "no Mac", issues=[issue(295, "Release blocked: v0.5.33")])
        self.assertEqual([call[:3] for call in calls], [["issue", "comment", "295"]])
        calls, _ = self.run_script("block", "next", "https://run", "main red")
        self.assertIn("this issue closes with the next release.", calls[0][-1])

    def test_a_version_older_than_latest_opens_none(self):
        calls, out = self.run_script("block", "0.5.30", "https://run", "no Mac", latest="v0.5.31")
        self.assertEqual(calls, [])
        self.assertIn("v0.5.31 has taken its place", out)
        # Without an answer about Latest it is reported.
        calls, _ = self.run_script("block", "0.5.30", "https://run", "no Mac", latest=None)
        self.assertEqual([call[:2] for call in calls], [["issue", "create"]])


if __name__ == "__main__":
    unittest.main()

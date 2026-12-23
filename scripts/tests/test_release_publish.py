"""release-artifacts.yml's publication step, run as it stands in the workflow against a fake gh: one draft per tag,
and nothing is uploaded before GitHub shows the draft (v0.5.6 stopped at "release not found" 4 s after creating it)."""

import json
import os
import subprocess
import sys
import tempfile
import textwrap
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
RELEASE = (ROOT / ".github/workflows/release-artifacts.yml").read_text(encoding="utf-8")
TAG = "v9.9.9-beta.1"
ASSETS = [
    "mewla-linux-amd64.tar.gz", "mewla-linux-arm64.tar.gz", "mewla-darwin-arm64.tar.gz", "mewla-windows-amd64.zip",
    f"mewla-android-arm64-{TAG}.apk", "SHA256SUMS", "release-manifest.json", "release-manifest.json.sig",
]

# GitHub as gh shows it. `hidden` is how many lookups by tag still miss the release: view, upload, edit and download
# all look it up that way; the list and create do not.
FAKE_GH = """\
import json, os, sys
path = os.environ["FAKE_GITHUB"]
state = json.load(open(path))
args = sys.argv[1:]
verb = "list" if args[0] == "api" else args[1]
state["calls"].append(verb)

def leave(code=0, out="", err=""):
    json.dump(state, open(path, "w"))
    sys.stdout.write(out)
    sys.stderr.write(err)
    sys.exit(code)

if verb == "list":
    assert args[1:3] == ["--paginate", "repos/owner/repo/releases?per_page=100"], args
    assert args[3:] == ["--jq", f'.[] | select(.tag_name == "{os.environ["TAG"]}") | .id'], args
    if state["list_fails"]:
        leave(1, err="gh: HTTP 502\\n")
    leave(out="".join(f"{r['id']}\\n" for r in state["releases"] if r["tag"] == os.environ["TAG"]))
assert args[0] == "release" and args[2] == os.environ["TAG"], args
if verb == "create":
    assert "--draft" in args and "--verify-tag" in args, args
    state["releases"].append({"id": 100 + len(state["releases"]), "tag": args[2], "draft": True, "assets": []})
    leave(out="https://github.com/owner/repo/releases/tag/untagged-1\\n")
if state["hidden"] > 0:
    state["hidden"] -= 1
    leave(1, err="release not found\\n")
found = [r for r in state["releases"] if r["tag"] == args[2]]
if not found:
    leave(1, err="release not found\\n")
if verb == "view" and "assets" in args:
    leave(out="".join(f"{name}\\n" for name in found[0]["assets"]))
if verb == "view":
    leave(out=json.dumps({"isDraft": found[0]["draft"]}))
if verb == "upload":
    found[0]["assets"] = sorted(a for a in args[3:] if not a.startswith("--"))
elif verb == "edit":
    assert "--draft=false" in args, args
    found[0]["draft"] = False
elif verb == "download":
    open(os.path.join(args[args.index("--dir") + 1], "SHA256SUMS"), "w").write(state["public_sums"])
else:
    raise SystemExit(f"unexpected gh {args}")
leave()
"""


def publication_step():
    """The step's script, taken from the workflow."""
    step = RELEASE[RELEASE.index("- name: Create the draft, upload every asset, verify, and publish\n"):]
    lines = step[step.index("        run: |\n") + len("        run: |\n"):].splitlines(keepends=True)
    body = []
    for line in lines:
        if line.strip() and not line.startswith(" " * 10):
            break
        body.append(line)
    return textwrap.dedent("".join(body))


class PublicationStepTests(unittest.TestCase):
    def setUp(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        self.dir = Path(scratch.name)
        for folder in ("bin", "work/stage", "work/scripts", "temp"):
            (self.dir / folder).mkdir(parents=True)
        for name in ASSETS:
            (self.dir / "work/stage" / name).write_text(name)
        (self.dir / "work/scripts/release-body.py").write_text('print("# Notes")\n')
        self.program("gh", f"#!{sys.executable}\n{FAKE_GH}")
        self.program("sleep", '#!/bin/sh\necho "$1" >> "$SLEPT"\n')

    def program(self, name, text):
        path = self.dir / "bin" / name
        path.write_text(text)
        path.chmod(0o755)

    def publish(self, releases=(), hidden=0, list_fails=False, public_sums="SHA256SUMS"):
        """Runs the step once; `state` is GitHub afterwards, `slept` the seconds it waited."""
        github, slept = self.dir / "github.json", self.dir / "slept"
        github.write_text(json.dumps({"releases": list(releases), "hidden": hidden, "list_fails": list_fails,
                                      "public_sums": public_sums, "calls": []}))
        slept.write_text("")
        env = {"PATH": f"{self.dir / 'bin'}{os.pathsep}{os.environ['PATH']}", "FAKE_GITHUB": str(github), "SLEPT": str(slept),
               "RUNNER_TEMP": str(self.dir / "temp"), "GH_REPO": "owner/repo", "TAG": TAG, "VERSION": TAG[1:]}
        self.result = subprocess.run(["bash", "-e", "-c", publication_step()], cwd=self.dir / "work", env=env,
                                     capture_output=True, text=True, timeout=60)
        self.state = json.loads(github.read_text())
        self.slept = sum(int(line) for line in slept.read_text().split())
        return self.result.returncode

    def assert_published_once(self):
        self.assertEqual(self.result.returncode, 0, self.result.stderr)
        self.assertEqual(len(self.state["releases"]), 1)
        self.assertFalse(self.state["releases"][0]["draft"])
        self.assertEqual(self.state["releases"][0]["assets"], sorted(ASSETS))

    def test_a_draft_shown_at_once_is_not_waited_for(self):
        self.publish()
        self.assert_published_once()
        self.assertEqual(self.state["calls"], ["list", "create", "view", "upload", "view", "edit", "view"])
        self.assertEqual(self.slept, 0)

    def test_a_new_draft_is_waited_for_before_the_upload(self):
        self.publish(hidden=4)
        self.assert_published_once()
        self.assertEqual(self.state["calls"], ["list", "create", *["view"] * 5, "upload", "view", "edit", "view"])

    def test_a_draft_that_stays_hidden_fails_within_a_minute_and_the_rerun_uses_it(self):
        self.assertEqual(self.publish(hidden=1000), 1)
        self.assertIn(f"the draft of {TAG} exists, but GitHub did not show it within a minute", self.result.stderr)
        self.assertNotIn("upload", self.state["calls"])
        self.assertGreaterEqual(self.slept, 30)
        self.assertLessEqual(self.slept, 50)  # the rest of the minute is the reads themselves
        # The rerun comes while lookups by tag still miss the draft: "not found" does not make a second one.
        self.publish(releases=self.state["releases"], hidden=3)
        self.assert_published_once()
        self.assertNotIn("create", self.state["calls"])

    def test_a_list_that_cannot_be_read_creates_nothing(self):
        self.assertEqual(self.publish(list_fails=True), 1)
        self.assertIn("nothing was created", self.result.stderr)
        self.assertEqual(self.state["calls"], ["list"])

    def test_two_drafts_of_one_tag_are_refused(self):
        drafts = [{"id": number, "tag": TAG, "draft": True, "assets": []} for number in (7, 8)]
        self.assertEqual(self.publish(releases=drafts), 1)
        self.assertIn("(ids: 7 8)", self.result.stderr)
        self.assertEqual(self.state["calls"], ["list"])

    def test_a_public_release_is_never_changed(self):
        public = [{"id": 7, "tag": TAG, "draft": False, "assets": sorted(ASSETS)}]
        self.assertEqual(self.publish(releases=public), 0, self.result.stderr)
        self.assertEqual(self.state["calls"], ["list", "view", "download"])
        self.assertEqual(self.publish(releases=public, public_sums="other"), 1)
        self.assertIn("refusing to replace them", self.result.stderr)
        self.assertEqual(self.state["calls"], ["list", "view", "download"])


if __name__ == "__main__":
    unittest.main()

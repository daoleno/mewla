"""scripts/release-green.py: a release ships a main commit CI passed."""

import importlib.util
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("release_green", ROOT / "scripts/release-green.py")
release_green = importlib.util.module_from_spec(spec)
spec.loader.exec_module(release_green)


class ReleaseGreenTests(unittest.TestCase):
    def test_it_reads_ci_ymls_ignored_paths(self):
        globs = release_green.ignored_globs((ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8"))
        self.assertEqual(globs, ["docs/**", "site/**", "*.md"])

    def test_globs_follow_githubs_path_filters(self):
        docs, markdown = release_green.glob_regex("docs/**"), release_green.glob_regex("*.md")
        self.assertTrue(docs.match("docs/releases/v1.md"))
        self.assertTrue(markdown.match("CHANGELOG.md"))
        self.assertFalse(markdown.match("client/README.md"))
        self.assertFalse(docs.match("daemon/docs.go"))

    def test_a_green_run_passes_a_running_one_waits_and_anything_else_fails(self):
        green = {"status": "completed", "conclusion": "success"}
        red = {"status": "completed", "conclusion": "failure"}
        running = {"status": "in_progress", "conclusion": None}
        self.assertEqual(release_green.verdict([red, green])[0], "passed")
        self.assertEqual(release_green.verdict([red, running])[0], "running")
        self.assertEqual(release_green.verdict([red])[0], "failed")
        self.assertEqual(release_green.verdict([{"status": "completed", "conclusion": "cancelled"}])[0], "failed")

    def test_a_whats_new_commits_own_run_counts_only_when_green(self):
        notes, code = "n" * 40, "c" * 40
        green = {"status": "completed", "conclusion": "success", "id": 1, "html_url": "u1"}
        red = {"status": "completed", "conclusion": "failure", "id": 2, "html_url": "u2"}
        running = {"status": "in_progress", "conclusion": None, "id": 3, "html_url": "u3"}

        def git(*args):
            if args[0] == "rev-parse":
                return notes
            return f"{notes} {code}" if args[-1] == notes else code

        def check(own, parent):
            runs = {notes: own, code: parent}
            with mock.patch.object(release_green, "git", git), \
                    mock.patch.object(release_green, "needs_no_run", lambda sha, _: "What's New only" if sha == notes else None), \
                    mock.patch.object(release_green, "runs_for", lambda _, sha: runs[sha]):
                return release_green.check("o/r", notes, wait_minutes=0)

        # Green itself, over a red parent (0.5.0: its parent's Mac job was cancelled).
        self.assertEqual(check([green], [red])["commit"], notes)
        # Not green itself: passed on the way, without waiting, and the parent's run decides.
        for own in ([running], [red], []):
            self.assertEqual(check(own, [green])["commit"], code)
            with self.assertRaisesRegex(release_green.NotGreen, "is failure"):
                check(own, [red])

    def test_whats_new_commits_and_the_release_merge_need_no_run_of_their_own(self):
        ignored = [release_green.glob_regex(g) for g in ("docs/**", "site/**", "*.md")]
        with tempfile.TemporaryDirectory() as tmp:
            def git(*args):
                return subprocess.run(["git", "-C", tmp, *args], check=True, capture_output=True, text=True).stdout.strip()

            def commit(files, subject, author="daoleno"):
                for name, text in files.items():
                    path = Path(tmp, name)
                    path.parent.mkdir(parents=True, exist_ok=True)
                    path.write_text(text, encoding="utf-8")
                git("add", "-A")
                git("-c", f"user.name={author}", "-c", "user.email=a@b", "commit", "-q", "-m", subject)
                return git("rev-parse", "HEAD")

            git("init", "-q", "-b", "main")
            base = commit({"daemon/main.go": "1"}, "Code")
            notes = commit({"release-notes/0.9.1.json": "{}", "client/ui/whatsnew/notes.json": "{}",
                            "daemon/whatsnew/notes.json": "{}"}, "What's New 0.9.1")
            mixed = commit({"release-notes/0.9.1.json": "{ }", "client/ui/whatsnew/scenes.tsx": "x"}, "Notes and a scene")
            git("checkout", "-q", "-b", "rel", notes)
            prepare = commit({"client/ui/nsh.json": "0.9.1"}, "Prepare v0.9.1")
            git("checkout", "-q", "main")
            commit({"daemon/other.go": "2"}, "Someone else")
            git("-c", "user.name=daoleno", "-c", "user.email=a@b", "merge", "-q", "--no-ff", "-m", "Merge v0.9.1 into main", prepare)
            merge = git("rev-parse", "HEAD")
            git("checkout", "-q", "-b", "side", base)
            side = commit({"daemon/side.go": "3"}, "Side code")
            git("checkout", "-q", "main")
            git("-c", "user.name=daoleno", "-c", "user.email=a@b", "merge", "-q", "--no-ff", "-m", "Merge v0.9.1 into main", side)
            fake = git("rev-parse", "HEAD")
            self.assertNotEqual(fake, merge)
            def merged_pr(files):
                git("checkout", "-q", "-b", "pr", "main~1")
                head = commit(files, "A PR")
                git("checkout", "-q", "main")
                git("-c", "user.name=daoleno", "-c", "user.email=a@b", "merge", "-q", "--no-ff", "-m", "Merge pull request #1", head)
                git("branch", "-q", "-D", "pr")
                return git("rev-parse", "HEAD")

            notes_pr = merged_pr({"release-notes/0.9.2.json": "{}"})
            mixed_pr = merged_pr({"release-notes/0.9.3.json": "{}", "daemon/pr.go": "4"})
            old_root = release_green.ROOT
            release_green.ROOT = Path(tmp)
            try:
                self.assertEqual(release_green.needs_no_run(notes, ignored), "What's New only")
                self.assertIsNone(release_green.needs_no_run(mixed, ignored))
                self.assertEqual(release_green.needs_no_run(notes_pr, ignored), "What's New only")
                self.assertIsNone(release_green.needs_no_run(mixed_pr, ignored))
                self.assertEqual(release_green.needs_no_run(prepare, ignored), "release preparation")
                self.assertEqual(release_green.needs_no_run(merge, ignored), "release merge")
                # A merge with that subject whose second parent is not a release's preparation is code like any other.
                self.assertIsNone(release_green.needs_no_run(fake, ignored))
                self.assertIsNone(release_green.needs_no_run(base, ignored))
            finally:
                release_green.ROOT = old_root


if __name__ == "__main__":
    unittest.main()

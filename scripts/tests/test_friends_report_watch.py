"""scripts/friends-report-watch.py: quiet with nothing new, one block per new report, cursor kept on failure."""

import contextlib
import importlib.util
import io
import json
import pathlib
import tempfile
import textwrap
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("friends_report_watch", ROOT / "scripts/friends-report-watch.py")
watch = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(watch)

REPORT = {
    "id": "r1", "kind": "post", "target_id": "p1", "link": "mewla://friends/post/p1", "reason": "spam",
    "created_at": 1797000000000, "reporters": 3, "hidden": True, "exists": True, "author": "someone", "text": "buy now",
}


class FriendsReportWatchTest(unittest.TestCase):
    def setUp(self):
        self.dir = pathlib.Path(tempfile.mkdtemp())
        self.state = self.dir / "state/watch.json"
        self.pages = self.dir / "pages.json"
        self.calls = self.dir / "calls.txt"
        self.mewla = self.dir / "mewla"
        # A stand-in mewla: answers `friends reports -json [-after c]` from pages.json by cursor.
        self.mewla.write_text(textwrap.dedent(f"""\
            #!/usr/bin/env python3
            import json, sys
            args = sys.argv[1:]
            after = args[args.index("-after") + 1] if "-after" in args else ""
            open({str(self.calls)!r}, "a").write(" ".join(args) + "\\n")
            pages = json.load(open({str(self.pages)!r}))
            if pages.get("fail"):
                print("reach the Friends service: connection refused", file=sys.stderr)
                sys.exit(1)
            print(json.dumps(pages.get(after, {{"reports": [], "next": after}})))
            """))
        self.mewla.chmod(0o755)

    def run_watch(self, pages):
        self.pages.write_text(json.dumps(pages))
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            code = watch.main(["--state", str(self.state), "--mewla", str(self.mewla)])
        return code, out.getvalue(), err.getvalue()

    def cursor(self):
        return json.loads(self.state.read_text())["after"]

    def test_first_run_records_what_is_there_and_says_nothing(self):
        code, out, _ = self.run_watch({"": {"reports": [REPORT], "next": "1:r1"}})
        self.assertEqual((code, out), (0, ""))
        self.assertEqual(self.cursor(), "1:r1")
        # Nothing new: quiet, cursor unchanged.
        code, out, _ = self.run_watch({})
        self.assertEqual((code, out), (0, ""))
        self.assertEqual(self.cursor(), "1:r1")
        self.assertIn("friends reports -json -after 1:r1", self.calls.read_text())

    def test_new_reports_print_what_brain_needs_and_move_the_cursor(self):
        self.run_watch({"": {"reports": [], "next": ""}})
        self.assertEqual(self.cursor(), "")
        comment = {"id": "r2", "kind": "comment", "target_id": "c1", "reason": "rude", "created_at": 1797000001000,
                   "reporters": 1, "hidden": False, "exists": False}
        code, out, _ = self.run_watch({"": {"reports": [REPORT, comment], "next": "2:r2"}})
        self.assertEqual(code, 0)
        self.assertTrue(out.startswith("2 new Friends reports:\n"), out)
        for want in ["- post p1", "link: mewla://friends/post/p1", 'reason: "spam"', "different people who reported it: 3",
                     "hidden: yes", '@someone: "buy now"', "- comment c1", "link: none, the item is already deleted", "hidden: no"]:
            self.assertIn(want, out)
        self.assertEqual(self.cursor(), "2:r2")
        # The same reports are not printed again.
        code, out, _ = self.run_watch({"": {"reports": [REPORT, comment], "next": "2:r2"}})
        self.assertEqual((code, out), (0, ""))

    def test_a_failed_read_fails_the_check_and_keeps_the_cursor(self):
        self.run_watch({"": {"reports": [], "next": "5:x"}})
        code, out, err = self.run_watch({"fail": True})
        self.assertEqual((code, out), (1, ""))
        self.assertIn("connection refused", err)
        self.assertEqual(self.cursor(), "5:x")


if __name__ == "__main__":
    unittest.main()

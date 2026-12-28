"""scripts/check-path-case.py: names a Mac would take for one."""
from __future__ import annotations

import importlib.util
import unittest
from pathlib import Path

SCRIPT = Path(__file__).resolve().parents[1] / "check-path-case.py"
spec = importlib.util.spec_from_file_location("check_path_case", SCRIPT)
check = importlib.util.module_from_spec(spec)
spec.loader.exec_module(check)


class PathCase(unittest.TestCase):
    def test_two_modules_an_import_cannot_tell_apart(self):
        self.assertEqual(check.collisions(["ui/x/Band.tsx", "ui/x/band.ts"]), [["ui/x/Band", "ui/x/band"]])
        self.assertEqual(check.collisions(["ui/Kit.tsx", "ui/kit/index.ts"]), [["ui/Kit", "ui/kit"]])

    def test_two_paths_equal_but_for_case(self):
        self.assertEqual(check.collisions(["a/README.md", "a/Readme.md"]), [["a/README.md", "a/Readme.md"]])
        self.assertEqual(check.collisions(["a/Docs/x.md", "a/docs/y.md"]), [["a/Docs", "a/docs"]])

    def test_names_that_stay_apart(self):
        # A page and its folder of files (no index: no import finds it by name), a module and its test, two languages.
        self.assertEqual(check.collisions([
            "s/Licenses.tsx", "s/licenses/licenses.json", "x/Band.tsx", "x/Band.test.tsx", "x/bandState.ts",
            "k/Host.kt", "k/host.md",
        ]), [])


if __name__ == "__main__":
    unittest.main()

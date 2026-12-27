"""The app never builds with a class it would draw without (scripts/nsh-strict.py), and the Mac's type sizes go over
the phones' table name for name (client/macos/scripts/mac-ui-config.py).

The last class runs the real NSH, so a release that words its warning or writes its bundle another way fails here
rather than passing everything. CI's client job requires it (MEWLA_REQUIRE_NSH=1); elsewhere it runs when NSH is there.
"""
from __future__ import annotations

import importlib.util
import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
STRICT = ROOT / "scripts" / "nsh-strict.py"
NSH = Path(os.environ.get("NSH") or Path(os.environ.get("NSH_HOME") or Path.home() / ".nsh") / "bin" / "nsh")


def load(name: str, path: Path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


mac = load("mac_ui_config", ROOT / "client" / "macos" / "scripts" / "mac-ui-config.py")

SIZES = {"body": [17, 1.4], "mac-row": [13, 1.3]}
THEME = {"cssVars": {"light": {"foreground": "#000"}, "dark": {"seal-ink": "#f00"}}}


def bundle(classes: str, sizes: dict = SIZES) -> str:
    """As NSH writes one: the setup call's table and theme as strings, then the app's code."""
    return f'e(`{json.dumps({"fontSize": sizes})}`,`{json.dumps(THEME, indent=2)}`,null);o([`text`,{{class:`{classes}`}}])'


class Gate(unittest.TestCase):
    def run_strict(self, command: str, written: dict[str, str], said: str = "", code: int = 0, env: dict | None = None):
        """nsh-strict over a stand-in NSH that says `said`, writes `written` under -o and exits `code`."""
        with tempfile.TemporaryDirectory() as work:
            fake = Path(work) / "nsh"
            fake.write_text(
                f"#!{sys.executable}\nimport pathlib, sys\n"
                "out = pathlib.Path(sys.argv[sys.argv.index('-o') + 1])\n"
                f"for name, text in {written!r}.items():\n"
                "    (out / name).parent.mkdir(parents=True, exist_ok=True)\n"
                "    (out / name).write_text(text)\n"
                f"sys.stderr.buffer.write({said.encode()!r})\nsys.exit({code})\n")
            fake.chmod(0o755)
            return subprocess.run([sys.executable, str(STRICT), str(fake), command, "-o", f"{work}/out"], env={**os.environ, **(env or {})}, capture_output=True, encoding="utf-8")

    def test_a_build_whose_classes_all_resolve_passes(self):
        classes = "text-body text-mac-row text-foreground hover:text-seal-ink text-center text-white text-xl text-[13px]"
        result = self.run_strict("build", {"bundle.js": bundle(classes) + ";s=`text-align: left`;p=[`text-decoration`]"})
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_nshs_warning_fails_the_build(self):
        result = self.run_strict("build", {"bundle.js": bundle("text-body")}, said="warn App.tsx:4:76: unknown class `rounded-huge`\n")
        self.assertEqual(result.returncode, 1)
        self.assertIn("unknown class `rounded-huge`", result.stderr)

    def test_a_size_the_table_lacks_fails_even_when_nsh_says_nothing(self):
        result = self.run_strict("build", {"bundle.js": bundle("text-mac-small min-h-[40px]")})
        self.assertEqual(result.returncode, 1)
        self.assertIn("text-mac-small ×1", result.stderr)

    def test_a_web_package_is_checked_in_its_app_bundle(self):
        result = self.run_strict("package", {"Mewla/app.0a1b.js": bundle("text-mac-small")})
        self.assertEqual(result.returncode, 1)
        self.assertIn("text-mac-small ×1", result.stderr)

    def test_a_build_with_nothing_to_check_or_no_table_fails(self):
        for written in ({}, {"bundle.js": "nothing of a setup call"}):
            self.assertEqual(self.run_strict("build", written).returncode, 1, written)

    def test_an_ascii_locale_does_not_stop_a_build_that_passes(self):
        # Xcode's script phases may have one, and NSH writes "✓".
        said = "\u2713 Bundled App.tsx\n"
        result = self.run_strict("build", {"bundle.js": bundle("text-body")}, said=said, env={"PYTHONIOENCODING": "ascii"})
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_nshs_own_failure_stays_its_own(self):
        self.assertEqual(self.run_strict("build", {}, code=3).returncode, 3)


class Gatekeeper(unittest.TestCase):
    """scripts/nsh-gate: the `nsh` that Gradle and Xcode's phase are handed."""

    def run_gate(self, *args: str):
        with tempfile.TemporaryDirectory() as work:
            fake = Path(work) / "nsh"
            fake.write_text(f"#!{sys.executable}\nimport sys\nprint('real nsh', *sys.argv[1:])\n"
                            "sys.stdout.write('warn App.tsx:1:1: unknown class `x`\\n')\n")
            fake.chmod(0o755)
            return subprocess.run([str(ROOT / "scripts" / "nsh-gate"), *args], env={**os.environ, "NSH_REAL": str(fake)}, capture_output=True, text=True)

    def test_a_build_goes_through_the_gate(self):
        result = self.run_gate("build", "--release", "-o", "out", "ui")
        self.assertEqual(result.returncode, 1)
        self.assertIn("unknown class `x`", result.stderr)

    def test_every_other_command_is_nshs_own(self):
        for command in (["--version"], ["test", "a.test.ts"], ["publish", "client/ui"]):
            result = self.run_gate(*command)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn("real nsh " + " ".join(command), result.stdout)


class MacTable(unittest.TestCase):
    def test_density_overrides_the_sizes_it_names_and_leaves_the_rest(self):
        app = json.loads((ROOT / "client" / "ui" / "nsh.json").read_text(encoding="utf-8"))
        density = json.loads((ROOT / "client" / "macos" / "density.json").read_text(encoding="utf-8"))
        phone = dict(app["tailwind"]["fontSize"])
        sizes = mac.mac_config(app, density, "9.9.9")["tailwind"]["fontSize"]
        self.assertEqual(sizes, {**phone, **density["fontSize"]})
        self.assertEqual(app["version"], "9.9.9")

    def test_a_size_only_density_names_is_refused(self):
        with self.assertRaisesRegex(ValueError, "captoin"):
            mac.mac_config({"tailwind": {"fontSize": {"caption": [13, 1]}}}, {"fontSize": {"captoin": [11, 1]}})


@unittest.skipUnless(NSH.is_file() or os.environ.get("MEWLA_REQUIRE_NSH"), "NSH is not installed")
class RealNsh(unittest.TestCase):
    def build(self, source: str):
        with tempfile.TemporaryDirectory() as app:
            Path(app, "App.tsx").write_text(f'import {{ mount, Text }} from "nsh";\n{source}\n')
            Path(app, "nsh.json").write_text(json.dumps({"name": "t", "id": "com.example.t", "tailwind": {"fontSize": {"body": [17, 1.4]}}}))
            return subprocess.run([sys.executable, str(STRICT), str(NSH), "build", "--release", "-o", f"{app}/out", app], capture_output=True, text=True)

    def test_a_known_class_builds(self):
        result = self.build('mount(() => <Text class="text-body">a</Text>);')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_an_unknown_class_in_place_fails(self):
        result = self.build('mount(() => <Text class="text-body rounded-huge">a</Text>);')
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn("rounded-huge", result.stderr)

    def test_an_unknown_size_held_in_a_constant_fails(self):
        result = self.build('const ROW = "text-mac-row";\nmount(() => <Text class={ROW}>a</Text>);')
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn("text-mac-row", result.stderr)


if __name__ == "__main__":
    unittest.main()

#!/usr/bin/env python3
"""NSH for the app's builds, which must not draw without a class: nsh-strict.py <nsh> build|package [args...] -o <dir>.

NSH warns "unknown class `x`" and builds anyway, and its warning reads only class names written in a `class`
attribute: one held in a constant or a map passes it silently. So two things fail the run: that warning, and, after a
build, a `text-*` word in the bundle that is neither a type size of the table the bundle itself carries, nor a colour
of its theme, nor one of Tailwind's own. (The shipped Mac app drew six of its sizes at the default from 0.4.55 to
0.5.21: its packaging replaced the size table, and the build only warned.)

Xcode's build phase runs this with Apple's Python 3.9, and may give it an ASCII locale.
"""
from __future__ import annotations

import json
import re
import subprocess
import sys
from pathlib import Path

ANSI = re.compile(r"\x1b\[[0-9;]*m")
UNKNOWN = re.compile(r"unknown class `")
# A class word `text-x` (after any `hover:`-like prefix), never a CSS property (`text-align:`) or an attribute.
TEXT = re.compile(r"(?<![\w$./-])text-([a-z0-9]+(?:-[a-z0-9]+)*)(?![\w\[:=-])")
# Tailwind's own `text-*`: its size steps, alignment, wrapping and the colour words no theme names.
TAILWIND = {
    "xs", "sm", "base", "lg", "xl", "2xl", "3xl", "4xl", "5xl", "6xl", "7xl", "8xl", "9xl",
    "left", "center", "right", "justify", "start", "end",
    "wrap", "nowrap", "balance", "pretty", "ellipsis", "clip",
    "white", "black", "transparent", "current", "inherit",
}
# `text-*` words that are CSS properties, which the diagram and Markdown code names as strings.
CSS = {"align", "anchor", "decoration", "indent", "overflow", "rendering", "shadow", "transform"}


def bundle_header(text: str) -> tuple[dict, set[str], tuple[int, int]]:
    """The size table and the theme's colour names a bundle's setup call carries, and where that call's data lies."""
    start = re.search(r"\(`(?=\{\"(?:fontSize|tracking|shadow)\")", text)
    if not start:
        raise ValueError("no size table in the bundle's setup")
    decoder = json.JSONDecoder()
    config, end = decoder.raw_decode(text, start.end())
    theme, end = decoder.raw_decode(text, text.index("{", end))
    colours = {name for mode in ("light", "dark") for name in theme.get("cssVars", {}).get(mode, {})}
    return config.get("fontSize", {}), colours, (start.start(), end)


def unknown_sizes(bundle: Path) -> dict[str, int]:
    """The `text-*` words a bundle uses that resolve to nothing in it, with how often."""
    text = bundle.read_text(encoding="utf-8")
    table, colours, (first, last) = bundle_header(text)
    missing: dict[str, int] = {}
    for word in TEXT.findall(text[:first] + text[last:]):
        if word not in table and word not in colours and word not in TAILWIND and word not in CSS:
            missing[f"text-{word}"] = missing.get(f"text-{word}", 0) + 1
    return missing


def output_dir(args: list[str]) -> Path | None:
    for i, arg in enumerate(args):
        if arg in ("-o", "--out") and i + 1 < len(args):
            return Path(args[i + 1])
        if arg.startswith("--out="):
            return Path(arg.removeprefix("--out="))
    return None


def bundles(command: str, out: Path) -> list[Path]:
    """What the build wrote: `build`'s bundle.js, a web package's app.<hash>.js."""
    if command == "build":
        return [p for p in [out / "bundle.js"] if p.is_file()]
    return sorted(out.glob("*/app.*.js")) or sorted(out.glob("app.*.js"))


def main(argv: list[str]) -> int:
    if len(argv) < 2 or argv[1] not in ("build", "package"):
        print("usage: nsh-strict.py <nsh> build|package [args...] -o <dir>", file=sys.stderr)
        return 2
    command, out = argv[1], output_dir(argv[2:])
    if out is None:
        print("nsh-strict: pass -o <dir>, so what was built can be checked", file=sys.stderr)
        return 2
    for stream in (sys.stdout, sys.stderr):
        stream.reconfigure(encoding="utf-8", errors="replace")
    warned = []
    with subprocess.Popen(argv, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, encoding="utf-8", errors="replace") as run:
        for line in run.stdout:
            sys.stdout.write(line)
            if UNKNOWN.search(ANSI.sub("", line)):
                warned.append(ANSI.sub("", line).strip())
    sys.stdout.flush()
    if run.returncode:
        return run.returncode
    if warned:
        print("error: the app would draw without these classes:", *warned, sep="\n  ", file=sys.stderr)
        return 1
    built = bundles(command, out)
    if not built:
        print(f"error: nsh-strict found no bundle to check in {out}", file=sys.stderr)
        return 1
    for bundle in built:
        try:
            missing = unknown_sizes(bundle)
        except ValueError as error:
            print(f"error: nsh-strict cannot read {bundle}: {error}", file=sys.stderr)
            return 1
        if missing:
            found = ", ".join(f"{name} ×{count}" for name, count in sorted(missing.items()))
            print(f"error: {bundle.name} uses type sizes its table does not have: {found}", file=sys.stderr)
            return 1
        print(f"nsh-strict: {bundle.name} has every class it uses")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))

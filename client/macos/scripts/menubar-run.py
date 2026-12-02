#!/usr/bin/env python3
"""The menu bar cat with a blue dot, shown while Brain is on the person's screen (Screen in Quick Chat).

    python3 -I client/macos/scripts/menubar-run.py

Made from the generated still face (client/ui/mac/assets/menubar/quiet.svg, menubar.py) with the dot on its right:
a PNG at 2x per menu bar appearance, since a template image would lose the blue. Writes
client/ui/mac/assets/menubar-run/run-{light,dark}.png, outside menubar.py's folder, which it replaces whole.
"""
import pathlib
import re
import subprocess
import tempfile

ui = pathlib.Path(__file__).resolve().parents[2] / "ui" / "mac" / "assets"
face = (ui / "menubar" / "quiet.svg").read_text()
out = ui / "menubar-run"
out.mkdir(exist_ok=True)
inner = re.sub(r"^<svg[^>]*>|</svg>\s*$", "", face.strip())
for look, ink, blue in (("light", "#000", "#007AFF"), ("dark", "#fff", "#0A84FF")):
    svg = (
        '<svg xmlns="http://www.w3.org/2000/svg" width="30" height="20" viewBox="0 0 30 20">'
        + inner.replace('fill="#000"', f'fill="{ink}"')
        + f'<circle cx="26.5" cy="5" r="3" fill="{blue}"/></svg>'
    )
    with tempfile.NamedTemporaryFile("w", suffix=".svg") as source:
        source.write(svg)
        source.flush()
        subprocess.run(["rsvg-convert", "-z", "2", "-o", str(out / f"run-{look}.png"), source.name], check=True)
    print(out / f"run-{look}.png")

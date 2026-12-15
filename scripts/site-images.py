#!/usr/bin/env python3
"""Make the homepage's sized WebP variants in site/img/ from the artwork masters in site/landing/.

The masters stay where they are and stay the source of truth (the site never serves the heavy ones directly):
each picture is shipped at the sizes a screen actually shows it, as WebP at a tuned quality, so a 1x laptop
does not download the 2x file and nobody downloads the 2880 px meadow to see a 960 px crop of it.

    python3 scripts/site-images.py          # (re)write site/img/*.webp, print the size table
    python3 scripts/site-images.py --list   # only print the table of what is there

Needs Pillow with WebP. The product screenshots (site/shots, site/get, og images) are not touched here:
scripts/shots/manifest.py pins their bytes, and the Gallery enlarges the very same file.
"""

from __future__ import annotations

import sys
from pathlib import Path

from PIL import Image

ROOT = Path(__file__).resolve().parents[1]
SRC = ROOT / "site" / "landing"
OUT = ROOT / "site" / "img"

# name -> widths in CSS-pixel terms: the largest one is the master's own 2x file (or the display width x 2).
# The paper plane and meadow are chosen by width descriptors (srcset + sizes); everything else is a 1x/2x pair.
PLAN: dict[str, list[int]] = {
    "flight": [320, 530, 700, 1060],
    "home": [740, 1480],
    "session-light": [360, 720],
    "screen-light": [360, 720],
}
# The felt cats: Onlora stickers (project "Mewla · Five paper cats / Landing 1215") with the flat gray ground keyed
# out and the die-cut edge kept, saved as masters in site/landing/felt/. Each is a 1x/2x pair; one file serves light
# and dark because the white die-cut edge reads on both grounds.
FELT: dict[str, list[int]] = {
    "brain": [380, 760],
    "helper-check": [220, 440],
    "helper-read": [220, 440],
    "helper-build": [220, 440],
    "ex-research": [560, 1120],
    "ex-ops": [560, 1120],
    "ex-dates": [560, 1120],
    "ex-studio": [560, 1120],
    "ex-letters": [560, 1120],
    "takeover": [560, 1120],
    "moon": [460, 920],
    "call": [440, 880],
    "switch": [460, 920],
    "laptop": [300, 600],
}
QUALITY = 65  # the 2x sizes: below q65 the pen strokes of the grainy drawings start to fray
SMALL_QUALITY = 72  # downscaled sizes carry less grain per pixel and lose strokes sooner
ALPHA_QUALITY = 70  # lossy alpha is only used where the cut-out edge is soft; the measured score did not move


FELT_QUALITY = 84  # soft felt grain and stitching: the grainy-drawing floor above would fray the fuzz


def encode(name: str, width: int, quality: int) -> Path:
    felt = name in FELT
    image = Image.open((SRC / "felt" if felt else SRC) / f"{name}.webp")
    image.load()
    if image.width != width:
        height = round(image.height * width / image.width)
        image = image.resize((width, height), Image.LANCZOS)
    path = OUT / f"{name}-{width}.webp"
    image.save(path, "WEBP", quality=FELT_QUALITY if felt else quality, alpha_quality=92 if felt else ALPHA_QUALITY, method=6)
    return path


def fiber() -> Path:
    """The paper grain laid over every page (body:before in paper.css)."""
    image = Image.open(SRC / "fiber.png")
    path = OUT / "fiber.webp"
    image.save(path, "WEBP", quality=60, alpha_quality=90, method=6)
    return path


def main() -> int:
    OUT.mkdir(exist_ok=True)
    listing = "--list" in sys.argv
    rows: list[tuple[str, int, int]] = []
    for name, widths in {**PLAN, **FELT}.items():
        for width in widths:
            path = OUT / f"{name}-{width}.webp"
            if not listing:
                top = width == max(widths)
                path = encode(name, width, QUALITY if top else SMALL_QUALITY)
            rows.append((path.name, width, path.stat().st_size))
    if not listing:
        fiber()
    rows.append(("fiber.webp", 320, (OUT / "fiber.webp").stat().st_size))
    for name, width, size in rows:
        print(f"{name:<26}{width:>6} px {size / 1024:>8.1f} KB")
    print(f"{'total':<26}{'':>9}{sum(r[2] for r in rows) / 1024:>8.1f} KB")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

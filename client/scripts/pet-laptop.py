#!/usr/bin/env python3
"""Draws each pet at work behind a small laptop: `laptop.webp` and `laptop-still.webp` in client/ui/assets/pets/<id>/.

The pets pack has no such pose. This takes the pack's own awake frames (`delegating.webp`), frames them as the pack's
stills are (the cat's larger side at 90 %), puts one laptop in front of the paws, each pet's in its own place, and slows
them down: the cat looks at its screen, looks up now and then and blinks, once round in about four seconds. The app loops
it in the phone's header while something runs (ui/pets/PetSprite.tsx). It also writes the clip's numbers into
client/core/pets/manifest.json. Needs Pillow; run it again after a pet's `delegating` art changes:

  python3 client/scripts/pet-laptop.py
"""

import json
from pathlib import Path

from PIL import Image, ImageDraw, ImageSequence

ROOT = Path(__file__).resolve().parents[1]
ART = ROOT / "ui" / "assets" / "pets"
MANIFEST = ROOT / "core" / "pets" / "manifest.json"

# Frames of `delegating` in the order they show, with how long each stays (ms). Dango's half-closed eyes are a frame of
# their own; the others blink in one.
LOOK = [(0, 1500), (1, 800), (0, 900), (3, 130), (0, 780)]
DANGO = [(0, 1500), (1, 800), (0, 900), (2, 90), (3, 130), (2, 90), (0, 600)]

# The laptop's middle and its foot, as shares of the pet's box. Dango stands to the left; the others sit on their paws.
PLACE = {"p05": (0.35, 0.965), "p11": (0.545, 0.965), "p12": (0.535, 0.965), "p13": (0.535, 0.965), "p14": (0.535, 0.965), "p15": (0.565, 0.965)}
# Bit is drawn in pixels, and so is its laptop: this many to the box.
PIXELS = {"p13": 64}

WIDTH, HEIGHT = 0.56, 0.335
LID, LIGHT, BASE, LINE = "#5B7FA6", "#EAF2FA", "#DCE4EC", "#2B1D18"


def laptop(size: int, pixels: int | None) -> Image.Image:
    """The laptop from behind on a `size` square canvas, its foot's middle at the canvas's middle: lid, light, base."""
    over = 1 if pixels else 8
    side = pixels or size * over
    image = Image.new("RGBA", (side, side), (0, 0, 0, 0))
    draw = ImageDraw.Draw(image)
    line = 1 if pixels else round(side * 0.022)
    mid, foot = side / 2, side / 2
    box = lambda l, t, r, b: tuple(round(v) for v in (mid + l * side, foot + t * side, mid + r * side - 1, foot + b * side - 1))
    w, h, base = WIDTH / 2, HEIGHT, 0.078
    draw.rounded_rectangle(box(-w * 0.8, -h, w * 0.8, -base * 0.6), 0 if pixels else side * 0.05, LID, LINE, line)
    dot = 0.04 if not pixels else 1.5 / side
    draw.ellipse(box(-dot, -h * 0.56 - dot, dot, -h * 0.56 + dot), LIGHT) if not pixels else draw.rectangle(box(-dot, -h * 0.6 - dot, dot, -h * 0.6 + dot), LIGHT)
    draw.rounded_rectangle(box(-w, -base - (1 / side if pixels else 0), w, 0), 0 if pixels else side * 0.03, BASE, LINE, line)
    return image.resize((size, size), Image.NEAREST if pixels else Image.LANCZOS)


def solid(image: Image.Image) -> tuple[int, int, int, int]:
    return image.getchannel("A").point(lambda a: 255 if a > 20 else 0).getbbox()


def main() -> None:
    manifest = json.loads(MANIFEST.read_text())
    for pet, (x, foot) in PLACE.items():
        folder = ART / pet
        frames = [frame.convert("RGBA").copy() for frame in ImageSequence.Iterator(Image.open(folder / "delegating.webp"))]
        still = Image.open(folder / "delegating-still.webp").convert("RGBA")
        size = still.width
        # The still is frame 0 cut tight: every frame moves with it, so the cat stands where its still does.
        a, b = solid(frames[0]), solid(still)
        k = (b[3] - b[1]) / (a[3] - a[1])
        dx, dy = (b[0] + b[2]) / 2 - k * (a[0] + a[2]) / 2, b[1] - k * a[1]
        prop = laptop(size, PIXELS.get(pet))
        at = (round(x * size - size / 2), round(foot * size - size / 2))

        def posed(index: int) -> Image.Image:
            cat = still.copy() if index == 0 else frames[index].transform((size, size), Image.AFFINE, (1 / k, 0, -dx / k, 0, 1 / k, -dy / k), Image.NEAREST if pet in PIXELS else Image.BICUBIC)
            front = Image.new("RGBA", (size, size), (0, 0, 0, 0))
            front.paste(prop, at)
            return Image.alpha_composite(cat, front)

        order = DANGO if pet == "p05" else LOOK
        images, delays = [posed(index) for index, _ in order], [ms for _, ms in order]
        images[0].save(folder / "laptop.webp", save_all=True, append_images=images[1:], duration=delays, loop=0, quality=86, alpha_quality=90, method=6)
        images[0].save(folder / "laptop-still.webp", quality=90, alpha_quality=95, method=6)
        entry = manifest["pets"][pet]
        entry["clips"]["laptop"] = {"size": size, "frames": len(order), "delays_ms": delays, "total_ms": sum(delays), "loop": True, "bleed": 0}
        entry["stills"]["laptop"] = {"size": size, "from_frame": 0}
    text = MANIFEST.read_text()
    MANIFEST.write_text(json.dumps(manifest, indent=1, ensure_ascii=False) + ("\n" if text.endswith("\n") else ""))


if __name__ == "__main__":
    main()

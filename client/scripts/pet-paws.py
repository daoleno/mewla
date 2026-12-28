#!/usr/bin/env python3
"""Cuts each pet's paws out of its nap (`idle-still.webp`) into `paws.webp`, on the same canvas.

The cat lies on the edge of Brain's message box (ui/home/BoxCat.tsx): its body ends at the edge, its paws hang over it. It
also draws the small newspaper it holds, `ui/assets/pets/news.webp`. Needs Pillow; run it again after a pet's nap changes:

  python3 client/scripts/pet-paws.py
"""

from pathlib import Path

from PIL import Image, ImageDraw

ART = Path(__file__).resolve().parents[1] / "ui" / "assets" / "pets"
# Each paw's middle and half size, as shares of the picture.
PAWS = {
    "p05": [(0.262, 0.838, 0.062, 0.064), (0.350, 0.845, 0.054, 0.064)],
    "p11": [(0.315, 0.845, 0.087, 0.070), (0.455, 0.850, 0.068, 0.070)],
    "p12": [(0.250, 0.855, 0.082, 0.070), (0.362, 0.865, 0.060, 0.074)],
    "p13": [(0.263, 0.868, 0.064, 0.058), (0.401, 0.868, 0.066, 0.058)],
    "p14": [(0.355, 0.852, 0.080, 0.064)],
    "p15": [(0.280, 0.855, 0.085, 0.072), (0.430, 0.858, 0.072, 0.072)],
}
PIXELS = {"p13"}
INK, PAPER = "#131416", "#FFFFFF"


def paws(pet: str) -> None:
    cat = Image.open(ART / pet / "idle-still.webp").convert("RGBA")
    side, over = cat.width, 4
    mask = Image.new("L", (side * over, side * over), 0)
    draw = ImageDraw.Draw(mask)
    for x, y, rx, ry in PAWS[pet]:
        box = [v * side * over for v in (x - rx, y - ry, x + rx, y + ry)]
        draw.rounded_rectangle(box, 0 if pet in PIXELS else rx * side * over * 0.9, 255)
    mask = mask.resize(cat.size, Image.LANCZOS)
    out = Image.new("RGBA", cat.size, (0, 0, 0, 0))
    out.paste(cat, (0, 0), Image.composite(cat.getchannel("A"), Image.new("L", cat.size, 0), mask))
    if pet == "p14":  # Its other paw lies on its tail: the same one again beside it.
        one = out.copy()
        out.paste(one, (round(0.15 * side), round(0.004 * side)), one)
    out.save(ART / pet / "paws.webp", quality=92, alpha_quality=95, method=6)


def news() -> None:
    """27 x 21, at four times its size."""
    k, over = 4, 4
    s = k * over
    image = Image.new("RGBA", (27 * s, 21 * s), (0, 0, 0, 0))
    draw = ImageDraw.Draw(image)
    draw.rounded_rectangle((0.5 * s, 0.5 * s, 26.5 * s, 20.5 * s), 1.2 * s, PAPER, INK, round(1.5 * s))
    line = lambda x0, x1, y, w: draw.rounded_rectangle((x0 * s, (y - w / 2) * s, x1 * s, (y + w / 2) * s), w * s / 2, INK)
    line(4, 15.6, 5.2, 2.3)
    for y in (9.6, 13, 16.4):
        line(4, 9.4, y, 1.2)
        line(11.4, 15.8, y, 1.2)
    draw.rectangle((18.4 * s, 4.4 * s, 23 * s, 12.4 * s), INK)
    image.resize((27 * k, 21 * k), Image.LANCZOS).save(ART / "news.webp", quality=92, alpha_quality=95, method=6)


if __name__ == "__main__":
    for pet in PAWS:
        paws(pet)
    news()

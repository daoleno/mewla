"""The craft gate's pictures (client/scripts/craft-gate.sh): mock | build pairs and a diff against a baseline run.

    python3 -I craft-gate.py SHOTS MOCKS OUT [BASELINE]

SHOTS holds <scene>.<size>.png from scripts/shots/craft.js. MOCKS holds the soft-final mock at 1x as <scene>.<size>.jpg,
only where the mock drew that scene. OUT gets pairs.jpg (each mock beside its build), diffs/<name>.png (the build with
the changed pixels in red, for each image that moved against BASELINE) and report.md. It never fails on a difference.
"""
import pathlib
import sys

from PIL import Image, ImageChops, ImageDraw

THRESHOLD = 0.001  # share of pixels that must change before an image counts as moved
CHANNEL = 24  # a pixel counts as changed when a channel moves more than this


def label(image: Image.Image, text: str) -> Image.Image:
    framed = Image.new("RGB", (image.width, image.height + 28), "white")
    framed.paste(image, (0, 28))
    ImageDraw.Draw(framed).text((8, 8), text, fill="black")
    return framed


def pairs(shots: pathlib.Path, mocks: pathlib.Path, out: pathlib.Path) -> list[str]:
    rows, names = [], []
    for mock_path in sorted(mocks.glob("*.jpg")):
        name = mock_path.stem
        build_path = shots / f"{name}.png"
        if not build_path.exists():
            continue
        mock = Image.open(mock_path).convert("RGB")
        build = Image.open(build_path).convert("RGB")
        build = build.resize((mock.width, round(build.height * mock.width / build.width)))
        height = max(mock.height, build.height) + 28
        row = Image.new("RGB", (mock.width * 2 + 16, height), "white")
        row.paste(label(mock, f"{name}  mock"), (0, 0))
        row.paste(label(build, f"{name}  build"), (mock.width + 16, 0))
        rows.append(row)
        names.append(name)
    if rows:
        width = max(r.width for r in rows)
        sheet = Image.new("RGB", (width, sum(r.height + 24 for r in rows)), (230, 230, 230))
        y = 0
        for r in rows:
            sheet.paste(r, (0, y))
            y += r.height + 24
        sheet.save(out / "pairs.jpg", quality=80)
    return names


def moved(build: Image.Image, base: Image.Image) -> tuple[float, Image.Image | None]:
    if build.size != base.size:
        return 1.0, None
    delta = ImageChops.difference(build, base).convert("L").point(lambda v: 255 if v > CHANNEL else 0)
    share = 1 - delta.histogram()[0] / (build.width * build.height)
    if share <= THRESHOLD:
        return share, None
    marked = build.copy()
    marked.paste(Image.new("RGB", build.size, (230, 30, 30)), mask=delta)
    return share, marked


def main() -> int:
    shots, mocks, out = (pathlib.Path(a) for a in sys.argv[1:4])
    base = pathlib.Path(sys.argv[4]) if len(sys.argv) > 4 else None
    out.mkdir(parents=True, exist_ok=True)
    lines = ["# Craft gate", ""]
    paired = pairs(shots, mocks, out)
    lines.append(f"Pairs (mock | build): {len(paired)} in pairs.jpg: {', '.join(paired)}")
    lines.append("")
    if base and base.is_dir():
        (out / "diffs").mkdir(exist_ok=True)
        changed, new = [], []
        for path in sorted(shots.glob("*.png")):
            old = base / path.name
            if not old.exists():
                new.append(path.name)
                continue
            share, marked = moved(Image.open(path).convert("RGB"), Image.open(old).convert("RGB"))
            if share > THRESHOLD:
                changed.append((path.name, share))
                if marked is not None:
                    marked.save(out / "diffs" / path.name)
        lines.append(f"Against the baseline: {len(changed)} moved, {len(new)} new.")
        lines += [f"- {name}: {share:.2%} of pixels" for name, share in changed]
        lines += [f"- {name}: new" for name in new]
    else:
        lines.append("No baseline: this run is the first.")
    (out / "report.md").write_text("\n".join(lines) + "\n")
    print("\n".join(lines))
    return 0


if __name__ == "__main__":
    sys.exit(main())

#!/usr/bin/env python3
"""Cut the recorded frames (client/scripts/shots/landing-live.mjs) to the landing page's pictures.

  scripts/site-live-reply.py FRAMES_DIR light|dark

writes site/shots/live-<scheme>.webp (the reply typing out, looping, held a beat at the start and 4 s at the end) and
site/shots/home-<scheme>.webp (the last frame: the finished reply, what shows without motion and before the
animation loads). Frames are 720x1557 like the page's other screens.
"""
import json, pathlib, sys
from PIL import Image, ImageChops

W, H = 720, 1557
MIN_GAP_MS, START_AFTER_MS, START_HOLD_MS, END_HOLD_MS = 85, 2000, 900, 4000

def main(src: pathlib.Path, scheme: str) -> None:
    log = json.loads((src / "log.json").read_text())
    shots = pathlib.Path(__file__).resolve().parent.parent / "site" / "shots"
    first = next(i for i, e in enumerate(log) if e["t"] >= START_AFTER_MS)  # the thread has settled at its end
    frames: list[tuple[Image.Image, int]] = []
    for e in log[first:]:
        if frames and e["t"] - frames[-1][1] < MIN_GAP_MS:
            continue
        im = Image.open(src / e["name"]).convert("RGB").resize((W, H), Image.LANCZOS)
        if frames and ImageChops.difference(im, frames[-1][0]).getbbox() is None:
            continue
        frames.append((im, e["t"]))
    # the recording's last screenshot is the finished reply, whatever the thinning kept
    last = Image.open(src / log[-1]["name"]).convert("RGB").resize((W, H), Image.LANCZOS)
    if ImageChops.difference(last, frames[-1][0]).getbbox() is not None:
        frames.append((last, log[-1]["t"]))
    durations = [max(40, frames[i + 1][1] - frames[i][1]) for i in range(len(frames) - 1)] + [END_HOLD_MS]
    durations[0] = max(durations[0], START_HOLD_MS)
    images = [f[0] for f in frames]
    images[0].save(shots / f"live-{scheme}.webp", save_all=True, append_images=images[1:], duration=durations, loop=0, quality=70, method=4)
    images[-1].save(shots / f"home-{scheme}.webp", quality=82, method=6)
    print(f"{len(frames)} frames, {sum(durations)} ms; live-{scheme}.webp {(shots / f'live-{scheme}.webp').stat().st_size} bytes")

if __name__ == "__main__":
    if len(sys.argv) != 3 or sys.argv[2] not in ("light", "dark"):
        sys.exit(__doc__)
    main(pathlib.Path(sys.argv[1]), sys.argv[2])

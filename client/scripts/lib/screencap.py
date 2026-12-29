#!/usr/bin/env python3
"""A screenshot that is going to be read: `screencap.py raw|png FILE` (ANDROID_SERIAL picks the device).

The emulator sometimes answers screencap with nothing ("Failed to find ColorBuffer"), which failed a release flow that
was looking for something in the picture. An empty or cut picture is taken again, briefly; after that the message says
that there was no picture, so it is not taken for something missing from the screen."""
import struct
import subprocess
import sys
import time

TRIES, PAUSE = 5, 0.5


def whole(kind, data):
    if kind == "png":
        return data.startswith(b"\x89PNG\r\n\x1a\n") and data.endswith(b"IEND\xaeB`\x82")
    if len(data) < 12:
        return False
    w, h = struct.unpack("<II", data[:8])
    return w > 0 and h > 0 and len(data) - w * h * 4 in (12, 16)  # RGBA after a header of 12 or 16 bytes


def main(kind, path):
    command = ["adb", "exec-out", "screencap"] + (["-p"] if kind == "png" else [])
    for attempt in range(TRIES):
        if attempt:
            time.sleep(PAUSE)
        shot = subprocess.run(command, stdout=subprocess.PIPE)
        if shot.returncode == 0 and whole(kind, shot.stdout):
            with open(path, "wb") as out:
                out.write(shot.stdout)
            return 0
    print(f"the emulator gave no picture: screencap was empty or cut {TRIES} times", file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main(*sys.argv[1:]))

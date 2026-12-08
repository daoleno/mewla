#!/usr/bin/env python3
"""Replace a Play store listing's phone screenshots and feature graphic (Play Developer API v3, google-api-python-client).

One edit: for the language, delete all phoneScreenshots and the featureGraphic, upload the new ones (screenshots in
the order given), then commit (Play sends the change for review when the app needs it). Nothing else in the listing is
touched. On any failure the edit is deleted. Afterwards a fresh read-only edit lists both image types back and checks
each one's sha256 against the files; that edit is deleted.

  scripts/google-play-listing-images.py --package ai.mewla --service-account key.json \\
    --feature docs/internal/play-listing/feature-1024x500.png docs/internal/play-listing/phone-*.png
  --dry-run: check the files and print the plan, no network. --validate-only: upload, validate, discard the edit.
"""

from __future__ import annotations

import argparse
import hashlib
import pathlib
import struct
import sys

SCOPE = "https://www.googleapis.com/auth/androidpublisher"


def png_size(path: pathlib.Path) -> tuple[int, int, int]:
    head = path.read_bytes()[:33]
    if head[:8] != b"\x89PNG\r\n\x1a\n" or head[12:16] != b"IHDR":
        raise SystemExit(f"error: {path} is not a PNG")
    width, height = struct.unpack(">II", head[16:24])
    return width, height, head[25]  # colour type 2 = RGB, no alpha


def check(phones: list[pathlib.Path], feature: pathlib.Path) -> None:
    if not 2 <= len(phones) <= 8:
        raise SystemExit("error: Play takes 2 to 8 phone screenshots")
    for p in phones + [feature]:
        w, h, colour = png_size(p)
        if colour != 2:
            raise SystemExit(f"error: {p} has alpha or a palette (Play wants RGB)")
        if p.stat().st_size > 8 * 1024 * 1024:
            raise SystemExit(f"error: {p} is over 8 MB")
        if p == feature and (w, h) != (1024, 500):
            raise SystemExit(f"error: the feature graphic must be 1024x500, {p} is {w}x{h}")
        if p != feature and not (320 <= min(w, h) and max(w, h) <= 3840 and max(w, h) <= 2 * min(w, h)):
            raise SystemExit(f"error: {p} ({w}x{h}) is outside Play's screenshot sizes")


def sha256(path: pathlib.Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--package", required=True)
    parser.add_argument("--language", default="en-US")
    parser.add_argument("--service-account", type=pathlib.Path)
    parser.add_argument("--feature", type=pathlib.Path, required=True)
    parser.add_argument("phones", type=pathlib.Path, nargs="+")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--dry-run", action="store_true")
    mode.add_argument("--validate-only", action="store_true")
    args = parser.parse_args(argv)
    phones = sorted(args.phones, key=lambda p: p.name)
    check(phones, args.feature)
    want = {"phoneScreenshots": [sha256(p) for p in phones], "featureGraphic": [sha256(args.feature)]}
    print(f"{args.package} {args.language}: featureGraphic {args.feature.name}; phoneScreenshots " + ", ".join(p.name for p in phones))
    if args.dry_run:
        print("dry run: no request sent")
        return 0
    if not args.service_account:
        raise SystemExit("error: --service-account is required unless --dry-run")

    from google.oauth2 import service_account
    from googleapiclient.discovery import build
    from googleapiclient.http import MediaFileUpload

    creds = service_account.Credentials.from_service_account_file(str(args.service_account), scopes=[SCOPE])
    edits = build("androidpublisher", "v3", credentials=creds, cache_discovery=False).edits()
    pkg, lang = args.package, args.language

    edit = edits.insert(packageName=pkg, body={}).execute()["id"]
    try:
        for kind in ("phoneScreenshots", "featureGraphic"):
            gone = edits.images().deleteall(packageName=pkg, editId=edit, language=lang, imageType=kind).execute()
            print(f"deleted {len(gone.get('deleted', []))} {kind}")
        for kind, files in (("phoneScreenshots", phones), ("featureGraphic", [args.feature])):
            for f in files:
                media = MediaFileUpload(str(f), mimetype="image/png", resumable=False)
                image = edits.images().upload(packageName=pkg, editId=edit, language=lang, imageType=kind, media_body=media).execute()
                print(f"uploaded {kind} {f.name} -> {image.get('image', {}).get('id')}")
        if args.validate_only:
            edits.validate(packageName=pkg, editId=edit).execute()
            print("validated; discarding the edit")
            edits.delete(packageName=pkg, editId=edit).execute()
            return 0
        committed = edits.commit(packageName=pkg, editId=edit).execute()
        print(f"committed edit {committed.get('id')}")
    except Exception:
        try:
            edits.delete(packageName=pkg, editId=edit).execute()
        except Exception as cleanup:  # the edit may already be gone
            print(f"note: could not delete edit: {cleanup.__class__.__name__}", file=sys.stderr)
        raise

    check_edit = edits.insert(packageName=pkg, body={}).execute()["id"]
    try:
        ok = True
        for kind, hashes in want.items():
            images = edits.images().list(packageName=pkg, editId=check_edit, language=lang, imageType=kind).execute().get("images", [])
            got = [i.get("sha256") for i in images]
            print(f"listed {kind}: {len(images)}")
            for i in images:
                print(f"  {i.get('id')} sha256={i.get('sha256')} {i.get('url')}")
            if got != hashes:
                ok = False
                print(f"error: {kind} on Play differ from the files (want {hashes})", file=sys.stderr)
    finally:
        edits.delete(packageName=pkg, editId=check_edit).execute()
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())

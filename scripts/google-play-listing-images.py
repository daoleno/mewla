#!/usr/bin/env python3
"""Replace a Play store listing's words, phone and tablet screenshots and feature graphic (Play Developer API v3, google-api-python-client).

One edit: for the language, delete all phoneScreenshots, sevenInchScreenshots, tenInchScreenshots and the featureGraphic
that are given, upload the new ones (screenshots in the order of their file names), then commit (Play sends the change
for review when the app needs it). --short and --full, when given, replace the short and the full description in the
same edit. Nothing else in the listing is touched: not its title, icon or video. On any failure the edit is deleted.
While Google still reviews earlier changes the commit is refused and nothing changes: Google's default would cancel
that review and start it again. A listing in a language other than --language stops the run before a write: it would go on showing the old one there.
Afterwards a fresh read-only edit reads the words back and lists each image type and checks each one's sha256 against
the files; that edit is deleted. --seven and --ten are optional: a type that is not given is not touched.

  scripts/google-play-listing-images.py --package ai.mewla --service-account key.json \\
    --feature docs/internal/play-listing/feature-1024x500.png --phones docs/internal/play-listing/phone-*.png \\
    --seven docs/internal/play-listing/tablet7-*.png --ten docs/internal/play-listing/tablet10-*.png \\
    --short docs/internal/play-listing/short-description.txt --full docs/internal/play-listing/full-description.txt
  --dry-run: check the files and print the plan, no network. --validate-only: upload, validate, discard the edit.
  --read: print what Play has now in every language (words, pictures) and change nothing.
"""

from __future__ import annotations

import argparse
import hashlib
import pathlib
import re
import struct
import sys

SCOPE = "https://www.googleapis.com/auth/androidpublisher"
TEXT_LIMITS = {"shortDescription": 80, "fullDescription": 4000}
IMAGE_TYPES = ("icon", "featureGraphic", "phoneScreenshots", "sevenInchScreenshots", "tenInchScreenshots",
               "tvBanner", "tvScreenshots", "wearScreenshots")
# Play's page names no other store or phone.
OTHER_STORE = re.compile(r"iphone|ipad|\bios\b|app store|testflight|live activit", re.IGNORECASE)


def png_size(path: pathlib.Path) -> tuple[int, int, int]:
    head = path.read_bytes()[:33]
    if head[:8] != b"\x89PNG\r\n\x1a\n" or head[12:16] != b"IHDR":
        raise SystemExit(f"error: {path} is not a PNG")
    width, height = struct.unpack(">II", head[16:24])
    return width, height, head[25]  # colour type 2 = RGB, no alpha


def check_tablet(kind: str, files: list[pathlib.Path]) -> None:
    # Play: 4 to 8 tablet screenshots, 16:9 or 9:16, 1080 to 3840 px a side, JPEG or 24-bit PNG without alpha
    if not 4 <= len(files) <= 8:
        raise SystemExit(f"error: {kind} takes 4 to 8 screenshots, got {len(files)}")
    for p in files:
        w, h, colour = png_size(p)
        if colour != 2:
            raise SystemExit(f"error: {p} has alpha or a palette (Play wants RGB)")
        if p.stat().st_size > 8 * 1024 * 1024:
            raise SystemExit(f"error: {p} is over 8 MB")
        if w * 9 != h * 16 and h * 9 != w * 16:
            raise SystemExit(f"error: {p} ({w}x{h}) is not 16:9 or 9:16")
        if not (1080 <= min(w, h) and max(w, h) <= 3840):
            raise SystemExit(f"error: {p} ({w}x{h}) is outside 1080-3840 px a side")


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


def read_text(kind: str, path: pathlib.Path) -> str:
    text = path.read_text(encoding="utf-8").strip()
    if not 1 <= len(text) <= TEXT_LIMITS[kind]:
        raise SystemExit(f"error: {path} has {len(text)} characters, 1 to {TEXT_LIMITS[kind]} are allowed")
    if OTHER_STORE.search(text):
        raise SystemExit(f"error: {path} names another platform")
    return text


def only_language(listings: list[dict], language: str) -> None:
    others = sorted(row["language"] for row in listings if row["language"] != language)
    if others:
        raise SystemExit(f"error: Play also has a listing in {', '.join(others)}; nothing was changed")


def show(edits, package: str) -> None:
    """What Play has now, from an edit that is deleted."""
    edit = edits.insert(packageName=package, body={}).execute()["id"]
    try:
        for row in edits.listings().list(packageName=package, editId=edit).execute().get("listings", []):
            print(f"== {row['language']}: {row.get('title')}\nshort: {row.get('shortDescription')}\nfull:\n{row.get('fullDescription')}\nvideo: {row.get('video')}")
            for kind in IMAGE_TYPES:
                images = edits.images().list(packageName=package, editId=edit, language=row["language"], imageType=kind).execute()
                for image in images.get("images", []):
                    print(f"{kind}: sha256={image.get('sha256')} {image.get('url')}")
    finally:
        edits.delete(packageName=package, editId=edit).execute()


def sha256(path: pathlib.Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


def play(service_account_file: pathlib.Path):
    from google.oauth2 import service_account
    from googleapiclient.discovery import build

    creds = service_account.Credentials.from_service_account_file(str(service_account_file), scopes=[SCOPE])
    # static_discovery: the pinned client's own copy of the API is older than changesInReviewBehavior.
    return build("androidpublisher", "v3", credentials=creds, cache_discovery=False, static_discovery=False).edits()


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--package", required=True)
    parser.add_argument("--language", default="en-US")
    parser.add_argument("--service-account", type=pathlib.Path)
    parser.add_argument("--feature", type=pathlib.Path)
    parser.add_argument("--phones", type=pathlib.Path, nargs="+")
    parser.add_argument("--seven", type=pathlib.Path, nargs="+", help="7-inch tablet screenshots")
    parser.add_argument("--ten", type=pathlib.Path, nargs="+", help="10-inch tablet screenshots")
    parser.add_argument("--short", type=pathlib.Path, help="the short description's file")
    parser.add_argument("--full", type=pathlib.Path, help="the full description's file")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--read", action="store_true")
    mode.add_argument("--dry-run", action="store_true")
    mode.add_argument("--validate-only", action="store_true")
    args = parser.parse_args(argv)
    if args.read:
        if not args.service_account:
            raise SystemExit("error: --read needs --service-account")
        show(play(args.service_account), args.package)
        return 0
    if not args.feature or not args.phones:
        parser.error("--feature and --phones are required")
    texts = {kind: read_text(kind, path) for kind, path in
             (("shortDescription", args.short), ("fullDescription", args.full)) if path}
    phones = sorted(args.phones, key=lambda p: p.name)
    check(phones, args.feature)
    sets = {"phoneScreenshots": phones}
    for kind, given in (("sevenInchScreenshots", args.seven), ("tenInchScreenshots", args.ten)):
        if given:
            files = sorted(given, key=lambda p: p.name)
            check_tablet(kind, files)
            sets[kind] = files
    sets["featureGraphic"] = [args.feature]
    want = {kind: [sha256(p) for p in files] for kind, files in sets.items()}
    print(f"{args.package} {args.language}: " + "; ".join(f"{kind} " + ", ".join(p.name for p in files) for kind, files in sets.items())
          + "".join(f"; {kind} {len(text)} characters" for kind, text in texts.items()))
    if args.dry_run:
        print("dry run: no request sent")
        return 0
    if not args.service_account:
        raise SystemExit("error: --service-account is required unless --dry-run")

    from googleapiclient.http import MediaFileUpload

    edits = play(args.service_account)
    pkg, lang = args.package, args.language

    edit = edits.insert(packageName=pkg, body={}).execute()["id"]
    try:
        only_language(edits.listings().list(packageName=pkg, editId=edit).execute().get("listings", []), lang)
        if texts:
            edits.listings().patch(packageName=pkg, editId=edit, language=lang, body={"language": lang, **texts}).execute()
            print(f"wrote {', '.join(texts)}")
        for kind in sets:
            gone = edits.images().deleteall(packageName=pkg, editId=edit, language=lang, imageType=kind).execute()
            print(f"deleted {len(gone.get('deleted', []))} {kind}")
        for kind, files in sets.items():
            for f in files:
                media = MediaFileUpload(str(f), mimetype="image/png", resumable=False)
                image = edits.images().upload(packageName=pkg, editId=edit, language=lang, imageType=kind, media_body=media).execute()
                print(f"uploaded {kind} {f.name} -> {image.get('image', {}).get('id')}")
        if args.validate_only:
            edits.validate(packageName=pkg, editId=edit).execute()
            print("validated; discarding the edit")
            edits.delete(packageName=pkg, editId=edit).execute()
            return 0
        committed = edits.commit(packageName=pkg, editId=edit, changesInReviewBehavior="ERROR_IF_IN_REVIEW").execute()
        print(f"committed edit {committed.get('id')}")
    except (Exception, SystemExit):
        try:
            edits.delete(packageName=pkg, editId=edit).execute()
        except Exception as cleanup:  # the edit may already be gone
            print(f"note: could not delete edit: {cleanup.__class__.__name__}", file=sys.stderr)
        raise

    check_edit = edits.insert(packageName=pkg, body={}).execute()["id"]
    try:
        ok = True
        there = edits.listings().get(packageName=pkg, editId=check_edit, language=lang).execute()
        print(f"title: {there.get('title')}")
        for kind, text in texts.items():
            same = (there.get(kind) or "").strip() == text
            print(f"{kind}: {'as in the file' if same else 'DIFFERS'}")
            ok = ok and same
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

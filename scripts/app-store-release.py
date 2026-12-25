#!/usr/bin/env python3
"""The App Store version follows each stable release of Mewla by itself (ai.mewla).

Decided by plan() (no I/O), then applied:
- The newest published stable release whose production build App Store Connect has processed
  (VALID, not expired) is the next App Store version, with English "What's New" from
  release-notes/<version>.json, released automatically once Apple approves it. Its subtitle, texts and
  pictures are the repository's (docs/internal/app-store-listing), not the last version's.
- One version in review at a time. Nothing in review is ever withdrawn, and only its promotional text, which
  Apple does not review, is changed (it and the version on sale say what the repository says): newer releases
  wait, and when the review ends the newest one goes (the ones between are on sale inside it).
- A rejected version is held for a person: nothing is sent until someone runs --resubmit.

Each release has its own App Store build under its own version, beside TestFlight's build with the same number
(scripts/testflight-train.py). A TestFlight build of the open train is never sold: the store would then take no
version below that train again. Releases up to 0.5.16 have one build for both, under a train at or below the
release (0.5.3 is on sale as "0.5.0"); the build number and the app itself name the release.

ios-testflight-review.yml runs it (App Store Connect's webhook dispatches that workflow) and uploads
--output as the run's app-store-status artifact, which scripts/released.py reads. --watch prints the
stable lines Brain's Trigger compares: what is on sale, and what needs a person. --dry-run and
--watch only read. --resubmit, after the cause of a rejection is fixed, puts the newest release into
the rejected version and sends it back. --hold (the repository variable MEWLA_APP_STORE_HOLD) makes
and fills the version but does not send it, for as long as something needs the account holder first.
"""

from __future__ import annotations

import argparse
import importlib.util
import json
import pathlib
import re
import struct
import subprocess
import sys
import time
import urllib.parse
from datetime import datetime, timezone
from typing import Any, Callable

HERE = pathlib.Path(__file__).resolve().parent


def _load(name: str, file: str) -> Any:
    spec = importlib.util.spec_from_file_location(name, HERE / file)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


queue = _load("tf_review_queue", "testflight-review-queue.py")
asc_upload = queue.asc_upload
sys.path.insert(0, str(HERE / "lib"))
import release_identity  # noqa: E402

# appVersionState (appStoreState on older records is mapped onto it).
DONE = frozenset({"READY_FOR_DISTRIBUTION", "REPLACED_WITH_NEW_VERSION"})
OLD_DONE = {"READY_FOR_SALE": "READY_FOR_DISTRIBUTION", "REMOVED_FROM_SALE": "REPLACED_WITH_NEW_VERSION",
            "DEVELOPER_REMOVED_FROM_SALE": "REPLACED_WITH_NEW_VERSION"}
DRAFT = "PREPARE_FOR_SUBMISSION"
# In a review submission that was never sent: send it as it is.
UNSENT = "READY_FOR_REVIEW"
# Apple or a person said no: a person decides what goes next.
HELD = frozenset({"REJECTED", "METADATA_REJECTED", "INVALID_BINARY", "DEVELOPER_REJECTED"})
# Everything else (waiting for or in review, approved and not on sale yet) is left alone.
SUBMISSION_BUSY = frozenset({"WAITING_FOR_REVIEW", "IN_REVIEW", "CANCELING", "COMPLETING"})
SUBMISSION_REJECTED = "UNRESOLVED_ISSUES"

NOTES_LIMIT = 1000
# App Review refuses a store text that names another mobile platform.
OTHER_STORE = re.compile(r"android|google play|\bapk\b", re.IGNORECASE)
FALLBACK_NOTES = "Bug fixes and improvements."
# The store's words and pictures, kept in the repository: {file: (App Store Connect's field, Apple's limit)}.
LISTING = HERE.parent / "docs/internal/app-store-listing"
LISTING_TEXTS = {"subtitle.txt": ("subtitle", 30), "promotional.txt": ("promotionalText", 170),
                 "keywords.txt": ("keywords", 100), "description.txt": ("description", 4000)}
LISTING_LOCALE = "en-US"
IPHONE_PICTURES = "APP_IPHONE_67"  # the 6.9" set, 1320x2868
EDITABLE_INFO = HELD | {DRAFT, UNSENT}
# The workflow and step that run this: a failed one is something a person has to see.
REVIEW_WORKFLOW = "ios-testflight-review.yml"
APP_STORE_STEP = "Send the newest stable release to the App Store"
HOLD_VARIABLE = "MEWLA_APP_STORE_HOLD"
# The reviewer's demo video. Apple carries a version's texts and pictures over to the next one, not this.
REVIEW_VIDEO = pathlib.Path(__file__).resolve().with_name("app-store") / "mewla-review-demo.mp4"
STORE_URL = "https://appstoreconnect.apple.com/apps/{app}/distribution/reviewsubmissions"


def parts(version: Any) -> tuple[int, int, int]:
    if not isinstance(version, str) or not re.match(r"^\d+(\.\d+){0,2}$", version):
        return (0, 0, 0)
    values = [int(p) for p in version.split(".")]
    return tuple(values + [0] * (3 - len(values)))  # type: ignore[return-value]


def number(row: dict[str, Any] | None) -> int:
    return queue.number(row) or 0 if row else 0


def release_of(build_number: Any) -> str | None:
    """The release a build number names (50399 is 0.5.3); None for one that names none."""
    n = queue.number({"build_number": build_number})
    try:
        return release_identity.version_of_code(n) if n else None
    except release_identity.IdentityError:
        return None


def for_store(build: dict[str, Any]) -> bool:
    """A build the App Store may sell: its version is not above its release, as TestFlight's open train is."""
    release = release_of(build.get("build_number"))
    return release is not None and parts(build.get("train")) <= parts(release_identity.marketing_version(release))


def plan(versions: list[dict[str, Any]], builds: list[dict[str, Any]], releases: set[str],
         submissions: list[str] = (), resubmit: bool = False) -> dict[str, Any]:
    """What the App Store should do now.

    versions: the app's iOS App Store versions (version, state, build_number, id). builds: its builds
    (build_number, train, processing, expired, id). releases: the published stable versions.
    submissions: the states of its review submissions.

    action: idle (nothing newer), wait, hold (rejected), submit, or send (a submission never sent).
    """
    sold = [v for v in versions if v["state"] in DONE]
    on_sale = max((v for v in sold if v["state"] == "READY_FOR_DISTRIBUTION"),
                  key=lambda v: parts(v["version"]), default=None)
    floor_version = max((parts(v["version"]) for v in sold), default=(0, 0, 0))
    floor_build = max((number(v) for v in sold), default=0)
    current = max((v for v in versions if v["state"] not in DONE),
                  key=lambda v: parts(v["version"]), default=None)

    def stable(build: dict[str, Any]) -> bool:
        release = release_of(build.get("build_number"))
        return (build.get("expired") is False and release in releases and "-" not in release
                and number(build) > floor_build and for_store(build))

    newer = sorted((b for b in builds if stable(b)), key=number, reverse=True)
    newest = next((b for b in newer if b["processing"] == "VALID" and parts(b["train"]) > floor_version), None)
    processing = next((b for b in newer if b["processing"] == "PROCESSING" and number(b) > number(newest)), None)
    # Newer than anything on sale, yet under a version the store already has: it can never be one.
    stranded = next((b for b in newer if b["processing"] == "VALID" and parts(b["train"]) <= floor_version
                     and number(b) > number(newest)), None)
    decided: dict[str, Any] = {"on_sale": on_sale, "current": current, "build": newest, "waiting": None,
                               "stranded": stranded}

    def answer(action: str, reason: str) -> dict[str, Any]:
        behind = newest if newest is not None and number(newest) > max(number(current), floor_build) else None
        return {**decided, "action": action, "reason": reason,
                "waiting": behind if action in ("wait", "hold") else None}

    state = current["state"] if current else None
    rejected = state in HELD or SUBMISSION_REJECTED in submissions
    if any(s in SUBMISSION_BUSY for s in submissions):
        return answer("wait", "a review submission is with Apple")
    if rejected and not resubmit:
        return answer("hold", f"{state or SUBMISSION_REJECTED}: a person decides (--resubmit once it is fixed)")
    if state == UNSENT:
        return answer("send", "the version is in a review submission that was never sent")
    if state is not None and state != DRAFT and not (rejected and resubmit):
        return answer("wait", f"the version is {state}")
    if processing is not None:
        return answer("wait", f"release {release_of(processing['build_number'])} is still processing")
    if newest is None:
        return answer("idle", "no newer stable release has a processed build")
    return answer("submit", "resubmit after the rejection" if rejected else "nothing is in review")


def bullets(notes: dict[str, Any], kind: str) -> list[str]:
    if kind == "highlights":
        return [f"• {h['title']}: {h['line']}" for h in notes.get("highlights", [])
                if not h.get("platforms") or "ios" in h["platforms"]]
    return [f"• {fix}" for fix in notes.get("fixes", [])]


def whats_new(notes_dir: pathlib.Path, after: str | None, upto: str) -> str:
    """English "What's New": the release's own notes, then what the releases since `after` (the one on sale)
    brought, highlights before fixes, newest first; whole lines, at most NOTES_LIMIT characters."""
    found = []
    for path in notes_dir.glob("*.json"):
        version = path.stem
        if parts(version) != (0, 0, 0) and parts(after) < parts(version) <= parts(upto):
            found.append((parts(version), json.loads(path.read_text(encoding="utf-8"))))
    found = [notes for _, notes in sorted(found, key=lambda item: item[0], reverse=True)]
    lines: list[str] = []
    if found:
        lines += bullets(found[0], "highlights") + bullets(found[0], "fixes")
        for kind in ("highlights", "fixes"):
            lines += [line for notes in found[1:] for line in bullets(notes, kind)]
    kept: list[str] = []
    for line in lines:
        if OTHER_STORE.search(line) or line in kept:
            continue
        if len("\n".join(kept + [line])) > NOTES_LIMIT:
            break
        kept.append(line)
    return "\n".join(kept) or FALLBACK_NOTES


# --- App Store Connect -------------------------------------------------------------------------


def related(item: dict[str, Any], name: str) -> str | None:
    return (((item.get("relationships") or {}).get(name) or {}).get("data") or {}).get("id")


def check_app(client: Any, app_id: str) -> None:
    """Only Mewla's own app: never the Preview record on the friend's team."""
    bundle = client.api_request("GET", f"/apps/{app_id}")["data"]["attributes"].get("bundleId")
    if bundle != release_identity.PACKAGE:
        raise RuntimeError(f"app {app_id} is {bundle!r}, not {release_identity.PACKAGE}; refusing")


def store_versions(client: Any, app_id: str) -> list[dict[str, Any]]:
    query = urllib.parse.urlencode({"filter[platform]": "IOS", "limit": "50", "include": "build",
                                    "fields[builds]": "version"})
    document = client.api_request("GET", f"/apps/{app_id}/appStoreVersions?{query}")
    builds = {i["id"]: i.get("attributes", {}) for i in document.get("included", []) if i.get("type") == "builds"}
    rows = []
    for item in document.get("data", []):
        attributes = item["attributes"]
        old = attributes.get("appStoreState")
        build = builds.get(related(item, "build"), {})
        rows.append({"id": item["id"], "version": attributes.get("versionString"),
                     "state": attributes.get("appVersionState") or OLD_DONE.get(old, old),
                     "copyright": attributes.get("copyright"), "build_id": related(item, "build"),
                     "build_number": build.get("version")})
    return rows


def app_builds(client: Any, app_id: str) -> list[dict[str, Any]]:
    query = urllib.parse.urlencode({"filter[app]": app_id, "sort": "-uploadedDate", "limit": "200",
                                    "include": "preReleaseVersion",
                                    "fields[builds]": "version,expired,processingState,preReleaseVersion",
                                    "fields[preReleaseVersions]": "version"})
    document = client.api_request("GET", f"/builds?{query}")
    trains = {i["id"]: i.get("attributes", {}).get("version") for i in document.get("included", [])
              if i.get("type") == "preReleaseVersions"}
    return [{"id": b["id"], "build_number": b["attributes"].get("version"),
             "processing": b["attributes"].get("processingState"), "expired": b["attributes"].get("expired"),
             "train": trains.get(related(b, "preReleaseVersion"))}
            for b in document.get("data", [])]


def review_submissions(client: Any, app_id: str) -> list[dict[str, Any]]:
    query = urllib.parse.urlencode({"filter[app]": app_id, "filter[platform]": "IOS", "limit": "200"})
    return [{"id": s["id"], "state": s["attributes"].get("state")}
            for s in client.api_request("GET", f"/reviewSubmissions?{query}").get("data", [])]


def submission_items(client: Any, submission_id: str) -> list[dict[str, Any]]:
    return client.api_request("GET", f"/reviewSubmissions/{submission_id}/items?limit=50").get("data", [])


def data(kind: str, identifier: str | None = None, attributes: dict[str, Any] | None = None,
         **relationships: tuple[str, str]) -> dict[str, Any]:
    body: dict[str, Any] = {"type": kind}
    if identifier:
        body["id"] = identifier
    if attributes is not None:
        body["attributes"] = attributes
    if relationships:
        body["relationships"] = {name: {"data": {"type": t, "id": i}} for name, (t, i) in relationships.items()}
    return {"data": body}


def optional(client: Any, path: str) -> Any:
    try:
        return client.api_request("GET", path).get("data")
    except asc_upload.AppStoreConnectHTTPError as exc:
        if exc.status == 404:
            return None
        raise


def attach_video(client: Any, version_id: str, video: pathlib.Path) -> None:
    """Give the version's review details the demo video, when they have none that arrived."""
    detail = optional(client, f"/appStoreVersions/{version_id}/appStoreReviewDetail")
    if not detail or not video.is_file():
        return
    attached = client.api_request("GET", f"/appStoreReviewDetails/{detail['id']}/appStoreReviewAttachments").get("data", [])
    state = lambda item: ((item.get("attributes") or {}).get("assetDeliveryState") or {}).get("state")
    if any(state(item) in ("UPLOAD_COMPLETE", "COMPLETE") for item in attached):
        return
    for item in attached:  # what an upload that broke off left behind
        client.api_request("DELETE", f"/appStoreReviewAttachments/{item['id']}")
    size = video.stat().st_size
    reserved = client.api_request("POST", "/appStoreReviewAttachments", data(
        "appStoreReviewAttachments", attributes={"fileName": video.name, "fileSize": size},
        appStoreReviewDetail=("appStoreReviewDetails", detail["id"])))["data"]
    for operation in asc_upload.validate_operations(reserved["attributes"].get("uploadOperations", []), size):
        client.upload_part(operation, video)
    client.api_request("PATCH", f"/appStoreReviewAttachments/{reserved['id']}", data(
        "appStoreReviewAttachments", reserved["id"],
        {"uploaded": True, "sourceFileChecksum": asc_upload.md5_file(video)}))


def video_seconds(video: pathlib.Path) -> int:
    """An .mp4's length, from its movie header (version 0, which every short file has)."""
    content = video.read_bytes()
    at = content.index(b"mvhd") + 4
    if content[at] != 0:
        raise ValueError(f"{video.name}: a movie header this does not read")
    scale, length = struct.unpack(">II", content[at + 12:at + 20])
    return round(length / scale)


def name_video_length(client: Any, version_id: str, video: pathlib.Path) -> None:
    """The review note carries over from the version before and names the video's length ("Attached video (41 s, …"):
    it says the length of the video this version has. The rest of the note is never written here."""
    detail = optional(client, f"/appStoreVersions/{version_id}/appStoreReviewDetail")
    if not detail or not video.is_file():
        return
    note = detail["attributes"].get("notes") or ""
    right = re.sub(r"(?<=Attached video \()\d+(?= s\b)", str(video_seconds(video)), note, count=1)
    if right != note:
        client.api_request("PATCH", f"/appStoreReviewDetails/{detail['id']}",
                           data("appStoreReviewDetails", detail["id"], {"notes": right}))


def read_listing(directory: pathlib.Path) -> dict[str, Any] | None:
    """The App Store's words and pictures from the repository (docs/internal/app-store-listing), checked against Apple's
    limits before anything is sent; None when there is no such directory."""
    if not directory.is_dir():
        return None
    texts = {}
    for name, (field, limit) in LISTING_TEXTS.items():
        text = (directory / name).read_text(encoding="utf-8").strip()
        if not text or len(text) > limit:
            raise ValueError(f"{name}: {len(text)} characters, 1 to {limit} are allowed")
        if OTHER_STORE.search(text):
            raise ValueError(f"{name} names another mobile platform")
        texts[field] = text
    pictures = sorted(directory.glob("[0-9]-*.jpg"))
    if not 1 <= len(pictures) <= 10:
        raise ValueError(f"{len(pictures)} App Store pictures, 1 to 10 are allowed")
    return {"texts": texts, "pictures": pictures}


def put_subtitle(client: Any, app_id: str, subtitle: str) -> bool:
    """The subtitle belongs to the app's information, which has one editable copy while a version is being
    prepared. False while there is none."""
    for info in client.api_request("GET", f"/apps/{app_id}/appInfos?limit=10").get("data", []):
        attributes = info.get("attributes") or {}
        if (attributes.get("state") or attributes.get("appStoreState")) not in EDITABLE_INFO:
            continue
        for row in client.api_request("GET", f"/appInfos/{info['id']}/appInfoLocalizations").get("data", []):
            if row["attributes"].get("locale") == LISTING_LOCALE:
                if row["attributes"].get("subtitle") != subtitle:
                    client.api_request("PATCH", f"/appInfoLocalizations/{row['id']}",
                                       data("appInfoLocalizations", row["id"], {"subtitle": subtitle}))
                return True
    return False


def put_pictures(client: Any, localization_id: str, pictures: list[pathlib.Path]) -> None:
    """The version's iPhone pictures are exactly these, in this order. Left alone when they already are. Another iPhone
    size's set, copied from the last version, would go on showing the old ones there: Apple scales these instead."""
    sets = client.api_request(
        "GET", f"/appStoreVersionLocalizations/{localization_id}/appScreenshotSets?limit=50").get("data", [])
    for other in sets:
        kind = other["attributes"].get("screenshotDisplayType") or ""
        if kind.startswith("APP_IPHONE_") and kind != IPHONE_PICTURES:
            client.api_request("DELETE", f"/appScreenshotSets/{other['id']}")
    mine = next((s["id"] for s in sets if s["attributes"].get("screenshotDisplayType") == IPHONE_PICTURES), None)
    if mine is None:
        mine = client.api_request("POST", "/appScreenshotSets", data(
            "appScreenshotSets", attributes={"screenshotDisplayType": IPHONE_PICTURES},
            appStoreVersionLocalization=("appStoreVersionLocalizations", localization_id)))["data"]["id"]
    there = client.api_request("GET", f"/appScreenshotSets/{mine}/appScreenshots?limit=50").get("data", [])
    wanted = [asc_upload.md5_file(p) for p in pictures]
    arrived = [s["attributes"].get("sourceFileChecksum") for s in there
               if ((s["attributes"].get("assetDeliveryState") or {}).get("state")) in ("UPLOAD_COMPLETE", "COMPLETE")]
    if arrived == wanted and len(there) == len(wanted):
        return
    for old in there:
        client.api_request("DELETE", f"/appScreenshots/{old['id']}")
    placed = []
    for picture, checksum in zip(pictures, wanted):
        size = picture.stat().st_size
        reserved = client.api_request("POST", "/appScreenshots", data(
            "appScreenshots", attributes={"fileName": picture.name, "fileSize": size},
            appScreenshotSet=("appScreenshotSets", mine)))["data"]
        for operation in asc_upload.validate_operations(reserved["attributes"].get("uploadOperations", []), size):
            client.upload_part(operation, picture)
        client.api_request("PATCH", f"/appScreenshots/{reserved['id']}", data(
            "appScreenshots", reserved["id"], {"uploaded": True, "sourceFileChecksum": checksum}))
        placed.append({"type": "appScreenshots", "id": reserved["id"]})
    client.api_request("PATCH", f"/appScreenshotSets/{mine}/relationships/appScreenshots", {"data": placed})


def put_promotional(client: Any, versions: list[dict[str, Any] | None], text: str) -> list[str]:
    """The one text Apple lets change at any time, without a review: on the version on sale and on the one in review.
    What was done, or why not. Never an error: the next version carries the text anyway."""
    said = []
    for version in versions:
        if not version:
            continue
        name = f"{version['version']} ({version['state']})"
        try:
            rows = client.api_request("GET", f"/appStoreVersions/{version['id']}/appStoreVersionLocalizations").get("data", [])
            mine = next((row for row in rows if row["attributes"].get("locale") == LISTING_LOCALE), None)
            if mine and mine["attributes"].get("promotionalText") != text:
                client.api_request("PATCH", f"/appStoreVersionLocalizations/{mine['id']}",
                                   data("appStoreVersionLocalizations", mine["id"], {"promotionalText": text}))
                said.append(f"Promotional text of {name} is the repository's now")
        except asc_upload.AppStoreConnectHTTPError as exc:
            said.append(f"Promotional text of {name} was not taken: HTTP {exc.status}")
    return said


def put_listing(client: Any, app_id: str, version_id: str, listing: dict[str, Any],
                sleep: Callable[[float], None] = time.sleep) -> None:
    """The repository's words and pictures into the version being prepared, instead of the copies Apple made of the last one's.
    A new version's own rows can take a moment to appear."""
    texts = dict(listing["texts"])
    subtitle = texts.pop("subtitle")
    for attempt in range(4):
        if attempt:
            sleep(15)
        rows = client.api_request("GET", f"/appStoreVersions/{version_id}/appStoreVersionLocalizations").get("data", [])
        mine = next((row["id"] for row in rows if row["attributes"].get("locale") == LISTING_LOCALE), None)
        if mine and put_subtitle(client, app_id, subtitle):
            break
    else:
        raise RuntimeError(f"the version has no {LISTING_LOCALE} text or subtitle to edit, so its listing was not written")
    client.api_request("PATCH", f"/appStoreVersionLocalizations/{mine}",
                       data("appStoreVersionLocalizations", mine, texts))
    put_pictures(client, mine, listing["pictures"])


def missing_listing(client: Any, version_id: str, previous_id: str | None) -> list[str]:
    """What the version lacks that review needs. Apple copies these from the version before; a text or a
    picture that did not come over must not go to review empty."""
    missing = []
    localizations = client.api_request("GET", f"/appStoreVersions/{version_id}/appStoreVersionLocalizations").get("data", [])
    if not localizations:
        missing.append("localization")
    for localization in localizations:
        attributes = localization["attributes"]
        missing += [f"{attributes.get('locale')} {name}" for name in ("description", "keywords", "supportUrl", "whatsNew")
                    if not attributes.get(name)]
        document = client.api_request(
            "GET", f"/appStoreVersionLocalizations/{localization['id']}/appScreenshotSets?include=appScreenshots&limit=50")
        shots = [i for i in document.get("included", []) if i.get("type") == "appScreenshots"]
        if not shots or any(((s["attributes"].get("assetDeliveryState") or {}).get("state")) != "COMPLETE" for s in shots):
            missing.append(f"{attributes.get('locale')} screenshots")
    detail = optional(client, f"/appStoreVersions/{version_id}/appStoreReviewDetail")
    if not detail or not detail["attributes"].get("notes"):
        missing.append("review notes")
    elif previous_id:
        before = optional(client, f"/appStoreVersions/{previous_id}/appStoreReviewDetail")
        attached = before and client.api_request(
            "GET", f"/appStoreReviewDetails/{before['id']}/appStoreReviewAttachments").get("data")
        if attached and not client.api_request(
                "GET", f"/appStoreReviewDetails/{detail['id']}/appStoreReviewAttachments").get("data"):
            missing.append("review attachment (the demo video)")
    return missing


def send(client: Any, app_id: str, version_id: str) -> str:
    """Put the version into a review submission and send it; picks up one that was left unsent."""
    open_ones = [s for s in review_submissions(client, app_id) if s["state"] in (UNSENT, SUBMISSION_REJECTED)]
    if open_ones:
        submission = open_ones[0]["id"]
    else:
        submission = client.api_request("POST", "/reviewSubmissions", data(
            "reviewSubmissions", attributes={"platform": "IOS"}, app=("apps", app_id)))["data"]["id"]
    items = submission_items(client, submission)
    if not items:
        client.api_request("POST", "/reviewSubmissionItems", data(
            "reviewSubmissionItems", reviewSubmission=("reviewSubmissions", submission),
            appStoreVersion=("appStoreVersions", version_id)))
    for item in items:
        if item["attributes"].get("state") == "REJECTED":
            client.api_request("PATCH", f"/reviewSubmissionItems/{item['id']}",
                               data("reviewSubmissionItems", item["id"], {"resolved": True}))
    client.api_request("PATCH", f"/reviewSubmissions/{submission}",
                       data("reviewSubmissions", submission, {"submitted": True}))
    return submission


def submit(client: Any, app_id: str, decided: dict[str, Any], notes: str,
           sleep: Callable[[float], None] = time.sleep, held: bool = False,
           video: pathlib.Path = REVIEW_VIDEO, listing: dict[str, Any] | None = None) -> str:
    """Make the build the next App Store version and send it to review (unless held). Safe to run again
    after a failure: a draft version and an unsent submission are reused. Returns the version's id."""
    build, current, on_sale = decided["build"], decided["current"], decided["on_sale"]
    if not for_store(build):
        raise RuntimeError(f"build {build['build_number']} is TestFlight's ({build['train']}); refusing to sell it")
    attributes = {"versionString": build["train"], "releaseType": "AFTER_APPROVAL"}
    if current is None:
        copyright_line = (on_sale or {}).get("copyright")
        created = {**attributes, "platform": "IOS", **({"copyright": copyright_line} if copyright_line else {})}
        version_id = client.api_request("POST", "/appStoreVersions", data(
            "appStoreVersions", attributes=created, app=("apps", app_id)))["data"]["id"]
    else:
        version_id = current["id"]
        client.api_request("PATCH", f"/appStoreVersions/{version_id}",
                           data("appStoreVersions", version_id, attributes))
    client.api_request("PATCH", f"/appStoreVersions/{version_id}/relationships/build", data("builds", build["id"]))
    attached = optional(client, f"/appStoreVersions/{version_id}/build")
    if not attached or attached.get("id") != build["id"]:
        raise RuntimeError(f"version {build['train']} does not carry build {build['build_number']} after attaching it")
    for localization in client.api_request(
            "GET", f"/appStoreVersions/{version_id}/appStoreVersionLocalizations").get("data", []):
        client.api_request("PATCH", f"/appStoreVersionLocalizations/{localization['id']}",
                           data("appStoreVersionLocalizations", localization["id"], {"whatsNew": notes}))
    if listing:
        put_listing(client, app_id, version_id, listing, sleep)
    attach_video(client, version_id, video)
    name_video_length(client, version_id, video)
    # A new version's copies, and pictures just sent, can take a moment to appear.
    attempts = 12 if listing else 4
    for attempt in range(attempts):
        missing = missing_listing(client, version_id, (on_sale or {}).get("id"))
        if not missing:
            break
        if attempt == attempts - 1:
            raise RuntimeError(f"version {build['train']} is not sent: it lacks {', '.join(missing)}")
        sleep(15)
    if not held:
        send(client, app_id, version_id)
    return version_id


# --- GitHub ------------------------------------------------------------------------------------


def gh_api(path: str) -> Any:
    out = subprocess.run(["gh", "api", path], check=True, capture_output=True, text=True, timeout=60).stdout
    return json.loads(out)


def repo_variable(repo: str, name: str, api: Callable[[str], Any] = gh_api) -> str:
    """A repository variable's value; "" when it is not set."""
    rows = api(f"repos/{repo}/actions/variables?per_page=100").get("variables", [])
    return next((v.get("value", "") for v in rows if v.get("name") == name), "")


def published_releases(repo: str, api: Callable[[str], Any] = gh_api) -> set[str]:
    return {r["tag_name"].removeprefix("v") for r in api(f"repos/{repo}/releases?per_page=100")
            if not r["draft"] and not r["prerelease"] and re.match(r"^v\d+\.\d+\.\d+$", r["tag_name"])}


# --- What it says ------------------------------------------------------------------------------


def brief(row: dict[str, Any] | None, state: bool = False) -> dict[str, Any] | None:
    if row is None:
        return None
    out = {"version": row.get("version") or row.get("train"), "release": release_of(row.get("build_number")),
           "build_number": row.get("build_number")}
    if state:
        out["state"] = row.get("state")
    return out


def status_of(decided: dict[str, Any], now: float | None = None) -> dict[str, Any]:
    """The record released.py reads."""
    stamp = datetime.fromtimestamp(time.time() if now is None else now, timezone.utc)
    return {"checked_at": stamp.strftime("%Y-%m-%dT%H:%M:%SZ"), "on_sale": brief(decided["on_sale"]),
            "current": brief(decided["current"], state=True), "waiting": brief(decided["waiting"]),
            "action": decided["action"], "reason": decided["reason"]}


def named(row: dict[str, Any] | None) -> str:
    if not row:
        return "none"
    text = brief(row)
    return f"{text['release'] or '?'} (build {text['build_number'] or '?'}, App Store {text['version']})"


def markdown(decided: dict[str, Any], dry_run: bool, notes: str | None) -> str:
    current = decided["current"]
    lines = ["## App Store" + (" (dry run)" if dry_run else ""), "",
             f"- On sale: {named(decided['on_sale'])}",
             f"- Next version: {named(current) + ' ' + current['state'] if current else 'none'}"]
    if decided["waiting"]:
        lines.append(f"- Waiting for its turn: {named(decided['waiting'])}")
    if decided["stranded"]:
        lines.append(f"- Cannot be a version (the store already has its number): {named(decided['stranded'])}; "
                     "the next release carries it")
    if decided["action"] in ("submit", "send"):
        verb = ("would submit" if dry_run else "submitted") if decided["action"] == "submit" else (
            "would send" if dry_run else "sent")
        if decided.get("hold"):
            verb = "would prepare and not send" if dry_run else "prepared, not sent"
        lines.append(f"- {verb.capitalize()}: {named(decided['build'] if decided['action'] == 'submit' else current)} "
                     f"({'held by MEWLA_APP_STORE_HOLD: ' + decided['hold'] if decided.get('hold') else decided['reason']})")
    else:
        lines.append(f"- {decided['action'].capitalize()}: {decided['reason']}")
    lines += [f"- {line}" for line in decided.get("promotional", [])]
    if notes:
        lines += ["", "What's New:", "", notes]
    return "\n".join(lines) + "\n"


def last_send_failed(repo: str, api: Callable[[str], Any] = gh_api) -> bool:
    """Whether the newest run that reached the App Store step failed in it."""
    runs = api(f"repos/{repo}/actions/workflows/{REVIEW_WORKFLOW}/runs?status=completed&per_page=10")
    for run_ in runs.get("workflow_runs", []):
        for job in api(f"repos/{repo}/actions/runs/{run_['id']}/jobs").get("jobs", []):
            for step in job.get("steps", []):
                if step["name"] == APP_STORE_STEP and step.get("conclusion") in ("success", "failure"):
                    return step["conclusion"] == "failure"
    return False


def watch_lines(client: Any, app_id: str, decided: dict[str, Any], submissions: list[dict[str, Any]],
                send_failed: bool) -> list[str]:
    """Lines that change only when something happened that a person is told about: a new version on sale,
    a rejection, or a submission that failed. Stable otherwise, so Brain's Trigger stays quiet."""
    lines = [f"AppStore on sale {named(decided['on_sale'])}"]
    current = decided["current"]
    if decided["action"] == "hold":
        rejected = next((s for s in submissions if s["state"] == SUBMISSION_REJECTED), None)
        items = sorted({i["attributes"].get("state", "?") for i in submission_items(client, rejected["id"])}) if rejected else []
        lines.append(f"AppStore HELD {current['state'] if current else SUBMISSION_REJECTED} {named(current)}"
                     + (f"; submission {rejected['id']} {rejected['state']}, items {','.join(items) or '-'}" if rejected else "")
                     + f"; Apple's reason is not in its API: read it under App Review at {STORE_URL.format(app=app_id)}")
    if decided.get("hold"):
        lines.append(f"AppStore nothing is sent while MEWLA_APP_STORE_HOLD is set: {decided['hold']}")
    if send_failed:
        lines.append(f"AppStore the last submission attempt failed: see the newest {REVIEW_WORKFLOW} run")
    return lines


def run(client: Any, app_id: str, releases: set[str], notes_dir: pathlib.Path,
        dry_run: bool = False, resubmit: bool = False,
        sleep: Callable[[float], None] = time.sleep, hold: str = "",
        video: pathlib.Path = REVIEW_VIDEO, listing_dir: pathlib.Path = LISTING) -> tuple[dict[str, Any], str | None, list[dict[str, Any]]]:
    reader = queue.ReadOnly(client) if dry_run else client
    check_app(reader, app_id)
    submissions = review_submissions(reader, app_id)
    decided = plan(store_versions(reader, app_id), app_builds(reader, app_id), releases,
                   [s["state"] for s in submissions], resubmit)
    notes = None
    decided["hold"] = hold.strip()
    listing = None
    if decided["action"] == "submit":
        listing = read_listing(listing_dir)  # before the first write: a text too long stops here
        notes = whats_new(notes_dir, release_of((decided["on_sale"] or {}).get("build_number")),
                          release_of(decided["build"]["build_number"]))
    if not dry_run:
        if decided["action"] == "submit":
            submit(client, app_id, decided, notes, sleep, held=bool(decided["hold"]), video=video, listing=listing)
        elif decided["action"] == "send" and not decided["hold"]:
            send(client, app_id, decided["current"]["id"])
        if decided["action"] in ("wait", "idle") and listing_dir.is_dir():
            decided["promotional"] = put_promotional(
                client, [decided["on_sale"], decided["current"]], read_listing(listing_dir)["texts"]["promotionalText"])
    return decided, notes, submissions


def afterwards(decided: dict[str, Any]) -> dict[str, Any]:
    """The plan as it reads once it was carried out: the version is in review now, or ready and held."""
    build = decided["build"] if decided["action"] == "submit" else None
    current = {"version": build["train"] if build else decided["current"]["version"],
               "build_number": build["build_number"] if build else decided["current"]["build_number"],
               "state": "WAITING_FOR_REVIEW"}
    if decided.get("hold"):
        current["state"] = DRAFT if build else UNSENT
        return {**decided, "current": current, "action": "held", "reason": f"not sent: {decided['hold']}", "waiting": None}
    return {**decided, "current": current, "action": "wait", "reason": "sent to review", "waiting": None}


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("--app-id", required=True)
    parser.add_argument("--key-id", required=True)
    parser.add_argument("--key-path", required=True, type=pathlib.Path)
    parser.add_argument("--issuer-id", default="", help="a Team key's issuer ID")
    parser.add_argument("--repo", default="daoleno/mewla")
    parser.add_argument("--notes-dir", type=pathlib.Path, default=HERE.parent / "release-notes")
    parser.add_argument("--dry-run", action="store_true")
    parser.add_argument("--resubmit", action="store_true", help="send the newest release after a rejection was dealt with")
    parser.add_argument("--watch", action="store_true", help="print Brain's Trigger lines (reads only)")
    parser.add_argument("--hold", default="", help="why nothing may be sent yet; the version is prepared only")
    parser.add_argument("--summary", type=pathlib.Path)
    parser.add_argument("--output", type=pathlib.Path)
    args = parser.parse_args(argv)
    if not re.match(r"^[1-9]\d*$", args.app_id):
        raise SystemExit("error: --app-id must be numeric")
    client = asc_upload.AppStoreConnectClient(args.key_id, args.key_path, issuer_id=args.issuer_id)
    releases = published_releases(args.repo)
    hold = args.hold or (repo_variable(args.repo, HOLD_VARIABLE) if args.watch else "")
    decided, notes, submissions = run(client, args.app_id, releases, args.notes_dir,
                                      dry_run=args.dry_run or args.watch, resubmit=args.resubmit, hold=hold)
    if args.watch:
        print("\n".join(watch_lines(client, args.app_id, decided, submissions, last_send_failed(args.repo))))
        return 0
    text = markdown(decided, args.dry_run, notes)
    print(text)
    if args.summary:
        with args.summary.open("a", encoding="utf-8") as summary:
            summary.write(text)
    if args.output:
        sent = not args.dry_run and decided["action"] in ("submit", "send")
        record = status_of(afterwards(decided) if sent else decided)
        args.output.write_text(json.dumps(record, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (KeyError, RuntimeError, TimeoutError, ValueError, subprocess.SubprocessError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        sys.exit(1)

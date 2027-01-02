#!/usr/bin/env python3
"""Keep one build of each TestFlight version in Beta App Review and submit the newest waiting one when it is done.

A version's first build can wait a day for its review, and a new submission starts its own clock. So a build
already waiting for review (or in review) is never expired: an upload of the same version made meanwhile waits,
VALID and in the external group but not submitted. Once its review ends (approved or rejected), the newest
waiting build is submitted. A build of another version is submitted beside it at once: Apple allows one build
of each version in review at a time. Builds a newer one of the same version superseded before they were ever
submitted are expired. The App Store's own builds (scripts/testflight-train.py) are not this queue's.

A build still PROCESSING, or one App Store Connect answers 422 INVALID_QC_STATE, is "not yet" (exit 0, the
next run submits it); a FAILED or INVALID build fails the run with its state named.

Decided from the app's builds (plan(), no I/O), then applied: POST /v1/betaAppReviewSubmissions for
the submission, PATCH /v1/builds/{id} expired=true for the superseded ones. With --dry-run only GET
requests reach App Store Connect. ios-release.yml runs it after each Preview upload and
ios-testflight-review.yml on build events and its daily sweep.
"""

from __future__ import annotations

import argparse
import importlib.util
import json
import pathlib
import re
import sys
import urllib.parse
from typing import Any

_SPEC = importlib.util.spec_from_file_location(
    "asc_upload", pathlib.Path(__file__).with_name("app-store-connect-upload.py")
)
asc_upload = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(asc_upload)
sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent / "lib"))
import release_identity  # noqa: E402

# TestFlight's external state (buildBetaDetail.externalBuildState) and the review submission's state
# (betaAppReviewSubmission.betaReviewState).
IN_REVIEW_EXTERNAL = frozenset({"WAITING_FOR_BETA_REVIEW", "IN_BETA_REVIEW"})
IN_REVIEW = frozenset({"WAITING_FOR_REVIEW", "IN_REVIEW"})
APPROVED_EXTERNAL = frozenset({"BETA_APPROVED", "IN_BETA_TESTING"})
APPROVED_REVIEW = frozenset({"APPROVED"})
REJECTED_EXTERNAL = frozenset({"BETA_REJECTED"})
REJECTED_REVIEW = frozenset({"REJECTED"})
# Processed and never submitted. Only READY_FOR_BETA_SUBMISSION (export compliance answered) can be
# submitted; MISSING_EXPORT_COMPLIANCE is a release still being prepared.
READY = "READY_FOR_BETA_SUBMISSION"
UNSUBMITTED_EXTERNAL = frozenset({READY, "MISSING_EXPORT_COMPLIANCE"})
# Build.processingState: PROCESSING is "not yet" (a later run submits it); these two never recover.
BROKEN_PROCESSING = frozenset({"FAILED", "INVALID"})
# Build ids per filter[build] request: keeps the URL short (a build id is a 36-character UUID).
BATCH = 50
SUBMIT_RETRIES = 3
SUBMIT_RETRY_SECONDS = 10 * 60


def number(row: dict[str, Any]) -> int | None:
    value = row.get("build_number")
    return int(value) if isinstance(value, str) and re.match(r"^[1-9]\d*$", value) else None


def marketing(row: dict[str, Any]) -> tuple[int, ...] | None:
    value = row.get("version")
    return tuple(int(p) for p in value.split(".")) if isinstance(value, str) and re.match(r"^\d+(\.\d+){0,2}$", value) else None


def in_review(row: dict[str, Any]) -> bool:
    return row.get("review") in IN_REVIEW or row.get("external") in IN_REVIEW_EXTERNAL


def approved(row: dict[str, Any]) -> bool:
    return row.get("review") in APPROVED_REVIEW or row.get("external") in APPROVED_EXTERNAL


def rejected(row: dict[str, Any]) -> bool:
    return row.get("review") in REJECTED_REVIEW or row.get("external") in REJECTED_EXTERNAL


def unsubmitted(row: dict[str, Any]) -> bool:
    return row.get("review") is None and row.get("external") in UNSUBMITTED_EXTERNAL


def store_only(row: dict[str, Any]) -> bool:
    """The App Store's own build of a release: under the release's version, and never given to the group."""
    n = number(row)
    release = release_identity.version_of_code(n) if n else None
    return (row.get("in_group") is not True and release is not None
            and row.get("version") == release_identity.marketing_version(release))


def superseded(row: dict[str, Any]) -> bool:
    """Never submitted, and not an App Store version's build (that one is never expired)."""
    return unsubmitted(row) and not row.get("store")


def submittable(row: dict[str, Any]) -> bool:
    return (row.get("review") is None and row.get("external") == READY
            and row.get("processing") == "VALID" and row.get("in_group") is True)


def plan(rows: list[dict[str, Any]]) -> dict[str, Any]:
    """What to do now: the builds in review, the build to submit or keep waiting, the ones to expire.

    Only TestFlight's non-expired builds with a numeric build number count. Nothing at or below the newest
    approved build is ever touched, and neither is an approved, in-review or rejected build.
    """
    live = sorted((r for r in rows if r.get("expired") is False and number(r) is not None and not store_only(r)),
                  key=number, reverse=True)
    floor = max((number(r) for r in live if approved(r)), default=0)
    reviewing = [r for r in live if in_review(r)]
    submitted = max((number(r) for r in live if in_review(r) or approved(r) or rejected(r)), default=0)
    newest = next((r for r in live if number(r) > submitted and submittable(r)), None)
    # The newest build nobody has submitted yet, when it is not ready: still processing is "not yet",
    # failed or invalid is a real failure.
    head = next((r for r in live if number(r) > submitted), None)
    processing = head if head is not None and head is not newest and head.get("processing") == "PROCESSING" else None
    broken = head if head is not None and head.get("processing") in BROKEN_PROCESSING else None
    held = newest is not None and any(r.get("version") == newest.get("version") for r in reviewing)
    submit = newest if not held else None
    waiting = newest if held else None
    ahead = reviewing + ([newest] if newest else [])
    expire = [r for r in live if number(r) > floor and r is not newest and superseded(r)
              and any(r.get("version") == a.get("version") and number(r) < number(a) for a in ahead)]
    # TestFlight shows the highest marketing version as the newest. A Preview build's is its train
    # (0.4), so an older build still live under a higher one (0.4.8) is listed above the train.
    top = live[0] if live else None
    above = [r for r in live[1:] if r not in expire and marketing(r) and marketing(top)
             and marketing(r) > marketing(top)] if top else []
    return {
        "above_train": above,
        "approved": next((r for r in live if approved(r)), None),
        "in_review": reviewing,
        "submit": submit,
        "waiting": waiting,
        "processing": processing,
        "broken": broken,
        "expire": expire,
    }


def app_builds(client: Any, app_id: str, group_id: str) -> list[dict[str, Any]]:
    query = urllib.parse.urlencode(
        {
            "filter[app]": app_id,
            "sort": "-uploadedDate",
            "limit": "200",
            "include": "preReleaseVersion,buildBetaDetail,appStoreVersion",
            "fields[builds]": "version,expired,processingState,preReleaseVersion,buildBetaDetail,appStoreVersion",
            "fields[appStoreVersions]": "versionString",
            "fields[preReleaseVersions]": "version",
            "fields[buildBetaDetails]": "externalBuildState",
        }
    )
    document = client.api_request("GET", f"/builds?{query}")
    included = {(i.get("type"), i.get("id")): i for i in document.get("included", [])}

    def related(build: dict[str, Any], name: str) -> dict[str, Any]:
        ref = (build.get("relationships", {}).get(name, {}) or {}).get("data")
        return included.get(((ref or {}).get("type"), (ref or {}).get("id")), {})

    in_group = group_build_ids(client, app_id, group_id)
    rows = []
    for build in document.get("data", []):
        attributes = build.get("attributes", {})
        row = {
            "id": build["id"],
            "version": related(build, "preReleaseVersion").get("attributes", {}).get("version"),
            "build_number": attributes.get("version"),
            "release": None,
            "processing": attributes.get("processingState"),
            "expired": attributes.get("expired"),
            "external": related(build, "buildBetaDetail").get("attributes", {}).get("externalBuildState"),
            "review": None,
            "in_group": build["id"] in in_group,
            "store": bool((build.get("relationships", {}).get("appStoreVersion") or {}).get("data")),
        }
        if number(row) is not None:
            row["release"] = release_identity.version_of_code(number(row))
        rows.append(row)
    # Only the live builds need their external state and review; both are asked for in batches of
    # build ids instead of once per build (a Preview with ~130 live builds made ~270 requests a run).
    live = [row for row in rows if row["expired"] is False]
    missing = [row["id"] for row in live if row["external"] is None]
    if missing:
        external = external_states(client, missing)
        for row in live:
            if row["external"] is None:
                row["external"] = external.get(row["id"])
    reviews = review_states(client, [row["id"] for row in live])
    for row in live:
        row["review"] = reviews.get(row["id"])
    return rows


def batches(ids: list[str]) -> list[list[str]]:
    return [ids[i:i + BATCH] for i in range(0, len(ids), BATCH)]


def pages(client: Any, path: str) -> list[dict[str, Any]]:
    """Every page of a list request, following links.next."""
    documents = []
    while path:
        document = client.api_request("GET", path)
        documents.append(document)
        following = (document.get("links") or {}).get("next")
        if following and not following.startswith(f"{asc_upload.API_ROOT}/"):
            raise RuntimeError(f"App Store Connect gave an unexpected next page: {following}")
        path = following.removeprefix(asc_upload.API_ROOT) if following else ""
    return documents


def build_of(item: dict[str, Any]) -> str | None:
    return (((item.get("relationships") or {}).get("build") or {}).get("data") or {}).get("id")


def external_states(client: Any, build_ids: list[str]) -> dict[str, str | None]:
    """buildBetaDetail.externalBuildState per build id, for builds whose /builds include lacked it."""
    states: dict[str, str | None] = {}
    for batch in batches(build_ids):
        query = urllib.parse.urlencode({
            "filter[build]": ",".join(batch),
            "include": "build",
            "fields[buildBetaDetails]": "externalBuildState,build",
            "fields[builds]": "version",
            "limit": "200",
        })
        for document in pages(client, f"/buildBetaDetails?{query}"):
            for detail in document.get("data", []):
                states.setdefault(build_of(detail), detail.get("attributes", {}).get("externalBuildState"))
    return states


def review_states(client: Any, build_ids: list[str]) -> dict[str, str | None]:
    """Each build's Beta App Review submission state (the first submission Apple lists for it)."""
    states: dict[str, str | None] = {}
    for batch in batches(build_ids):
        query = urllib.parse.urlencode({
            "filter[build]": ",".join(batch),
            "include": "build",
            "fields[betaAppReviewSubmissions]": "betaReviewState,build",
            "fields[builds]": "version",
            "limit": "200",
        })
        for document in pages(client, f"/betaAppReviewSubmissions?{query}"):
            for review in document.get("data", []):
                states.setdefault(build_of(review), review.get("attributes", {}).get("betaReviewState"))
    return states


def beta_group_id(client: Any, app_id: str, name: str) -> str:
    query = urllib.parse.urlencode({"limit": "200", "fields[betaGroups]": "name,isInternalGroup"})
    groups = client.api_request("GET", f"/apps/{app_id}/betaGroups?{query}").get("data", [])
    matches = [g for g in groups if g.get("attributes", {}).get("name") == name]
    if len(matches) != 1:
        raise RuntimeError(f"expected exactly one beta group named {name!r}; found {len(matches)}")
    if matches[0].get("attributes", {}).get("isInternalGroup"):
        raise RuntimeError(f"{name!r} is an internal group; Beta App Review is for an external one")
    return matches[0]["id"]


def group_build_ids(client: Any, app_id: str, group_id: str) -> set[str]:
    query = urllib.parse.urlencode(
        {"filter[app]": app_id, "filter[betaGroups]": group_id, "limit": "200", "fields[builds]": "version"}
    )
    return {b["id"] for b in client.api_request("GET", f"/builds?{query}").get("data", [])}


def review_state(client: Any, build_id: str) -> str | None:
    query = urllib.parse.urlencode({"filter[build]": build_id, "limit": "2"})
    reviews = client.api_request("GET", f"/betaAppReviewSubmissions?{query}").get("data", [])
    if not reviews:
        return None
    return reviews[0].get("attributes", {}).get("betaReviewState")


class ReadOnly:
    """A client that lets only GET requests through, for --dry-run."""

    def __init__(self, client: Any) -> None:
        self.client = client

    def api_request(self, method: str, path: str, body: dict[str, Any] | None = None) -> dict[str, Any]:
        if method != "GET":
            raise RuntimeError(f"dry run refused {method} {path}")
        return self.client.api_request(method, path, body)


def not_yet(exc: Any) -> bool:
    """App Store Connect's 422 INVALID_QC_STATE: the build reads VALID but is not through its own checks yet."""
    return exc.status == 422 and "INVALID_QC_STATE" in str(exc.detail)


def submit(client: Any, row: dict[str, Any]) -> dict[str, Any]:
    body = {"data": {"type": "betaAppReviewSubmissions",
                     "relationships": {"build": {"data": {"type": "builds", "id": row["id"]}}}}}
    try:
        client.api_request("POST", "/betaAppReviewSubmissions", body)
    except asc_upload.AppStoreConnectHTTPError as exc:
        if not_yet(exc):
            return {"status": exc.status, "done": True, "error": None, "not_yet": True}
        # Apple returned 500 for build 56499, then reported it approved.
        # Check the exact build even on the last attempt.
        state = review_state(client, row["id"])
        if 500 <= exc.status < 600:
            done = state in IN_REVIEW or state in APPROVED_REVIEW
            return {"status": exc.status, "done": done, "error": None if done else exc.detail, "review": state}
        if state is None or exc.status != 409:
            return {"status": exc.status, "done": False, "error": exc.detail}
        return {"status": exc.status, "done": True, "error": None, "review": state}
    return {"status": 201, "done": True, "error": None}


def expire(client: Any, row: dict[str, Any]) -> dict[str, Any]:
    body = {"data": {"type": "builds", "id": row["id"], "attributes": {"expired": True}}}
    try:
        updated = client.api_request("PATCH", f"/builds/{row['id']}", body).get("data") or {}
    except asc_upload.AppStoreConnectHTTPError as exc:
        return {"status": exc.status, "done": False, "error": exc.detail}
    done = updated.get("attributes", {}).get("expired") is True
    return {"status": 200, "done": done, "error": None if done else "not expired"}


def brief(row: dict[str, Any] | None) -> dict[str, Any] | None:
    if row is None:
        return None
    return {k: row.get(k) for k in ("id", "version", "release", "build_number", "external", "review")}


def run(client: Any, app_id: str, group_name: str, dry_run: bool = False) -> dict[str, Any]:
    reader = ReadOnly(client) if dry_run else client
    group_id = beta_group_id(reader, app_id, group_name)
    decided = plan(app_builds(reader, app_id, group_id))
    submission = None
    target = decided["submit"]
    if target is not None and dry_run:
        submission = {**brief(target), "status": None, "done": False, "error": None}
    elif target is not None:
        for attempt in range(SUBMIT_RETRIES + 1):
            submission = {**brief(target), **submit(client, target)}
            status = submission["status"]
            if (submission["done"] or not 500 <= status < 600 or submission.get("review") is not None
                    or attempt == SUBMIT_RETRIES):
                break
            print(f"Beta App Review HTTP {status} for {label(target)}. Rechecking in {SUBMIT_RETRY_SECONDS}s "
                  f"before retry {attempt + 1}/{SUBMIT_RETRIES}.", file=sys.stderr, flush=True)
            client.sleep(SUBMIT_RETRY_SECONDS)
            # The webhook may have submitted it, or a newer build may have
            # arrived. Never replay a stale submission or expiration plan.
            rows = app_builds(reader, app_id, group_id)
            decided = plan(rows)
            current = next((r for r in rows if r["id"] == target["id"]), None)
            if current and (in_review(current) or approved(current)):
                submission.update(done=True, error=None, review=current["review"] or current["external"])
                break
            if decided["submit"] is None or decided["submit"]["id"] != target["id"]:
                break
    result: dict[str, Any] = {
        "dry_run": dry_run,
        "approved": brief(decided["approved"]),
        "in_review": [brief(r) for r in decided["in_review"]],
        "waiting": brief(decided["waiting"]),
        "processing": brief(decided["processing"]),
        "broken": ({**brief(decided["broken"]), "processing": decided["broken"].get("processing")}
                   if decided["broken"] else None),
        "submit": submission,
        "expire": [],
        "above_train": [brief(r) for r in decided["above_train"]],
    }
    if submission and not dry_run and not submission["done"] and 500 <= submission["status"] < 600:
        # Its delivery is still uncertain. Leave expiration to a later run.
        return result
    for row in decided["expire"]:
        result["expire"].append({**brief(row),
                                 **({"status": None, "done": False, "error": None} if dry_run
                                    else expire(client, row))})
    return result


def failed(result: dict[str, Any]) -> bool:
    if result["dry_run"]:
        return False
    actions = ([result["submit"]] if result["submit"] else []) + result["expire"]
    return result["broken"] is not None or any(not a["done"] for a in actions)


def label(row: dict[str, Any]) -> str:
    """The release the build number names (40999 is 0.4.9), and the train when it differs."""
    release = row.get("release")
    if release and release != row.get("version"):
        return f"{release} ({row['build_number']}, TestFlight {row['version']})"
    return f"{row['version']} ({row['build_number']})"


def outcome(row: dict[str, Any], dry_run: bool, verb: str, done: str) -> str:
    if dry_run:
        return f"would {verb}"
    if row.get("not_yet"):
        return f"not yet (HTTP {row['status']}: App Store Connect is still checking the build); the next run submits it"
    if row["done"]:
        if row.get("review") and 500 <= row["status"] < 600:
            return f"confirmed {row['review']} after HTTP {row['status']}"
        return f"{done} (HTTP {row['status']})"
    return f"refused (HTTP {row['status']}): {row['error']}"


def markdown(result: dict[str, Any]) -> str:
    dry = result["dry_run"]
    lines = ["## Beta App Review queue" + (" (dry run)" if dry else ""), ""]
    approved_row = result["approved"]
    lines.append(f"- Newest approved: {label(approved_row) if approved_row else 'none'}")
    reviewing = result["in_review"]
    lines.append("- In review: " + (", ".join(f"{label(r)} {r['review'] or r['external']}" for r in reviewing)
                                    if reviewing else "none"))
    if result["waiting"]:
        lines.append(f"- Waiting: {label(result['waiting'])}, submitted once the review above ends")
    if result.get("broken"):
        lines.append(f"- Failed build: {label(result['broken'])} processing state {result['broken']['processing']}; "
                     "App Store Connect will not accept it, upload a new build")
    if result.get("processing"):
        lines.append(f"- Processing: {label(result['processing'])}, not yet; a later run submits it once it is VALID")
    if result["submit"]:
        lines.append(f"- Submit: {label(result['submit'])}, {outcome(result['submit'], dry, 'submit', 'submitted')}")
    elif not result["waiting"] and not result.get("processing"):
        lines.append("- Submit: nothing newer to submit")
    if result["expire"]:
        lines.append("- Expire (superseded, never submitted): "
                     + ", ".join(f"{label(r)} {outcome(r, dry, 'expire', 'expired')}" for r in result["expire"]))
    if result.get("above_train"):
        lines.append("- Listed above the newest build in TestFlight (higher marketing version): "
                     + ", ".join(label(r) for r in result["above_train"]))
    return "\n".join(lines) + "\n"


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--app-id", required=True)
    parser.add_argument("--key-id", required=True)
    parser.add_argument("--key-path", required=True, type=pathlib.Path)
    parser.add_argument("--issuer-id", default="", help="a Team key's issuer ID; empty for an Individual key")
    parser.add_argument("--beta-group-name", required=True)
    parser.add_argument("--dry-run", action="store_true")
    parser.add_argument("--summary", type=pathlib.Path)
    parser.add_argument("--output", type=pathlib.Path)
    args = parser.parse_args()
    if not re.match(r"^[1-9]\d*$", args.app_id):
        raise SystemExit("error: --app-id must be numeric")
    client = asc_upload.AppStoreConnectClient(args.key_id, args.key_path, issuer_id=args.issuer_id)
    result = run(client, args.app_id, args.beta_group_name, args.dry_run)
    text = markdown(result)
    print(text)
    if args.summary:
        with args.summary.open("a", encoding="utf-8") as summary:
            summary.write(text)
    if args.output:
        args.output.write_text(json.dumps(result, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    return 1 if failed(result) else 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (KeyError, RuntimeError, TimeoutError, ValueError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        sys.exit(1)

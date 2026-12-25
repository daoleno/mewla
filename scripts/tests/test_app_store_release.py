import importlib.util
import json
import pathlib
import struct
import tempfile
import unittest

ROOT = pathlib.Path(__file__).parents[2]
SPEC = importlib.util.spec_from_file_location("app_store_release", ROOT / "scripts/app-store-release.py")
store = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(store)

PLAY = importlib.util.spec_from_file_location("play_listing", ROOT / "scripts/google-play-listing-images.py")
play = importlib.util.module_from_spec(PLAY)
PLAY.loader.exec_module(play)

APP = "6846463285"


def version(string, state, number, identifier=None):
    return {"id": identifier or f"v{string}", "version": string, "state": state, "build_number": number,
            "copyright": "2026 Zhang Yulong"}


def build(number, train, processing="VALID", expired=False):
    return {"id": f"b{number}", "build_number": number, "train": train, "processing": processing, "expired": expired}


# 2026-12-23: 0.4.72 is on sale as "0.4.9"; 0.5.3 is the newest stable, built on train 0.5.0.
ON_SALE = version("0.4.9", "READY_FOR_DISTRIBUTION", "47299")
BUILDS = [build("50399", "0.5.0"), build("50299", "0.5.0"), build("50099", "0.5.0"), build("47299", "0.4.9", expired=True)]
RELEASES = {"0.4.72", "0.5.0", "0.5.1", "0.5.2", "0.5.3", "0.5.4", "0.5.5"}


class Plan(unittest.TestCase):
    def decide(self, versions=(ON_SALE,), builds=BUILDS, releases=RELEASES, **kwargs):
        return store.plan(list(versions), builds, releases, **kwargs)

    def test_the_newest_processed_stable_release_is_the_next_version(self):
        decided = self.decide()
        self.assertEqual("submit", decided["action"])
        self.assertEqual("50399", decided["build"]["build_number"])
        self.assertEqual("0.5.0", decided["build"]["train"])
        self.assertIsNone(decided["current"])

    def test_already_on_sale_sends_nothing(self):
        decided = self.decide([version("0.5.0", "READY_FOR_DISTRIBUTION", "50399"),
                               version("0.4.9", "REPLACED_WITH_NEW_VERSION", "47299")])
        self.assertEqual("idle", decided["action"])
        self.assertEqual("50399", decided["on_sale"]["build_number"])

    def test_a_version_in_review_is_left_alone_and_the_newest_waits(self):
        for state in ("WAITING_FOR_REVIEW", "IN_REVIEW", "ACCEPTED", "PENDING_APPLE_RELEASE",
                      "PENDING_DEVELOPER_RELEASE", "PROCESSING_FOR_DISTRIBUTION", "WAITING_FOR_EXPORT_COMPLIANCE"):
            with self.subTest(state=state):
                decided = self.decide([ON_SALE, version("0.5.0", state, "50099")])
                self.assertEqual("wait", decided["action"])
                self.assertEqual("50399", decided["waiting"]["build_number"])

    def test_a_submission_with_apple_counts_even_before_the_version_says_so(self):
        decided = self.decide([ON_SALE, version("0.5.0", "PREPARE_FOR_SUBMISSION", "50399")],
                              submissions=["COMPLETE", "WAITING_FOR_REVIEW"])
        self.assertEqual("wait", decided["action"])

    def test_when_the_review_ends_only_the_newest_goes(self):
        builds = [build("50599", "0.5.4"), build("50499", "0.5.4"), *BUILDS]
        decided = self.decide([version("0.5.0", "READY_FOR_DISTRIBUTION", "50399")], builds)
        self.assertEqual(("submit", "50599"), (decided["action"], decided["build"]["build_number"]))

    def test_a_newer_build_still_processing_is_waited_for(self):
        decided = self.decide(builds=[build("50499", "0.5.0", "PROCESSING"), *BUILDS])
        self.assertEqual("wait", decided["action"])
        self.assertIn("0.5.4", decided["reason"])

    def test_only_published_stable_releases_count(self):
        builds = [build("50601", "0.5.6"), build("50599", "0.5.5"), build("50499", "0.5.4", "FAILED"),
                  build("50399", "0.5.0", expired=True), build("50299", "0.5.0")]
        decided = self.decide(builds=builds, releases={"0.5.2", "0.5.3", "0.5.4", "0.5.6-beta.1"})
        self.assertEqual("50299", decided["build"]["build_number"])

    def test_a_train_the_store_already_has_cannot_be_a_version(self):
        decided = self.decide([version("0.5.0", "READY_FOR_DISTRIBUTION", "50299")])
        self.assertEqual("idle", decided["action"])
        self.assertEqual("50399", decided["stranded"]["build_number"])

    def test_testflights_build_of_the_open_train_is_never_sold(self):
        # One release, two builds with one number (scripts/testflight-train.py): only the store's own counts.
        releases = RELEASES | {"0.5.17"}
        testflight, own = build("51799", "0.9.0"), build("51799", "0.5.17")
        for builds in ([testflight, own], [own, testflight]):
            decided = self.decide(builds=builds + BUILDS, releases=releases)
            self.assertEqual(("submit", "0.5.17"), (decided["action"], decided["build"]["train"]))
        # Apple refused the store's own, or it is not there yet: the release before it goes, not TestFlight's.
        decided = self.decide(builds=[testflight] + BUILDS, releases=releases)
        self.assertEqual(("submit", "50399"), (decided["action"], decided["build"]["build_number"]))
        # TestFlight's still processing holds nothing back.
        busy = build("51799", "0.9.0", processing="PROCESSING")
        self.assertEqual("submit", self.decide(builds=[busy] + BUILDS, releases=releases)["action"])
        with self.assertRaisesRegex(RuntimeError, "refusing to sell"):
            store.submit(None, "1", {"build": testflight, "current": None, "on_sale": None}, "")

    def test_a_rejection_is_held_until_someone_resubmits(self):
        for state in ("REJECTED", "METADATA_REJECTED", "INVALID_BINARY", "DEVELOPER_REJECTED"):
            with self.subTest(state=state):
                versions = [ON_SALE, version("0.5.0", state, "50099")]
                self.assertEqual("hold", self.decide(versions)["action"])
                again = self.decide(versions, resubmit=True)
                self.assertEqual(("submit", "50399"), (again["action"], again["build"]["build_number"]))
                self.assertEqual("v0.5.0", again["current"]["id"])
        self.assertEqual("hold", self.decide(submissions=["UNRESOLVED_ISSUES"])["action"])

    def test_a_draft_is_reused_and_an_unsent_submission_is_sent_as_it_is(self):
        draft = self.decide([ON_SALE, version("0.5.0", "PREPARE_FOR_SUBMISSION", "50099")])
        self.assertEqual(("submit", "v0.5.0"), (draft["action"], draft["current"]["id"]))
        unsent = self.decide([ON_SALE, version("0.5.0", "READY_FOR_REVIEW", "50099")])
        self.assertEqual("send", unsent["action"])

    def test_a_held_draft_takes_the_newer_release_not_the_one_it_carries(self):
        held = [ON_SALE, version("0.5.0", "PREPARE_FOR_SUBMISSION", "50399")]
        decided = self.decide(held, [build("50499", "0.5.0"), *BUILDS])
        self.assertEqual(("submit", "50499", "v0.5.0"),
                         (decided["action"], decided["build"]["build_number"], decided["current"]["id"]))


class WhatsNew(unittest.TestCase):
    def notes(self, directory, name, highlights=(), fixes=()):
        (directory / f"{name}.json").write_text(json.dumps({"highlights": list(highlights), "fixes": list(fixes)}))

    def test_what_the_releases_since_the_one_on_sale_brought(self):
        with tempfile.TemporaryDirectory() as tmp:
            directory = pathlib.Path(tmp)
            self.notes(directory, "0.4.72", fixes=["already on sale"])
            self.notes(directory, "0.5.0", [{"title": "Cards", "line": "They draw."},
                                           {"title": "Share", "line": "Sheet.", "platforms": ["android"]},
                                           {"title": "Widgets", "line": "Both.", "platforms": ["android", "ios"]}],
                       ["old fix", "A new APK on Android."])
            self.notes(directory, "0.5.3", fixes=["Comics in Labs."])
            self.notes(directory, "0.5.4", fixes=["not in this build"])
            (directory / "README.md").write_text("x")
            self.assertEqual("• Comics in Labs.\n• Cards: They draw.\n• Widgets: Both.\n• old fix",
                             store.whats_new(directory, "0.4.72", "0.5.3"))

    def test_whole_lines_within_the_limit_and_never_empty(self):
        with tempfile.TemporaryDirectory() as tmp:
            directory = pathlib.Path(tmp)
            self.assertEqual(store.FALLBACK_NOTES, store.whats_new(directory, "0.4.72", "0.5.3"))
            self.notes(directory, "0.5.3", fixes=["a" * 600, "b" * 600])
            self.assertEqual("• " + "a" * 600, store.whats_new(directory, "0.4.72", "0.5.3"))

    def test_every_tracked_release_note_composes(self):
        text = store.whats_new(ROOT / "release-notes", "0.4.72", "0.5.3")
        self.assertLessEqual(len(text), store.NOTES_LIMIT)
        self.assertIn("Comics", text)
        self.assertNotIn("Android", text)


class FakeClient:
    """App Store Connect as far as a submission needs it; `copies` False leaves a new version without its listing."""

    def __init__(self, versions=(), submissions=(), copies=True, attachment=True, items=()):
        self.versions = list(versions)
        self.submissions = list(submissions)
        self.copies = copies
        self.attachment = attachment
        self.items = list(items)
        self.note = "how to try it"
        self.pictures = [{"id": "old1", "attributes": {"sourceFileChecksum": "x", "assetDeliveryState": {"state": "COMPLETE"}}}]
        self.info_states = ["READY_FOR_DISTRIBUTION", "PREPARE_FOR_SUBMISSION"]
        self.attached = None
        self.uploaded = []
        self.calls = []

    def api_request(self, method, path, body=None):
        self.calls.append((method, path, body))
        if method != "GET":
            if path == "/appStoreVersions":
                return {"data": {"id": "new"}}
            if path == "/reviewSubmissions":
                return {"data": {"id": "s1"}}
            if path == "/appStoreReviewAttachments":
                self.attachment = True
                size = body["data"]["attributes"]["fileSize"]
                operation = {"method": "PUT", "url": "u", "offset": 0, "length": size, "requestHeaders": []}
                return {"data": {"id": "att", "attributes": {"uploadOperations": [operation]}}}
            if path == "/appScreenshots":
                name, size = body["data"]["attributes"]["fileName"], body["data"]["attributes"]["fileSize"]
                operation = {"method": "PUT", "url": "u", "offset": 0, "length": size, "requestHeaders": []}
                return {"data": {"id": f"shot-{name}", "attributes": {"uploadOperations": [operation]}}}
            if path.endswith("/relationships/build"):
                self.attached = body["data"]["id"]
            return {"data": {}}
        if path == f"/apps/{APP}":
            return {"data": {"attributes": {"bundleId": "ai.mewla"}}}
        if path.startswith("/reviewSubmissions?"):
            return {"data": [{"id": i, "attributes": {"state": s}} for i, s in self.submissions]}
        if path.startswith("/reviewSubmissions/"):
            return {"data": self.items}
        if path.startswith(f"/apps/{APP}/appStoreVersions?"):
            return {"data": [{"id": v["id"], "attributes": {"versionString": v["version"], "appVersionState": v["state"],
                                                        "copyright": v["copyright"]},
                              "relationships": {"build": {"data": {"type": "builds", "id": f"b{v['build_number']}"}}}}
                             for v in self.versions],
                    "included": [{"type": "builds", "id": f"b{v['build_number']}",
                                  "attributes": {"version": v["build_number"]}} for v in self.versions]}
        if path.startswith("/builds?"):
            return {"data": [{"type": "builds", "id": "b50399",
                              "attributes": {"version": "50399", "processingState": "VALID", "expired": False},
                              "relationships": {"preReleaseVersion": {"data": {"id": "p"}}}}],
                    "included": [{"type": "preReleaseVersions", "id": "p", "attributes": {"version": "0.5.0"}}]}
        if path.startswith(f"/apps/{APP}/appInfos"):
            return {"data": [{"id": f"i{n}", "attributes": {"state": state}} for n, state in enumerate(self.info_states)]}
        if path.endswith("/appInfoLocalizations"):
            return {"data": [{"id": "il", "attributes": {"locale": "en-US", "subtitle": "old"}}]}
        if path.startswith("/appScreenshotSets/set/appScreenshots"):
            return {"data": self.pictures}
        if "/appScreenshotSets?limit" in path:
            return {"data": [{"id": "set65", "attributes": {"screenshotDisplayType": "APP_IPHONE_65"}},
                             {"id": "set", "attributes": {"screenshotDisplayType": "APP_IPHONE_67"}}]}
        if path.endswith("/build"):
            return {"data": {"id": self.attached}}
        if path.endswith("/appStoreVersionLocalizations"):
            text = {"locale": "en-US", "description": "d", "keywords": "k", "supportUrl": "u", "whatsNew": "w"}
            return {"data": [{"id": "l1", "attributes": text if self.copies else {"locale": "en-US"}}]}
        if "/appScreenshotSets?" in path:
            return {"data": [], "included": [{"type": "appScreenshots", "attributes": {"assetDeliveryState": {"state": "COMPLETE"}}}]
                    if self.copies else []}
        if path.endswith("/appStoreReviewDetail"):
            identifier = "d-new" if "/new/" in path else "d-old"
            return {"data": {"id": identifier, "attributes": {"notes": self.note}}}
        if path.endswith("/appStoreReviewAttachments"):
            here = [{"id": "a", "attributes": {"assetDeliveryState": {"state": "COMPLETE"}}}]
            return {"data": here if "d-old" in path or self.attachment else []}
        raise AssertionError(path)

    def upload_part(self, operation, path):
        self.uploaded.append((operation["length"], path.name))

    def writes(self):
        return [(method, path) for method, path, _ in self.calls if method != "GET"]


def go(client, **kwargs):
    kwargs.setdefault("listing_dir", pathlib.Path("/nonexistent"))
    with tempfile.TemporaryDirectory() as tmp:
        return store.run(client, APP, {"0.5.3"}, pathlib.Path(tmp), sleep=lambda _: None, **kwargs)


class Submit(unittest.TestCase):
    def test_a_new_version_is_made_filled_and_sent(self):
        client = FakeClient([ON_SALE])
        decided, notes, _ = go(client)
        self.assertEqual("submit", decided["action"])
        self.assertEqual(store.FALLBACK_NOTES, notes)
        self.assertEqual([("POST", "/appStoreVersions"), ("PATCH", "/appStoreVersions/new/relationships/build"),
                          ("PATCH", "/appStoreVersionLocalizations/l1"), ("POST", "/reviewSubmissions"),
                          ("POST", "/reviewSubmissionItems"), ("PATCH", "/reviewSubmissions/s1")], client.writes())
        created = client.calls[[c[1] for c in client.calls].index("/appStoreVersions")][2]["data"]["attributes"]
        self.assertEqual({"versionString": "0.5.0", "releaseType": "AFTER_APPROVAL", "platform": "IOS",
                          "copyright": "2026 Zhang Yulong"}, created)

    def test_a_dry_run_only_reads(self):
        client = FakeClient([ON_SALE])
        decided, _, _ = go(client, dry_run=True)
        self.assertEqual("submit", decided["action"])
        self.assertEqual([], client.writes())

    def test_a_held_version_is_prepared_and_not_sent(self):
        client = FakeClient([ON_SALE])
        decided, _, _ = go(client, hold="App Privacy needs the account holder")
        self.assertEqual([("POST", "/appStoreVersions"), ("PATCH", "/appStoreVersions/new/relationships/build"),
                          ("PATCH", "/appStoreVersionLocalizations/l1")], client.writes())
        record = store.status_of(store.afterwards(decided))
        self.assertEqual(("held", "PREPARE_FOR_SUBMISSION"), (record["action"], record["current"]["state"]))
        self.assertIn("account holder", "\n".join(store.watch_lines(client, APP, decided, [], False)))

    def test_an_incomplete_listing_is_not_sent(self):
        nowhere = pathlib.Path("/nonexistent/video.mp4")
        for client, kwargs in ((FakeClient([ON_SALE], copies=False), {}),
                               (FakeClient([ON_SALE], attachment=False), {"video": nowhere})):
            with self.assertRaisesRegex(RuntimeError, "is not sent"):
                go(client, **kwargs)
            self.assertNotIn(("POST", "/reviewSubmissions"), client.writes())

    def test_the_demo_video_apple_does_not_carry_over_is_uploaded(self):
        client = FakeClient([ON_SALE], attachment=False)
        go(client)
        writes = client.writes()
        self.assertLess(writes.index(("PATCH", "/appStoreReviewAttachments/att")), writes.index(("POST", "/reviewSubmissions")))
        self.assertEqual([(store.REVIEW_VIDEO.stat().st_size, "mewla-review-demo.mp4")], client.uploaded)
        sent = client.calls[[c[1] for c in client.calls].index("/appStoreReviewAttachments/att")][2]["data"]["attributes"]
        self.assertEqual((True, 32), (sent["uploaded"], len(sent["sourceFileChecksum"])))

    def test_the_review_note_names_the_length_of_the_video_it_comes_with(self):
        client = FakeClient([ON_SALE])
        client.note = "Mewla.\n\nAttached video (41 s, this app in the iOS Simulator): pairing.\n\n(about 3 minutes, 41 s)"
        go(client)
        sent = [body["data"]["attributes"] for method, path, body in client.calls
                if (method, path) == ("PATCH", "/appStoreReviewDetails/d-new")]
        self.assertEqual([{"notes": client.note.replace("video (41 s", "video (57 s")}], sent)

    def test_resubmit_resolves_the_rejected_item_and_cancels_nothing(self):
        client = FakeClient([ON_SALE, version("0.5.0", "REJECTED", "50099", "old")], [("s0", "UNRESOLVED_ISSUES")],
                            items=[{"id": "i0", "attributes": {"state": "REJECTED"}}])
        go(client, resubmit=True)
        self.assertEqual([("PATCH", "/appStoreVersions/old"), ("PATCH", "/appStoreVersions/old/relationships/build"),
                          ("PATCH", "/appStoreVersionLocalizations/l1"), ("PATCH", "/reviewSubmissionItems/i0"),
                          ("PATCH", "/reviewSubmissions/s0")], client.writes())
        self.assertNotIn("canceled", json.dumps([body for _, _, body in client.calls]))

    def test_the_preview_app_is_refused(self):
        client = FakeClient()
        client.api_request = lambda method, path, body=None: {"data": {"attributes": {"bundleId": "com.daoleno.mewla.preview"}}}
        with self.assertRaisesRegex(RuntimeError, "refusing"):
            go(client)


class Listing(unittest.TestCase):
    """The repository's words and pictures go into the version being prepared, and nowhere else."""

    def listing(self, tmp, **texts):
        directory = pathlib.Path(tmp)
        for name, text in {"subtitle": "Sub", "promotional": "Promo", "keywords": "a,b", "description": "Words", **texts}.items():
            (directory / f"{name}.txt").write_text(text + "\n")
        for name in ("2-two", "1-one"):
            (directory / f"{name}.jpg").write_bytes(name.encode())
        return directory

    def test_words_and_pictures_replace_the_copies_of_the_last_version(self):
        with tempfile.TemporaryDirectory() as tmp:
            client = FakeClient([ON_SALE])
            go(client, listing_dir=self.listing(tmp))
            sent = {path: body["data"].get("attributes") for method, path, body in client.calls
                    if method == "PATCH" and isinstance(body["data"], dict)}
            self.assertEqual({"subtitle": "Sub"}, sent["/appInfoLocalizations/il"])
            self.assertEqual({"promotionalText": "Promo", "keywords": "a,b", "description": "Words"},
                             sent["/appStoreVersionLocalizations/l1"])
            self.assertIn("/appInfos/i1/appInfoLocalizations", [path for _, path, _ in client.calls])
            self.assertNotIn("/appInfos/i0/appInfoLocalizations", [path for _, path, _ in client.calls])
            writes = client.writes()
            self.assertIn(("DELETE", "/appScreenshots/old1"), writes)
            self.assertIn(("DELETE", "/appScreenshotSets/set65"), writes)  # an older iPhone size keeps no old pictures
            self.assertNotIn(("DELETE", "/appScreenshotSets/set"), writes)
            self.assertEqual(["1-one.jpg", "2-two.jpg"], [name for _, name in client.uploaded])
            order = next(body for _, path, body in client.calls if path.endswith("/relationships/appScreenshots"))
            self.assertEqual(["shot-1-one.jpg", "shot-2-two.jpg"], [row["id"] for row in order["data"]])
            self.assertLess(writes.index(("PATCH", "/appScreenshotSets/set/relationships/appScreenshots")),
                            writes.index(("POST", "/reviewSubmissions")))

    def test_pictures_already_there_are_left_alone(self):
        with tempfile.TemporaryDirectory() as tmp:
            directory = self.listing(tmp)
            client = FakeClient([ON_SALE])
            client.pictures = [{"id": p.name, "attributes": {"sourceFileChecksum": store.asc_upload.md5_file(p),
                                                             "assetDeliveryState": {"state": "COMPLETE"}}}
                               for p in sorted(directory.glob("*.jpg"))]
            go(client, listing_dir=directory)
            self.assertEqual([], [path for _, path in client.writes() if "creenshot" in path and "set65" not in path])

    def test_a_version_in_review_gets_only_the_promotional_text(self):
        with tempfile.TemporaryDirectory() as tmp:
            client = FakeClient([ON_SALE, version("0.5.0", "IN_REVIEW", "50099")])
            go(client, listing_dir=self.listing(tmp))
            bodies = [body["data"]["attributes"] for method, _, body in client.calls if method != "GET"]
            self.assertEqual([{"promotionalText": "Promo"}] * 2, bodies)  # on sale, and in review
            client = FakeClient([ON_SALE, version("0.5.0", "IN_REVIEW", "50099")])
            go(client, listing_dir=self.listing(tmp), dry_run=True)
            self.assertEqual([], client.writes())

    def test_a_text_apple_would_refuse_stops_before_the_first_write(self):
        for texts in ({"subtitle": "s" * 31}, {"keywords": "k" * 101}, {"description": "For Android too"}, {"promotional": ""}):
            with self.subTest(texts=texts), tempfile.TemporaryDirectory() as tmp:
                client = FakeClient([ON_SALE])
                with self.assertRaises(ValueError):
                    go(client, listing_dir=self.listing(tmp, **texts))
                self.assertEqual([], client.writes())

    def test_the_repository_s_own_listings_are_ones_the_stores_take(self):
        listing = store.read_listing(store.LISTING)
        self.assertEqual(7, len(listing["pictures"]))
        for picture in listing["pictures"]:
            content = picture.read_bytes()
            frame = next(at for at in range(len(content)) if content[at] == 0xFF and content[at + 1] in (0xC0, 0xC2))
            height, width = struct.unpack(">HH", content[frame + 5:frame + 9])
            self.assertEqual((1320, 2868), (width, height), picture.name)
        listing = ROOT / "docs/internal/play-listing"
        for kind, name in (("shortDescription", "short-description"), ("fullDescription", "full-description")):
            self.assertTrue(play.read_text(kind, listing / f"{name}.txt"))

    def test_play_stops_at_a_text_it_would_refuse_and_at_a_second_language(self):
        with tempfile.TemporaryDirectory() as tmp:
            for text in ("", "s" * 81, "On your iPhone"):
                path = pathlib.Path(tmp) / "short.txt"
                path.write_text(text)
                with self.subTest(text=text), self.assertRaises(SystemExit):
                    play.read_text("shortDescription", path)
        play.only_language([{"language": "en-US"}], "en-US")
        with self.assertRaisesRegex(SystemExit, "zh-CN"):
            play.only_language([{"language": "en-US"}, {"language": "zh-CN"}], "en-US")

    def test_a_promotional_text_apple_refuses_is_said_and_stops_nothing(self):
        class Refuses:
            def api_request(self, method, path, body=None):
                if method == "PATCH":
                    raise store.asc_upload.AppStoreConnectHTTPError(409, "locked")
                return {"data": [{"id": "l", "attributes": {"locale": "en-US", "promotionalText": None}}]}
        said = store.put_promotional(Refuses(), [ON_SALE, None], "Promo")
        self.assertEqual(["Promotional text of 0.4.9 (READY_FOR_DISTRIBUTION) was not taken: HTTP 409"], said)

    def test_rows_that_take_a_moment_to_appear_are_waited_for(self):
        with tempfile.TemporaryDirectory() as tmp:
            client = FakeClient([ON_SALE])
            client.info_states = ["READY_FOR_DISTRIBUTION"]
            waits = []

            def later(seconds):
                waits.append(seconds)
                client.info_states = ["PREPARE_FOR_SUBMISSION"]
            store.run(client, APP, {"0.5.3"}, pathlib.Path(tmp), sleep=later, listing_dir=self.listing(tmp))
            self.assertEqual([15], waits)
            self.assertIn(("PATCH", "/reviewSubmissions/s1"), client.writes())

    def test_no_editable_subtitle_is_an_error_not_a_silent_skip(self):
        with tempfile.TemporaryDirectory() as tmp:
            client = FakeClient([ON_SALE])
            client.info_states = ["READY_FOR_DISTRIBUTION"]
            with self.assertRaisesRegex(RuntimeError, "subtitle"):
                go(client, listing_dir=self.listing(tmp))
            self.assertNotIn(("POST", "/reviewSubmissions"), client.writes())


class GitHub(unittest.TestCase):
    def test_the_hold_variable(self):
        rows = {"variables": [{"name": store.HOLD_VARIABLE, "value": "why"}]}
        self.assertEqual("why", store.repo_variable("o/r", store.HOLD_VARIABLE, lambda _: rows))
        self.assertEqual("", store.repo_variable("o/r", store.HOLD_VARIABLE, lambda _: {"variables": []}))

    def test_published_stable_releases_only(self):
        rows = [{"tag_name": "v0.5.3", "draft": False, "prerelease": False},
                {"tag_name": "v0.5.4", "draft": True, "prerelease": False},
                {"tag_name": "v0.5.5-beta.1", "draft": False, "prerelease": True}]
        self.assertEqual({"0.5.3"}, store.published_releases("o/r", lambda _: rows))

    def test_the_workflows_still_have_the_steps_the_script_looks_for(self):
        review = (ROOT / ".github/workflows" / store.REVIEW_WORKFLOW).read_text()
        self.assertIn(f"- name: {store.APP_STORE_STEP}\n", review)
        self.assertIn("actions: read", review)


class Watch(unittest.TestCase):
    def test_quiet_until_something_changes(self):
        client = FakeClient([ON_SALE], items=[{"id": "i0", "attributes": {"state": "REJECTED"}}])
        waiting = store.plan([ON_SALE, version("0.5.0", "IN_REVIEW", "50099")], BUILDS, RELEASES)
        reviewing = store.plan([ON_SALE, version("0.5.0", "WAITING_FOR_REVIEW", "50099")], BUILDS, RELEASES)
        lines = store.watch_lines(client, APP, waiting, [], False)
        self.assertEqual(["AppStore on sale 0.4.72 (build 47299, App Store 0.4.9)"], lines)
        self.assertEqual(lines, store.watch_lines(client, APP, reviewing, [], False))

    def test_a_rejection_and_a_failed_send_are_told(self):
        client = FakeClient(items=[{"id": "i0", "attributes": {"state": "REJECTED"}}])
        held = store.plan([ON_SALE, version("0.5.0", "REJECTED", "50099")], BUILDS, RELEASES)
        text = "\n".join(store.watch_lines(client, APP, held, [{"id": "s0", "state": "UNRESOLVED_ISSUES"}], True))
        for wanted in ("HELD REJECTED 0.5.0 (build 50099, App Store 0.5.0)", "items REJECTED",
                       "reason is not in its API", "last submission attempt failed"):
            self.assertIn(wanted, text)


if __name__ == "__main__":
    unittest.main()

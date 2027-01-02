import importlib.util
import pathlib
import unittest
import urllib.parse

SCRIPT = pathlib.Path(__file__).parents[1] / "testflight-review-queue.py"
SPEC = importlib.util.spec_from_file_location("tf_queue", SCRIPT)
tf = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(tf)

APP = "6821246662"
GROUP = "Mewla Preview"


def build(identifier, number, marketing, external, expired=False, processing="VALID"):
    """A /v1/builds data item and its included preReleaseVersion and buildBetaDetail, as Apple returns them."""
    return (
        {
            "type": "builds",
            "id": identifier,
            "attributes": {"version": number, "expired": expired, "processingState": processing},
            "relationships": {
                "preReleaseVersion": {"data": {"type": "preReleaseVersions", "id": f"p{identifier}"}},
                "buildBetaDetail": {"data": {"type": "buildBetaDetails", "id": f"d{identifier}"}} if external else {"data": None},
            },
        },
        [{"type": "preReleaseVersions", "id": f"p{identifier}", "attributes": {"version": marketing}}]
        + ([{"type": "buildBetaDetails", "id": f"d{identifier}", "attributes": {"externalBuildState": external}}] if external else []),
    )


# The Preview app on 2026-11-16 03:11 UTC (ios-testflight-review run 43796677347).
NOW = [
    build("b40899", "40899", "0.4.8", "WAITING_FOR_BETA_REVIEW"),
    build("b40799", "40799", "0.4.7", "EXPIRED", expired=True),
    build("b40699", "40699", "0.4.6", "EXPIRED", expired=True),
    build("b40599", "40599", "0.4.5", "IN_BETA_TESTING"),
    build("b40499", "40499", "0.4.4", "EXPIRED", expired=True),
]
NOW_REVIEWS = {"b40899": "WAITING_FOR_REVIEW", "b40599": "APPROVED"}


class FakeClient:
    def __init__(self, builds, reviews, in_group=None, lookups=None, refuse=(), race=False, qc=()):
        self.builds = builds
        self.reviews = dict(reviews)
        self.in_group = set(in_group if in_group is not None else (b["id"] for b, _ in builds))
        self.lookups = lookups or {}
        self.refuse = set(refuse)
        self.race = race
        self.qc = set(qc)
        self.calls = []

    def api_request(self, method, path, body=None):
        self.calls.append((method, path, body))
        if method == "PATCH":
            build_id = path.split("/")[2]
            if build_id in self.refuse:
                raise tf.asc_upload.AppStoreConnectHTTPError(409, '{"errors":[{"code":"STATE_ERROR"}]}')
            return {"data": {"type": "builds", "id": build_id, "attributes": {"expired": True}}}
        if method == "POST":
            assert path == "/betaAppReviewSubmissions"
            build_id = body["data"]["relationships"]["build"]["data"]["id"]
            if self.race:
                self.reviews[build_id] = "WAITING_FOR_REVIEW"
            if build_id in self.qc:
                raise tf.asc_upload.AppStoreConnectHTTPError(
                    422, '{"errors":[{"status":"422","code":"ENTITY_UNPROCESSABLE.INVALID_QC_STATE",'
                         '"detail":"The build is not in a valid processing state for this operation."}]}')
            if build_id in self.refuse or self.race:
                raise tf.asc_upload.AppStoreConnectHTTPError(409, '{"errors":[{"code":"ENTITY_ERROR"}]}')
            return {"data": {"type": "betaAppReviewSubmissions", "id": f"r{build_id}"}}
        if path.startswith(f"/apps/{APP}/betaGroups?"):
            return {"data": [{"type": "betaGroups", "id": "g1", "attributes": {"name": GROUP, "isInternalGroup": False}},
                             {"type": "betaGroups", "id": "g0", "attributes": {"name": "Team", "isInternalGroup": True}}]}
        if path.startswith("/betaAppReviewSubmissions?"):
            ids = query(path)["filter[build]"].split(",")
            assert len(ids) <= tf.BATCH
            return {"data": [{"type": "betaAppReviewSubmissions", "id": f"r{i}",
                              "attributes": {"betaReviewState": self.reviews[i]},
                              "relationships": {"build": {"data": {"type": "builds", "id": i}}}}
                             for i in ids if self.reviews.get(i)]}
        if path.startswith("/buildBetaDetails?"):
            ids = query(path)["filter[build]"].split(",")
            assert len(ids) <= tf.BATCH
            return {"data": [{"type": "buildBetaDetails", "id": f"d{i}",
                              "attributes": {"externalBuildState": self.lookups.get(i)},
                              "relationships": {"build": {"data": {"type": "builds", "id": i}}}}
                             for i in ids]}
        assert path.startswith("/builds?") and "filter%5Bapp%5D=6821246662" in path
        if "filter%5BbetaGroups%5D=g1" in path:
            return {"data": [{"type": "builds", "id": i} for i in self.in_group]}
        return {"data": [b for b, _ in self.builds], "included": [i for _, items in self.builds for i in items]}

    def writes(self):
        return [(m, p) for m, p, _ in self.calls if m != "GET"]


def query(path):
    return dict(urllib.parse.parse_qsl(path.split("?", 1)[1]))


def gets(client, prefix):
    return [p for m, p, _ in client.calls if m == "GET" and p.startswith(prefix)]


def numbers(rows):
    return [r["build_number"] for r in rows]


class ReviewQueueTests(unittest.TestCase):
    def test_server_error_rechecks_the_exact_build_before_retrying(self):
        # The submission of 56499 returned 500, but Apple later listed it as approved.
        class ServerError(FakeClient):
            def __init__(self, errors):
                super().__init__([build("b", "56499", "0.5.0", "READY_FOR_BETA_SUBMISSION")], {})
                self.errors = list(errors)
                self.accepted = False
                self.waits = []
                self.on_wait = lambda: None

            def sleep(self, delay):
                self.waits.append(delay)
                self.on_wait()

            def api_request(self, method, path, body=None):
                if method == "POST" and self.errors:
                    self.calls.append((method, path, body))
                    if self.accepted:
                        self.reviews["b"] = "IN_REVIEW"
                    raise tf.asc_upload.AppStoreConnectHTTPError(self.errors.pop(0), "server error")
                return super().api_request(method, path, body)

        client = ServerError([500])
        client.on_wait = lambda: client.reviews.update(b="APPROVED")
        result = tf.run(client, APP, GROUP)
        self.assertFalse(tf.failed(result))
        self.assertIn("confirmed APPROVED after HTTP 500", tf.markdown(result))
        self.assertEqual((client.waits, len(client.writes())), ([600], 1))

        client = ServerError([500])
        client.accepted = True
        self.assertFalse(tf.failed(tf.run(client, APP, GROUP)))
        self.assertEqual((client.waits, len(client.writes())), ([], 1))

        client = ServerError([503, 502])
        result = tf.run(client, APP, GROUP)
        self.assertFalse(tf.failed(result))
        self.assertEqual((client.waits, len(client.writes())), ([600, 600], 3))

        client = ServerError([500] * 4)
        self.assertTrue(tf.failed(tf.run(client, APP, GROUP)))
        self.assertEqual((client.waits, len(client.writes())), ([600] * 3, 4))

        client = ServerError([500])

        def newer_build():
            client.builds.insert(0, build("new", "56599", "0.5.0", "READY_FOR_BETA_SUBMISSION"))
            client.in_group.add("new")

        client.on_wait = newer_build
        self.assertTrue(tf.failed(tf.run(client, APP, GROUP)))
        self.assertEqual(client.writes(), [("POST", "/betaAppReviewSubmissions")])

    def test_today_keeps_the_build_in_review_and_does_nothing_else(self):
        client = FakeClient(NOW, NOW_REVIEWS)
        result = tf.run(client, APP, GROUP)
        self.assertEqual(client.writes(), [])
        self.assertEqual(numbers(result["in_review"]), ["40899"])
        self.assertEqual((result["submit"], result["waiting"], result["expire"]), (None, None, []))
        self.assertEqual(result["approved"]["build_number"], "40599")
        self.assertFalse(tf.failed(result))

    def test_a_new_upload_waits_while_another_build_of_its_version_is_in_review(self):
        builds = [build("b40999", "40999", "0.4.8", "READY_FOR_BETA_SUBMISSION")] + NOW
        client = FakeClient(builds, NOW_REVIEWS)
        result = tf.run(client, APP, GROUP)
        self.assertEqual(client.writes(), [])
        self.assertEqual(result["waiting"]["build_number"], "40999")
        self.assertIn("- Waiting: 0.4.9 (40999, TestFlight 0.4.8), submitted once the review above ends", tf.markdown(result))

    def test_the_first_build_of_the_open_train_goes_beside_the_review_of_an_older_version(self):
        # ai.mewla when 0.5.17 is out: 0.5.13 in review, 0.5.16 waiting behind it and next for the App Store.
        builds = [
            build("s51799", "51799", "0.5.17", "READY_FOR_BETA_SUBMISSION"),
            build("t51799", "51799", "0.9.0", "READY_FOR_BETA_SUBMISSION"),
            build("b51699", "51699", "0.5.13", "READY_FOR_BETA_SUBMISSION"),
            build("b51399", "51399", "0.5.13", "WAITING_FOR_BETA_REVIEW"),
            build("b51199", "51199", "0.5.9", "IN_BETA_TESTING"),
        ]
        reviews = {"b51399": "WAITING_FOR_REVIEW", "b51199": "APPROVED"}
        in_group = ["t51799", "b51699", "b51399", "b51199"]
        client = FakeClient(builds, reviews, in_group=in_group)
        result = tf.run(client, APP, GROUP)
        # Nothing withdrawn, nothing expired: only the new train's first build is submitted.
        self.assertEqual(client.writes(), [("POST", "/betaAppReviewSubmissions")])
        self.assertEqual((result["submit"]["id"], result["waiting"], result["expire"]), ("t51799", None, []))
        self.assertEqual(result["above_train"], [])

    def test_the_app_stores_own_builds_are_never_touched(self):
        # Two releases later: the train's review is over, and the store builds of both are not the queue's.
        builds = [
            build("s51899", "51899", "0.5.18", None, processing="FAILED"),
            build("t51899", "51899", "0.9.0", "READY_FOR_BETA_SUBMISSION"),
            build("s51799", "51799", "0.5.17", "READY_FOR_BETA_SUBMISSION"),
            build("t51799", "51799", "0.9.0", "IN_BETA_TESTING"),
        ]
        client = FakeClient(builds, {"t51799": "APPROVED"}, in_group=["t51899", "t51799"])
        result = tf.run(client, APP, GROUP)
        self.assertEqual(client.writes(), [("POST", "/betaAppReviewSubmissions")])
        self.assertEqual((result["submit"]["id"], result["broken"], result["expire"]), ("t51899", None, []))

    def test_only_the_newest_waiting_upload_survives_and_the_build_in_review_is_never_expired(self):
        builds = [
            build("b41099", "41099", "0.4.8", "READY_FOR_BETA_SUBMISSION"),
            build("b40999", "40999", "0.4.8", "READY_FOR_BETA_SUBMISSION"),
        ] + NOW
        client = FakeClient(builds, NOW_REVIEWS)
        result = tf.run(client, APP, GROUP)
        self.assertEqual(client.writes(), [("PATCH", "/builds/b40999")])
        self.assertEqual(result["waiting"]["build_number"], "41099")
        self.assertEqual([(r["build_number"], r["done"]) for r in result["expire"]], [("40999", True)])

    def test_once_the_review_is_approved_the_newest_waiting_build_is_submitted(self):
        builds = [
            build("b41099", "41099", "0.4.9", "READY_FOR_BETA_SUBMISSION"),
            build("b40999", "40999", "0.4.9", "READY_FOR_BETA_SUBMISSION"),
            build("b40899", "40899", "0.4.8", "IN_BETA_TESTING"),
            build("b40599", "40599", "0.4.5", "IN_BETA_TESTING"),
        ]
        client = FakeClient(builds, {"b40899": "APPROVED", "b40599": "APPROVED"})
        result = tf.run(client, APP, GROUP)
        self.assertEqual(client.writes(), [("POST", "/betaAppReviewSubmissions"), ("PATCH", "/builds/b40999")])
        posted = [b for m, _, b in client.calls if m == "POST"][0]
        self.assertEqual(posted["data"]["relationships"]["build"]["data"], {"type": "builds", "id": "b41099"})
        self.assertEqual((result["submit"]["build_number"], result["submit"]["done"]), ("41099", True))
        # The approved 0.4.5 below the newest approved one is left alone.
        self.assertNotIn(("PATCH", "/builds/b40599"), client.writes())

    def test_a_rejected_review_lets_the_newer_build_through_and_alone_does_nothing(self):
        builds = [
            build("b40999", "40999", "0.4.9", "READY_FOR_BETA_SUBMISSION"),
            build("b40899", "40899", "0.4.8", "BETA_REJECTED"),
            build("b40599", "40599", "0.4.5", "IN_BETA_TESTING"),
        ]
        reviews = {"b40899": "REJECTED", "b40599": "APPROVED"}
        client = FakeClient(builds, reviews)
        self.assertEqual(tf.run(client, APP, GROUP)["submit"]["build_number"], "40999")
        self.assertEqual(client.writes(), [("POST", "/betaAppReviewSubmissions")])
        client = FakeClient(builds[1:], reviews)
        result = tf.run(client, APP, GROUP)
        self.assertEqual((client.writes(), result["submit"], result["expire"]), ([], None, []))
        # A build older than the rejected one is not resubmitted either.
        client = FakeClient([builds[1], build("b40700", "40700", "0.4.7", "READY_FOR_BETA_SUBMISSION"), builds[2]], reviews)
        self.assertIsNone(tf.run(client, APP, GROUP)["submit"])
        self.assertEqual(client.writes(), [])

    def test_a_train_build_is_named_by_its_build_number(self):
        # A train that sorts below live builds (a bare 0.4 under 0.4.8 and 0.4.5) is reported; the pinned
        # trains (client/ios/project.yml MEWLA_TESTFLIGHT_VERSION) never are, see the next test.
        builds = [build("b40999", "40999", "0.4", "READY_FOR_BETA_SUBMISSION")] + NOW
        client = FakeClient(builds, NOW_REVIEWS)
        result = tf.run(client, APP, GROUP)
        self.assertEqual((result["submit"]["build_number"], result["submit"]["release"]), ("40999", "0.4.9"))
        text = tf.markdown(result)
        self.assertIn("- Submit: 0.4.9 (40999, TestFlight 0.4), submitted", text)
        # 0.4.8 and 0.4.5 have a higher marketing version than the train, so TestFlight lists them above it.
        self.assertEqual(numbers(result["above_train"]), ["40899", "40599"])
        self.assertIn("- Listed above the newest build in TestFlight (higher marketing version): "
                      "0.4.8 (40899), 0.4.5 (40599)", text)

    def test_the_pinned_0_4_9_train_is_listed_newest(self):
        builds = [build("b40999", "40999", "0.4.9", "READY_FOR_BETA_SUBMISSION")] + NOW
        result = tf.run(FakeClient(builds, NOW_REVIEWS), APP, GROUP)
        self.assertEqual(result["submit"]["build_number"], "40999")
        self.assertEqual(result["above_train"], [])
        later = [build("b41099", "41099", "0.4.9", "READY_FOR_BETA_SUBMISSION"),
                 build("b40999", "40999", "0.4.9", "IN_BETA_TESTING"),
                 build("b40899", "40899", "0.4.8", "IN_BETA_TESTING"),
                 build("b40599", "40599", "0.4.5", "IN_BETA_TESTING")]
        approved = {"b40999": "APPROVED", "b40899": "APPROVED", "b40599": "APPROVED"}
        result = tf.run(FakeClient(later, approved), APP, GROUP)
        self.assertEqual((result["submit"]["release"], result["above_train"]), ("0.4.10", []))
        self.assertIn("0.4.10 (41099, TestFlight 0.4.9)", tf.markdown(result))

    def test_the_next_build_of_a_train_is_submitted_once_its_first_is_approved(self):
        builds = [
            build("b41099", "41099", "0.4.9", "READY_FOR_BETA_SUBMISSION"),
            build("b40999", "40999", "0.4.9", "IN_BETA_TESTING"),
        ]
        client = FakeClient(builds, {"b40999": "APPROVED"})
        result = tf.run(client, APP, GROUP)
        self.assertEqual(client.writes(), [("POST", "/betaAppReviewSubmissions")])
        self.assertEqual(result["submit"]["release"], "0.4.10")
        self.assertEqual(result["above_train"], [])

    def test_a_new_train_is_not_outranked(self):
        builds = [build("b50099", "50099", "0.5", "READY_FOR_BETA_SUBMISSION")] + NOW
        result = tf.run(FakeClient(builds, {"b40599": "APPROVED", "b40899": "APPROVED"}), APP, GROUP)
        self.assertEqual(result["above_train"], [])

    def test_a_build_not_ready_or_outside_the_group_is_not_submitted(self):
        approved = build("b40599", "40599", "0.4.5", "IN_BETA_TESTING")
        for row, in_group in (
            (build("b40999", "40999", "0.4.9", "MISSING_EXPORT_COMPLIANCE"), None),
            (build("b40999", "40999", "0.4.9", "PROCESSING", processing="PROCESSING"), None),
            (build("b40999", "40999", "0.4.9", "READY_FOR_BETA_SUBMISSION"), ["b40599"]),
        ):
            client = FakeClient([row, approved], {"b40599": "APPROVED"}, in_group=in_group)
            result = tf.run(client, APP, GROUP)
            self.assertEqual((client.writes(), result["submit"]), ([], None))

    def test_nothing_at_or_below_the_newest_approved_build_is_expired(self):
        builds = [
            build("b40999", "40999", "0.4.9", "READY_FOR_BETA_SUBMISSION"),
            build("b40599", "40599", "0.4.5", "IN_BETA_TESTING"),
            build("b40400", "40400", "0.4.4", "READY_FOR_BETA_SUBMISSION"),
            build("b40300", "40300", "0.4.3", "BETA_APPROVED"),
        ]
        client = FakeClient(builds, {"b40599": "APPROVED", "b40300": "APPROVED"})
        result = tf.run(client, APP, GROUP)
        self.assertEqual(client.writes(), [("POST", "/betaAppReviewSubmissions")])
        self.assertEqual(result["expire"], [])

    def test_a_missing_external_state_is_looked_up(self):
        builds = [build("b40999", "40999", "0.4.9", None)] + NOW
        client = FakeClient(builds, NOW_REVIEWS, lookups={"b40999": "READY_FOR_BETA_SUBMISSION"})
        self.assertEqual(tf.run(client, APP, GROUP)["submit"]["external"], "READY_FOR_BETA_SUBMISSION")
        self.assertEqual([query(p)["filter[build]"] for p in gets(client, "/buildBetaDetails?")], ["b40999"])

    def test_a_preview_with_many_live_builds_is_read_in_a_few_batched_requests(self):
        # ~130 live builds, as the Preview had on 2026-12-14: once per build was ~270 requests a run.
        approved = [build(f"b{n}", str(n), "0.4", None) for n in range(48000, 47870, -1)]
        lookups = {b["id"]: "IN_BETA_TESTING" for b, _ in approved}
        reviews = {b["id"]: "APPROVED" for b, _ in approved}
        builds = [build("b48099", "48099", "0.4", "READY_FOR_BETA_SUBMISSION")] + approved
        client = FakeClient(builds, reviews, lookups=lookups)
        result = tf.run(client, APP, GROUP)
        self.assertEqual(result["submit"]["build_number"], "48099")
        self.assertEqual(result["approved"]["build_number"], "48000")
        reads = [p for m, p, _ in client.calls if m == "GET"]
        self.assertEqual(len(gets(client, "/buildBetaDetails?")), 3)
        self.assertEqual(len(gets(client, "/betaAppReviewSubmissions?")), 3)
        self.assertLess(len(reads), 10)
        asked = [i for p in gets(client, "/betaAppReviewSubmissions?") for i in query(p)["filter[build]"].split(",")]
        self.assertEqual(sorted(asked), sorted(b["id"] for b, _ in builds))

    def test_a_list_is_read_to_its_last_page(self):
        pages = {
            "/betaAppReviewSubmissions?filter%5Bbuild%5D=a": {
                "data": [{"attributes": {"betaReviewState": "APPROVED"},
                          "relationships": {"build": {"data": {"type": "builds", "id": "a"}}}}],
                "links": {"next": f"{tf.asc_upload.API_ROOT}/betaAppReviewSubmissions?cursor=Mg"}},
            "/betaAppReviewSubmissions?cursor=Mg": {
                "data": [{"attributes": {"betaReviewState": "IN_REVIEW"},
                          "relationships": {"build": {"data": {"type": "builds", "id": "b"}}}},
                         {"attributes": {"betaReviewState": "REJECTED"},
                          "relationships": {"build": {"data": {"type": "builds", "id": "a"}}}}]},
        }

        class Pages:
            def api_request(self, method, path, body=None):
                return pages[path]

        documents = tf.pages(Pages(), "/betaAppReviewSubmissions?filter%5Bbuild%5D=a")
        self.assertEqual(len(documents), 2)
        with self.assertRaisesRegex(RuntimeError, "unexpected next page"):
            pages["/x"] = {"data": [], "links": {"next": "https://example.com/v1/x"}}
            tf.pages(Pages(), "/x")

    def test_a_dry_run_only_reads(self):
        builds = [
            build("b41099", "41099", "0.4.10", "READY_FOR_BETA_SUBMISSION"),
            build("b40999", "40999", "0.4.10", "READY_FOR_BETA_SUBMISSION"),
            build("b40599", "40599", "0.4.5", "IN_BETA_TESTING"),
        ]
        client = FakeClient(builds, {"b40599": "APPROVED"})
        result = tf.run(client, APP, GROUP, dry_run=True)
        self.assertEqual({m for m, _, _ in client.calls}, {"GET"})
        self.assertEqual((result["submit"]["build_number"], numbers(result["expire"])), ("41099", ["40999"]))
        text = tf.markdown(result)
        self.assertIn("(dry run)", text)
        self.assertIn("0.4.10 (41099), would submit", text)
        self.assertIn("0.4.9 (40999, TestFlight 0.4.10) would expire", text)
        self.assertFalse(tf.failed(result))
        with self.assertRaises(RuntimeError):
            tf.ReadOnly(client).api_request("PATCH", "/builds/b1", {})

    def test_a_refusal_fails_the_run_and_a_lost_race_does_not(self):
        builds = [
            build("b41099", "41099", "0.4.10", "READY_FOR_BETA_SUBMISSION"),
            build("b40999", "40999", "0.4.10", "READY_FOR_BETA_SUBMISSION"),
            build("b40599", "40599", "0.4.5", "IN_BETA_TESTING"),
        ]
        client = FakeClient(builds, {"b40599": "APPROVED"}, refuse={"b40999"})
        result = tf.run(client, APP, GROUP)
        self.assertTrue(result["submit"]["done"])
        self.assertEqual((result["expire"][0]["status"], result["expire"][0]["done"]), (409, False))
        self.assertTrue(tf.failed(result))
        self.assertIn("refused (HTTP 409)", tf.markdown(result))
        client = FakeClient(builds, {"b40599": "APPROVED"}, refuse={"b41099"})
        self.assertTrue(tf.failed(tf.run(client, APP, GROUP)))
        # The release and the hourly job submitted it at once: the other one's submission counts.
        client = FakeClient(builds[:1] + builds[2:], {"b40599": "APPROVED"}, race=True)
        result = tf.run(client, APP, GROUP)
        self.assertEqual((result["submit"]["status"], result["submit"]["done"]), (409, True))
        self.assertFalse(tf.failed(result))

    def test_a_build_still_processing_is_not_yet_and_a_failed_one_fails_with_its_state(self):
        approved = build("b40599", "40599", "0.4.5", "IN_BETA_TESTING")
        row = build("b40999", "40999", "0.4.9", "PROCESSING", processing="PROCESSING")
        client = FakeClient([row, approved], {"b40599": "APPROVED"})
        result = tf.run(client, APP, GROUP)
        self.assertEqual((client.writes(), result["submit"], numbers([result["processing"]])), ([], None, ["40999"]))
        self.assertFalse(tf.failed(result))
        self.assertIn("Processing: 0.4.9 (40999)", tf.markdown(result))
        for state in ("FAILED", "INVALID"):
            row = build("b40999", "40999", "0.4.9", None, processing=state)
            client = FakeClient([row, approved], {"b40599": "APPROVED"})
            result = tf.run(client, APP, GROUP)
            self.assertEqual(client.writes(), [])
            self.assertTrue(tf.failed(result))
            self.assertIn(f"processing state {state}", tf.markdown(result))
        # A newer good build makes the failed older one irrelevant.
        newer = build("b41099", "41099", "0.4.10", "READY_FOR_BETA_SUBMISSION")
        result = tf.run(FakeClient([newer, row, approved], {"b40599": "APPROVED"}), APP, GROUP)
        self.assertFalse(tf.failed(result))

    def test_a_422_invalid_qc_state_on_a_valid_build_is_not_yet(self):
        # Run 48622349295: the build read VALID and READY_FOR_BETA_SUBMISSION, then POST answered 422.
        builds = [build("b46599", "46599", "0.4.9", "READY_FOR_BETA_SUBMISSION"),
                  build("b40599", "40599", "0.4.5", "IN_BETA_TESTING")]
        client = FakeClient(builds, {"b40599": "APPROVED"}, qc={"b46599"})
        result = tf.run(client, APP, GROUP)
        self.assertEqual((result["submit"]["status"], result["submit"]["done"]), (422, True))
        self.assertFalse(tf.failed(result))
        self.assertIn("not yet (HTTP 422", tf.markdown(result))
        client = FakeClient(builds, {"b40599": "APPROVED"})
        self.assertEqual(tf.run(client, APP, GROUP)["submit"]["status"], 201)



class StoreBuild(unittest.TestCase):
    def test_a_build_an_app_store_version_carries_is_never_expired(self):
        rows = [{"build_number": n, "expired": False, "processing": "VALID", "in_group": True,
                 "version": "0.5.0", "review": None, "external": tf.READY} for n in ("50599", "50499", "50399")]
        rows[0].update(review="WAITING_FOR_REVIEW", external="WAITING_FOR_BETA_REVIEW")
        self.assertEqual(["50499", "50399"], [r["build_number"] for r in tf.plan(rows)["expire"]])
        rows[1]["store"] = True
        self.assertEqual(["50399"], [r["build_number"] for r in tf.plan(rows)["expire"]])

if __name__ == "__main__":
    unittest.main()

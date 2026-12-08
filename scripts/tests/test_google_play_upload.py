import base64
import contextlib
import importlib.util
import io
import json
import pathlib
import subprocess
import tempfile
import unittest
import zipfile


SCRIPT = pathlib.Path(__file__).parents[1] / "google-play-upload.py"
SPEC = importlib.util.spec_from_file_location("google_play_upload", SCRIPT)
play = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(play)


def b64url_decode(value: str) -> bytes:
    return base64.urlsafe_b64decode(value + "=" * (-len(value) % 4))


class GooglePlayUploadTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.dir = pathlib.Path(self.tmp.name)
        self.aab = self.dir / "app.aab"
        with zipfile.ZipFile(self.aab, "w") as bundle:
            bundle.writestr("base/manifest/AndroidManifest.xml", b"\x00")

    def tearDown(self):
        self.tmp.cleanup()

    def args(self, *extra):
        return ["--aab", str(self.aab), "--package", "ai.mewla", "--version-code", "54", *extra]

    def test_dry_run_prints_plan_without_credentials(self):
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            self.assertEqual(play.main(self.args("--track", "internal", "--dry-run")), 0)
        text = out.getvalue()
        self.assertIn("no request sent", text)
        self.assertIn("tracks/internal", text)
        self.assertIn('"status": "draft"', text)
        self.assertIn(":commit", text)

    def test_requires_credentials_outside_dry_run(self):
        with self.assertRaises(SystemExit):
            play.main(self.args("--track", "alpha"))

    def test_refuses_production_and_non_bundles(self):
        with self.assertRaises(SystemExit):
            play.main(self.args("--track", "production", "--dry-run"))
        self.aab.write_bytes(b"not a zip")
        with self.assertRaises(SystemExit):
            play.main(self.args("--track", "internal", "--dry-run"))

    def test_track_body_names_one_release(self):
        self.assertEqual(
            play.track_body("alpha", 54, "completed", "0.2.14"),
            {"track": "alpha", "releases": [{"name": "0.2.14", "versionCodes": ["54"], "status": "completed"}]},
        )

    def test_jwt_is_rs256_signed_for_the_android_publisher_scope(self):
        key = self.dir / "key.pem"
        pub = self.dir / "pub.pem"
        subprocess.run(["openssl", "genpkey", "-algorithm", "RSA", "-pkeyopt", "rsa_keygen_bits:2048",
                        "-out", str(key)], check=True, capture_output=True)
        subprocess.run(["openssl", "pkey", "-in", str(key), "-pubout", "-out", str(pub)], check=True)
        account = {"client_email": "ci@example.iam.gserviceaccount.com",
                   "private_key": key.read_text(), "token_uri": "https://oauth2.googleapis.com/token"}
        token = play.signed_jwt(account, 1_700_000_000)
        header, claims, signature = token.split(".")
        self.assertEqual(json.loads(b64url_decode(header))["alg"], "RS256")
        payload = json.loads(b64url_decode(claims))
        self.assertEqual(payload["scope"], play.SCOPE)
        self.assertEqual(payload["exp"] - payload["iat"], 3600)
        sig = self.dir / "sig"
        sig.write_bytes(b64url_decode(signature))
        verified = subprocess.run(["openssl", "dgst", "-sha256", "-verify", str(pub), "-signature", str(sig)],
                                  input=f"{header}.{claims}".encode(), capture_output=True)
        self.assertEqual(verified.returncode, 0, verified.stderr)

    def test_service_account_must_be_complete(self):
        path = self.dir / "sa.json"
        path.write_text(json.dumps({"type": "service_account", "client_email": "x"}))
        with self.assertRaises(SystemExit):
            play.load_service_account(path)

    def test_release_notes_ride_the_release_and_are_capped(self):
        self.assertEqual(
            play.track_body("alpha", 54, "completed", "0.2.14", "• One")["releases"][0]["releaseNotes"],
            [{"language": "en-US", "text": "• One"}],
        )
        notes = self.dir / "notes.txt"
        notes.write_text("x" * 501)
        with self.assertRaises(SystemExit):
            play.read_notes(notes)
        notes.write_text("x" * 500 + "\n")
        self.assertEqual(len(play.read_notes(notes)), 500)
        self.assertEqual(play.read_notes(None), "")

    def fake_play(self, tracks, calls):
        """request() standing in for Play: an edit that reads `tracks`, takes the bundle and commits."""
        state = {"tracks": tracks}

        def fake(method, url, token=None, body=None, content_type="application/json", timeout=120):
            calls.append((method, url.split("/applications/")[-1]))
            if url.endswith("/edits") and method == "POST":
                return {"id": "e1"}
            if url.endswith("/tracks") and method == "GET":
                return {"tracks": state["tracks"]}
            if "/testers/" in url:
                return {"googleGroups": ["mewla-testers@googlegroups.com"]}
            if "bundles" in url:
                return {"versionCode": 46099, "sha256": __import__("hashlib").sha256(self.aab.read_bytes()).hexdigest()}
            if method == "PUT":
                state["put"] = json.loads(body)
                return {}
            if url.endswith(":commit"):
                state["tracks"] = [t for t in state["tracks"] if t["track"] != "alpha"] + [state["put"]]
                return {}
            return {}
        return fake

    def upload(self, tracks, version_code="46099"):
        calls = []
        key = self.dir / "sa.json"
        key.write_text(json.dumps({"type": "service_account", "client_email": "a@b", "private_key": "k", "token_uri": "https://t"}))
        saved = play.request, play.access_token
        play.request, play.access_token = self.fake_play(tracks, calls), lambda account: "tok"
        out = io.StringIO()
        try:
            with contextlib.redirect_stdout(out):
                code = play.main(["--aab", str(self.aab), "--package", "ai.mewla", "--version-code", version_code,
                                  "--track", "alpha", "--release-status", "completed", "--service-account", str(key)])
        finally:
            play.request, play.access_token = saved
        return code, out.getvalue(), calls

    ALPHA_45901 = [{"track": "alpha", "releases": [{"name": "0.4.59-beta.1", "versionCodes": ["45901"], "status": "completed"}]}]

    def test_a_newer_code_uploads_and_is_read_back_from_the_track(self):
        code, text, calls = self.upload(self.ALPHA_45901)
        self.assertEqual(code, 0)
        self.assertIn("ok: track alpha shows versionCode 46099", text)
        self.assertIn(("POST", "ai.mewla/edits/e1:commit"), calls)
        # The read-back is a second edit, deleted again.
        self.assertEqual([c for c in calls if c == ("POST", "ai.mewla/edits")].__len__(), 2)
        self.assertEqual(calls[-1], ("DELETE", "ai.mewla/edits/e1"))

    def test_a_code_the_track_already_has_is_done_and_uploads_nothing(self):
        have = [{"track": "alpha", "releases": [{"versionCodes": ["46099"], "status": "completed"}]}]
        code, text, calls = self.upload(have)
        self.assertEqual(code, 0)
        self.assertIn("already carries versionCode 46099", text)
        self.assertFalse([c for c in calls if "bundles" in c[1] or c[1].endswith(":commit")])

    def test_a_code_not_above_one_on_any_track_is_refused(self):
        with self.assertRaisesRegex(SystemExit, "not above 45901"):
            self.upload(self.ALPHA_45901, version_code="45900")
        internal = [{"track": "internal", "releases": [{"versionCodes": ["46099"]}]}]
        with self.assertRaisesRegex(SystemExit, "not above 46099"):
            self.upload(internal + self.ALPHA_45901)

    def test_status_lists_the_tracks_and_the_testers(self):
        calls = []
        key = self.dir / "sa.json"
        key.write_text(json.dumps({"type": "service_account", "client_email": "a@b", "private_key": "k", "token_uri": "https://t"}))
        saved = play.request, play.access_token
        play.request, play.access_token = self.fake_play(self.ALPHA_45901, calls), lambda account: "tok"
        out = io.StringIO()
        try:
            with contextlib.redirect_stdout(out):
                self.assertEqual(play.main(["--status", "--package", "ai.mewla", "--service-account", str(key)]), 0)
        finally:
            play.request, play.access_token = saved
        self.assertIn("track alpha: 0.4.59-beta.1 versionCodes=45901 status=completed", out.getvalue())
        self.assertIn("mewla-testers@googlegroups.com", out.getvalue())
        self.assertEqual(calls[-1], ("DELETE", "ai.mewla/edits/e1"))


if __name__ == "__main__":
    unittest.main()

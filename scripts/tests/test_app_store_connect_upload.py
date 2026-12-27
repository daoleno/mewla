import base64
import hashlib
import http.client
import importlib.util
import io
import json
import pathlib
import subprocess
import tempfile
import unittest
import urllib.error
from unittest import mock


SCRIPT = pathlib.Path(__file__).parents[1] / "app-store-connect-upload.py"
SPEC = importlib.util.spec_from_file_location("asc_upload", SCRIPT)
asc_upload = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(asc_upload)


def decode_segment(segment):
    return json.loads(base64.urlsafe_b64decode(segment + "=" * (-len(segment) % 4)))


def raw_to_der(signature):
    def integer(value):
        value = value.lstrip(b"\x00") or b"\x00"
        if value[0] & 0x80:
            value = b"\x00" + value
        return b"\x02" + bytes([len(value)]) + value

    body = integer(signature[:32]) + integer(signature[32:])
    return b"\x30" + bytes([len(body)]) + body


class Response:
    def __init__(self, body=b""):
        self.body = body

    def __enter__(self):
        return self

    def __exit__(self, *_args):
        return False

    def read(self):
        return self.body


class BuildUploadTests(unittest.TestCase):
    def setUp(self):
        self.temp_dir = tempfile.TemporaryDirectory()
        self.root = pathlib.Path(self.temp_dir.name)
        self.key = self.root / "synthetic.p8"
        subprocess.run(
            ["openssl", "ecparam", "-name", "prime256v1", "-genkey", "-noout", "-out", self.key],
            check=True,
            capture_output=True,
        )
        self.ipa = self.root / "Mewla.ipa"
        self.ipa_bytes = b"synthetic ipa bytes"
        self.ipa.write_bytes(self.ipa_bytes)
        self.requests = []

    def tearDown(self):
        self.temp_dir.cleanup()

    def open(self, request, timeout):
        self.requests.append(request)
        if request.full_url.endswith("/buildUploads"):
            return Response(b'{"data":{"id":"upload-1"}}')
        if request.full_url.endswith("/buildUploadFiles"):
            body = {
                "data": {
                    "id": "file-1",
                    "attributes": {
                        "uploadOperations": [{
                            "url": "https://upload.example/part",
                            "method": "PUT",
                            "offset": 0,
                            "length": self.ipa.stat().st_size,
                            "requestHeaders": [{"name": "x-apple-test", "value": "reserved"}],
                        }]
                    },
                }
            }
            return Response(json.dumps(body).encode())
        if request.full_url == "https://upload.example/part":
            return Response()
        if request.full_url.endswith("/buildUploadFiles/file-1"):
            return Response(b'{"data":{"id":"file-1"}}')
        if request.full_url.endswith("/buildUploads/upload-1"):
            return Response(b'{"data":{"attributes":{"state":{"state":"COMPLETE"}}}}')
        raise AssertionError(request.full_url)

    def test_individual_jwt_has_no_issuer_and_valid_raw_es256_signature(self):
        token = asc_upload.make_individual_jwt("SYNTHETIC", self.key, now=1_700_000_000)
        encoded_header, encoded_payload, encoded_signature = token.split(".")
        header, payload = decode_segment(encoded_header), decode_segment(encoded_payload)
        signature = base64.urlsafe_b64decode(encoded_signature + "=" * (-len(encoded_signature) % 4))
        self.assertEqual(header, {"alg": "ES256", "kid": "SYNTHETIC", "typ": "JWT"})
        self.assertEqual(payload["sub"], "user")
        self.assertNotIn("iss", payload)
        self.assertEqual(payload["aud"], "appstoreconnect-v1")
        self.assertEqual(payload["exp"] - payload["iat"], 600)
        self.assertEqual(len(signature), 64)

        public_key, signature_path, message_path = self.root / "pub", self.root / "sig", self.root / "msg"
        subprocess.run(["openssl", "pkey", "-in", self.key, "-pubout", "-out", public_key], check=True)
        signature_path.write_bytes(raw_to_der(signature))
        message_path.write_bytes(f"{encoded_header}.{encoded_payload}".encode())
        verified = subprocess.run(
            ["openssl", "dgst", "-sha256", "-verify", public_key, "-signature", signature_path, message_path],
            capture_output=True,
            text=True,
        )
        self.assertEqual(verified.returncode, 0, verified.stderr)

    def test_a_401_is_sent_again_with_a_new_token_a_bounded_number_of_times(self):
        def client_answering(statuses):
            seen, waits = [], []

            def open_request(request, timeout):
                seen.append(request.get_header("Authorization"))
                status = statuses[len(seen) - 1]
                if status == 200:
                    return Response(b'{"data":[]}')
                raise urllib.error.HTTPError(
                    request.full_url, status, "error",
                    {"Date": "Tue, 14 Nov 2023 22:13:20 GMT", "X-Rate-Limit": "user-hour-lim:3600;user-hour-rem:3500;"}, io.BytesIO(b'{"errors":[{"status":"%d"}]}' % status),
                )

            client = asc_upload.AppStoreConnectClient("SYNTHETIC", self.key, opener=open_request, sleep=waits.append)
            return client, seen, waits

        client, seen, waits = client_answering([401, 401, 200])
        with mock.patch("sys.stderr", new_callable=io.StringIO) as stderr, \
                mock.patch.object(asc_upload.time, "time", side_effect=[1_700_000_000, 1_700_000_003, 1_700_000_009]):
            self.assertEqual(client.api_request("GET", "/builds?filter[app]=1"), {"data": []})
        self.assertEqual(len(seen), 3)
        self.assertEqual(len(set(seen)), 3, "every attempt is signed anew")
        self.assertEqual(waits, [2.0, 5.0])
        self.assertEqual((client.requests, client.unauthorized), (3, 2))
        self.assertIn("GET /builds, HTTP 401", stderr.getvalue())
        self.assertIn("token iat minus Apple's Date +0 s", stderr.getvalue())
        self.assertNotIn("filter[app]", stderr.getvalue())
        self.assertNotIn("Bearer", stderr.getvalue())
        self.assertIn("last X-Rate-Limit user-hour-lim:3600;user-hour-rem:3500;", client.summary())

        client, seen, waits = client_answering([401, 401, 401, 401, 200])
        with mock.patch("sys.stderr", new_callable=io.StringIO):
            with self.assertRaises(asc_upload.AppStoreConnectHTTPError) as raised:
                client.api_request("POST", "/betaAppReviewSubmissions", {"data": {}})
        self.assertEqual(raised.exception.status, 401)
        self.assertEqual((len(seen), waits), (4, [2.0, 5.0, 10.0]))

        client, seen, waits = client_answering([403, 200])
        with mock.patch("sys.stderr", new_callable=io.StringIO):
            with self.assertRaises(asc_upload.AppStoreConnectHTTPError) as raised:
                client.api_request("GET", "/apps/1")
        self.assertEqual((raised.exception.status, len(seen), waits), (403, 1, []))

    def test_a_429_waits_as_retry_after_says_a_bounded_number_of_times(self):
        def client_answering(statuses, retry_after=None):
            seen, waits = [], []

            def open_request(request, timeout):
                seen.append(request.full_url)
                status = statuses[len(seen) - 1]
                if status == 200:
                    return Response(b'{"data":[]}')
                headers = {"Retry-After": retry_after} if retry_after is not None else {}
                raise urllib.error.HTTPError(request.full_url, status, "error", headers, io.BytesIO(b"{}"))

            return asc_upload.AppStoreConnectClient("SYNTHETIC", self.key, opener=open_request, sleep=waits.append), seen, waits

        with mock.patch("sys.stderr", new_callable=io.StringIO) as stderr:
            client, seen, waits = client_answering([429, 429, 200], retry_after="7")
            self.assertEqual(client.api_request("GET", "/builds"), {"data": []})
            self.assertEqual((len(seen), waits, client.rate_limited), (3, [7.0, 7.0], 2))
            self.assertIn("Retry-After: 7", stderr.getvalue())
            self.assertIn("2 answered 429", client.summary())

            client, seen, waits = client_answering([429, 429, 429, 429, 200])
            with self.assertRaises(asc_upload.AppStoreConnectHTTPError) as raised:
                client.api_request("GET", "/builds")
            self.assertEqual((raised.exception.status, len(seen), waits), (429, 4, [5.0, 15.0, 30.0]))

            client, seen, waits = client_answering([429, 200], retry_after="3600")
            with self.assertRaises(asc_upload.AppStoreConnectHTTPError):
                client.api_request("GET", "/builds")
            self.assertEqual((len(seen), waits), (1, []))

        with mock.patch.object(asc_upload.time, "time", return_value=1_700_000_000):
            self.assertEqual(asc_upload.retry_after_seconds({"Retry-After": "Tue, 14 Nov 2023 22:13:30 GMT"}, 5.0), 10.0)
        self.assertEqual(asc_upload.retry_after_seconds({"Retry-After": "soon"}, 5.0), 5.0)
        self.assertEqual(asc_upload.retry_after_seconds({}, 15.0), 15.0)

    def test_only_a_read_is_sent_again_after_a_server_error_or_a_broken_connection(self):
        def client_answering(answers):
            seen, waits = [], []

            def open_request(request, timeout):
                seen.append((request.get_method(), request.get_header("Authorization")))
                answer = answers[len(seen) - 1]
                if isinstance(answer, int):
                    raise urllib.error.HTTPError(request.full_url, answer, "error", {}, io.BytesIO(b"{}"))
                if isinstance(answer, Exception):
                    raise answer
                return answer

            client = asc_upload.AppStoreConnectClient("SYNTHETIC", self.key, opener=open_request, sleep=waits.append)
            return client, seen, waits

        class BrokenAnswer(Response):
            def read(self, *args):
                raise http.client.IncompleteRead(b'{"da')

        def ok():
            return Response(b'{"data":[]}')

        def broken():
            return [
                urllib.error.URLError(ConnectionRefusedError(111, "Connection refused")),
                http.client.RemoteDisconnected("Remote end closed connection without response"),
                TimeoutError("The read operation timed out"),
                BrokenAnswer(b""),
            ]

        pauses = [5.0, 15.0, 30.0]
        with mock.patch("sys.stderr", new_callable=io.StringIO) as stderr:
            client, seen, waits = client_answering([500, 502, 503, ok()])
            self.assertEqual(client.api_request("GET", "/betaAppReviewSubmissions?filter[build]=1"), {"data": []})
            self.assertEqual((len(seen), waits), (4, pauses))
            self.assertEqual(len({token for _, token in seen}), 4, "every attempt is signed anew")
            self.assertIn("GET /betaAppReviewSubmissions, HTTP 500", stderr.getvalue())
            self.assertIn("3 reads sent again", client.summary())
            self.assertNotIn("filter[build]", stderr.getvalue())

            client, seen, waits = client_answering([500, 500, 500, 500, ok()])
            with self.assertRaises(asc_upload.AppStoreConnectHTTPError) as raised:
                client.api_request("GET", "/builds")
            self.assertEqual((raised.exception.status, len(seen), waits), (500, 4, pauses))

            for fault in broken():
                with self.subTest(read=repr(fault)):
                    client, seen, waits = client_answering([fault, ok()])
                    self.assertEqual(client.api_request("GET", "/builds"), {"data": []})
                    self.assertEqual((len(seen), waits), (2, [5.0]))
            client, seen, waits = client_answering([*broken(), ok()])
            with self.assertRaisesRegex(RuntimeError, "App Store Connect request failed"):
                client.api_request("GET", "/builds")
            self.assertEqual((len(seen), waits), (4, pauses))

            # What changes something at Apple is sent once: it may have been carried out although its answer was lost.
            for method in ("POST", "PATCH", "DELETE"):
                for fault in (500, 503, *broken()):
                    with self.subTest(method=method, fault=repr(fault)):
                        client, seen, waits = client_answering([fault, ok()])
                        with self.assertRaises(RuntimeError):
                            client.api_request(method, "/betaAppReviewSubmissions", {"data": {}})
                        self.assertEqual((len(seen), waits, client.reads_repeated), (1, [], 0))

    def test_team_jwt_names_its_issuer_and_no_user(self):
        token = asc_upload.make_individual_jwt("SYNTHETIC", self.key, now=1_700_000_000, issuer_id="ISSUER")
        payload = decode_segment(token.split(".")[1])
        self.assertEqual(payload["iss"], "ISSUER")
        self.assertNotIn("sub", payload)
        self.assertEqual(payload["aud"], "appstoreconnect-v1")

    def test_official_build_upload_requests_and_streamed_md5_commit(self):
        client = asc_upload.AppStoreConnectClient("SYNTHETIC", self.key, opener=self.open)
        with mock.patch.object(pathlib.Path, "read_bytes", side_effect=AssertionError("not streaming")):
            upload_id = asc_upload.upload_build(
                client, self.ipa, "6790486708", "0.1.0", "42", poll_seconds=0, max_wait_seconds=1
            )
        self.assertEqual(upload_id, "upload-1")
        api_requests = [request for request in self.requests if request.full_url.startswith(asc_upload.API_ROOT)]
        binary = next(request for request in self.requests if request.full_url.startswith("https://upload.example"))
        for request in api_requests:
            token = request.get_header("Authorization").removeprefix("Bearer ")
            payload = decode_segment(token.split(".")[1])
            self.assertEqual(payload["sub"], "user")
            self.assertNotIn("iss", payload)
        self.assertIsNone(binary.get_header("Authorization"))
        self.assertEqual(binary.get_header("X-apple-test"), "reserved")
        self.assertEqual(binary.data, self.ipa_bytes)
        create_upload = json.loads(api_requests[0].data)["data"]
        self.assertEqual(create_upload["relationships"]["app"]["data"]["id"], "6790486708")
        self.assertEqual(create_upload["attributes"]["cfBundleShortVersionString"], "0.1.0")
        self.assertEqual(create_upload["attributes"]["cfBundleVersion"], "42")
        self.assertEqual(create_upload["attributes"]["platform"], "IOS")
        create_file = json.loads(api_requests[1].data)["data"]["attributes"]
        self.assertEqual(create_file["assetType"], "ASSET")
        self.assertEqual(create_file["uti"], "com.apple.ipa")
        commit = json.loads(api_requests[2].data)["data"]["attributes"]["sourceFileChecksums"]["file"]
        self.assertEqual(commit["algorithm"], "MD5")
        self.assertEqual(commit["hash"], hashlib.md5(self.ipa_bytes, usedforsecurity=False).hexdigest())

    def test_rejects_incomplete_byte_ranges(self):
        with self.assertRaisesRegex(RuntimeError, "complete IPA"):
            asc_upload.validate_operations(
                [{"url": "https://upload", "method": "PUT", "offset": 0, "length": 3}], 4
            )

    def test_prepares_valid_build_for_public_group_and_beta_review(self):
        requests = []

        def open_prepare(request, timeout):
            requests.append(request)
            url = request.full_url
            if "/betaGroups/group-preview/builds?" in url:
                return Response(b'{"data":[]}')
            if url.startswith(f"{asc_upload.API_ROOT}/builds?"):
                return Response(
                    b'{"data":[{"type":"builds","id":"build-5","attributes":{"processingState":"VALID","usesNonExemptEncryption":false}}]}'
                )
            if "/betaAppReviewSubmissions?" in url:
                return Response(b'{"data":[]}')
            if url.endswith("/builds/build-5"):
                return Response(b'{"data":{"type":"builds","id":"build-5"}}')
            if "/apps/6790486708/betaGroups?" in url:
                return Response(
                    b'{"data":[{"type":"betaGroups","id":"group-preview","attributes":{"name":"Mewla Preview","publicLinkEnabled":true,"publicLink":"https://testflight.apple.com/join/rTKCDzMt"}}]}'
                )
            if url.endswith("/betaGroups/group-preview/relationships/builds"):
                return Response()
            if url.endswith("/betaAppReviewSubmissions"):
                return Response(b'{"data":{"type":"betaAppReviewSubmissions","id":"review-5"}}')
            raise AssertionError(url)

        client = asc_upload.AppStoreConnectClient("SYNTHETIC", self.key, opener=open_prepare)
        result = asc_upload.prepare_testflight_build(
            client,
            "6790486708",
            "0.1.0",
            "5",
            "Mewla Preview",
            submit_beta_review=True,
            poll_seconds=0,
            max_wait_seconds=1,
        )
        self.assertEqual(
            result,
            {"build_id": "build-5", "beta_group_id": "group-preview", "review": "review-5"},
        )
        self.assertFalse(
            any(request.method == "PATCH" and request.full_url.endswith("/builds/build-5") for request in requests),
            "an already-set export compliance value must not be patched again",
        )
        attach = next(
            request
            for request in requests
            if request.full_url.endswith("/betaGroups/group-preview/relationships/builds")
        )
        self.assertEqual(json.loads(attach.data)["data"], [{"type": "builds", "id": "build-5"}])
        review = next(
            request for request in requests if request.full_url.endswith("/betaAppReviewSubmissions")
        )
        self.assertEqual(
            json.loads(review.data)["data"]["relationships"]["build"]["data"]["id"],
            "build-5",
        )

    def test_reuses_existing_review_submission(self):
        requests = []

        def open_existing(request, timeout):
            requests.append(request)
            url = request.full_url
            if url.startswith(f"{asc_upload.API_ROOT}/builds?"):
                return Response(
                    b'{"data":[{"type":"builds","id":"build-5","attributes":{"processingState":"VALID","usesNonExemptEncryption":false}}]}'
                )
            if url.endswith("/builds/build-5"):
                return Response(b'{"data":{"type":"builds","id":"build-5"}}')
            if "/apps/6790486708/betaGroups?" in url:
                return Response(
                    b'{"data":[{"type":"betaGroups","id":"group-preview","attributes":{"name":"Mewla Preview","publicLinkEnabled":true}}]}'
                )
            if "/betaGroups/group-preview/builds?" in url:
                return Response(b'{"data":[{"type":"builds","id":"build-5"}]}')
            if "/betaAppReviewSubmissions?" in url:
                return Response(
                    b'{"data":[{"type":"betaAppReviewSubmissions","id":"review-existing","attributes":{"betaReviewState":"IN_REVIEW"}}]}'
                )
            raise AssertionError(url)

        result = asc_upload.prepare_testflight_build(
            asc_upload.AppStoreConnectClient("SYNTHETIC", self.key, opener=open_existing),
            "6790486708",
            "0.1.0",
            "5",
            "Mewla Preview",
            submit_beta_review=True,
            poll_seconds=0,
            max_wait_seconds=1,
        )
        self.assertEqual(result["review"], "review-existing")
        self.assertFalse(
            any(
                request.method == "POST" and request.full_url.endswith("/betaAppReviewSubmissions")
                for request in requests
            )
        )

    def test_accepts_only_verified_already_set_export_compliance_conflict(self):
        requests = []
        build_queries = 0

        def open_conflict(request, timeout):
            nonlocal build_queries
            requests.append(request)
            url = request.full_url
            if url.startswith(f"{asc_upload.API_ROOT}/builds?"):
                build_queries += 1
                compliance = "null" if build_queries == 1 else "false"
                return Response(
                    (
                        '{"data":[{"type":"builds","id":"build-6","attributes":'
                        '{"processingState":"VALID","usesNonExemptEncryption":'
                        f'{compliance}}}}}]}}'
                    ).encode()
                )
            if url.endswith("/builds/build-6"):
                if request.method == "GET":
                    return Response(b'{"data":{"id":"build-6"}}')
                raise urllib.error.HTTPError(url, 409, "conflict", {}, io.BytesIO(b'already set'))
            if "/apps/6790486708/betaGroups?" in url:
                return Response(
                    b'{"data":[{"id":"group-preview","attributes":{"name":"Mewla Preview","publicLinkEnabled":true}}]}'
                )
            if "/betaGroups/group-preview/builds?" in url:
                return Response(b'{"data":[{"id":"build-6"}]}')
            raise AssertionError(url)

        result = asc_upload.prepare_testflight_build(
            asc_upload.AppStoreConnectClient("SYNTHETIC", self.key, opener=open_conflict),
            "6790486708",
            "0.1.0",
            "6",
            "Mewla Preview",
            poll_seconds=0,
            max_wait_seconds=1,
        )
        self.assertEqual(result["build_id"], "build-6")
        self.assertEqual(build_queries, 2)

    def test_retries_export_compliance_while_the_build_resource_is_not_there_yet(self):
        # v0.4.60 (12-08): the list showed the build, its own resource answered 404.
        patches = []

        def open_late(request, timeout):
            url = request.full_url
            if url.startswith(f"{asc_upload.API_ROOT}/builds?"):
                return Response(
                    b'{"data":[{"id":"build-7","attributes":{"processingState":"VALID","usesNonExemptEncryption":null}}]}'
                )
            if url.endswith("/builds/build-7"):
                if request.method == "GET":
                    return Response(b'{"data":{"id":"build-7"}}')
                patches.append(url)
                if len(patches) < 3:
                    raise urllib.error.HTTPError(url, 404, "not found", {}, io.BytesIO(b"{}"))
                return Response(b'{"data":{"id":"build-7"}}')
            if "/apps/6790486708/betaGroups?" in url:
                return Response(
                    b'{"data":[{"id":"group-preview","attributes":{"name":"Mewla Preview","publicLinkEnabled":true}}]}'
                )
            if "/betaGroups/group-preview/builds?" in url:
                return Response(b'{"data":[{"id":"build-7"}]}')
            raise AssertionError(url)

        result = asc_upload.prepare_testflight_build(
            asc_upload.AppStoreConnectClient("SYNTHETIC", self.key, opener=open_late),
            "6790486708", "0.1.0", "7", "Mewla Preview", poll_seconds=0, max_wait_seconds=30,
        )
        self.assertEqual(result["build_id"], "build-7")
        self.assertEqual(len(patches), 3)

        def open_never(request, timeout):
            url = request.full_url
            if url.startswith(f"{asc_upload.API_ROOT}/builds?"):
                return Response(
                    b'{"data":[{"id":"build-7","attributes":{"processingState":"VALID","usesNonExemptEncryption":null}}]}'
                )
            if request.method == "GET":
                return Response(b'{"data":{"id":"build-7"}}')
            raise urllib.error.HTTPError(url, 404, "not found", {}, io.BytesIO(b"{}"))

        with self.assertRaisesRegex(asc_upload.AppStoreConnectHTTPError, "HTTP 404"):
            asc_upload.prepare_testflight_build(
                asc_upload.AppStoreConnectClient("SYNTHETIC", self.key, opener=open_never),
                "6790486708", "0.1.0", "7", "Mewla Preview", poll_seconds=0, max_wait_seconds=0,
            )

    def test_waits_until_the_build_resource_answers_before_using_its_id(self):
        # v0.4.67 (12-11): the list showed the VALID build, its own resource answered 404 on the group
        # attach. The id counts only once GET /builds/{id} finds it (the first ids here stand for the
        # unreadable resource; the same id answering later is covered by the attach retry test).
        lists = 0
        attaches = []

        def open_placeholder(request, timeout):
            nonlocal lists
            url = request.full_url
            if url.startswith(f"{asc_upload.API_ROOT}/builds?"):
                lists += 1
                build_id = "upload-9" if lists < 3 else "build-9"
                return Response(
                    ('{"data":[{"id":"%s","attributes":{"processingState":"VALID","usesNonExemptEncryption":false}}]}' % build_id).encode()
                )
            if url.endswith("/builds/upload-9"):
                raise urllib.error.HTTPError(url, 404, "not found", {}, io.BytesIO(b"{}"))
            if url.endswith("/builds/build-9"):
                return Response(b'{"data":{"id":"build-9"}}')
            if "/apps/6790486708/betaGroups?" in url:
                return Response(
                    b'{"data":[{"id":"group-preview","attributes":{"name":"Mewla Preview","publicLinkEnabled":true}}]}'
                )
            if "/betaGroups/group-preview/builds?" in url:
                return Response(b'{"data":[]}')
            if url.endswith("/betaGroups/group-preview/relationships/builds"):
                attaches.append(json.loads(request.data)["data"][0]["id"])
                return Response()
            raise AssertionError(url)

        result = asc_upload.prepare_testflight_build(
            asc_upload.AppStoreConnectClient("SYNTHETIC", self.key, opener=open_placeholder),
            "6790486708", "0.1.0", "9", "Mewla Preview", poll_seconds=0, max_wait_seconds=30,
        )
        self.assertEqual(result["build_id"], "build-9")
        self.assertEqual(attaches, ["build-9"])

        def open_forever(request, timeout):
            if request.full_url.startswith(f"{asc_upload.API_ROOT}/builds?"):
                return Response(
                    b'{"data":[{"id":"upload-9","attributes":{"processingState":"VALID","usesNonExemptEncryption":false}}]}'
                )
            raise urllib.error.HTTPError(request.full_url, 404, "not found", {}, io.BytesIO(b"{}"))

        with self.assertRaisesRegex(TimeoutError, "still NOT_FOUND"):
            asc_upload.prepare_testflight_build(
                asc_upload.AppStoreConnectClient("SYNTHETIC", self.key, opener=open_forever),
                "6790486708", "0.1.0", "9", "Mewla Preview", poll_seconds=0, max_wait_seconds=0,
            )

    def test_retries_the_group_attach_while_the_build_resource_is_not_there_yet(self):
        attaches = []

        def open_late_attach(request, timeout):
            url = request.full_url
            if url.startswith(f"{asc_upload.API_ROOT}/builds?"):
                return Response(
                    b'{"data":[{"id":"build-8","attributes":{"processingState":"VALID","usesNonExemptEncryption":false}}]}'
                )
            if url.endswith("/builds/build-8"):
                return Response(b'{"data":{"id":"build-8"}}')
            if "/apps/6790486708/betaGroups?" in url:
                return Response(
                    b'{"data":[{"id":"group-preview","attributes":{"name":"Mewla Preview","publicLinkEnabled":true}}]}'
                )
            if "/betaGroups/group-preview/builds?" in url:
                return Response(b'{"data":[]}')
            if url.endswith("/betaGroups/group-preview/relationships/builds"):
                attaches.append(url)
                if len(attaches) < 3:
                    raise urllib.error.HTTPError(url, 404, "not found", {}, io.BytesIO(b"{}"))
                return Response()
            raise AssertionError(url)

        result = asc_upload.prepare_testflight_build(
            asc_upload.AppStoreConnectClient("SYNTHETIC", self.key, opener=open_late_attach),
            "6790486708", "0.1.0", "8", "Mewla Preview", poll_seconds=0, max_wait_seconds=30,
        )
        self.assertEqual(result["build_id"], "build-8")
        self.assertEqual(len(attaches), 3)

    def test_rejects_unverified_export_compliance_conflict(self):
        build_queries = 0

        def open_conflict(request, timeout):
            nonlocal build_queries
            url = request.full_url
            if url.startswith(f"{asc_upload.API_ROOT}/builds?"):
                build_queries += 1
                return Response(
                    b'{"data":[{"id":"build-6","attributes":{"processingState":"VALID","usesNonExemptEncryption":null}}]}'
                )
            if url.endswith("/builds/build-6"):
                if request.method == "GET":
                    return Response(b'{"data":{"id":"build-6"}}')
                raise urllib.error.HTTPError(url, 409, "conflict", {}, io.BytesIO(b'unrelated'))
            raise AssertionError(url)

        with self.assertRaisesRegex(asc_upload.AppStoreConnectHTTPError, "HTTP 409"):
            asc_upload.prepare_testflight_build(
                asc_upload.AppStoreConnectClient("SYNTHETIC", self.key, opener=open_conflict),
                "6790486708",
                "0.1.0",
                "6",
                "Mewla Preview",
                poll_seconds=0,
                max_wait_seconds=1,
            )
        self.assertEqual(build_queries, 2)

    def test_stops_on_rejected_existing_review_submission(self):
        def open_rejected(request, timeout):
            url = request.full_url
            if "/builds?" in url:
                return Response(
                    b'{"data":[{"type":"builds","id":"build-5","attributes":{"processingState":"VALID","usesNonExemptEncryption":false}}]}'
                )
            if url.endswith("/builds/build-5"):
                return Response(b'{"data":{"type":"builds","id":"build-5"}}')
            if "/apps/6790486708/betaGroups?" in url:
                return Response(
                    b'{"data":[{"type":"betaGroups","id":"group-preview","attributes":{"name":"Mewla Preview","publicLinkEnabled":true}}]}'
                )
            if "/betaGroups/group-preview/builds?" in url:
                return Response(b'{"data":[{"type":"builds","id":"build-5"}]}')
            if "/betaAppReviewSubmissions?" in url:
                return Response(
                    b'{"data":[{"id":"review-rejected","attributes":{"betaReviewState":"REJECTED"}}]}'
                )
            raise AssertionError(url)

        with self.assertRaisesRegex(RuntimeError, "REJECTED"):
            asc_upload.prepare_testflight_build(
                asc_upload.AppStoreConnectClient("SYNTHETIC", self.key, opener=open_rejected),
                "6790486708",
                "0.1.0",
                "5",
                "Mewla Preview",
                submit_beta_review=True,
                poll_seconds=0,
                max_wait_seconds=1,
            )

    def test_finds_one_exact_build_and_rejects_ambiguous_identity(self):
        def opener(body):
            return lambda _request, timeout: Response(body)

        client = asc_upload.AppStoreConnectClient(
            "SYNTHETIC",
            self.key,
            opener=opener(b'{"data":[{"id":"build-5"}]}'),
        )
        self.assertEqual(
            asc_upload.exact_build(client, "6790486708", "0.1.0", "5")["id"],
            "build-5",
        )
        ambiguous = asc_upload.AppStoreConnectClient(
            "SYNTHETIC",
            self.key,
            opener=opener(b'{"data":[{"id":"one"},{"id":"two"}]}'),
        )
        with self.assertRaisesRegex(RuntimeError, "multiple builds"):
            asc_upload.exact_build(ambiguous, "6790486708", "0.1.0", "5")

    def test_finds_exact_completed_build_upload(self):
        requests = []

        def open_upload(request, timeout):
            requests.append(request)
            return Response(
                b'{"data":[{"id":"upload-5","attributes":{"state":{"state":"COMPLETE"}}}]}'
            )

        upload = asc_upload.exact_build_upload(
            asc_upload.AppStoreConnectClient("SYNTHETIC", self.key, opener=open_upload),
            "6790486708",
            "0.1.0",
            "5",
        )
        self.assertEqual(upload["id"], "upload-5")
        url = requests[0].full_url
        self.assertIn("/apps/6790486708/buildUploads?", url)
        self.assertIn("filter%5BcfBundleShortVersionString%5D=0.1.0", url)
        self.assertIn("filter%5BcfBundleVersion%5D=5", url)


    def test_a_preview_train_marketing_version_goes_through_unchanged(self):
        # Preview builds carry their train (release_identity.py testflight_version), not the release:
        # 0.4.10 is 0.4.9 (41099). The lookups match on the train and the build number.
        requests = []

        def open_upload(request, timeout):
            requests.append(request)
            return Response(b'{"data":[{"id":"upload-41099","attributes":{"state":"COMPLETE"}}]}')

        client = asc_upload.AppStoreConnectClient("SYNTHETIC", self.key, opener=open_upload)
        self.assertEqual(asc_upload.exact_build_upload(client, "6821246662", "0.4.9", "41099")["id"], "upload-41099")
        self.assertIn("filter%5BcfBundleShortVersionString%5D=0.4.9&", requests[0].full_url)
        self.assertIn("filter%5BcfBundleVersion%5D=41099", requests[0].full_url)
        asc_upload.exact_build(client, "6821246662", "0.4.9", "41099")
        self.assertIn("filter%5BpreReleaseVersion.version%5D=0.4.9&", requests[1].full_url)


if __name__ == "__main__":
    unittest.main()

package modelprofiles

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
)

// codedRouteBase starts a router with one routed Codex session in front of
// upstream and returns the session's loopback base URL.
func codedRouteBase(t *testing.T, upstream func(http.ResponseWriter, *http.Request), opts ...RouterOption) string {
	t.Helper()
	up := newFakeUpstream(t, upstream)
	t.Cleanup(up.Close)
	table := NewRouteTable()
	profile := routedCodex(up.URL, "gpt-5.6-sol", "gpt-5.6-sol")
	state, err := table.BindLaunch("s1", profile, 1, verifiedAuth(profile))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewRouter(table, opts...).Handler())
	t.Cleanup(srv.Close)
	base, err := LoopbackCodexBaseURL(srv.Listener.Addr().String(), state.Binding.RouteID)
	if err != nil {
		t.Fatal(err)
	}
	return base
}

func postCoded(t *testing.T, base, encoding string, body []byte) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/responses", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", encoding)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

// plainJSONUpstream answers 200 after checking the router decoded the body at
// the boundary: no Content-Encoding, plain JSON, the routed model.
func plainJSONUpstream(t *testing.T) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Content-Encoding"); got != "" {
			t.Errorf("upstream must not see Content-Encoding, got %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		var obj map[string]any
		if err := json.Unmarshal(body, &obj); err != nil {
			t.Fatalf("upstream body is not plain JSON: %v", err)
		}
		if obj["model"] != "gpt-5.6-sol" {
			t.Errorf("model=%v", obj["model"])
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}
}

// Defect regressions: Codex >= 0.147 sends POST /v1/responses bodies with
// Content-Encoding gzip, and later zstd. The router decodes gzip/x-gzip, zstd
// (and its zst alias), deflate (zlib-wrapped and raw) and brotli at the
// boundary, and stacked codings ("gzip, zstd" = gzip applied first) in reverse
// order with the JSON rewrite after the final stage; the upstream sees plain
// rewritten JSON with no Content-Encoding header.
func TestRouterDecodedBodiesAreForwarded(t *testing.T) {
	cases := []struct {
		header  string
		codings []string
	}{
		{"gzip", []string{"gzip"}},
		{"x-gzip", []string{"x-gzip"}},
		{"zstd", []string{"zstd"}},
		{"zst", []string{"zst"}},
		{"deflate", []string{"deflate"}},
		{"deflate", []string{"deflate-raw"}},
		{"br", []string{"br"}},
		{"gzip, zstd", []string{"gzip", "zstd"}},
		{"br, zstd", []string{"br", "zstd"}},
	}
	for _, tc := range cases {
		t.Run(tc.header+"/"+strings.Join(tc.codings, "+"), func(t *testing.T) {
			base := codedRouteBase(t, plainJSONUpstream(t))
			status, raw := postCoded(t, base, tc.header, compressStackedForTest(t, tc.codings, `{"model":"gpt-5.6-sol","input":"hi"}`))
			if status != http.StatusOK {
				t.Fatalf("status=%d body=%s", status, raw)
			}
		})
	}
}

// The decompressed size is bounded independently of the compressed size, for
// every codec: a small bomb past the body limit yields 413, not OOM. Stacked
// bombs are bounded at each stage, so the gzip stage of "gzip, zstd" trips it.
func TestRouterCodecBombDecompressedBounded(t *testing.T) {
	cases := []struct {
		header  string
		codings []string
	}{
		{"gzip", []string{"gzip"}},
		{"zstd", []string{"zstd"}},
		{"zst", []string{"zst"}},
		{"deflate", []string{"deflate"}},
		{"deflate", []string{"deflate-raw"}},
		{"br", []string{"br"}},
		{"gzip, zstd", []string{"gzip", "zstd"}},
	}
	for _, tc := range cases {
		t.Run(tc.header+"/"+strings.Join(tc.codings, "+"), func(t *testing.T) {
			base := codedRouteBase(t, func(http.ResponseWriter, *http.Request) { t.Error("bomb must not reach upstream") }, WithRouterMaxBody(1024))
			payload := `{"model":"x","input":"` + strings.Repeat("a", 4096) + `"}`
			if status, _ := postCoded(t, base, tc.header, compressStackedForTest(t, tc.codings, payload)); status != http.StatusRequestEntityTooLarge {
				t.Fatalf("status=%d want 413", status)
			}
		})
	}
}

// Fail closed: a body whose bytes do not match its Content-Encoding, or whose
// coding the router cannot decode, is malformed, never a pass-through to JSON
// rewriting or the upstream.
func TestRouterRejectsBodiesItCannotDecode(t *testing.T) {
	for _, encoding := range []string{"gzip", "zstd", "zst", "deflate", "br", "snappy", "compress", "gzip, snappy", "lz4"} {
		t.Run(encoding, func(t *testing.T) {
			base := codedRouteBase(t, func(http.ResponseWriter, *http.Request) { t.Error("an undecodable body must not reach upstream") })
			status, raw := postCoded(t, base, encoding, []byte(`{"model":"x"}`))
			if status != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s", status, raw)
			}
			if !strings.Contains(string(raw), "request_body_malformed") {
				t.Fatalf("error code missing: %s", raw)
			}
		})
	}
}

// Owner-level end-to-end: a gzip-encoded /v1/responses POST through the real
// loopback listener (what Codex >= 0.147 does) reaches the upstream as plain
// rewritten JSON and returns 200.
func TestOwnerRouterServesGzipResponsesBody(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(plainJSONUpstream(t)))
	t.Cleanup(upstream.Close)

	owner := startTestOwner(t, readyLookup("x"))
	if _, err := owner.UpsertProviderConnection(ProviderConnectionInput{
		ID: "cf-api-fan", Name: "gateway.example", Client: ClientCodex,
		PresetID: ProviderPresetCustom, BaseURL: upstream.URL + "/v1",
		ModelID: "gpt-5.6-sol", Advanced: true,
	}, "", 0, true); err != nil {
		t.Fatal(err)
	}
	plan, err := owner.PrepareLaunch(ExecutorCodex, "cf-api-fan", "codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := owner.CommitLaunch(plan.ProvisionalID, "s1"); err != nil {
		t.Fatal(err)
	}
	state, _ := owner.Table().Get("s1")
	base, err := LoopbackCodexBaseURL(owner.ListenAddr(), state.Binding.RouteID)
	if err != nil {
		t.Fatal(err)
	}
	if status, raw := postCoded(t, base, "gzip", compressBodyForTest(t, "gzip", `{"model":"gpt-5.6-sol","input":"hi"}`)); status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, raw)
	}
}

// compressBodyForTest encodes payload with the given Content-Encoding using
// the same codecs a real client ships: gzip/x-gzip via compress/gzip, zstd and
// its zst alias via klauspost/compress/zstd, deflate via compress/zlib (the
// RFC 1950 zlib wrapper, which is what HTTP deflate means), deflate-raw via
// compress/flate (non-conforming raw streams some clients send), br via
// andybalholm/brotli.
func compressBodyForTest(t *testing.T, encoding, payload string) []byte {
	t.Helper()
	var buf bytes.Buffer
	switch encoding {
	case "gzip", "x-gzip":
		zw := gzip.NewWriter(&buf)
		if _, err := zw.Write([]byte(payload)); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
	case "zstd", "zst":
		zw, err := zstd.NewWriter(&buf)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := zw.Write([]byte(payload)); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
	case "deflate":
		zw := zlib.NewWriter(&buf)
		if _, err := zw.Write([]byte(payload)); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
	case "deflate-raw":
		zw, err := flate.NewWriter(&buf, flate.DefaultCompression)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := zw.Write([]byte(payload)); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
	case "br":
		zw := brotli.NewWriter(&buf)
		if _, err := zw.Write([]byte(payload)); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unsupported test encoding %q", encoding)
	}
	return buf.Bytes()
}

// compressStackedForTest applies codings in application order (the order they
// would appear in a Content-Encoding header), so the first coding is applied
// first and the last one ends up outermost.
func compressStackedForTest(t *testing.T, codings []string, payload string) []byte {
	t.Helper()
	data := []byte(payload)
	for _, coding := range codings {
		data = compressBodyForTest(t, coding, string(data))
	}
	return data
}

// readBoundedBody itself must decode every supported codec (plus raw-DEFLATE
// fallback and stacked codings) so non-router consumers share the fix.
func TestReadBoundedBodyDecodesCodecs(t *testing.T) {
	cases := []struct {
		name    string
		header  string
		codings []string
	}{
		{"gzip", "gzip", []string{"gzip"}},
		{"zstd", "zstd", []string{"zstd"}},
		{"zst alias", "zst", []string{"zst"}},
		{"deflate zlib", "deflate", []string{"deflate"}},
		{"deflate raw fallback", "deflate", []string{"deflate-raw"}},
		{"br", "br", []string{"br"}},
		{"stacked gzip,zstd", "gzip, zstd", []string{"gzip", "zstd"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/r/x/v1/responses", bytes.NewReader(compressStackedForTest(t, tc.codings, `{"model":"m"}`)))
			req.Header.Set("Content-Encoding", tc.header)
			body, decoded, err := readBoundedBody(req, MaxRouteRequestBodyBytes)
			if err != nil {
				t.Fatal(err)
			}
			if !decoded {
				t.Fatalf("%s body must be decoded", tc.header)
			}
			if string(body) != `{"model":"m"}` {
				t.Fatalf("body=%q", body)
			}
		})
	}
}

// identity (and empty) Content-Encoding must stay undecoded pass-through.
func TestReadBoundedBodyIdentityNotDecoded(t *testing.T) {
	for _, encoding := range []string{"", "identity", "Identity"} {
		t.Run(encoding, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/r/x/v1/responses", strings.NewReader(`{"model":"m"}`))
			if encoding != "" {
				req.Header.Set("Content-Encoding", encoding)
			}
			body, decoded, err := readBoundedBody(req, MaxRouteRequestBodyBytes)
			if err != nil {
				t.Fatal(err)
			}
			if decoded {
				t.Fatalf("%q must not be decoded", encoding)
			}
			if string(body) != `{"model":"m"}` {
				t.Fatalf("body=%q", body)
			}
		})
	}
}

// Unsupported codings fail closed at the body reader, not pass-through.
func TestReadBoundedBodyRejectsUnsupportedEncoding(t *testing.T) {
	for _, encoding := range []string{"snappy", "compress", "gzip, snappy"} {
		t.Run(encoding, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/r/x/v1/responses", strings.NewReader(`{"model":"m"}`))
			req.Header.Set("Content-Encoding", encoding)
			_, _, err := readBoundedBody(req, MaxRouteRequestBodyBytes)
			if err == nil {
				t.Fatalf("%q must be rejected", encoding)
			}
			if !strings.Contains(err.Error(), "unsupported content-encoding") {
				t.Fatalf("error=%v", err)
			}
		})
	}
}

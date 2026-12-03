package webui

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"pgregory.net/rapid"
)

// Bug 53d9b8bf4: files that can change under the same name (index.html,
// terminal/ assets) carried no validator, so every terminal open downloaded
// them whole. Property: for any content of such a file, it is served with an
// ETag, and a request answers 304 exactly when its If-None-Match list (any
// order, spacing, weak W/ prefix, or "*") names the tag of the representation
// asked for (gzip or plain).
func TestPropWebUIRevalidatesByETag(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		content := rapid.String().Draw(t, "content")
		var packed bytes.Buffer
		writer := gzip.NewWriter(&packed)
		_, _ = writer.Write([]byte(content))
		_ = writer.Close()
		name := rapid.SampledFrom([]string{"index.html", "terminal/terminal.js", "terminal/vt.wasm"}).Draw(t, "name")
		handler := Handler(fstest.MapFS{name + ".gz": {Data: packed.Bytes()}})
		path := "/" + name

		ask := func(acceptEncoding, ifNoneMatch string) *httptest.ResponseRecorder {
			request := httptest.NewRequest(http.MethodGet, path, nil)
			if acceptEncoding != "" {
				request.Header.Set("Accept-Encoding", acceptEncoding)
			}
			if ifNoneMatch != "" {
				request.Header.Set("If-None-Match", ifNoneMatch)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			return recorder
		}
		encoding := rapid.SampledFrom([]string{"gzip", ""}).Draw(t, "encoding")
		first := ask(encoding, "")
		tag := first.Header().Get("ETag")
		if first.Code != http.StatusOK || tag == "" {
			t.Fatalf("%s served %d with ETag %q", path, first.Code, tag)
		}
		other := ask(map[string]string{"gzip": "", "": "gzip"}[encoding], "").Header().Get("ETag")
		if other == tag {
			t.Fatalf("gzip and plain share the tag %q", tag)
		}

		candidates := rapid.SliceOfN(rapid.SampledFrom([]string{`"x"`, `"abc-gzip"`, other, tag, "*"}), 1, 4).Draw(t, "candidates")
		names := false
		parts := make([]string, len(candidates))
		for i, candidate := range candidates {
			names = names || candidate == tag || candidate == "*"
			if rapid.Bool().Draw(t, "weak") && candidate != "*" {
				candidate = "W/" + candidate
			}
			parts[i] = strings.Repeat(" ", rapid.IntRange(0, 2).Draw(t, "space")) + candidate
		}
		header := strings.Join(parts, ",")
		response := ask(encoding, header)
		if names && (response.Code != http.StatusNotModified || response.Body.Len() != 0) {
			t.Fatalf("If-None-Match %q names %s: got %d with %d bytes", header, tag, response.Code, response.Body.Len())
		}
		if !names && response.Code != http.StatusOK {
			t.Fatalf("If-None-Match %q does not name %s: got %d", header, tag, response.Code)
		}
	})
}

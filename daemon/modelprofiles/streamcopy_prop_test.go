package modelprofiles

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"pgregory.net/rapid"
)

// propChunkReader hands out its chunks one Read at a time, then end.
type propChunkReader struct {
	chunks [][]byte
	end    error
}

func (r *propChunkReader) Read(p []byte) (int, error) {
	for len(r.chunks) > 0 && len(r.chunks[0]) == 0 {
		r.chunks = r.chunks[1:]
	}
	if len(r.chunks) == 0 {
		return 0, r.end
	}
	n := copy(p, r.chunks[0])
	r.chunks[0] = r.chunks[0][n:]
	return n, nil
}

// Bug fce7d38e9: an upstream body that broke mid-stream made streamCopyFlush
// return, and the handler's return ended the chunked response cleanly, so the
// client took the cut stream for a whole answer (a cut zstd SSE stream reached
// Claude Code as ZstdDecompressionError). Property: for any upstream cut into
// any pieces, the client reads exactly the upstream's bytes and a clean end
// when the upstream ended cleanly, and a broken connection (never a clean end)
// when the upstream broke, whatever it had sent before.
func TestPropStreamCopyBreaksClientLikeUpstream(t *testing.T) {
	var mu sync.Mutex
	upstreams := map[string]*propChunkReader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		src := upstreams[req.URL.Query().Get("id")]
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		// As the routes and the Gateway call it.
		if err := streamCopyFlush(w, src); err != nil {
			return
		}
	}))
	defer server.Close()
	client := server.Client()

	n := 0
	rapid.Check(t, func(t *rapid.T) {
		chunks := rapid.SliceOfN(rapid.SliceOfN(rapid.Byte(), 0, 40<<10), 0, 4).Draw(t, "chunks")
		broke := rapid.Bool().Draw(t, "broke")
		var sent []byte
		copied := make([][]byte, len(chunks))
		for i, c := range chunks {
			sent = append(sent, c...)
			copied[i] = bytes.Clone(c)
		}
		end := io.EOF
		if broke {
			end = rapid.SampledFrom([]error{io.ErrUnexpectedEOF, errors.New("connection reset by peer"), errors.New("stream error: INTERNAL_ERROR")}).Draw(t, "cause")
		}
		n++
		id := fmt.Sprint(n)
		mu.Lock()
		upstreams[id] = &propChunkReader{chunks: copied, end: end}
		mu.Unlock()

		resp, err := client.Get(server.URL + "/?id=" + id)
		if err != nil {
			// A connection broken before the headers went out is broken too.
			if !broke {
				t.Fatalf("clean upstream of %d bytes: request failed: %v", len(sent), err)
			}
			return
		}
		got, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		switch {
		case !broke && (readErr != nil || !bytes.Equal(got, sent)):
			t.Fatalf("clean upstream of %d bytes: client read %d bytes, err %v", len(sent), len(got), readErr)
		case broke && readErr == nil:
			t.Fatalf("upstream broke (%v) after %d bytes: client saw a clean end after %d bytes", end, len(sent), len(got))
		case broke && !bytes.HasPrefix(sent, got):
			t.Fatalf("upstream broke: client read bytes the upstream never sent")
		}
	})
}

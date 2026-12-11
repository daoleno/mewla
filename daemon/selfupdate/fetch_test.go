package selfupdate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// archiveServer serves data with Range support (http.ServeContent) and notes
// every request's Range header. cutAt, when positive, cuts the first answer
// that starts at byte 0 after cutAt bytes (the connection drops); noRange
// answers every request with the whole file, as a server that ignores Range.
type archiveServer struct {
	*httptest.Server
	mu     sync.Mutex
	ranges []string
}

func (s *archiveServer) Ranges() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.ranges...)
}

func newArchiveServer(t *testing.T, data []byte, handle func(w http.ResponseWriter, r *http.Request, serve func()) bool) *archiveServer {
	t.Helper()
	s := &archiveServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.ranges = append(s.ranges, r.Header.Get("Range"))
		s.mu.Unlock()
		serve := func() { http.ServeContent(w, r, "archive", time.Time{}, bytes.NewReader(data)) }
		if handle != nil && handle(w, r, serve) {
			return
		}
		serve()
	}))
	t.Cleanup(s.Close)
	return s
}

func testArchive(size int) []byte {
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i*7 + i/251)
	}
	return data
}

func specFor(t *testing.T, server *archiveServer, data []byte) FetchSpec {
	t.Helper()
	sum := sha256.Sum256(data)
	return FetchSpec{URL: server.URL, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:]), Path: filepath.Join(t.TempDir(), "updates", "archive.zip")}
}

func fastRetries(t *testing.T, stall time.Duration) {
	t.Helper()
	oldStall, oldPause := stallTimeout, retryPause
	stallTimeout, retryPause = stall, time.Millisecond
	t.Cleanup(func() { stallTimeout, retryPause = oldStall, oldPause })
}

func cutAfter(w http.ResponseWriter, data []byte, n int) {
	w.Header().Set("Content-Length", fmt.Sprint(len(data)))
	_, _ = w.Write(data[:n])
	w.(http.Flusher).Flush()
	conn, _, err := w.(http.Hijacker).Hijack()
	if err == nil {
		_ = conn.Close()
	}
}

func assertDone(t *testing.T, spec FetchSpec, data []byte) {
	t.Helper()
	got, err := os.ReadFile(spec.Path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("archive on disk: %d bytes, %v", len(got), err)
	}
	if _, err := os.Stat(spec.PartialPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial file left behind: %v", err)
	}
}

func TestFetchTrickleSlowlyButSteadilyCompletes(t *testing.T) {
	fastRetries(t, 600*time.Millisecond) // 6x the gap between writes: Windows CI timers are coarse
	data := testArchive(160)
	server := newArchiveServer(t, data, func(w http.ResponseWriter, r *http.Request, _ func()) bool {
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		for i := 0; i < len(data); i += 10 { // 16 x 100 ms: far longer than the stall limit in all
			_, _ = w.Write(data[i : i+10])
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
		return true
	})
	spec := specFor(t, server, data)
	if err := Fetch(context.Background(), server.Client(), spec); err != nil {
		t.Fatal(err)
	}
	assertDone(t, spec, data)
	if len(server.Ranges()) != 1 {
		t.Fatalf("a steady trickle took %d requests: %v", len(server.Ranges()), server.Ranges())
	}
}

func TestFetchStallStopsAfterTheLinkStaysDeadAndKeepsWhatCame(t *testing.T) {
	fastRetries(t, 150*time.Millisecond)
	data := testArchive(1000)
	server := newArchiveServer(t, data, func(w http.ResponseWriter, r *http.Request, _ func()) bool {
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		if r.Header.Get("Range") == "" {
			_, _ = w.Write(data[:100])
			w.(http.Flusher).Flush()
		} else {
			w.Header().Set("Content-Range", "bytes 100-999/1000")
			w.WriteHeader(http.StatusPartialContent)
			w.(http.Flusher).Flush()
		}
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
		return true
	})
	spec := specFor(t, server, data)
	start := time.Now()
	err := Fetch(context.Background(), server.Client(), spec)
	if !errors.Is(err, ErrStalled) {
		t.Fatalf("Fetch() = %v, want a stall", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("a dead link held Fetch for %s", time.Since(start))
	}
	if got := fileSize(spec.PartialPath()); got != 100 {
		t.Fatalf("partial = %d bytes, want the 100 that came", got)
	}
	if _, err := os.Stat(spec.Path); err == nil {
		t.Fatal("an incomplete archive was put in place")
	}
}

func TestFetchContinuesFromTheByteWhereTheConnectionDropped(t *testing.T) {
	fastRetries(t, time.Second)
	data := testArchive(5000)
	var once sync.Once
	server := newArchiveServer(t, data, func(w http.ResponseWriter, r *http.Request, _ func()) bool {
		cut := false
		once.Do(func() { cut = true })
		if cut {
			cutAfter(w, data, 1234)
			return true
		}
		return false
	})
	spec := specFor(t, server, data)
	if err := Fetch(context.Background(), server.Client(), spec); err != nil {
		t.Fatal(err)
	}
	assertDone(t, spec, data)
	if got := server.Ranges(); len(got) != 2 || got[0] != "" || got[1] != "bytes=1234-" {
		t.Fatalf("requests = %q, want a whole request then bytes=1234-", got)
	}
}

func TestFetchResumesWhatAnEarlierCallLeft(t *testing.T) {
	fastRetries(t, time.Second)
	data := testArchive(5000)
	server := newArchiveServer(t, data, nil)
	spec := specFor(t, server, data)
	if err := os.MkdirAll(filepath.Dir(spec.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spec.PartialPath(), data[:3000], 0o600); err != nil { // an earlier process's bytes
		t.Fatal(err)
	}
	if err := Fetch(context.Background(), server.Client(), spec); err != nil {
		t.Fatal(err)
	}
	assertDone(t, spec, data)
	if got := server.Ranges(); len(got) != 1 || got[0] != "bytes=3000-" {
		t.Fatalf("requests = %q, want one for the rest", got)
	}
}

func TestFetchEndedByTheCallerKeepsThePartialForTheNextCall(t *testing.T) {
	fastRetries(t, time.Second)
	data := testArchive(4000)
	ctx, cancel := context.WithCancel(context.Background())
	server := newArchiveServer(t, data, func(w http.ResponseWriter, r *http.Request, _ func()) bool {
		if r.Header.Get("Range") != "" {
			return false
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		_, _ = w.Write(data[:1500])
		w.(http.Flusher).Flush()
		time.Sleep(100 * time.Millisecond)
		cancel() // the daemon stops mid-download
		<-r.Context().Done()
		return true
	})
	spec := specFor(t, server, data)
	if err := Fetch(ctx, server.Client(), spec); err == nil {
		t.Fatal("a cancelled download succeeded")
	}
	if got := fileSize(spec.PartialPath()); got != 1500 {
		t.Fatalf("partial = %d, want 1500", got)
	}
	if err := Fetch(context.Background(), server.Client(), spec); err != nil {
		t.Fatal(err)
	}
	assertDone(t, spec, data)
	if got := server.Ranges(); got[len(got)-1] != "bytes=1500-" {
		t.Fatalf("requests = %q, want the last from byte 1500", got)
	}
}

func TestFetchStartsOverWhenTheServerIgnoresRange(t *testing.T) {
	fastRetries(t, time.Second)
	data := testArchive(3000)
	server := newArchiveServer(t, data, func(w http.ResponseWriter, r *http.Request, _ func()) bool {
		_, _ = w.Write(data) // always the whole file, 200
		return true
	})
	spec := specFor(t, server, data)
	if err := os.MkdirAll(filepath.Dir(spec.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spec.PartialPath(), data[:1000], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Fetch(context.Background(), server.Client(), spec); err != nil {
		t.Fatal(err)
	}
	assertDone(t, spec, data)
}

func TestFetchDropsAPartialTheServerCannotContinue(t *testing.T) {
	fastRetries(t, time.Second)
	data := testArchive(3000)
	server := newArchiveServer(t, data, func(w http.ResponseWriter, r *http.Request, _ func()) bool {
		if r.Header.Get("Range") != "" {
			w.Header().Set("Content-Range", "bytes */3000")
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return true
		}
		return false
	})
	spec := specFor(t, server, data)
	if err := os.MkdirAll(filepath.Dir(spec.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spec.PartialPath(), bytes.Repeat([]byte("x"), 1000), 0o600); err != nil { // another file's bytes
		t.Fatal(err)
	}
	if err := Fetch(context.Background(), server.Client(), spec); err != nil {
		t.Fatal(err)
	}
	assertDone(t, spec, data)
}

func TestFetchRefusesWhatTheManifestDoesNotName(t *testing.T) {
	fastRetries(t, time.Second)
	data := testArchive(3000)
	server := newArchiveServer(t, data, nil)
	spec := specFor(t, server, data)
	spec.SHA256 = strings.Repeat("0", 64)
	err := Fetch(context.Background(), server.Client(), spec)
	if !errors.Is(err, ErrChecksum) {
		t.Fatalf("Fetch() = %v, want a checksum refusal", err)
	}
	if _, err := os.Stat(spec.Path); err == nil {
		t.Fatal("a wrong archive was put in place")
	}
	if _, err := os.Stat(spec.PartialPath()); err == nil {
		t.Fatal("a wrong archive was kept to resume")
	}
	if len(server.Ranges()) != 1 {
		t.Fatalf("a refusal was retried: %q", server.Ranges())
	}

	// A resumed download that adds up to another file is refused the same way.
	spec = specFor(t, server, data)
	if err := os.MkdirAll(filepath.Dir(spec.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spec.PartialPath(), bytes.Repeat([]byte("x"), 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Fetch(context.Background(), server.Client(), spec); !errors.Is(err, ErrChecksum) {
		t.Fatalf("a corrupt partial: Fetch() = %v", err)
	}
}

func TestFetchRefusesAnArchiveLargerThanTheManifestSays(t *testing.T) {
	fastRetries(t, time.Second)
	data := testArchive(3000)
	server := newArchiveServer(t, data, nil)
	spec := specFor(t, server, data)
	spec.Size = 2000
	if err := Fetch(context.Background(), server.Client(), spec); err == nil {
		t.Fatal("a larger archive was accepted")
	}
	if _, err := os.Stat(spec.PartialPath()); err == nil {
		t.Fatal("an oversized download was kept")
	}
}

func TestFetchDoesNotRetryANotFound(t *testing.T) {
	fastRetries(t, time.Second)
	server := newArchiveServer(t, []byte("x"), func(w http.ResponseWriter, r *http.Request, _ func()) bool {
		http.NotFound(w, r)
		return true
	})
	spec := specFor(t, server, []byte("x"))
	if err := Fetch(context.Background(), server.Client(), spec); err == nil || len(server.Ranges()) != 1 {
		t.Fatalf("Fetch() = %v after %d requests", err, len(server.Ranges()))
	}
}

func TestFetchRetriesAServerErrorThenCompletes(t *testing.T) {
	fastRetries(t, time.Second)
	data := testArchive(500)
	var fails int
	var mu sync.Mutex
	server := newArchiveServer(t, data, func(w http.ResponseWriter, r *http.Request, _ func()) bool {
		mu.Lock()
		defer mu.Unlock()
		if fails < 2 {
			fails++
			http.Error(w, "busy", http.StatusBadGateway)
			return true
		}
		return false
	})
	spec := specFor(t, server, data)
	if err := Fetch(context.Background(), server.Client(), spec); err != nil {
		t.Fatal(err)
	}
	assertDone(t, spec, data)
}

func TestSweepPartialsKeepsOnlyTheNamedOne(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"Mewla-1.zip.aaaa.part", "Mewla-2.zip.bbbb.part", "Mewla-2.zip", "other.part"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	SweepPartials(dir, "Mewla-", filepath.Join(dir, "Mewla-2.zip.bbbb.part"))
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if strings.Join(names, " ") != "Mewla-2.zip Mewla-2.zip.bbbb.part other.part" {
		t.Fatalf("left %v", names)
	}
}

package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// A slow link must not cost an update. An archive is fetched with no total
// time limit: it stops only when no byte arrives for stallTimeout, and what
// arrived stays on disk (<path>.<sha>.part) so the next request asks for the
// rest with a Range header, in the same call after a cut, or in a later one
// after the process ended. The SHA-256 of the whole file is checked at the
// end as always: a wrong archive is deleted and refused.

// ErrChecksum: the archive is not the one the signed manifest names.
var ErrChecksum = errors.New("archive checksum mismatch")

// ErrStalled: no byte arrived for stallTimeout.
var ErrStalled = errors.New("no data received")

// fetchGiveUp is how many requests in a row may add no byte before Fetch
// stops: each cut that still moved the file forward is free.
const fetchGiveUp = 3

// retryPause separates two requests of one Fetch; a variable for tests.
var retryPause = 2 * time.Second

// FetchSpec names an archive the signed manifest vouches for.
type FetchSpec struct {
	URL    string
	Size   int64
	SHA256 string
	// Path is where the verified archive ends up; the partial file is beside
	// it and carries the archive's SHA-256 in its name, so another release
	// never resumes into it.
	Path string
	// Progress, when set, hears the bytes on disk so far (resumed ones too).
	Progress func(received, total int64)
}

// PartialPath is where an unfinished download of spec waits.
func (s FetchSpec) PartialPath() string {
	sum := strings.ToLower(s.SHA256)
	if len(sum) > 12 {
		sum = sum[:12]
	}
	return s.Path + "." + sum + ".part"
}

// Fetch downloads spec.URL to spec.Path and keeps it only when its size and
// SHA-256 are the manifest's. It resumes what an earlier call left, goes on
// after a cut or a stall as long as a request still brings bytes, and gives
// up after fetchGiveUp requests that brought none, a refusal from the server,
// or ctx ending. On any of those the partial file stays for the next call.
func Fetch(ctx context.Context, client *http.Client, spec FetchSpec) error {
	if spec.Size <= 0 {
		return errors.New("the archive's size is not known")
	}
	if err := os.MkdirAll(filepath.Dir(spec.Path), 0o700); err != nil {
		return err
	}
	partial := spec.PartialPath()
	idle := 0
	for {
		before := fileSize(partial)
		err := fetchOnce(ctx, client, spec, partial)
		if err == nil {
			return finishFetch(spec, partial)
		}
		var refused *refusedError
		switch {
		case ctx.Err() != nil:
			return err
		case errors.As(err, &refused):
			return err
		}
		if fileSize(partial) > before {
			idle = 0
		} else if idle++; idle >= fetchGiveUp {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(retryPause):
		}
	}
}

// refusedError is an answer retrying will not change (a 404, an archive that
// is larger than the manifest says).
type refusedError struct{ error }

func (e *refusedError) Unwrap() error { return e.error }

func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

// fetchOnce makes one request for what the partial file lacks and appends the
// body to it.
func fetchOnce(ctx context.Context, client *http.Client, spec FetchSpec, partial string) error {
	offset := fileSize(partial)
	if offset > spec.Size {
		_ = os.Remove(partial)
		offset = 0
	}
	if offset == spec.Size {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var stalled atomic.Bool
	stall := time.AfterFunc(stallTimeout, func() { stalled.Store(true); cancel() })
	defer stall.Stop()
	stalledErr := func(err error) error {
		if stalled.Load() {
			return fmt.Errorf("%w for %s", ErrStalled, stallTimeout)
		}
		return err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, spec.URL, nil)
	if err != nil {
		return &refusedError{err}
	}
	request.Header.Set("Accept", "application/octet-stream")
	request.Header.Set("User-Agent", "mewla-self-update")
	if offset > 0 {
		request.Header.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-")
	}
	response, err := client.Do(request)
	if err != nil {
		return stalledErr(err)
	}
	defer response.Body.Close()
	stall.Reset(stallTimeout)

	flags := os.O_CREATE | os.O_WRONLY
	switch response.StatusCode {
	case http.StatusOK:
		// The server sent the whole file (it ignores Range, or none was asked).
		offset = 0
		flags |= os.O_TRUNC
	case http.StatusPartialContent:
		start, total, ok := parseContentRange(response.Header.Get("Content-Range"))
		if !ok || start != offset || (total > 0 && total != spec.Size) {
			_ = os.Remove(partial)
			return fmt.Errorf("the server answered %q to a request from byte %d", response.Header.Get("Content-Range"), offset)
		}
		flags |= os.O_APPEND
	case http.StatusRequestedRangeNotSatisfiable:
		// The partial is not a prefix of this file any more: start over.
		_ = os.Remove(partial)
		return fmt.Errorf("the server cannot continue from byte %d", offset)
	case http.StatusRequestTimeout, http.StatusTooManyRequests:
		return fmt.Errorf("%s: HTTP %s", spec.URL, response.Status)
	default:
		if response.StatusCode >= 400 && response.StatusCode < 500 {
			return &refusedError{fmt.Errorf("%s: HTTP %s", spec.URL, response.Status)}
		}
		return fmt.Errorf("%s: HTTP %s", spec.URL, response.Status)
	}
	file, err := os.OpenFile(partial, flags, 0o600)
	if err != nil {
		return &refusedError{err}
	}
	got := offset
	buffer := make([]byte, 64<<10)
	var copyErr error
	for {
		n, readErr := response.Body.Read(buffer)
		if n > 0 {
			stall.Reset(stallTimeout)
			if got+int64(n) > spec.Size {
				copyErr = &refusedError{fmt.Errorf("the archive is larger than the manifest says (%d bytes)", spec.Size)}
				break
			}
			if _, err := file.Write(buffer[:n]); err != nil {
				copyErr = &refusedError{err}
				break
			}
			got += int64(n)
			if spec.Progress != nil {
				spec.Progress(got, spec.Size)
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				copyErr = stalledErr(readErr)
			}
			break
		}
	}
	closeErr := file.Close()
	var tooLarge *refusedError
	if errors.As(copyErr, &tooLarge) {
		_ = os.Remove(partial)
	}
	switch {
	case copyErr != nil:
		return copyErr
	case closeErr != nil:
		return closeErr
	case got < spec.Size:
		return fmt.Errorf("the connection ended at byte %d of %d: %w", got, spec.Size, io.ErrUnexpectedEOF)
	}
	return nil
}

// parseContentRange reads "bytes 100-199/1000".
func parseContentRange(value string) (start, total int64, ok bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(value), "bytes ")
	if !found {
		return 0, 0, false
	}
	span, size, found := strings.Cut(rest, "/")
	if !found {
		return 0, 0, false
	}
	from, _, found := strings.Cut(span, "-")
	if !found {
		return 0, 0, false
	}
	start, err := strconv.ParseInt(from, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	if size != "*" {
		if total, err = strconv.ParseInt(size, 10, 64); err != nil {
			return 0, 0, false
		}
	}
	return start, total, true
}

// finishFetch checks the whole file and moves it into place.
func finishFetch(spec FetchSpec, partial string) error {
	file, err := os.Open(partial)
	if err != nil {
		return err
	}
	hash := sha256.New()
	written, copyErr := io.Copy(hash, file)
	_ = file.Close()
	switch {
	case copyErr != nil:
		return copyErr
	case written != spec.Size:
		_ = os.Remove(partial)
		return &refusedError{fmt.Errorf("archive size mismatch: got %d want %d", written, spec.Size)}
	case !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), spec.SHA256):
		_ = os.Remove(partial)
		return &refusedError{ErrChecksum}
	}
	_ = os.Remove(spec.Path) // Windows does not rename over a file
	return os.Rename(partial, spec.Path)
}

// SweepPartials removes the unfinished downloads in dir whose names start
// with prefix, except the one keep names: what an older release left.
func SweepPartials(dir, prefix, keep string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".part") && name != filepath.Base(keep) {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// PatientTransport is the transport of a client that downloads releases: no
// total time limit, a bound on the wait for an answer.
func PatientTransport() http.RoundTripper { return patientTransport() }

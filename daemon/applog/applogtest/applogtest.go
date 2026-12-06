// Package applogtest captures what the daemon logs during a test.
package applogtest

import (
	"bytes"
	"log/slog"
	"sync"
	"testing"

	"github.com/daoleno/mewla/daemon/applog"
)

// Buffer is the plain text of the lines logged since Capture: no time, no
// color, one line each, "LEVEL component  message  key=value".
type Buffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *Buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String is everything logged so far.
func (b *Buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Capture sends the daemon's log (the log package and slog both) into the
// returned buffer for the rest of the test, at debug level, and restores the
// previous setup afterwards.
func Capture(t testing.TB) *Buffer {
	t.Helper()
	b := &Buffer{}
	applog.Setup(applog.Config{Console: b, Level: slog.LevelDebug, NoTime: true})
	t.Cleanup(func() {
		applog.Flush()
		applog.Setup(applog.FromEnv(nil))
	})
	return b
}

//go:build linux || darwin

package sessionhost

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

// stuckSession starts a program that never reads its input and fills its
// terminal until a write to it blocks (a real lane host stood like this for
// four hours and then could not stop, 2026-12-31).
func stuckSession(t *testing.T, c *Client, id string) {
	t.Helper()
	if _, err := c.Create(ctxT(t), shellSession(id, t.TempDir(), "stty raw -echo; echo READY; exec sleep 600")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the program", func() bool {
		capture, err := c.Capture(ctxT(t), CaptureParams{ID: id})
		return err == nil && bytes.Contains([]byte(capture.Text), []byte("READY"))
	})
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_, err := c.Input(ctx, id, []InputStep{{Bytes: bytes.Repeat([]byte("x"), 1<<20)}})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a megabyte nobody reads was taken: %v", err)
	}
}

func TestHostStopsWhileAProgramDoesNotReadItsInput(t *testing.T) {
	h := startHost(t, ServerOptions{})
	c := dialHost(t, h)
	stuckSession(t, c, "stuck")
	h.cancel()
	select {
	case <-h.done:
	case <-time.After(8 * time.Second):
		t.Fatal("the host did not stop: it waits for a write nobody reads")
	}
}

func TestInputGivesUpItsTurnBehindAStuckProgram(t *testing.T) {
	h := startHost(t, ServerOptions{inputTurn: 50 * time.Millisecond})
	c := dialHost(t, h)
	stuckSession(t, c, "stuck")
	// More than one connection may have at once: a stuck Session must not take
	// them all, or the daemon's one connection stops for every Session.
	for range maxInFlightPerConn + 1 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		started, err := c.Input(ctx, "stuck", []InputStep{{Bytes: []byte("more")}})
		cancel()
		var hostErr *Error
		if started || !errors.As(err, &hostErr) || hostErr.Code != ErrCodeInputFailed {
			t.Fatalf("input behind a stuck write: started=%v err=%v", started, err)
		}
	}
	if _, err := c.List(ctxT(t)); err != nil {
		t.Fatalf("the host stopped answering: %v", err)
	}
	if err := c.Signal(ctxT(t), "stuck", SignalKill); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the program to end", func() bool {
		_, err := c.Input(ctxT(t), "stuck", []InputStep{{Bytes: []byte("late")}})
		var hostErr *Error
		return errors.As(err, &hostErr) && hostErr.Code == ErrCodeExited
	})
}

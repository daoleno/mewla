package remote

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"pgregory.net/rapid"
)

// Bug 842516b69: every request the service refused was "no longer signed in",
// also on a computer whose clock was hours off (its signed timestamps fall
// outside the service's window), so the person was told to sign in again
// rather than to fix the clock. Property: a refused request is a sign-out
// exactly when the service's Date is absent or within five minutes of this
// computer's clock; further off, it is never a sign-out.
func TestPropRefusedRequestBlamesAFarClockNotTheSignIn(t *testing.T) {
	var offset atomic.Int64 // seconds the service's clock is from ours; 1<<62: no Date
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seconds := offset.Load(); seconds != 1<<62 {
			w.Header().Set("Date", time.Now().Add(time.Duration(seconds)*time.Second).UTC().Format(http.TimeFormat))
		} else {
			w.Header()["Date"] = nil
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer server.Close()
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(server.URL, "", manager)
	if err != nil {
		t.Fatal(err)
	}
	rapid.Check(t, func(t *rapid.T) {
		// Keep a few seconds off the five-minute edge: Date has one-second
		// resolution and the request takes time.
		seconds := rapid.OneOf(
			rapid.Int64Range(-295, 295),
			rapid.Int64Range(305, 3*24*3600),
			rapid.Int64Range(-3*24*3600, -305),
			rapid.Just(int64(1<<62)),
		).Draw(t, "offset")
		offset.Store(seconds)
		err := client.ReportRelay(context.Background(), "hk")
		near := seconds == 1<<62 || (seconds > -300 && seconds < 300)
		if signedOut := errors.Is(err, ErrSignedOut); signedOut != near {
			t.Fatalf("service clock %ds off: sign-out %v (%v)", seconds, signedOut, err)
		}
	})
}

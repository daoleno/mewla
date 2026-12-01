package control

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/platform"
)

type answerHandler struct{}

func (answerHandler) HandleControlRequest(Request) Response {
	return Response{OK: true, Text: "back"}
}

// A command issued while the daemon restarts waits for the new one (11-19:
// "Mewla isn't running here" during every dev reload).
func TestCallWaitsOutARestart(t *testing.T) {
	path := filepath.Join(shortStateDir(t), SocketName)
	if err := MarkRestarting(path, os.Getpid(), time.Now().Add(10*time.Second)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := &Server{Path: path, Handler: answerHandler{}}
	go func() {
		time.Sleep(700 * time.Millisecond)
		_ = server.Run(ctx)
	}()
	started := time.Now()
	resp, err := Call(path, Request{Type: "computers"})
	if err != nil || resp.Text != "back" {
		t.Fatalf("call during restart: %+v, %v", resp, err)
	}
	if waited := time.Since(started); waited < 500*time.Millisecond {
		t.Fatalf("answered after %v, before the new daemon listened", waited)
	}
	if _, err := os.Stat(path + restartMarkerSuffix); !os.IsNotExist(err) {
		t.Fatalf("the new daemon left the restart marker: %v", err)
	}
}

// A marker whose process is gone, or whose time is up, does not delay "not
// running".
func TestStaleRestartMarkerDoesNotDelay(t *testing.T) {
	for name, marker := range map[string]struct {
		pid   int
		until time.Duration
	}{
		"process gone": {pid: 1 << 30, until: time.Minute},
		"time up":      {pid: os.Getpid(), until: -time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(shortStateDir(t), SocketName)
			if err := MarkRestarting(path, marker.pid, time.Now().Add(marker.until)); err != nil {
				t.Fatal(err)
			}
			started := time.Now()
			if _, err := Call(path, Request{Type: "computers"}); !errors.Is(err, ErrNotRunning) {
				t.Fatalf("want not running, got %v", err)
			}
			if waited := time.Since(started); waited > 300*time.Millisecond {
				t.Fatalf("a stale marker delayed the answer by %v", waited)
			}
		})
	}
}

// The new daemon removes the marker even while a command is reading it (on
// Windows a reader that does not share delete makes the removal fail). A
// marker left behind would make every later command wait out the restart's
// whole allowance if Mewla then stopped, instead of saying at once that it is
// not running.
func TestTheMarkerIsClearedWhileACommandReadsIt(t *testing.T) {
	path := filepath.Join(shortStateDir(t), SocketName)
	marker := path + restartMarkerSuffix
	t.Run("a command of this Mewla", func(t *testing.T) {
		if err := MarkRestarting(path, os.Getpid(), time.Now().Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		reading, err := platform.OpenShared(marker)
		if err != nil {
			t.Fatal(err)
		}
		cleared := ClearRestarting(path)
		_ = reading.Close()
		if cleared != nil {
			t.Fatalf("clearing while a command reads the marker: %v", cleared)
		}
		if _, pending := restartPending(path, time.Now()); pending {
			t.Fatal("the restart still reads as pending after the new daemon cleared it")
		}
	})
	// An older Mewla's command reads it with a plain open, for a moment.
	t.Run("a command of an older Mewla", func(t *testing.T) {
		if err := MarkRestarting(path, os.Getpid(), time.Now().Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		reading, err := os.Open(marker)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- ClearRestarting(path) }()
		// Closed while ClearRestarting is still within its bound.
		select {
		case err := <-done:
			_ = reading.Close()
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(clearRestartingFor / 4):
			_ = reading.Close()
			if err := <-done; err != nil {
				t.Fatalf("clearing after an older command let go: %v", err)
			}
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("the marker is still there: %v", err)
		}
	})
}

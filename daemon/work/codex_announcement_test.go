//go:build !windows

package work

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

// The staleness check runs on every capture tick: it reads names only. The
// announced rollout here is a FIFO, which any open for reading would block on.
func TestCodexAnnouncementContradictsReadsNamesOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".codex", "sessions", "2026", "12", "15")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	announced := filepath.Join(dir, "rollout-2026-12-15T21-47-24-01a279f5-3b2c-79e2-97f0-88af32163310.jsonl")
	if err := syscall.Mkfifo(announced, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	previous := CodexBoundRollout
	t.Cleanup(func() { CodexBoundRollout = previous })
	CodexBoundRollout = func(id string) string {
		if id == "%9" {
			return announced
		}
		return ""
	}
	worker := classifier.Worker{ID: "%9", ProcessID: os.Getpid()}
	other := filepath.Join(filepath.Dir(dir), "rollout-2026-11-22T21-58-34-01a2038d-30a5-7592-a560-96a6abd8c387.jsonl")
	cases := []struct {
		name     string
		identity CodexTranscriptIdentity
		want     bool
	}{
		{"announced path", CodexTranscriptIdentity{Path: announced}, false},
		{"other path", CodexTranscriptIdentity{SessionID: "01a2038d-30a5-7592-a560-96a6abd8c387", Path: other}, true},
		{"announced id only", CodexTranscriptIdentity{SessionID: "01a279f5-3b2c-79e2-97f0-88af32163310"}, false},
		{"other id only", CodexTranscriptIdentity{SessionID: "01a2038d-30a5-7592-a560-96a6abd8c387"}, true},
		{"nothing proven", CodexTranscriptIdentity{}, false},
	}
	before := readCodexLookupCost()
	for _, c := range cases {
		done := make(chan bool, 1)
		go func() { done <- CodexAnnouncementContradicts(worker, c.identity) }()
		select {
		case got := <-done:
			if got != c.want {
				t.Fatalf("%s: contradicts=%v want %v", c.name, got, c.want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: the check opened the announced rollout", c.name)
		}
	}
	if CodexAnnouncementContradicts(classifier.Worker{ID: "%unannounced"}, CodexTranscriptIdentity{Path: other}) {
		t.Fatal("a Worker with no announcement has nothing to contradict")
	}
	if readCodexLookupCost().since(before).lookups() != 0 {
		t.Fatal("the check searched for a rollout")
	}
}

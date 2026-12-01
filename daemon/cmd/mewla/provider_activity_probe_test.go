package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
)

func TestProbeStateClassifiesChannelHealth(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cwd := filepath.Join(home, "repo", "mewla")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("unlocatable pi owned session", func(t *testing.T) {
		missing := filepath.Join(home, "missing-pi-session.jsonl")
		worker := classifier.Worker{
			ID:        "pi-loss:@1",
			Command:   fmt.Sprintf("pi --session %q", missing),
			Cwd:       cwd,
			StartedAt: time.Now().UTC().Add(-time.Minute),
			PaneAlive: true,
		}
		probe := newWorkProviderActivityProbe()
		observation := probe.ObserveProviderActivity(worker, time.Now().UTC())
		if observation.ProbeState != watcher.ProbeStateUnlocatable {
			t.Fatalf("missing owned Pi session state = %q, want unlocatable", observation.ProbeState)
		}
	})

	t.Run("unreadable malformed pi owned session", func(t *testing.T) {
		malformed := filepath.Join(home, "malformed-pi-session.jsonl")
		if err := os.WriteFile(malformed, []byte("{not-json\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		worker := classifier.Worker{
			ID:        "pi-malformed:@1",
			Command:   fmt.Sprintf("pi --session %q", malformed),
			Cwd:       cwd,
			StartedAt: time.Now().UTC().Add(-time.Minute),
			PaneAlive: true,
		}
		probe := newWorkProviderActivityProbe()
		observation := probe.ObserveProviderActivity(worker, time.Now().UTC())
		if observation.ProbeState != watcher.ProbeStateUnreadable {
			t.Fatalf("malformed Pi session state = %q, want unreadable", observation.ProbeState)
		}
	})

	t.Run("not structured agent is healthy no-fact", func(t *testing.T) {
		worker := classifier.Worker{
			ID:        "custom:@1",
			Command:   "my-custom-tool",
			Cwd:       cwd,
			StartedAt: time.Now().UTC().Add(-time.Minute),
			PaneAlive: true,
		}
		probe := newWorkProviderActivityProbe()
		observation := probe.ObserveProviderActivity(worker, time.Now().UTC())
		if observation.ProbeState.Loss() {
			t.Fatalf("non-structured provider classified as loss: %+v", observation)
		}
	})
}

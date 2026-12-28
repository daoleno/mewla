package watcher

import (
	"context"
	"errors"
	"testing"

	"github.com/daoleno/mewla/daemon/agentevents"
)

// Hidden sessions (Brain's host) run their hidden launch adapter and preserve
// both the adapted command and the AgentControl socket on the prepared session.
func TestPrepareSessionCreateHiddenLaunchAdapterPreservesAgentControl(t *testing.T) {
	w := New(0)
	w.SetHiddenLaunchAdapter(func(executorID, command string) (agentevents.Launch, error) {
		if executorID != "codex" {
			t.Fatalf("executorID = %q, want codex", executorID)
		}
		return agentevents.Launch{
			Command: "set +m; codex app-server --listen unix:///tmp/brain-ctl.sock & exec codex --remote unix:///tmp/brain-ctl.sock",
			Control: "/tmp/brain-ctl.sock",
		}, nil
	})

	prepared, err := w.prepareSessionCreate("", CreateSessionOptions{
		Name:       "Brain",
		Cwd:        t.TempDir(),
		Command:    "codex --model gpt-6-sol",
		ExecutorID: "codex",
		Hidden:     true,
		Detached:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if prepared.release != nil {
		prepared.release()
	}
	if prepared.opts.AgentControl != "/tmp/brain-ctl.sock" {
		t.Fatalf("opts.AgentControl = %q, want /tmp/brain-ctl.sock", prepared.opts.AgentControl)
	}
	if prepared.spec.labels.agentControl != "/tmp/brain-ctl.sock" {
		t.Fatalf("spec.labels.agentControl = %q, want /tmp/brain-ctl.sock", prepared.spec.labels.agentControl)
	}

	// Visible sessions keep launchAdapter (unaffected by hiddenLaunchAdapter).
	w.SetLaunchAdapter(func(executorID, command string) (agentevents.Launch, error) {
		return agentevents.Launch{Command: command + " --visible", Control: "/tmp/visible-ctl.sock"}, nil
	})
	visible, err := w.prepareSessionCreate("", CreateSessionOptions{
		Name:       "Worker",
		Cwd:        t.TempDir(),
		Command:    "codex",
		ExecutorID: "codex",
		Hidden:     false,
		Detached:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if visible.release != nil {
		visible.release()
	}
	if visible.opts.AgentControl != "/tmp/visible-ctl.sock" || visible.opts.Command != "codex --visible" {
		t.Fatalf("visible session = command %q control %q", visible.opts.Command, visible.opts.AgentControl)
	}
}

func TestFailedUpgradeGateStopsEveryLaunchBeforeAdapters(t *testing.T) {
	w := New(0)
	w.SetAgentLaunchGate(func(command string) error { return context.DeadlineExceeded })
	w.SetAgentTools(func(string, bool) string { t.Fatal("tools ran after refusal"); return "" })
	w.SetHiddenLaunchAdapter(func(string, string) (agentevents.Launch, error) {
		t.Fatal("hidden launch after refusal")
		return agentevents.Launch{}, nil
	})
	for _, opts := range []CreateSessionOptions{{Hidden: true}, {}, {relaunch: true}} {
		opts.Name, opts.Cwd, opts.Command, opts.ExecutorID = "test", t.TempDir(), "claude", "claude"
		if _, err := w.prepareSessionCreate("", opts); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("launched %+v: %v", opts, err)
		}
	}
}

package watcher

import (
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
}

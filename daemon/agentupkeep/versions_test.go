//go:build !windows

package agentupkeep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

func TestInstalledAgentsSayTheVersionThatRuns(t *testing.T) {
	dir := t.TempDir()
	say := func(name, version string) {
		if name == "claude" {
			version += " (Claude Code)"
		} else {
			version = name + "-cli " + version
		}
		script := "#!/bin/sh\necho '" + version + " (build 9)'\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	say("claude", "2.1.351")
	say("codex", "0.180.0")
	k := New(Options{StateDir: t.TempDir()})
	k.resolve = func(name string) (agentcopy.Copy, error) {
		program := filepath.Join(dir, name)
		if _, err := os.Stat(program); err != nil {
			return agentcopy.Copy{}, errors.New("not installed")
		}
		return agentcopy.Copy{Launcher: program, Program: program, Real: program}, nil
	}
	for _, agent := range k.agents {
		agent.resolve = k.resolve
	}
	// Behind at the last pass, updated by hand since: the reason is over.
	k.agent("codex").rec = record{Version: "0.177.4", Latest: "0.180.0", Reason: ReasonNotWritable}
	want := []Status{{ID: "claude", Version: "2.1.351"}, {ID: "codex", Version: "0.180.0"}}
	if got := k.Agents(context.Background()); !slices.Equal(got, want) {
		t.Fatalf("agents %+v", got)
	}
	// Behind still: the page says why.
	say("codex", "0.177.4")
	if got := k.Agents(context.Background())[1]; got.Version != "0.177.4" || got.Reason != ReasonNotWritable || got.Latest != "0.180.0" {
		t.Fatalf("behind: %+v", got)
	}
}

// Every kind goes through a pass and what follows it, also one that is only
// watched.
func TestAPassOfEveryAgent(t *testing.T) {
	k := New(Options{StateDir: t.TempDir(), Brain: func() (Brain, bool) { return Brain{}, false }, MoveBrain: func(string, string) {}})
	for _, agent := range k.agents {
		agent.resolve = func(string) (agentcopy.Copy, error) {
			return agentcopy.Copy{Launcher: "/x/agent", Program: "/x/agent", Real: "/x/agent", Manager: agentcopy.Unknown}, nil
		}
		agent.version = func(context.Context, string, []string) (string, error) { return "9.9.9", nil }
		agent.newest = func(context.Context) (string, error) { return "9.9.9", nil }
		agent.service, agent.align = nil, nil
		agent.look(context.Background())
	}
}

//go:build !windows

package brain

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/daoleno/mewla/daemon/agentupkeep"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

// Exercise Host continuity and the keeper together. Only the Session backend
// is a stand-in. It runs the fixture command after passing the launch gate.
type recoveringHostWatcher struct {
	exitedSessionWatcher
	keeper  *agentupkeep.Keeper
	program string
}

func (w recoveringHostWatcher) CreateSession(target string, opts watcher.CreateSessionOptions) (string, error) {
	id := work.InferWorkerProvider(opts.Command)
	if !opts.Hidden || id != filepath.Base(w.program) {
		return "", fmt.Errorf("unexpected Brain launch %v", opts.Command)
	}
	if err := w.keeper.Launching(context.Background(), id); err != nil {
		return "", err
	}
	if err := exec.Command(w.program, "fixture-start").Run(); err != nil {
		return "", err
	}
	return w.fakeWatcher.CreateSession(target, opts)
}

func TestBrainResumesWithAnInterruptedAgentUpdate(t *testing.T) {
	for _, id := range []string{"codex", "claude"} {
		t.Run(id, func(t *testing.T) {
			state := t.TempDir()
			t.Setenv("MEWLA_BRAIN_HOST_EXECUTOR", id)
			t.Setenv("HOME", state)
			t.Setenv("CODEX_HOME", filepath.Join(state, ".codex"))
			t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(state, ".claude"))
			t.Setenv("PATH", state+":/usr/bin:/bin")
			program := filepath.Join(state, id)
			version := "codex-cli 0.180.0"
			if id == "claude" {
				version = "2.1.358 (Claude Code)"
			}
			body := "#!/bin/sh\ncase \"$1\" in --version) echo '" + version + "' ;; fixture-start) echo started >> \"$HOME/starts\" ;; *) exit 1 ;; esac\n"
			if err := os.WriteFile(program, []byte(body), 0755); err != nil {
				t.Fatal(err)
			}
			defer SetHostLookPath(func(string) (string, error) { return program, nil })()
			data, err := json.Marshal(map[string]any{id: map[string]any{"installing": map[string]any{"copy": map[string]string{"Program": program, "Launcher": program, "Real": program}}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(state, "agent-updates.json"), data, 0600); err != nil {
				t.Fatal(err)
			}
			store, err := NewStore(state)
			if err != nil {
				t.Fatal(err)
			}
			const conversation = "11111111-2222-4333-8444-555555555555"
			if err := store.ReplaceHostSessionBinding("old-host", id, conversation, "", ""); err != nil {
				t.Fatal(err)
			}
			fw := &fakeWatcher{sessions: map[string]*classifier.Worker{"old-host": {ID: "old-host", Name: "Brain", Command: id}}}
			backend := recoveringHostWatcher{exitedSessionWatcher{fakeWatcher: fw, exited: "old-host"}, agentupkeep.New(agentupkeep.Options{StateDir: state}), program}
			s := newTestService(t, store, backend, work.NewExecutorConfig(map[string]work.Executor{id: {Command: id, Kind: id}}))
			if changed, err := s.ReconcileHostContinuity(); err != nil || !changed {
				t.Fatalf("restart failed: %v %v", changed, err)
			}
			starts, _ := os.ReadFile(filepath.Join(state, "starts"))
			if len(fw.created) != 1 || string(starts) != "started\n" {
				t.Fatalf("launches: %q, sessions: %v", starts, fw.created)
			}
			if token, ok, err := work.ProviderResumeToken(id, fw.created[0].opts.Command); err != nil || !ok || token != conversation {
				t.Fatalf("lost conversation: %q %v", token, err)
			}
		})
	}
}

//go:build !windows

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/work"
)

func TestClaudeMenuAndExecutorFollowTheSameInstalledCopy(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(bin, "claude")
	install := func(model string) {
		program := filepath.Join(dir, model)
		script := fmt.Sprintf(`#!/bin/sh
read request
echo '{"type":"control_response","response":{"subtype":"success","request_id":"mewla-models","response":{"models":[{"value":"%s","displayName":"Claude"}]}}}'
`, model)
		if err := os.WriteFile(program, []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(program, launcher+".new"); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(launcher+".new", launcher); err != nil {
			t.Fatal(err)
		}
	}
	w := &classifier.Worker{ID: "local", Command: "env PATH=" + bin + " claude", Cwd: dir}
	c := newClaudeModels(nil, nil)
	for _, model := range []string{"old", "new"} {
		install(model)
		list, err := c.list(context.Background(), w)
		if err != nil || len(list) != 1 || list[0].Value != model {
			t.Fatalf("picker %+v: %v", list, err)
		}
		offer := askExecutorOffer(context.Background(), work.WorkerProviderClaude, w.Command)
		if offer.err != nil || len(offer.models) != 1 || offer.models[0].ID != model {
			t.Fatalf("routing %+v", offer)
		}
	}
}

func TestAGYProviderUsesTheAGYInstallGate(t *testing.T) {
	k := &launchedKeeper{}
	launchingAgent(k, "agy --model example")
	if len(k.waited) != 1 || k.waited[0] != "agy" {
		t.Fatal(k.waited)
	}
	cmd, ok := work.AntigravitySessionLaunchCommand("/opt/first/bin/agy", "mewla", "/state")
	if !ok || work.InferWorkerProvider(cmd) != work.WorkerProviderAntigravity {
		t.Fatal(cmd)
	}
	worker := &classifier.Worker{ID: "a", Command: cmd, State: classifier.StateRunning}
	if !agentAtWork("agy", []*classifier.Worker{worker}, func(string) bool { return false }) {
		t.Fatal("missed a live agy-session turn")
	}
}

func TestRunningClaudeMenuStaysOnItsVersionAcrossAnUpdate(t *testing.T){
	const command="env CLAUDE_CONFIG_DIR='/work/one sign-in' claude --model opus"
	old:="/home/test/.local/share/claude/versions/2.1.354"
	if got:=claudeImageCommand(command,old);got!="env CLAUDE_CONFIG_DIR='/work/one sign-in' "+old+" --model opus"{t.Fatal(got)}
	if got:=claudeImageCommand(command,"/usr/bin/zsh");got!=command{t.Fatal(got)}
}

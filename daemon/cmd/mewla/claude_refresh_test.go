//go:build !windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	launchingAgent(context.Background(), k, "agy --model example")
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

func TestRunningClaudeMenuStaysOnItsVersionAcrossAnUpdate(t *testing.T) {
	const command = "env CLAUDE_CONFIG_DIR='/work/one sign-in' claude --model opus"
	old := "/home/test/.local/share/claude/versions/2.1.354"
	if got := claudeImageCommand(command, old); got != "env CLAUDE_CONFIG_DIR='/work/one sign-in' "+old+" --model opus" {
		t.Fatal(got)
	}
	if got := claudeImageCommand(command, "/usr/bin/zsh"); got != command {
		t.Fatal(got)
	}
}

func TestLiveMenuNeverBorrowsFromTheNewCaskWhenItsFileIsGone(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux reports an unlinked process image as deleted")
	}
	dir := t.TempDir()
	old := filepath.Join(dir, "old", "claude")
	if err := os.MkdirAll(filepath.Dir(old), 0700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("/bin/sleep")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, data, 0755); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(dir, "claude")
	if err := os.Symlink(old, launcher); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(launcher, "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	c := newClaudeModels(nil, nil)
	c.read = func(_ context.Context, cmd, _ string) ([]work.ClaudeModel, error) {
		version := "new"
		if cmd == old {
			version = "old"
		}
		return []work.ClaudeModel{{Value: version}}, nil
	}
	live := &classifier.Worker{ID: "one", ProcessID: cmd.Process.Pid, Command: launcher, Cwd: dir}
	ask := func(w *classifier.Worker, want string) {
		t.Helper()
		menu, err := c.list(context.Background(), w)
		if err != nil || len(menu) != 1 || menu[0].Value != want {
			t.Fatalf("got %+v %v, want %s", menu, err, want)
		}
	}
	ask(live, "old")
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(launcher); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(launcher, data, 0755); err != nil {
		t.Fatal(err)
	}
	ask(live, "old")
	ask(&classifier.Worker{ID: "two", Command: launcher, Cwd: dir}, "new")
	unknown := *live
	unknown.ID = "uncached"
	if _, err := c.list(context.Background(), &unknown); err == nil {
		t.Fatal("an uncached process got new capabilities")
	}
}

func TestSessionPickerAndRoutingUseTheLoginShellOrder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZDOTDIR", home)
	t.Setenv("SHELL", "/bin/bash")
	for _, dir := range []string{"first", "second"} {
		bin := filepath.Join(home, dir)
		if err := os.MkdirAll(bin, 0700); err != nil {
			t.Fatal(err)
		}
		script := fmt.Sprintf(`#!/bin/sh
read request
echo '{"type":"control_response","response":{"subtype":"success","request_id":"mewla-models","response":{"models":[{"value":"%s","displayName":"Claude"}]}}}'
`, dir)
		if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", filepath.Join(home, "first")+":/usr/bin:/bin")
	for _, name := range []string{".bash_profile", ".zprofile", ".profile"} {
		if err := os.WriteFile(filepath.Join(home, name), []byte("export PATH=\"$HOME/second:$PATH\"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	menu := newClaudeModels(nil, nil)
	for _, tc := range []struct{ command, want string }{{"claude", "second"}, {"env PATH=" + filepath.Join(home, "first") + " claude", "first"}} {
		models, err := menu.list(ctx, &classifier.Worker{Command: tc.command, Cwd: home})
		offer := askExecutorOffer(ctx, work.WorkerProviderClaude, tc.command)
		if err != nil || len(models) != 1 || models[0].Value != tc.want || len(offer.models) != 1 || offer.models[0].ID != tc.want {
			t.Fatalf("%s: %+v, %+v err %v", tc.command, models, offer, err)
		}
	}
}

//go:build !windows

package watcher

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

func TestEveryLaunchUsesOneGateAndTheSameLoginTarget(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("ZDOTDIR", h)
	d := h + "/.local/bin"
	b := h + "/other"
	t.Setenv("PATH", d+":"+b+":/usr/bin:/bin")
	for _, dir := range []string{d, b} {
		if e := os.MkdirAll(dir, 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho \"$0\"\n"), 0755); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.WriteFile(h+"/.bash_profile", []byte("export PATH=\"$HOME/other:$PATH\"\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(h+"/.zprofile", []byte("export PATH=\"$HOME/other:$PATH\"\n"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, mode := range []string{"normal", "hidden", "restart"} {
		t.Run(mode, func(t *testing.T) {
			w := New(0)
			calls := 0
			w.SetAgentLaunchGate(func(command string) error {
				calls++
				if !strings.HasPrefix(command, "claude") {
					t.Fatal(command)
				}
				return nil
			})
			made, e := w.prepareSessionCreate("", CreateSessionOptions{Name: "test", Command: "claude --session-id fake", Cwd: h, ExecutorID: "claude", Hidden: mode == "hidden", relaunch: mode == "restart", Detached: true})
			if e != nil {
				t.Fatal(e)
			}
			if made.release != nil {
				defer made.release()
			}
			cmd := made.spec.command
			p := exec.Command("/bin/sh", "-c", cmd)
			p.Dir = h
			p.Env = made.spec.env
			raw, e := p.Output()
			if e != nil {
				t.Fatal(e)
			}
			launch := strings.TrimSpace(string(raw))
			c, e := agentcopy.Resolve("claude")
			if e != nil {
				t.Fatal(e)
			}
			t.Logf("command=%q session=%s keeper=%s", cmd, launch, c.Program)
			if launch != c.Program {
				t.Fatal("wrong installation")
			}
			if calls != 1 {
				t.Fatal(calls)
			}
		})
	}
}

//go:build !windows

package hostdeps

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// An agent installed where only the person's shell looks (nvm, an npm user
// prefix, bun, volta) is found by a daemon started with a service's PATH: the
// login shell's PATH and the usual per-user Node directories are searched.
func TestLookPathFindsAgentsOnTheLoginShellPathAndNodeInstallDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/nonexistent")
	restore := SetSystemPathDirs()
	defer restore()
	shellOnly := filepath.Join(home, "tools", "agents", "bin")
	nvm := filepath.Join(home, ".nvm", "versions", "node", "v22.11.0", "bin")
	for _, dir := range []string{shellOnly, nvm} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(shellOnly, "claude"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nvm, "codex"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	restoreProbe := SetLoginShellProbe(func(string, string) ([]string, error) { return []string{shellOnly}, nil })
	defer restoreProbe()
	if got, err := LookPath("claude"); err != nil || got != filepath.Join(shellOnly, "claude") {
		t.Fatalf("claude on the login shell PATH: %q %v", got, err)
	}
	if got, err := LookPath("codex"); err != nil || got != filepath.Join(nvm, "codex") {
		t.Fatalf("codex under nvm: %q %v", got, err)
	}
	AddInstallerDirsToPath()
	if path := os.Getenv("PATH"); !strings.HasPrefix(path, "/nonexistent:") || !strings.Contains(path, shellOnly) || !strings.Contains(path, nvm) {
		t.Fatalf("PATH = %q, want the daemon's own first, then the shell's and nvm's", path)
	}
}

func TestProbeLoginShellPathReadsAnInteractiveLoginShell(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("echo noise from rc\nexport PATH=\"$HOME/from rc/bin:$PATH\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".bash_profile"), []byte(". ~/.bashrc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	dirs, _, err := probeLoginShellPath(bash, home)
	if err != nil || len(dirs) == 0 || dirs[0] != filepath.Join(home, "from rc", "bin") {
		t.Fatalf("dirs = %q, %v", dirs, err)
	}
}

// A daemon started in a terminal (mewla-dev in tmux, `mewla` typed by a person)
// has that terminal as its controlling tty. An interactive login shell probed in
// a process group of its own was a background job there: zsh stopped on the
// terminal (SIGTTOU) and the probe was killed at loginPathTimeout, on every
// start (12-11: the live dev daemon's restarts each spent 5.0 s here, and the
// login PATH was lost). The probe runs in a session of its own, with no terminal.
func TestProbeLoginShellPathFromAProcessWithATerminal(t *testing.T) {
	if os.Getenv("MEWLA_PROBE_CHILD") == "1" {
		shell := os.Getenv("MEWLA_PROBE_SHELL")
		start := time.Now()
		dirs, _, err := probeLoginShellPath(shell, os.Getenv("HOME"))
		fmt.Printf("PROBE took=%s dirs=%d err=%v\n", time.Since(start).Round(time.Millisecond), len(dirs), err)
		return
	}
	shell, err := exec.LookPath("zsh")
	if err != nil {
		if shell, err = exec.LookPath("bash"); err != nil {
			t.Skip("no zsh or bash")
		}
	}
	home := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run", "^TestProbeLoginShellPathFromAProcessWithATerminal$")
	cmd.Env = append(os.Environ(), "MEWLA_PROBE_CHILD=1", "MEWLA_PROBE_SHELL="+shell, "HOME="+home, "ZDOTDIR="+home)
	// pty.Start makes the pty the child's controlling terminal (a session of its own, Setctty).
	terminal, err := pty.Start(cmd)
	if err != nil {
		t.Skipf("no pty: %v", err)
	}
	defer terminal.Close()
	out, _ := io.ReadAll(terminal)
	_ = cmd.Wait()
	line := ""
	for _, l := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "PROBE ") {
			line = strings.TrimSpace(l)
		}
	}
	if !strings.Contains(line, "err=<nil>") || strings.Contains(line, "dirs=0 ") {
		t.Fatalf("the probe from a process with a terminal: %q (output %q)", line, out)
	}
}

// What switches an agent's own updates off is in the person's shell profile, and
// a daemon that a service manager starts has only what that gives it.
func TestLoginShellEnvReadsWhatThePersonExports(t *testing.T) {
	for _, name := range []string{"bash", "zsh"} {
		t.Run(name, func(t *testing.T) {
			shell, err := exec.LookPath(name)
			if err != nil {
				t.Skip("no " + name)
			}
			home := t.TempDir()
			for _, file := range []string{".bash_profile", ".zprofile"} {
				if err := os.WriteFile(filepath.Join(home, file), []byte("export OPENCODE_DISABLE_AUTOUPDATE=1\nexport PI_SELF_UPDATE_COMMAND=\"npm i 'x y'\"\nexport SECRET=s\nGROK_DISABLE_AUTOUPDATER=1\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("HOME", home)
			t.Setenv("ZDOTDIR", home)
			dirs, env, err := probeLoginShellPath(shell, home)
			if err != nil || len(dirs) == 0 {
				t.Fatalf("dirs = %q, %v", dirs, err)
			}
			if !allSettings(env) || env["SECRET"] != "" || env["OPENCODE_DISABLE_AUTOUPDATE"] != "1" || env["PI_SELF_UPDATE_COMMAND"] != "npm i 'x y'" || env["GROK_DISABLE_AUTOUPDATER"] != "" {
				t.Fatalf("read %q", env)
			}
		})
	}
}

func TestFailedLoginRefreshCannotAuthorizeUpdates(t *testing.T) {
	restore := SetLoginShellProbe(func(string, string) ([]string, error) { return []string{"/partial"}, nil })
	defer restore()
	if LoginSettingsKnown() {
		t.Fatal("partial login profile treated as complete")
	}
	loginPathMu.Lock()
	loginPathDirs, loginEnv = []string{"/known"}, map[string]string{"DISABLE_UPDATES": "true"}
	loginPathAt = time.Now().Add(-2 * loginPathTTL)
	loginPathMu.Unlock()
	if LoginSettingsKnown() {
		t.Fatal("used an expired profile for an install")
	}
	for deadline := time.Now().Add(time.Second); ; time.Sleep(time.Millisecond) {
		loginPathMu.Lock()
		done := !loginPathRunning
		loginPathMu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("refresh never returned")
		}
	}
	if LoginSettingsKnown() {
		t.Fatal("partial refresh treated as consent")
	}
}

func TestLoginFunctionIsNotAFileToUpdate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("ZDOTDIR", home)
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	for _, name := range []string{".bash_profile", ".zprofile", ".profile"} {
		if err := os.WriteFile(filepath.Join(home, name), []byte("claude() { echo function; }\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := SessionLookPath("claude"); err == nil {
		t.Fatal("would update a shadowed binary")
	}
	if RefreshLoginSettings("claude", filepath.Join(bin, "claude")) {
		t.Fatal("authorized a shadowed binary")
	}
}

//go:build !windows

package agentmodels

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// npm gives the files of every version the same size and date.
func TestAnUpdatedAgentIsAskedAgain(t *testing.T) {
	program := filepath.Join(t.TempDir(), "codex")
	install := func(models string) {
		if err := os.WriteFile(program, []byte("#!/bin/sh\necho "+models+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		dated := time.Date(1985, 10, 26, 8, 15, 0, 0, time.UTC)
		if err := os.Chtimes(program, dated, dated); err != nil {
			t.Fatal(err)
		}
	}
	says := func() string {
		raw, err := Ask(program, "models")
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(raw))
	}
	install("gpt-6.2")
	if got := says(); got != "gpt-6.2" {
		t.Fatal(got)
	}
	install("gpt-6.3")
	Forget()
	if got := says(); got != "gpt-6.3" {
		t.Fatalf("still lists %s", got)
	}
}

// Native updaters keep the old version next to a new one. Package managers
// can replace an executable with one of identical size and mtime.
func TestModelAnswersFollowRetargetAndAtomicReplace(t *testing.T) {
	dir := t.TempDir()
	launcher := filepath.Join(dir, "agy")
	install := func(name, model string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho "+model+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
		at := time.Unix(1_700_000_000, 0)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		return path
	}
	check := func(want string) {
		got, err := Ask(launcher, "models")
		if err != nil || strings.TrimSpace(string(got)) != want {
			t.Fatalf("listed %s, want %s, err %v", got, want, err)
		}
	}
	old := install("old", "model-a")
	if err := os.Symlink(old, launcher); err != nil {
		t.Fatal(err)
	}
	check("model-a")
	newer := install("new", "model-b")
	if err := os.Symlink(newer, launcher+".new"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(launcher+".new", launcher); err != nil {
		t.Fatal(err)
	}
	check("model-b")
	if err := os.Rename(install("third", "model-c"), newer); err != nil {
		t.Fatal(err)
	}
	check("model-c")
}

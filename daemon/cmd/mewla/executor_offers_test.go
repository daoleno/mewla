package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/control"
)

// One agent that hangs holds nobody up, and an agent that cannot be asked
// says why in its row.
func TestExecutorOffersAreBoundedAndSayWhy(t *testing.T) {
	dir := t.TempDir()
	program := func(name, script string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	before := executorOffersWait
	executorOffersWait = 2 * time.Second
	t.Cleanup(func() { executorOffersWait = before })
	executors := []control.Executor{
		{ID: "codex", Provider: "codex", Command: program("codex", "exec sleep 8")},
		{ID: "claude", Provider: "claude", Command: program("claude", `[ "$1" = --help ] && { echo "  --effort <level>  (low, high)"; exit; }; echo not signed in >&2; exit 1`)},
		{ID: "pi", Provider: "pi", Command: program("pi", "echo '  --thinking <level>  Set: off, low'")},
	}
	started := time.Now()
	fillExecutorOffers(executors)
	if took := time.Since(started); took > 4*time.Second {
		t.Fatalf("took %s", took)
	}
	if codex := executors[0]; !strings.Contains(codex.OffersError, "no answer within 2s") || codex.Models != nil {
		t.Fatalf("codex = %+v", codex)
	}
	if claude := executors[1]; !strings.Contains(claude.OffersError, "not signed in") || len(claude.ReasoningLevels) != 2 {
		t.Fatalf("claude = %+v", claude)
	}
	if pi := executors[2]; pi.OffersError != "" || len(pi.ReasoningLevels) != 2 {
		t.Fatalf("pi = %+v", pi)
	}
}

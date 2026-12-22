package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/agentevents/claude"
	"github.com/daoleno/mewla/daemon/comics"
)

func switchComics(t *testing.T, stateDir string, on bool) {
	t.Helper()
	if err := comics.ChangeSetting(stateDir, func(s *comics.Setting) { s.Enabled = on }); err != nil {
		t.Fatal(err)
	}
}

// Brain's Claude hears of comics with every message while the Labs switch is
// on, from the next one after it went on, and of nothing while it is off.
func TestBrainHearsOfComicsOnlyWhileTheyAreOn(t *testing.T) {
	stateDir := t.TempDir()
	ask := func() string {
		t.Helper()
		read, write, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		stdout := os.Stdout
		os.Stdout = write
		var stderr bytes.Buffer
		fields := strings.Fields(claudeHookCommand("/bin/mewla", stateDir, brainPromptSource))
		err = runAgentEvent(fields[2:], &stderr)
		os.Stdout = stdout
		write.Close()
		out, _ := io.ReadAll(read)
		if err != nil || stderr.Len() > 0 {
			t.Fatalf("the hook complained: %v %s", err, stderr.String())
		}
		return string(out)
	}
	if got := ask(); got != "" {
		t.Fatalf("never touched: %q", got)
	}
	for range 2 {
		switchComics(t, stateDir, true)
		if got := ask(); got != claude.PromptContext(comics.BrainLine) {
			t.Fatalf("on: %q", got)
		}
		switchComics(t, stateDir, false)
		if got := ask(); got != "" {
			t.Fatalf("off: %q", got)
		}
	}
}

// A Codex host is sent the whole set with every message: the line while they
// are on, an empty set, which takes it back, while they are off.
func TestACodexBrainIsSentTheLineOnlyWhileComicsAreOn(t *testing.T) {
	stateDir := t.TempDir()
	for _, on := range []bool{false, true, false} {
		switchComics(t, stateDir, on)
		notes := brainTurnContext(stateDir)
		if notes == nil || (len(notes) == 1) != on || (on && notes["mewla.comics"] != comics.BrainLine) {
			t.Fatalf("on=%v: %v", on, notes)
		}
	}
}

func TestOnlyAClaudeFromBeforeTheHookLacksIt(t *testing.T) {
	const bare = "claude --session-id s-1"
	hooked := claude.WithPromptHook(bare, claudeHook("linux", "/bin/mewla", "/state", brainPromptSource))
	for command, want := range map[string]bool{bare: true, hooked: false, "codex --remote unix:///x.sock": false, "grok": false} {
		if hostLacksHook(command) != want {
			t.Errorf("%s: want %v", command, want)
		}
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentevents/claude"
	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/comics"
	"github.com/daoleno/mewla/daemon/shellquote"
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
	t.Setenv("HOME", t.TempDir())
	ask := func() string {
		t.Helper()
		read, write, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		stdout := os.Stdout
		os.Stdout = write
		stdin := os.Stdin
		os.Stdin, _ = os.Open(os.DevNull)
		defer func() { os.Stdin = stdin }()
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
		notes := codexTurnContext(stateDir, "")
		if (len(notes) == 2) != on || (on && notes["mewla.comics"] != comics.BrainLine) || notes["mewla.asks"] != asks.CodexLine {
			t.Fatalf("on=%v: %v", on, notes)
		}
	}
}

// A Codex host is told how it asks with every message, and what is open after it.
func TestACodexBrainIsToldHowItAsksEveryTime(t *testing.T) {
	if got := codexTurnContext(t.TempDir(), "a7 · 2h · Post it?")["mewla.asks"]; got != asks.CodexLine+"\na7 · 2h · Post it?" {
		t.Fatal(got)
	}
}

// runHook runs Brain's hook on one payload, with no daemon to ask.
func runHook(t *testing.T, stateDir, payload string) string {
	t.Helper()
	var out strings.Builder
	runBrainHook(stateDir, strings.NewReader(payload), &out)
	return out.String()
}

// The asks still open go with a message while the daemon restarts too.
func TestAMessageCarriesTheOpenAsks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const prompt = `{"hook_event_name":"UserPromptSubmit","prompt":"ok"}`
	if got := runHook(t, t.TempDir(), prompt); got != "" {
		t.Fatalf("nothing is open: %q", got)
	}
	root, err := brain.DefaultRoot()
	if err != nil || os.MkdirAll(filepath.Dir(brain.AsksPath(root)), 0o700) != nil {
		t.Fatal(err)
	}
	book, err := asks.OpenBook(brain.AsksPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := book.Read([]asks.Reply{{Row: 1, MessageID: "m1", At: time.Now(), Blocks: asks.Blocks("```mewla-ask\nPost the clip?\n+ Post it\n- Not yet\n```")}}, 1); err != nil {
		t.Fatal(err)
	}
	if got := runHook(t, t.TempDir(), prompt); !strings.Contains(got, "a1 · ") || !strings.Contains(got, "Post the clip?") {
		t.Fatalf("%q", got)
	}
}

// A reply that does not say what it needs goes back once; the prose is not read.
func TestAReplyThatStatesNothingGoesBackOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	end := func(reply string, again bool) string {
		payload, _ := json.Marshal(map[string]any{"hook_event_name": "Stop", "stop_hook_active": again, "last_assistant_message": reply})
		return runHook(t, t.TempDir(), string(payload))
	}
	const block = "Ready.\n\n```mewla-ask\nPost it?\n+ Post it\n```"
	for _, reply := range []string{block, "Merged.\n\n<!--needs nothing-->", ""} {
		if got := end(reply, false); got != "" {
			t.Errorf("%q went back: %q", reply, got)
		}
	}
	if got := end("Merged. Shall I post it?", false); !strings.Contains(got, `"decision":"block"`) {
		t.Errorf("stayed: %q", got)
	}
	if got := end("Merged. Shall I post it?", true); got != "" {
		t.Errorf("went back twice: %q", got)
	}
}

func TestOnlyAClaudeFromBeforeTheHookLacksIt(t *testing.T) {
	const bare, route = "claude --session-id s-1", `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:1/r/x"}}`
	hook := claudeHook("linux", "/bin/mewla", "/state", brainPromptSource)
	args := func(command string) string {
		fields, _ := shellquote.Fields(command)
		return strings.Join(fields, " ")
	}
	routed := bare + " --settings " + shellquote.Word(route)
	for command, want := range map[string]bool{
		"":                                 false, // it cannot be read
		bare:                               true,
		routed:                             true,
		claude.WithTurnHooks(bare, hook):   false,
		claude.WithTurnHooks(routed, hook): false,
		// What comics gave a host before asks were checked.
		bare + ` --settings '{"hooks":{"UserPromptSubmit":[{"hooks":[{"command":"/bin/mewla agent-event -state-dir /state brain"}]}]}}'`: true,
		// Settings that keep our hooks out would keep them out again.
		bare + ` --settings /home/person/claude.json`:      false,
		bare + ` --settings '{"hooks":{"PreToolUse":[]}}'`: false,
		routed + ` --settings '{"disableAllHooks":true}'`:  false,
	} {
		if got := argsLackHook(args(command)); got != want {
			t.Errorf("%s: %v", command, got)
		}
	}
	// A process that says nothing, and another agent, are left alone: the
	// recorded command alone never says that a host lacks the hooks.
	for _, command := range []string{bare, "codex --remote unix:///x.sock"} {
		if hostLacksHook(&classifier.Worker{Command: command}) {
			t.Errorf("%s would be started again", command)
		}
	}
}

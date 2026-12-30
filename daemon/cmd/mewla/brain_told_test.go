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
	"github.com/daoleno/mewla/daemon/attachment"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/comics"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/feed"
	"github.com/daoleno/mewla/daemon/outsideagents"
	"github.com/daoleno/mewla/daemon/shellquote"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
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
	if got := ask(); got != claude.PromptContext(feed.BrainLine) {
		t.Fatalf("never touched, the feed is on: %q", got)
	}
	if err := feed.NewStore(stateDir).SetEnabled(false); err != nil {
		t.Fatal(err)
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
	stateDir := withoutFeed(t)
	for _, on := range []bool{false, true, false} {
		switchComics(t, stateDir, on)
		notes := codexTurnContext(stateDir, "", "")
		if (len(notes) == 2) != on || (on && notes["mewla.comics"] != comics.BrainLine) || notes["mewla.asks"] != asks.CodexLine {
			t.Fatalf("on=%v: %v", on, notes)
		}
	}
}

// A Codex host is told how it asks with every message, and what is open after it.
func TestACodexBrainIsToldHowItAsksEveryTime(t *testing.T) {
	if got := codexTurnContext(t.TempDir(), "a7 · 2h · Post it?", "")["mewla.asks"]; got != asks.CodexLine+"\na7 · 2h · Post it?" {
		t.Fatal(got)
	}
}

// withoutFeed is the state directory of a person who turned the feed off.
func withoutFeed(t *testing.T) string {
	t.Helper()
	stateDir := t.TempDir()
	if err := feed.NewStore(stateDir).SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	return stateDir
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
	if got := runHook(t, withoutFeed(t), prompt); got != "" {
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

// A message brings what is near only when the person wrote it, and Claude and
// Codex hear the same line; with nothing near a message carries what it did.
func TestOnlyThePersonsMessageBringsWhatIsNear(t *testing.T) {
	event := work.FormatDirectWorkEventInput(work.DirectWorkEventInput{EventID: "e", WorkID: "w", Kind: "worker.done"})
	// As Claude's hook gets what Mewla pastes (2.1.358).
	pasted := func(text string) string {
		return "\n\n<pasted_content id=\"ec95\">\n" + text + "\n</pasted_content id=\"ec95\">\n"
	}
	if personsMessage(pasted("two\nlines  ")) != brain.MessageKey("two\nlines") {
		t.Error("the hook and the transcript name a message differently")
	}
	for prompt, want := range map[string]bool{
		pasted("what time does it close?"): true,
		pasted(event):                      false,
		"what time does the shop close?":   true,
		"look at this <mewla_work_event>":  true,
		event:                              false,
		"<mewla_watch kind=\"brief\">x":    false,
		"<task-notification>done":          false,
		outsideagents.Envelope("claude", "r1", "ask", "build it"):                   false,
		attachment.Message{Files: []attachment.File{{Path: "/tmp/a.png"}}}.Render(): true,
		watcher.TurnContinuationPrompt:                                              false,
		"You are Brain inside Mewla.":                                               false,
		"":                                                                          false,
	} {
		if got := personsMessage(prompt); (got != "") != want {
			t.Errorf("%q: %v", prompt, got)
		}
	}
	asked, heard := 0, ""
	near := "In passing: \"Asleep\" 00:00 (now 23:21)."
	service := &agentEventService{brainNote: func(time.Time) string { return "" }, passing: func(message string) string { asked++; heard = message; return near }}
	answer := func(facts string) string {
		return service.handleBrain(control.AgentEventRequest{Source: brainPromptSource, Payload: json.RawMessage(facts)}).HookOutput
	}
	if got := answer(`{}`); got != "" || asked != 0 {
		t.Fatalf("an event's turn took the note: %q, %d", got, asked)
	}
	if got := answer(`{"message":"k1"}`); got != near || heard != "k1" {
		t.Fatalf("%q for %q", got, heard)
	}
	// What is told only once is told only while the hook waits for it.
	until := time.Time{}
	service.brainNote = func(by time.Time) string { until = by; return "" }
	if answer(`{"until":"2026-12-28T10:00:00Z"}`); !until.Equal(time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("until %v", until)
	}
	near = ""
	if got := answer(`{"message":"k1"}`); got != "" {
		t.Fatalf("nothing is near: %q", got)
	}
	if got := codexTurnContext(withoutFeed(t), "", ""); len(got) != 1 {
		t.Fatalf("Codex: %v", got)
	}
	if got := codexTurnContext(t.TempDir(), "", "In passing: x")["mewla.passing"]; got != "In passing: x" {
		t.Fatalf("Codex: %q", got)
	}
}

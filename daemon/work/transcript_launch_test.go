package work

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The fixtures under testdata/launch are Claude Code 2.1 and Codex 0.180
// transcripts of each way of starting them, cut from real runs against a mock
// model: a headless run that the person resumed by hand and a script resumed
// again, and a terminal session that was then handed a Mewla delegation brief.

// launched lists a transcript's user messages as "person: text" or
// "script: text", skipping the environment preamble Codex sends itself.
func launched(t *testing.T, source TranscriptSource, offset int64) ([]string, TranscriptScan) {
	t.Helper()
	var out []string
	scan, err := ScanTranscript(source, offset, func(message TranscriptMessage) {
		if message.Role != "user" || strings.HasPrefix(message.Text, "<environment_context>") {
			return
		}
		who := "person: "
		if message.Scripted {
			who = "script: "
		}
		first, _, _ := strings.Cut(message.Text, "\n")
		out = append(out, who+strings.TrimSpace(first))
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return out, scan
}

func launchFixture(provider, name string) TranscriptSource {
	return TranscriptSource{Provider: provider, Path: filepath.Join("testdata", "launch", name), SessionID: "sess"}
}

func writeRollout(t *testing.T, content []byte) TranscriptSource {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout-2026-12-29T00-00-00-launch.jsonl")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return TranscriptSource{Provider: WorkerProviderCodex, Path: path}
}

func expectLaunched(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestScanTranscriptSaysWhoHandedEachTurnOver(t *testing.T) {
	cases := []struct {
		provider, fixture string
		scripted          bool
		want              []string
	}{
		{WorkerProviderClaude, "claude_headless_resumed.jsonl", true, []string{
			"script: headless claude prompt from a script",
			"person: typed by hand after claude resume",
			"script: script resumes the claude session",
		}},
		{WorkerProviderClaude, "claude_terminal.jsonl", false, []string{
			"person: typed in a plain terminal", "person: Execute:",
		}},
		{WorkerProviderCodex, "codex_headless_resumed.jsonl", true, []string{
			"script: headless codex prompt from a script",
			"person: typed by hand after resume",
			"script: script resumes the session",
		}},
		{WorkerProviderCodex, "codex_terminal.jsonl", false, []string{
			"person: typed in a plain terminal", "person: Execute: Tidy the notes file.",
		}},
	}
	for _, c := range cases {
		source := launchFixture(c.provider, c.fixture)
		got, _ := launched(t, source, 0)
		expectLaunched(t, got, c.want...)
		may, err := TranscriptMayHoldScripted(source)
		if err != nil || may != c.scripted {
			t.Fatalf("%s: may hold scripted = %v, %v", c.fixture, may, err)
		}
	}
}

// A scan that stopped between a turn's start and its prompt carries who
// started the turn to the next one.
func TestCodexScanCarriesTheTurnAcrossOffsets(t *testing.T) {
	raw, err := os.ReadFile(launchFixture(WorkerProviderCodex, "codex_headless_resumed.jsonl").Path)
	if err != nil {
		t.Fatal(err)
	}
	starts := regexp.MustCompile(`(?m)^.*"task_started".*\n`).FindAllIndex(raw, -1)
	if len(starts) != 3 {
		t.Fatalf("turns = %d", len(starts))
	}
	// The rollout began with `codex exec`: only the second turn's own start
	// says the person typed it.
	for turn, want := range map[int]string{
		1: "person: typed by hand after resume",
		2: "script: script resumes the session",
	} {
		source := writeRollout(t, raw[:starts[turn][1]])
		_, first := launched(t, source, 0)
		source = writeRollout(t, raw)
		source.TurnLaunch = first.TurnLaunch
		got, _ := launched(t, source, first.Offset)
		if len(got) == 0 || got[0] != want {
			t.Fatalf("turn %d: got %q, want %q first", turn, got, want)
		}
	}
}

// Codex before 0.162 records no turn_attribution: session_meta's originator is
// all it says. Codex's app-server records an attribution with no trigger.
func TestCodexTurnsWithoutATrigger(t *testing.T) {
	raw, err := os.ReadFile(launchFixture(WorkerProviderCodex, "codex_headless_resumed.jsonl").Path)
	if err != nil {
		t.Fatal(err)
	}
	attribution := regexp.MustCompile(`"turn_attribution":\{[^{}]*\},`)
	if len(attribution.FindAll(raw, -1)) != 3 {
		t.Fatal("fixture turns lack turn_attribution")
	}
	older, _ := launched(t, writeRollout(t, attribution.ReplaceAll(raw, nil)), 0)
	expectLaunched(t, older,
		"script: headless codex prompt from a script",
		"script: typed by hand after resume",
		"script: script resumes the session")
	terminal, err := os.ReadFile(launchFixture(WorkerProviderCodex, "codex_terminal.jsonl").Path)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := launched(t, writeRollout(t, attribution.ReplaceAll(terminal, nil)), 0)
	expectLaunched(t, got, "person: typed in a plain terminal", "person: Execute: Tidy the notes file.")

	untriggered := bytes.ReplaceAll(raw, []byte(`"turn_trigger":"user"`), []byte(`"turn_trigger":null`))
	got, _ = launched(t, writeRollout(t, untriggered), 0)
	if got[1] != "person: typed by hand after resume" {
		t.Fatalf("app-server turn = %q", got[1])
	}
}

func TestClaudeProgramEntrypoints(t *testing.T) {
	raw, err := os.ReadFile(launchFixture(WorkerProviderClaude, "claude_terminal.jsonl").Path)
	if err != nil {
		t.Fatal(err)
	}
	for entrypoint, scripted := range map[string]bool{
		"cli": false, "claude-vscode": false, "claude-desktop": false, "": false,
		"sdk-cli": true, "sdk-py": true, "sdk-ts": true,
	} {
		path := filepath.Join(t.TempDir(), "s.jsonl")
		changed := bytes.ReplaceAll(raw, []byte(`"entrypoint":"cli"`), []byte(`"entrypoint":"`+entrypoint+`"`))
		if err := os.WriteFile(path, changed, 0o600); err != nil {
			t.Fatal(err)
		}
		got, _ := launched(t, TranscriptSource{Provider: WorkerProviderClaude, Path: path, SessionID: "s"}, 0)
		if len(got) != 2 || strings.HasPrefix(got[0], "script: ") != scripted {
			t.Fatalf("entrypoint %q: %q", entrypoint, got)
		}
	}
}

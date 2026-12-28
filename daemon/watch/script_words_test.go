package watch

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/work"
)

// launchTranscripts puts work's real transcripts of each way of starting an
// agent (work/testdata/launch) into home, dated within Watch's horizon.
func launchTranscripts(t *testing.T, home string) (paths map[string]string) {
	t.Helper()
	recent := time.Now().UTC().Add(-2 * time.Hour).Format("2006-01-02T15:")
	stamps := regexp.MustCompile(`20\d\d-\d\d-\d\dT\d\d:`)
	paths = map[string]string{}
	for name, path := range map[string]string{
		"claude_headless_resumed": ".claude/projects/-tmp-tmpx1/11111111.jsonl",
		"claude_terminal":         ".claude/projects/-home-user-project/22222222.jsonl",
		"codex_headless_resumed":  ".codex/sessions/2026/12/29/rollout-headless.jsonl",
		"codex_terminal":          ".codex/sessions/2026/12/29/rollout-terminal.jsonl",
	} {
		raw, err := os.ReadFile(filepath.Join("..", "work", "testdata", "launch", name+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		path = filepath.Join(home, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, stamps.ReplaceAll(raw, []byte(recent)), 0o600); err != nil {
			t.Fatal(err)
		}
		paths[name] = path
	}
	return paths
}

func humanLines(store *Store) []string {
	var out []string
	for _, signal := range store.Signals(Filter{Source: SourceHuman}) {
		if strings.HasPrefix(signal.Excerpt, "<environment_context>") {
			continue
		}
		first, _, _ := strings.Cut(signal.Excerpt, " Mewla lifecycle")
		out = append(out, signal.Kind+": "+strings.TrimSpace(strings.SplitN(first, "\n", 2)[0]))
	}
	slices.Sort(out)
	return out
}

func TestHumanCollectorLeavesOutWhatScriptsAsked(t *testing.T) {
	home := t.TempDir()
	collector, store := newTestCollector(t, home)
	launchTranscripts(t, home)
	collector.Collect(context.Background(), []string{SourceHuman}, true)
	var user, delegated []string
	for _, line := range humanLines(store) {
		kind, text, _ := strings.Cut(line, ": ")
		if kind == kindUserMessage {
			user = append(user, text)
		} else {
			delegated = append(delegated, text)
		}
	}
	want := []string{
		"typed by hand after claude resume", "typed by hand after resume",
		"typed in a plain terminal", "typed in a plain terminal",
	}
	if !slices.Equal(user, want) || len(delegated) != 2 {
		t.Fatalf("user = %q, delegated = %q", user, delegated)
	}
}

// A store collected before the rule holds what scripts and Mewla wrote as the
// person's: the next pass takes exactly those back, and they stay gone.
func TestHumanCollectorTakesBackWhatItTookForThePersons(t *testing.T) {
	home := t.TempDir()
	collector, store := newTestCollector(t, home)
	paths := launchTranscripts(t, home)

	// What the earlier collector stored: every user turn, none retracted.
	real := collector.transcripts.scan
	collector.transcripts.scan = scanAsBefore(real)
	if err := store.SetCursor(humanRulesCursor, humanRules{Revision: humanRulesRevision}); err != nil {
		t.Fatal(err)
	}
	collector.Collect(context.Background(), []string{SourceHuman}, true)
	gone := filepath.Join(home, ".claude", "projects", "-gone", "33333333.jsonl")
	if _, err := store.Append([]Signal{
		{ID: "h_envelope", Source: SourceHuman, Kind: kindUserMessage, Time: time.Now(),
			Excerpt: `<mewla_watch kind="triage" count="1"> <problems>`, Refs: map[string]string{"provider": "claude"}},
		{ID: "h_gone", Source: SourceHuman, Kind: kindUserMessage, Time: time.Now(),
			Excerpt: "from a transcript since deleted", Refs: map[string]string{"provider": "claude"}, Pointer: gone + "#x"},
	}); err != nil {
		t.Fatal(err)
	}
	before := humanLines(store)
	if !slices.Contains(before, "user_message: headless codex prompt from a script") ||
		!slices.Contains(before, "user_message: script resumes the claude session") {
		t.Fatalf("setup = %q", before)
	}

	collector.transcripts.scan = real
	if err := store.DeleteCursor(humanRulesCursor); err != nil {
		t.Fatal(err)
	}
	collector.Collect(context.Background(), []string{SourceHuman}, true)
	var want []string
	for _, line := range before {
		if !strings.Contains(line, "script") && !strings.Contains(line, "mewla_watch") || strings.Contains(line, "deleted") {
			want = append(want, line)
		}
	}
	if got := humanLines(store); !slices.Equal(got, want) || len(want) != len(before)-5 {
		t.Fatalf("after = %q, want %q", got, want)
	}

	// Reopened, and every transcript read again from the start.
	reopened, err := OpenStore(filepath.Join(home, ".mewla", "watch"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if err := reopened.DeleteCursor("human:" + path); err != nil {
			t.Fatal(err)
		}
	}
	again := NewCollector(Options{Store: reopened, Home: home})
	again.pause = func() {}
	again.Collect(context.Background(), []string{SourceHuman}, true)
	if got := humanLines(reopened); !slices.Equal(got, want) {
		t.Fatalf("reopened = %q, want %q", got, want)
	}
	log, err := os.ReadFile(filepath.Join(home, ".mewla", "watch", signalsFile))
	if err != nil || !strings.Contains(string(log), "h_envelope") {
		t.Fatalf("the signal log keeps what was taken back: %v", err)
	}
}

// scanAsBefore reads transcripts as the collector did before it was told who
// handed a turn over.
func scanAsBefore(scan func(work.TranscriptSource, int64, func(work.TranscriptMessage), func(work.TranscriptScan) error) (work.TranscriptScan, error)) func(work.TranscriptSource, int64, func(work.TranscriptMessage), func(work.TranscriptScan) error) (work.TranscriptScan, error) {
	return func(source work.TranscriptSource, offset int64, visit func(work.TranscriptMessage), checkpoint func(work.TranscriptScan) error) (work.TranscriptScan, error) {
		return scan(source, offset, func(message work.TranscriptMessage) {
			message.Scripted = false
			visit(message)
		}, checkpoint)
	}
}

package classifier

import "testing"

type stubAdapter struct {
	name   string
	match  bool
	signal ActivitySignal
	inferN int
	matchN int
}

func (s *stubAdapter) Name() string { return s.name }

func (s *stubAdapter) Match(in ActivityInput) bool {
	s.matchN++
	return s.match
}

func (s *stubAdapter) Infer(in ActivityInput) ActivitySignal {
	s.inferN++
	out := s.signal
	if out.Provider == "" {
		out.Provider = s.name
	}
	return out
}

func TestMultiActivityProbe_FirstMatchWins(t *testing.T) {
	codex := &stubAdapter{
		name:   "codex",
		match:  false,
		signal: ActivitySignal{State: StateRunning, Source: "codex_stub"},
	}
	claude := &stubAdapter{
		name:   "claude",
		match:  true,
		signal: ActivitySignal{State: StateRunning, Source: "claude_stub"},
	}
	probe := NewActivityProbe(codex, claude)
	got := probe.Infer(ActivityInput{
		Worker:      Worker{Command: "claude"},
		PaneContent: "Claude Code",
	})
	if got.Source != "claude_stub" || got.Provider != "claude" {
		t.Fatalf("got %#v", got)
	}
	if codex.inferN != 0 || claude.inferN != 1 {
		t.Fatalf("infer counts codex=%d claude=%d", codex.inferN, claude.inferN)
	}
}

func TestMultiActivityProbe_NoMatchEmpty(t *testing.T) {
	probe := NewActivityProbe(&stubAdapter{name: "codex", match: false})
	got := probe.Infer(ActivityInput{Worker: Worker{Command: "zsh"}, PaneContent: "$ ls"})
	if got.State != "" || got.Source != "" {
		t.Fatalf("got %#v, want empty", got)
	}
}

package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/statedir"
)

func TestOnlyThePersonsOwnMewlaKeepsAgentsUpToDate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("MEWLA_NO_AUTOUPDATE", "")
	t.Setenv("MEWLA_BRAIN_HOST_EXECUTOR", "")
	own := statedir.Default(home)
	if off := agentUpkeepOff(own, false); off != "" {
		t.Fatalf("the person's own Mewla leaves the agents alone: %s", off)
	}
	if agentUpkeepOff(filepath.Join(home, "elsewhere"), false) == "" {
		t.Fatal("a Mewla on a state folder of its own changes what is installed")
	}
	if agentUpkeepOff(own, true) == "" {
		t.Fatal("Mewla Dev beside the installed one changes what is installed")
	}
	t.Setenv("MEWLA_BRAIN_HOST_EXECUTOR", "none")
	if agentUpkeepOff(own, false) == "" {
		t.Fatal("a Mewla that runs no agent updates them")
	}
	t.Setenv("MEWLA_BRAIN_HOST_EXECUTOR", "")
	t.Setenv("MEWLA_NO_AUTOUPDATE", "1")
	if !inMacApp() && agentUpkeepOff(own, false) == "" {
		t.Fatal("MEWLA_NO_AUTOUPDATE is not followed")
	}
}

func TestAnAgentIsAtWorkOnlyWhileOneOfItsTurnsRunsHere(t *testing.T) {
	const codex = "codex --dangerously-bypass-approvals-and-sandbox"
	cases := []struct {
		name   string
		worker classifier.Worker
		idle   bool
		want   bool
	}{
		{"a turn", classifier.Worker{Command: codex, State: classifier.StateRunning}, false, true},
		{"a hidden Brain host's turn", classifier.Worker{Command: codex, State: classifier.StateRunning, Hidden: true}, false, true},
		{"a question in a turn", classifier.Worker{Command: codex, State: classifier.StateBlocked}, false, true},
		{"at its prompt", classifier.Worker{Command: codex, State: classifier.StateRunning}, true, false},
		{"ended", classifier.Worker{Command: codex, State: classifier.StateDone}, false, false},
		{"another agent's turn", classifier.Worker{Command: "claude --model opus", State: classifier.StateRunning}, false, false},
		{"on another computer", classifier.Worker{Command: codex, State: classifier.StateRunning, Computer: "mini"}, false, false},
	}
	for _, c := range cases {
		c.worker.ID = "w"
		if got := agentAtWork("codex", []*classifier.Worker{nil, &c.worker}, func(string) bool { return c.idle }); got != c.want {
			t.Errorf("%s: at work = %v", c.name, got)
		}
	}
}

type launchedKeeper struct {
	waited []string
	models chan string
}

func (k *launchedKeeper) Launching(_ context.Context, agent string) error {
	k.waited = append(k.waited, agent)
	return nil
}
func (k *launchedKeeper) Wanted(model string) { k.models <- model }

func TestASessionWaitsForAnInstallOfItsAgentAndCodexsModelIsNoted(t *testing.T) {
	k := &launchedKeeper{models: make(chan string, 4)}
	launchingAgent(context.Background(), k, "grok --model grok-5")
	launchingAgent(context.Background(), k, "codex --dangerously-bypass-approvals-and-sandbox")
	launchingAgent(context.Background(), k, "codex -c check_for_update_on_startup=false --model gpt-6.3")
	if got := strings.Join(k.waited, " "); got != "grok codex codex" {
		t.Fatalf("waits for %q", got)
	}
	select {
	case model := <-k.models:
		if model != "gpt-6.3" {
			t.Fatalf("heard %q", model)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the model was not noted")
	}
	if len(k.models) != 0 {
		t.Fatalf("also heard %q", <-k.models)
	}
}

func TestMewlasOwnUpdateWaitsForAnAgentsInstall(t *testing.T) {
	installing := true
	counts := quietCounts{AgentInstall: func() bool { return installing }}
	if got := updateQuietPoint(counts); got.What == "" || !got.Always {
		t.Fatalf("Mewla would restart during the install: %+v", got)
	}
	installing = false
	if got := updateQuietPoint(counts); got.What != "" {
		t.Fatalf("still waits: %+v", got)
	}
}

type fakeBrainHost struct {
	id        string
	resumable bool
}

func (h fakeBrainHost) CurrentHostSessionID() string { return h.id }
func (h fakeBrainHost) HostResumable(session, provider string) bool {
	return h.resumable && session == h.id && provider == "claude"
}

type fakeSessions struct {
	worker classifier.Worker
	since  time.Time
}

func (s fakeSessions) GetWorker(id string) *classifier.Worker {
	if id != s.worker.ID {
		return nil
	}
	return &s.worker
}
func (s fakeSessions) SessionRestingSince(string, time.Time) (time.Time, bool) {
	return s.since, !s.since.IsZero()
}

func TestBrainsOwnSessionIsSeenAsItIs(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	host := fakeBrainHost{id: "b", resumable: true}
	sessions := fakeSessions{worker: classifier.Worker{ID: "b", Command: "env PATH=/x claude --resume x", StartedAt: now.Add(-48 * time.Hour)}, since: now.Add(-time.Hour)}
	brain, ok := brainSession(host, sessions, now)
	if !ok || brain.Agent != "claude" || !brain.Resumable || brain.RestingSince != sessions.since || brain.StartedAt != sessions.worker.StartedAt {
		t.Fatalf("%+v %v", brain, ok)
	}
	sessions.since = time.Time{}
	if brain, _ := brainSession(host, sessions, now); !brain.RestingSince.IsZero() {
		t.Fatal("at work, and seen as resting")
	}
	sessions.worker.Computer = "mini"
	if _, ok := brainSession(host, sessions, now); ok {
		t.Fatal("a Session on another computer is followed here")
	}
	if _, ok := brainSession(fakeBrainHost{}, sessions, now); ok {
		t.Fatal("a Brain without a Session has one")
	}
}

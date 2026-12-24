package main

import (
	"path/filepath"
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

type wantedModels chan string

func (w wantedModels) Wanted(model string) { w <- model }

func TestTheModelACodexSessionStartsWithIsNoted(t *testing.T) {
	heard := make(wantedModels, 4)
	noteLaunchedModel(heard, "claude --model opus")
	noteLaunchedModel(heard, "codex --dangerously-bypass-approvals-and-sandbox")
	noteLaunchedModel(heard, "codex -c check_for_update_on_startup=false --model gpt-6.3")
	select {
	case model := <-heard:
		if model != "gpt-6.3" {
			t.Fatalf("heard %q", model)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the model was not noted")
	}
	if len(heard) != 0 {
		t.Fatalf("also heard %q", <-heard)
	}
}

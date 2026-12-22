package main

import (
	"strings"

	"github.com/daoleno/mewla/daemon/agentevents/claude"
	"github.com/daoleno/mewla/daemon/comics"
	"github.com/daoleno/mewla/daemon/work"
)

// Brain is told of comics with every message while the Labs switch is on, so
// the switch counts from the next one, and of nothing while it is off: a
// Claude host asks with a hook (WithPromptHook), a Codex host gets it beside
// the message (codexEvents.send). Another agent as Brain is not told.

// brainPromptSource is `mewla agent-event brain`: what Brain's Claude runs with
// every message. It reads the switch itself, so it answers at once and while
// the daemon restarts too, and it never fails the message.
const brainPromptSource = "brain"

// brainPromptContext is what that prints.
func brainPromptContext(stateDir string) string {
	if !comics.Enabled(stateDir) {
		return ""
	}
	return claude.PromptContext(comics.BrainLine)
}

// brainTurnContext is the same for Codex: the whole set of notes that go with
// a message, by name, so an empty one takes back the note of the message before.
func brainTurnContext(stateDir string) map[string]string {
	notes := map[string]string{}
	if comics.Enabled(stateDir) {
		notes["mewla.comics"] = comics.BrainLine
	}
	return notes
}

// hostLacksHook says whether a running host is a Claude started before it was
// given the hook, by a Mewla of before: it hears of comics once it has started
// again. Only a hook of Mewla's or one in the person's own launch names the
// event, and the latter keeps ours out.
func hostLacksHook(command string) bool {
	return work.InferWorkerProvider(command) == work.WorkerProviderClaude && !strings.Contains(command, "UserPromptSubmit")
}

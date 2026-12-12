package main

import (
	"bytes"
	"testing"

	"github.com/daoleno/mewla/daemon/brain"
)

// A Mewla started by hand says what Brain's agent is missing as the phone
// does, one next step each, and that Brain is ready only after it said so.
func TestHostProblemTellerSaysOneNextStep(t *testing.T) {
	var out bytes.Buffer
	teller := &hostProblemTeller{w: &out, stateDir: "/home/sam/.mewla", install: func(id string) string { return "mewla deps -agent " + id }}
	teller.tell(nil)
	teller.tell(&brain.HostProblem{Code: "off", Executor: "claude"})
	teller.tell(&brain.HostProblem{Code: "not_installed", Executor: "claude"})
	teller.tell(&brain.HostProblem{Code: "not_ready", Executor: "claude", SignIn: true})
	teller.tell(&brain.HostProblem{Code: "not_ready", Executor: "codex"})
	teller.tell(&brain.HostProblem{Code: "start_failed", Executor: "codex", Detail: "Brain could not start on codex: exit 1\nmore"})
	teller.tell(nil)
	teller.tell(nil)
	want := "Brain has no agent. Install Claude Code: mewla deps -agent claude\n" +
		"Sign in to Claude Code: mewla attach -state-dir /home/sam/.mewla brain\n" +
		"Codex is not answering Brain. See it: mewla attach -state-dir /home/sam/.mewla brain\n" +
		"Brain could not start on codex: exit 1\n" +
		"Brain is ready.\n"
	if out.String() != want {
		t.Fatalf("said:\n%s\nwant:\n%s", out.String(), want)
	}
}

package main

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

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
	// Installed: clear for a moment while Claude starts, then its sign-in
	// (12-13 walk: "Brain is ready." came in between).
	teller.tell(nil)
	teller.tell(&brain.HostProblem{Code: "not_ready", Executor: "claude", SignIn: true})
	teller.tell(nil)
	teller.tell(nil)
	teller.tell(&brain.HostProblem{Code: "start_failed", Executor: "codex", Detail: "Brain could not start on codex: exit 1\nmore"})
	teller.tell(&brain.HostProblem{Code: "not_ready", Executor: "codex"})
	want := "Brain has no agent. Install Claude Code: mewla deps -agent claude\n" +
		"Sign in to Claude Code: mewla attach -state-dir /home/sam/.mewla brain\n" +
		"Brain is ready.\n" +
		"Brain could not start on codex: exit 1\n" +
		"Codex is not answering Brain. See it: mewla attach -state-dir /home/sam/.mewla brain\n"
	if out.String() != want {
		t.Fatalf("said:\n%s\nwant:\n%s", out.String(), want)
	}
	// The default state names no directory.
	if got := hostProblemLine(&brain.HostProblem{Code: "not_ready", Executor: "claude", SignIn: true}, "", nil); got != "Sign in to Claude Code: mewla attach brain" {
		t.Fatalf("default state: %q", got)
	}
}

// The boot-unit path (12-13): the first run installs the boot unit, the daemon
// is the system's, and the terminal that ran `mewla` shows the pairing code
// and used to end there, with no word of the agent's sign-in. It now follows
// Brain's agent: each next step once, then "Brain is ready." when it answers.
func TestTheTerminalThatRanMewlaFollowsBrainsAgentUntilItAnswers(t *testing.T) {
	signIn := &brain.HostProblem{Code: "not_ready", Executor: "claude", SignIn: true}
	script := []struct {
		state *brain.HostState
		err   error
	}{
		{nil, errors.New("connection refused")},
		{&brain.HostState{}, nil},
		{&brain.HostState{Problem: signIn}, nil},
		{&brain.HostState{Problem: signIn}, nil},
		{&brain.HostState{}, nil},
		{&brain.HostState{Ready: true}, nil},
		{&brain.HostState{Problem: signIn}, nil},
	}
	asked := 0
	ask := func() (*brain.HostState, error) {
		step := script[asked]
		asked++
		return step.state, step.err
	}
	clock := time.Unix(0, 0)
	var out strings.Builder
	followBrainHost(&out, "", ask, func(d time.Duration) { clock = clock.Add(d) }, hostFollowBudget, func() time.Time { return clock })
	want := "Sign in to Claude Code: mewla attach brain\nBrain is ready.\n"
	if out.String() != want || asked != 6 {
		t.Fatalf("said %q after %d asks, want %q after 6", out.String(), asked, want)
	}

	// A Brain that already answers says nothing; one that is off, or a daemon
	// that cannot say, ends it at once.
	for _, first := range []*brain.HostState{{Ready: true}, {Problem: &brain.HostProblem{Code: "off"}}, nil} {
		out.Reset()
		asked = 0
		followBrainHost(&out, "", func() (*brain.HostState, error) { asked++; return first, nil }, func(time.Duration) {}, hostFollowBudget, time.Now)
		if out.Len() != 0 || asked != 1 {
			t.Fatalf("%+v: said %q after %d asks", first, out.String(), asked)
		}
	}

	// A status check is told once, and an agent that never answers is let go at the budget.
	out.Reset()
	asked = 0
	missing := &brain.HostState{Problem: &brain.HostProblem{Code: "not_installed", Executor: "claude"}}
	followBrainHost(&out, "", func() (*brain.HostState, error) { asked++; return missing, nil }, func(time.Duration) {}, 0, time.Now)
	if out.String() != "Brain has no agent. Install Claude Code: mewla deps -agent claude\n" || asked != 1 {
		t.Fatalf("status check said %q after %d asks", out.String(), asked)
	}
	clock = time.Unix(0, 0)
	asked = 0
	followBrainHost(io.Discard, "", func() (*brain.HostState, error) { asked++; return missing, nil }, func(d time.Duration) { clock = clock.Add(d) }, time.Minute, func() time.Time { return clock })
	if asked != 31 {
		t.Fatalf("followed %d asks over a minute, want 31", asked)
	}
}

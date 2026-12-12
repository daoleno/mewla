package main

import (
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/daoleno/mewla/daemon/brain"
)

// hostProblemTeller prints, on the terminal of a Mewla started by hand, what
// Brain's agent is missing as one next step: the same states the phone and
// the Mac app show (no agent, its own sign-in, not answering). It says Brain
// is ready once a started agent that was not ready answers.
type hostProblemTeller struct {
	mu       sync.Mutex
	w        io.Writer
	stateDir string
	install  func(id string) string
	// waiting: the last line said a started agent is not ready (its
	// sign-in, not answering). Only then does a cleared problem mean Brain
	// answers; after an install it clears for a moment while the agent starts.
	waiting bool
}

func (t *hostProblemTeller) tell(problem *brain.HostProblem) {
	t.mu.Lock()
	defer t.mu.Unlock()
	line := hostProblemLine(problem, t.stateDir, t.install)
	if problem == nil && t.waiting {
		line = "Brain is ready."
	}
	t.waiting = problem != nil && problem.Code == "not_ready"
	if line != "" {
		fmt.Fprintln(t.w, line)
	}
}

// hostProblemLine is the one next step for a host problem, empty when there
// is none to take (Brain switched off, nothing missing).
func hostProblemLine(problem *brain.HostProblem, stateDir string, install func(id string) string) string {
	if problem == nil {
		return ""
	}
	agent := agentName(problem.Executor)
	attach := "mewla attach" + stateDirFlag(stateDir) + " brain"
	switch problem.Code {
	case "off":
		return ""
	case "not_installed":
		if install != nil {
			return fmt.Sprintf("Brain has no agent. Install %s: %s", agent, install(problem.Executor))
		}
		return fmt.Sprintf("Brain has no agent. Install %s.", agent)
	case "not_ready":
		if problem.SignIn {
			return fmt.Sprintf("Sign in to %s: %s", agent, attach)
		}
		return fmt.Sprintf("%s is not answering Brain. See it: %s", agent, attach)
	}
	if detail, _, _ := strings.Cut(strings.TrimSpace(problem.Detail), "\n"); detail != "" {
		return detail
	}
	return fmt.Sprintf("Brain could not start %s.", agent)
}

// stateDirFlag names a state directory other than the default for a command
// the person runs, nothing for the default.
func stateDirFlag(stateDir string) string {
	if strings.TrimSpace(stateDir) == "" {
		return ""
	}
	return " -state-dir " + stateDir
}

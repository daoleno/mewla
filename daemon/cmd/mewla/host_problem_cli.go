package main

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/control"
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

// hostFollowBudget is how long the terminal that ran `mewla` keeps following
// Brain's agent after the pairing code: an agent's own sign-in is said only
// after a minute of it not answering, and a person may take a few to sign in.
const hostFollowBudget = 10 * time.Minute

// followBrainHost keeps the terminal that ran `mewla`, when the daemon is the
// system's (the boot unit the first run installs), told what Brain's agent is
// missing, one next step at a time as the foreground daemon's own terminal
// says it, until Brain answers ("Brain is ready.") or the budget runs out.
// A Brain that already answers says nothing; one that is off, or a daemon
// that cannot say (an older one), ends it at once.
func followBrainHost(w io.Writer, stateDir string, ask func() (*brain.HostState, error), wait func(time.Duration), budget time.Duration, now func() time.Time) {
	install := func(id string) string { return "mewla deps -agent " + id + stateDirFlag(stateDir) }
	end := now().Add(budget)
	said, waited := "", false
	for {
		state, err := ask()
		switch {
		case err != nil:
			// The daemon is starting or restarting: asked again.
		case state == nil:
			return
		case state.Ready:
			if waited {
				fmt.Fprintln(w, "Brain is ready.")
			}
			return
		case state.Problem != nil && state.Problem.Code == "off":
			return
		default:
			if line := hostProblemLine(state.Problem, stateDir, install); line != "" && line != said {
				fmt.Fprintln(w, line)
				said = line
			}
		}
		if !now().Before(end) {
			return
		}
		waited = true
		wait(2 * time.Second)
	}
}

// askBrainHost asks the running daemon for its Brain host state; nil when it
// has no Brain or cannot say.
func askBrainHost(stateDir string) func() (*brain.HostState, error) {
	return func() (*brain.HostState, error) {
		socket, err := control.DefaultSocketPath(stateDir)
		if err != nil {
			return nil, nil
		}
		response, err := control.CallWithTimeout(socket, control.Request{Type: "brain_host"}, 5*time.Second)
		if err != nil {
			return nil, err
		}
		if !response.OK || response.BrainHost == nil {
			return nil, nil
		}
		return response.BrainHost, nil
	}
}

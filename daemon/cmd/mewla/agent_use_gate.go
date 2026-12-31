package main

import (
	"errors"
	"strings"

	"github.com/daoleno/mewla/daemon/agentstep"
	"github.com/daoleno/mewla/daemon/agentuse"
	"github.com/daoleno/mewla/daemon/browser"
	"github.com/daoleno/mewla/daemon/control"
)

// controlGate asks the daemon about each browser tool call of a Worker. It
// lets a call through when the daemon cannot be reached: the browser needs
// the daemon anyway, and a call that cannot be told the person's say is no
// reason to fail.
type controlGate struct {
	cfg    cliConfig
	worker string
}

// newBrowserGate is the gate for a Worker, or nil for a process that is not one.
func newBrowserGate(stateDir, worker string) agentuse.Gate {
	if worker == "" {
		return nil
	}
	return controlGate{cfg: cliConfig{stateDir: stateDir}, worker: worker}
}

func (g controlGate) call(ask browser.Request) (*browser.Response, error) {
	resp, err := callControl(g.cfg, control.Request{Type: "browser", WorkerID: g.worker, BrowserRequest: &ask})
	if err != nil {
		return nil, nil
	}
	if !resp.OK {
		// Only the person's say (Stop) refuses a call; a daemon that
		// cannot answer about the browser lets it through, as one that is not there.
		if resp.Error != nil && resp.Error.Code == "browser_denied" {
			return nil, errors.New(resp.Error.Message)
		}
		return nil, nil
	}
	return resp.Browser, nil
}

func (g controlGate) Begin(step *agentstep.Step) error {
	_, err := g.call(browser.Request{Action: "begin", Step: step})
	return err
}

// Closing has the daemon take the last picture of the page before the call ends it.
func (g controlGate) Closing() {
	_, _ = g.call(browser.Request{Action: "closing"})
}

func (g controlGate) End() []string {
	r, _ := g.call(browser.Request{Action: "end"})
	if r == nil {
		return nil
	}
	return r.Notes
}

// Leave leaves the Worker's window for the person (agentuse.Handoff). Unlike a
// begin, a daemon that cannot answer is an error: the agent must not tell the
// person the page waits for them when it may not.
func (g controlGate) Leave(what string) (string, error) {
	resp, err := callControl(g.cfg, control.Request{Type: "browser", WorkerID: g.worker, BrowserRequest: &browser.Request{Action: "leave", What: what}})
	if err != nil {
		return "", err
	}
	if !resp.OK {
		if resp.Error != nil {
			return "", errors.New(resp.Error.Message)
		}
		return "", errors.New("Mewla could not leave the window for the person")
	}
	if resp.Browser == nil || len(resp.Browser.Notes) == 0 {
		return "Left for the person.", nil
	}
	return strings.Join(resp.Browser.Notes, "\n"), nil
}

// Kept says whether the Worker's window stays open as its tools go.
func (g controlGate) Kept() bool {
	r, _ := g.call(browser.Request{Action: "kept"})
	return r != nil && r.Kept
}

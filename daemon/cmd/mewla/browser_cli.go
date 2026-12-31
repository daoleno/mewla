package main

import (
	"runtime"
	"strings"

	"github.com/daoleno/mewla/daemon/browser"
	"github.com/daoleno/mewla/daemon/control"
)

// handleBrowserControl is the daemon's say over each browser tool call a Worker
// makes (see agentuse.Gate): begin, which only the person's Stop can refuse,
// and end, which tells the Worker what the person did on its monitor and what
// the browser said about its pages.
// The Worker's browser is a window on its monitor of the agent screen, so the
// say is the screen's: the same Stop that governs its display.
// Local control is owner-UID access, not a sandbox against arbitrary shell.
// On a Mac the Worker's window is in the person's Chrome, on the agent display,
// and the say is its entry in Screen's list (screen.AgentWindows).
func (a *controlApp) handleBrowserControl(req control.Request) control.Response {
	gate := a.browserGate()
	if req.BrowserRequest == nil || req.WorkerID == "" {
		return control.ErrorResponse("browser_unavailable", "A managed task is required")
	}
	switch req.BrowserRequest.Action {
	case "begin":
		if gate != nil {
			if err := gate.Begin(req.WorkerID); err != nil {
				return control.ErrorResponse("browser_denied", err.Error())
			}
		}
		if a.stills != nil && req.BrowserRequest.Step != nil {
			a.stills.Began(req.WorkerID, *req.BrowserRequest.Step)
		}
		return control.Response{OK: true, Browser: &browser.Response{}}
	case "closing":
		if a.stills != nil {
			a.stills.Part(req.WorkerID)
		}
		return control.Response{OK: true, Browser: &browser.Response{}}
	case "end":
		var notes []string
		if gate != nil {
			notes = gate.End(req.WorkerID)
		}
		if a.stills != nil {
			a.stills.Ended(req.WorkerID)
		}
		// What the browser said about the Worker's pages (a page Chrome took from it and did not give back).
		if a.agentUse != nil {
			notes = append(notes, a.agentUse.Bridge().TakeNotes(req.WorkerID)...)
		}
		return control.Response{OK: true, Browser: &browser.Response{Notes: notes}}
	case "leave":
		h, ok := gate.(windowHandoff)
		// The agents' own Chrome on Linux's virtual screen, and a Mac's agent windows in the person's Chrome, keep a
		// window past its Worker; the person's own Chrome elsewhere does not.
		mac := a.agentWindows != nil
		if gate == nil || !ok || (!mac && !a.browsers.VirtualScreen()) {
			return control.ErrorResponse("browser_unavailable", "Mewla cannot keep a window for the person on this computer yet: keep your Session open until they are done, and tell them where the page is.")
		}
		if err := h.Leave(req.WorkerID, req.BrowserRequest.What); err != nil {
			return control.ErrorResponse("browser_unavailable", err.Error())
		}
		name := strings.TrimSpace(req.BrowserRequest.What)
		if name == "" {
			name = "its page's name"
		} else {
			name = "“" + name + "”"
		}
		where := "The window stays in Mewla's Screen"
		if mac {
			computer := "this computer's"
			if runtime.GOOS == "darwin" {
				computer = "this Mac's"
			}
			where = "The window stays in Mewla's Screen (and on " + computer + " own screen when the person brings it there)"
		}
		return control.Response{OK: true, Browser: &browser.Response{Notes: []string{"Left for the person. " + where + " as " + name + " until they close it or nobody uses it for an hour, even after you end. " +
			"Tell them what to do on it now, then end your turn; do not wait or poll. They need press nothing: once they have used the page and left it alone for a few seconds, Mewla wakes you in this Session to look at it. " +
			"Never type a password or code for them."}}}
	case "kept":
		// Asked as the Worker's tools go: a page left for the person stays, and so does the window of a Worker
		// still open, whose agent is only restarting its tools.
		h, ok := gate.(windowHandoff)
		kept := ok && h.Kept(req.WorkerID)
		if !kept {
			kept = a.keptForRestart(req.WorkerID)
		}
		return control.Response{OK: true, Browser: &browser.Response{Kept: kept}}
	}
	return control.ErrorResponse("browser_denied", "Agents may only begin and end a browser call")
}

// windowHandoff is the agent screen's say over a window an agent leaves for
// the person (vdisplay.Service): it outlives the Worker.
type windowHandoff interface {
	Leave(worker, what string) error
	Kept(worker string) bool
}

// browserWindowGate is what has the person's say over a Worker's browser calls.
type browserWindowGate interface {
	Begin(worker string) error
	End(worker string) []string
}

// browserGate is the Mac's agent windows when there are any, else the agent
// screen's displays (Linux; elsewhere they let every call through), or nil.
func (a *controlApp) browserGate() browserWindowGate {
	if a.agentWindows != nil {
		return a.agentWindows
	}
	if a.displays != nil {
		return a.displays
	}
	return nil
}

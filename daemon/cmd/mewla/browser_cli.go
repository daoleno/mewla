package main

import (
	"strings"

	"github.com/daoleno/mewla/daemon/browser"
	"github.com/daoleno/mewla/daemon/control"
)

// handleBrowserControl is the daemon's say over each browser tool call a Worker
// makes (see agentuse.Gate): begin, which the person's take over or Stop can
// refuse, and end, which tells the Worker what the person did on its monitor
// and what the browser said about its pages.
// The Worker's browser is a window on its monitor of the agent screen, so the
// say is the screen's: the same Hold and Stop that govern its display.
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
		return control.Response{OK: true, Browser: &browser.Response{}}
	case "end":
		var notes []string
		if gate != nil {
			notes = gate.End(req.WorkerID)
		}
		// What the browser said about the Worker's pages (a page Chrome took from it and did not give back).
		if a.agentUse != nil {
			notes = append(notes, a.agentUse.Bridge().TakeNotes(req.WorkerID)...)
		}
		return control.Response{OK: true, Browser: &browser.Response{Notes: notes}}
	case "leave":
		h, ok := gate.(windowHandoff)
		// Only the agents' own Chrome on Linux's virtual screen keeps a window past its Worker; a Mac, or the
		// person's own Chrome, does not.
		if gate == nil || !ok || a.agentWindows != nil || a.browsers == nil || !a.browsers.VirtualScreen() {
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
		return control.Response{OK: true, Browser: &browser.Response{Notes: []string{"Left for the person. The window stays in Mewla's Screen after you end, as " + name + ", until they give it back, close it, or nobody uses it for an hour. Tell them what to do on it now; do not wait for them."}}}
	case "kept":
		h, ok := gate.(windowHandoff)
		return control.Response{OK: true, Browser: &browser.Response{Kept: ok && h.Kept(req.WorkerID)}}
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

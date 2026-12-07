package main

import (
	"log/slog"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

// A Worker's browser tools go when its agent ends, and also when the agent
// restarts them (Claude reconnects or resumes a Session's MCP servers) while
// the Worker works on. 12-07: a Worker's Apple account page closed with its old
// tools, and the agent never knew. While the Worker is open its window is kept
// as the tools go, and its next tools take it back with every tab
// (agentuse.Bridge rejoin); once the Worker ends, its window is let go and
// closes, as before.

// toolWindows is the browser bridge's say over a Worker's window: which it is,
// and keeping it open past its tools.
type toolWindows interface {
	WindowsOf(worker string) []string
	KeepWindow(id string, on bool)
}

// keptWindowCheck is how often a window kept for a Worker's next tools checks
// that the Worker is still open.
var keptWindowCheck = 5 * time.Second

// keptForRestart keeps the open Worker's window for its next tools and says
// whether there was one.
func (a *controlApp) keptForRestart(worker string) bool {
	windows := a.browserToolWindows()
	if windows == nil || !a.workerOpen(worker) {
		return false
	}
	ids := windows.WindowsOf(worker)
	if len(ids) == 0 {
		return false
	}
	for _, id := range ids {
		windows.KeepWindow(id, true)
	}
	a.restartKeepMu.Lock()
	watching := a.restartKept[worker]
	if !watching {
		if a.restartKept == nil {
			a.restartKept = map[string]bool{}
		}
		a.restartKept[worker] = true
	}
	a.restartKeepMu.Unlock()
	if !watching {
		go a.letGoWhenWorkerEnds(worker, windows, keptWindowCheck)
	}
	browserRestartLogger.Info("kept a Worker's window for its next browser tools", applog.Session(worker), slog.Any("windows", ids))
	return true
}

// letGoWhenWorkerEnds stops keeping the Worker's window once the Worker is
// closed: it closes then, unless its page was left for the person (theirs) or
// tools still hold it (they close it as they go).
func (a *controlApp) letGoWhenWorkerEnds(worker string, windows toolWindows, every time.Duration) {
	for a.workerOpen(worker) {
		time.Sleep(every)
	}
	a.restartKeepMu.Lock()
	delete(a.restartKept, worker)
	a.restartKeepMu.Unlock()
	if h, ok := a.browserGate().(windowHandoff); ok && h.Kept(worker) {
		return
	}
	for _, id := range windows.WindowsOf(worker) {
		windows.KeepWindow(id, false)
	}
}

// browserToolWindows is the bridge to the Workers' browser windows, or nil.
func (a *controlApp) browserToolWindows() toolWindows {
	if a.toolWindows != nil {
		return a.toolWindows
	}
	if a.agentUse != nil {
		return a.agentUse.Bridge()
	}
	return nil
}

var browserRestartLogger = applog.Component("browser")

type restartKeep struct {
	restartKeepMu sync.Mutex
	restartKept   map[string]bool
}

package main

import (
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/browser"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/control"
)

type fakeToolWindows struct {
	mu      sync.Mutex
	windows map[string]string
	keeps   []string
}

func (f *fakeToolWindows) WindowsOf(worker string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id := f.windows[worker]; id != "" {
		return []string{id}
	}
	return nil
}

func (f *fakeToolWindows) KeepWindow(id string, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if on {
		f.keeps = append(f.keeps, "keep "+id)
	} else {
		f.keeps = append(f.keeps, "let go "+id)
	}
}

func (f *fakeToolWindows) said() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.keeps...)
}

func askKept(app *controlApp, worker string) bool {
	resp := app.handleBrowserControl(control.Request{Type: "browser", WorkerID: worker, BrowserRequest: &browser.Request{Action: "kept"}})
	return resp.OK && resp.Browser != nil && resp.Browser.Kept
}

// 12-07: Claude restarted a Session's MCP servers, and the browser tools that went closed the Worker's Apple account
// page (the supervisor asks "kept" as they go). A Worker still open keeps its window for its next tools; a Worker
// that ended, or one with no window, does not.
func TestAnOpenWorkersWindowIsKeptAsItsToolsRestart(t *testing.T) {
	was := keptWindowCheck
	keptWindowCheck = time.Hour
	t.Cleanup(func() { keptWindowCheck = was })

	fw := newFakeControlWatcher()
	fw.workers["w-open"] = &classifier.Worker{ID: "w-open", Command: "claude"}
	fw.workers["w-none"] = &classifier.Worker{ID: "w-none", Command: "claude"}
	windows := &fakeToolWindows{windows: map[string]string{"w-open": "c1", "w-ended": "c2"}}
	app := &controlApp{watcher: fw, toolWindows: windows}
	if !askKept(app, "w-open") {
		t.Fatal("an open Worker's window was not kept as its tools went")
	}
	if got := windows.said(); len(got) != 1 || got[0] != "keep c1" {
		t.Fatalf("the extension was told %v, want to keep c1", got)
	}
	if askKept(app, "w-ended") {
		t.Fatal("an ended Worker's window was kept")
	}
	if askKept(app, "w-none") {
		t.Fatal("a Worker with no window was said to keep one")
	}
	if got := windows.said(); len(got) != 1 {
		t.Fatalf("the extension was told %v", got)
	}
}

// Once the Worker is closed, its window is no longer kept: it closes with its tools, or at once when they are gone.
func TestAKeptWindowIsLetGoWhenItsWorkerEnds(t *testing.T) {
	windows := &fakeToolWindows{windows: map[string]string{"w-gone": "c3"}}
	app := &controlApp{watcher: newFakeControlWatcher(), toolWindows: windows}
	app.letGoWhenWorkerEnds("w-gone", windows, time.Millisecond)
	if got := windows.said(); len(got) != 1 || got[0] != "let go c3" {
		t.Fatalf("the extension was told %v, want to let go of c3", got)
	}
}

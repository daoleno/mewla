package server

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/vdisplay"
)

// heldViewGrace is how long an agent display a person held stays held after
// their phone left it: the app went out of sight (to read a sign-in code in
// another app, to answer a message), or its socket was lost. Their next view
// of the display from the same device takes the hold back as it was, the
// window still laid out for the phone. Past it the agent goes on.
const heldViewGrace = 2 * time.Minute

// viewParking keeps the held views whose phone left, for heldViewGrace, by
// device and display. The zero value is ready.
type viewParking struct {
	mu    sync.Mutex
	views map[string]*parkedView
}

type parkedView struct {
	view  *vdisplay.Viewer
	timer *time.Timer
}

func parkingKey(device, worker string) string { return device + "\x00" + worker }

// park keeps view, still holding, until take or the grace ends (then it is
// closed, which lets the agent go on). One a device left on the same display
// before is closed now.
func (p *viewParking) park(device, worker string, view *vdisplay.Viewer, grace time.Duration) {
	key := parkingKey(device, worker)
	parked := &parkedView{view: view}
	p.mu.Lock()
	if p.views == nil {
		p.views = map[string]*parkedView{}
	}
	old := p.views[key]
	p.views[key] = parked
	parked.timer = time.AfterFunc(grace, func() {
		p.mu.Lock()
		mine := p.views[key] == parked
		if mine {
			delete(p.views, key)
		}
		p.mu.Unlock()
		if mine {
			view.Close()
		}
	})
	p.mu.Unlock()
	if old != nil && old.timer.Stop() {
		old.view.Close()
	}
}

// take is the view the device left holding on this display, or nil.
func (p *viewParking) take(device, worker string) *vdisplay.Viewer {
	key := parkingKey(device, worker)
	p.mu.Lock()
	defer p.mu.Unlock()
	parked := p.views[key]
	if parked == nil || !parked.timer.Stop() {
		return nil
	}
	delete(p.views, key)
	return parked.view
}

// viewLost says whether a view's socket ended without the app closing it (a
// reset, a dropped network, silence): its phone may come back to it.
func viewLost(cause error) bool {
	end := viewEnd(context.Background(), cause)
	return strings.HasPrefix(end, "socket_lost") || end == "socket_silent"
}

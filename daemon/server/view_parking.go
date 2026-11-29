package server

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/screencast"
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
	// live are the views open now that hold their display, by device and
	// display: a phone that comes back before this computer has noticed its
	// last socket is gone (that takes up to viewerReadIdle) takes the hold
	// over from it (handover).
	live map[string]*liveView
}

// liveView is an open view that holds its display.
type liveView struct {
	// supersede ends the view, its hold handed to the next view.
	supersede func()
	// released is closed once the view has been parked or closed.
	released chan struct{}
}

// holds records that the open view lv holds (on) its display, or not.
func (p *viewParking) holds(device, worker string, lv *liveView, on bool) {
	key := parkingKey(device, worker)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.live == nil {
		p.live = map[string]*liveView{}
	}
	switch {
	case on:
		p.live[key] = lv
	case p.live[key] == lv:
		delete(p.live, key)
	}
}

// handover ends an older open view of this device that holds the display,
// and waits (a moment at most) for its hold to be parked for take.
func (p *viewParking) handover(device, worker string) {
	key := parkingKey(device, worker)
	p.mu.Lock()
	old := p.live[key]
	delete(p.live, key)
	p.mu.Unlock()
	if old == nil {
		return
	}
	old.supersede()
	select {
	case <-old.released:
	case <-time.After(2 * time.Second):
	}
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

// errViewSuperseded ends a view whose phone came back on a new one.
var errViewSuperseded = errors.New("superseded by the same device's new view")

// viewLost says whether a view ended without the app closing it, so its phone
// may come back to it: its socket was reset or went silent, its video link
// failed (the network went away), or the same phone opened a new view.
func viewLost(cause, cast error) bool {
	if errors.Is(cause, errViewSuperseded) || errors.Is(cast, screencast.ErrViewerLost) {
		return true
	}
	end := viewEnd(context.Background(), cause)
	return strings.HasPrefix(end, "socket_lost") || end == "socket_silent"
}

//go:build linux

package vdisplay

import (
	"errors"
	"strings"
	"time"
)

// A page an agent hands the person (a sign-in, a code, a captcha, a payment)
// must not close with the agent. The agent says so (Leave), or the person
// holds the window when its Worker ends; then the Worker's end does not take
// the window away but hands it to the person (HandOff): Screen lists it on its
// own, named by its page, with no agent on it. It lasts until the person gives
// it back or closes it (finish), or nobody uses it for IdleClose (SweepIdle);
// the idle time starts again when it is handed off.

var (
	errNoWindow = errors.New("You have no browser window to leave for the person: open the page first.")
	errNoAgent  = errors.New("No agent works on this page any more: it was left for the person.")
	errNotLeft  = errors.New("Only a page left for the person can be closed here.")
)

// SetKeep tells the service how to keep a Worker's browser window open after
// its agent's browser tools let go of it (on), or not (off).
func (s *Service) SetKeep(keep func(worker string, on bool)) {
	s.mu.Lock()
	s.keep = keep
	s.mu.Unlock()
}

// Leave marks the Worker's browser window as left for the person: it stays on
// Screen after the Worker ends. what is what the agent says the page is.
func (s *Service) Leave(worker, what string) error {
	w := s.live(worker)
	if w == nil {
		return errNoWindow
	}
	w.mu.Lock()
	if w.windows == 0 {
		w.mu.Unlock()
		return errNoWindow
	}
	was := w.left || w.person > 0
	w.left = true
	if what = strings.TrimSpace(what); what != "" {
		w.leftWhat = clip(what, 80)
	}
	w.mu.Unlock()
	s.persist()
	if !was {
		s.keepWindow(worker, true)
	}
	return nil
}

// Kept says whether the Worker's window is to outlive its agent's browser
// tools: left for the person, or held by them now.
func (s *Service) Kept(worker string) bool {
	s.mu.Lock()
	w := s.displays[worker]
	s.mu.Unlock()
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.windows > 0 && (w.left || w.person > 0)
}

// HandOff is what happens to an ended Worker's display. A browser window it
// left for the person, or one the person holds, is handed to them and true is
// returned (again, each time it is asked); anything else is forgotten.
func (s *Service) HandOff(worker string) bool {
	s.mu.Lock()
	w := s.displays[worker]
	detached := s.detached
	s.mu.Unlock()
	if w == nil || detached {
		return false
	}
	w.mu.Lock()
	if w.handoff {
		w.mu.Unlock()
		return true
	}
	hand := w.windows > 0 && (w.left || w.person > 0)
	if hand {
		now := time.Now()
		w.handoff = true
		w.left = true
		w.halted = false
		w.acting = 0
		// The hour starts now: a page opened long before its agent ended is not
		// closed a moment after it is handed over.
		w.used, w.seen = now, now
		w.input, w.during, w.handback, w.told = Input{}, false, time.Time{}, true
	}
	w.mu.Unlock()
	if !hand {
		s.Forget(worker)
		return false
	}
	s.mu.Lock()
	delete(s.closedIdle, worker)
	s.mu.Unlock()
	s.persist()
	return true
}

// CloseHandoff closes a window left for the person, at their word in Screen.
func (s *Service) CloseHandoff(worker string) error {
	s.mu.Lock()
	w := s.displays[worker]
	s.mu.Unlock()
	if w == nil || !w.isHandoff() {
		return errNotLeft
	}
	s.finish(w)
	return nil
}

// finish closes a window left for the person once they are done with it:
// given back or closed. The browser closes it (the closed hook); nobody is told.
func (s *Service) finish(w *workerDisplay) {
	s.mu.Lock()
	current := s.displays[w.worker] == w
	closed := s.idleClosed
	s.mu.Unlock()
	if !current {
		return
	}
	if closed != nil {
		closed(w.worker, s.entryName(w.worker), WhyDone)
	}
	s.Forget(w.worker)
}

// entryName is the display's name as Screen lists it: its Worker's, or for a
// page left for the person, the page's.
func (s *Service) entryName(worker string) string {
	s.mu.Lock()
	w := s.displays[worker]
	s.mu.Unlock()
	if w != nil {
		w.mu.Lock()
		handoff, what, page := w.handoff, w.leftWhat, w.page
		w.mu.Unlock()
		if handoff {
			return handoffName(what, page)
		}
	}
	return s.nameOf(worker)
}

// keepWindow tells the browser whether the Worker's window outlives its
// agent's tools.
func (s *Service) keepWindow(worker string, on bool) {
	s.mu.Lock()
	keep := s.keep
	s.mu.Unlock()
	if keep != nil {
		keep(worker, on)
	}
}

func (w *workerDisplay) isHandoff() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.handoff
}

// handoffName is how Screen names a window left for the person: what the
// agent said it is, with its page's host, or the host alone.
func handoffName(what, page string) string {
	host := strings.TrimPrefix(page, "www.")
	switch {
	case what != "" && host != "" && !strings.Contains(strings.ToLower(what), strings.ToLower(host)):
		return what + " · " + host
	case what != "":
		return what
	case host != "":
		return host
	}
	return "A page left for you"
}

func clip(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	return string(runes[:n-1]) + "…"
}

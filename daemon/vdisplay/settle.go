package vdisplay

import (
	"sync"
	"time"
)

// A page an agent left for the person (browser_leave_for_person: a sign-in, a
// captcha, a code) needs no button to hand back. The person just uses it; once
// they have clicked, typed or pasted on it and then left it alone for
// PageSettleQuiet, the agent waiting on it is woken to read it and judge
// whether the step is done. If it is not, the agent leaves the page again and
// waits for the next time the person stops. Scrolling alone is reading, not
// doing, and wakes nobody.
const PageSettleQuiet = 10 * time.Second

// settleQuiet is the quiet wait a Settle without its own uses (shorter in tests).
var settleQuiet = PageSettleQuiet

// Acted says whether the person did something on the page, not only looked.
func (i Input) Acted() bool { return i.Clicks > 0 || i.Keys > 0 || i.Pastes > 0 }

// Settle runs a wake once the person's use of a left page has settled: each
// Used (re)starts the quiet wait, and the wake runs when it passes with no
// more. The zero value is ready.
type Settle struct {
	mu    sync.Mutex
	timer *time.Timer
}

// Used notes the person's use of the page: wake runs after quiet (PageSettleQuiet when zero) unless they use it
// again first.
func (s *Settle) Used(quiet time.Duration, wake func()) {
	if quiet <= 0 {
		quiet = settleQuiet
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
	}
	s.timer = time.AfterFunc(quiet, wake)
}

// Stop drops a wake that has not run (the page is no longer left, or is gone).
func (s *Settle) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

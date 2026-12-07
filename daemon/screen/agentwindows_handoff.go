package screen

import (
	"errors"
	"image"
	"log/slog"
	"strings"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/vdisplay"
)

// A page an agent hands the person on a Mac (a captcha, a sign-in, a consent
// tick), as on Linux's agent screen (vdisplay/handoff_linux.go): the agent
// says so (Leave), and its window outlives its tools and its Worker. Screen
// lists it as left for the person; a Worker that ends meanwhile hands it to
// them (HandOff), named by its page, until they give it back, close it, or
// nobody uses it for IdleClose.
//
// The person does it where they are: in Screen's view of the window, or, at
// the Mac itself, on its own screen (Front): the window comes off the agent
// display, which nobody sees, onto the person's display in front, and goes
// back when they are done (Back). 12-07: a Worker on a MacBook stopped at a
// captcha, its window on the agent display beside the built-in screen, where
// the owner at the MacBook could not see it.
//
// When the person is done with a page a live Worker left (Give back in
// Screen, or Done after Front), the Worker is woken to carry on (personDone).

var (
	errLeaveNoWindow = errors.New("You have no browser window to leave for the person: open the page first.")
	errNotLeftHere   = errors.New("Only a page left for the person can be closed here.")
	errNoPersonPlace = errors.New("This Mac's own screen could not be found")
)

// personScreener is an agent display that can say where the person's own
// screen is (global points): the display they look at, not Mewla's.
type personScreener interface {
	PersonScreen() (image.Rectangle, bool)
}

// SetKeep is how a window is kept open after its agent's tools let go of it
// (on), or not, by the bridge's key for it.
func (a *AgentWindows) SetKeep(keep func(key string, on bool)) {
	a.mu.Lock()
	a.keep = keep
	a.mu.Unlock()
}

// SetPersonDone is what wakes a live Worker whose left page the person is
// done with: what is what the agent said the page was.
func (a *AgentWindows) SetPersonDone(done func(worker, what string)) {
	a.mu.Lock()
	a.personDone = done
	a.mu.Unlock()
}

// SetFront is how a window is brought onto the person's screen: its page at
// content (global points), in front and with the focus. The bridge asks the
// extension; reflow with zoom 0 puts it back.
func (a *AgentWindows) SetFront(front func(key string, content image.Rectangle) (image.Rectangle, string, error)) {
	a.mu.Lock()
	a.front = front
	a.mu.Unlock()
}

// keepWindows tells the browser whether the Worker's windows outlive its
// agent's tools.
func (a *AgentWindows) keepWindows(worker string, on bool) {
	a.mu.Lock()
	keep := a.keep
	var keys []string
	for _, w := range a.windowsOfLocked(worker) {
		keys = append(keys, w.key)
	}
	a.mu.Unlock()
	if keep == nil {
		return
	}
	for _, key := range keys {
		keep(key, on)
	}
}

// Leave marks the Worker's browser window as left for the person: it stays in
// Screen after the Worker ends. what is what the agent says the page is.
func (a *AgentWindows) Leave(worker, what string) error {
	a.mu.Lock()
	owner := a.owners[worker]
	if owner == nil || len(a.windowsOfLocked(worker)) == 0 {
		a.mu.Unlock()
		return errLeaveNoWindow
	}
	was := owner.left || owner.person > 0
	owner.left = true
	if what = strings.TrimSpace(what); what != "" {
		owner.leftWhat = clipText(what, 80)
	}
	a.mu.Unlock()
	if !was {
		a.keepWindows(worker, true)
	}
	logger.Info("an agent left its page for the person", applog.Session(worker), slog.String("what", what))
	return nil
}

// Kept says whether the Worker's window is to outlive its agent's tools: left
// for the person, or held by them now.
func (a *AgentWindows) Kept(worker string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	owner := a.owners[worker]
	return owner != nil && len(a.windowsOfLocked(worker)) > 0 && (owner.left || owner.person > 0)
}

// HandOff is what happens to an ended Worker's windows: a page it left for the
// person, or one they hold, is handed to them and true is returned (again,
// each time it is asked); anything else is not, and false is returned.
func (a *AgentWindows) HandOff(worker string) bool {
	a.mu.Lock()
	owner := a.owners[worker]
	if owner == nil || len(a.windowsOfLocked(worker)) == 0 {
		a.mu.Unlock()
		return false
	}
	if owner.handoff {
		a.mu.Unlock()
		return true
	}
	if !owner.left && owner.person == 0 {
		a.mu.Unlock()
		return false
	}
	now := a.now()
	owner.handoff, owner.left = true, true
	owner.acting = 0
	// The hour starts now: a page opened long before its agent ended is not
	// closed a moment after it is handed over.
	owner.used, owner.seen = now, now
	owner.input, owner.during, owner.told = vdisplay.Input{}, false, true
	delete(a.halted, worker)
	delete(a.closed, worker)
	a.mu.Unlock()
	logger.Info("handed a page its agent left to the person", applog.Session(worker))
	return true
}

// CloseHandoff closes a window left for the person, at their word in Screen.
func (a *AgentWindows) CloseHandoff(worker string) error {
	a.mu.Lock()
	owner := a.owners[worker]
	handoff := owner != nil && owner.handoff
	a.mu.Unlock()
	if !handoff {
		return errNotLeftHere
	}
	a.finish(worker)
	return nil
}

// finish closes a handed-off window once the person is done with it: given
// back or closed. Nobody is told.
func (a *AgentWindows) finish(worker string) {
	a.mu.Lock()
	closed := a.idleClosed
	name := ""
	if owner := a.owners[worker]; owner != nil {
		name = vdisplay.HandoffName(owner.leftWhat, owner.page)
	}
	a.mu.Unlock()
	if closed != nil {
		closed(worker, name, vdisplay.WhyDone)
	}
	a.Forget(worker)
}

// personGaveBack is the person done with the Worker's window, by their word
// (Give back, Done): a handed-off one closes, and a live Worker that left it
// for them is woken to carry on.
func (a *AgentWindows) personGaveBack(worker string, owner *windowOwner) {
	a.mu.Lock()
	if a.owners[worker] != owner || owner.person > 0 {
		a.mu.Unlock()
		return
	}
	handoff, left, what := owner.handoff, owner.left, owner.leftWhat
	done := a.personDone
	if left && !handoff {
		// Done with: the window goes with its agent's tools again.
		owner.left = false
	}
	a.mu.Unlock()
	switch {
	case handoff:
		go a.finish(worker)
	case left:
		a.keepWindows(worker, false)
		if done != nil {
			go done(worker, what)
		}
	}
}

// frontSize is the page's size on the person's screen: as large as the screen
// leaves room for below its menu bar and the window's own bars, up to a
// comfortable desktop page.
func frontSize(screen image.Rectangle) (w, h int) {
	w = min(screen.Dx()-80, 1280)
	h = min(screen.Dy()-macMenuBar-macReflowChrome-40, 900)
	return w, h
}

// Front brings the Worker's window onto the person's own screen, in front and
// with the focus, and holds the agent off until Back: the person is at the Mac
// and does the page there.
func (a *AgentWindows) Front(worker string) error {
	a.mu.Lock()
	owner := a.owners[worker]
	front := a.front
	var key string
	if list := a.windowsOfLocked(worker); len(list) > 0 {
		key = list[0].key
	}
	a.mu.Unlock()
	if owner == nil || key == "" {
		return errNoWindow
	}
	if front == nil {
		return errors.New("the browser can't bring the window onto this Mac's screen")
	}
	screener, ok := a.viewer.(personScreener)
	if !ok {
		return errNoPersonPlace
	}
	screen, ok := screener.PersonScreen()
	if !ok {
		return errNoPersonPlace
	}
	w, h := frontSize(screen)
	if w < 320 || h < 240 {
		return errNoPersonPlace
	}
	left := screen.Min.X + (screen.Dx()-w)/2
	top := screen.Min.Y + macMenuBar + macReflowChrome
	content, host, err := front(key, image.Rect(left, top, left+w, top+h))
	if err != nil {
		return err
	}
	a.mu.Lock()
	if !owner.front {
		if owner.person == 0 {
			owner.held = a.now()
		}
		owner.person++
		owner.front = true
	}
	owner.fit = windowFit{key: key, content: content, zoom: 1, host: host, front: true}
	delete(a.halted, worker) // holding lifts a Stop
	a.mu.Unlock()
	a.tellFit(owner)
	logger.Info("brought an agent's window onto the person's screen", applog.Session(worker), slog.String("page", content.String()))
	return nil
}

// Back puts a window the person brought onto their screen back on the agent
// display: they are done with it.
func (a *AgentWindows) Back(worker string) error {
	a.mu.Lock()
	owner := a.owners[worker]
	if owner == nil || !owner.front {
		a.mu.Unlock()
		return errNoWindow
	}
	owner.front = false
	owner.person--
	if owner.person == 0 {
		owner.handback = a.now()
	}
	a.mu.Unlock()
	a.unfit(owner)
	a.personGaveBack(worker, owner)
	return nil
}

// reflowState is how the owner's window is shown, for its views.
func (o *windowOwner) reflowState() vdisplay.Reflow {
	if o.fit.front {
		return vdisplay.Reflow{Front: true, Host: o.fit.host}
	}
	return vdisplay.Reflow{On: !o.fit.content.Empty(), Host: o.fit.host}
}

func clipText(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	return string(runes[:n-1]) + "…"
}

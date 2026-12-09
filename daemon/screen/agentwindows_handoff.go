package screen

import (
	"errors"
	"image"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/vdisplay"
)

// A page an agent hands the person on a Mac (a captcha, a sign-in, a consent
// tick), as on Linux's agent screen (vdisplay/handoff_linux.go): the agent
// says so (Leave), and its window outlives its tools and its Worker. Screen
// lists it as left for the person; a Worker that ends meanwhile hands it to
// them (HandOff), named by its page, until they close it or nobody uses it
// for IdleClose.
//
// The person does it where they are: in Screen's view of the window, or, at
// the Mac itself, on its own screen (Front): the window comes off the agent
// display, which nobody sees, onto the person's display in front, and goes
// back when they put it back (Back). 12-07: a Worker on a MacBook stopped at a
// captcha, its window on the agent display beside the built-in screen, where
// the owner at the MacBook could not see it.
//
// No button hands a page back: once the person has used a page a live Worker
// left and then left it alone (vdisplay.Settle), or put it back after Front,
// the Worker is woken to read it and carry on, or leave it again (settled).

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

// SetPersonDone is what wakes a live Worker whose left page the person used
// and then left alone: what is what the agent said the page was.
func (a *AgentWindows) SetPersonDone(done func(worker, what string)) {
	a.mu.Lock()
	a.personDone = done
	a.mu.Unlock()
}

// SetSettleQuiet sets how long the person leaves a page left for them alone,
// after using it, before its agent is woken (vdisplay.PageSettleQuiet when
// zero): shorter on a test rig.
func (a *AgentWindows) SetSettleQuiet(quiet time.Duration) {
	a.mu.Lock()
	a.settleQuiet = quiet
	a.mu.Unlock()
}

// SetFront is how a window is brought onto the person's screen: the window at
// content's top left and its page content's size (global points), in front and
// with the focus; it answers where the page is. The bridge asks the extension;
// reflow with zoom 0 puts it back.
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
	was := owner.left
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
// for the person.
func (a *AgentWindows) Kept(worker string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	owner := a.owners[worker]
	return owner != nil && len(a.windowsOfLocked(worker)) > 0 && owner.left
}

// HandOff is what happens to an ended Worker's windows: a page it left for the
// person is handed to them and true is returned (again, each time it is
// asked); anything else is not, and false is returned.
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
	if !owner.left {
		a.mu.Unlock()
		return false
	}
	owner.settle.Stop()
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

// finish closes a handed-off window once the person closed it. Nobody is told.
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

// settled wakes the live Worker whose left page the person used and then left
// alone, or put back after Front: it reads the page and judges whether the
// step is done. The page is its own again; it leaves it once more (Leave) if
// the step is not done. A Worker acting now, or one that ended (a handoff), is
// not woken.
func (a *AgentWindows) settled(worker string, owner *windowOwner) {
	a.mu.Lock()
	if a.owners[worker] != owner || !owner.left || owner.handoff || owner.acting > 0 || owner.front {
		a.mu.Unlock()
		return
	}
	owner.left = false
	what, done := owner.leftWhat, a.personDone
	a.mu.Unlock()
	a.keepWindows(worker, false)
	if done != nil {
		done(worker, what)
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
// with the focus, until Back: the person is at the Mac and does the page
// there. The agent is not held off.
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
	// Laid out for a view first: the agent display takes its own shape back before the window leaves it.
	a.unfit(owner)
	left := screen.Min.X + (screen.Dx()-w)/2
	// The window's top left (the page is below the window's own bars), below a Mac's menu bar.
	top := screen.Min.Y + macMenuBar
	content, host, err := front(key, image.Rect(left, top, left+w, top+h))
	if err != nil {
		return err
	}
	a.mu.Lock()
	owner.front = true
	owner.fitter = 0
	owner.fit = windowFit{key: key, content: content, zoom: 1, host: host, front: true}
	a.mu.Unlock()
	a.tellFit(owner)
	logger.Info("brought an agent's window onto the person's screen", applog.Session(worker), slog.String("page", content.String()))
	return nil
}

// Back puts a window the person brought onto their screen back on the agent
// display; an agent waiting on the page there is woken to look at it.
func (a *AgentWindows) Back(worker string) error {
	a.mu.Lock()
	owner := a.owners[worker]
	if owner == nil || !owner.front {
		a.mu.Unlock()
		return errNoWindow
	}
	owner.front = false
	a.mu.Unlock()
	a.unfit(owner)
	go a.settled(worker, owner)
	return nil
}

// reflowState is how the owner's window is shown, for its views.
// reflowStateLocked is reflowState under mu.
func (o *windowOwner) reflowStateLocked(mu *sync.Mutex) vdisplay.Reflow {
	mu.Lock()
	defer mu.Unlock()
	return o.reflowState()
}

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

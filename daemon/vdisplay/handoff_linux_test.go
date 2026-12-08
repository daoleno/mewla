//go:build linux

package vdisplay

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// keeps records what the service told the browser about keeping windows.
type keeps struct {
	mu  sync.Mutex
	got []string
}

func (k *keeps) keep(worker string, on bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.got = append(k.got, map[bool]string{true: "+", false: "-"}[on]+worker)
}

func (k *keeps) list() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string(nil), k.got...)
}

// closes records the windows the service closed, with why.
type closes struct {
	mu  sync.Mutex
	got []string
}

func (c *closes) closed(worker, _, why string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.got = append(c.got, worker+": "+why)
}

func (c *closes) list() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.got...)
}

func windowFor(t *testing.T, s *Service, worker string) {
	t.Helper()
	if _, err := s.Monitor(context.Background(), worker); err != nil {
		t.Fatal(err)
	}
	s.Windows(worker, 1)
}

// 12-03: a Worker left a Google sign-in for the person and ended; its window
// went with it and Screen showed nothing. A window left for the person now
// outlives its Worker: Screen lists it on its own, named by its page, with no
// agent to stop, and it closes after the idle time counted from the hand-off.
func TestLeftWindowOutlivesItsWorker(t *testing.T) {
	s := newService(t)
	open := map[string]bool{"w1": true}
	var mu sync.Mutex
	s.SetAlive(func(w string) bool { mu.Lock(); defer mu.Unlock(); return open[w] })
	s.SetNames(func(string) string { return "claude" })
	k, c := &keeps{}, &closes{}
	s.SetKeep(k.keep)
	s.SetIdleClose(time.Hour, c.closed)
	if err := s.Leave("w1", "Google sign-in"); !errors.Is(err, errNoWindow) {
		t.Fatalf("leave with no window = %v", err)
	}
	windowFor(t, s, "w1")
	if s.Kept("w1") {
		t.Fatal("kept before it was left")
	}
	if err := s.Leave("w1", "Google sign-in"); err != nil {
		t.Fatal(err)
	}
	if got := k.list(); len(got) != 1 || got[0] != "+w1" || !s.Kept("w1") {
		t.Fatalf("keeps = %v, kept %v", got, s.Kept("w1"))
	}
	s.PageHost("w1", "accounts.google.com")
	if l := s.List(); len(l) != 1 || !l[0].Left || l[0].Handoff || l[0].Name != "claude" {
		t.Fatalf("while its Worker runs = %+v", l)
	}

	// The window was opened long ago; its Worker ends now.
	s.mu.Lock()
	s.displays["w1"].used = time.Now().Add(-55 * time.Minute)
	s.mu.Unlock()
	mu.Lock()
	open["w1"] = false
	mu.Unlock()
	l := s.List()
	if len(l) != 1 || l[0].ID != "w1" || !l[0].Handoff || l[0].Name != "Google sign-in · accounts.google.com" || l[0].Page != "accounts.google.com" || l[0].Browser != 1 {
		t.Fatalf("after its Worker ended = %+v", l)
	}
	if !s.HandOff("w1") {
		t.Fatal("asked again, the hand-off is not said")
	}
	if err := s.Halt("w1"); !errors.Is(err, errNoAgent) {
		t.Fatalf("stop on a page left for the person = %v", err)
	}
	view, err := s.View("w1")
	if err != nil {
		t.Fatalf("no view of the page left for the person: %v", err)
	}
	view.Close()
	s.SweepIdle(time.Now().Add(30 * time.Minute))
	if len(s.List()) != 1 {
		t.Fatal("closed 30 minutes after the hand-off: the idle time did not start again")
	}
	if got := c.list(); len(got) != 0 {
		t.Fatalf("closed: %v", got)
	}
	// An hour after the hand-off it closes, and the person is told the page's name, not an ended agent's.
	var named string
	s.SetIdleClose(time.Hour, func(worker, name, why string) { named = name; c.closed(worker, name, why) })
	s.SweepIdle(time.Now().Add(61 * time.Minute))
	if l := s.List(); len(l) != 0 || named != "Google sign-in · accounts.google.com" {
		t.Fatalf("an hour after the hand-off: list %+v, named %q", l, named)
	}
}

// A window left for the person whose Worker ended closes when the person
// closes it in Screen: not when a view of it closes (the app went to the
// background for a 2FA code), and not when they use it.
func TestCloseEndsTheWindowLeftForThePerson(t *testing.T) {
	s := newService(t)
	open := map[string]bool{"w1": true}
	var mu sync.Mutex
	s.SetAlive(func(w string) bool { mu.Lock(); defer mu.Unlock(); return open[w] })
	c := &closes{}
	s.SetIdleClose(time.Hour, c.closed)
	windowFor(t, s, "w1")
	if err := s.Leave("w1", "Stripe payment"); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseHandoff("w1"); !errors.Is(err, errNotLeft) {
		t.Fatalf("close of a running agent's display = %v", err)
	}
	mu.Lock()
	open["w1"] = false
	mu.Unlock()
	view, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	viewerInput(t, view, pointer(1, 40, 40), pointer(0, 40, 40), key(true, 'a'))
	view.Close()
	if l := s.List(); len(l) != 1 || !l[0].Handoff {
		t.Fatalf("after the person used it and the view closed = %+v", l)
	}
	if err := s.CloseHandoff("w1"); err != nil {
		t.Fatal(err)
	}
	if l := s.List(); len(l) != 0 {
		t.Fatalf("closed, still listed: %+v", l)
	}
	if got := c.list(); len(got) != 1 || got[0] != "w1: "+WhyDone {
		t.Fatalf("closed = %v", got)
	}
}

// A view open when its Worker ends keeps nothing: only a page the agent left
// for the person outlives it.
func TestAViewDoesNotKeepTheWindow(t *testing.T) {
	s := newService(t)
	open := map[string]bool{"w1": true}
	var mu sync.Mutex
	s.SetAlive(func(w string) bool { mu.Lock(); defer mu.Unlock(); return open[w] })
	k := &keeps{}
	s.SetKeep(k.keep)
	windowFor(t, s, "w1")
	view, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	if s.Kept("w1") || len(k.list()) != 0 {
		t.Fatalf("a view kept the window: %v", k.list())
	}
	mu.Lock()
	open["w1"] = false
	mu.Unlock()
	if l := s.List(); len(l) != 0 {
		t.Fatalf("after the Worker ended = %+v", l)
	}
}

// The person's use of a page a live Worker left for them wakes the Worker once
// it settles, with no button: clicks or keys, then a quiet wait. Scrolling
// alone, a view that only closes, an agent acting, or a page no longer left
// wakes nobody. Woken, the page is the agent's again until it leaves it anew.
func TestUseOfALeftPageWakesItsWorkerOnceItSettles(t *testing.T) {
	quiet := settleQuiet
	settleQuiet = 150 * time.Millisecond
	t.Cleanup(func() { settleQuiet = quiet })
	s := newService(t)
	k := &keeps{}
	s.SetKeep(k.keep)
	woken := make(chan string, 4)
	s.SetPersonDone(func(worker, what string) { woken <- worker + "/" + what })
	none := func(why string) {
		t.Helper()
		select {
		case got := <-woken:
			t.Fatalf("woken %s: %s", why, got)
		case <-time.After(400 * time.Millisecond):
		}
	}
	windowFor(t, s, "w1")
	if err := s.Leave("w1", "captcha"); err != nil {
		t.Fatal(err)
	}
	view, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	viewerInput(t, view, pointer(8, 40, 40), pointer(0, 40, 40))
	none("by a scroll")
	// Clicks and keys, each restarting the wait: one wake, after the last.
	viewerInput(t, view, pointer(1, 40, 40), pointer(0, 40, 40))
	time.Sleep(80 * time.Millisecond)
	viewerInput(t, view, key(true, 'x'), key(false, 'x'))
	select {
	case got := <-woken:
		if got != "w1/captcha" {
			t.Fatalf("woken = %s", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the Worker was not woken")
	}
	none("twice")
	if s.Kept("w1") {
		t.Fatal("still kept once the agent was woken")
	}
	if got := k.list(); len(got) != 2 || got[0] != "+w1" || got[1] != "-w1" {
		t.Fatalf("keeps = %v", got)
	}
	// No longer left: the person's use is told to the agent, and wakes nobody.
	viewerInput(t, view, pointer(1, 40, 40), pointer(0, 40, 40))
	none("without a left page")
	// Left again, and the agent acting on it when the use settles: not woken; the next settle does.
	if err := s.Leave("w1", "captcha"); err != nil {
		t.Fatal(err)
	}
	if err := s.Begin("w1"); err != nil {
		t.Fatal(err)
	}
	viewerInput(t, view, pointer(1, 40, 40), pointer(0, 40, 40))
	none("while its agent acts")
	s.End("w1")
	viewerInput(t, view, key(true, 'y'))
	select {
	case <-woken:
	case <-time.After(2 * time.Second):
		t.Fatal("the Worker was not woken after it stopped acting")
	}
}

// A page left for the person is still theirs after Mewla restarts.
func TestRestartKeepsThePageLeftForThePerson(t *testing.T) {
	if err := Capability(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	first := NewService(dir)
	first.SetAlive(func(string) bool { return false })
	if _, err := first.Monitor(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	first.Windows("w1", 1)
	first.mu.Lock()
	first.displays["w1"].left, first.displays["w1"].leftWhat = true, "Google sign-in"
	first.mu.Unlock()
	if l := first.List(); len(l) != 1 || !l[0].Handoff {
		t.Fatalf("before the restart = %+v", l)
	}
	first.Detach()
	second := NewService(dir)
	t.Cleanup(second.Close)
	second.SetAlive(func(string) bool { return false })
	if n := second.Adopt(); n != 1 {
		t.Fatalf("took back %d monitors", n)
	}
	second.Windows("w1", 1)
	if l := second.List(); len(l) != 1 || !l[0].Handoff || l[0].Name != "Google sign-in" {
		t.Fatalf("after the restart = %+v", l)
	}
}

func TestHandoffName(t *testing.T) {
	for _, c := range []struct{ what, page, want string }{
		{"Google sign-in", "accounts.google.com", "Google sign-in · accounts.google.com"},
		{"Sign in at accounts.google.com", "accounts.google.com", "Sign in at accounts.google.com"},
		{"", "www.stripe.com", "stripe.com"},
		{"Stripe payment", "", "Stripe payment"},
		{"", "", "A page left for you"},
	} {
		if got := handoffName(c.what, c.page); got != c.want {
			t.Errorf("handoffName(%q, %q) = %q, want %q", c.what, c.page, got, c.want)
		}
	}
}

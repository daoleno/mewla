package screen

import (
	"image"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/vdisplay"
)

// personScreenViewer is the test agent display with the person's own screen
// beside it, as a MacBook's built-in display.
type personScreenViewer struct {
	*fakeWindowViewer
	screen image.Rectangle
}

func (p personScreenViewer) PersonScreen() (image.Rectangle, bool) {
	return p.screen, !p.screen.Empty()
}

// handoffRig is a Mac's agent windows with one Worker's window, its keep,
// front and wake hooks recorded.
type handoffRig struct {
	a       *AgentWindows
	closed  *[]string
	mu      sync.Mutex
	kept    []string
	woken   []string
	fronts  []string
	open    bool
	wokenCh chan struct{}
}

func newHandoffRig(t *testing.T) *handoffRig {
	t.Helper()
	a, viewer, closed := newTestWindows(t)
	a.viewer = personScreenViewer{fakeWindowViewer: viewer, screen: image.Rect(0, 0, 1512, 982)}
	r := &handoffRig{a: a, closed: closed, open: true, wokenCh: make(chan struct{}, 4)}
	a.SetAlive(func(w string) bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return w != "mh-signin" || r.open
	})
	a.SetKeep(func(key string, on bool) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if on {
			r.kept = append(r.kept, key+"+")
		} else {
			r.kept = append(r.kept, key+"-")
		}
	})
	a.SetPersonDone(func(worker, what string) {
		r.mu.Lock()
		r.woken = append(r.woken, worker+"/"+what)
		r.mu.Unlock()
		r.wokenCh <- struct{}{}
	})
	a.SetFront(func(key string, content image.Rectangle) (image.Rectangle, string, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.fronts = append(r.fronts, key+"@"+content.String())
		return content, "groups.google.com", nil
	})
	var reflows []string
	a.SetReflow(func(key string, content image.Rectangle, zoom float64) (image.Rectangle, string, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		reflows = append(reflows, key)
		r.fronts = append(r.fronts, "back:"+key)
		return content, "", nil
	})
	a.Opened("c1-1", "mh-signin", testCell)
	return r
}

func (r *handoffRig) wait(t *testing.T) {
	t.Helper()
	select {
	case <-r.wokenCh:
	case <-time.After(2 * time.Second):
		t.Fatal("the Worker was not woken")
	}
}

// personUses sends a tap and a key through the view, as the person's on the page.
func personUses(t *testing.T, view *vdisplay.Viewer) {
	t.Helper()
	src, in := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- view.Input(src) }()
	for _, m := range [][]byte{{5, 1, 0, 100, 0, 100}, {5, 0, 0, 100, 0, 100}, {4, 1, 0, 0, 0, 0, 0, 'a'}, {4, 0, 0, 0, 0, 0, 0, 'a'}} {
		if _, err := in.Write(m); err != nil {
			t.Fatal(err)
		}
	}
	_ = in.Close()
	<-done
}

// 12-07: on a Mac, browser_leave_for_person was refused ("Mewla cannot keep a
// window for the person on this computer yet"). Left, the window outlives its
// agent's tools and Screen says so. No button hands it back: once the person
// has used the page and left it alone, the live Worker is woken, once; the
// window then goes with its tools again until the agent leaves it anew.
func TestALeftPageOnAMacWakesItsWorkerOnceThePersonsUseSettles(t *testing.T) {
	r := newHandoffRig(t)
	a := r.a
	a.settleQuiet = 100 * time.Millisecond
	if err := a.Leave("mh-nowindow", "x"); err == nil {
		t.Fatal("a Worker with no window left a page")
	}
	if a.Kept("mh-signin") {
		t.Fatal("kept before it was left")
	}
	if err := a.Leave("mh-signin", "Google Groups captcha"); err != nil {
		t.Fatal(err)
	}
	if !a.Kept("mh-signin") || strings.Join(r.kept, ",") != "c1-1+" {
		t.Fatalf("left, not kept: kept=%v", r.kept)
	}
	list := a.List()
	if len(list) != 1 || !list[0].Left || list[0].Handoff || list[0].Name != "SignIn" {
		t.Fatalf("Screen does not say it is left: %+v", list)
	}
	view, err := a.View("mh-signin")
	if err != nil {
		t.Fatal(err)
	}
	// Opening and closing a view, using nothing, wakes nobody.
	view.Close()
	time.Sleep(300 * time.Millisecond)
	if len(r.woken) != 0 {
		t.Fatalf("woken by a view that closed: %v", r.woken)
	}
	view, err = a.View("mh-signin")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	personUses(t, view)
	r.wait(t)
	if strings.Join(r.woken, ",") != "mh-signin/Google Groups captcha" {
		t.Fatalf("woken = %v", r.woken)
	}
	if a.Kept("mh-signin") || a.List()[0].Left || !strings.HasSuffix(strings.Join(r.kept, ","), "c1-1-") {
		t.Fatalf("still left once its agent was woken: kept=%v %+v", r.kept, a.List())
	}
	// The person's use of a page nobody left wakes nobody; the agent hears it with its next call.
	personUses(t, view)
	time.Sleep(300 * time.Millisecond)
	if len(r.woken) != 1 {
		t.Fatalf("woken without a left page: %v", r.woken)
	}
	if err := a.Begin("mh-signin"); err != nil {
		t.Fatal(err)
	}
	if notes := strings.Join(a.End("mh-signin"), " "); !strings.Contains(notes, "2 clicks") {
		t.Fatalf("notes %q", notes)
	}
}

// A left page whose Worker ends is handed to the person, named by its page:
// listed with no agent on it, kept, not closed in Chrome; their use of it wakes
// nobody, and Close ends it.
func TestALeftPageOnAMacOutlivesItsWorker(t *testing.T) {
	r := newHandoffRig(t)
	a := r.a
	a.settleQuiet = 50 * time.Millisecond
	idleTold := []string{}
	a.SetIdleClose(time.Hour, func(worker, name, why string) { idleTold = append(idleTold, worker+"/"+name+"/"+why) })
	if err := a.Leave("mh-signin", "Google Groups captcha"); err != nil {
		t.Fatal(err)
	}
	a.PageHost("c1-1", "groups.google.com")
	r.mu.Lock()
	r.open = false
	r.mu.Unlock()
	list := a.List()
	if len(list) != 1 || !list[0].Handoff || list[0].Name != "Google Groups captcha · groups.google.com" || list[0].Page != "groups.google.com" {
		t.Fatalf("not handed to the person: %+v", list)
	}
	if len(*r.closed) != 0 {
		t.Fatalf("closed in Chrome with its Worker: %v", *r.closed)
	}
	if !a.HandOff("mh-signin") {
		t.Fatal("HandOff is not true again")
	}
	view, err := a.View("mh-signin")
	if err != nil {
		t.Fatal(err)
	}
	personUses(t, view)
	view.Close()
	time.Sleep(200 * time.Millisecond)
	if len(a.List()) != 1 || len(r.woken) != 0 {
		t.Fatalf("used: %+v woken=%v", a.List(), r.woken)
	}
	if err := a.CloseHandoff("mh-signin"); err != nil {
		t.Fatal(err)
	}
	if len(a.List()) != 0 || len(*r.closed) != 1 {
		t.Fatalf("the closed page stayed: %+v closed=%v", a.List(), *r.closed)
	}
	if len(idleTold) != 1 || !strings.HasSuffix(idleTold[0], vdisplay.WhyDone) {
		t.Fatalf("closing was not said as done: %v", idleTold)
	}
	if err := a.CloseHandoff("mh-signin"); err == nil {
		t.Fatal("closed a page that is not there")
	}
}

// A Worker that ends with nothing left for the person takes its window with
// it, as before.
func TestAnUnleftWindowOnAMacGoesWithItsWorker(t *testing.T) {
	r := newHandoffRig(t)
	r.mu.Lock()
	r.open = false
	r.mu.Unlock()
	if list := r.a.List(); len(list) != 0 || len(*r.closed) != 1 {
		t.Fatalf("an unleft window outlived its Worker: %+v closed=%v", list, *r.closed)
	}
}

// 12-07: the agent's window sat on the agent display beside the MacBook's own
// screen, where the owner at the MacBook could not see it. Front brings it onto
// the person's screen, in front, the agent not held off; the view hears it and
// leaves it there; Back puts it back and wakes the Worker to look at it.
func TestThePersonBringsALeftPageOntoTheMacsOwnScreen(t *testing.T) {
	r := newHandoffRig(t)
	a := r.a
	if err := a.Leave("mh-signin", "captcha"); err != nil {
		t.Fatal(err)
	}
	view, err := a.View("mh-signin")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	var heard []vdisplay.Reflow
	var hmu sync.Mutex
	view.Notify(func(st vdisplay.Reflow) {
		hmu.Lock()
		heard = append(heard, st)
		hmu.Unlock()
	})
	if err := a.Back("mh-signin"); err == nil {
		t.Fatal("Back before Front")
	}
	if err := a.Front("mh-signin"); err != nil {
		t.Fatal(err)
	}
	// Centred on the person's 1512x982 screen: the window below its menu bar, the page below the window's own bars
	// (its top left is the window's, its size the page's, as the browser takes it).
	if len(r.fronts) != 1 || r.fronts[0] != "c1-1@(116,30)-(1396,782)" {
		t.Fatalf("fronts = %v", r.fronts)
	}
	if list := a.List(); len(list) != 1 || !list[0].Front {
		t.Fatalf("Screen does not say the window is on the Mac's screen: %+v", list)
	}
	if err := a.Begin("mh-signin"); err != nil {
		t.Fatalf("the agent was held off: %v", err)
	}
	a.End("mh-signin")
	hmu.Lock()
	if len(heard) == 0 || !heard[len(heard)-1].Front {
		t.Fatalf("the view did not hear it: %+v", heard)
	}
	hmu.Unlock()
	// A view's layout leaves the window where the person put it.
	if st := view.Fit(390, 700, 3); !st.Front {
		t.Fatalf("a view laid the fronted window out: %+v", st)
	}
	if len(r.fronts) != 1 || len(r.woken) != 0 {
		t.Fatalf("a view moved or woke: fronts=%v woken=%v", r.fronts, r.woken)
	}
	if err := a.Back("mh-signin"); err != nil {
		t.Fatal(err)
	}
	r.wait(t)
	if len(r.fronts) != 2 || r.fronts[1] != "back:c1-1" {
		t.Fatalf("not put back: %v", r.fronts)
	}
	if strings.Join(r.woken, ",") != "mh-signin/captcha" {
		t.Fatalf("woken = %v", r.woken)
	}
}

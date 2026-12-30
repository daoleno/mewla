package screen

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

var (
	paintBlue = color.RGBA{R: 30, G: 144, B: 255, A: 255}
	paintRed  = color.RGBA{R: 230, G: 40, B: 40, A: 255}
)

// realSettle gives the screen a long bound to settle in (the package's tests shorten it to 40 ms; the product's is 400 ms).
// A test that says "answered once the screen was quiet, not at the bound" needs a bound a loaded runner, which holds a
// test for 400 ms and more, cannot reach by delay alone.
func realSettle(t *testing.T) {
	saved := agentSettle
	agentSettle = 4 * time.Second
	t.Cleanup(func() { agentSettle = saved })
}

// presses counts the button presses the fake received.
func presses(backend *FakeBackend) int {
	pointers, _ := backend.Snapshot()
	n := 0
	for i, p := range pointers {
		if p.Buttons&1 != 0 && (i == 0 || pointers[i-1].Buttons&1 == 0) {
			n++
		}
	}
	return n
}

// A target 40 screenshot pixels wide around p (screenshot pixels; the fake is twice that in framebuffer pixels).
// shown waits until the agent's newest frame has c at p (framebuffer pixels): a paint reaches the agent's session
// through its frame stream, which a loaded runner delivers later than a fixed sleep allows (a click the test meant
// to be stale was then checked against the frame before the paint, and went).
func shown(t *testing.T, s *Service, worker string, p image.Point, c color.RGBA) {
	t.Helper()
	waitFor(t, func() bool {
		s.agentMu.Lock()
		a := s.agents[worker]
		s.agentMu.Unlock()
		if a == nil {
			return false
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.latest == nil || !p.In(a.latest.Rect) {
			return false
		}
		got := a.latest.RGBAAt(p.X, p.Y)
		return got.R == c.R && got.G == c.G && got.B == c.B
	})
}

func targetAt(p image.Point) image.Rectangle {
	return image.Rect(p.X*2-40, p.Y*2-40, p.X*2+40, p.Y*2+40)
}

func TestAClickAnswersWithTheScreenOnceItsChangeDrew(t *testing.T) {
	realSettle(t)
	s, backend, _ := newAgentService(t)
	act(t, s, "%1", AgentAction{Action: "screenshot"})
	started := time.Now()
	result := act(t, s, "%1", AgentAction{Action: "left_click", Coordinate: []int{300, 200}})
	took := time.Since(started)
	if len(result.Image) == 0 || result.Width != 1280 || !strings.HasPrefix(result.Text, "Done. Screenshot 1280x800, frame ") {
		t.Fatalf("click answered %q with %d bytes of picture", result.Text, len(result.Image))
	}
	// The fake draws the click at once: the answer comes once the screen was quiet, not after the bound.
	if took >= agentSettle/2 {
		t.Fatalf("the click took %v to answer", took)
	}
	if presses(backend) != 1 {
		t.Fatalf("%d presses", presses(backend))
	}
}

func TestAnActionThatChangesNothingWaitsNoLongerThanBefore(t *testing.T) {
	s, _, _ := newAgentService(t)
	act(t, s, "%1", AgentAction{Action: "screenshot"})
	// A key the fake doesn't draw (a release only reaches it): the picture comes at the old bound (40 ms here), not after
	// a wait that never ends. A shared runner runs the packages side by side and holds this test's timers for a long
	// while (340 and 350 ms, three times in a row), so a bound near the wait only tells the runner's load; this one is the
	// wait that never ends.
	started := time.Now()
	act(t, s, "%1", AgentAction{Action: "mouse_move", Coordinate: []int{10, 10}})
	act(t, s, "%1", AgentAction{Action: "screenshot"})
	if took := time.Since(started); took > agentSettle+2*time.Second {
		t.Fatalf("took %v", took)
	}
}

func TestAClickOnAPlaceThatChangedIsNotSent(t *testing.T) {
	s, backend, _ := newAgentService(t)
	target := image.Pt(600, 300)
	backend.Paint(targetAt(target), paintBlue)
	shot := act(t, s, "%1", AgentAction{Action: "screenshot"})
	if shot.frame == nil {
		t.Fatal("a screenshot has no frame")
	}
	// The target moves away after the agent looked.
	backend.Paint(targetAt(target), color.RGBA{R: 0, G: 96, B: 0, A: 255})
	waitFor(t, func() bool {
		agent := s.agents["%1"]
		agent.mu.Lock()
		defer agent.mu.Unlock()
		return agent.latest.RGBAAt(target.X*2, target.Y*2).B != paintBlue.B
	})
	result := act(t, s, "%1", AgentAction{Action: "left_click", Coordinate: []int{target.X, target.Y}})
	if presses(backend) != 0 {
		t.Fatalf("a stale click was sent: %d presses", presses(backend))
	}
	if !strings.HasPrefix(result.Text, "Not done, nothing was sent: what is at [600, 300] changed since frame ") || len(result.Image) == 0 || !result.dropped {
		t.Fatalf("answer %q, %d bytes", result.Text, len(result.Image))
	}
	// Decided again on the picture it got: it goes.
	act(t, s, "%1", AgentAction{Action: "left_click", Coordinate: []int{target.X, target.Y}})
	if presses(backend) != 1 {
		t.Fatalf("%d presses after deciding again", presses(backend))
	}
}

func TestAPlaceThatKeepsChangingDoesNotStopTheAgent(t *testing.T) {
	s, backend, _ := newAgentService(t)
	spinner := image.Pt(400, 400)
	act(t, s, "%1", AgentAction{Action: "screenshot"})
	turn := func(c color.RGBA) {
		backend.Paint(targetAt(spinner), c)
		waitFor(t, func() bool {
			agent := s.agents["%1"]
			agent.mu.Lock()
			defer agent.mu.Unlock()
			return agent.latest.RGBAAt(spinner.X*2, spinner.Y*2) == c
		})
	}
	turn(paintBlue)
	first := act(t, s, "%1", AgentAction{Action: "left_click", Coordinate: []int{spinner.X, spinner.Y}})
	if !first.dropped {
		t.Fatalf("first click: %q", first.Text)
	}
	turn(paintRed)
	second := act(t, s, "%1", AgentAction{Action: "left_click", Coordinate: []int{spinner.X, spinner.Y}})
	if second.dropped || presses(backend) != 1 {
		t.Fatalf("the click aimed again at a spinner did not go: %q, %d presses", second.Text, presses(backend))
	}
}

func TestACaretInTheBoxIsNoChange(t *testing.T) {
	s, backend, _ := newAgentService(t)
	field := image.Pt(500, 500)
	act(t, s, "%1", AgentAction{Action: "screenshot"})
	// A caret two pixels wide blinks on next to where the agent clicks.
	backend.Paint(image.Rect(field.X*2+4, field.Y*2-18, field.X*2+8, field.Y*2+18), color.RGBA{A: 255})
	time.Sleep(50 * time.Millisecond)
	result := act(t, s, "%1", AgentAction{Action: "left_click", Coordinate: []int{field.X, field.Y}})
	if result.dropped || presses(backend) != 1 {
		t.Fatalf("a caret stopped the click: %q", result.Text)
	}
}

func TestStepsAnswerOnceAndCheckOnlyWhatWasSeen(t *testing.T) {
	realSettle(t)
	s, backend, _ := newAgentService(t)
	menu := image.Pt(100, 100)
	item := image.Pt(100, 140)
	act(t, s, "%1", AgentAction{Action: "screenshot"})
	// Clicking the menu opens it over where its item will be: the item's click was planned for a screen
	// the agent had not seen, and goes.
	backend.AfterPointer = func(int) {
		backend.mu.Lock()
		opened := len(backend.clicks) > 0
		backend.mu.Unlock()
		if opened {
			go backend.Paint(targetAt(item), paintBlue)
		}
	}
	started := time.Now()
	result := act(t, s, "%1", AgentAction{Action: "steps", Steps: []AgentAction{
		{Action: "left_click", Coordinate: []int{menu.X, menu.Y}},
		{Action: "wait", Duration: 0.05},
		{Action: "left_click", Coordinate: []int{item.X, item.Y}},
	}})
	backend.AfterPointer = nil
	if result.dropped || presses(backend) != 2 || len(result.Image) == 0 || result.frame == nil {
		t.Fatalf("batch: %q, %d presses", result.Text, presses(backend))
	}
	// Only the last step settles for a picture (the wait takes its own).
	if took := time.Since(started); took > 2*agentSettle {
		t.Fatalf("the batch took %v", took)
	}

	// A batch whose first click aims at a place that changed since the agent looked sends nothing.
	backend.Paint(targetAt(menu), paintRed)
	shown(t, s, "%1", image.Pt(menu.X*2, menu.Y*2), paintRed)
	before := presses(backend)
	result = act(t, s, "%1", AgentAction{Action: "steps", Steps: []AgentAction{
		{Action: "left_click", Coordinate: []int{menu.X, menu.Y}},
		{Action: "type", Text: "hello"},
	}})
	if !result.dropped || presses(backend) != before || !strings.Contains(result.Text, "the steps after it did not run") || len(result.Image) == 0 {
		t.Fatalf("stale batch: %q, %d presses", result.Text, presses(backend)-before)
	}
	if _, keys := backend.Snapshot(); len(keys) != 0 {
		t.Fatalf("the step after a stale one typed %d keys", len(keys))
	}
}

func TestAClickNamingAFrameNoLongerKeptIsNotSent(t *testing.T) {
	s, backend, _ := newAgentService(t)
	first := act(t, s, "%1", AgentAction{Action: "screenshot"})
	for range shownFrames {
		act(t, s, "%1", AgentAction{Action: "screenshot"})
	}
	result := act(t, s, "%1", AgentAction{Action: "left_click", Coordinate: []int{50, 50}, Frame: first.frame.id})
	if !result.dropped || presses(backend) != 0 {
		t.Fatalf("a click on an old frame: %q", result.Text)
	}
}

func TestAReadOfElementsLeavesNoPictureToCheck(t *testing.T) {
	s, backend, _ := newAgentService(t)
	backend.Tree = &ElementTree{}
	act(t, s, "%1", AgentAction{Action: "screenshot"})
	backend.Paint(targetAt(image.Pt(700, 300)), paintRed)
	shown(t, s, "%1", image.Pt(1400, 600), paintRed)
	// The agent's last answer is a read of elements, whose points it clicks: nothing to compare with.
	act(t, s, "%1", AgentAction{Action: "elements"})
	result := act(t, s, "%1", AgentAction{Action: "left_click", Coordinate: []int{700, 300}})
	if result.dropped || presses(backend) != 1 {
		t.Fatalf("after a read: %q", result.Text)
	}
}

// On the test's own clock (synctest: time passes only once everything waits), so the Stop comes while the answer
// waits however slow the machine is. 12-30: a slow runner answered first, and the Stop was the next action's to tell.
func TestAStopWhileAClickSettlesIsTold(t *testing.T) { synctest.Test(t, stopWhileAClickSettles) }

func stopWhileAClickSettles(t *testing.T) {
	realSettle(t)
	s, backend, _ := newAgentService(t)
	act(t, s, "%1", AgentAction{Action: "screenshot"})
	// The page keeps changing after the click, so the answer waits; the person presses Stop meanwhile, once the
	// click has been pressed and let go (a Stop timed from the test's start came before the click on a loaded
	// runner, and then the click rightly did not run).
	stopDone := make(chan struct{})
	var stopOnce, paintOnce sync.Once
	var painting sync.WaitGroup
	backend.AfterPointer = func(n int) {
		paintOnce.Do(func() {
			painting.Go(func() {
				for i := 0; ; i++ {
					backend.Paint(image.Rect(0, 0, 50, 50), color.RGBA{R: uint8(i * 10), A: 255})
					select {
					case <-stopDone:
						return
					case <-time.After(10 * time.Millisecond):
					}
				}
			})
		})
		pointers, _ := backend.Snapshot()
		pressed := false
		for _, p := range pointers {
			pressed = pressed || p.Buttons&1 != 0
		}
		if pressed && pointers[len(pointers)-1].Buttons&1 == 0 {
			stopOnce.Do(func() {
				go func() {
					time.Sleep(30 * time.Millisecond)
					s.StopAgentsByPerson()
					close(stopDone)
				}()
			})
		}
	}
	_, err := s.Act(context.Background(), "%1", AgentAction{Action: "left_click", Coordinate: []int{640, 400}})
	<-stopDone
	painting.Wait()
	backend.AfterPointer = nil
	if !errors.Is(err, ErrStoppedByPerson) || !strings.Contains(err.Error(), "It was done, but the screen was stopped") {
		t.Fatalf("the click's answer did not say it was done and then stopped: %v", err)
	}
	// Told once: the next action runs. (A Stop after the answer is the next action's to tell:
	// TestAStopWithNothingUnderWayIsToldOnceOnTheNextCall.)
	act(t, s, "%1", AgentAction{Action: "screenshot"})
}

// The pointer is drawn where the click took it at once, the page under it later (the agent screen's
// server draws the pointer into the picture): the answer waits for the page. The page draws once the
// agent has seen the click's pointer-only frame, not after a guessed sleep (a loaded runner slept the
// 80 ms past the 100 ms a pointer-only change waits). pointerQuiet is long here, as realSettle makes
// agentSettle, so the test holds the order, never the runner's speed.
func TestAClickAnswersWithThePageNotJustThePointer(t *testing.T) {
	realSettle(t)
	saved := pointerQuiet
	pointerQuiet = 3 * time.Second
	t.Cleanup(func() { pointerQuiet = saved })
	s, backend, _ := newAgentService(t)
	act(t, s, "%1", AgentAction{Action: "screenshot"})
	far := image.Pt(900, 600)
	var clicked atomic.Uint64
	var painted sync.Once
	backend.AfterPointer = func(n int) {
		pointers, _ := backend.Snapshot()
		if pointers[len(pointers)-1].Buttons&1 != 0 {
			clicked.Store(backend.Version())
		}
	}
	backend.SetAfterFrame(func(seq uint64) {
		if v := clicked.Load(); v != 0 && seq > v {
			painted.Do(func() { go backend.Paint(targetAt(far), paintBlue) })
		}
	})
	result := act(t, s, "%1", AgentAction{Action: "left_click", Coordinate: []int{200, 200}})
	backend.AfterPointer = nil
	backend.SetAfterFrame(nil)
	img, err := jpeg.Decode(bytes.NewReader(result.Image))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, b, _ := img.At(far.X, far.Y).RGBA(); b>>8 < 200 || r>>8 > 90 || g>>8 < 100 {
		t.Fatalf("the answer shows the page before it drew: %d,%d,%d", r>>8, g>>8, b>>8)
	}
}

// A click let through after a drop uses that up: the next change at the place is checked again.
func TestARetryAtAPlaceIsLetThroughOnce(t *testing.T) {
	s, backend, _ := newAgentService(t)
	p := image.Pt(400, 400)
	act(t, s, "%1", AgentAction{Action: "screenshot"})
	repaint := func(c color.RGBA) {
		backend.Paint(targetAt(p), c)
		waitFor(t, func() bool {
			agent := s.agents["%1"]
			agent.mu.Lock()
			defer agent.mu.Unlock()
			return agent.latest.RGBAAt(p.X*2+20, p.Y*2+20) == c
		})
	}
	repaint(paintBlue)
	if r := act(t, s, "%1", AgentAction{Action: "left_click", Coordinate: []int{p.X, p.Y}}); !r.dropped {
		t.Fatalf("first: %q", r.Text)
	}
	repaint(paintRed)
	if r := act(t, s, "%1", AgentAction{Action: "left_click", Coordinate: []int{p.X, p.Y}}); r.dropped {
		t.Fatalf("the retry: %q", r.Text)
	}
	repaint(color.RGBA{R: 250, G: 250, B: 250, A: 255})
	if r := act(t, s, "%1", AgentAction{Action: "left_click", Coordinate: []int{p.X, p.Y}}); !r.dropped {
		t.Fatalf("a later change at the place went unchecked: %q", r.Text)
	}
}

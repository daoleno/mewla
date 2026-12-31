//go:build linux

package vdisplay

import (
	"errors"
	"fmt"
	"image"
	"log/slog"
	"math"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

// The most a reflowed window may take: its monitor's width, and a screen this
// tall (Xvnc keeps one framebuffer for the whole screen, so the height is the
// memory every monitor's column pays while one is reflowed).
const (
	maxReflowHeight = 2400
	// reflowChrome is room left above the page for the window's own tabs and toolbar.
	reflowChrome = 160
	// minReflowWidth is the narrowest window Chrome makes.
	minReflowWidth = 500
	// maxReflowPixels is the most pixels a reflowed page is drawn in: a monitor's. The agent's Chrome
	// paints in software and every picture is copied, compared and encoded whole, so a phone's page at its
	// own 3.5x (1270x2128, 2.6 monitors) streamed at 21 fps where 1x-2x pages stream at 45 (11-30).
	maxReflowPixels = MonitorWidth * MonitorHeight
)

// The largest page an agent may pin its window's page to: its monitor's width,
// and as tall as a reflowed window may be.
const (
	maxPinWidth  = MonitorWidth
	maxPinHeight = maxReflowHeight - reflowChrome
)

// pinRefusal says why an agent cannot pin its page to width x height pixels,
// or nil when it can.
func pinRefusal(width, height int) error {
	if width <= maxPinWidth && height <= maxPinHeight {
		return nil
	}
	return fmt.Errorf("a page of %dx%d does not fit this browser window: the person watches it in Mewla's Screen and sees the whole page, which here is at most %dx%d pixels. Use a size within that (1280x720 or 1280x800 for a desktop, 390x844 for a phone), or test a wider page in a headless browser of your own (a Playwright script with its own viewport)", width, height, maxPinWidth, maxPinHeight)
}

// reflowSize is the window's page size in pixels and its zoom for a person's
// view of width x height points: the agent's monitor takes the view's shape
// (ViewShape, as a Mac's agent display does), the page fills it and is as wide
// as the view in its own pixels (PageZoom), so a phone's view reads as a page
// in the phone's own browser. dpr does not change it. ok is false for a view
// too small to lay a page out for.
func reflowSize(width, height int, dpr float64) (w, h int, zoom float64, ok bool) {
	if dpr <= 0 || math.IsNaN(dpr) || math.IsInf(dpr, 0) {
		return 0, 0, 0, false
	}
	w, h, ok = ViewShape(width, height, minReflowWidth, MonitorWidth, maxReflowHeight-reflowChrome, maxReflowPixels)
	if !ok {
		return 0, 0, 0, false
	}
	return w, h, PageZoom(w, width), true
}

// layoutHeight is the screen's height for its displays: the monitors', or more
// while a reflowed window reaches below them.
func layoutHeight(bottoms []int) int {
	h := MonitorHeight
	for _, b := range bottoms {
		h = max(h, b)
	}
	return min(h, maxReflowHeight)
}

// viewRect is the part of the screen a person's view of a display shows: the
// reflowed window's page while there is one, else the monitor.
func viewRect(monitor, reflowed image.Rectangle) image.Rectangle {
	if !reflowed.Empty() {
		return reflowed
	}
	return monitor
}

// shownLocked is what a view of the display shows: the page alone, laid out for
// a view or where it is in its window, without the browser's tabs and address;
// the whole monitor while a program of the agent's own is on it too, or while
// nobody can say where the page is.
func (w *workerDisplay) shownLocked() image.Rectangle {
	if w.reflowed.Empty() && w.windows > 0 && w.liveApps() == 0 && !w.plain.Empty() {
		return w.plain
	}
	return viewRect(w.rect, w.reflowed)
}

// findPage asks the browser where the page is in a window laid out for nobody.
func (s *Service) findPage(w *workerDisplay) {
	s.mu.Lock()
	finder, ok := s.reflower.(PageFinder)
	s.mu.Unlock()
	w.mu.Lock()
	ok = ok && w.windows > 0 && w.reflowed.Empty() && w.reflowBottom == 0 && time.Since(w.plainAt) > plainFor
	if ok {
		w.plainAt = time.Now()
	}
	w.mu.Unlock()
	if !ok {
		return
	}
	page, err := finder.Page(w.worker)
	if err != nil {
		logger.Debug("the browser doesn't say where the page is", slog.String("worker", w.worker), applog.Err(err))
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.reflowed.Empty() || w.reflowBottom > 0 {
		return // laid out meanwhile: this was that window, on its way
	}
	// Even sides, as the video needs.
	page = page.Intersect(w.rect)
	page.Max = page.Min.Add(image.Pt(page.Dx()&^1, page.Dy()&^1))
	if err != nil || page.Dx() < w.rect.Dx()/2 || page.Dy() < w.rect.Dy()/2 {
		page = image.Rectangle{}
	}
	w.plain = page
}

// plainFor is how long the page's place in its window is taken as known.
const plainFor = 2 * time.Second

// reflow lays the display out for a person's view of width x height points
// (reflowSize) and says what the views show now.
func (s *Service) reflow(w *workerDisplay, width, height int, dpr float64) Reflow {
	if state, pinned := s.layoutPin(w); pinned {
		return state
	}
	s.mu.Lock()
	r := s.reflower
	s.mu.Unlock()
	w.mu.Lock()
	browser := w.windows > 0
	w.mu.Unlock()
	pw, ph, zoom, ok := reflowSize(width, height, dpr)
	if r == nil || !browser || !ok {
		return Reflow{}
	}
	if !s.pinAside(w, true) {
		state, _ := s.layoutPin(w)
		return state
	}
	s.starting.Lock()
	w.mu.Lock()
	w.reflowBottom = ph + reflowChrome
	w.mu.Unlock()
	err := s.relayout(w.screen)
	s.starting.Unlock()
	if err != nil {
		logger.Warn("couldn't make room to lay out a window", slog.String("worker", w.worker), applog.Err(err))
		s.endReflow(w)
		return Reflow{}
	}
	content, host, err := r.Reflow(w.worker, image.Pt(w.rect.Min.X, 0), pw, ph, zoom)
	if errors.Is(err, ErrNoPageZoom) {
		zoom = 1
		content, host, err = r.Reflow(w.worker, image.Pt(w.rect.Min.X, 0), pw, ph, zoom)
	}
	if err != nil || content.Empty() {
		if err != nil {
			logger.Warn("couldn't lay out a window for the phone", slog.String("worker", w.worker), applog.Err(err))
		}
		s.endReflow(w)
		return Reflow{}
	}
	logger.Debug("laid a window out for the phone", slog.String("worker", w.worker), slog.Int("width", width), slog.Int("height", height), slog.Float64("zoom", zoom), slog.String("page", content.String()))
	w.mu.Lock()
	w.reflowed = content.Intersect(image.Rect(w.rect.Min.X, 0, w.rect.Max.X, maxReflowHeight))
	w.reflowHost = host
	w.relaid = true
	w.mu.Unlock()
	w.hideArrow(true)
	state := Reflow{On: true, Host: host}
	s.tell(w, state)
	return state
}

// endReflow puts a laid-out window back on its monitor, if it was laid out,
// unless its agent pinned its page: then the window keeps that page.
func (s *Service) endReflow(w *workerDisplay) {
	w.mu.Lock()
	pinned, aside := w.pin != (image.Point{}), w.aside
	if pinned {
		w.fitter = 0
	}
	w.mu.Unlock()
	switch {
	case !pinned:
		s.putBack(w, true)
	case aside:
		s.pinAside(w, false)
		s.layoutPin(w)
	}
}

// pinHolds says whether the size an agent pinned its page to is what the
// views show. It is for the agent's own work: once its turn ended, and for the
// last picture of a page that goes, the page is the person's to read, in their
// view's shape.
func (s *Service) pinHolds(w *workerDisplay) bool {
	s.mu.Lock()
	_, can := s.reflower.(PinSetter)
	resting := s.resting
	s.mu.Unlock()
	w.mu.Lock()
	parting := w.parting
	can = can && !w.asideRefused
	w.mu.Unlock()
	return !can || !(parting || (resting != nil && resting(w.worker)))
}

// pinAside has the browser set the page size the agent pinned aside, or put it
// back; false when it cannot (an older extension), and the pinned size stands.
func (s *Service) pinAside(w *workerDisplay, aside bool) bool {
	w.mu.Lock()
	change := w.pin != (image.Point{}) && w.aside != aside
	if change {
		w.aside = aside
		w.pinned = image.Point{}
	}
	w.mu.Unlock()
	s.mu.Lock()
	setter, ok := s.reflower.(PinSetter)
	s.mu.Unlock()
	if !change || !ok {
		return true
	}
	err := setter.PinAside(w.worker, aside)
	if err == nil {
		return true
	}
	logger.Warn("couldn't set an agent's page size aside", slog.String("worker", w.worker), slog.Bool("aside", aside), applog.Err(err))
	if aside {
		w.mu.Lock()
		w.aside, w.asideRefused = false, true
		w.mu.Unlock()
	}
	return !aside
}

// Rested lays a Worker's window out again for the view that is open on it, once
// the Worker's turn ended: a size it pinned for its work gives way to the view.
func (s *Service) Rested(worker string) {
	s.repin(worker, false)
}

// repin has the window follow who the pinned size is for now: works, the agent's
// again as it goes on, or the open view's once it is done.
func (s *Service) repin(worker string, works bool) {
	s.mu.Lock()
	w := s.displays[worker]
	s.mu.Unlock()
	if w == nil {
		return
	}
	due := func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.pin != (image.Point{}) && w.aside == works && w.fitter != 0 && !w.parting
	}
	if !due() || s.pinHolds(w) != works {
		return
	}
	w.fitMu.Lock()
	defer w.fitMu.Unlock()
	if !due() {
		return
	}
	if works {
		s.pinAside(w, false)
		s.layoutPin(w)
		return
	}
	w.mu.Lock()
	next, id := w.newestFitLocked()
	w.mu.Unlock()
	if id != 0 {
		s.reflow(w, next.width, next.height, next.dpr)
	}
}

// putBack puts a laid-out window back on its monitor, if it was laid out; tell:
// the agent hears it with its next result (the person's view had laid it out).
func (s *Service) putBack(w *workerDisplay, tell bool) {
	w.mu.Lock()
	was := !w.reflowed.Empty() || w.reflowBottom > 0
	w.reflowed = image.Rectangle{}
	w.reflowHost = ""
	w.reflowBottom = 0
	w.fitter = 0
	w.pinned = image.Point{}
	w.plain, w.plainAt = image.Rectangle{}, time.Time{}
	if was && tell {
		w.relaid = true
	}
	w.mu.Unlock()
	w.hideArrow(false)
	if !was {
		return
	}
	s.mu.Lock()
	r := s.reflower
	s.mu.Unlock()
	if r != nil {
		if err := r.Restore(w.worker); err != nil {
			logger.Warn("couldn't put a window back", slog.String("worker", w.worker), applog.Err(err))
		}
	}
	s.starting.Lock()
	if err := s.relayout(w.screen); err != nil {
		logger.Warn("couldn't lay the agent screen out again", applog.Err(err))
	}
	s.starting.Unlock()
	s.tell(w, Reflow{})
}

// Pin keeps the page of a Worker's browser window at width x height pixels:
// its agent pinned the page's size (a Playwright viewport, which Chrome draws at
// the window's top left whatever the window's size). The window takes that
// size, so the page is neither cut off nor beside an empty band, and every
// view of the display shows that page, whole: a view's own shape scales it, it
// does not lay the window out (the agent tests the size it asked for, and the
// person sees exactly that page). A page larger than the window can be is
// refused with what to do instead, and the window stays as it was. 0 x 0 lets
// go: the window is laid out for the person's newest view again, or put back.
// A Worker without a display (or a computer without an agent screen) has
// nothing to lay out.
func (s *Service) Pin(worker string, width, height int) error {
	s.mu.Lock()
	w := s.displays[worker]
	s.mu.Unlock()
	if w == nil {
		return nil
	}
	size := image.Pt(width, height)
	if width <= 0 || height <= 0 {
		size = image.Point{}
	} else if err := pinRefusal(width, height); err != nil {
		return err
	}
	w.fitMu.Lock()
	defer w.fitMu.Unlock()
	w.mu.Lock()
	was := w.pin
	w.pin = size
	w.aside = false
	w.mu.Unlock()
	if size != (image.Point{}) {
		s.layoutPin(w)
		return nil
	}
	if was == (image.Point{}) {
		return nil
	}
	w.mu.Lock()
	next, nextID := w.newestFitLocked()
	if nextID != 0 {
		w.fitter = nextID
	}
	w.mu.Unlock()
	if nextID != 0 {
		s.reflow(w, next.width, next.height, next.dpr)
	} else {
		s.putBack(w, false)
	}
	return nil
}

// layoutPin lays the window out for the page its agent pinned, if it pinned
// one (pinned is false when it did not): the window's page takes that size at
// its monitor's top left (at least Chrome's narrowest window, the page drawn at
// its left), the monitor as tall as the window, and the views show that page.
// The agent is not told: the size is its own.
func (s *Service) layoutPin(w *workerDisplay) (state Reflow, pinned bool) {
	w.mu.Lock()
	pin, laid := w.pin, w.pinned
	now := Reflow{On: !w.reflowed.Empty(), Host: w.reflowHost}
	viewed := w.fitter != 0
	w.mu.Unlock()
	if pin == (image.Point{}) || (viewed && !s.pinHolds(w)) {
		return Reflow{}, false
	}
	if laid == pin && now.On {
		return now, true
	}
	s.mu.Lock()
	r := s.reflower
	s.mu.Unlock()
	if r == nil {
		return now, true
	}
	s.starting.Lock()
	w.mu.Lock()
	w.reflowBottom = pin.Y + reflowChrome
	w.mu.Unlock()
	err := s.relayout(w.screen)
	s.starting.Unlock()
	if err != nil {
		logger.Warn("couldn't make room for an agent's page", slog.String("worker", w.worker), applog.Err(err))
		return now, true
	}
	content, host, err := r.Reflow(w.worker, image.Pt(w.rect.Min.X, 0), max(pin.X, minReflowWidth), pin.Y, 1)
	if err != nil || content.Empty() {
		if err != nil {
			logger.Warn("couldn't lay a window out for its agent's page", slog.String("worker", w.worker), applog.Err(err))
		}
		return now, true
	}
	page := image.Rectangle{Min: content.Min, Max: content.Min.Add(pin)}.Intersect(content).Intersect(image.Rect(w.rect.Min.X, 0, w.rect.Max.X, maxReflowHeight))
	logger.Debug("laid a window out for its agent's page", slog.String("worker", w.worker), slog.String("pin", pin.String()), slog.String("page", page.String()))
	w.mu.Lock()
	w.reflowed = page
	w.reflowHost = host
	w.pinned = pin
	w.relaid = false // the page's size is the agent's own: an earlier layout for a view is not news to it
	w.mu.Unlock()
	w.hideArrow(false)
	state = Reflow{On: true, Host: host}
	s.tell(w, state)
	return state, true
}

// PageHost hears that the page in a Worker's window moved to another host
// (while it is laid out for a phone, or left for the person).
func (s *Service) PageHost(worker, host string) {
	s.mu.Lock()
	w := s.displays[worker]
	s.mu.Unlock()
	if w == nil {
		return
	}
	w.mu.Lock()
	on := !w.reflowed.Empty()
	if on {
		w.reflowHost = host
	}
	changed := host != "" && host != w.page
	if host != "" {
		w.page = host // what names the window once it is the person's alone
	}
	w.mu.Unlock()
	if changed {
		s.persist()
	}
	if on {
		s.tell(w, Reflow{On: true, Host: host})
	}
}

func (s *Service) tell(w *workerDisplay, state Reflow) {
	w.mu.Lock()
	var listeners []func(Reflow)
	for _, f := range w.notify {
		listeners = append(listeners, f)
	}
	w.mu.Unlock()
	for _, f := range listeners {
		f(state)
	}
}

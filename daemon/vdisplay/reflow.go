//go:build linux

package vdisplay

import (
	"errors"
	"fmt"
	"image"
	"log/slog"
	"math"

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
	pinned := w.pin != (image.Point{})
	if pinned {
		w.fitter = 0
	}
	w.mu.Unlock()
	if !pinned {
		s.putBack(w, true)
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
	w.mu.Unlock()
	if pin == (image.Point{}) {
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

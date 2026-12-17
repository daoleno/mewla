package screen

import (
	"context"
	"fmt"
	"image"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"
)

// An agent decides each action on a picture of the screen it was handed: a
// screenshot, or the picture an action answered with. Each picture is a
// numbered frame. Before a click lands, the place it aims at is compared with
// that frame; when what is there changed (or another window came to the
// front, or the screen changed size), the click is not sent: the agent gets
// the screen as it is now and decides again. A stale click is never replayed.

// settleQuiet is how long the screen stays unchanged after an action's
// first change before the picture is taken: the page has drawn. A backend
// that captures at a slower pace waits two of its frame intervals instead.
var settleQuiet = 30 * time.Millisecond

// pointerQuiet is how long the screen must stay unchanged when all that
// changed is around the pointer: the pointer drawn where it moved shows at
// once, while the page under it may take longer to draw (the agent screen's
// server draws the pointer into the picture), and a change only there may
// also be the action's whole effect (a checkbox).
var pointerQuiet = 100 * time.Millisecond

// defaultFrameInterval is the pace of a backend that doesn't say its own: a
// Mac's capture delivers changes at up to 30 frames a second.
const defaultFrameInterval = 33 * time.Millisecond

// frameCadence is a session that says how often it can deliver a change.
type frameCadence interface {
	FrameInterval() time.Duration
}

// frameBox is how far around the point an action aims at, in screenshot
// pixels, is compared with its frame; a box changed when at least
// frameBoxChanged of its pixels did, by more than framePixelDiff in a channel.
// A caret or a cursor in the box stays under it; something moved, covered or
// gone does not.
const (
	frameBox        = 12
	frameBoxChanged = 0.2
	framePixelDiff  = 40
)

// shownFrames is how many of the frames an agent was handed are kept to
// compare with: its clicks are decided on its last one (a live feed keeps
// more, feedFrames). An action naming an older one gets the screen as it is now.
const shownFrames = 1

// frameIdle is how long a Worker's frames are kept after its last answer.
const frameIdle = 10 * time.Minute

// shownFrame is a picture an agent was handed, at its own scale.
type shownFrame struct {
	id     uint64
	img    *image.RGBA     // in screenshot pixels
	scale  float64         // framebuffer pixels per screenshot pixel, then
	bounds image.Rectangle // the framebuffer's, then
	front  int             // the pid of the app in front then; 0 when not known
}

// frameBook keeps, per Worker, the frames it was last handed and which one
// its next action is decided on. It outlives a session: an agent that comes
// back after its session ended idle still aims at what it last saw.
type frameBook struct {
	mu      sync.Mutex
	next    uint64
	workers map[string]*workerFrames
}

type workerFrames struct {
	frames []*shownFrame
	// keep is how many frames are kept: shownFrames, or a live feed's more.
	keep int
	// last is the frame of the agent's last answer, which an action names
	// when it gives none; 0 when that answer held no picture (a read of an
	// app's elements, whose points are checked by their own ids).
	last uint64
	// dropped is the last action not sent because its place changed, and
	// the frame the agent got back: one aimed at the same place on that frame
	// goes, so a place that keeps changing (a spinner) never stops the agent.
	dropped    uint64
	droppedAt  image.Point
	answeredAt time.Time
}

// id numbers a new frame.
func (b *frameBook) id() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.next++
	return b.next
}

// answered records what a Worker's answer handed it: its frame, or none.
func (b *frameBook) answered(worker string, f *shownFrame) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	for w, wf := range b.workers {
		if w != worker && now.Sub(wf.answeredAt) > frameIdle {
			delete(b.workers, w)
		}
	}
	if b.workers == nil {
		b.workers = map[string]*workerFrames{}
	}
	wf := b.workers[worker]
	if wf == nil {
		wf = &workerFrames{}
		b.workers[worker] = wf
	}
	wf.answeredAt = now
	if f == nil {
		wf.last = 0
		return
	}
	wf.last = f.id
	wf.frames = append(wf.frames, f)
	if keep := max(shownFrames, wf.keep); len(wf.frames) > keep {
		wf.frames = wf.frames[len(wf.frames)-keep:]
	}
}

// keepFrames sets how many of a Worker's frames are kept (0: shownFrames).
func (b *frameBook) keepFrames(worker string, n int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.workers == nil {
		b.workers = map[string]*workerFrames{}
	}
	wf := b.workers[worker]
	if wf == nil {
		wf = &workerFrames{answeredAt: time.Now()}
		b.workers[worker] = wf
	}
	wf.keep = n
}

// decidedOn is the frame an action is decided on: the one it names, else the
// Worker's last; ok is false when there is none to check against. A frame
// named but no longer kept is returned as nil with ok.
func (b *frameBook) decidedOn(worker string, named uint64) (f *shownFrame, id uint64, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	wf := b.workers[worker]
	id = named
	if id == 0 {
		if wf == nil || wf.last == 0 {
			return nil, 0, false
		}
		id = wf.last
	}
	if wf != nil {
		for _, kept := range wf.frames {
			if kept.id == id {
				return kept, id, true
			}
		}
	}
	return nil, id, true
}

// noteDropped records an action not sent at p and the frame the agent got.
func (b *frameBook) noteDropped(worker string, p image.Point, got uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if wf := b.workers[worker]; wf != nil {
		wf.dropped, wf.droppedAt = got, p
	}
}

// retried says whether an action decided on frame id aims where the last
// action not sent did, on the frame it got back (a live feed: or a later
// one), and uses that up: the next one at the place is checked again.
func (b *frameBook) retried(worker string, id uint64, p image.Point) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	wf := b.workers[worker]
	if wf == nil || wf.dropped == 0 {
		return false
	}
	if id != wf.dropped && (wf.keep <= shownFrames || id < wf.dropped) {
		return false
	}
	d := p.Sub(wf.droppedAt)
	if d.X < -frameBox || d.X > frameBox || d.Y < -frameBox || d.Y > frameBox {
		return false
	}
	wf.dropped = 0
	return true
}

// quiet is how long the screen must stay unchanged to count as drawn.
func (a *agentSession) quiet() time.Duration {
	interval := defaultFrameInterval
	if c, ok := a.session.(frameCadence); ok {
		interval = c.FrameInterval()
	}
	return max(settleQuiet, 2*interval)
}

// settle waits, after the agent's last input, until the screen has changed
// and then stayed the same for a moment (quiet), never longer than
// agentSettle from the input: an action whose effect shows at once answers at
// once, one that changes nothing (or never stops changing) waits as long as
// before.
func (a *agentSession) settle(ctx context.Context) error {
	a.mu.Lock()
	began, ended, before := a.inputAt, a.lastAct, a.before
	a.mu.Unlock()
	deadline := ended.Add(agentSettle)
	quiet := a.quiet()
	// broad: something changed besides the pointer (always, when there is no picture from before the input).
	broad := before == nil
	var looked uint64
	for {
		a.mu.Lock()
		at, seq, changed, frameErr := a.latestAt, a.seq, a.changed, a.frameErr
		if !broad && at.After(began) && seq != looked {
			looked = seq
			broad = before.differs(a.latest)
		}
		a.mu.Unlock()
		now := time.Now()
		left := deadline.Sub(now)
		if left <= 0 || frameErr != nil {
			return nil
		}
		wait := left
		if at.After(began) {
			need := quiet
			if !broad {
				need = max(quiet, pointerQuiet)
			}
			still := need - now.Sub(at)
			if still <= 0 {
				return nil
			}
			wait = min(wait, still)
		}
		timer := time.NewTimer(wait)
		select {
		case <-changed:
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-a.ctx.Done():
			timer.Stop()
			return nil
		}
		timer.Stop()
	}
}

// sampleStep is the spacing of a beforeInput's samples, in framebuffer
// pixels: finer than anything an action changes.
const sampleStep = 4

// beforeInput is a sparse copy of the screen from before an input, and the
// places around the pointer (before and where the input takes it), where the
// pointer itself is drawn.
type beforeInput struct {
	rect    image.Rectangle
	pix     []byte // RGB of every sampleStep-th pixel of every sampleStep-th row
	pointer []image.Rectangle
}

// noteBeforeInputLocked keeps the screen from before an input that takes the
// pointer to the points given (framebuffer pixels). Callers hold a.mu.
func (a *agentSession) noteBeforeInputLocked(to ...image.Point) {
	if a.latest == nil {
		a.before = nil
		return
	}
	r := a.latest.Rect
	b := &beforeInput{rect: r}
	for y := r.Min.Y; y < r.Max.Y; y += sampleStep {
		for x := r.Min.X; x < r.Max.X; x += sampleStep {
			i := a.latest.PixOffset(x, y)
			b.pix = append(b.pix, a.latest.Pix[i], a.latest.Pix[i+1], a.latest.Pix[i+2])
		}
	}
	reach := int(32*a.scale + 0.5)
	for _, p := range append([]image.Point{a.pointer}, to...) {
		b.pointer = append(b.pointer, image.Rect(p.X-reach, p.Y-reach, p.X+reach, p.Y+reach))
	}
	a.before = b
}

// differs says whether img differs from the screen before the input anywhere
// but around the pointer.
func (b *beforeInput) differs(img *image.RGBA) bool {
	if img == nil || img.Rect != b.rect {
		return true
	}
	k := 0
	for y := b.rect.Min.Y; y < b.rect.Max.Y; y += sampleStep {
		for x := b.rect.Min.X; x < b.rect.Max.X; x += sampleStep {
			i := img.PixOffset(x, y)
			j := k
			k += 3
			if inAny(image.Pt(x, y), b.pointer) {
				continue
			}
			for c := 0; c < 3; c++ {
				d := int(img.Pix[i+c]) - int(b.pix[j+c])
				if d > framePixelDiff || d < -framePixelDiff {
					return true
				}
			}
		}
	}
	return false
}

func inAny(p image.Point, boxes []image.Rectangle) bool {
	for _, r := range boxes {
		if p.In(r) {
			return true
		}
	}
	return false
}

// actedLocked records an input that began at began (zero: just now) and
// ended now; a screenshot settles after it. Callers hold a.mu.
func (a *agentSession) actedLocked(began time.Time) {
	now := time.Now()
	if began.IsZero() {
		// An input made elsewhere (an app's own click or menu): any change counts.
		began = now
		a.before = nil
	}
	a.lastAct, a.inputAt = now, began
}

// frontPID is the app in front, when the backend says so cheaply; 0 otherwise.
func (a *agentSession) frontPID(ctx context.Context) int {
	reader, ok := a.apps.(frontReader)
	if !ok {
		return 0
	}
	pid, err := reader.FrontPID(ctx)
	if err != nil {
		return 0
	}
	return pid
}

// aimsAt are the points an action would press at, in screenshot pixels: a
// click's, a press's, a scroll's, a drag's start. A move or a release presses
// nothing that was decided on, and an action with an app goes its own way.
func aimsAt(action AgentAction) []image.Point {
	if action.App != "" {
		return nil
	}
	switch action.Action {
	case "left_click", "right_click", "middle_click", "double_click", "triple_click", "left_mouse_down", "scroll":
		if len(action.Coordinate) == 2 {
			return []image.Point{image.Pt(action.Coordinate[0], action.Coordinate[1])}
		}
	case "left_click_drag":
		if len(action.StartCoordinate) == 2 {
			return []image.Point{image.Pt(action.StartCoordinate[0], action.StartCoordinate[1])}
		}
	}
	return nil
}

// stale says why an action decided on its frame must not be sent, or "".
func (a *agentSession) stale(ctx context.Context, action AgentAction) (why string, at image.Point) {
	points := aimsAt(action)
	if len(points) == 0 || action.noCheck || a.frames == nil {
		return "", image.Point{}
	}
	frame, id, ok := a.frames.decidedOn(a.worker, action.Frame)
	if !ok {
		return "", image.Point{}
	}
	if frame == nil {
		return fmt.Sprintf("frame %d, which it was decided on, is older than the pictures kept to check it against", id), points[0]
	}
	for _, p := range points {
		if a.frames.retried(a.worker, id, p) {
			// The agent saw the place change and aimed there again.
			return "", image.Point{}
		}
	}
	a.mu.Lock()
	cur := a.latest
	if cur == nil || cur.Rect != frame.bounds || a.scale != frame.scale {
		a.mu.Unlock()
		return fmt.Sprintf("the screen changed size since frame %d, which it was decided on", id), points[0]
	}
	for _, p := range points {
		if regionChanged(frame.img, cur, frame.scale, p) {
			a.mu.Unlock()
			return fmt.Sprintf("what is at [%d, %d] changed since frame %d, which it was decided on", p.X, p.Y, id), p
		}
	}
	a.mu.Unlock()
	if frame.front != 0 {
		if front := a.frontPID(ctx); front != 0 && front != frame.front {
			return fmt.Sprintf("another window came to the front since frame %d, which it was decided on", id), points[0]
		}
	}
	return "", image.Point{}
}

// regionChanged compares the box around p (screenshot pixels) on the frame
// with the same place on the screen now (framebuffer pixels), at the frame's
// scale.
func regionChanged(frame, now *image.RGBA, scale float64, p image.Point) bool {
	box := image.Rect(p.X-frameBox, p.Y-frameBox, p.X+frameBox+1, p.Y+frameBox+1).Intersect(frame.Rect)
	if box.Empty() {
		return false
	}
	src := image.Rect(int(float64(box.Min.X)*scale+0.5), int(float64(box.Min.Y)*scale+0.5),
		int(float64(box.Max.X)*scale+0.5), int(float64(box.Max.Y)*scale+0.5)).Intersect(now.Rect)
	if src.Empty() {
		return true
	}
	cur := image.NewRGBA(box)
	if scale == 1 {
		xdraw.Copy(cur, box.Min, now, src, xdraw.Src, nil)
	} else {
		xdraw.ApproxBiLinear.Scale(cur, box, now, src, xdraw.Src, nil)
	}
	changed, total := 0, 0
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			i, j := frame.PixOffset(x, y), cur.PixOffset(x, y)
			total++
			for c := 0; c < 3; c++ {
				d := int(frame.Pix[i+c]) - int(cur.Pix[j+c])
				if d > framePixelDiff || d < -framePixelDiff {
					changed++
					break
				}
			}
		}
	}
	return float64(changed) >= frameBoxChanged*float64(total)
}

// pointsLocked are where an action takes the pointer, in framebuffer pixels.
// Callers hold a.mu.
func (a *agentSession) pointsLocked(action AgentAction) []image.Point {
	var points []image.Point
	for _, c := range [][]int{action.StartCoordinate, action.Coordinate} {
		if len(c) == 2 {
			points = append(points, image.Pt(int(float64(c[0])*a.scale+0.5), int(float64(c[1])*a.scale+0.5)))
		}
	}
	return points
}

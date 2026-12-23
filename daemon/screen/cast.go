package screen

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"log/slog"
	"runtime"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/screencast"
)

// Cast is a live capture of this computer's screen for pushed video
// (package screencast): its pictures, and the person's input as RFB client
// messages, the same bytes the RFB viewer sent.
type Cast struct {
	// mu guards what a re-layout swaps: the session and the picture numbering that runs across sessions.
	mu      sync.Mutex
	session Session
	// swapped is closed (and replaced) when a re-layout ends: a picture or input waiting for the new session
	// stops waiting. Nil when none is under way.
	swapping chan struct{}
	// base is added to a session's picture numbers, so the numbers keep rising across sessions; last is the
	// newest one handed out; gen counts the sessions.
	base, last, gen uint64
	// failed is why the cast can no longer show a screen (a re-layout and the fallback both failed); closed, that
	// the view ended (a session a re-layout made after that is put away at once).
	failed error
	closed bool
	// backend, start and shaper re-lay the screen out for a turned phone (zero for a cast that can't).
	backend Backend
	start   context.Context
	shaper  shapedStarter
	release context.CancelFunc
	// cursor: the pictures carry the computer's cursor.
	cursor bool
	// shapeProblem: why the screen is not laid out for the phone that asked ("layout", "asleep"), or "".
	shapeProblem string
	// recovered: the view has once gone on showing the screen as it is after its phone-shaped desktop went away
	// (recover); onShape hears a shape problem the view comes to by itself, for the phone's note.
	recovered bool
	onShape   func(problem string)
	// mask is the RFB button mask the viewer last sent; rest the part of a
	// pixel scroll short of a wheel notch, on a computer that only has notches.
	mask byte
	rest [2]int
	// person tells the agents using the screen what the person did in this
	// view of their own (Service.PersonInput); nil for an agent's watch, which
	// tells its agent itself.
	person func(InputKind)
}

// ErrShapeDisplayAsleep: the computer's display is off and didn't wake, so its screen is not laid out for a phone.
var ErrShapeDisplayAsleep = errors.New("this computer's display is off and didn't wake")

// ShapeProblem says why the screen was not laid out for the phone that asked for it ("layout": the layout failed;
// "asleep": the display is off and didn't wake), and shows as it is; "" when it was, or nothing was asked.
func (c *Cast) ShapeProblem() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.shapeProblem
}

// capturesCursor says whether this computer's screen captures carry its
// cursor: macOS's do (ScreenCaptureKit), Windows' and X11's do not.
var capturesCursor = runtime.GOOS == "darwin"

type cursorKey struct{}

// withoutCursor asks the capture started with ctx to leave the cursor out of
// its pictures: the viewer draws the pointer itself.
func withoutCursor(ctx context.Context) context.Context {
	return context.WithValue(ctx, cursorKey{}, false)
}

// cursorShown says whether a capture started with ctx shows the cursor.
func cursorShown(ctx context.Context) bool {
	shown, ok := ctx.Value(cursorKey{}).(bool)
	return !ok || shown
}

// fineScroller is a session that scrolls by pixels, not only wheel notches.
type fineScroller interface {
	Scroll(x, y, dx, dy int) error
}

// shapedStarter is a backend that can lay the computer's screen out for a
// phone's view while it is captured (a Mac: phonedisplay_darwin.go).
type shapedStarter interface {
	StartShaped(ctx context.Context, w, h int) (Session, error)
}

// OpenCast starts a capture for an allowed device. The display is held on
// while it lasts, unless the computer is locked, and obs (which may be nil)
// hears the lock. drawsPointer: the viewer draws the pointer itself (a
// phone), so the pictures leave the cursor out. shape, when not zero, is the
// phone's view in points: a computer that can lays its desktop out in that
// shape while the capture lasts; one that can't, or fails to, shows its
// screen as it is.
func (s *Service) OpenCast(ctx context.Context, deviceID string, obs *Observer, drawsPointer bool, shape image.Point) (*Cast, error) {
	if err := s.allowed(deviceID); err != nil {
		return nil, err
	}
	capability := s.backend.Capability(ctx)
	if !capability.Supported {
		return nil, ErrUnsupported
	}
	if !capability.Ready() {
		return nil, ErrPermissions
	}
	start := ctx
	if drawsPointer {
		start = withoutCursor(ctx)
	}
	var session Session
	var err error
	shapeProblem := ""
	shaper, canShape := s.backend.(shapedStarter)
	if canShape && shape.X > 0 && shape.Y > 0 {
		if session, err = shaper.StartShaped(start, shape.X, shape.Y); err != nil {
			logger.Warn("couldn't lay the screen out for the phone", slog.Int("width", shape.X), slog.Int("height", shape.Y), applog.Err(err))
			shapeProblem = "layout"
			if errors.Is(err, ErrShapeDisplayAsleep) {
				shapeProblem = "asleep"
			}
		}
	}
	if session == nil {
		if session, err = s.backend.Start(start); err != nil {
			return nil, err
		}
	}
	hold, release := context.WithCancel(ctx)
	s.holdWhileViewing(hold, obs)
	cast := &Cast{session: session, release: release, cursor: capturesCursor && !drawsPointer, shapeProblem: shapeProblem, backend: s.backend, start: start, person: s.PersonInput}
	if canShape {
		cast.shaper = shaper
	}
	return cast, nil
}

// WatchWorkerCast lets an allowed device watch a Worker's agent using the
// screen (without a worker, the longest-running) without taking it over: the
// viewer sees the agent's own capture; what the person does reaches the
// screen and is told to the agent. It ends when the agent does.
func (s *Service) WatchWorkerCast(ctx context.Context, deviceID, worker string) (*Cast, error) {
	if err := s.allowed(deviceID); err != nil {
		return nil, err
	}
	agent := s.watchedAgent(worker)
	if agent == nil {
		return nil, ErrNoAgent
	}
	// The agent's own capture, cursor and all.
	return &Cast{session: &agentWatch{agent: agent}, release: func() {}, cursor: capturesCursor}, nil
}

// Next is the screen's next picture. A re-layout (Reshape) does not end the stream: the pictures that follow are
// the new session's, numbered on from the last.
func (c *Cast) Next(ctx context.Context, after uint64) (screencast.Picture, error) {
	for {
		session, base, gen, err := c.waitSession(ctx)
		if err != nil {
			return screencast.Picture{}, err
		}
		var rel uint64
		if after > base {
			rel = after - base
		}
		frame, err := session.Frame(ctx, rel)
		if err != nil {
			c.mu.Lock()
			swapped := c.gen != gen
			c.mu.Unlock()
			if swapped {
				continue // the session ended because the screen was laid out again
			}
			if errors.Is(err, ErrCaptureStopped) && c.recover(session, gen) {
				continue // the phone-shaped desktop went away; the screen as it is is shown now
			}
			return screencast.Picture{}, err
		}
		seq := base + frame.Seq
		c.mu.Lock()
		if c.gen != gen {
			c.mu.Unlock()
			continue // a picture of the screen before the layout, no longer the screen
		}
		if seq > c.last {
			c.last = seq
		}
		c.mu.Unlock()
		img := frame.Image
		return screencast.Picture{Pix: img.Pix, Width: img.Rect.Dx(), Height: img.Rect.Dy(), Stride: img.Stride, RGB: true, Seq: seq}, nil
	}
}

// waitSession is the session now showing the screen, once a re-layout under way is done.
func (c *Cast) waitSession(ctx context.Context) (Session, uint64, uint64, error) {
	for {
		c.mu.Lock()
		if c.failed != nil {
			err := c.failed
			c.mu.Unlock()
			return nil, 0, 0, err
		}
		wait := c.swapping
		if wait == nil {
			session, base, gen := c.session, c.base, c.gen
			c.mu.Unlock()
			return session, base, gen, nil
		}
		c.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, 0, 0, ctx.Err()
		}
	}
}

// current is the session input goes to; nil while the screen is being laid out again (that input is dropped, as
// the pointer's would be by a screen that changes under it).
func (c *Cast) current() Session {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.swapping != nil || c.failed != nil {
		return nil
	}
	return c.session
}

// Reshape lays the computer's own screen out again for a phone view of w x h points (the phone turned): the
// desktop made for the old shape is put back, then a new one made; the pictures go on in the new size without the
// view ending. It returns why the screen is not laid out for the phone ("layout", "asleep"), or "" when it is. A
// cast that cannot lay its screen out (not a Mac, an agent's watch) does nothing. Not for two callers at once.
func (c *Cast) Reshape(w, h int) string {
	if c.shaper == nil || w <= 0 || h <= 0 {
		return c.ShapeProblem()
	}
	c.mu.Lock()
	// A view going on by itself after its desktop went away (recover) finishes that first.
	for c.swapping != nil {
		swapping := c.swapping
		c.mu.Unlock()
		<-swapping
		c.mu.Lock()
	}
	if c.failed != nil {
		c.mu.Unlock()
		return "layout"
	}
	old := c.session
	c.swapping = make(chan struct{})
	c.gen++
	c.mu.Unlock()
	// One desktop at a time: the old one is put back before the new one is made.
	_ = old.Close()
	problem := ""
	next, err := c.shaper.StartShaped(c.start, w, h)
	if err != nil {
		logger.Warn("couldn't lay the screen out for the phone", slog.Int("width", w), slog.Int("height", h), applog.Err(err))
		problem = "layout"
		if errors.Is(err, ErrShapeDisplayAsleep) {
			problem = "asleep"
		}
		next, err = c.backend.Start(c.start)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	done := c.swapping
	c.swapping = nil
	defer close(done)
	if err != nil {
		c.failed = err
		return "layout"
	}
	if c.closed {
		_ = next.Close()
		return problem
	}
	c.session = next
	c.base = c.last
	c.shapeProblem = problem
	return problem
}

// shapedCapture is a capture of a desktop laid out for a phone (StartShaped). Settle waits, after Close, until the
// computer's displays are back as they were before that layout.
type shapedCapture interface {
	Session
	Settle()
}

// recoverStartWait is how long a view whose phone-shaped desktop went away has to start showing the screen as it
// is before it ends.
var recoverStartWait = 5 * time.Second

// OnShapeProblem sets who hears a shape problem the view comes to by itself (recover): the phone's note.
func (c *Cast) OnShapeProblem(f func(problem string)) {
	c.mu.Lock()
	c.onShape = f
	c.mu.Unlock()
}

// recover is for a capture of a phone-shaped desktop that stopped by itself, as it does when its layout helper died
// and the system put the desktop back. Once a view, the screen is then shown as it is in the same view, the way a
// layout that failed shows it, once the displays are back as they were (the next turn, or the next view, lays it out
// again). It says whether the view goes on; when the screen as it is doesn't start in time, the view ends.
func (c *Cast) recover(old Session, gen uint64) bool {
	shaped, ok := old.(shapedCapture)
	if !ok || c.backend == nil {
		return false
	}
	c.mu.Lock()
	if c.recovered || c.closed || c.failed != nil || c.gen != gen || c.swapping != nil {
		c.mu.Unlock()
		return false
	}
	c.recovered = true
	c.swapping = make(chan struct{})
	c.gen++
	c.mu.Unlock()
	logger.Warn("the phone-shaped desktop went away during the view, showing the screen as it is")
	_ = shaped.Close()
	shaped.Settle()
	type started struct {
		session Session
		err     error
	}
	got := make(chan started, 1)
	go func() {
		session, err := c.backend.Start(c.start)
		got <- started{session, err}
	}()
	var next Session
	var err error
	select {
	case r := <-got:
		next, err = r.session, r.err
	case <-time.After(recoverStartWait):
		err = errors.New("the screen as it is didn't start in time")
		go func() {
			if r := <-got; r.session != nil {
				_ = r.session.Close()
			}
		}()
	}
	c.mu.Lock()
	done := c.swapping
	c.swapping = nil
	defer close(done)
	if err != nil {
		c.failed = err
		c.mu.Unlock()
		logger.Error("couldn't show the screen as it is after the phone-shaped desktop went away", applog.Err(err))
		return false
	}
	if c.closed {
		c.mu.Unlock()
		_ = next.Close()
		return false
	}
	c.session = next
	c.base = c.last
	c.shapeProblem = "layout"
	onShape := c.onShape
	c.mu.Unlock()
	if onShape != nil {
		onShape("layout")
	}
	return true
}

// Input takes one RFB client message: a key, the pointer or the clipboard
// (which, as on the RFB path, does not reach the screen; Paste types).
func (c *Cast) Input(msg []byte) error {
	if c.person != nil {
		switch {
		case len(msg) == 8 && msg[0] == 4 && msg[1] != 0:
			c.person(InputKey)
		case len(msg) == 6 && msg[0] == 5:
			pressed := msg[1] &^ c.mask
			switch {
			case pressed&(8|16|32|64) != 0:
				c.person(InputScroll)
			case pressed&7 != 0:
				c.person(InputClick)
			}
		}
	}
	if len(msg) == 6 && msg[0] == 5 {
		c.mask = msg[1] &^ (8 | 16 | 32 | 64)
	}
	session := c.current()
	if session == nil {
		return nil
	}
	_, err := sessionInput{session}.Write(msg)
	return err
}

// Clipboard is this computer's clipboard, nil where it is not shared (a
// paste is typed then).
func (c *Cast) Clipboard() screencast.Clipboard { return systemClipboard() }

// Terminal says whether the app in front is a terminal; nil on a computer
// where it makes no difference to the keys (all but a Mac).
func (c *Cast) Terminal() func() bool { return terminalInFront }

// Cursor says whether the pictures carry the computer's cursor.
func (c *Cast) Cursor() bool { return c.cursor }

// FineScroll says whether this screen scrolls by pixels (Scroll goes to the
// system as such), so the viewer should send pixels rather than notches.
func (c *Cast) FineScroll() bool {
	c.mu.Lock()
	session := c.session
	c.mu.Unlock()
	_, ok := scrollerOf(session)
	return ok
}

// Scroll scrolls by (dx, dy) picture pixels at (x, y): by pixels where the
// system takes them, else as wheel notches of 120 pixels, the rest kept.
func (c *Cast) Scroll(x, y, dx, dy int) error {
	session := c.current()
	if session == nil {
		return nil
	}
	if fine, ok := scrollerOf(session); ok {
		if w, watched := session.(*agentWatch); watched {
			w.agent.watchInput(InputScroll)
		} else if c.person != nil {
			c.person(InputScroll)
		}
		return fine.Scroll(x, y, dx, dy)
	}
	const notch = 120
	c.rest[0] += dx
	c.rest[1] += dy
	for _, axis := range []struct {
		i        int
		neg, pos byte
	}{{1, 8, 16}, {0, 32, 64}} {
		for c.rest[axis.i] >= notch || c.rest[axis.i] <= -notch {
			bit := axis.pos
			if c.rest[axis.i] < 0 {
				bit = axis.neg
				c.rest[axis.i] += notch
			} else {
				c.rest[axis.i] -= notch
			}
			if err := session.Pointer(x, y, c.mask|bit); err != nil {
				return err
			}
			if err := session.Pointer(x, y, c.mask); err != nil {
				return err
			}
		}
	}
	return nil
}

// scrollerOf is the session's pixel scroll, if it has one (through an agent watch too).
func scrollerOf(session Session) (fineScroller, bool) {
	if w, ok := session.(*agentWatch); ok {
		session = w.agent.session
	}
	fine, ok := session.(fineScroller)
	return fine, ok
}

// sessionInput applies whole RFB client messages to a Session: keys and the
// pointer; ClientInit and the rest (formats, encodings, the clipboard) are
// not input to it.
type sessionInput struct{ session Session }

func (s sessionInput) Write(msg []byte) (int, error) {
	var err error
	switch {
	case len(msg) == 8 && msg[0] == 4:
		err = s.session.Key(binary.BigEndian.Uint32(msg[4:]), msg[1] != 0)
	case len(msg) == 6 && msg[0] == 5:
		err = s.session.Pointer(int(binary.BigEndian.Uint16(msg[2:])), int(binary.BigEndian.Uint16(msg[4:])), msg[1])
	case len(msg) == 0:
		err = errors.New("not an input message")
	}
	return len(msg), err
}

// Close ends the capture and lets the display go.
func (c *Cast) Close() {
	c.release()
	c.mu.Lock()
	c.closed = true
	session := c.session
	c.mu.Unlock()
	_ = session.Close()
}

// CastEncoder is this computer's own H.264 encoder for pushed video
// (VideoToolbox on a Mac), or nil where screencast uses ffmpeg.
func CastEncoder() func(kbps int) (screencast.Encoder, error) {
	if defaultVideo == nil {
		return nil
	}
	factory := defaultVideo
	return func(kbps int) (screencast.Encoder, error) {
		// The encoder starts at the first picture's size; trying one now makes
		// a computer without one (a Windows N edition) say so to the viewer.
		probe, err := factory(320, 240, kbps)
		if err != nil {
			return nil, err
		}
		probe.Close()
		return &castEncoder{factory: factory, kbps: kbps}, nil
	}
}

// castEncoder runs a videoEncoder at the picture's size, making a new one
// when the size changes.
type castEncoder struct {
	factory videoFactory
	enc     videoEncoder
	w, h    int
	kbps    int
}

func (e *castEncoder) Encode(p screencast.Picture, key bool) ([]byte, error) {
	w, h := p.Width&^1, p.Height&^1
	if e.enc == nil || e.w != w || e.h != h {
		if e.enc != nil {
			e.enc.Close()
		}
		enc, err := e.factory(w, h, e.kbps)
		if err != nil {
			e.enc = nil
			return nil, err
		}
		e.enc, e.w, e.h, key = enc, w, h, true
	}
	img := &image.RGBA{Pix: p.Pix, Stride: p.Stride, Rect: image.Rect(0, 0, w, h)}
	au, _, err := e.enc.Encode(img, key)
	if errors.Is(err, errVideoDropped) {
		return nil, nil // the stream is as it was; the next picture follows
	}
	return au, err
}

func (e *castEncoder) SetBitrate(kbps int) {
	e.kbps = kbps
	if e.enc != nil {
		e.enc.SetBitrate(kbps)
	}
}

func (e *castEncoder) Name() string { return defaultVideoName }

func (e *castEncoder) Close() {
	if e.enc != nil {
		e.enc.Close()
		e.enc = nil
	}
}

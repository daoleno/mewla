package screen

import (
	"context"
	"errors"
	"image"
	"slices"
	"sync"
	"testing"
	"time"
)

// A Mac whose phone-shaped desktops can go away during a view, as one does when its layout helper dies: the
// capture stops by itself (it is not closed).
type helperBackend struct {
	*turnBackend
	mu    sync.Mutex
	last  *dyingSession
	start chan struct{} // when not nil, Start waits for it
}

func (b *helperBackend) StartShaped(ctx context.Context, w, h int) (Session, error) {
	s, err := b.turnBackend.StartShaped(ctx, w, h)
	if err != nil {
		return nil, err
	}
	d := &dyingSession{turnSession: s.(*turnSession), dead: make(chan struct{})}
	b.mu.Lock()
	b.last = d
	b.mu.Unlock()
	return d, nil
}

func (b *helperBackend) Start(ctx context.Context) (Session, error) {
	if b.start != nil {
		<-b.start
	}
	return b.turnBackend.Start(ctx)
}

// die stops the capture of the newest phone-shaped desktop the way a dead helper does.
func (b *helperBackend) die() {
	b.mu.Lock()
	defer b.mu.Unlock()
	close(b.last.dead)
}

// dyingSession is a capture of a phone-shaped desktop (it settles) that can stop by itself.
type dyingSession struct {
	*turnSession
	dead chan struct{}
}

func (s *dyingSession) Settle() { s.b.note("settle") }

func (s *dyingSession) Frame(ctx context.Context, after uint64) (Frame, error) {
	select {
	case <-s.dead:
		return Frame{}, ErrCaptureStopped
	default:
	}
	frameCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-s.dead:
			cancel()
		case <-frameCtx.Done():
		}
	}()
	frame, err := s.turnSession.Frame(frameCtx, after)
	if err != nil && ctx.Err() == nil {
		select {
		case <-s.dead:
			return Frame{}, ErrCaptureStopped
		default:
		}
	}
	return frame, err
}

func newHelperBackend() *helperBackend {
	return &helperBackend{turnBackend: &turnBackend{FakeBackend: NewFakeBackend(64, 48)}}
}

func openHelperCast(t *testing.T, b *helperBackend, shape image.Point) *Cast {
	t.Helper()
	service := NewServiceWith(t.TempDir(), b)
	service.lockPoll = 10 * time.Millisecond
	if err := service.Enable(context.Background(), "phone", "Pixel"); err != nil {
		t.Fatal(err)
	}
	cast, err := service.OpenCast(context.Background(), "phone", nil, false, shape)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cast.Close)
	return cast
}

// nextOf is the view's next picture after after, or the error that ended it.
func nextOf(t *testing.T, cast *Cast, after uint64) (int, int, uint64, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := cast.Next(ctx, after)
	return p.Width, p.Height, p.Seq, err
}

// The phone-shaped desktop goes away during the view: the same view goes on with the screen as it is, numbered on,
// once the displays are back as they were; the phone is told; the next turn lays the desktop out again.
func TestAViewWhoseShapedDesktopGoesAwayGoesOnWithTheScreenAsItIs(t *testing.T) {
	b := newHelperBackend()
	cast := openHelperCast(t, b, image.Pt(411, 782))
	var heard []string
	cast.OnShapeProblem(func(problem string) { heard = append(heard, problem) })
	w, _, seq, err := nextOf(t, cast, 0)
	if err != nil || w != 411 {
		t.Fatalf("the shaped picture is %d wide (%v)", w, err)
	}
	b.die()
	w, h, next, err := nextOf(t, cast, seq)
	if err != nil {
		t.Fatalf("the view ended when its desktop went away: %v", err)
	}
	if w != 64 || h != 48 || next <= seq {
		t.Fatalf("after the desktop went away: picture #%d %dx%d after #%d, want the screen as it is, numbered on", next, w, h, seq)
	}
	if cast.ShapeProblem() != "layout" || !slices.Equal(heard, []string{"layout"}) {
		t.Errorf("ShapeProblem() = %q, the phone heard %v; want layout, told once", cast.ShapeProblem(), heard)
	}
	if got, want := b.log(), []string{"start", "close shaped", "settle", "plain"}; !slices.Equal(got, want) {
		t.Errorf("events %v, want %v (the old desktop closed and settled before the screen as it is)", got, want)
	}
	if got := cast.Reshape(915, 411); got != "" {
		t.Fatalf("the next turn said %q, want it laid out", got)
	}
	if w, _, _, err := nextOf(t, cast, next); err != nil || w != 915 {
		t.Fatalf("after the next turn the picture is %d wide (%v), want the landscape desktop", w, err)
	}
}

// One recovery a view: a desktop that goes away again ends the view as before.
func TestAViewGoesOnByItselfOnce(t *testing.T) {
	b := newHelperBackend()
	cast := openHelperCast(t, b, image.Pt(411, 782))
	_, _, seq, _ := nextOf(t, cast, 0)
	b.die()
	if _, _, s, err := nextOf(t, cast, seq); err != nil {
		t.Fatalf("the first time: %v", err)
	} else {
		seq = s
	}
	if got := cast.Reshape(411, 782); got != "" {
		t.Fatalf("laid out again: %q", got)
	}
	_, _, seq, _ = nextOf(t, cast, seq)
	b.die()
	if _, _, _, err := nextOf(t, cast, seq); !errors.Is(err, ErrCaptureStopped) {
		t.Fatalf("the second time the view went on (%v), want it ended", err)
	}
}

// The screen as it is that doesn't start in time ends the view, as it ended before.
func TestAViewWhoseScreenDoesNotStartAgainInTimeEnds(t *testing.T) {
	was := recoverStartWait
	recoverStartWait = 50 * time.Millisecond
	t.Cleanup(func() { recoverStartWait = was })
	b := newHelperBackend()
	cast := openHelperCast(t, b, image.Pt(411, 782))
	_, _, seq, _ := nextOf(t, cast, 0)
	b.start = make(chan struct{})
	defer close(b.start)
	b.die()
	start := time.Now()
	if _, _, _, err := nextOf(t, cast, seq); !errors.Is(err, ErrCaptureStopped) {
		t.Fatalf("the view went on (%v), want it ended", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("it took %v to end", d)
	}
}

// A capture of the screen as it is that stops (a display that slept) ends the view, as before: only a phone-shaped
// desktop going away is gone on from.
func TestAPlainCaptureThatStopsStillEndsTheView(t *testing.T) {
	b := newHelperBackend()
	cast := openHelperCast(t, b, image.Point{})
	_, _, seq, _ := nextOf(t, cast, 0)
	_ = cast.current().(*turnSession).Close()
	if _, _, _, err := nextOf(t, cast, seq); !errors.Is(err, ErrCaptureStopped) {
		t.Fatalf("the view went on (%v), want it ended", err)
	}
}

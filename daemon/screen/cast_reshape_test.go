package screen

import (
	"context"
	"errors"
	"image"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/screencast"
)

// A Mac that lays itself out for a phone's view: each StartShaped is a session of its own size, and what happened
// to each is written down in order.
type turnBackend struct {
	*FakeBackend
	mu     sync.Mutex
	events []string
	// fail, when it returns an error for the n-th StartShaped (1 on), fails that layout.
	fail func(n int) error
	made int
}

func (b *turnBackend) note(e string) {
	b.mu.Lock()
	b.events = append(b.events, e)
	b.mu.Unlock()
}

func (b *turnBackend) log() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.events)
}

func (b *turnBackend) StartShaped(_ context.Context, w, h int) (Session, error) {
	b.mu.Lock()
	b.made++
	n := b.made
	fail := b.fail
	b.mu.Unlock()
	if fail != nil {
		if err := fail(n); err != nil {
			b.note("refused")
			return nil, err
		}
	}
	b.note("start")
	return newTurnSession(b, "shaped", w, h), nil
}

func (b *turnBackend) Start(ctx context.Context) (Session, error) {
	b.note("plain")
	return newTurnSession(b, "plain", 64, 48), nil
}

// turnSession shows a picture of its own size, a new one each time it is asked after the last.
type turnSession struct {
	b      *turnBackend
	kind   string
	w, h   int
	mu     sync.Mutex
	closed chan struct{}
	seq    uint64
	points []image.Point
}

func newTurnSession(b *turnBackend, kind string, w, h int) *turnSession {
	return &turnSession{b: b, kind: kind, w: w, h: h, closed: make(chan struct{})}
}

func (s *turnSession) Frame(ctx context.Context, after uint64) (Frame, error) {
	select {
	case <-s.closed:
		return Frame{}, ErrCaptureStopped
	default:
	}
	s.mu.Lock()
	if s.seq < after {
		s.seq = after
	}
	s.seq++
	seq := s.seq
	s.mu.Unlock()
	// A picture of the screen changes only when something does; here, every few milliseconds.
	select {
	case <-time.After(5 * time.Millisecond):
	case <-ctx.Done():
		return Frame{}, ctx.Err()
	case <-s.closed:
		return Frame{}, ErrCaptureStopped
	}
	return Frame{Seq: seq, Image: image.NewRGBA(image.Rect(0, 0, s.w, s.h)), At: time.Now()}, nil
}

func (s *turnSession) Pointer(x, y int, buttons uint8) error {
	s.mu.Lock()
	s.points = append(s.points, image.Pt(x, y))
	s.mu.Unlock()
	return nil
}
func (s *turnSession) Key(uint32, bool) error { return nil }
func (s *turnSession) Close() error {
	select {
	case <-s.closed:
	default:
		close(s.closed)
		s.b.note("close " + s.kind)
	}
	return nil
}

func openTurnCast(t *testing.T, b *turnBackend, shape image.Point) *Cast {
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

// The desktop made for the old shape is put back before the new one is made (a layout is never made on top of
// another), the pictures go on in the new size, and their numbers keep rising.
func TestTurningThePhoneLaysTheDesktopOutAgainInTheSameView(t *testing.T) {
	b := &turnBackend{FakeBackend: NewFakeBackend(64, 48)}
	cast := openTurnCast(t, b, image.Pt(411, 782))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	first, err := cast.Next(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if first.Width != 411 || first.Height != 782 {
		t.Fatalf("first picture %dx%d, want the portrait desktop", first.Width, first.Height)
	}
	// A reader waiting for the next picture while the phone turns must not end with the old session.
	type result struct {
		p   screencast.Picture
		err error
	}
	got := make(chan result, 1)
	go func() {
		var last uint64 = first.Seq
		for {
			p, err := cast.Next(ctx, last)
			if err != nil {
				got <- result{err: err}
				return
			}
			last = p.Seq
			if p.Width == 915 {
				got <- result{p: p}
				return
			}
		}
	}()
	if problem := cast.Reshape(915, 411); problem != "" {
		t.Fatalf("problem %q", problem)
	}
	r := <-got
	if r.err != nil {
		t.Fatalf("the stream ended with the turn: %v", r.err)
	}
	if r.p.Height != 411 || r.p.Seq <= first.Seq {
		t.Errorf("after the turn: %dx%d seq %d (was %d), want 915x411 and rising", r.p.Width, r.p.Height, r.p.Seq, first.Seq)
	}
	want := []string{"start", "close shaped", "start"}
	if log := b.log(); !slices.Equal(log, want) {
		t.Errorf("order of events %v, want %v (the old desktop put back before the new one)", log, want)
	}
}

// A layout that fails on a turn shows the plain screen and says so; the next turn that works takes the note away.
func TestATurnWhoseLayoutFailsShowsThePlainScreenAndASuccessClearsIt(t *testing.T) {
	b := &turnBackend{FakeBackend: NewFakeBackend(64, 48), fail: func(n int) error {
		if n == 2 {
			return errors.New("couldn't apply the display layout (1001)")
		}
		return nil
	}}
	cast := openTurnCast(t, b, image.Pt(411, 782))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if got := cast.Reshape(915, 411); got != "layout" {
		t.Fatalf("a refused layout said %q, want layout", got)
	}
	p, err := cast.Next(ctx, 0)
	if err != nil || p.Width != 64 || p.Height != 48 {
		t.Fatalf("after the refusal the picture is %dx%d (%v), want the plain screen", p.Width, p.Height, err)
	}
	if cast.ShapeProblem() != "layout" {
		t.Errorf("ShapeProblem() = %q after the refusal", cast.ShapeProblem())
	}
	if got := cast.Reshape(411, 782); got != "" {
		t.Fatalf("the next layout said %q, want it laid out again", got)
	}
	if cast.ShapeProblem() != "" {
		t.Errorf("the note stayed after a layout that worked: %q", cast.ShapeProblem())
	}
	p, err = cast.Next(ctx, 0)
	if err != nil || p.Width != 411 {
		t.Fatalf("after the next layout the picture is %dx%d (%v), want the portrait desktop", p.Width, p.Height, err)
	}
}

// A view that ends while its screen is being laid out again leaves no desktop behind.
func TestAViewEndingDuringATurnPutsTheNewDesktopAwayToo(t *testing.T) {
	b := &turnBackend{FakeBackend: NewFakeBackend(64, 48)}
	cast := openTurnCast(t, b, image.Pt(411, 782))
	slow := make(chan struct{})
	b.mu.Lock()
	b.fail = func(n int) error {
		if n == 2 {
			<-slow // the second layout takes its time
		}
		return nil
	}
	b.mu.Unlock()
	done := make(chan struct{})
	go func() { cast.Reshape(915, 411); close(done) }()
	time.Sleep(50 * time.Millisecond)
	cast.Close()
	close(slow)
	<-done
	log := b.log()
	starts, closes := 0, 0
	for _, e := range log {
		switch e {
		case "start":
			starts++
		case "close shaped":
			closes++
		}
	}
	if starts != closes {
		t.Errorf("%d desktops made, %d put back: %v", starts, closes, log)
	}
}

// Input while the screen is laid out again is dropped, not an error that ends the view.
func TestInputWhileTheScreenIsLaidOutAgainIsDropped(t *testing.T) {
	b := &turnBackend{FakeBackend: NewFakeBackend(64, 48)}
	cast := openTurnCast(t, b, image.Pt(411, 782))
	slow := make(chan struct{})
	b.mu.Lock()
	b.fail = func(n int) error {
		if n == 2 {
			<-slow
		}
		return nil
	}
	b.mu.Unlock()
	done := make(chan struct{})
	go func() { cast.Reshape(915, 411); close(done) }()
	time.Sleep(50 * time.Millisecond)
	pointer := []byte{5, 0, 0, 1, 0, 1}
	if err := cast.Input(pointer); err != nil {
		t.Errorf("input during the layout: %v", err)
	}
	if err := cast.Scroll(1, 1, 0, 120); err != nil {
		t.Errorf("scroll during the layout: %v", err)
	}
	close(slow)
	<-done
	if err := cast.Input(pointer); err != nil {
		t.Errorf("input after the layout: %v", err)
	}
}

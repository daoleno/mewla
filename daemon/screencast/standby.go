package screencast

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// Standby reserves the authenticated transport for one visible display entry.
// It holds no source or input destination until a view is explicitly attached.
type Standby struct {
	width, height int
	next          chan *attachment
	active        atomic.Pointer[attachment]
}

type attachment struct {
	ctx    context.Context
	source Source
	input  func([]byte) error
	done   chan struct{}
}

// NewStandby takes an optional size hint from the display list. No pixels are
// needed to start the encoder process.
func NewStandby(width, height int) *Standby {
	return &Standby{width: width, height: height, next: make(chan *attachment)}
}

func (p *Standby) deliver(msg []byte) error {
	a := p.active.Load()
	if a == nil || a.ctx.Err() != nil {
		return nil
	}
	return a.input(msg)
}

// Attach starts a fresh view after the caller has revalidated the grant.
// The returned function drains this view before it can be replaced. It
// does not close the connection or acquire the next display.
func (s *Session) Attach(src Source, input func([]byte) error) (func(), error) {
	g := s.cfg.Standby
	if g == nil || src == nil || input == nil {
		return nil, errors.New("invalid standby attachment")
	}
	ctx, cancel := context.WithCancel(s.ctx)
	a := &attachment{ctx: ctx, source: src, input: input, done: make(chan struct{})}
	s.inMu.Lock()
	if g.active.Load() != nil || ctx.Err() != nil {
		s.inMu.Unlock()
		cancel()
		return nil, errors.New("standby unavailable")
	}
	s.mask = 0
	s.stamped = false
	s.tapped = false
	s.awaitChange.Store(false)
	g.active.Store(a)
	s.inMu.Unlock()
	select {
	case <-s.ctx.Done():
		g.active.CompareAndSwap(a, nil)
		cancel()
		return nil, s.ctx.Err()
	case g.next <- a:
	}
	return sync.OnceFunc(func() {
		cancel()
		<-a.done
		s.inMu.Lock()
		g.active.CompareAndSwap(a, nil)
		s.inMu.Unlock()
	}), nil
}

func (s *Session) run() {
	defer s.enc.Close()
	g := s.cfg.Standby
	if g == nil {
		s.runFrames(s.ctx, s.cfg.Source)
		return
	}
	if e, ok := s.enc.(*ffmpegEncoder); ok && g.width >= 64 && g.width <= 4096 && g.height >= 64 && g.height <= 4096 {
		e.warm(g.width&^1, g.height&^1, false)
	}
	for {
		select {
		case <-s.ctx.Done():
			return
		case a := <-g.next:
			s.mu.Lock()
			s.needKey = true
			s.lastKey = time.Time{}
			s.mu.Unlock()
			s.runFrames(a.ctx, a.source)
			close(a.done)
		}
	}
}

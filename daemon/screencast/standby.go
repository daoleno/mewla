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
	written       atomic.Uint64
}

type attachment struct {
	ctx       context.Context
	source    Source
	clipboard Clipboard
	through   uint32
	input     func([]byte) error
	done      chan struct{}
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

// Written is the number of complete submissions on this peer, including
// submissions before the link came up. If the viewer cannot account for all
// of them at park, abandon the peer instead of risking a stale first picture.
func (p *Standby) Written() uint64 { return p.written.Load() }

func (p *Standby) accepts(seq uint32) bool {
	a := p.active.Load()
	return a != nil && a.ctx.Err() == nil && int32(seq-a.through) > 0
}

// Attach starts a fresh view after the caller has revalidated the grant.
// The returned function drains this view before it can be replaced. It
// does not close the connection or acquire the next display.
func (s *Session) Attach(src Source, input func([]byte) error, clip Clipboard, through uint32) (func(), error) {
	g := s.cfg.Standby
	if g == nil || src == nil || input == nil {
		return nil, errors.New("invalid standby attachment")
	}
	ctx, cancel := context.WithCancel(s.ctx)
	a := &attachment{ctx: ctx, source: src, input: input, clipboard: clip, through: through, done: make(chan struct{})}
	s.inMu.Lock()
	if g.active.Load() != nil || ctx.Err() != nil {
		s.inMu.Unlock()
		cancel()
		return nil, errors.New("standby unavailable")
	}
	s.clip = clipState{}
	s.lastSeq = through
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
	if clip != nil {
		go clip.Watch(ctx, func(read func() (Clip, bool)) {
			if ctx.Err() == nil {
				s.copiedWhile(ctx, read)
			}
		})
	}
	return sync.OnceFunc(func() {
		cancel()
		<-a.done
		s.inMu.Lock()
		g.active.CompareAndSwap(a, nil)
		s.clip = clipState{}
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

package applog

import (
	"strings"
	"sync"
	"time"
)

// repeats holds back a line that was just printed: the same line (level,
// component, message, pairs) inside the window is counted, not printed, and
// the count follows as "… ×N" when the window ends.
type repeats struct {
	sink   *sink
	window time.Duration
	now    func() time.Time

	mu    sync.Mutex
	lines map[string]*seen
}

type seen struct {
	entry      entry
	started    time.Time
	suppressed int
	timer      *time.Timer
}

const maxSeen = 512

func newRepeats(s *sink, window time.Duration, now func() time.Time) *repeats {
	return &repeats{sink: s, window: window, now: now, lines: map[string]*seen{}}
}

func repeatKey(e entry) string {
	var b strings.Builder
	b.WriteString(levelWord(e.Level))
	b.WriteByte('\x00')
	b.WriteString(e.Component)
	b.WriteByte('\x00')
	b.WriteString(e.Msg)
	for _, a := range e.Attrs {
		b.WriteByte('\x00')
		b.WriteString(a.Key)
		b.WriteByte('=')
		b.WriteString(a.Value.String())
	}
	return b.String()
}

// hold reports whether the line is a repeat that must not be printed now.
func (r *repeats) hold(e entry) bool {
	key := repeatKey(e)
	now := r.now()
	var late *entry
	r.mu.Lock()
	if s, ok := r.lines[key]; ok {
		if now.Sub(s.started) < r.window {
			s.suppressed++
			s.entry.Time = e.Time
			if s.timer == nil {
				s.timer = time.AfterFunc(r.window-now.Sub(s.started), func() { r.fire(key) })
			}
			r.mu.Unlock()
			return true
		}
		// The window is over and its timer has not run yet: the count goes out
		// before this line does.
		if s.suppressed > 0 {
			held := s.entry
			held.Repeats = s.suppressed
			late = &held
		}
		if s.timer != nil {
			s.timer.Stop()
		}
	}
	if len(r.lines) >= maxSeen {
		r.prune(now)
	}
	r.lines[key] = &seen{entry: e, started: now}
	r.mu.Unlock()
	if late != nil {
		r.sink.emit(*late)
	}
	return false
}

func (r *repeats) prune(now time.Time) {
	for key, s := range r.lines {
		if s.suppressed == 0 && now.Sub(s.started) >= r.window {
			delete(r.lines, key)
		}
	}
	// Still full: every key is busy; drop the quiet ones regardless of age.
	if len(r.lines) >= maxSeen {
		for key, s := range r.lines {
			if s.suppressed == 0 {
				delete(r.lines, key)
			}
		}
	}
}

// fire ends a window: the held-back repeats are written as one line.
func (r *repeats) fire(key string) {
	r.mu.Lock()
	s, ok := r.lines[key]
	if !ok || s.suppressed == 0 {
		r.mu.Unlock()
		return
	}
	e := s.entry
	e.Repeats = s.suppressed
	s.suppressed, s.timer, s.started = 0, nil, r.now()
	r.mu.Unlock()
	r.sink.emit(e)
}

// flush writes every pending "× N" line now.
func (r *repeats) flush() {
	r.mu.Lock()
	var pending []entry
	for _, s := range r.lines {
		if s.suppressed > 0 {
			e := s.entry
			e.Repeats = s.suppressed
			pending = append(pending, e)
			s.suppressed = 0
		}
		if s.timer != nil {
			s.timer.Stop()
			s.timer = nil
		}
	}
	r.mu.Unlock()
	for _, e := range pending {
		r.sink.emit(e)
	}
}

package terminal

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"pgregory.net/rapid"
)

// Bug 5b0ab38b2: opening a target again for the same owner left the earlier
// view open beside the new one (two views of one tmux target per phone).
// Property: after any sequence of opens and closes, each owner holds at most
// one open view per target.
func TestPropManagerOneViewPerOwnerAndTarget(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		backend := &propBackend{open: map[string]*propSession{}}
		manager := NewManager(backend)
		owners := []string{"phone", "web"}
		targets := []string{"s:@1", "s:@2", "s:@3"}
		var opened []*propSession
		for step := range rapid.IntRange(1, 30).Draw(t, "steps") {
			owner := rapid.SampledFrom(owners).Draw(t, fmt.Sprintf("owner%d", step))
			if len(opened) > 0 && rapid.Bool().Draw(t, fmt.Sprintf("close%d", step)) {
				victim := rapid.SampledFrom(opened).Draw(t, fmt.Sprintf("victim%d", step))
				_ = manager.Close(owner, victim.id)
				continue
			}
			target := rapid.SampledFrom(targets).Draw(t, fmt.Sprintf("target%d", step))
			session, err := manager.Open(owner, "prop", target, OpenOptions{Cols: 80, Rows: 24}, func(any) {})
			if err != nil {
				t.Fatalf("open %s %s: %v", owner, target, err)
			}
			s := session.(*propSession)
			s.owner = owner
			opened = append(opened, s)
			live := map[string]int{}
			for _, o := range opened {
				if !o.isClosed() {
					live[o.owner+" "+o.target]++
				}
			}
			for key, n := range live {
				if n > 1 {
					t.Fatalf("%d open views for %s", n, key)
				}
			}
		}
	})
}

type propBackend struct {
	mu   sync.Mutex
	n    int
	open map[string]*propSession
}

func (b *propBackend) Name() string { return "prop" }

func (b *propBackend) Open(targetID string, _ OpenOptions) (Session, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.n++
	s := &propSession{id: fmt.Sprintf("view-%d", b.n), target: targetID, events: make(chan Event)}
	b.open[s.id] = s
	return s, nil
}

type propSession struct {
	id, target, owner string
	events            chan Event
	mu                sync.Mutex
	closed            bool
}

func (s *propSession) ID() string                  { return s.id }
func (s *propSession) Start(context.Context) error { return nil }
func (s *propSession) Events() <-chan Event        { return s.events }
func (s *propSession) Write(string) error          { return nil }
func (s *propSession) Resize(int, int) error       { return nil }
func (s *propSession) Size() Size                  { return Size{Cols: 80, Rows: 24} }
func (s *propSession) isClosed() bool              { s.mu.Lock(); defer s.mu.Unlock(); return s.closed }
func (s *propSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.events)
	}
	return nil
}

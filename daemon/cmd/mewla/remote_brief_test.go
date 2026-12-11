package main

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
)

// fakeRemoteBrief is a Worker on another computer whose link drops: what was
// prepared and typed there, as this computer's ledger sees it.
type fakeRemoteBrief struct {
	mu      sync.Mutex
	linkUp  bool
	reached map[string]brain.SubmissionReach
	typed   int
	sends   int
	looks   int
	// flaky fails two looks in three, as mini-2's link did.
	flaky bool
}

func (f *fakeRemoteBrief) settle() briefSettle {
	return briefSettle{
		reach: func(turn string) brain.SubmissionReach {
			f.mu.Lock()
			defer f.mu.Unlock()
			if r, ok := f.reached[turn]; ok {
				return r
			}
			return brain.SubmissionNone
		},
		idle: func() (bool, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.looks++
			if !f.linkUp || (f.flaky && f.looks%3 != 0) {
				return false, errors.New("not connected")
			}
			return f.typed == 0, nil
		},
		resubmit: func() (string, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.sends++
			turn := "turn:retry"
			if !f.linkUp {
				return turn, errors.New("not connected")
			}
			f.typed++
			f.reached[turn] = brain.SubmissionSent
			return turn, nil
		},
		steady: 30 * time.Millisecond, poll: 5 * time.Millisecond, tries: 3,
	}
}

func TestABriefLostInALinkDropIsSentAgainOnce(t *testing.T) {
	f := &fakeRemoteBrief{reached: map[string]brain.SubmissionReach{"turn:first": brain.SubmissionPrepared}}
	go func() { time.Sleep(50 * time.Millisecond); f.mu.Lock(); f.linkUp = true; f.mu.Unlock() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := f.settle().settle(ctx, "turn:first", errors.New("link dropped mid-submit")); err != nil {
		t.Fatal(err)
	}
	if f.typed != 1 || f.sends != 1 {
		t.Fatalf("typed %d times in %d sends, want once", f.typed, f.sends)
	}
}

func TestABriefTypedLateIsNotSentAgain(t *testing.T) {
	f := &fakeRemoteBrief{reached: map[string]brain.SubmissionReach{}}
	go func() {
		time.Sleep(20 * time.Millisecond)
		f.mu.Lock()
		f.linkUp, f.typed, f.reached["turn:first"] = true, 1, brain.SubmissionSent
		f.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := f.settle().settle(ctx, "turn:first", errors.New("link dropped mid-submit")); err != nil {
		t.Fatal(err)
	}
	if f.typed != 1 || f.sends != 0 {
		t.Fatalf("typed %d times, sent again %d times", f.typed, f.sends)
	}
}

func TestABriefThatCannotArriveFailsLoudly(t *testing.T) {
	f := &fakeRemoteBrief{reached: map[string]brain.SubmissionReach{}}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := f.settle().settle(ctx, "turn:first", errors.New("link dropped mid-submit"))
	var unknown *errBriefUnknown
	if !errors.As(err, &unknown) || f.typed != 0 {
		t.Fatalf("a computer that never comes back: %v (typed %d)", err, f.typed)
	}
}

// On a link that answers one look in three the window still closes: a look
// that fails is unknown, not busy (12-11: mini-2 carried 1 call in 12 and the
// brief was never sent again).
func TestABriefIsSentAgainOverALinkThatDropsMostLooks(t *testing.T) {
	f := &fakeRemoteBrief{linkUp: true, flaky: true, reached: map[string]brain.SubmissionReach{"turn:first": brain.SubmissionPrepared}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := f.settle().settle(ctx, "turn:first", errors.New("link dropped mid-submit")); err != nil {
		t.Fatal(err)
	}
	if f.typed != 1 || f.sends != 1 {
		t.Fatalf("typed %d times in %d sends", f.typed, f.sends)
	}
}

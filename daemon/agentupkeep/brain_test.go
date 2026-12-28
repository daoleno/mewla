//go:build !windows

package agentupkeep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/diag"
)

// brainComputer is a computer whose Brain runs on Claude Code, which updates
// itself.
type brainComputer struct {
	brain   Brain
	version string
	checks  int
	checked error
	moved   chan string
	now     time.Time
}

func (c *brainComputer) keeper(t *testing.T, state string) *keeper {
	k := New(Options{StateDir: state,
		Brain:     func() (Brain, bool) { return c.brain, c.brain.Session != "" },
		MoveBrain: func(session, _ string) { c.moved <- session },
	}).agent("claude")
	k.now = func() time.Time { return c.now }
	k.identify = func(program string) (string, error) { return program + "@" + c.version, nil }
	k.older = func(v string) string { return "/x/previous/" + v }
	k.resolve = func(string) (agentcopy.Copy, error) { return agentcopy.Copy{Program: "/x/claude"}, nil }
	k.version = func(_ context.Context, path string, _ []string) (string, error) {
		if filepath.Dir(path) == "/x/previous" {
			return filepath.Base(path), nil
		}
		return c.version, nil
	}
	k.trials = filepath.Join(state, "trials")
	k.check = func(_ context.Context, tried trial) (verdict, error) {
		c.checks++
		if tried.Old == "" {
			t.Error("not asked to go on with a conversation")
		}
		return verdict{Version: c.version, Resumes: c.checked == nil}, c.checked
	}
	return k
}

func (c *brainComputer) movedNow(t *testing.T, want bool, when string) {
	t.Helper()
	select {
	case <-c.moved:
		if !want {
			t.Fatalf("moved %s", when)
		}
	case <-time.After(map[bool]time.Duration{true: 5 * time.Second, false: 50 * time.Millisecond}[want]):
		if want {
			t.Fatalf("not moved %s", when)
		}
	}
}

func newBrainComputer() *brainComputer {
	now := time.Now()
	return &brainComputer{version: "2.1.351", now: now, moved: make(chan string, 4),
		brain: Brain{Session: "b1", Agent: "claude", Image: "/x/claude", Command: "claude --resume x", StartedAt: now, RestingSince: now, Resumable: true}}
}

func TestBrainMovesToTheNewVersionOnceItHasRested(t *testing.T) {
	c := newBrainComputer()
	state := t.TempDir()
	k := c.keeper(t, state)
	k.followBrain(context.Background())
	c.version = "2.1.358"
	k.followBrain(context.Background())
	c.movedNow(t, false, "right after its turn")
	c.now = c.now.Add(brainRest)
	c.brain.Resumable = false
	k.followBrain(context.Background())
	c.movedNow(t, false, "with a conversation that cannot be resumed")
	c.brain.Resumable = true
	if c.checks != 0 {
		t.Fatal("tried before it could be moved")
	}
	k = c.keeper(t, state) // the note outlives the daemon
	k.followBrain(context.Background())
	c.movedNow(t, true, "after an hour of rest")
	// It was declined: Brain was at work by then.
	c.brain.RestingSince = time.Time{}
	k.followBrain(context.Background())
	c.movedNow(t, false, "under the turn it was declined for")
	c.brain.RestingSince = c.now
	k = c.keeper(t, state)
	k.followBrain(context.Background())
	c.movedNow(t, false, "right after that turn")
	c.now = c.now.Add(brainRest)
	k.followBrain(context.Background())
	c.movedNow(t, true, "at the next look that finds it resting")
	c.brain.Session = "b2"
	k.followBrain(context.Background())
	c.movedNow(t, false, "on the version it was started with")
	if c.checks != 1 {
		t.Fatalf("%d checks", c.checks)
	}
}

func TestABrainThatNeverRestsLongIsMovedBetweenTurnsAfterADay(t *testing.T) {
	c := newBrainComputer()
	k := c.keeper(t, t.TempDir())
	k.followBrain(context.Background())
	c.version = "2.1.358"
	for range 23 {
		k.followBrain(context.Background())
		c.now = c.now.Add(time.Hour)
		c.brain.RestingSince = c.now.Add(-time.Minute)
	}
	c.movedNow(t, false, "before the day is over")
	c.now, c.brain.RestingSince = c.now.Add(2*time.Hour), time.Time{}
	k.followBrain(context.Background())
	c.movedNow(t, false, "under a turn")
	c.brain.RestingSince = c.now
	k.followBrain(context.Background())
	c.movedNow(t, true, "between two turns")
}

func TestBrainIsNotMovedToAVersionThatDoesNotGoOn(t *testing.T) {
	c := newBrainComputer()
	k := c.keeper(t, t.TempDir())
	k.followBrain(context.Background())
	c.version, c.checked = "2.1.358", errors.New("Mewla does not find the turn in its conversation")
	c.now = c.now.Add(brainRest)
	seen := diag.Last()
	for range 3 {
		k.followBrain(context.Background())
	}
	c.movedNow(t, false, "to a version that was refused")
	if events, _ := diag.After(seen); len(events) != 1 || c.checks != 1 {
		t.Fatalf("%d checks, Watch heard %+v", c.checks, events)
	}
	// Late is no verdict: tried again the next day. A newer one is tried at once.
	c.version, c.checked = "2.1.359", errCheckLate
	for range 3 {
		k.followBrain(context.Background())
	}
	c.now, c.checked = c.now.Add(passEvery), nil
	k.followBrain(context.Background())
	c.movedNow(t, true, "the day after")
	if c.checks != 3 {
		t.Fatalf("%d checks", c.checks)
	}
}

// An executable replaced before our first observation cannot prove which
// version the running Session started on.
func TestABrainFromBeforeDoesNotMoveWithoutItsSource(t *testing.T) {
	program := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(program, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, started := range map[string]time.Duration{"since before": -time.Hour, "since after": time.Hour} {
		c := newBrainComputer()
		c.brain.Image = program
		c.brain.Command, c.brain.StartedAt = program+" --resume x", c.now.Add(started)
		c.now = c.now.Add(2 * time.Hour)
		c.brain.RestingSince = c.now.Add(-brainRest)
		c.keeper(t, t.TempDir()).followBrain(context.Background())
		c.movedNow(t, false, name)
		if c.checks != 0 {
			t.Fatal("tried an unknown source against itself")
		}
	}
}

// Brain's own pi ends before its package is replaced, and starts after it.
func TestBrainsOwnPiGivesWayToTheInstall(t *testing.T) {
	c := &computer{t: t, installed: "1.8.0", latest: "1.11.0"}
	k := c.keeper(t.TempDir())
	now := time.Now()
	brain := Brain{Session: "b1", Agent: k.id, RestingSince: now.Add(-2 * brainRest), Resumable: true}
	var mu sync.Mutex
	screens := []string{"b1"}
	order := make(chan string, 4)
	k.opts.Brain = func() (Brain, bool) { return brain, true }
	k.opts.MoveBrain = func(session, _ string) {
		mu.Lock()
		screens = slices.DeleteFunc(screens, func(s string) bool { return s == session })
		mu.Unlock()
		order <- "ended"
		k.Launching()
		order <- "started on " + c.installed
	}
	k.outside = func(_ agentcopy.Copy, _ bool, brain string) hold {
		mu.Lock()
		defer mu.Unlock()
		for _, session := range screens {
			if session != brain {
				return open
			}
		}
		return free
	}
	k.check = func(context.Context, trial) (verdict, error) { return verdict{Version: c.latest, Resumes: true}, nil }

	screens = append(screens, "w1") // a Worker's, open
	k.Pass(context.Background())
	if got := k.status(); !got.Waiting || !got.Open || c.installed != "1.8.0" {
		t.Fatalf("replaced under an open one: %+v", got)
	}
	screens = []string{"b1"}
	k.Pass(context.Background())
	if a, b := <-order, <-order; c.installed != "1.11.0" || a != "ended" || b != "started on 1.11.0" {
		t.Fatalf("%s, %s; installed %s", a, b, c.installed)
	}
	brain.Session = "b2"
	k.followBrain(context.Background())
	if note := k.rec.Brain; note == nil || note.Version != "1.11.0" || note.Session != "b2" {
		t.Fatalf("noted %+v", note)
	}
}

// A move that is declined leaves everything as it was, for the next look.
func TestAnUpdateThatBrainDidNotMakeWayForComesLater(t *testing.T) {
	c := &computer{t: t, installed: "1.8.0", latest: "1.11.0"}
	k := c.keeper(t.TempDir())
	brain := Brain{Session: "b1", Agent: k.id, RestingSince: time.Now().Add(-2 * brainRest), Resumable: true}
	var mu sync.Mutex
	open_, declines, moves := true, true, 0
	k.opts.Brain = func() (Brain, bool) { return brain, true }
	k.opts.MoveBrain = func(string, string) {
		mu.Lock()
		defer mu.Unlock()
		moves++
		open_ = declines
	}
	k.outside = func(_ agentcopy.Copy, _ bool, session string) hold {
		mu.Lock()
		defer mu.Unlock()
		if open_ && session != "b1" {
			return open
		}
		return free
	}
	k.check = func(context.Context, trial) (verdict, error) { return verdict{Version: c.latest, Resumes: true}, nil }
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond) // brainEnd is longer
	defer cancel()
	r := record{Version: "1.8.0", Proof: &checkProof{Resumes: true, Version: "1.11.0", From: "1.8.0", Digest: "fixture"}}
	if k.brainEnds(ctx, agentcopy.Copy{}, "1.11.0", &r) || moves != 1 {
		t.Fatalf("goes ahead under an open one after %d moves", moves)
	}
	if r.Brain != nil || r.Proof == nil || !r.Proof.Resumes || r.Proof.Version != "1.11.0" {
		t.Fatalf("noted %+v", r)
	}
	r.Waiting = true
	_ = k.keepRecord(r)
	for range 3 {
		k.followBrain(context.Background())
	}
	if moves != 1 || k.rec.Proof == nil || !k.rec.Proof.Resumes || k.rec.Proof.Version != "1.11.0" {
		t.Fatalf("%d moves to the version it runs, noted %+v", moves, k.rec)
	}
	mu.Lock()
	declines = false
	mu.Unlock()
	if !k.due() {
		t.Fatal("not due")
	}
	k.look(context.Background())
	if c.installed != "1.11.0" {
		t.Fatalf("still %s: %+v", c.installed, k.status())
	}
}

func TestBrainsPiIsNotEndedWithoutProofOfResume(t *testing.T) {
	k := New(Options{StateDir: t.TempDir()}).agent("pi")
	k.opts.Brain = func() (Brain, bool) {
		return Brain{Session: "b1", Agent: "pi", RestingSince: time.Now().Add(-2 * brainRest), Resumable: true}, true
	}
	moved := make(chan struct{}, 1)
	k.opts.MoveBrain = func(string, string) { moved <- struct{}{} }
	k.outside = func(agentcopy.Copy, bool, string) hold { return open }
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if k.brainEnds(ctx, agentcopy.Copy{}, "1.12.0", &record{Proof: &checkProof{Version: "1.11.0", Resumes: true}}) || ctx.Err() != nil || len(moved) != 0 {
		t.Fatal("tried to end Brain's pi without proof that this version can resume")
	}
}

func TestClaudeBrainNeedsProofFromItsOwnVersion(t *testing.T) {
	c := newBrainComputer()
	k := c.keeper(t, t.TempDir())
	k.followBrain(context.Background())
	c.version = "2.1.358"
	c.now = c.now.Add(2 * brainRest)
	k.older = func(string) string { return "" }
	k.rec.Copy = agentcopy.Copy{Program: "/x/claude"}
	k.rec.Proof = &checkProof{Place: k.rec.Copy, Resumes: true, Version: c.version, From: "2.1.354", Digest: "/x/claude@" + c.version}
	k.followBrain(context.Background())
	c.movedNow(t, false, "resume was tried against a different version")
	if c.checks != 0 {
		t.Fatal("tried new against new")
	}
	k.rec.Proof = &checkProof{Resumes: true, Place: agentcopy.Copy{Program: "/other/claude"}, Version: c.version, From: "2.1.351", Digest: "/x/claude@" + c.version}
	k.rec.Copy = agentcopy.Copy{Program: "/other/claude"}
	k.followBrain(context.Background())
	c.movedNow(t, false, "proof came from a different install")
	k.rec.Copy = agentcopy.Copy{Program: "/x/claude"}
	k.rec.Proof.Place = k.rec.Copy
	k.followBrain(context.Background())
	c.movedNow(t, true, "resume previously proved")
}

func TestClaudeBrainUnknownSourceIgnoresAllTrialPairs(t *testing.T) {
	c := newBrainComputer()
	c.brain.Image = ""
	c.brain.ProcessID = 100
	c.brain.RestingSince = c.now.Add(-2 * brainRest)
	k := c.keeper(t, t.TempDir())
	k.rec.Copy = agentcopy.Copy{Program: "/x/claude"}
	k.rec.Proof = &checkProof{Place: k.rec.Copy, Resumes: true, Version: c.version, From: "2.1.350", Digest: "/x/claude@" + c.version}
	k.followBrain(context.Background())
	if k.rec.Brain == nil || k.rec.Brain.Version != "" || c.checks != 0 {
		t.Fatal(k.rec)
	}
	c.movedNow(t, false, "unknown source")
}

func TestClaudeBrainRejectsTheWrongPreviousFile(t *testing.T) {
	c := newBrainComputer()
	k := c.keeper(t, t.TempDir())
	k.followBrain(context.Background())
	c.now = c.now.Add(2 * brainRest)
	c.version = "2.1.358"
	k.older = func(string) string { return "/x/previous/2.1.349" }
	k.followBrain(context.Background())
	if c.checks != 0 {
		t.Fatal("tried an unrelated old program")
	}
	c.movedNow(t, false, "unrelated version")
}

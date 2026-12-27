package agentupkeep

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/work"
)

// Brain's own Session lives for weeks, so no update reaches it. When its agent
// has a new version, by Mewla or by itself (Claude Code), the Session is
// started again in the same conversation, while it rests.

const (
	// brainRest is how long Brain has to have rested: a restart costs one
	// reading of the whole conversation that no cache holds, and after an hour
	// the next message costs that anyway.
	brainRest = time.Hour
	// brainWait is how long that is waited for. Then the next moment without a
	// turn is taken.
	brainWait = 24 * time.Hour
	// brainEnd bounds the wait for Brain's Session to have ended.
	brainEnd = 20 * time.Second
)

// Brain is Brain's own Session on this computer.
type Brain struct {
	Session string
	// Agent is the agent it runs on, and Command what started it.
	Agent, Command string
	StartedAt      time.Time
	// Image is the running Claude executable, when its identity can be proven.
	Image     string
	ProcessID int
	// RestingSince is since when nothing runs in it, zero while something does.
	RestingSince time.Time
	// Resumable: its conversation is known and its agent can go on with it.
	Resumable bool
}

// brainNote is what is kept of Brain's Session.
type brainNote struct {
	ProcessID int       `json:"pid,omitempty"`
	StartedAt time.Time `json:"started_at,omitzero"`
	Session   string    `json:"session"`
	// Version is what it was started with, "" for one that is older than its
	// program and than this note.
	Version string `json:"version,omitempty"`
	// Behind is since when its agent has another version.
	Behind time.Time `json:"behind,omitzero"`
	// Goes is the version that goes on with a conversation of this one.
	Goes  string      `json:"goes,omitempty"`
	Proof *checkProof `json:"proof,omitempty"`
	// Refused is a version it is not moved to, RetryAt when one that could not
	// be tried is tried again.
	Refused string    `json:"refused,omitempty"`
	RetryAt time.Time `json:"retry_at,omitzero"`
}

// brain is Brain's own Session when this is its agent.
func (k *keeper) brain() (Brain, bool) {
	// agy can prove its protocol without a sign-in, never a continuation.
	if k.id == "agy" || k.opts.Brain == nil || k.opts.MoveBrain == nil {
		return Brain{}, false
	}
	brain, ok := k.opts.Brain()
	return brain, ok && brain.Agent == k.id && brain.Session != ""
}

// movable reports whether Brain's Session may be started again now.
func (b Brain) movable(now, behind time.Time) bool {
	if !b.Resumable || b.RestingSince.IsZero() {
		return false
	}
	return now.Sub(b.RestingSince) >= brainRest || (!behind.IsZero() && now.Sub(behind) >= brainWait)
}

// restingBrain is Brain's own Session if it may be started again now, else "".
func (k *keeper) restingBrain() string {
	brain, ok := k.brain()
	if !ok {
		return ""
	}
	k.mu.Lock()
	var behind time.Time
	if note := k.rec.Brain; note != nil && note.Session == brain.Session {
		behind = note.Behind
	} else if k.rec.Waiting {
		behind = k.rec.CheckedAt
	}
	k.mu.Unlock()
	if !brain.movable(k.now(), behind) {
		return ""
	}
	return brain.Session
}

// brainEnds ends Brain's Session before an install that an open one does not
// outlive. Its start waits for the end of the install (Launching).
func (k *keeper) brainEnds(ctx context.Context, copy agentcopy.Copy, version string, r *record) bool {
	if k.outside == nil || k.outside(copy, r.Proof != nil && r.Proof.Closed, "") != open {
		return true
	}
	session := k.restingBrain()
	if session == "" || r.Proof == nil || !r.Proof.Resumes || !samePlace(r.Proof.Place, copy) || r.Proof.From != r.Version || r.Proof.Version != version || copy.Unconfirmed {
		return false
	}
	k.move(session, version)
	ctx, cancel := context.WithTimeout(ctx, brainEnd)
	defer cancel()
	for k.outside(copy, r.Proof != nil && r.Proof.Closed, "") == open {
		if pause(ctx, 200*time.Millisecond) != nil {
			return false
		}
	}
	return true
}

// move asks for Brain's Session to be started again. It may be declined, when
// Brain is at work by then, or fail: Brain is on the new version once its new
// Session is seen (followBrain).
func (k *keeper) move(session, version string) {
	logger.Info("starting Brain again on the new "+k.name, slog.String("version", version))
	go k.opts.MoveBrain(session, k.name+" is updated to "+version)
}

// followBrain moves Brain's Session to the version that a new one would run.
func (k *keeper) followBrain(ctx context.Context) {
	brain, ok := k.brain()
	if !ok {
		return
	}
	k.passMu.Lock()
	defer k.passMu.Unlock()
	copy, err := k.resolve(k.command())
	if err != nil || copy.Unconfirmed {
		return
	}
	path := k.path()
	version, err := k.version(ctx, copy.Program, personEnv(path, filepath.Dir(copy.Program)))
	if err != nil {
		return
	}
	k.mu.Lock()
	r := k.rec
	k.mu.Unlock()
	if r.Installing != nil || r.Skipped == version {
		return
	}
	note := brainNote{Session: brain.Session, Version: version, ProcessID: brain.ProcessID, StartedAt: brain.StartedAt}
	if r.Brain != nil && r.Brain.Session == brain.Session && r.Brain.ProcessID == brain.ProcessID && r.Brain.StartedAt.Equal(brain.StartedAt) && !(k.id == "claude" && r.Brain.Version == "" && brain.Image != "") {
		note = *r.Brain
	} else if k.id == "claude" {
		note.Version = ""
		if brain.Image != "" && !work.ProgramUpdatedBetween(brain.Image, brain.StartedAt, k.now()) {
			if actual, err := k.version(ctx, brain.Image, personEnv(path, filepath.Dir(brain.Image))); err == nil && stable(actual) {
				note.Version = actual
			}
		}
	} else if work.ProgramUpdatedBetween(brain.Command, brain.StartedAt, k.now()) {
		note.Version = ""
	}
	defer func() {
		if r.Brain == nil || *r.Brain != note {
			r.Brain = &note
			_ = k.keepRecord(r)
		}
	}()
	if k.id == "claude" && note.Version == "" {
		// A trial from the previous on-disk version does not establish
		// what a Session already running at first observation can read.
		return
	}
	if note.Version == version {
		note.Behind = time.Time{}
		return
	}
	now := k.now()
	if note.Behind.IsZero() {
		note.Behind = now
	}
	if note.Refused == version || now.Before(note.RetryAt) || !brain.movable(now, note.Behind) {
		return
	}
	target, err := k.identify(copy.Program)
	if err != nil {
		return
	}
	proven := r.Proof.matches(copy, version, target) && r.Proof.Resumes && r.Proof.From == note.Version
	if !note.Proof.matches(copy, version, target) || note.Proof.From != note.Version {
		note.Goes, note.Proof = "", nil
	}
	if !proven && note.Goes != version {
		if !k.resumes(ctx, copy, path, version, &note) {
			return
		}
		note.Proof = &checkProof{Place: copy, Version: version, Digest: target, From: note.Version}
	}
	if after, err := k.identify(copy.Program); err != nil || after != target {
		note.Goes, note.Proof = "", nil
		return
	}
	if current, err := k.resolve(k.command()); err != nil || current != copy {
		return
	}
	if current, err := k.version(ctx, copy.Program, personEnv(path, filepath.Dir(copy.Program))); err != nil || current != version {
		return
	}
	// The trial takes a while: Brain may be at work by now.
	if again, ok := k.brain(); !ok || again.Session != brain.Session || again.ProcessID != brain.ProcessID || !again.StartedAt.Equal(brain.StartedAt) || !again.movable(k.now(), note.Behind) {
		return
	}
	k.move(brain.Session, version)
}

// resumes tries whether the installed version goes on with a conversation of
// the one Brain runs on.
func (k *keeper) resumes(ctx context.Context, copy agentcopy.Copy, path, version string, note *brainNote) bool {
	old := copy.Program
	if k.older != nil {
		old = k.older(note.Version)
		if old == "" {
			// Trying the new version against itself cannot establish whether
			// it can read a conversation written by a now-missing release.
			return false
		}
	}
	if k.id == "claude" {
		if actual, err := k.version(ctx, old, personEnv(path, filepath.Dir(old))); err != nil || actual != note.Version {
			return false
		}
	}
	dir, err := k.trialFolder()
	if err != nil {
		logger.Warn("no folder to try "+k.name+" in", applog.Err(err))
		return false
	}
	defer os.RemoveAll(dir)
	passed, err := k.check(ctx, trial{Program: copy.Program, Old: old, Dir: dir, PATH: path})
	if ctx.Err() != nil {
		return false
	}
	switch {
	case err == nil && passed.Resumes && passed.Version == version:
		note.Goes = version
		return true
	case err == nil || errors.Is(err, errCheckLate):
		note.RetryAt = k.now().Add(passEvery)
		logger.Warn("Brain stays on the "+k.name+" it runs, the new one was not checked", applog.Err(err), slog.String("version", version))
	default:
		note.Refused = version
		k.report(k.id+" "+version, "Brain stays on the "+k.name+" it runs, it would not go on with its conversation in "+version, err)
	}
	return false
}

// claudeOlder: Claude Code keeps a few versions as files of their own.
func claudeOlder(version string) string {
	if !stable(version) {
		return ""
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(homeDir(), ".local", "share")
	}
	program := filepath.Join(data, "claude", "versions", version)
	if info, err := os.Stat(program); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return program
}

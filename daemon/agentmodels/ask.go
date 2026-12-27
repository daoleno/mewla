// Package agentmodels answers what an agent offers: the models it lists and
// the reasoning levels it takes, as the copy of it that runs on this computer
// says itself. Mewla keeps no list of its own: models and levels are the
// agent's facts, a new release brings new ones, and a table here would refuse
// what the agent takes (12-24: "persistent" on GPT-6.3-Astra).
//
// An answer is kept per version of the program (the path, size and
// modification time of the file that runs, also behind a version manager's
// shim or a symlink) and for a while at most, so an update brings the new list
// by itself. When the agent cannot be asked, the answer is "not known", and
// the caller passes the person's word on for the agent to judge.
package agentmodels

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/hostdeps"
	"github.com/daoleno/mewla/daemon/logonce"
	"github.com/daoleno/mewla/daemon/procspawn"
)

const (
	askTimeout = 10 * time.Second
	// answerAge bounds how long an answer is used although the program looks
	// unchanged: a wrapper of the person's is the same file for every version.
	answerAge = time.Hour
	// failureAge is how long a program that did not answer is left alone.
	failureAge = 5 * time.Minute
	// refusalAge: a level is refused only on an answer this fresh.
	refusalAge = time.Minute
)

type answer struct {
	raw []byte
	err error
	at  time.Time
}

type asked struct {
	mu    sync.Mutex
	last  answer
	notes logonce.Log
}

var (
	answersMu sync.Mutex
	answers   = map[string]*asked{}
	now       = time.Now
)

const (
	// copyAge is how long a program's copy, or that there is none, is taken for
	// the same: behind a version manager's shim, finding it starts a process,
	// and one page asks many times.
	copyAge = 5 * time.Second
	// slowLookup: a lookup that took this long met a version manager that does
	// not answer. What it found, or that it found nothing, stands as long as a
	// program that does not answer is left alone.
	slowLookup = 2 * time.Second
)

type lookup struct {
	mu         sync.Mutex
	found      agentcopy.Copy
	err        error
	until      time.Time
	notes      logonce.Log
	file       os.FileInfo
	generation uint64
}

var (
	nextGeneration atomic.Uint64
	lookupsMu      sync.Mutex
	lookups        = map[string]*lookup{} // by program and PATH
	resolveCopy    = agentcopy.Resolve
)

// Resolve finds the program a launch starts ("claude", "/opt/codex/bin/codex"),
// the copy a Session runs and behind a shim the one it starts, and the
// identity of the file it really is. While an update installs it, there may be
// none for a few seconds.
func Resolve(program string) (path, identity string, err error) {
	program = strings.TrimSpace(program)
	key := program + "\x00" + os.Getenv("PATH")
	if !strings.ContainsAny(program, "/\\") {
		key += "\x00" + strings.Join(hostdeps.LoginShellPathDirs(), "\x00")
	}
	lookupsMu.Lock()
	entry := lookups[key]
	if entry == nil {
		entry = &lookup{}
		lookups[key] = entry
	}
	lookupsMu.Unlock()

	// One lookup at a time for one program; callers that wait get its answer.
	entry.mu.Lock()
	defer entry.mu.Unlock()
	// A native update can move the launcher's link while keeping the old
	// version on disk. Stat the command that will actually be executed.
	info, gone := os.Stat(entry.found.Program)
	if !now().Before(entry.until) || entry.err == nil && (gone != nil || !os.SameFile(entry.file, info)) {
		entry.find(program)
		info, gone = os.Stat(entry.found.Program)
	}
	if entry.err != nil {
		return "", "", entry.err
	}
	if gone != nil {
		return "", "", gone
	}
	if !os.SameFile(entry.file, info) {
		entry.file, entry.generation = info, nextGeneration.Add(1)
	}
	return entry.found.Program, fmt.Sprintf("%s|%d|%d|%d", entry.found.Real, info.Size(), info.ModTime().UnixNano(), entry.generation), nil
}

// find looks for program's copy and says how long the answer stands. An agent
// that is not installed is no fault and not logged; a lookup that hangs is,
// once.
func (l *lookup) find(program string) {
	started := now()
	l.found, l.err = resolveCopy(program)
	ended := now()
	if ended.Sub(started) < slowLookup {
		l.until = ended.Add(copyAge)
		l.notes.Note("agentmodels.lookup", nil)
		return
	}
	l.until = ended.Add(failureAge)
	slow := fmt.Errorf("finding %s took over %s (does its version manager answer?); not looked for again for %s", program, slowLookup, failureAge)
	if l.err != nil {
		l.err = fmt.Errorf("%w: %w", slow, l.err)
		slow = l.err
	}
	l.notes.Note("agentmodels.lookup", slow)
}

// Forget drops what the agents answered: one of them was updated, and its files
// need not show it (npm dates every version's alike).
func Forget() {
	lookupsMu.Lock()
	lookups = map[string]*lookup{}
	lookupsMu.Unlock()
	answersMu.Lock()
	defer answersMu.Unlock()
	answers = map[string]*asked{}
}

// Ask runs one of program's own informational commands and returns what it
// printed, from memory while the program is the same. A program that is there
// and does not answer, or prints nothing, is an error, logged once per cause.
func Ask(program string, args ...string) ([]byte, error) {
	return ask(answerAge, program, args...)
}

func ask(maxAge time.Duration, program string, args ...string) ([]byte, error) {
	path, identity, err := Resolve(program)
	if err != nil {
		return nil, err
	}
	key := identity + "\x00" + strings.Join(args, "\x00")
	answersMu.Lock()
	entry := answers[key]
	if entry == nil {
		entry = &asked{}
		answers[key] = entry
	}
	answersMu.Unlock()

	// One run at a time for one question; callers that wait get its answer.
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if !entry.last.at.IsZero() {
		age := maxAge
		if entry.last.err != nil {
			age = failureAge
		}
		if now().Sub(entry.last.at) < age {
			return entry.last.raw, entry.last.err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), askTimeout)
	defer cancel()
	cmd := procspawn.CommandContext(ctx, "agent models", path, args...)
	cmd.Env = os.Environ()
	// A child that keeps the pipe must not hold the answer.
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	raw := stdout.Bytes()
	if len(args) == 1 && args[0] == "--help" {
		// Some programs print their help as an error (agy).
		if all := append(raw, stderr.Bytes()...); err == nil || listsOptions(string(all)) {
			raw, err = all, nil
		}
	}
	switch reason, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n"); {
	case ctx.Err() != nil:
		err = fmt.Errorf("no answer within %s", askTimeout)
	case err != nil && reason != "":
		err = fmt.Errorf("%w: %.200s", err, reason)
	case err == nil && len(bytes.TrimSpace(raw)) == 0:
		err = errors.New("it printed nothing")
	}
	if err != nil {
		raw, err = nil, fmt.Errorf("%s %s: %w", path, strings.Join(args, " "), err)
	}
	entry.notes.Note("agentmodels.ask", err)
	entry.last = answer{raw: raw, err: err, at: now()}
	return raw, err
}

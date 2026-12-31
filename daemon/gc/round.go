package gc

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// A round looks at what the t/ sweep does not: the git worktrees Workers left
// under the state root (worktree.go) and the build folders in the shared
// cache (build.go). Every one that stays says why in one line, kept in
// gc/round.json for mewla gc status and mewla gc why.

// RoundEvery is how often a round runs. A worktree waits a day before it is
// taken, so an hourly look would only cost reads.
const RoundEvery = 6 * time.Hour

// roundLimit bounds one round. What it did not reach comes first next time.
const roundLimit = 30 * time.Minute

// NotLooked is the reason of a tree the round had no time for.
const NotLooked = "not looked at yet"

// Verdict is what a round says of one worktree or build folder.
type Verdict struct {
	Path string `json:"path"`
	// Takes says every condition holds: it goes (Plan), or went (Collect).
	Takes bool `json:"takes"`
	// Why is why it stays, or what makes it go, in one plain line.
	Why   string `json:"why"`
	Bytes int64  `json:"bytes,omitempty"` // when it was measured
}

// Round is one look at the worktrees and the build folders.
type Round struct {
	At        time.Time `json:"at"`
	Worktrees []Verdict `json:"worktrees"`
	Builds    []Verdict `json:"builds"`
}

// SessionPlace is a live Session, or one that can be resumed, and where it
// works.
type SessionPlace struct {
	ID, Name, Cwd string
	// Brain marks Brain's own host. It never ends, so a worktree it once made
	// is not held for that alone.
	Brain bool
}

// Look is what a round reads. Sessions and Holders return an error when they
// cannot tell; then nothing is taken.
type Look struct {
	Root     string // the state root
	Home     string // where the person's services are defined
	Sessions func() ([]SessionPlace, error)
	Holders  func() (Usage, error) // ReadHolders when nil
	Now      func() time.Time      // time.Now when nil
}

func (l Look) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

func (l Look) holders() (Usage, error) {
	if l.Holders != nil {
		return l.Holders()
	}
	return ReadHolders()
}

func (l Look) sessions() ([]SessionPlace, error) {
	if l.Sessions == nil {
		return nil, errors.New("no daemon to ask")
	}
	return l.Sessions()
}

func roundPath(stateRoot string) string { return filepath.Join(stateRoot, "gc", "round.json") }

// LastRound is what the last round said, false when none ran yet.
func LastRound(stateRoot string) (Round, bool) {
	var r Round
	raw, err := os.ReadFile(roundPath(stateRoot))
	if err != nil || json.Unmarshal(raw, &r) != nil {
		return Round{}, false
	}
	return r, true
}

// RoundDue reports whether the next round is due. The time is on disk, so a
// daemon that restarts often does not look more often.
func RoundDue(stateRoot string, now time.Time) bool {
	last, ok := LastRound(stateRoot)
	return !ok || now.Sub(last.At) >= RoundEvery || last.At.After(now)
}

// Plan says what a round would take now, and why it leaves the rest. It
// changes nothing.
func Plan(ctx context.Context, l Look) (Round, error) { return runRound(ctx, l, false) }

// Collect runs a round: worktrees go to the trash, build folders over their
// limit are cleared.
func Collect(ctx context.Context, l Look) (Round, error) { return runRound(ctx, l, true) }

func runRound(ctx context.Context, l Look, take bool) (Round, error) {
	ctx, cancel := context.WithTimeout(ctx, roundLimit)
	defer cancel()
	l.Root = resolved(l.Root)
	r := Round{At: l.now().UTC()}
	var errs []error
	var err error
	// The build folders first: they are few, and the trees can use up the time.
	if r.Builds, err = buildRound(l, take); err != nil {
		errs = append(errs, err)
	}
	if r.Worktrees, err = worktreeRound(ctx, l, take); err != nil {
		errs = append(errs, err)
	}
	for _, list := range [][]Verdict{r.Worktrees, r.Builds} {
		sort.Slice(list, func(a, b int) bool { return list[a].Path < list[b].Path })
	}
	if take {
		raw, err := json.MarshalIndent(r, "", "  ")
		if err == nil {
			if err = os.MkdirAll(filepath.Dir(roundPath(l.Root)), 0o700); err == nil {
				err = atomicfile.Write(roundPath(l.Root), append(raw, '\n'), 0o600)
			}
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return r, errors.Join(errs...)
}

package feed

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/atomicfile"
)

// unfinishedGood is how long a round that was not finished may be gone on
// with: what was new a day ago still is, after that it is looked for again.
const unfinishedGood = 24 * time.Hour

// unfinished is a round being made: what its steps brought and what they cost.
// It is kept after each step that was paid for, so that a daemon that stops, or
// a step that fails, does not have the ones before it asked again.
type unfinished struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
	// Guide is the feed.md the topics were chosen with.
	Guide string `json:"guide,omitempty"`
	Small bool   `json:"small,omitempty"`
	Cost  Cost   `json:"cost"`
	// Out is how many questions were put and have not come back.
	Out int `json:"out,omitempty"`
	// Read is the reading until it is checked for private things; Plan the
	// topics that may go; Held those that may not.
	Read *reading `json:"read,omitempty"`
	Plan *plan    `json:"plan,omitempty"`
	Held []Held   `json:"held,omitempty"`
	// Searches are the round's topics by the search they go in.
	Searches []*search `json:"searches,omitempty"`
	// Cards are those made so far. Told are the headlines of the finds the
	// writer had, by page and day; Dropped are those that got no card.
	Cards   []Card            `json:"cards,omitempty"`
	Told    map[string]string `json:"told,omitempty"`
	Dropped []Drop            `json:"dropped,omitempty"`
	// From is the result this is made of, nil on a round of the feed's own;
	// Taken is it taken apart, and Failed says that it is for the chat.
	From   *From  `json:"from,omitempty"`
	Taken  *taken `json:"taken,omitempty"`
	Failed bool   `json:"failed,omitempty"`

	mu sync.Mutex
	// keep writes it down.
	keep func()
}

// search is one search of a round and the check of what it found.
type search struct {
	// Lines are its topics, Rules those of the reading they are from, Language
	// the one its cards are written in.
	Lines    []Line   `json:"lines"`
	Rules    []string `json:"rules,omitempty"`
	Language string   `json:"language,omitempty"`
	// Found: it looked, and Finds are what it brought; Checked: they are what
	// held of it, and Dropped the rest; Sourced: those told at second hand
	// went to their first source where it could be read.
	Found   bool   `json:"found,omitempty"`
	Checked bool   `json:"checked,omitempty"`
	Sourced bool   `json:"sourced,omitempty"`
	Finds   []Find `json:"finds,omitempty"`
	Dropped []Drop `json:"dropped,omitempty"`
	// Failed is why it did not finish, while the round goes on without it.
	Failed string `json:"failed,omitempty"`
}

// done has a step's outcome noted and kept.
func (u *unfinished) done(note func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	note()
	if u.keep != nil {
		u.keep()
	}
}

// topics is how many it looks for.
func (u *unfinished) topics() int {
	if u.Small {
		return smallTopics
	}
	return topicsRound
}

// stopped is for a round nobody makes any more: a question that was still out
// was paid for, and nobody knows how much.
func (u *unfinished) stopped() {
	u.Cost.Unpriced = u.Cost.Unpriced || u.Out > 0
	u.Out = 0
}

// stepFailure retains the cause for callers. Use the local stage to describe
// a failure without showing diagnostic text from the provider.
type stepFailure struct {
	step string
	error
}

func (e stepFailure) Unwrap() error { return e.error }

// ask puts a question, counts what it took, also when it failed, and reads its
// answer. That it is out is kept first: a daemon that is killed counts nothing.
func ask[T any](ctx context.Context, u *unfinished, step string, which AskFunc, system, prompt, schema string) (T, error) {
	var out T
	if err := ctx.Err(); err != nil {
		return out, err
	}
	u.done(func() { u.Out++ })
	raw, usage, err := which(ctx, system, prompt, schema)
	u.done(func() {
		u.Out--
		if err != nil && ctx.Err() != nil {
			// Stopped before it answered, it does not say all it took.
			u.Cost.Unpriced = true
			if usage.CostUSD == 0 && usage.OutputTokens == 0 {
				return
			}
		}
		u.Cost.add(step, usage)
	})
	if err != nil {
		return out, stepFailure{step, err}
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, stepFailure{step, errors.New("the answer cannot be read")}
	}
	return out, nil
}

func (s *Store) unfinishedPath() string { return filepath.Join(s.Dir, "round.json") }

// resultPath is where a result is kept while its cards are made, beside the
// round of the feed's own that may wait too.
func (s *Store) resultPath() string { return filepath.Join(s.Dir, "result.json") }

// readUnfinished is the round that was not finished; nil without one. One that
// cannot be read is of no use, and goes.
func (s *Store) readUnfinished() *unfinished { return s.readKept(s.unfinishedPath()) }

func (s *Store) readKept(path string) *unfinished {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var kept unfinished
	if err == nil {
		err = json.Unmarshal(raw, &kept)
	}
	if err != nil || kept.ID == "" {
		logger.Warn("the feed's unfinished round cannot be read and is made anew", applog.Err(err))
		_ = os.Remove(path)
		return nil
	}
	return &kept
}

func (s *Store) keepUnfinished(u *unfinished) error {
	raw, err := json.Marshal(u)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	path := s.unfinishedPath()
	if u.From != nil {
		path = s.resultPath()
	}
	return atomicfile.Write(path, raw, 0o600)
}

// dropUnfinished gives an unfinished round up. What it cost was paid all the same.
func (s *Store) dropUnfinished(at time.Time) error { return s.drop(s.unfinishedPath(), at) }

func (s *Store) drop(path string, at time.Time) error {
	kept := s.readKept(path)
	if kept == nil {
		return nil
	}
	kept.stopped()
	if err := s.change(func(all *state) error {
		// What of it is in the feed already stays, with what it all cost.
		if here := slices.IndexFunc(all.Rounds, func(round Round) bool { return round.ID == kept.ID }); here >= 0 {
			all.Rounds[here].Open, all.Rounds[here].Cost = false, kept.Cost
		} else {
			all.lose(kept.Cost, at)
		}
		return nil
	}); err != nil {
		return err
	}
	return os.Remove(path)
}

// lose keeps what was paid for a round that is not made.
func (s *state) lose(cost Cost, at time.Time) {
	if cost.USD > 0 || cost.Unpriced {
		s.Lost = append(s.Lost, Lost{At: at, USD: cost.USD, Unpriced: cost.Unpriced})
	}
}

// resume is the round to make: the unfinished one while it is of use, else a new one.
func (m *Maker) resume(kept state, guide string, small bool, now time.Time) (*unfinished, error) {
	u := m.Store.readUnfinished()
	if u != nil && slices.ContainsFunc(kept.Rounds, func(round Round) bool { return round.ID == u.ID && !round.Open }) {
		// It was finished and kept; only this was left behind.
		_ = os.Remove(m.Store.unfinishedPath())
		u = nil
	}
	if u != nil && (now.Sub(u.At) > unfinishedGood || u.Small != small) {
		if err := m.Store.dropUnfinished(now); err != nil {
			return nil, err
		}
		u = nil
	}
	if u != nil {
		u.stopped()
		// Before v0.5.41 a search did not say what it looks for: those are made anew.
		u.Searches = slices.DeleteFunc(u.Searches, func(s *search) bool { return len(s.Lines) == 0 })
	} else {
		u = &unfinished{ID: now.Format("20060102T150405.000Z"), At: now, Guide: guide, Small: small}
	}
	if u.Guide != guide && !slices.ContainsFunc(u.Searches, func(s *search) bool { return s.Found }) {
		// The topics were chosen with another feed.md, and
		// nothing was looked for yet: they are chosen again.
		u.Guide, u.Read, u.Plan, u.Held, u.Searches = guide, nil, nil, nil, nil
	}
	u.keep = func() {
		if err := m.Store.keepUnfinished(u); err != nil {
			logger.Error("the feed's round cannot be kept while it is made", applog.Err(err))
		}
	}
	return u, nil
}

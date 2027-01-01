package brain

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

// What sort of work a Work is, for Stats' "where did my time go" (owner,
// 12-06). The model reads each Work's title and brief once and names one kind;
// the person may correct it (SetWorkShown with ShownKind), and a kind the
// person set is never written again. No keyword table decides it.
//
// A Work the model gave no kind is not asked about again until the question
// changes (its title or brief): no answer is an answer. A call that failed
// waits longer each time in a row (ten minutes, doubling, at most
// idleRetryMax, kept over restarts), until one succeeds, the person writes to
// Brain or chooses its agent, or the provider answers again.

// WorkKinds are the kinds a Work can be, in the order Stats lists them when
// they tie.
var WorkKinds = []string{"build", "fix", "review", "research", "ops", "release", "design", "other"}

const (
	// kindJudgeEvery is how often Works without a kind are looked for; a new
	// Work waits at most this long for its kind.
	kindJudgeEvery = 10 * time.Minute
	// kindJudgeBatch Works are named in one question, kindJudgeBatches
	// questions a round: the first rounds name the Works of the last
	// kindJudgeSince, a few hundred, over an hour or so.
	kindJudgeBatch   = 40
	kindJudgeBatches = 3
	kindJudgeSince   = 45 * 24 * time.Hour
	kindJudgeTimeout = 3 * time.Minute
	kindBriefRunes   = 280
)

const kindInstructions = `You sort a person's delegated Works by the kind of work each one is, for their own statistics of where their time went.

Kinds:
- build: make something new or extend it (a feature, a page, an integration, a tool).
- fix: repair what is broken (a bug, a crash, a regression, a failing test or build).
- review: read and judge work already done (a code review, an audit, a verification pass).
- research: find out or compare (an investigation, a survey, a spike, an analysis, a question answered).
- ops: keep systems running (alerts, incidents, deploys of infrastructure, machines, accounts, credentials, cleanup).
- release: ship a version (release preparation, release gates, store submissions, publishing).
- design: decide how something looks or reads before it is built (mocks, specs, copy, naming).
- other: none of these.

Name exactly one kind per Work, from what the Work is for, not from the words in its title. Answer every id you are given.`

const kindSchema = `{"type":"object","additionalProperties":false,"properties":{"kinds":{"type":"array","items":{"type":"object","additionalProperties":false,"properties":{"id":{"type":"string"},"kind":{"type":"string","enum":["build","fix","review","research","ops","release","design","other"]}},"required":["id","kind"]}}},"required":["kinds"]}`

// RunKindJudge names the kind of Works that have none, every kindJudgeEvery,
// until ctx ends. It asks the progress judge's model; without one it does
// nothing.
func (s *Service) RunKindJudge(ctx context.Context) {
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		for range kindJudgeBatches {
			if named, err := s.judgeKinds(ctx); err != nil || named == 0 {
				if err != nil && !errors.Is(err, context.Canceled) {
					logger.Warn("Work kind judge failed", applog.Err(err))
				}
				break
			}
		}
		timer.Reset(kindJudgeEvery)
	}
}

// kindRetry holds the kind judge back after failed calls. Every batch takes
// the same route, so one count stands for all.
type kindRetry struct {
	mu    sync.Mutex
	retry judgeRetry
}

func (r *kindRetry) waiting(now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.retry.Failures > 0 && now.Sub(r.retry.At) < r.retry.wait()
}

func (r *kindRetry) failed(store *Store, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.retry.Failures, r.retry.At = r.retry.Failures+1, now
	store.saveJudgeRetry(kindsJudge, r.retry)
}

func (r *kindRetry) reset(store *Store) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.retry.Failures > 0 {
		r.retry = judgeRetry{}
		store.saveJudgeRetry(kindsJudge, r.retry)
	}
}

// judgeKinds names the kind of one batch of Works and reports how many.
func (s *Service) judgeKinds(ctx context.Context) (int, error) {
	s.progress.mu.Lock()
	ask := s.progress.ask
	s.progress.mu.Unlock()
	if ask == nil || s.kinds.waiting(s.nowUTC()) {
		return 0, nil
	}
	items, err := s.store.ListWork()
	if err != nil {
		return 0, err
	}
	batch := worksWithoutKind(items, s.nowUTC(), kindJudgeBatch)
	if len(batch) == 0 {
		return 0, nil
	}
	running := ctx
	ctx, cancel := context.WithTimeout(ctx, kindJudgeTimeout)
	defer cancel()
	raw, _, err := ask(ctx, kindInstructions, kindBrief(batch), kindSchema)
	var kinds map[string]string
	if err == nil {
		kinds, err = parseKinds(raw, batch)
	}
	if err == nil {
		unanswered := map[string]string{}
		for _, item := range batch {
			if kinds[item.ID] == "" {
				unanswered[item.ID] = kindQuestion(item)
			}
		}
		// An answer that cannot be saved would be asked for again, so it
		// waits like a failed call.
		err = s.store.applyWorkKinds(kinds, unanswered)
	}
	if err != nil {
		if running.Err() != nil {
			return 0, err // the daemon stopping is no failure of the model's
		}
		s.kinds.failed(s.store, s.nowUTC())
		return 0, err
	}
	s.kinds.reset(s.store)
	return len(kinds), nil
}

// worksWithoutKind lists the Works the judge has yet to name, newest first:
// those changed within kindJudgeSince that neither the judge nor the person
// gave a kind, and that were not already asked about as they read now.
func worksWithoutKind(items []Work, now time.Time, limit int) []Work {
	var out []Work
	for _, item := range items {
		if item.Shown != nil && (item.Shown.Kind != "" || slices.Contains(item.Shown.ByPerson, string(ShownKind))) {
			continue
		}
		if now.Sub(item.UpdatedAt) > kindJudgeSince {
			continue
		}
		if item.Shown != nil && item.Shown.KindAsked != "" && item.Shown.KindAsked == kindQuestion(item) {
			continue
		}
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func kindBrief(items []Work) string {
	var b strings.Builder
	b.WriteString("Works:\n")
	for _, item := range items {
		fmt.Fprintf(&b, "- id %s: %s\n", item.ID, kindText(item))
	}
	return b.String()
}

// kindText is what the judge reads of one Work.
func kindText(item Work) string {
	title := item.Title
	if item.Shown != nil && item.Shown.Title != "" {
		title = item.Shown.Title
	}
	brief := strings.Join(strings.Fields(PersonBrief(item.Objective)), " ")
	if runes := []rune(brief); len(runes) > kindBriefRunes {
		brief = string(runes[:kindBriefRunes]) + "…"
	}
	return strings.TrimSpace(title) + " — " + brief
}

// kindQuestion names the question asked about a Work (WorkShown.KindAsked).
func kindQuestion(item Work) string {
	sum := sha256.Sum256([]byte(kindText(item)))
	return fmt.Sprintf("%x", sum[:8])
}

// parseKinds reads the judge's answer, keeping a known kind for each id it
// was asked about.
func parseKinds(raw json.RawMessage, asked []Work) (map[string]string, error) {
	var answer struct {
		Kinds []struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		} `json:"kinds"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, fmt.Errorf("kind judge answer: %w", err)
	}
	if answer.Kinds == nil {
		return nil, errors.New("kind judge answer has no kinds")
	}
	wanted := map[string]bool{}
	for _, item := range asked {
		wanted[item.ID] = true
	}
	out := map[string]string{}
	for _, entry := range answer.Kinds {
		id, kind := strings.TrimSpace(entry.ID), strings.ToLower(strings.TrimSpace(entry.Kind))
		if wanted[id] && slices.Contains(WorkKinds, kind) {
			out[id] = kind
		}
	}
	return out, nil
}

// applyWorkKinds writes the judge's kinds, and the questions it gave no kind
// for, in one write, leaving a kind the person set alone. Kind is presentation
// state, read by Stats at its next refresh: nothing is broadcast.
func (s *Store) applyWorkKinds(kinds, unanswered map[string]string) error {
	if len(kinds) == 0 && len(unanswered) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		return err
	}
	changed := false
	write := func(id string, set func(*WorkShown)) {
		index := workIndex(database.BrainWork, id)
		if index < 0 || err != nil {
			return
		}
		item := &database.BrainWork[index]
		shown := WorkShown{}
		if item.Shown != nil {
			shown = *cloneWorkShown(item.Shown)
		}
		if slices.Contains(shown.ByPerson, string(ShownKind)) {
			return
		}
		kind, asked := shown.Kind, shown.KindAsked
		set(&shown)
		if shown.Kind == kind && shown.KindAsked == asked {
			return
		}
		if err = database.whole(id); err != nil {
			return
		}
		item.Shown = &shown
		changed = true
	}
	for id, kind := range kinds {
		write(id, func(shown *WorkShown) { shown.Kind, shown.KindAsked = kind, "" })
	}
	for id, question := range unanswered {
		write(id, func(shown *WorkShown) { shown.KindAsked = question })
	}
	if err != nil || !changed {
		return err
	}
	return s.persistPresentationLocked(database)
}

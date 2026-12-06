package brain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

// What sort of work a Work is, for Stats' "where did my time go" (owner,
// 12-06). The model reads each Work's title and brief once and names one kind;
// the person may correct it (SetWorkShown with ShownKind), and a kind the
// person set is never written again. No keyword table decides it.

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

// judgeKinds names the kind of one batch of Works and reports how many.
func (s *Service) judgeKinds(ctx context.Context) (int, error) {
	s.progress.mu.Lock()
	ask := s.progress.ask
	s.progress.mu.Unlock()
	if ask == nil {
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
	ctx, cancel := context.WithTimeout(ctx, kindJudgeTimeout)
	defer cancel()
	raw, _, err := ask(ctx, kindInstructions, kindBrief(batch), kindSchema)
	if err != nil {
		return 0, err
	}
	kinds, err := parseKinds(raw, batch)
	if err != nil {
		return 0, err
	}
	return len(kinds), s.store.applyWorkKinds(kinds)
}

// worksWithoutKind lists the Works the judge has yet to name, newest first:
// those changed within kindJudgeSince that neither the judge nor the person
// gave a kind.
func worksWithoutKind(items []Work, now time.Time, limit int) []Work {
	var out []Work
	for _, item := range items {
		if item.Shown != nil && (item.Shown.Kind != "" || slices.Contains(item.Shown.ByPerson, string(ShownKind))) {
			continue
		}
		if now.Sub(item.UpdatedAt) > kindJudgeSince {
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
		title := item.Title
		if item.Shown != nil && item.Shown.Title != "" {
			title = item.Shown.Title
		}
		brief := strings.Join(strings.Fields(PersonBrief(item.Objective)), " ")
		if runes := []rune(brief); len(runes) > kindBriefRunes {
			brief = string(runes[:kindBriefRunes]) + "…"
		}
		fmt.Fprintf(&b, "- id %s: %s — %s\n", item.ID, strings.TrimSpace(title), brief)
	}
	return b.String()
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

// applyWorkKinds writes the judge's kinds in one write, leaving a kind the
// person set alone. Kind is presentation state, read by Stats at its next
// refresh: nothing is broadcast.
func (s *Store) applyWorkKinds(kinds map[string]string) error {
	if len(kinds) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		return err
	}
	changed := false
	for id, kind := range kinds {
		index := workIndex(database.BrainWork, id)
		if index < 0 {
			continue
		}
		item := &database.BrainWork[index]
		shown := WorkShown{}
		if item.Shown != nil {
			shown = *cloneWorkShown(item.Shown)
		}
		if slices.Contains(shown.ByPerson, string(ShownKind)) || shown.Kind == kind {
			continue
		}
		shown.Kind = kind
		item.Shown = &shown
		changed = true
	}
	if !changed {
		return nil
	}
	return s.persistPresentationLocked(database)
}

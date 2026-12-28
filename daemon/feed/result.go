package feed

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

const takerSchema = `{"type":"object","additionalProperties":false,"required":["nothing_new","language","things"],"properties":{"nothing_new":{"type":"boolean"},"language":{"type":"string"},"things":{"type":"array","items":` +
	`{"type":"object","additionalProperties":false,"required":["headline","facts","url","talk","published"],"properties":{` +
	`"headline":{"type":"string"},"facts":{"type":"string"},"url":{"type":"string"},"talk":{"type":"string","description":"https address or empty"},"published":{"type":"string","description":"YYYY-MM-DD or empty"}}}}}}`

const (
	// resultGood is how long a result waits for a computer that was off. It is
	// less than daysKept, so that a round is there as long as its result is asked for.
	resultGood = 7 * 24 * time.Hour
	// resultRunes is how much of a result is read, resultThings how many cards it makes.
	resultRunes  = 40_000
	resultThings = 12
)

// Result is what one run of a scheduled action brought.
type Result struct {
	From
	// Task is what the person has done, in a line; Text the result, which
	// stays on this computer; At when it was finished.
	Task string
	Text string
	At   time.Time
}

// takeResults makes a round of each result the feed has not taken yet. One it
// can make nothing of, and any while the feed is off, goes to the chat: no
// result is lost.
func (m *Maker) takeResults(ctx context.Context, kept state, zone *time.Location) {
	if m.Results == nil {
		return
	}
	for _, result := range m.Results(m.now().Add(-resultGood)) {
		if kept.took(result.From) {
			continue
		}
		if !kept.Enabled {
			_ = m.toChat(result.From)
			continue
		}
		if m.takeResult(ctx, result, zone); ctx.Err() != nil {
			return
		}
	}
}

func (m *Maker) toChat(from From) error {
	err := m.ToChat(from)
	if err != nil {
		logger.Error("a result cannot be given to the chat", applog.Err(err))
	}
	return err
}

func (s state) took(from From) bool {
	return slices.ContainsFunc(s.Rounds, func(round Round) bool { return round.From != nil && round.From.Run == from.Run })
}

// takeResult makes a round of one result, or gives it to the chat.
func (m *Maker) takeResult(ctx context.Context, result Result, zone *time.Location) {
	making, done := m.begin(ctx)
	defer done()
	round, has, err := m.MakeOf(making, result, zone)
	if err != nil || !m.Store.Enabled() {
		m.Store.forget(round.Cards)
		if err := m.Store.lose(round.Cost, m.now()); err != nil {
			logger.Error("the feed cannot be kept", applog.Err(err))
		}
		if ctx.Err() != nil {
			// The daemon stops: the next one takes it.
			return
		}
		if err != nil {
			logger.Warn("the feed could not take a result", applog.Err(err), "usd", round.Cost.USD)
		}
		_ = m.toChat(result.From)
		return
	}
	if !has && m.toChat(result.From) != nil {
		return
	}
	logger.Info("the feed took a result", "cards", len(round.Cards), "dropped", len(round.Dropped), "usd", round.Cost.USD, "seconds", round.Cost.Seconds)
	// Also a round without cards is kept: it says what reading the result cost.
	if err := m.Store.Keep(round); err != nil {
		logger.Error("the feed cannot be kept", applog.Err(err))
	}
}

// MakeOf makes the round of a result and does not keep it. has says whether the
// feed answers for the result: it has cards, or there was nothing new to tell.
// Stopped before its end it is made from the start again.
func (m *Maker) MakeOf(ctx context.Context, result Result, zone *time.Location) (round Round, has bool, err error) {
	started := m.now()
	round = Round{ID: started.Format("20060102T150405.000Z"), MadeAt: started, From: &result.From, Cards: []Card{}}
	kept, err := m.Store.now()
	if err != nil {
		return round, false, err
	}
	u := &unfinished{ID: round.ID, At: started}
	defer func() {
		round.Cost = u.Cost
		round.Cost.Seconds = int(m.now().Sub(started).Seconds())
	}()
	text := []rune(result.Text)
	took, err := ask[struct {
		NothingNew bool   `json:"nothing_new"`
		Language   string `json:"language"`
		Things     []Find `json:"things"`
	}](ctx, u, "taking apart", m.Write, takerSystem,
		fmt.Sprintf("# The task\n%s\n%s\n\n# The result\n%s", tidy(result.Title), tidy(result.Task), string(text[:min(len(text), resultRunes)])), takerSchema)
	if err != nil {
		return round, false, fmt.Errorf("taking a result apart: %w", err)
	}
	if took.NothingNew && len(took.Things) == 0 {
		return round, true, nil
	}
	var finds []Find
	for _, find := range took.Things[:min(len(took.Things), resultThings)] {
		// Only what the agent itself gave is opened.
		if find.URL = strings.TrimSpace(find.URL); find.URL == "" || !strings.Contains(result.Text, find.URL) {
			round.drop(find, "its address is not in the result")
			continue
		}
		if !strings.Contains(result.Text, strings.TrimSpace(find.Talk)) {
			find.Talk = ""
		}
		find.Topic = 1
		finds = append(finds, find)
	}
	if zone == nil {
		zone = time.Local
	}
	today := started.In(zone)
	u.Plan = &plan{Language: took.Language}
	round.Lines = []Line{{Topic: result.Title, Because: "They have an agent bring it to them, so all of it was chosen for them: " + tidy(result.Task)}}
	u.Cost.Pages += len(finds)
	finds, dropped := m.open(ctx, finds, kept)
	if ctx.Err() != nil {
		return round, false, ctx.Err()
	}
	finds, not, err := m.check(ctx, u, finds, kept, today)
	round.Dropped = slices.Concat(round.Dropped, dropped, not)
	if err != nil {
		return round, false, fmt.Errorf("checking: %w", err)
	}
	if len(finds) > 0 {
		if err := m.write(ctx, u, &round, finds, kept, today); err != nil {
			return round, false, err
		}
	}
	// All of it was in the feed before: that is no loss.
	told := len(round.Dropped) > 0 && !slices.ContainsFunc(round.Dropped, func(drop Drop) bool { return drop.Why != shownBefore })
	return round, len(round.Cards) > 0 || told, nil
}

// Unread says whether the last result of an item waits in the feed unseen.
func (m *Maker) Unread(item string) bool {
	kept, err := m.Store.now()
	if err != nil || !kept.Enabled {
		return false
	}
	for _, round := range slices.Backward(kept.Rounds) {
		if round.From != nil && round.From.Item == item {
			return round.SeenAt == nil
		}
	}
	return false
}

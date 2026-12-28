package feed

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

const (
	// A night belongs to the day before it, as in calendar's passing notes: a day begins at four.
	dayBegins = 4 * time.Hour
	// usualDays is how many of the last days say when the person starts;
	// with fewer than leastDays of them it is usualElse.
	usualDays = 21
	leastDays = 3
	usualElse = 8 * time.Hour
	// lead is how long before that a round is made: it takes some minutes.
	lead = 30 * time.Minute
	// failedWait is how long after a round that failed another is tried, once
	// a day: a round that fails may have cost as much as one that does not.
	failedWait = time.Hour
	// emptyWait is how long after a round that found nothing the next goes on
	// from the same place.
	emptyWait = time.Hour
	roundTime = 15 * time.Minute
)

// dayOfFeed is the day a moment belongs to, as its midnight.
func dayOfFeed(at time.Time, zone *time.Location) time.Time {
	year, month, day := at.In(zone).Add(-dayBegins).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, zone)
}

// UsualStart is how long after midnight the person usually writes first: the
// middle one of their last days.
func UsualStart(wrote []time.Time, zone *time.Location, now time.Time) time.Duration {
	first := map[time.Time]time.Duration{}
	today := dayOfFeed(now, zone)
	for _, at := range wrote {
		day := dayOfFeed(at, zone)
		if !day.Before(today) || day.Before(today.AddDate(0, 0, -usualDays)) {
			continue
		}
		clock := at.In(zone).Sub(day)
		if had, ok := first[day]; !ok || clock < had {
			first[day] = clock
		}
	}
	if len(first) < leastDays {
		return usualElse
	}
	var starts []time.Duration
	for _, start := range first {
		starts = append(starts, start)
	}
	slices.Sort(starts)
	return starts[len(starts)/2]
}

// due says whether a round is to be made now: one that was asked for, or the
// day's own, before the person usually starts and not while they have not
// looked at the last one.
func (s state) due(now time.Time, zone *time.Location, usual func() time.Duration) bool {
	if !s.Enabled {
		return false
	}
	if s.Asked {
		return true
	}
	today := dayOfFeed(now, zone)
	failedToday := s.FailedAt != nil && !dayOfFeed(*s.FailedAt, zone).Before(today)
	if failedToday && (s.Failures > 1 || now.Sub(*s.FailedAt) < failedWait) {
		return false
	}
	for _, last := range slices.Backward(s.Rounds) {
		if last.Follows != "" || last.From != nil {
			// Made because they read, or because they have it made: that says
			// nothing of today's.
			continue
		}
		if last.SeenAt == nil || !dayOfFeed(last.MadeAt, zone).Before(today) {
			return false
		}
		break
	}
	return !now.Before(today.Add(max(usual()-lead, dayBegins)))
}

// Run makes rounds as they fall due, until ctx ends. wrote are the times the
// person lately wrote to their agent, zone where they are.
func (m *Maker) Run(ctx context.Context, every time.Duration, wrote func() []time.Time, zone func() *time.Location) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		m.look(ctx, wrote, zone())
		select {
		case <-ctx.Done():
			return
		case <-m.wake():
		case <-ticker.C:
		}
	}
}

func (m *Maker) look(ctx context.Context, wrote func() []time.Time, zone *time.Location) {
	kept, err := m.Store.now()
	if err != nil {
		logger.Error("the feed cannot be read", applog.Err(err))
		return
	}
	m.takeResults(ctx, kept, zone)
	if kept, err = m.Store.now(); err != nil {
		return
	}
	now := m.now()
	if !kept.due(now, zone, func() time.Duration { return UsualStart(wrote(), zone, now) }) {
		return
	}
	ctx, done := m.begin(ctx)
	defer done()
	round, err := m.Make(ctx, zone)
	if !m.Store.Enabled() {
		// Switched off meanwhile: what was made of it goes too.
		m.Store.forget(round.Cards)
		m.giveUp()
		return
	}
	if err != nil {
		m.Store.forget(round.Cards)
		if errors.Is(err, context.Canceled) {
			// The daemon stops: the next one goes on from the steps that are done.
			return
		}
		logger.Warn("the feed's round failed", applog.Err(err), "usd", round.Cost.USD, "seconds", round.Cost.Seconds)
		if err := m.Store.failed(err, m.now()); err != nil {
			logger.Error("the feed cannot be kept", applog.Err(err))
		}
		return
	}
	small := 0
	for _, card := range round.Cards {
		if card.Why == "" {
			small++
		}
	}
	logger.Info("the feed made a round", "cards", len(round.Cards), "small", small, "follows", round.Follows, "topics", len(round.Lines), "held", len(round.Held), "dropped", len(round.Dropped),
		"input", round.Cost.Input, "cache_write", round.Cost.CacheWrite, "cache_read", round.Cost.CacheRead, "output", round.Cost.Output,
		"usd", round.Cost.USD, "seconds", round.Cost.Seconds)
	if err := m.Store.Keep(round); err != nil {
		logger.Error("the feed cannot be kept", applog.Err(err))
	}
}

// begin has the feed being made, until done, or until it is switched off.
func (m *Maker) begin(ctx context.Context) (making context.Context, done func()) {
	making, cancel := context.WithTimeout(ctx, roundTime)
	m.mu.Lock()
	m.stop = cancel
	m.mu.Unlock()
	m.changed()
	return making, func() {
		cancel()
		m.mu.Lock()
		m.stop = nil
		m.mu.Unlock()
		m.changed()
	}
}

// Making says whether a round is being made now.
func (m *Maker) Making() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stop != nil
}

// giveUp drops the round that was not finished.
func (m *Maker) giveUp() {
	if err := m.Store.dropUnfinished(m.now()); err != nil {
		logger.Error("the feed's unfinished round cannot be dropped", applog.Err(err))
	}
}

// Set turns the feed on or off; off ends a round being made at once, and one
// that was not finished is not gone on with.
func (m *Maker) Set(on bool) error {
	if on && !m.Store.Enabled() && !m.Making() {
		m.giveUp()
	}
	if err := m.Store.SetEnabled(on); err != nil {
		return err
	}
	if !on {
		m.mu.Lock()
		making := m.stop != nil
		if making {
			m.stop()
		}
		m.mu.Unlock()
		if !making {
			m.giveUp()
		}
	}
	m.nudge()
	return nil
}

// More has the round made that goes on from after, whose end the person nears.
func (m *Maker) More(after string) error {
	if !m.Store.Enabled() {
		return ErrOff
	}
	if m.Making() {
		return nil
	}
	asked, err := m.Store.AskMore(after, m.now())
	if asked {
		m.nudge()
	}
	return err
}

// Again has a round made now, on top, seen or not.
func (m *Maker) Again() error {
	if !m.Store.Enabled() {
		return ErrOff
	}
	if err := m.Store.Ask(); err != nil {
		return err
	}
	m.nudge()
	return nil
}

func (m *Maker) wake() chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.woken == nil {
		m.woken = make(chan struct{}, 1)
	}
	return m.woken
}

func (m *Maker) nudge() {
	select {
	case m.wake() <- struct{}{}:
	default:
	}
}

func (m *Maker) changed() {
	if m.Changed != nil {
		m.Changed()
	}
}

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
	// usualDays is how many of the last days say when the person starts, all but
	// the earliest in earlyOf of them later than that; with fewer than leastDays
	// it is usualElse.
	usualDays = 21
	leastDays = 3
	earlyOf   = 10
	usualElse = 8 * time.Hour
	// lead is how long before that a round is made: it takes some minutes.
	lead = 30 * time.Minute
	// failedWait is how long after a round that failed another is tried, once
	// a day: a round that fails may have cost as much as one that does not.
	failedWait = time.Hour
	roundTime  = 15 * time.Minute

	// A small round is begun smallLead before its hour, or up to smallLate after
	// that when the computer slept, the round before unseen or just read; not
	// within smallApart of another, nor smallSeen after they first saw it.
	smallLead  = 20 * time.Minute
	smallLate  = 3 * time.Hour
	smallApart = 90 * time.Minute
	smallSeen  = 30 * time.Minute

	// hereKept is how old what is kept of their being there may grow.
	hereKept = 10 * time.Minute
)

// Morning is the day's own round, ready when the person usually starts; Noon
// and Evening are the small ones.
const (
	Morning = "morning"
	Noon    = "noon"
	Evening = "evening"
)

// Hours are when a round is made by itself, each of which can be turned off.
var Hours = []string{Morning, Noon, Evening}

// smallHours are the hours of the person's day a small round is ready before.
var smallHours = []struct {
	name string
	hour int
}{{Noon, 12}, {Evening, 18}}

func (s state) skips(hour string) bool { return slices.Contains(s.Skip, hour) }

// dayOfFeed is the day a moment belongs to, as its midnight.
func dayOfFeed(at time.Time, zone *time.Location) time.Time {
	year, month, day := at.In(zone).Add(-dayBegins).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, zone)
}

// UsualStart is how long after midnight the person writes first on nine days in
// ten, or later: what is made before it is there when they come.
func UsualStart(wrote []time.Time, zone *time.Location, now time.Time) time.Duration {
	first := firstOfDays(wrote, zone, now)
	if len(first) < leastDays {
		return usualElse
	}
	var starts []time.Duration
	for _, start := range first {
		starts = append(starts, start)
	}
	slices.Sort(starts)
	return starts[len(starts)/earlyOf]
}

// firstOfDays is when the person wrote first on each of the last days they did, but for today.
func firstOfDays(wrote []time.Time, zone *time.Location, now time.Time) map[time.Time]time.Duration {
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
	return first
}

// firstOne says whether a feed that is on by itself may make its one round:
// nobody opened it yet, so it is made once, whatever comes of it, for somebody
// who writes to their agent, so that there is something to go by. The next
// waits until they looked (state.Unopened). One is made ahead at all because
// the first cards take a minute and a half.
func (s state) firstOne(days int) bool {
	if s.Tried == nil {
		return days >= leastDays
	}
	return len(s.Rounds) > 0 && s.Rounds[len(s.Rounds)-1].Open
}

// due says whether a round is to be made now, and whether it is a small one:
// one that was asked for or is half made, the day's own before the person
// usually starts, or one of the two small ones after it. Whatever kind it is,
// after the last making of cards there is none until the person was there again:
// somebody who is away pays for nothing.
func (s state) due(now time.Time, zone *time.Location, usual func() time.Duration) (yes, small bool) {
	if !s.on() || s.Alone {
		return false, false
	}
	if s.Asked {
		return true, false
	}
	today := dayOfFeed(now, zone)
	failedToday := s.FailedAt != nil && !dayOfFeed(*s.FailedAt, zone).Before(today)
	if failedToday && (s.Failures > 1 || now.Sub(*s.FailedAt) < failedWait) {
		return false, false
	}
	for _, last := range slices.Backward(s.Rounds) {
		if last.Follows != "" || last.From != nil {
			// Made because they read, or because they have it made: that says
			// nothing of today's.
			continue
		}
		if last.Open {
			return true, last.Small
		}
		if last.SeenAt == nil {
			return false, false
		}
		day := dayOfFeed(last.MadeAt, zone)
		if !day.Before(today) || s.skips(Morning) {
			return s.smallAfter(last, now, today), true
		}
		if day.Before(today.AddDate(0, 0, -1)) {
			return true, false // they were away, and are back
		}
		break
	}
	if s.skips(Morning) {
		// None was ever made: the first small one of the day is the first.
		return s.smallAfter(Round{SeenAt: &time.Time{}}, now, today), true
	}
	return !now.Before(today.Add(max(usual()-lead, dayBegins))), false
}

// smallAfter says whether a small round follows the last one r now.
func (s state) smallAfter(r Round, now, today time.Time) bool {
	for _, small := range smallHours {
		if s.skips(small.name) {
			continue
		}
		from := time.Date(today.Year(), today.Month(), today.Day(), small.hour, 0, 0, 0, today.Location()).Add(-smallLead)
		if !now.Before(from) && now.Before(from.Add(smallLate)) && r.MadeAt.Before(from.Add(-smallApart)) && now.Sub(*r.SeenAt) >= smallSeen {
			return true
		}
	}
	return false
}

// Here notes that the person is there: they touched the app, opened it on a
// phone or wrote. That a daemon runs or an app is connected says nothing.
func (m *Maker) Here() {
	now := m.now()
	m.mu.Lock()
	m.here = now
	m.mu.Unlock()
	kept, err := m.Store.now()
	if err != nil || !kept.on() || !kept.Alone && kept.Here != nil && now.Sub(*kept.Here) < hereKept {
		return
	}
	if err := m.Store.change(func(kept *state) error { kept.Here, kept.Alone = &now, false; return nil }); err != nil {
		logger.Error("the feed cannot be kept", applog.Err(err))
	}
	if kept.Alone {
		m.nudge()
	}
}

// Seen notes that a round was looked at. Who sees the last one has the next made
// when it is due.
func (m *Maker) Seen(round string) error {
	err := m.Store.Seen(round, m.now())
	m.nudge()
	return err
}

// AwaySince says whether the person was not there since at, as far as the feed
// is on and knows.
func (m *Maker) AwaySince(at time.Time) bool {
	kept, err := m.Store.now()
	if err != nil || !kept.on() {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.here.After(at) && (kept.Here == nil || !kept.Here.After(at))
}

// back notes that they wrote since the last making of cards: what they write
// reaches their agent in more ways than through the app.
func (m *Maker) back(kept state, wrote func() []time.Time) {
	if kept.Tried == nil {
		// From before v0.5.41: the last round or failure stands for it.
		at := kept.FailedAt
		for _, round := range kept.Rounds {
			if at == nil || round.MadeAt.After(*at) {
				at = &round.MadeAt
			}
		}
		if at == nil {
			return
		}
		alone := !kept.Asked && (kept.Here == nil || kept.Here.Before(*at))
		if err := m.Store.change(func(kept *state) error { kept.Tried, kept.Alone = at, alone; return nil }); err != nil {
			return
		}
		kept.Tried, kept.Alone = at, alone
	}
	if kept.Alone && slices.ContainsFunc(wrote(), func(at time.Time) bool { return at.After(*kept.Tried) }) {
		m.Here()
	}
}

// Run makes rounds as they fall due, until ctx ends. wrote are the times the
// person lately wrote to their agent, zone where they are.
func (m *Maker) Run(ctx context.Context, every time.Duration, wrote func() []time.Time, zone func() *time.Location) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	m.Store.lookAgain(ctx)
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

// LookAround looks whether this computer has what a round needs, and says so when
// that is not as it was: the feed comes or goes with it (state.on).
func (m *Maker) LookAround() {
	needs := ""
	if m.Ready != nil {
		if err := m.Ready(); err != nil {
			needs = inWords(err)
		}
	}
	kept, err := m.Store.now()
	if err != nil || kept.Needs == needs {
		return
	}
	was := kept.on()
	if err := m.Store.change(func(kept *state) error { kept.Needs = needs; return nil }); err != nil {
		logger.Error("the feed cannot be kept", applog.Err(err))
		return
	}
	if on := m.Store.Enabled(); on != was {
		logger.Info("the feed comes or goes with what this computer has", "on", on, "needs", needs)
		if m.Came != nil && on {
			m.Came()
		}
	}
	// A different agent can change the reason even while old cards stay visible.
	if kept.Enabled {
		m.changed()
	}
}

func (m *Maker) look(ctx context.Context, wrote func() []time.Time, zone *time.Location) {
	m.LookAround()
	kept, err := m.Store.now()
	if err != nil {
		logger.Error("the feed cannot be read", applog.Err(err))
		return
	}
	if kept.on() {
		m.back(kept, wrote)
	}
	m.takeResults(ctx, kept, zone)
	if kept, err = m.Store.now(); err != nil {
		return
	}
	now := m.now()
	m.setClock(zone, now, wrote)
	if kept.Unopened {
		if !kept.firstOne(len(firstOfDays(wrote(), zone, now))) {
			return
		}
	}
	if kept.Needs != "" && !kept.Asked {
		return // the try is kept for when it can be made
	}
	yes, small := kept.due(now, zone, func() time.Duration { return UsualStart(wrote(), zone, now) })
	if !yes {
		return
	}
	ctx, done := m.begin(ctx)
	defer done()
	round, err := m.make(ctx, zone, small, func(round Round) {
		if err := m.Store.Show(round); err != nil {
			logger.Error("the feed cannot be kept", applog.Err(err))
		}
		m.changed()
	})
	if !m.Store.Enabled() {
		// Switched off meanwhile: it is not gone on with.
		m.giveUp()
		return
	}
	if errors.Is(err, context.Canceled) {
		// The daemon stops: the next one goes on from the steps that are done.
		return
	}
	if err != nil {
		logger.Warn("the feed's round failed", applog.Err(err), "cards", len(round.Cards), "usd", round.Cost.USD, "seconds", round.Cost.Seconds)
	}
	if err != nil && len(round.Cards) == 0 {
		if err := m.Store.failed(err, m.now(), zone); err != nil {
			logger.Error("the feed cannot be kept", applog.Err(err))
		}
		return
	}
	logger.Info("the feed made a round", "small", small, "cards", len(round.Cards), "topics", len(round.Lines), "held", len(round.Held), "dropped", len(round.Dropped),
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
	now := m.now()
	if err := m.Store.change(func(kept *state) error { kept.Tried, kept.Alone = &now, true; return nil }); err != nil {
		// What cannot be noted would be made again and again.
		logger.Error("the feed cannot be kept", applog.Err(err))
		cancel()
	}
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

// SetHour turns the round of one of the Hours on or off.
func (m *Maker) SetHour(hour string, on bool) error {
	if err := m.Store.SetHour(hour, on); err != nil {
		return err
	}
	m.nudge()
	return nil
}

// clock is the person's day as the last look knew it: where they are and when
// they usually start.
type clock struct {
	zone  *time.Location
	usual time.Duration
	day   time.Time
}

// setClock reads when they usually start once a day, and when they are elsewhere.
func (m *Maker) setClock(zone *time.Location, now time.Time, wrote func() []time.Time) {
	m.mu.Lock()
	had := m.clock
	m.mu.Unlock()
	day := dayOfFeed(now, zone)
	if had.zone != nil && had.zone.String() == zone.String() && had.day.Equal(day) {
		return
	}
	next := clock{zone, UsualStart(wrote(), zone, now), day}
	m.mu.Lock()
	m.clock = next
	m.mu.Unlock()
}

// personsClock is their clock, or this computer's before the first look.
func (m *Maker) personsClock() clock {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.clock.zone == nil {
		return clock{zone: time.Local, usual: usualElse}
	}
	return m.clock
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

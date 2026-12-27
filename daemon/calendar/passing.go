package calendar

import (
	"fmt"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

// In passing: something the person cares about came near, and Brain hears of it
// with their next message, in one line, to say it in a sentence at the end of
// its answer. Nothing wakes Brain, and a message with nothing near brings
// nothing.
//
// A quiet item (Item.Quiet) is only ever told this way: a habit or a time the
// person set for themselves. Any other event, reminder or deadline is told once
// when they write in the last minutes before its alert, and rings all the same:
// an answer that landed may not have been read.
//
// Of a repeating quiet item only the wall clock counts, where the person is.
const (
	// passingLead is how long before its time a quiet item is worth a word,
	// unless its own lead says otherwise.
	passingLead = 45 * time.Minute
	// passingAhead is how long before its alert anything else is.
	passingAhead = 10 * time.Minute
	// passingStale is how long after its time it is still worth a word.
	passingStale = 2 * time.Hour
	// At most passingMost notes in passingSpan, one a message.
	passingMost  = 4
	passingSpan  = 12 * time.Hour
	passingTitle = 80
)

// Passing is the note that goes with the message the person just sent, or ""
// when nothing is near that they have not been told. zone is where they are,
// nil when no phone said: then an item's own zone is.
func (s *Store) Passing(zone *time.Location) string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.passed = ""
	now := s.now()
	var nearest Item
	var nearestAt time.Time
	var nearestZone *time.Location
	recent := 0
	for _, item := range s.items {
		zone := zone
		if zone == nil {
			var err error
			if zone, err = time.LoadLocation(item.Timezone); err != nil {
				continue
			}
		}
		if item.NotedAt != nil && now.Sub(*item.NotedAt) < passingSpan {
			recent++
		}
		at, from, near := item.near(now, zone)
		if !near || (item.NotedAt != nil && !item.NotedAt.Before(from)) || !item.CreatedAt.Before(from) {
			continue
		}
		if nearestAt.IsZero() || at.Before(nearestAt) || (at.Equal(nearestAt) && item.ID < nearest.ID) {
			nearest, nearestAt, nearestZone = item, at, zone
		}
	}
	if nearestAt.IsZero() || recent >= passingMost {
		return ""
	}
	if _, _, err := s.updateLocked(nearest.ID, func(item *Item) { item.NotedAt = &now }); err != nil {
		// Unrecorded it would come again and again.
		logger.Warn("cannot note what is near", applog.Err(err), "item", nearest.ID)
		return ""
	}
	s.passed = nearest.ID
	return passingNote(nearest.Title, nearestAt.In(nearestZone), now.In(nearestZone), nearest.Timezone)
}

// PassingFailed says that the answer to the person's last message failed: they
// were told nothing, and what went with it is near again.
func (s *Store) PassingFailed() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.passed == "" {
		return
	}
	if _, _, err := s.updateLocked(s.passed, func(item *Item) { item.NotedAt = nil }); err != nil {
		logger.Warn("cannot take a note back", applog.Err(err), "item", s.passed)
	}
	s.passed = ""
}

// near is the time of the occurrence worth a word now, and since when it has
// been worth one.
func (i Item) near(now time.Time, zone *time.Location) (at, from time.Time, ok bool) {
	switch i.Status {
	case StatusScheduled, StatusWaiting, StatusRunning:
	default:
		return at, from, false
	}
	if i.Owner != "" || i.Kind == KindScheduledAction || i.NextAt.IsZero() {
		return at, from, false
	}
	if i.Quiet {
		lead := passingLead
		if i.AlertLeadMinutes != nil {
			lead = time.Duration(*i.AlertLeadMinutes) * time.Minute
		}
		for _, at := range i.occurrencesAround(now, zone) {
			if from := at.Add(-lead); !now.Before(from) && now.Sub(at) <= passingStale {
				return at, from, true
			}
		}
		return at, from, false
	}
	alertAt, owed := i.AlertPending()
	// Snoozed, it rang already.
	if !owed || i.SnoozedUntil != nil || (i.Kind == KindEvent && i.EndAt != nil && !i.EndAt.After(now)) {
		return at, from, false
	}
	from = alertAt.Add(-passingAhead)
	before := !now.Before(from) && now.Before(alertAt)
	// The computer was off when it should have rung: the alert is dropped.
	missed := now.Sub(alertAt) > AlertWindow && now.Sub(i.NextAt) <= passingStale
	return i.NextAt, from, before || missed
}

// occurrencesAround are the occurrences of a quiet item that can be near now.
// The scheduler has moved a series on by the time it is just past, so a
// repeating item is read off the person's own clock.
func (i Item) occurrencesAround(now time.Time, zone *time.Location) []time.Time {
	own, err := time.LoadLocation(i.Timezone)
	if err != nil || i.Recurrence == RecurrenceNone || i.Recurrence == "" {
		return []time.Time{i.NextAt}
	}
	clock, today := i.NextAt.In(own), now.In(zone)
	var out []time.Time
	// A lead may be days long, up to MaxAlertLeadMinutes.
	for day := -1; day <= 7; day++ {
		at := time.Date(today.Year(), today.Month(), today.Day()+day, clock.Hour(), clock.Minute(), 0, 0, zone)
		switch i.Recurrence {
		case RecurrenceWeekly:
			if at.Weekday() != clock.Weekday() {
				continue
			}
		case RecurrenceWeekdays:
			if at.Weekday() == time.Saturday || at.Weekday() == time.Sunday {
				continue
			}
		}
		out = append(out, at)
	}
	return out
}

// passingNote gives both clocks and no countdown: Brain may keep it for its
// next answer, and a countdown would be wrong by then. It names the place when
// the person's clock is not the item's or the computer's: "now 23:25" alone was
// read as the time at home.
func passingNote(title string, at, now time.Time, home string) string {
	if runes := []rune(title); len(runes) > passingTitle {
		title = string(runes[:passingTitle]) + "…"
	}
	clock := at.Format("15:04")
	if d := at.Sub(now); d > 12*time.Hour {
		clock = at.Format("Mon 15:04")
	}
	place := ""
	_, offset := now.Zone()
	_, computer := now.Local().Zone()
	own := computer
	if loc, err := time.LoadLocation(home); err == nil {
		_, own = now.In(loc).Zone()
	}
	if offset != own || offset != computer {
		place = " in " + now.Location().String()
	}
	return fmt.Sprintf("In passing: %q %s (now %s%s).", title, clock, now.Format("15:04"), place)
}

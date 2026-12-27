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
// A quiet item (Item.Quiet) is only ever told this way: a habit or a wish the
// person mentioned. Any other event, reminder or deadline rings as it always
// did, unless they write in the last minutes before it would: then it is told
// and does not ring. The alert is given up when the answer lands, not when the
// note goes, so a turn that fails still rings.
//
// Of a repeating quiet item only the wall clock counts, where the person is.
const (
	// passingLead is how long before its time a quiet item is worth a word,
	// unless its own lead says otherwise.
	passingLead = 45 * time.Minute
	// passingAhead and passingTooLate bound, before an alert, when a message
	// may bring it instead: earlier it would be forgotten again, later the
	// alert could ring while Brain still writes.
	passingAhead   = 10 * time.Minute
	passingTooLate = 2 * time.Minute
	// passingStale is how long after its time it is still worth a word.
	passingStale = 2 * time.Hour
	// passingHold is how long an alert waits for the answer to a message that
	// brought it, and a note for its answer before it may go again.
	passingHold = 5 * time.Minute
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
		if !near || (item.ToldAt != nil && !item.ToldAt.Before(from)) || item.noteOut(now) {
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
	return passingNote(nearest.Title, nearestAt.In(nearestZone), now.In(nearestZone), nearest.Timezone)
}

// PassingAnswered is what became of the message a note went with: answered, the
// person was told, and the items whose alert that spends come back so a phone
// can disarm it. An answer that failed told nobody, and the item is near again.
func (s *Store) PassingAnswered(answered bool) (spent []Item) {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for id, item := range s.items {
		if !item.noteOut(now) {
			continue
		}
		alertAt, owed := item.AlertPending()
		updated, _, err := s.updateLocked(id, func(item *Item) {
			if !answered {
				item.NotedAt = nil
				return
			}
			item.ToldAt = &now
			if owed {
				item.AlertedAt, item.AckedAt, item.SnoozedUntil = &alertAt, &alertAt, nil
			}
		})
		if err != nil {
			logger.Warn("cannot record what the person was told", applog.Err(err), "item", id)
			continue
		}
		if answered && owed {
			spent = append(spent, updated)
		}
	}
	return spent
}

// noteOut says that the item's note went with a message whose answer has not
// come yet.
func (i Item) noteOut(now time.Time) bool {
	return i.NotedAt != nil && (i.ToldAt == nil || i.ToldAt.Before(*i.NotedAt)) && now.Sub(*i.NotedAt) < passingHold
}

// toldReminder says that a reminder did its job in Chat: it is over at its time
// instead of waiting for a Done.
func (i Item) toldReminder() bool {
	return i.Kind == KindReminder && i.NotedAt != nil && i.ToldAt != nil && !i.ToldAt.Before(*i.NotedAt)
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
	if !owed || (i.Kind == KindEvent && i.EndAt != nil && !i.EndAt.After(now)) {
		return at, from, false
	}
	from = alertAt.Add(-passingAhead)
	before := !now.Before(from) && now.Before(alertAt.Add(-passingTooLate))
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

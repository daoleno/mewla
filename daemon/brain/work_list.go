package brain

import (
	"cmp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/classifier"
)

// WorkList is the person's Work page as this computer sees it: every open
// thing in exactly one section, in order. Every client draws these rows and
// the phone's widget counts them, so a number means the same everywhere.
type WorkList struct {
	// Needs is what waits for the person's answer. The page draws the question
	// (with those of Sessions, Triggers and Calendar), not this row: it says
	// which Work and Sessions are the question's until it is answered.
	Needs []WorkRow `json:"needs"`
	// Fresh is what Brain told the person in Chat and they have not seen
	// (told.go), newest first.
	Fresh []WorkRow `json:"fresh"`
	// Progress is what a Worker is on, or Brain is about to settle.
	Progress []WorkRow `json:"progress"`
	// Stuck is what nobody took up for StuckAfter, longest first.
	Stuck []WorkRow `json:"stuck"`
	// Waiting is the rest: for a person, a date, or to be started. The
	// earliest date first.
	Waiting []WorkRow `json:"waiting"`
	// Done is what ended in the last week, newest first.
	Done []WorkRow `json:"done"`
	// Told names, for each Work told of, the replies the person has not seen:
	// one on screen in Chat is seen.
	Told map[string][]string `json:"told,omitempty"`
}

// WorkRow is one thing on the Work page.
type WorkRow struct {
	// ID is the Work the row opens. Thing is the thing it is (things.go), when
	// it is one; Works are its open Works when it has more than one, and Parts
	// each of them as a row of its own with the Section it would be in. A fresh
	// row's Section is where it goes once seen; none when it is done.
	ID      string    `json:"id"`
	Thing   string    `json:"thing,omitempty"`
	Works   []string  `json:"works,omitempty"`
	Parts   []WorkRow `json:"parts,omitempty"`
	Section string    `json:"section,omitempty"`
	Title   string    `json:"title"`
	// State is where it stands in a few words, Line in a sentence.
	State   string `json:"state,omitempty"`
	Line    string `json:"line,omitempty"`
	Project string `json:"project,omitempty"`
	// Provider is the agent whose mark the row carries; empty for a row of
	// several Works or one no Worker joined.
	Provider string `json:"provider,omitempty"`
	// Sessions are the live Worker Sessions on it: the row stands for them.
	Sessions []string  `json:"sessions,omitempty"`
	Ring     *WorkRing `json:"ring,omitempty"`
	// At is when Brain told of a fresh row, when a done one ended, or since
	// when a row is stuck.
	At *time.Time `json:"at,omitempty"`
	// Until is when a wait is looked at again at the latest.
	Until *time.Time `json:"until,omitempty"`
	// Trigger: a Trigger's own Work, on the page only while a firing is open.
	Trigger bool `json:"trigger,omitempty"`
}

// WorkRing is the judged progress a row draws round its mark.
type WorkRing struct {
	Stage   string `json:"stage"`
	Percent int    `json:"percent"`
}

// WorkListFacts are what the list needs of a Work and no client reads.
type WorkListFacts struct {
	CreatedAt time.Time
	// MentionedAt is the person's last message about it; zero for none.
	MentionedAt time.Time
	// ReviewSince is when the result or firing Brain has not settled came back.
	ReviewSince *time.Time
	// Parked: Brain set what the Work waits for after its open event came, so
	// that event asks nothing more of it (a Trigger's "keep watching").
	Parked bool
	// Trigger: a Trigger owns it and has its own page.
	Trigger bool
}

// heardGrace is how long a message may take to start the turn that reads it.
const heardGrace = time.Minute

// heardUntil is up to when Brain has read what the person said, by a turn that
// is over: an idle Host has read it all, a working one what came before the
// turn it is in.
func heardUntil(working bool, since *time.Time, now time.Time) time.Time {
	if !working {
		return now.Add(-heardGrace)
	}
	if since == nil {
		return time.Time{}
	}
	return since.Add(-heardGrace)
}

// workListFacts is what the list needs of a Work beyond its projections.
func (s *Store) workListFacts(item Work) WorkListFacts {
	facts := WorkListFacts{CreatedAt: item.CreatedAt.UTC()}
	if item.Shown != nil {
		for _, asked := range item.askedWords(s.nowUTC()) {
			if asked.At.After(facts.MentionedAt) {
				facts.MentionedAt = asked.At
			}
		}
	}
	if item.Status == WorkDone || item.Status == WorkCancelled {
		return facts
	}
	if st, err := s.fsmState(item.ID); err == nil && st != nil && st.Review != nil {
		if st.Wake != nil && st.Wake.Since.After(st.Review.OpenedAt) {
			facts.Parked = true
		} else {
			at := st.Review.OpenedAt.UTC()
			facts.ReviewSince = &at
		}
	} else if item.Review != nil && !item.Review.RequiredAt.IsZero() {
		at := item.Review.RequiredAt.UTC()
		facts.ReviewSince = &at
	}
	return facts
}

// noteListFacts adds what only the Service knows: which Works a Trigger owns,
// which thing each belongs to, and how far Brain has read.
func (s *Service) noteListFacts(snapshot *Snapshot) {
	for index := range snapshot.CurrentWork {
		snapshot.CurrentWork[index].List.Trigger = s.ownedByTrigger(snapshot.CurrentWork[index].ID)
	}
	for index := range snapshot.OpenWork {
		snapshot.OpenWork[index].List.Trigger = s.ownedByTrigger(snapshot.OpenWork[index].ID)
	}
	if things, err := s.store.Things(); err == nil {
		snapshot.Things = things
	}
	if open, err := s.store.OpenThings(); err == nil {
		snapshot.LeftOpen = map[string]string{}
		for _, thing := range open {
			if len(thing.Open) == 0 {
				snapshot.LeftOpen[thing.ID] = thing.last
			}
		}
	}
	if told, err := s.store.Told(); err == nil {
		snapshot.Told = told
		snapshot.Closed = s.store.endedWorks(s.nowUTC().Add(-doneKept), told)
	}
	if s.watcher == nil || snapshot.HostWorker == nil {
		return
	}
	if host := s.watcher.GetWorker(snapshot.HostWorker.ID); host != nil {
		snapshot.HeardUntil = heardUntil(host.State == classifier.StateRunning, host.RunningSince, s.nowUTC())
	}
}

// StuckAfter is how long a result, a reply or a Worker may go with nobody
// moving it before the list says so.
const StuckAfter = 24 * time.Hour

type workPlace int

// The places in the order a thing of several Works takes them: the first one
// any of its Works is in.
const (
	placeNeeds workPlace = iota
	placeFresh
	placeProgress
	placeStuck
	placeWaiting
	placeNone
)

// sectionNames are the list's own keys, for a part of a thing's row.
var sectionNames = map[workPlace]string{placeNeeds: "needs", placeFresh: "fresh", placeProgress: "progress", placeStuck: "stuck", placeWaiting: "waiting"}

// listedWork is one Work as the list reads it, from either projection.
type listedWork struct {
	CurrentWork
	place workPlace
	// under is its place once its news is seen.
	under     workPlace
	at        *time.Time
	until     *time.Time
	mentioned time.Time
	provider  string
	live      []string
}

// NewWorkList places every Work of the snapshot. It reads nothing else, so
// the page, the header's count and the widget cannot disagree.
func NewWorkList(snapshot Snapshot, now time.Time) WorkList {
	workers := make(map[string]WorkerRef, len(snapshot.Workers))
	for _, worker := range snapshot.Workers {
		workers[worker.ID] = worker
	}
	// What the person last said about a Work, and what Brain asks them on it.
	said, asked := map[string]time.Time{}, map[string]bool{}
	for _, ask := range snapshot.Asks {
		switch {
		case ask.WorkID == "":
		case ask.State == asks.Open:
			asked[ask.WorkID] = true
		case ask.State == asks.Answered && ask.ClosedAt != nil && ask.ClosedAt.After(said[ask.WorkID]):
			said[ask.WorkID] = *ask.ClosedAt
		}
	}
	works := make([]listedWork, 0, len(snapshot.CurrentWork)+len(snapshot.OpenWork))
	at := map[string]int{}
	add := func(work CurrentWork) {
		if _, seen := at[work.ID]; seen {
			return
		}
		at[work.ID] = len(works)
		if action := work.UserAction; action != nil && action.Kind == WorkUserReply && action.At.After(said[work.ID]) {
			said[work.ID] = action.At
		}
		listed := placeWork(work, workers, asked[work.ID], said[work.ID], snapshot.HeardUntil, now)
		listed.under = listed.place
		// Their answer or word on it since then does not say they read this.
		if told := snapshot.Told[work.ID]; len(told) > 0 && listed.place != placeNeeds {
			listed.place, listed.at = placeFresh, &told[len(told)-1].At
		}
		works = append(works, listed)
	}
	for _, work := range snapshot.CurrentWork {
		add(work)
	}
	for _, work := range snapshot.OpenWork {
		add(CurrentWork{
			ID: work.ID, Title: work.Title, Status: work.Status, ProgressMode: work.ProgressMode, WaitFor: work.WaitFor, Wake: work.Wake,
			UpdatedAt: work.UpdatedAt, Calendar: work.Calendar, WorkerSessions: work.WorkerSessions, Progress: work.Progress, Shown: work.Shown, List: work.List,
		})
	}

	for _, work := range snapshot.Closed {
		if _, told := snapshot.Told[work.ID]; told {
			status := WorkDone
			if !work.Done {
				status = WorkCancelled
			}
			add(CurrentWork{ID: work.ID, Title: work.Title, Status: status, UpdatedAt: work.At, Shown: work.Shown})
		}
	}

	// One row for each thing, in the order its first Work came; a Work in no
	// thing is one itself.
	things := map[string][]listedWork{}
	var order []string
	named := map[string]Thing{}
	for _, thing := range snapshot.Things {
		for _, work := range thing.Works {
			named[work.ID] = thing
		}
	}
	for _, work := range works {
		if work.place == placeNone {
			continue
		}
		id := work.ID
		if thing, ok := named[work.ID]; ok {
			id = thing.ID
		}
		if _, seen := things[id]; !seen {
			order = append(order, id)
		}
		things[id] = append(things[id], work)
	}

	// Where all of a thing's open Works stand, as the judge read them for its
	// words: a Work waiting for a scheduled run counts, though it has no place.
	standings := map[string]map[string]WorkStatus{}
	for _, work := range works {
		if thing, ok := named[work.ID]; ok {
			if standings[thing.ID] == nil {
				standings[thing.ID] = map[string]WorkStatus{}
			}
			standings[thing.ID][work.ID] = work.Status
		}
	}

	sections := map[workPlace][]sortedRow{}
	for _, id := range order {
		row, place := rowOf(named[things[id][0].ID], things[id], thingStanding(standings[id]))
		sections[place] = append(sections[place], row)
	}
	for _, thing := range snapshot.Things {
		// Every Work of it is closed and nobody has called it done: its next
		// Work is still to come.
		if last := snapshot.LeftOpen[thing.ID]; last != "" && len(things[thing.ID]) == 0 {
			sections[placeWaiting] = append(sections[placeWaiting], sortedRow{WorkRow: WorkRow{ID: last, Thing: thing.ID, Title: thing.Name}, mentioned: thing.CreatedAt})
		}
	}
	list := WorkList{
		Needs:    sorted(sections, placeNeeds),
		Fresh:    sorted(sections, placeFresh),
		Progress: sorted(sections, placeProgress),
		Stuck:    sorted(sections, placeStuck),
		Waiting:  sorted(sections, placeWaiting),
		Done:     doneRows(snapshot, named, things, now),
	}
	for id, told := range snapshot.Told {
		if list.Told == nil {
			list.Told = map[string][]string{}
		}
		for _, reply := range told {
			list.Told[id] = append(list.Told[id], reply.MessageID)
		}
	}
	return list
}

// doneListed is how many ended things the page keeps at most.
const doneListed = 100

// doneRows are the things that ended in the last week and have no row: one of
// a single Work with that Work, one of several once Brain has called it done.
func doneRows(snapshot Snapshot, named map[string]Thing, listed map[string][]listedWork, now time.Time) []WorkRow {
	latest := map[string]endedWork{}
	for _, work := range snapshot.Closed {
		if !work.Done || work.Own || now.Sub(work.At) > doneKept {
			continue
		}
		id := work.ID
		if thing, ok := named[work.ID]; ok {
			if id = thing.ID; snapshot.LeftOpen[id] != "" {
				continue
			}
		}
		if work.At.After(latest[id].At) {
			latest[id] = work
		}
	}
	rows := []WorkRow{}
	for id, work := range latest {
		if len(listed[id]) > 0 {
			continue
		}
		thing := named[work.ID]
		row := WorkRow{ID: work.ID, Thing: thing.ID, Title: strings.TrimSpace(work.Title), At: &work.At}
		if work.Shown != nil {
			row.Title, row.Project = firstNonEmpty(work.Shown.Title, row.Title), work.Shown.Project
		}
		row.Title = firstNonEmpty(thing.Name, row.Title)
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b WorkRow) int { return cmp.Or(b.At.Compare(*a.At), cmp.Compare(a.ID, b.ID)) })
	return rows[:min(len(rows), doneListed)]
}

// placeWork is the section one Work belongs to: the first rule that holds.
func placeWork(work CurrentWork, workers map[string]WorkerRef, asked bool, said, heard, now time.Time) listedWork {
	out := listedWork{CurrentWork: work, place: placeNone, mentioned: work.List.MentionedAt}
	if said.After(out.mentioned) {
		out.mentioned = said
	}
	if out.mentioned.IsZero() {
		out.mentioned = work.List.CreatedAt
	}
	var moved time.Time
	running := false
	for _, session := range work.WorkerSessions {
		if !session.Live {
			continue
		}
		out.live = append(out.live, session.SessionID)
		// The Session's own state: a Work's record of it says running for one
		// whose agent is only open.
		if worker, ok := workers[session.SessionID]; ok && worker.Status == string(WorkWorkerRunning) {
			running = true
			out.provider = session.Provider
			if worker.Updated.After(moved) {
				moved = worker.Updated
			}
		}
	}
	if n := len(work.WorkerSessions); out.provider == "" && n > 0 {
		out.provider = work.WorkerSessions[n-1].Provider
	}
	if work.Wake != nil {
		out.until = work.Wake.Until
	}
	since := func(from *time.Time) {
		out.place = placeProgress
		if from != nil && now.Sub(*from) >= StuckAfter {
			out.place, out.at = placeStuck, from
		}
	}
	snoozed := work.SnoozedUntil != nil && work.SnoozedUntil.After(now)
	switch {
	case work.Status == WorkCancelled:
	case work.Status == WorkDone:
	case (asked || strings.TrimSpace(work.Question) != "") && !snoozed:
		out.place = placeNeeds
	case strings.HasPrefix(work.ID, resourcePressureWorkPrefix),
		work.Wake != nil && work.Wake.Kind == WorkWakeCalendarResult:
		// Brain's own check, and a run Calendar shows.
	case snoozed:
		out.place, out.until = placeWaiting, work.SnoozedUntil
	case running && !moved.IsZero():
		since(&moved)
	case running, work.Status == WorkRunning:
		out.place = placeProgress
	case work.List.ReviewSince != nil:
		since(work.List.ReviewSince)
	case work.Status == WorkNeedsInput, work.AttentionState != "" && !work.List.Parked:
		since(work.AttentionSince)
	case said.After(heard) && !(work.AttentionSince != nil && work.AttentionSince.After(said)):
		// Brain has not read it, nor put the Work anywhere since.
		since(&said)
	case work.List.Trigger:
		// Watching: its page is Triggers.
	default:
		out.place = placeWaiting
	}
	return out
}

type sortedRow struct {
	WorkRow
	mentioned time.Time
}

// rowOf is a thing's row: under its name, standing where the first of its
// Works stands. Its words are the whole thing's while its Works still
// stand as they did when those were written (standing), else that Work's.
// thing is empty for a Work in none.
func rowOf(thing Thing, members []listedWork, standing string) (sortedRow, workPlace) {
	first := members[0]
	var row sortedRow
	under := placeNone
	parts := map[workPlace][]sortedRow{}
	for _, work := range members {
		sooner := work.place == placeWaiting && work.until != nil && (first.until == nil || work.until.Before(*first.until))
		if work.place < first.place || work.place == first.place && (sooner || work.place == placeFresh && later(work.at, first.at)) {
			first = work
		}
		if work.mentioned.After(row.mentioned) {
			row.mentioned = work.mentioned
		}
		row.Trigger = row.Trigger || work.List.Trigger
		row.Sessions = append(row.Sessions, work.live...)
		if len(members) > 1 {
			part, place := rowOf(Thing{}, []listedWork{work}, "")
			part.Section = sectionNames[place]
			parts[place] = append(parts[place], part)
		}
		under = min(under, work.under)
	}
	for _, place := range []workPlace{placeNeeds, placeFresh, placeProgress, placeStuck, placeWaiting} {
		for _, part := range sorted(parts, place) {
			row.Works, row.Parts = append(row.Works, part.ID), append(row.Parts, part)
		}
	}
	row.ID, row.Thing, row.At = first.ID, thing.ID, first.at
	row.Title = strings.TrimSpace(first.Title)
	if first.Shown != nil {
		row.Title = firstNonEmpty(first.Shown.Title, row.Title)
		row.State, row.Line, row.Project = first.Shown.State, first.Shown.Line, first.Shown.Project
	}
	row.Title = firstNonEmpty(thing.Name, row.Title)
	if said := thing.Said; said != nil && said.Of == standing {
		row.State, row.Line = firstNonEmpty(said.State, row.State), said.Line
	}
	for _, work := range members {
		if row.Project == "" && work.Shown != nil {
			row.Project = work.Shown.Project
		}
	}
	if first.place == placeWaiting {
		row.Until = first.until
	}
	if len(members) == 1 {
		row.Provider = first.provider
	}
	if first.Progress != nil && first.place != placeFresh && first.Status != WorkNeedsInput {
		row.Ring = &WorkRing{Stage: first.Progress.Stage, Percent: first.Progress.Percent}
	}
	if first.place == placeFresh {
		row.Section = sectionNames[under]
	}
	return row, first.place
}

// sorted puts a section's rows in its order: what came back latest first, what
// the person spoke of last first, the longest stuck first, the nearest wait first.
func sorted(sections map[workPlace][]sortedRow, place workPlace) []WorkRow {
	rows := sections[place]
	before := func(a, b sortedRow) bool {
		switch place {
		case placeFresh:
			return later(a.At, b.At)
		case placeProgress:
			return a.mentioned.After(b.mentioned)
		case placeStuck:
			return later(b.At, a.At)
		case placeWaiting:
			return sooner(a, b)
		}
		return false
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if before(rows[i], rows[j]) != before(rows[j], rows[i]) {
			return before(rows[i], rows[j])
		}
		return rows[i].ID < rows[j].ID
	})
	out := make([]WorkRow, len(rows))
	for index, row := range rows {
		out[index] = row.WorkRow
	}
	return out
}

func later(a, b *time.Time) bool { return a != nil && b != nil && a.After(*b) }

// sooner: a wait with a date before one with none, the earlier date first.
func sooner(a, b sortedRow) bool {
	if a.Until == nil || b.Until == nil {
		return a.Until != nil && b.Until == nil
	}
	return a.Until.Before(*b.Until)
}

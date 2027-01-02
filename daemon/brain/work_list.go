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
	// Fresh stays empty for older readers. Unseen replies belong to Told,
	// independently of a thing's place.
	Fresh []WorkRow `json:"fresh"`
	// Progress is what a Worker is executing now.
	Progress []WorkRow `json:"progress"`
	// Stuck is a failed handoff or a stall, oldest first.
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
	// each of them as a row of its own with the Section it would be in.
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
	// CreatedAt dates the thing, not the latest Worker to join it.
	CreatedAt time.Time `json:"created_at,omitzero"`
	// At dates completion or the transition to Blocked. RunningSession is
	// positive evidence for this placement, distinct from an open Session.
	RunningSession string     `json:"running_session,omitempty"`
	Condition      string     `json:"condition,omitempty"`
	At             *time.Time `json:"at,omitempty"`
	// Until is when a wait is looked at again at the latest.
	Until *time.Time `json:"until,omitempty"`
	// Trigger: a Trigger's own Work, shown for a question or failure.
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
	ReviewSince  *time.Time
	ReviewReason string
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
			facts.ReviewReason = st.Review.Reason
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
	placeProgress
	placeStuck
	placeWaiting
	placeNone
)

// sectionNames are the list's own keys, for a part of a thing's row.
var sectionNames = map[workPlace]string{placeNeeds: "needs", placeProgress: "progress", placeStuck: "stuck", placeWaiting: "waiting"}

// listedWork is one Work as the list reads it, from either projection.
type listedWork struct {
	CurrentWork
	place     workPlace
	executing string
	condition string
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
			sections[placeWaiting] = append(sections[placeWaiting], sortedRow{WorkRow: WorkRow{ID: last, Thing: thing.ID, Title: thing.Name, CreatedAt: thing.CreatedAt}, mentioned: thing.CreatedAt})
		}
	}
	list := WorkList{
		Needs:    sorted(sections, placeNeeds),
		Fresh:    []WorkRow{},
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
		if !work.Done || work.Own || maintenanceWork(work.ID) || now.Sub(work.At) > doneKept {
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
		row := WorkRow{ID: work.ID, Thing: thing.ID, Title: strings.TrimSpace(work.Title), At: &work.At, CreatedAt: work.CreatedAt}
		if !thing.CreatedAt.IsZero() {
			row.CreatedAt = thing.CreatedAt
		}
		if work.Shown != nil {
			row.Title, row.Project = firstNonEmpty(work.Shown.Title, row.Title), work.Shown.Project
		}
		row.Title = firstNonEmpty(thing.Name, row.Title)
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b WorkRow) int { return cmp.Or(b.At.Compare(*a.At), cmp.Compare(a.ID, b.ID)) })
	return rows[:min(len(rows), doneListed)]
}

// These IDs belong to the runtime. A person's title, even an identical one,
// says nothing about who owns the Work. Calendar runs have their own rule.
func maintenanceWork(id string) bool {
	return readOnceWork(id) || strings.HasPrefix(id, resourcePressureWorkPrefix) ||
		strings.HasPrefix(id, noteCompactionPrefix) || strings.HasPrefix(id, tReviewPrefix) ||
		strings.HasPrefix(id, daemonOutageWorkPrefix)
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
	var moved, failed, latest time.Time
	recovering := false
	for _, session := range work.WorkerSessions {
		ref := workers[session.SessionID]
		at := session.UpdatedAt
		if session.EndedAt != nil {
			at = *session.EndedAt
		}
		if session.Live && ref.Updated.After(at) {
			at = ref.Updated
		}
		if at.After(latest) {
			latest = at
		}
		if session.State == WorkWorkerFailed || session.Handed == classifier.HandedNotSent {
			if at.After(failed) {
				failed = at
			}
		}
		if !session.Live {
			continue
		}
		out.live = append(out.live, session.SessionID)
		switch ref.relaunch {
		case "waiting", "restarting":
			recovering = true
			continue
		case "stopped":
			if at.After(failed) {
				failed = at
			}
			continue
		}
		if ref.asleepUntil != nil && ref.asleepUntil.After(now) {
			out.until = ref.asleepUntil
			continue
		}
		// Live means the pane remains open after a turn too. The classifier
		// must be running on this Work, with no pending handoff.
		if ref.Hidden || ref.Status != string(classifier.StateRunning) || ref.Handed != "" || session.Handed != "" ||
			session.State != "" && session.State != WorkWorkerRunning || session.EndedAt != nil {
			continue
		}
		if !ref.Updated.IsZero() && ref.Updated.After(moved) {
			moved, out.executing, out.provider = ref.Updated, ref.ID, session.Provider
		}
	}
	if n := len(work.WorkerSessions); out.provider == "" && n > 0 {
		out.provider = work.WorkerSessions[n-1].Provider
	}
	if work.Wake != nil {
		if work.Wake.Until != nil {
			out.until = work.Wake.Until
		}
		if work.Wake.NextAttemptAt != nil {
			out.until = work.Wake.NextAttemptAt
		}
	}
	// An overdue handoff becomes blocked when its grace expires. Its birth
	// time is not the time of the change.
	wait := func(from *time.Time, condition string) {
		out.place, out.condition = placeWaiting, condition
		if from != nil && !from.IsZero() && now.Sub(*from) >= StuckAfter {
			at := from.Add(StuckAfter)
			out.place, out.at, out.condition = placeStuck, &at, "Stalled"
		}
	}
	reason := firstNonEmpty(work.List.ReviewReason, work.AttentionReason)
	review := work.List.ReviewSince
	if review == nil {
		review = work.AttentionSince
	}
	snoozed := work.SnoozedUntil != nil && work.SnoozedUntil.After(now)
	switch {
	case work.Status == WorkCancelled, work.Status == WorkDone:
	case (asked || strings.TrimSpace(work.Question) != "") && !snoozed:
		out.place = placeNeeds
		out.at = work.AttentionSince
	case work.Wake != nil && work.Wake.Kind == WorkWakeCalendarResult:
		// A run Calendar shows.
	case snoozed:
		out.place, out.until = placeWaiting, work.SnoozedUntil
	case out.executing != "":
		if now.Sub(moved) >= StuckAfter {
			wait(&moved, "")
		} else {
			out.place = placeProgress
		}
	case work.List.Parked:
		out.place = placeWaiting
	case work.ReviewDelivery != nil && work.ReviewDelivery.Exhausted:
		out.place, out.at, out.condition = placeStuck, &work.ReviewDelivery.LastFailedAt, "Delivery failed"
	case work.ReviewDelivery != nil && !work.ReviewDelivery.RetryAt.IsZero():
		out.place, out.until, out.condition = placeWaiting, &work.ReviewDelivery.RetryAt, "Retry"
	case recovering || work.Wake != nil && work.Wake.Kind == WorkWakeDueRetry:
		out.place, out.condition = placeWaiting, "Retry"
	case reason == "turn_failed" || reason == "turn_lost" || reason == "lease_expired":
		out.place, out.at, out.condition = placeStuck, review, "Worker stopped"
	case work.Wake != nil && work.Wake.Kind == WorkWakeNamed && work.List.ReviewSince == nil:
		out.place = placeWaiting
	case !failed.IsZero() && !failed.Before(latest) && reason != "turn_done":
		out.place, out.at, out.condition = placeStuck, &failed, "Worker failed"
	case work.List.ReviewSince != nil, work.Status == WorkNeedsInput, work.AttentionState != "":
		wait(review, "Review")
	case said.After(heard) && !(work.AttentionSince != nil && work.AttentionSince.After(said)):
		wait(&said, "Brain")
	case work.List.Trigger:
		// Watching: its page is Triggers.
	case work.Status == WorkRunning && work.Wake == nil && out.until == nil:
		// No observed execution. Do not hide an abandoned attempt forever.
		wait(&work.UpdatedAt, "")
	default:
		out.place = placeWaiting
	}
	// Routine checks live with their Trigger or Session. Place them first so
	// questions, exhausted delivery and real stalls still reach the person.
	if (work.List.Trigger || maintenanceWork(work.ID)) && (out.place == placeProgress || out.place == placeWaiting) && !asked && strings.TrimSpace(work.Question) == "" {
		out.place = placeNone
	}
	if out.place == placeWaiting && out.condition == "" {
		// A user-input wake can carry internal routing notes. Only a
		// named wait is a condition intended to be read on the page.
		if work.Wake != nil && work.Wake.Kind == WorkWakeNamed && (work.Shown == nil || work.Shown.State == "" && work.Shown.Line == "") {
			out.condition = strings.TrimSpace(work.WaitFor)
		}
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
	parts := map[workPlace][]sortedRow{}
	for _, work := range members {
		sooner := work.place == placeWaiting && work.until != nil && (first.until == nil || work.until.Before(*first.until))
		if work.place < first.place || work.place == first.place && sooner {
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
	}
	for _, place := range []workPlace{placeNeeds, placeProgress, placeStuck, placeWaiting} {
		for _, part := range sorted(parts, place) {
			row.Works, row.Parts = append(row.Works, part.ID), append(row.Parts, part)
		}
	}
	row.ID, row.Thing, row.At = first.ID, thing.ID, first.at
	row.CreatedAt = thing.CreatedAt
	if row.CreatedAt.IsZero() {
		row.CreatedAt = first.List.CreatedAt
	}
	row.Condition = first.condition
	if first.place == placeProgress {
		row.RunningSession = first.executing
	}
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
	if len(members) == 1 && first.Progress != nil && first.place == placeProgress {
		row.Ring = &WorkRing{Stage: first.Progress.Stage, Percent: first.Progress.Percent}
	}
	return row, first.place
}

// sorted puts a section's rows in its order: what
// the person spoke of last first, the longest stuck first, the nearest wait first.
func sorted(sections map[workPlace][]sortedRow, place workPlace) []WorkRow {
	rows := sections[place]
	before := func(a, b sortedRow) bool {
		switch place {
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

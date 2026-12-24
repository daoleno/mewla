package brain

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/lifecycle"
)

// Every open Work has one live owner, enforced here and not by Brain's
// diligence (owner 12-04: Worker tasks "没有闭环，失去管理了"). An owner is:
//
//   - a Worker Session on it: an Attempt, or a prompt in flight;
//   - a Trigger, whose Work stands open by design;
//   - a time: a wait's end (-until) or the closure judge's keep, until it passes;
//   - a question the person has not answered;
//   - Brain itself while an event of the Work is with it (undelivered, or
//     being read);
//   - the closure judge (settle.go), for a Work nothing above holds whose
//     result is complete: it closes it or keeps it with an end, within a day.
//
// A result that is not finished (outcomes not done, the Worker blocked, needs
// a person or failed) is never closed by the runtime: when nothing owns it
// once Brain has read it, it has no owner. Such Works, and Works closed done
// whose last result names something left undone (leftovers, read by the
// progress judge), reach Brain in one list event: Brain gives each an owner
// or closes it. A Work still with no owner comes back on the list once a day
// until it has one or is closed; leftovers are listed once. The list is Brain's and
// never the person's. Nothing is closed or changed behind Brain's back.
const (
	// noOwnerListLimit bounds the event; the rest are counted and listed once
	// Brain has read this list.
	noOwnerListLimit = 8

	// noOwnerRelistAfter is how long a Work Brain left with no owner stays
	// off the list before it comes back.
	noOwnerRelistAfter = 24 * time.Hour

	// askKeptKind is the event Brain records on a Work that waits on the
	// person, with why they are not asked: the progress judge reads it.
	askKeptKind = "ask.kept"
	// thingOpenAfter is how long Brain has, after a thing's last Work closed,
	// to close the thing or send its next Work.
	thingOpenAfter = time.Hour
	// unaskedMax bounds what an unasked Work waits on the person for.
	unaskedMax = 300

	noOwnerWorkPrefix = "no-owner:"
	noOwnerEventKind  = "work.no_owner"
	// overdueWorkPrefix and overdueEventKind are the lists before 12-04
	// (waits past their end only): still read once if one is open.
	overdueWorkPrefix = "overdue-waits:"
	overdueEventKind  = "work.waits_overdue"
)

// Why a Work is on the no-owner list.
const (
	NoOwnerWaitEnded   = "wait_ended"   // Brain's wait ran past its end
	NoOwnerKeepEnded   = "keep_ended"   // the closure judge's keep ran past its end
	NoOwnerNotFinished = "not_finished" // Brain read a result that is not finished, and nothing owns the rest
	NoOwnerLeftovers   = "leftovers"    // closed done, but its result names something left undone
	NoOwnerUnsettled   = "unsettled"    // nothing owns it and no judgment closed or kept it for a day
	// NoOwnerUnchecked: Brain closed the Work done, or relayed its result,
	// on less than a bar asks for (acceptance.go). Whatever owns the Work,
	// the gap is Brain's to answer: listed once per claim.
	NoOwnerUnchecked = "unchecked"
	// NoOwnerUnasked: the Work waits on something only the person can do and
	// nothing asks them for it, so they cannot know. Whatever owns the Work,
	// listed once per wait.
	NoOwnerUnasked = "unasked"
	// NoOwnerThingOpen: every Work of a thing is closed and Brain has not said
	// whether the thing is (things.go). Listed once a day until it is, or
	// until its next Work.
	NoOwnerThingOpen = "thing_open"
	// NoOwnerTriggerClosed, NoOwnerTriggerHeld and NoOwnerTriggerUnsettled:
	// a Trigger's firings do not reach Brain, or Brain read one and left it
	// (trigger_watch.go).
)

// WorkUnowned is what the no-owner list knows of one Work.
type WorkUnowned struct {
	// Listed is the lifecycle revision the Work was last listed at, ListedAt
	// when: at the same revision it is listed again only a day later.
	Listed   uint64     `json:"listed,omitempty"`
	ListedAt *time.Time `json:"listed_at,omitempty"`
	// Leftovers are what the progress judge read as left undone when the Work
	// closed done; LeftoversListed says Brain has been handed them.
	Leftovers       []string `json:"leftovers,omitempty"`
	LeftoversListed bool     `json:"leftovers_listed,omitempty"`
	// Unasked is what the progress judge read the open Work to wait on the
	// person for with nothing asked; UnaskedListed says Brain has been told.
	Unasked       string `json:"unasked,omitempty"`
	UnaskedListed bool   `json:"unasked_listed,omitempty"`
}

func cloneWorkUnowned(unowned *WorkUnowned) *WorkUnowned {
	if unowned == nil {
		return nil
	}
	copied := *unowned
	copied.ListedAt = cloneTimePointer(unowned.ListedAt)
	copied.Leftovers = append([]string(nil), unowned.Leftovers...)
	return &copied
}

// OwnerlessWork is one Work as the list hands it to Brain.
type OwnerlessWork struct {
	WorkID string     `json:"work_id"`
	Title  string     `json:"title"`
	Status WorkStatus `json:"status"`
	Why    string     `json:"why"`
	// TriggerID is the Trigger whose firings land on the Work (the
	// trigger_closed and trigger_held reasons).
	TriggerID string `json:"trigger_id,omitempty"`
	// ThingID is the thing whose Works are all closed (thing_open); WorkID is
	// the last of them.
	ThingID string `json:"thing_id,omitempty"`
	// Line is where it stands, as the person's list last read it.
	Line string `json:"line,omitempty"`
	// WaitsFor is what the ended wait or keep named.
	WaitsFor string `json:"waits_for,omitempty"`
	// Unmet are the outcomes not done, the Worker's blocked report, or the
	// leftovers of a done Work.
	Unmet []string  `json:"unmet,omitempty"`
	Since time.Time `json:"since"`
	Age   string    `json:"for"`

	revision uint64
}

// unmetResult says whether a Work's result is not finished, and what is left:
// the Worker's turn failed, its last report said it is blocked or needs a
// person, or outcomes on the progress checklist are not done. A Work with no
// checklist and no such report is judged by the closure judge as before.
func unmetResult(item Work, st *lifecycle.State) (bool, []string) {
	var unmet []string
	if st != nil && st.Review != nil && st.Review.Reason == "turn_failed" {
		unmet = append(unmet, "the Worker's turn failed")
	}
	if p := item.Progress; p != nil {
		if n := len(p.Reports); n > 0 && (p.Reports[n-1].Kind == "attention" || p.Reports[n-1].Kind == "failed") {
			unmet = append(unmet, firstNonEmpty(p.Reports[n-1].Summary, "the Worker reported it is blocked"))
		}
		if p.Stage != ProgressUnmeasured {
			for _, outcome := range p.Outcomes {
				if outcome.State != OutcomeDone {
					unmet = append(unmet, outcome.Text)
				}
			}
		}
	}
	return len(unmet) > 0, unmet
}

// ownerless says whether a Work has no live owner (or is a done Work whose
// leftovers Brain has not been handed), whether or not it was listed before.
func (s *Service) ownerless(item Work, now time.Time) (OwnerlessWork, bool) {
	if entry, ok := s.triggerEntry(item, now); ok {
		return entry, true
	}
	if item.Status == WorkCancelled || readOnceWork(item.ID) ||
		(s.standing != nil && s.standing(item.ID)) || s.ownedByTrigger(item.ID) {
		return OwnerlessWork{}, false
	}
	entry := OwnerlessWork{WorkID: item.ID, Title: judgeClip(item.Title, 80), Status: item.Status}
	if a := item.Acceptance; a != nil && a.Gap != "" && !a.Listed {
		entry.Why, entry.Unmet, entry.Since = NoOwnerUnchecked, []string{a.Gap}, a.At
		return entry, true
	}
	if item.Status == WorkDone {
		unowned := item.Unowned
		if unowned == nil || len(unowned.Leftovers) == 0 || unowned.LeftoversListed {
			return OwnerlessWork{}, false
		}
		entry.Why, entry.Unmet, entry.Since = NoOwnerLeftovers, unowned.Leftovers, item.UpdatedAt
		return entry, true
	}
	st, err := s.store.fsmState(item.ID)
	// Not while Brain is on its result (it may be about to ask), nor once Brain
	// has moved the Work since the judge read it.
	reading := err == nil && st != nil && st.Review != nil && (st.Review.Handler == nil || st.Review.Handler.EndedAt == nil)
	if u := item.Unowned; u != nil && u.Unasked != "" && !u.UnaskedListed && !reading && !movedSinceJudged(item) &&
		strings.TrimSpace(s.store.withAsk(item).Question) == "" {
		entry.Why, entry.Unmet, entry.Since = NoOwnerUnasked, []string{u.Unasked}, item.UpdatedAt
		return entry, true
	}
	if err != nil || st == nil || st.Status.Terminal() || st.Attempt != nil || st.ActiveAdmission() != nil ||
		strings.TrimSpace(item.Question) != "" {
		return OwnerlessWork{}, false
	}
	entry.revision = st.Revision
	switch {
	case st.Wake != nil:
		if st.Wake.Kind != lifecycle.WakeNamed || st.Wake.Until == nil || now.Before(*st.Wake.Until) {
			return OwnerlessWork{}, false // a producer, or a time, owns it
		}
		ref := st.Wake.Ref
		if ref == "operator:"+item.ID {
			ref = "(nothing named)"
		}
		entry.Why, entry.WaitsFor, entry.Since = NoOwnerWaitEnded, ref, st.Wake.Since
	case item.Kept != nil && item.Kept.Revision == st.Revision && item.Kept.Until != nil:
		// A keep holds only for the revision it judged: any lifecycle change
		// since (a result, Brain's update) retired it.
		if now.Before(*item.Kept.Until) {
			return OwnerlessWork{}, false
		}
		since := item.Kept.At
		if item.Kept.Since != nil {
			since = *item.Kept.Since
		}
		entry.Why, entry.WaitsFor, entry.Since = NoOwnerKeepEnded, item.Kept.Reason, since
	case settleCandidate(item, st, now):
		since := st.UpdatedAt
		if st.Review != nil && st.Review.Handler != nil && st.Review.Handler.EndedAt != nil {
			since = *st.Review.Handler.EndedAt
		}
		unmet, left := unmetResult(item, st)
		switch {
		case unmet:
			entry.Why, entry.Unmet, entry.Since = NoOwnerNotFinished, left, since
		case now.Sub(since) >= WaitDefaultEnd:
			// The closure judge owns a complete result, but one it has not
			// closed or kept for a day (it keeps failing, or the Host has
			// none) has no owner either.
			entry.Why, entry.Since = NoOwnerUnsettled, since
		default:
			return OwnerlessWork{}, false
		}
	default:
		return OwnerlessWork{}, false
	}
	return entry, true
}

// listedBefore says the Work was handed to Brain at this state within the
// last day. One Brain read and left with no owner comes back on the next list
// once a day until it has an owner or is closed (Brain 12-04: otherwise
// "Brain forgot" again). Leftovers are candidates for Brain to decide, once.
func listedBefore(item Work, entry OwnerlessWork, now time.Time) bool {
	if entry.Why == NoOwnerUnchecked {
		return item.Acceptance != nil && item.Acceptance.Listed
	}
	unowned := item.Unowned
	if entry.Why == NoOwnerLeftovers {
		return unowned != nil && unowned.LeftoversListed
	}
	if entry.Why == NoOwnerUnasked {
		return unowned != nil && unowned.UnaskedListed
	}
	return unowned != nil && unowned.ListedAt != nil && unowned.Listed == entry.revision &&
		now.Sub(*unowned.ListedAt) < noOwnerRelistAfter
}

// listedWithNoOwner says the Work went on the no-owner list at its current
// lifecycle revision.
func (s *Service) listedWithNoOwner(workID string) bool {
	item, err := s.store.Work(workID)
	if err != nil || item.Unowned == nil || item.Unowned.ListedAt == nil {
		return false
	}
	st, err := s.store.fsmState(workID)
	return err == nil && st != nil && st.Revision == item.Unowned.Listed
}

// noOwnerWorks lists, oldest first, every Work the next list would carry:
// those not listed at their state yet, and those the unread list carried.
func (s *Service) noOwnerWorks(now time.Time, carried map[string]string) (listed []OwnerlessWork, fresh bool) {
	items, err := s.store.ListWork()
	if err != nil {
		return nil, false
	}
	for _, item := range items {
		why, onUnread := carried[item.ID]
		if onUnread {
			item = unlisted(item, why)
		}
		entry, ok := s.ownerless(item, now)
		if !ok {
			continue
		}
		if !onUnread {
			if listedBefore(item, entry, now) {
				continue
			}
			fresh = true
		}
		entry.Line = s.lastLine(item)
		entry.Age = waitAge(now.Sub(entry.Since))
		entry.WaitsFor = judgeClip(entry.WaitsFor, 120)
		if len(entry.Unmet) > 3 {
			entry.Unmet = append(entry.Unmet[:3:3], fmt.Sprintf("and %d more", len(entry.Unmet)-3))
		}
		// An acceptance gap is one sentence that says what is missing: it is
		// read whole.
		for index := range entry.Unmet {
			if entry.Why != NoOwnerUnchecked && entry.Why != NoOwnerUnasked && entry.TriggerID == "" {
				entry.Unmet[index] = judgeClip(entry.Unmet[index], 60)
			}
		}
		listed = append(listed, entry)
	}
	left, err := s.store.OpenThings()
	if err != nil {
		return nil, false
	}
	for _, thing := range left {
		if len(thing.Open) > 0 || now.Sub(*thing.Since) < thingOpenAfter {
			continue
		}
		if carried[thing.last] != NoOwnerThingOpen {
			if thing.listedAt != nil && now.Sub(*thing.listedAt) < noOwnerRelistAfter {
				continue
			}
			fresh = true
		}
		listed = append(listed, OwnerlessWork{WorkID: thing.last, ThingID: thing.ID, Title: thing.Name, Status: WorkDone, Why: NoOwnerThingOpen,
			Since: *thing.Since, Age: waitAge(now.Sub(*thing.Since))})
	}
	sort.Slice(listed, func(i, j int) bool { return listed[i].Since.Before(listed[j].Since) })
	return listed, fresh
}

// unlisted is the Work as before the unread list took it for why: what is
// listed once goes on the list that replaces an unread one.
func unlisted(item Work, why string) Work {
	switch {
	case why == NoOwnerUnchecked && item.Acceptance != nil:
		item.Acceptance = cloneWorkAcceptance(item.Acceptance)
		item.Acceptance.Listed = false
	case why == NoOwnerLeftovers && item.Unowned != nil:
		item.Unowned = cloneWorkUnowned(item.Unowned)
		item.Unowned.LeftoversListed = false
	case why == NoOwnerUnasked && item.Unowned != nil:
		item.Unowned = cloneWorkUnowned(item.Unowned)
		item.Unowned.UnaskedListed = false
	}
	return item
}

// lastLine is where the Work stands in the person's list, else its newest
// event that is not a progress note.
func (s *Service) lastLine(item Work) string {
	if item.Shown != nil && strings.TrimSpace(item.Shown.Line) != "" {
		return judgeClip(item.Shown.Line, 80)
	}
	events, err := s.store.ListWorkEvents(item.ID)
	if err != nil {
		return ""
	}
	for index := len(events) - 1; index >= 0; index-- {
		if !strings.HasPrefix(events[index].Kind, "progress.") && strings.TrimSpace(events[index].Summary) != "" {
			return judgeClip(events[index].Summary, 80)
		}
	}
	return ""
}

// raiseNoOwner hands Brain the Works with no owner in one event on a list
// Work of its own (no-owner:<time>), each once per state. While Brain has a
// list (delivered or being read) nothing new is raised; a list Brain has not
// been handed yet is replaced by a newer one that carries its Works first,
// unless it is full. A list Brain was handed over a day ago and still holds
// (a delivery the lane quarantined) no longer stops the next one, which
// carries its Works. The marks on the listed Works are the durable record, so
// a restart neither repeats a Work nor loses one.
func (s *Service) raiseNoOwner() error {
	if s == nil || s.store == nil {
		return nil
	}
	now := s.nowUTC()
	last, found, err := s.lastNoOwnerList()
	if err != nil {
		return err
	}
	open := found && last.Status != WorkDone && last.Status != WorkCancelled
	handled, stuck := false, false
	if open {
		if claimedAt, ok := listClaimedAt(s, last.ID); ok {
			handled, stuck = true, now.Sub(claimedAt) >= WaitDefaultEnd
		}
	}
	if handled && !stuck {
		return nil // Brain has it; what is new waits for the next list
	}
	carried := map[string]string{} // Work id -> why the unread list has it
	if open {
		brief, err := s.noOwnerBriefOf(last.ID)
		if err != nil {
			return err
		}
		for _, entry := range brief.Works {
			carried[entry.WorkID] = entry.Why
		}
		if !handled && len(brief.Works) >= noOwnerListLimit {
			return s.deliverNoOwnerList(last.ID) // full: the rest wait for the next list
		}
	}
	listed, fresh := s.noOwnerWorks(now, carried)
	fresh = fresh || (stuck && len(listed) > 0)
	if !fresh {
		if open && !handled {
			return s.deliverNoOwnerList(last.ID)
		}
		return nil
	}
	if open && !handled {
		if _, err := s.CloseWork(WorkCloseRequest{
			WorkID: last.ID, ExpectedRevision: last.Revision, Status: WorkCancelled,
			Actor: lifecycle.ActorRuntime, Reason: "Replaced by a newer list of Works with no owner.",
		}); err != nil && !errors.Is(err, ErrWorkCleanupPending) {
			return err
		}
	}
	// What the older list carried comes first: those Works are marked listed,
	// so one cut off here would never be listed again.
	sort.SliceStable(listed, func(i, j int) bool { return carried[listed[i].WorkID] != "" && carried[listed[j].WorkID] == "" })
	more := 0
	if len(listed) > noOwnerListLimit {
		listed, more = listed[:noOwnerListLimit], len(listed)-noOwnerListLimit
	}
	id := noOwnerWorkPrefix + now.UTC().Format("20060102T150405Z")
	if _, _, err := s.store.EnsureWork(Work{
		ID: id, Title: "Works with no owner", CompletionPolicy: CompletionBounded,
		Objective:  "Give each listed Work an owner or close it.",
		NextAction: noOwnerNext,
	}); err != nil {
		return err
	}
	details, err := json.Marshal(noOwnerBrief{Works: listed, More: more})
	if err != nil {
		return err
	}
	if _, _, err := s.store.AppendWorkEvent(WorkEvent{
		WorkID: id, Kind: noOwnerEventKind, DedupeKey: id, SourceName: "Work owners",
		Summary: noOwnerSummary(listed, more), DetailsJSON: string(details),
		PayloadRef: "mewla brain work list --json", Actionable: true,
	}); err != nil {
		return err
	}
	for _, entry := range listed {
		if err := s.store.markListed(entry, now); err != nil {
			return err
		}
	}
	return s.deliverNoOwnerList(id)
}

const noOwnerNext = "For each Work listed, give it one owner or close it: close it if it is finished (work update -status done, or cancelled); send its Worker on, or spawn one; ask the person with -question when only they can decide; set -status waiting -wait-for \"<what>\" -until <time> when something will come; or give a leftover its own Work, calendar item or question. " + uncheckedNext + " " + unaskedNext + " " + thingOpenNext + " " + triggerNext

// thingOpenNext is what Brain does with a thing whose Works are all closed.
const thingOpenNext = "For one listed as thing_open (every Work of the thing thing_id is closed): mewla brain thing close -id <thing_id> when it is finished, or spawn its next Work with -thing <thing_id>."

// unaskedNext is what Brain does with a Work that waits on the person unasked.
const unaskedNext = "For one listed as unasked (it waits on something only the person can do, and nothing asks them): ask them, in a mewla-ask block of your reply (todo for something to do) or with -question; or, when they already answered, declined or put it off, say so: mewla brain work event -id <id> -kind ask.kept -summary \"<why they are not asked>\"."

// uncheckedNext is what Brain does with an acceptance gap (why unchecked).
const uncheckedNext = "For one listed as unchecked (you closed it or relayed its result on less than the Review policy, the person's own bar or the Work's acceptance asks for): reopen it and send its Worker to check what is missing (an independent Worker only for a specific risk), or, when what you checked is enough, keep it and say why: mewla brain work event -id <id> -kind acceptance.kept -summary \"<why it is enough>\"."

// markListed records that Brain was handed the Work at its state.
func (s *Store) markListed(entry OwnerlessWork, at time.Time) error {
	if entry.Why == NoOwnerThingOpen {
		return s.markThingListed(entry.ThingID, at)
	}
	return s.updateWorkProgressLocked(entry.WorkID, func(item *Work) (*WorkEvent, bool) {
		next := cloneWorkUnowned(item.Unowned)
		if next == nil {
			next = &WorkUnowned{}
		}
		if entry.Why == NoOwnerUnchecked {
			if item.Acceptance != nil {
				item.Acceptance = cloneWorkAcceptance(item.Acceptance)
				item.Acceptance.Listed = true
			}
			return nil, false
		}
		switch entry.Why {
		case NoOwnerLeftovers:
			next.LeftoversListed = true
		case NoOwnerUnasked:
			next.UnaskedListed = true
		default:
			listedAt := at
			next.Listed, next.ListedAt = entry.revision, &listedAt
		}
		item.Unowned = next
		return nil, false
	})
}

// noteLeftovers keeps what the progress judge read as left undone in a Work
// that closed done, once: the first reading of how it ended is the one listed.
func noteLeftovers(item *Work, leftovers []string) {
	var kept []string
	for _, leftover := range leftovers {
		if leftover = judgeClip(leftover, 120); leftover != "" {
			kept = append(kept, leftover)
		}
	}
	if item.Status != WorkDone || len(kept) == 0 || (item.Unowned != nil && len(item.Unowned.Leftovers) > 0) {
		return
	}
	next := cloneWorkUnowned(item.Unowned)
	if next == nil {
		next = &WorkUnowned{}
	}
	if len(kept) > 5 {
		kept = kept[:5]
	}
	next.Leftovers = kept
	item.Unowned = next
}

// noteUnasked keeps what the progress judge read an open Work to wait on the
// person for. Said in other words it is the same wait, listed once; when the
// judge no longer reads one, the next is a new one.
func noteUnasked(item *Work, unasked string) {
	unasked = judgeClip(judgedAsk(unasked), unaskedMax)
	if item.Status == WorkDone {
		unasked = "" // what is left of a closed Work is a leftover
	}
	had := item.Unowned != nil && item.Unowned.Unasked != ""
	if unasked == "" && !had || had && unasked != "" && item.Unowned.UnaskedListed {
		return
	}
	next := cloneWorkUnowned(item.Unowned)
	if next == nil {
		next = &WorkUnowned{}
	}
	next.Unasked, next.UnaskedListed = unasked, false
	item.Unowned = next
}

// movedSinceJudged says Brain has put the Work elsewhere (asked, parked,
// answered) since the progress judge last read it.
func movedSinceJudged(item Work) bool {
	p := item.Progress
	return p != nil && p.Seen != nil && p.Judged != nil && p.Seen.Brain != p.Judged.Brain
}

// deliverNoOwnerList opens the list's Review once its event is recorded. A
// list with no event (a restart cut it short) is cancelled.
func (s *Service) deliverNoOwnerList(id string) error {
	events, err := s.store.ListWorkEvents(id)
	if err != nil {
		return err
	}
	var recorded *WorkEvent
	for index := range events {
		if events[index].DedupeKey == id {
			recorded = &events[index]
		}
	}
	if recorded == nil {
		item, err := s.store.Work(id)
		if err != nil {
			return err
		}
		_, err = s.CloseWork(WorkCloseRequest{WorkID: id, ExpectedRevision: item.Revision, Status: WorkCancelled,
			Actor: lifecycle.ActorRuntime, Reason: "The list was never written."})
		if errors.Is(err, ErrWorkCleanupPending) {
			err = nil
		}
		return err
	}
	if recorded.HandledAt != nil || recorded.DiscardedAt != nil {
		return nil
	}
	st, err := s.store.fsmState(id)
	if err != nil || st == nil || st.Status.Terminal() || st.Review != nil {
		return err // an earlier event is with Brain, or this one is
	}
	if _, err := s.store.FSM().OpenReviewEvent(lifecycle.WorkID(id), recorded.Kind, recorded.ID, recorded.ID); err != nil {
		return err
	}
	if err := s.store.SyncWorkProjection(id); err != nil {
		return err
	}
	_, err = s.ReconcileHostLane()
	return err
}

// noOwnerBrief is the list Brain reads in the event (no_owner).
type noOwnerBrief struct {
	Works []OwnerlessWork `json:"works"`
	More  int             `json:"more,omitempty"`
}

func (s *Service) noOwnerBriefOf(id string) (noOwnerBrief, error) {
	events, err := s.store.ListWorkEvents(id)
	if err != nil {
		return noOwnerBrief{}, err
	}
	var brief noOwnerBrief
	for _, event := range events {
		if event.DedupeKey == id && event.Kind == noOwnerEventKind {
			if err := json.Unmarshal([]byte(event.DetailsJSON), &brief); err != nil {
				return noOwnerBrief{}, err
			}
		}
	}
	return brief, nil
}

func noOwnerSummary(listed []OwnerlessWork, more int) string {
	unchecked := 0
	for _, entry := range listed {
		if entry.Why == NoOwnerUnchecked {
			unchecked++
		}
	}
	count := len(listed) + more
	switch {
	case unchecked == 0:
		noun := "Works have"
		if count == 1 {
			noun = "Work has"
		}
		return fmt.Sprintf("%d %s no owner. Give each one an owner or close it.", count, noun)
	case unchecked == count:
		noun := "Works were"
		if count == 1 {
			noun = "Work was"
		}
		return fmt.Sprintf("%d %s accepted on less than a bar asks for. Have what is missing checked, or say why it is enough.", count, noun)
	}
	return fmt.Sprintf("%d Works need you: %d with no owner (give each one or close it), %d accepted on less than a bar asks for (have it checked, or say why it is enough).", count, count-unchecked, unchecked)
}

// lastNoOwnerList is the newest no-owner list Work.
func (s *Service) lastNoOwnerList() (Work, bool, error) {
	items, err := s.store.ListWork()
	if err != nil {
		return Work{}, false, err
	}
	var last Work
	found := false
	for _, item := range items {
		if strings.HasPrefix(item.ID, noOwnerWorkPrefix) && (!found || item.CreatedAt.After(last.CreatedAt)) {
			last, found = item, true
		}
	}
	return last, found, nil
}

// listClaimedAt says Brain has the list (claimed, delivered or being read)
// and since when.
func listClaimedAt(s *Service, id string) (time.Time, bool) {
	st, err := s.store.fsmState(id)
	if err != nil || st == nil || st.Review == nil || st.Review.Handler == nil {
		return time.Time{}, false
	}
	return st.Review.Handler.ClaimedAt, true
}

// listReading says Brain is reading a list right now.
func listReading(s *Service, id string) bool {
	st, err := s.store.fsmState(id)
	if err != nil || st == nil || st.Review == nil || st.Review.Handler == nil {
		return false
	}
	return st.Review.Handler.EndedAt == nil
}

// noOwnerDetails is the list a no-owner event carries (and, from before
// 12-04, an overdue-waits event).
func noOwnerDetails(kind, details string) json.RawMessage {
	if (kind != noOwnerEventKind && kind != overdueEventKind) || !json.Valid([]byte(details)) {
		return nil
	}
	return json.RawMessage(strings.TrimSpace(details))
}

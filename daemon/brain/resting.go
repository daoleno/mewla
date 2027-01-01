package brain

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
)

// A closed Work's events and Turns are hardly ever looked at again, and on a
// long-lived Brain they are most of its history (12-31: 73 of 94 thousand
// events, 27 of 36 thousand Turns). Once a Work has been closed for a week it
// rests: its row stays in the committed image, its events and Turns are only
// in the database, and memory keeps a mark of each for whoever looks across
// all of history (the chat's places, a Session's current Turn).
//
//   - A read of a resting Work reads the database (workRowsLocked). It leaves
//     the image as it is.
//   - A write names its Work (loadPresentationLocked, or whole on the writer's
//     copy), which reads the Work's rows back into the image it commits from.
//   - A write that did not is refused, all of it: the commit checks every row
//     it writes, and adds events and Turns with a plain INSERT, so nothing
//     that memory did not know of is ever written over. A row of either is
//     never deleted.
//   - A Session's current Turn is in memory whenever any of its Turns is, so
//     whoever has one can tell that a newer one took the Session.
//
// Nothing in the database says which Works rest: an older version reads all
// of it, as it always did.
var restAfter = 7 * 24 * time.Hour

// restEvery is how often Works closed long enough are put to rest, and with
// them again those a read or write brought back.
const restEvery = time.Hour

// restAtOnce puts every closed Work to rest with each commit. Tests set it, so
// that all of them read and write Works that rest.
var restAtOnce bool

// errWorkResting is a write to a Work whose rows were not read first.
var errWorkResting = errors.New("brain: write to a resting Work that was not read back")

// turnMark is what memory keeps of a resting Turn.
type turnMark struct {
	SessionID, TurnID, WorkID string
	AcceptedAt                time.Time
	SettledAt                 *time.Time
	Status                    watcher.TurnStatus
	SignalProtocol            bool
	HostHandling              bool
	Reclaimed                 bool
}

func markOfTurn(turn *TurnRecord) turnMark {
	return turnMark{
		SessionID: turn.SessionID, TurnID: turn.TurnID, WorkID: turn.WorkID,
		AcceptedAt: turn.AcceptedAt, SettledAt: turn.SettledAt, Status: turn.Status,
		SignalProtocol: turn.SignalProtocol, HostHandling: turn.HostHandling, Reclaimed: turn.Reclaimed,
	}
}

// newer orders a Session's Turns as currentTurnForSession does.
func (m turnMark) newer(than turnMark) bool {
	return m.AcceptedAt.After(than.AcceptedAt) || m.AcceptedAt.Equal(than.AcceptedAt) && m.TurnID > than.TurnID
}

// eventMark is what the readers of all of history look for in an event.
type eventMark struct {
	at   time.Time
	says eventSays
	// session is the Session of a result or a person's message.
	session string
	// settled is when the event was handled by closing its Work.
	settled *time.Time
}

type eventSays uint8

const (
	saysClosed   eventSays = 1 << iota // the Work was closed
	saysWrote                          // the person wrote about the Work
	saysAnswered                       // and answered what it asked
	saysResult                         // a result came back
	saysFailed                         // it was a failure
	saysEnded                          // the Session's Turn ended with it
	saysMessage                        // the person wrote to the Session
)

func markOfEvent(event *WorkEvent) (eventMark, bool) {
	mark := eventMark{at: event.CreatedAt}
	switch event.Kind {
	case "brain.work_closed":
		mark.says = saysClosed
	case personMessageKind:
		mark.says, mark.session = saysMessage, strings.TrimPrefix(event.PayloadRef, "session:")
	case "user.replied":
		mark.says = saysWrote
		var details replyDetails
		if json.Unmarshal([]byte(event.DetailsJSON), &details) == nil && strings.TrimSpace(details.Question) != "" {
			mark.says |= saysAnswered
		}
	default:
		if isWorkResultRow(event.Kind) {
			mark.says = saysResult
		}
		switch event.Kind {
		case "session.failed", "turn_failed":
			mark.says |= saysFailed
			fallthrough
		case "session.done", "turn_done", "turn_lost":
			if id, ok := strings.CutPrefix(event.PayloadRef, "session:"); ok {
				mark.says, mark.session = mark.says|saysEnded, id
			}
		}
	}
	if event.HandledAt != nil && (event.Disposition == WorkDispositionComplete || event.Disposition == WorkDispositionCancel) {
		mark.settled = event.HandledAt
	}
	return mark, mark.says != 0 || mark.settled != nil
}

// isWorkResultRow says whether an event is a result coming back, as its own
// row or as the review of one.
func isWorkResultRow(kind string) bool {
	return isProjectedWorkResultEvent(kind) || kind == "turn_done" || kind == "turn_failed" || kind == "turn_lost"
}

// restingWork is what memory keeps of a Work that rests.
type restingWork struct {
	turns  []turnMark  // by Session and Turn
	events []eventMark // oldest first
	// result is its newest result event, by sequence; newest its last event's
	// sequence.
	result   string
	resultAt uint64
	newest   uint64
}

// restingWorks are the Works of one committed image that rest. It is replaced,
// never changed, as the image is.
type restingWorks struct {
	works map[string]*restingWork
	// current is the current Turn of each Session that has no Turn in memory.
	current map[string]turnMark
}

func (r *restingWorks) of(workID string) *restingWork {
	if r == nil {
		return nil
	}
	return r.works[workID]
}

// with is a Work and those whose Turns have to be in memory when its are.
func (r *restingWorks) with(workID string) []string {
	found := map[string]bool{workID: true}
	list := []string{workID}
	for at := 0; at < len(list); at++ {
		for _, turn := range r.works[list[at]].turns {
			if current, ok := r.current[turn.SessionID]; ok && !found[current.WorkID] {
				found[current.WorkID] = true
				list = append(list, current.WorkID)
			}
		}
	}
	return list
}

func (r *restingWorks) without(workIDs []string) *restingWorks {
	next := &restingWorks{works: maps.Clone(r.works), current: maps.Clone(r.current)}
	for _, id := range workIDs {
		for _, turn := range r.works[id].turns {
			delete(next.current, turn.SessionID)
		}
		delete(next.works, id)
	}
	return next
}

// eachTurn visits a mark of every Turn there is.
func (d *presentationDatabase) eachTurn(visit func(turnMark)) {
	for index := range d.BrainTurns {
		visit(markOfTurn(&d.BrainTurns[index]))
	}
	if d.resting != nil {
		for _, work := range d.resting.works {
			for _, turn := range work.turns {
				visit(turn)
			}
		}
	}
}

// eachEvent visits a mark of every event there is that says one of those
// things, a Work's oldest first.
func (d *presentationDatabase) eachEvent(visit func(workID string, mark eventMark)) {
	for index := range d.BrainWorkEvents {
		if mark, ok := markOfEvent(&d.BrainWorkEvents[index]); ok {
			visit(d.BrainWorkEvents[index].WorkID, mark)
		}
	}
	if d.resting != nil {
		for id, work := range d.resting.works {
			for _, mark := range work.events {
				visit(id, mark)
			}
		}
	}
}

// currentTurnMark is currentTurnForSession for a Session whose Works may all
// rest.
func currentTurnMark(database presentationDatabase, sessionID string) (turnMark, bool) {
	if turn, found := currentTurnForSession(database, sessionID); found {
		return markOfTurn(&turn), true
	}
	if database.resting == nil {
		return turnMark{}, false
	}
	turn, found := database.resting.current[sessionID]
	return turn, found
}

// whole reads a Work's rows back into the writer's copy, and into the image it
// commits from, when the Work rests.
func (d *presentationDatabase) whole(workID string) error {
	if d.resting.of(workID) == nil {
		return nil
	}
	if d.store == nil {
		return fmt.Errorf("%w: %s", errWorkResting, workID)
	}
	ids := d.resting.with(workID)
	events, turns, err := readWorkRows(d.store.db, d.resting, ids)
	if err != nil {
		return err
	}
	base := d.store.presentation
	if d.base != nil {
		base = *d.base
	}
	base.resting = d.resting.without(ids)
	base.BrainWorkEvents = append(slices.Clone(base.BrainWorkEvents), events...)
	base.BrainTurns = append(slices.Clone(base.BrainTurns), turns...)
	sortWorkEvents(base.BrainWorkEvents)
	sortTurns(base.BrainTurns)
	d.base, d.resting = &base, base.resting
	// At the end: the writer may hold the position of a row.
	d.BrainWorkEvents = append(d.BrainWorkEvents, events...)
	d.BrainTurns = append(d.BrainTurns, turns...)
	return nil
}

// addTurn adds a new Turn, whose Session's current one has to be in memory.
func (d *presentationDatabase) addTurn(turn TurnRecord) error {
	if d.resting != nil {
		if current, ok := d.resting.current[turn.SessionID]; ok {
			if current.newer(markOfTurn(&turn)) {
				if err := d.whole(current.WorkID); err != nil {
					return err
				}
			} else {
				// The new one is the current Turn, and it is in memory.
				d.resting = &restingWorks{works: d.resting.works, current: maps.Clone(d.resting.current)}
				delete(d.resting.current, turn.SessionID)
			}
		}
	}
	d.BrainTurns = append(d.BrainTurns, turn)
	d.noteTurnAppended()
	return nil
}

// wholeForTurnLocked is whole for the Work of one exact Turn.
func (s *Store) wholeForTurnLocked(database *presentationDatabase, sessionID, turnID string) error {
	if database.resting == nil || database.turnIndexOf(sessionID, turnID) >= 0 {
		return nil
	}
	turn, found, err := readTurn(s.db, sessionID, turnID)
	if err != nil || !found {
		return err
	}
	return database.whole(turn.WorkID)
}

// readWorkEvents reads the events of Works, oldest first.
func readWorkEvents(db *sql.DB, workIDs []string) ([]WorkEvent, error) {
	var events []WorkEvent
	for _, id := range workIDs {
		if err := scanBodies(db, `SELECT body FROM pres_event WHERE work_id = ?`, func(body []byte) error {
			event, err := decodeRow[WorkEvent](body)
			events = append(events, event)
			return err
		}, id); err != nil {
			return nil, fmt.Errorf("read events of Work %s: %w", id, err)
		}
	}
	sortWorkEvents(events)
	return events, nil
}

// readWorkRows reads the events and Turns of resting Works.
func readWorkRows(db *sql.DB, resting *restingWorks, workIDs []string) ([]WorkEvent, []TurnRecord, error) {
	events, err := readWorkEvents(db, workIDs)
	if err != nil {
		return nil, nil, err
	}
	var turns []TurnRecord
	for _, id := range workIDs {
		for _, mark := range resting.of(id).turns {
			turn, found, err := readTurn(db, mark.SessionID, mark.TurnID)
			if err == nil && !found {
				err = sql.ErrNoRows
			}
			if err != nil {
				return nil, nil, fmt.Errorf("read Turn %s of Work %s: %w", mark.TurnID, id, err)
			}
			turns = append(turns, turn)
		}
	}
	sortTurns(turns)
	return events, turns, nil
}

func readTurn(db *sql.DB, sessionID, turnID string) (TurnRecord, bool, error) {
	return readRow[TurnRecord](db, `SELECT body FROM pres_turn WHERE session_id = ? AND turn_id = ?`, sessionID, turnID)
}

func readRow[T any](db *sql.DB, query string, args ...any) (T, bool, error) {
	var row T
	var body string
	err := db.QueryRow(query, args...).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return row, false, nil
	}
	if err == nil {
		row, err = decodeRow[T]([]byte(body))
	}
	return row, err == nil, err
}

// workImageLocked is the committed image for a reader of one Work: with only
// that Work's rows when it rests.
func (s *Store) workImageLocked(workID string) (presentationDatabase, error) {
	database := s.readPresentationLocked()
	if database.resting.of(workID) == nil {
		return database, nil
	}
	events, turns, err := readWorkRows(s.db, database.resting, []string{workID})
	if err != nil {
		return presentationDatabase{}, err
	}
	database.BrainWorkEvents, database.BrainTurns = events, turns
	return database, nil
}

// eventsWithLocked are the events in memory and, after them, those of the
// Works that rest among these.
func (s *Store) eventsWithLocked(workIDs iter.Seq[string]) ([]WorkEvent, error) {
	database := s.readPresentationLocked()
	var ids []string
	for id := range workIDs {
		if database.resting.of(id) != nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return database.BrainWorkEvents, nil
	}
	events, err := readWorkEvents(s.db, ids)
	return slices.Concat(database.BrainWorkEvents, events), err
}

// turnLocked is one exact Turn, wherever it is.
func (s *Store) turnLocked(sessionID, turnID string) (*TurnRecord, bool, error) {
	turns, err := s.turnRecordsLocked()
	if err != nil {
		return nil, false, err
	}
	if turn, found := turns.exact[turnRecordKey(sessionID, turnID)]; found {
		return turn, true, nil
	}
	if s.presentation.resting == nil {
		return nil, false, nil
	}
	turn, found, err := readTurn(s.db, sessionID, turnID)
	return &turn, found, err
}

// canRest says whether a Work's row allows it to rest.
func canRest(item Work, now time.Time) bool {
	return (item.Status == WorkDone || item.Status == WorkCancelled) && (restAtOnce || now.Sub(item.UpdatedAt) >= restAfter) &&
		item.Review == nil && item.Wake == nil && item.AttemptSessionID == ""
}

// settledInLifecycle says whether a Work's row and Turns are what Lifecycle
// makes of them, so that a start has nothing to repair (rebuildFSMProjections).
func settledInLifecycle(item Work, st *lifecycle.State, turns []turnMark) bool {
	if st == nil || !st.Status.Terminal() || st.TerminalAt == nil || st.Revision != item.Revision || item.TerminalRevision != st.Revision ||
		st.Review != nil || st.Wake != nil || st.Attempt != nil || st.ActiveAdmission() != nil {
		return false
	}
	for _, admission := range st.Admissions {
		if admission != nil && admission.Status == lifecycle.AdmissionAccepted && !slices.ContainsFunc(turns, func(turn turnMark) bool {
			return turn.SessionID == admission.SessionID && turn.TurnID == string(admission.ResultTurnToken)
		}) {
			return false
		}
	}
	return true
}

// keepInMemory takes out of candidates each Work a Session still needs in
// memory: one whose Worker is owed its teardown (CompletedOwnedTurns), and one
// with the current Turn of a Session that has another in memory.
func keepInMemory(candidates map[string]*restingWork, inMemory, current map[string]turnMark) {
	var keep []string
	for _, turn := range current {
		if candidates[turn.WorkID] == nil {
			continue
		}
		_, held := inMemory[turn.SessionID]
		if held || !turn.HostHandling && turn.SignalProtocol && !turn.Reclaimed {
			keep = append(keep, turn.WorkID)
		}
	}
	for len(keep) > 0 {
		id := keep[len(keep)-1]
		keep = keep[:len(keep)-1]
		work := candidates[id]
		if work == nil {
			continue
		}
		delete(candidates, id)
		for _, turn := range work.turns {
			if _, held := inMemory[turn.SessionID]; !held {
				inMemory[turn.SessionID] = turn
				keep = append(keep, current[turn.SessionID].WorkID)
			}
		}
	}
}

func noteCurrent(current map[string]turnMark, turn turnMark) {
	if known, ok := current[turn.SessionID]; !ok || turn.newer(known) {
		current[turn.SessionID] = turn
	}
}

// readLiveImage is readPresentationImage with the Works that may rest already
// at rest: their events and Turns are read once, for the marks, and let go.
func readLiveImage(db *sql.DB, now time.Time) (presentationDatabase, int64, error) {
	candidates := map[string]*restingWork{}
	database, generation, err := readPresentationRows(db, func(works []Work, database *presentationDatabase) error {
		for _, item := range works {
			if canRest(item, now) {
				candidates[item.ID] = &restingWork{}
			}
		}
		// Read by every core at once: candidates does not change meanwhile.
		type readEvent struct {
			event *WorkEvent
			rests restingEvent
		}
		events, err := decodeRowsWith(db, `SELECT body FROM pres_event`, func(body []byte) (readEvent, error) {
			event, err := decodeRow[WorkEvent](body)
			if err != nil || candidates[event.WorkID] == nil {
				return readEvent{event: &event}, err
			}
			return readEvent{rests: restEvent(&event)}, nil
		})
		if err != nil {
			return fmt.Errorf("read Brain Work events: %w", err)
		}
		type readTurn struct {
			turn *TurnRecord
			mark turnMark
		}
		turns, err := decodeRowsWith(db, `SELECT body FROM pres_turn`, func(body []byte) (readTurn, error) {
			turn, err := decodeRow[TurnRecord](body)
			if err != nil || candidates[turn.WorkID] == nil {
				return readTurn{turn: &turn, mark: markOfTurn(&turn)}, err
			}
			return readTurn{mark: markOfTurn(&turn)}, nil
		})
		if err != nil {
			return fmt.Errorf("read Brain turns: %w", err)
		}
		all := &restingWorks{works: maps.Clone(candidates), current: map[string]turnMark{}}
		current, inMemory := map[string]turnMark{}, map[string]turnMark{}
		// Each row was decoded with its own copy of these.
		names := map[string]string{}
		name := func(of string) string {
			if known, ok := names[of]; ok {
				return known
			}
			names[of] = of
			return of
		}
		for _, read := range turns {
			read.mark.SessionID, read.mark.WorkID = name(read.mark.SessionID), name(read.mark.WorkID)
			noteCurrent(current, read.mark)
			if read.turn != nil {
				database.BrainTurns = append(database.BrainTurns, *read.turn)
				inMemory[read.mark.SessionID] = read.mark
			} else {
				work := candidates[read.mark.WorkID]
				work.turns = append(work.turns, read.mark)
			}
		}
		slices.SortFunc(events, func(a, b readEvent) int {
			if a.event != nil || b.event != nil {
				return cmp.Compare(btoi(a.event == nil), btoi(b.event == nil))
			}
			return cmp.Or(a.rests.mark.at.Compare(b.rests.mark.at), strings.Compare(a.rests.id, b.rests.id))
		})
		var keep []string
		for _, read := range events {
			if read.event != nil {
				database.BrainWorkEvents = append(database.BrainWorkEvents, *read.event)
				continue
			}
			read.rests.mark.session = name(read.rests.mark.session)
			candidates[read.rests.workID].note(read.rests)
			if read.rests.actionable {
				keep = append(keep, read.rests.workID)
			}
		}
		for _, id := range keep {
			if work := candidates[id]; work != nil {
				delete(candidates, id)
				for _, turn := range work.turns {
					inMemory[turn.SessionID] = turn
				}
			}
		}
		keepInMemory(candidates, inMemory, current)
		maps.DeleteFunc(current, func(session string, _ turnMark) bool { _, held := inMemory[session]; return held })
		var back []string
		for id := range all.works {
			if candidates[id] == nil {
				back = append(back, id)
			}
		}
		moreEvents, moreTurns, err := readWorkRows(db, all, back)
		if err != nil {
			return err
		}
		database.BrainWorkEvents = slices.Concat(database.BrainWorkEvents, moreEvents)
		database.BrainTurns = slices.Concat(database.BrainTurns, moreTurns)
		if len(candidates) > 0 {
			database.resting = &restingWorks{works: candidates, current: current}
		}
		return nil
	})
	return database, generation, err
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// restWorksLocked puts Works to rest that may.
func (s *Store) restWorksLocked(now time.Time) {
	image := s.presentation
	candidates := map[string]*restingWork{}
	for _, item := range image.BrainWork {
		if canRest(item, now) && image.resting.of(item.ID) == nil {
			candidates[item.ID] = &restingWork{}
		}
	}
	if len(candidates) == 0 {
		return
	}
	for index := range image.BrainWorkEvents {
		if event := &image.BrainWorkEvents[index]; candidates[event.WorkID] != nil {
			if event.Actionable {
				delete(candidates, event.WorkID)
				continue
			}
			candidates[event.WorkID].note(restEvent(event))
		}
	}
	current := map[string]turnMark{}
	if image.resting != nil {
		current = maps.Clone(image.resting.current)
	}
	for index := range image.BrainTurns {
		mark := markOfTurn(&image.BrainTurns[index])
		noteCurrent(current, mark)
		if work := candidates[mark.WorkID]; work != nil {
			work.turns = append(work.turns, mark)
		}
	}
	for _, item := range image.BrainWork {
		if work := candidates[item.ID]; work != nil {
			if st, err := s.fsmState(item.ID); err != nil || !settledInLifecycle(item, st, work.turns) {
				delete(candidates, item.ID)
			}
		}
	}
	inMemory := map[string]turnMark{}
	for index := range image.BrainTurns {
		if turn := &image.BrainTurns[index]; candidates[turn.WorkID] == nil {
			inMemory[turn.SessionID] = markOfTurn(turn)
		}
	}
	keepInMemory(candidates, inMemory, current)
	if len(candidates) == 0 {
		return
	}
	resting := &restingWorks{works: candidates, current: current}
	if image.resting != nil {
		maps.Copy(resting.works, image.resting.works)
	}
	maps.DeleteFunc(resting.current, func(session string, _ turnMark) bool { _, held := inMemory[session]; return held })
	image.BrainWorkEvents = kept(image.BrainWorkEvents, func(event *WorkEvent) bool { return resting.works[event.WorkID] == nil })
	image.BrainTurns = kept(image.BrainTurns, func(turn *TurnRecord) bool { return resting.works[turn.WorkID] == nil })
	image.resting = resting
	s.presentation = image
	s.presentationSeq++
	s.turnCache = turnReadCache{}
	s.aliasSnapshotSet = false
}

// restingEvent is an event of a Work about to rest.
type restingEvent struct {
	id, workID string
	sequence   uint64
	mark       eventMark
	marked     bool
	result     bool
	actionable bool
}

func restEvent(event *WorkEvent) restingEvent {
	out := restingEvent{id: event.ID, workID: event.WorkID, sequence: event.Sequence,
		result: isProjectedWorkResultEvent(event.Kind), actionable: event.Actionable}
	out.mark, out.marked = markOfEvent(event)
	out.mark.at = event.CreatedAt
	return out
}

func (w *restingWork) note(event restingEvent) {
	if event.marked {
		w.events = append(w.events, event.mark)
	}
	if event.result && event.sequence > w.resultAt {
		w.result, w.resultAt = event.id, event.sequence
	}
	w.newest = max(w.newest, event.sequence)
}

// kept is a table of just the rows that stay, with room for no others.
func kept[T any](rows []T, stays func(*T) bool) []T {
	count := 0
	for index := range rows {
		if stays(&rows[index]) {
			count++
		}
	}
	out := make([]T, 0, count)
	for index := range rows {
		if stays(&rows[index]) {
			out = append(out, rows[index])
		}
	}
	return out
}

func sortWorkEvents(events []WorkEvent) {
	sort.Slice(events, func(left, right int) bool {
		if events[left].CreatedAt.Equal(events[right].CreatedAt) {
			return events[left].ID < events[right].ID
		}
		return events[left].CreatedAt.Before(events[right].CreatedAt)
	})
}

func sortTurns(turns []TurnRecord) {
	sort.Slice(turns, func(left, right int) bool {
		if turns[left].SessionID == turns[right].SessionID {
			return turns[left].TurnID < turns[right].TurnID
		}
		return turns[left].SessionID < turns[right].SessionID
	})
}

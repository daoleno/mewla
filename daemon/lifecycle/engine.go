package lifecycle

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/sqlitedb"
)

// Engine is the single serial authority for Work lifecycle state. Every
// mutation is a command: validate against reduced state, append events to the
// canonical log, apply them. Modules never write state directly (I1).
type Engine struct {
	db *sql.DB

	// mu serializes commands. works is the resident read model of lc_work:
	// every command commits to the database first and only then replaces its
	// Work here, so a failed commit leaves memory and disk unchanged. The Event
	// log is not resident; it is read by index (see store.go).
	mu      sync.Mutex
	works   map[WorkID]*State
	nextSeq uint64
	// sourcesAway are the ended Works whose SeenSources is not in memory;
	// sourcesUsed is when a command last needed one that is (sources.go).
	sourcesAway map[WorkID]bool
	sourcesUsed map[WorkID]time.Time

	nowMu sync.Mutex
	now   func() time.Time
	wake  chan struct{}
}

// SetNow replaces the engine clock. Callers bind a shared clock so supervisor
// decisions and event timestamps stay consistent with the embedding process.
func (e *Engine) SetNow(fn func() time.Time) {
	if fn == nil {
		return
	}
	e.nowMu.Lock()
	e.now = fn
	e.nowMu.Unlock()
}

func (e *Engine) nowUTC() time.Time {
	e.nowMu.Lock()
	fn := e.now
	e.nowMu.Unlock()
	if fn == nil {
		return time.Now()
	}
	return fn()
}

// Open loads the lifecycle tables of db, creating them when absent. The
// database is the one canonical image: there is no second log to replay.
func Open(db *sql.DB) (*Engine, error) {
	if err := sqlitedb.Migrate(db, schemaComponent, schemaSteps); err != nil {
		return nil, err
	}
	works, nextSeq, err := loadWorks(db)
	if err != nil {
		return nil, err
	}
	e := &Engine{
		db: db, works: works, nextSeq: nextSeq, now: time.Now, wake: make(chan struct{}, 1),
		sourcesAway: map[WorkID]bool{}, sourcesUsed: map[WorkID]time.Time{},
	}
	for id, st := range works {
		if terminal(st) {
			e.sourcesAway[id] = true
		}
	}
	return e, nil
}

func (e *Engine) newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("lifecycle: id generation failed: %v", err))
	}
	return hex.EncodeToString(b[:])
}

func (e *Engine) dispatch(id WorkID, build func(st *State, now time.Time) ([]Event, error)) (*State, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a := e.works[id]
	if a == nil {
		return nil, ErrUnknownWork
	}
	if err := e.needSourcesLocked(a); err != nil {
		return a.cloneView(), err
	}

	events, err := build(a, e.nowUTC())
	if err != nil {
		return a.cloneView(), err
	}
	events = unseenSourceEvents(a, events)
	if len(events) == 0 {
		return a.cloneView(), nil
	}
	next := a.Clone()
	nextSeq := e.nextSeq
	for i := range events {
		events[i].Seq = nextSeq
		nextSeq++
		next = Reduce(next, events[i])
	}
	moved, movedEvents, nextSeq := e.sessionMovedOnLocked(a, next, nextSeq)
	if err := commit(e.db, append([]*State{next}, moved...), append(events, movedEvents...), nextSeq); err != nil {
		return a.cloneView(), err
	}
	e.works[id], e.nextSeq = next, nextSeq
	for _, other := range moved {
		e.works[other.ID] = other
	}
	e.signalWake()
	return next.cloneView(), nil
}

// sessionMovedOnLocked releases as lost, in the same commit, the Attempts of
// other Works on the Session a new Attempt of next was just admitted on. A
// Session runs one turn at a time, so their turns are over without a report.
// Held, two Works named one Session, which the presentation refuses, and
// every later write failed with it: sends to other Works, sweeps, progress
// (12-11: Brain's Session kept a closed sub-Worker's Work for an hour).
func (e *Engine) sessionMovedOnLocked(before, next *State, seq uint64) ([]*State, []Event, uint64) {
	if next.Attempt == nil || (before.Attempt != nil && before.Attempt.TurnToken == next.Attempt.TurnToken &&
		before.Attempt.Generation == next.Attempt.Generation) {
		return nil, nil, seq
	}
	session := next.Attempt.SessionID
	var holders []*State
	for _, other := range e.works {
		if other.ID != next.ID && other.Attempt != nil && other.Attempt.SessionID == session && !terminal(other) {
			holders = append(holders, other)
		}
	}
	sort.Slice(holders, func(i, j int) bool { return holders[i].ID < holders[j].ID })
	var moved []*State
	var events []Event
	reason := "superseded: its Session went on to a turn of Work " + string(next.ID)
	for _, other := range holders {
		event := Event{WorkID: other.ID, Kind: KTurnLost, TurnToken: other.Attempt.TurnToken,
			Fence: other.Attempt.Generation, SourceID: lostSourceID(other, other.Attempt.TurnToken, other.Attempt.Generation),
			At: e.nowUTC(), Seq: seq, Payload: LostPayload{Reason: reason, Repeat: repeatLoss(other, reason)}}
		if other.SeenSources[event.SourceID] {
			continue
		}
		seq++
		moved = append(moved, Reduce(other.Clone(), event))
		events = append(events, event)
	}
	return moved, events, seq
}

// unseenSourceEvents is the canonical source-admission boundary. Commands are
// serialized under Engine.mu, so rejecting sources already committed to the
// current row (or admitted earlier in the same command) makes sequence
// allocation, event append, reduction, and revision advancement exactly-once.
func unseenSourceEvents(st *State, events []Event) []Event {
	if len(events) == 0 {
		return nil
	}
	admitted := make([]Event, 0, len(events))
	batchSources := make(map[string]bool, len(events))
	for _, event := range events {
		if event.SourceID != "" {
			if st.SeenSources[event.SourceID] || batchSources[event.SourceID] {
				continue
			}
			batchSources[event.SourceID] = true
		}
		admitted = append(admitted, event)
	}
	return admitted
}

// againSourceID names a command that a later, legitimate one repeats word for
// word. The first keeps base; one given after its effect was undone is a fact
// of its own, not the Event already there. The command must itself return no
// Event while the effect still stands.
func againSourceID(st *State, base string) string {
	if !st.SeenSources[base] {
		return base
	}
	return fmt.Sprintf("%s@%d", base, st.Revision)
}

func (e *Engine) signalWake() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// Wakeups is notified after every committed lifecycle transaction. Consumers
// recalculate NextWakeAt; notifications are deliberately coalesced.
func (e *Engine) Wakeups() <-chan struct{} { return e.wake }

// ---- commands ----

// DefineWorkInput seeds a new aggregate.
type DefineWorkInput struct {
	Title           string
	Objective       string
	Policy          Policy
	DoneCriteriaRef string
	SourceThreadID  string
}

// DefineWork creates a Work. The caller may pin an ID when an upstream durable
// identity already names the aggregate.
func (e *Engine) DefineWork(id WorkID, in DefineWorkInput) (*State, error) {
	if id == "" {
		id = WorkID("w" + e.newID())
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	_, exists := e.works[id]
	if exists {
		return nil, ErrWorkExists
	}
	events := []Event{{
		WorkID: id, Kind: KWorkDefined, SourceID: "defined",
		At: e.nowUTC(), Payload: DefinedPayload{
			Title: in.Title, Objective: in.Objective, Policy: in.Policy,
			DoneCriteriaRef: in.DoneCriteriaRef, SourceThreadID: in.SourceThreadID,
		}},
	}
	events[0].Seq = e.nextSeq
	next := Reduce(nil, events[0])
	if err := commit(e.db, []*State{next}, events, e.nextSeq+1); err != nil {
		return nil, err
	}
	e.works[id] = next
	e.nextSeq++
	e.signalWake()
	return next.cloneView(), nil
}

// AdmitTurnInput admits one provider turn as the active Attempt.
type AdmitTurnInput struct {
	SessionID  string
	Delegated  bool
	TurnToken  TurnToken
	FollowUpOf TurnToken
}

// PrepareAdmissionInput binds one exact payload to one Work, Session, provider
// process/pane generation, and proposed Turn before provider mutation begins.
type PrepareAdmissionInput struct {
	SessionID          string
	TurnToken          TurnToken
	Receipt            string
	ClaimToken         string
	PayloadSHA256      string
	ProcessIdentity    string
	PaneGeneration     string
	Mode               AdmissionMode
	ExistingTurnToken  TurnToken
	BaselineActivityID string
	SignalProtocol     bool
	AttemptedAt        time.Time
	TranscriptProvider string
	TranscriptFlag     string
	TranscriptPath     string
	Purpose            AdmissionPurpose
	PurposeID          string
}

// PrepareAdmission makes the provider mutation transaction durable in the
// Work aggregate. A Work can have only one active admission. Exact repeats are
// idempotent; a token or receipt rebound to different bytes fails closed.
func (e *Engine) PrepareAdmission(id WorkID, in PrepareAdmissionInput) (bool, *State, error) {
	if in.SessionID == "" || in.TurnToken == "" || in.Receipt == "" || in.PayloadSHA256 == "" ||
		in.ProcessIdentity == "" || in.PaneGeneration == "" || in.AttemptedAt.IsZero() ||
		(in.Mode != AdmissionFresh && in.Mode != AdmissionConditionalSteer) {
		return false, nil, fmt.Errorf("%w: complete admission identity is required", ErrInvalidCommand)
	}
	if (in.Purpose == "") != (in.PurposeID == "") ||
		(in.Purpose != "" && in.Purpose != AdmissionPurposeReview) {
		return false, nil, fmt.Errorf("%w: invalid admission purpose", ErrInvalidCommand)
	}
	before, err := e.State(id)
	if err != nil {
		return false, nil, err
	}
	st, err := e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if terminal(st) {
			return nil, ErrTerminal
		}
		if existing := st.AdmissionByToken(in.TurnToken); existing != nil {
			if existing.SessionID != in.SessionID || existing.Receipt != in.Receipt ||
				existing.PayloadSHA256 != in.PayloadSHA256 || existing.ProcessIdentity != in.ProcessIdentity ||
				existing.PaneGeneration != in.PaneGeneration || existing.Mode != in.Mode ||
				existing.ExistingTurnToken != in.ExistingTurnToken || existing.BaselineActivityID != in.BaselineActivityID ||
				existing.ClaimToken != in.ClaimToken || existing.SignalProtocol != in.SignalProtocol ||
				existing.Purpose != in.Purpose || existing.PurposeID != in.PurposeID ||
				existing.TranscriptProvider != in.TranscriptProvider || existing.TranscriptFlag != in.TranscriptFlag ||
				existing.TranscriptPath != in.TranscriptPath {
				return nil, fmt.Errorf("%w: admission token belongs to different input", ErrInvalidCommand)
			}
			if existing.Status != AdmissionAborted {
				return nil, nil
			}
			if active := st.ActiveAdmission(); active != nil && (active.Status != AdmissionAmbiguous || in.ClaimToken != "") {
				return nil, fmt.Errorf("%w: another admission is still active", ErrAttemptActive)
			}
			if in.Purpose == AdmissionPurposeReview &&
				(st.Review == nil || st.Review.Handler == nil || st.Review.Handler.HandlerID != in.PurposeID) {
				return nil, ErrReviewLease
			}
			return []Event{{
				WorkID: id, Kind: KAdmissionRearmed, TurnToken: in.TurnToken,
				SourceID: "admission-rearm:" + string(in.TurnToken) + ":" + fmt.Sprint(st.Revision), At: now,
				Payload: AdmissionPreparedPayload{
					SessionID: in.SessionID, Receipt: in.Receipt, ClaimToken: in.ClaimToken,
					PayloadSHA256: in.PayloadSHA256, ProcessIdentity: in.ProcessIdentity,
					PaneGeneration: in.PaneGeneration, Mode: in.Mode,
					ExistingTurnToken: in.ExistingTurnToken, BaselineActivityID: in.BaselineActivityID,
					SignalProtocol: in.SignalProtocol, AttemptedAt: in.AttemptedAt,
					TranscriptProvider: in.TranscriptProvider, TranscriptFlag: in.TranscriptFlag,
					TranscriptPath: in.TranscriptPath, Purpose: in.Purpose, PurposeID: in.PurposeID,
				},
			}}, nil
		}
		if active := st.ActiveAdmission(); active != nil && (active.Status != AdmissionAmbiguous || in.ClaimToken != "") {
			return nil, fmt.Errorf("%w: admission %s is still %s", ErrAttemptActive, active.TurnToken, active.Status)
		}
		for _, previous := range st.Admissions {
			if in.ClaimToken != "" && previous.ClaimToken == in.ClaimToken && previous.Status != AdmissionAborted {
				return nil, fmt.Errorf("%w: delivery already has receipt %s", ErrAttemptActive, previous.TurnToken)
			}
		}
		switch in.Purpose {
		case AdmissionPurposeReview:
			if in.Mode != AdmissionFresh || st.Review == nil || st.Review.Handler == nil ||
				st.Review.Handler.HandlerID != in.PurposeID {
				return nil, ErrReviewLease
			}
		}
		if in.ClaimToken == "" {
			switch in.Mode {
			case AdmissionConditionalSteer:
				if st.Attempt == nil || st.Attempt.SessionID != in.SessionID ||
					st.Attempt.TurnToken != in.ExistingTurnToken || in.BaselineActivityID == "" {
					return nil, fmt.Errorf("%w: steering requires the exact active Attempt", ErrStaleInput)
				}
			case AdmissionFresh:
				if st.Attempt != nil {
					boundReview := st.Review != nil && st.Review.Handler != nil &&
						in.Purpose == AdmissionPurposeReview && st.Review.Handler.HandlerID == in.PurposeID
					if !boundReview {
						return nil, ErrAttemptActive
					}
				}
			}
		}
		events := []Event{{
			WorkID: id, Kind: KAdmissionPrepared, TurnToken: in.TurnToken,
			SourceID: "admission-prepare:" + string(in.TurnToken), At: now,
			Payload: AdmissionPreparedPayload{
				SessionID: in.SessionID, Receipt: in.Receipt, ClaimToken: in.ClaimToken,
				PayloadSHA256: in.PayloadSHA256, ProcessIdentity: in.ProcessIdentity,
				PaneGeneration: in.PaneGeneration, Mode: in.Mode,
				ExistingTurnToken: in.ExistingTurnToken, BaselineActivityID: in.BaselineActivityID,
				SignalProtocol: in.SignalProtocol, AttemptedAt: in.AttemptedAt, TranscriptProvider: in.TranscriptProvider,
				TranscriptFlag: in.TranscriptFlag, TranscriptPath: in.TranscriptPath,
				Purpose: in.Purpose, PurposeID: in.PurposeID,
			},
		}}
		return events, nil
	})
	if err != nil {
		return false, st, err
	}
	return st.Revision > before.Revision, st, nil
}

type AcceptAdmissionInput struct {
	SessionID       string
	Receipt         string
	PayloadSHA256   string
	ActivityID      string
	AdmissionStream string
	AdmissionID     string
	AdmissionCursor uint64
	AdmissionSHA256 string
	AdmissionAt     time.Time
}

// AcceptAdmission records exact provider evidence. Accepted Worker input commits
// admission.accepted and turn.admitted in one batch, settling any previous
// result as the model-directed continuation. A signal-protocol steer is also a new lifecycle Turn:
// the provider may reuse its Activity, but the exact prompt token atomically
// replaces the predecessor as the active Attempt.
func (e *Engine) AcceptAdmission(id WorkID, token TurnToken, in AcceptAdmissionInput) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		a := st.AdmissionByToken(token)
		if a == nil {
			return nil, fmt.Errorf("%w: admission is not prepared", ErrInvalidCommand)
		}
		if a.Status == AdmissionAccepted {
			if a.ActivityID != "" {
				return nil, nil
			}
			if in.ActivityID == "" {
				return nil, nil
			}
			if a.SessionID != in.SessionID || a.Receipt != in.Receipt || a.PayloadSHA256 != in.PayloadSHA256 ||
				in.AdmissionID == "" || in.AdmissionSHA256 != a.PayloadSHA256 {
				return nil, fmt.Errorf("%w: provider evidence does not match signal-accepted admission", ErrInvalidCommand)
			}
			return []Event{{
				WorkID: id, Kind: KAdmissionAccepted, TurnToken: token,
				SourceID: "admission-evidence:" + string(token), At: now,
				Payload: AdmissionAcceptedPayload{ActivityID: in.ActivityID, AdmissionStream: in.AdmissionStream,
					AdmissionID: in.AdmissionID, AdmissionCursor: in.AdmissionCursor,
					AdmissionSHA256: in.AdmissionSHA256, AdmissionAt: in.AdmissionAt,
					ResultTurnToken: a.ResultTurnToken},
			}}, nil
		}
		if a.Status == AdmissionAborted || a.Status == AdmissionRetired {
			return nil, fmt.Errorf("%w: %s admission cannot be accepted", ErrInvalidCommand, a.Status)
		}
		if a.SessionID != in.SessionID || a.Receipt != in.Receipt || a.PayloadSHA256 != in.PayloadSHA256 ||
			in.AdmissionID == "" || in.AdmissionSHA256 != a.PayloadSHA256 ||
			(in.ActivityID == "" && (a.ClaimToken == "" || a.BaselineActivityID == "")) ||
			(!in.AdmissionAt.IsZero() && in.AdmissionAt.Before(a.AttemptedAt)) {
			return nil, fmt.Errorf("%w: provider evidence does not match prepared admission", ErrInvalidCommand)
		}
		resultToken := token
		// A signal-protocol steer whose predecessor already ended is the
		// prompt's own follow-up turn (see AcceptAdmissionBySignal).
		steer := a.Mode == AdmissionConditionalSteer && (st.Attempt != nil || !a.SignalProtocol)
		if steer {
			if st.Attempt == nil || st.Attempt.SessionID != a.SessionID || st.Attempt.TurnToken != a.ExistingTurnToken ||
				in.ActivityID != a.BaselineActivityID {
				return nil, ErrStaleInput
			}
			if !a.SignalProtocol {
				resultToken = a.ExistingTurnToken
			}
		}
		events := []Event{{
			WorkID: id, Kind: KAdmissionAccepted, TurnToken: token,
			SourceID: "admission-accept:" + string(token), At: now,
			Payload: AdmissionAcceptedPayload{
				ActivityID: in.ActivityID, AdmissionStream: in.AdmissionStream, AdmissionID: in.AdmissionID,
				AdmissionCursor: in.AdmissionCursor, AdmissionSHA256: in.AdmissionSHA256,
				AdmissionAt: in.AdmissionAt, ResultTurnToken: resultToken,
			},
		}}
		if a.ClaimToken != "" || newerWorkerSubmission(st, a) {
			return events, nil
		}
		if steer && !a.SignalProtocol {
			events = append(events, Event{
				WorkID: id, Kind: KTurnHeartbeat, TurnToken: st.Attempt.TurnToken, Fence: st.Attempt.Generation,
				SourceID: "admission-steer:" + string(token), At: now,
				Payload: HeartbeatPayload{LeaseSeconds: int(LeaseGrace.Seconds())},
			})
			return events, nil
		}
		if steer {
			predecessor, predecessorFence := st.Attempt.TurnToken, st.Attempt.Generation
			events = append(events,
				Event{WorkID: id, Kind: KTurnRelinquished, TurnToken: predecessor, Fence: predecessorFence,
					SourceID: "signal-steer-relinquish:" + string(token), At: now,
					Payload: RelinquishedPayload{Reason: "superseded by exact delegated prompt"}},
				Event{WorkID: id, Kind: KTurnAdmitted, TurnToken: token, Fence: st.Fence + 2,
					SourceID: "admit:" + string(token), At: now,
					Payload: AdmittedPayload{SessionID: a.SessionID, Delegated: true, FollowUpOf: predecessor}},
			)
			return events, nil
		}
		events = append(events, followUpEvents(st, a, now)...)
		if len(events) > 1 {
			return events, nil
		}
		if st.Attempt != nil {
			return nil, ErrAttemptActive
		}
		events = append(events, Event{
			WorkID: id, Kind: KTurnAdmitted, TurnToken: token, Fence: st.Fence + 1,
			SourceID: "admit:" + string(token), At: now,
			Payload: AdmittedPayload{SessionID: a.SessionID, Delegated: true, FollowUpOf: a.ExistingTurnToken},
		})
		return events, nil
	})
}

// AcceptAdmissionBySignal uses an exact prompt-carried Control signal as
// authoritative proof that provider input was accepted. Later provider
// evidence may enrich this admission, but cannot admit another Turn.
func (e *Engine) AcceptAdmissionBySignal(id WorkID, token TurnToken, sessionID string) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		a := st.AdmissionByToken(token)
		if a == nil || a.SessionID != sessionID || !a.SignalProtocol || a.ClaimToken != "" {
			return nil, fmt.Errorf("%w: no exact delegated signal admission", ErrInvalidCommand)
		}
		if a.Status == AdmissionAccepted {
			return nil, nil
		}
		if a.Status == AdmissionAborted || a.Status == AdmissionRetired {
			return nil, fmt.Errorf("%w: %s admission cannot be accepted", ErrInvalidCommand, a.Status)
		}
		// A steer whose predecessor ended before the steered prompt signalled
		// (the agent finished that turn and then read the prompt) has nothing
		// left to steer: the exact signal proves the prompt landed, so it is a
		// follow-up of the ended turn, admitted as a fresh prompt would be.
		steer := a.Mode == AdmissionConditionalSteer && st.Attempt != nil
		if steer && (st.Attempt.SessionID != sessionID || st.Attempt.TurnToken != a.ExistingTurnToken) {
			return nil, &SteerTargetMovedError{Steered: a.ExistingTurnToken, Active: st.Attempt.TurnToken}
		}
		events := []Event{{WorkID: id, Kind: KAdmissionAccepted, TurnToken: token,
			SourceID: "admission-signal:" + string(token), At: now,
			Payload: AdmissionAcceptedPayload{ResultTurnToken: token}}}
		if newerWorkerSubmission(st, a) {
			return events, nil
		}
		if steer {
			predecessor, predecessorFence := st.Attempt.TurnToken, st.Attempt.Generation
			events = append(events,
				Event{WorkID: id, Kind: KTurnRelinquished, TurnToken: predecessor, Fence: predecessorFence,
					SourceID: "signal-steer-relinquish:" + string(token), At: now,
					Payload: RelinquishedPayload{Reason: "superseded by exact delegated prompt"}},
				Event{WorkID: id, Kind: KTurnAdmitted, TurnToken: token, Fence: st.Fence + 2,
					SourceID: "admit:" + string(token), At: now,
					Payload: AdmittedPayload{SessionID: sessionID, Delegated: true, FollowUpOf: predecessor}},
			)
			return events, nil
		}
		events = append(events, followUpEvents(st, a, now)...)
		if len(events) > 1 {
			return events, nil
		}
		if st.Attempt != nil {
			return nil, ErrAttemptActive
		}
		events = append(events, Event{WorkID: id, Kind: KTurnAdmitted, TurnToken: token, Fence: st.Fence + 1,
			SourceID: "admit:" + string(token), At: now,
			Payload: AdmittedPayload{SessionID: sessionID, Delegated: true, FollowUpOf: a.ExistingTurnToken}})
		return events, nil
	})
}

// An accepted follow-up is the model's continuation decision. Persistence
// retires the previous result and binds execution in the same atomic batch.
func newerWorkerSubmission(st *State, a *AdmissionState) bool {
	for _, other := range st.Admissions {
		if other.ClaimToken == "" && other.PreparedSeq > a.PreparedSeq && other.Status != AdmissionAborted {
			return true
		}
	}
	return false
}

// followUpEvents turns an accepted fresh Worker prompt into the model-directed
// continuation: resolve the open review (if any), relinquish the active
// Attempt and admit the prompt's own Turn.
//
// A Purpose=review follow-up is prepared while the review is open and the old
// Attempt is still active (PrepareAdmission's boundReview exception). Brain may
// resolve that review (continue or wait) before the Worker's first signal
// arrives; the follow-up must then still land. Without this the Worker's signal
// would hit ErrAttemptActive on every retry and its progress and result would be
// dropped. A wait cannot hold a Wake while an Attempt is active, so after the
// review resolves there is nothing a wait would still be guarding.
func followUpEvents(st *State, a *AdmissionState, now time.Time) []Event {
	if a.ClaimToken != "" {
		return nil
	}
	var events []Event
	switch {
	case st.Review != nil:
		events = append(events, Event{WorkID: st.ID, Kind: KReviewResolved,
			SourceID: "continue:" + string(a.TurnToken), At: now,
			Payload: ReviewResolvedPayload{EventID: st.Review.EventID, Disposition: DispositionContinue}})
	case a.Purpose == AdmissionPurposeReview && st.Attempt != nil:
		// Review already resolved by Brain; only the Attempt handover remains.
	default:
		return nil
	}
	fence := st.Fence + 1
	if st.Attempt != nil {
		events = append(events, Event{WorkID: st.ID, Kind: KTurnRelinquished,
			TurnToken: st.Attempt.TurnToken, Fence: st.Attempt.Generation,
			SourceID: "follow-up-release:" + string(a.TurnToken), At: now,
			Payload: RelinquishedPayload{Reason: "model-directed follow-up"}})
		fence++
	}
	return append(events, Event{WorkID: st.ID, Kind: KTurnAdmitted,
		TurnToken: a.TurnToken, Fence: fence, SourceID: "admit:" + string(a.TurnToken), At: now,
		Payload: AdmittedPayload{SessionID: a.SessionID, Delegated: true, FollowUpOf: a.ExistingTurnToken}})
}

func (e *Engine) MarkAdmissionAmbiguous(id WorkID, token TurnToken, reason string) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		a := st.AdmissionByToken(token)
		if a == nil {
			return nil, fmt.Errorf("%w: admission is not prepared", ErrInvalidCommand)
		}
		if a.Status == AdmissionAmbiguous || a.Status == AdmissionAccepted {
			return nil, nil
		}
		if a.Status != AdmissionPrepared {
			return nil, fmt.Errorf("%w: admission is %s", ErrInvalidCommand, a.Status)
		}
		return []Event{{WorkID: id, Kind: KAdmissionAmbiguous, TurnToken: token,
			SourceID: againSourceID(st, "admission-ambiguous:"+string(token)), At: now,
			Payload: AdmissionAmbiguousPayload{Reason: reason}}}, nil
	})
}

func (e *Engine) AbortAdmission(id WorkID, token TurnToken, receipt, payloadSHA256, reason string) (*State, error) {
	return e.abortAdmission(id, token, receipt, payloadSHA256, reason, false)
}

// AbortPreparedAdmission consumes proof that the exact same-generation
// transport has no pre-mutation marker. Ambiguous/accepted state is never
// downgraded by marker absence, including concurrent evidence arrival.
func (e *Engine) AbortPreparedAdmission(id WorkID, token TurnToken, receipt, payloadSHA256 string) (*State, error) {
	return e.abortAdmission(id, token, receipt, payloadSHA256, "same_generation_transport_unmarked", true)
}

func (e *Engine) abortAdmission(id WorkID, token TurnToken, receipt, payloadSHA256, reason string, preparedOnly bool) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		a := st.AdmissionByToken(token)
		if a == nil {
			return nil, fmt.Errorf("%w: admission is not prepared", ErrInvalidCommand)
		}
		if a.Receipt != receipt || a.PayloadSHA256 != payloadSHA256 {
			return nil, fmt.Errorf("%w: admission identity mismatch", ErrInvalidCommand)
		}
		if a.Status == AdmissionAborted {
			return nil, nil
		}
		if preparedOnly && (a.Status != AdmissionPrepared || a.TransportStartedAt != nil) {
			return nil, fmt.Errorf("%w: unmarked recovery requires prepared admission", ErrInvalidCommand)
		}
		if a.Status == AdmissionAccepted || a.Status == AdmissionRetired {
			return nil, fmt.Errorf("%w: %s admission cannot be aborted", ErrInvalidCommand, a.Status)
		}
		return []Event{{WorkID: id, Kind: KAdmissionAborted, TurnToken: token,
			SourceID: againSourceID(st, "admission-abort:"+string(token)), At: now,
			Payload: AdmissionAbortedPayload{Reason: reason}}}, nil
	})
}

// AdmitTurn is idempotent by TurnToken: re-admission of a known token is a
// no-op success. Admission while another Attempt is active is rejected (I2).
func (e *Engine) AdmitTurn(id WorkID, in AdmitTurnInput) (applied bool, st *State, err error) {
	if in.TurnToken == "" || in.SessionID == "" {
		return false, nil, fmt.Errorf("%w: session and turn token required", ErrInvalidCommand)
	}
	before, err := e.State(id)
	if err != nil {
		return false, nil, err
	}
	st, err = e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if terminal(st) {
			return nil, ErrTerminal
		}
		existing, found, err := e.admittedAttemptLocked(id, in.TurnToken)
		if err != nil {
			return nil, err
		}
		if found {
			if existing.SessionID != in.SessionID {
				return nil, ErrStaleInput
			}
			return nil, nil // exact duplicate admission: idempotent no-op
		}
		if st.Attempt != nil {
			return nil, ErrAttemptActive
		}
		return []Event{{
			WorkID: id, Kind: KTurnAdmitted, TurnToken: in.TurnToken,
			Fence: st.Fence + 1, SourceID: "admit:" + string(in.TurnToken), At: now,
			Payload: AdmittedPayload{SessionID: in.SessionID, Delegated: in.Delegated, FollowUpOf: in.FollowUpOf},
		}}, nil
	})
	if err != nil {
		return false, st, err
	}
	return st.Revision > before.Revision, st, nil
}

func (e *Engine) admittedAttemptLocked(id WorkID, token TurnToken) (AttemptIdentity, bool, error) {
	events, err := eventsOf(e.db, id, KTurnAdmitted, token)
	if err != nil || len(events) == 0 {
		return AttemptIdentity{}, false, err
	}
	// A lost turn that proves alive is admitted again under a higher fence, so
	// the newest admission is the execution authority.
	newest := events[len(events)-1]
	payload, ok := newest.Payload.(AdmittedPayload)
	if !ok {
		return AttemptIdentity{}, false, nil
	}
	return AttemptIdentity{SessionID: payload.SessionID, TurnToken: token, Fence: newest.Fence}, true, nil
}

// AdmittedAttempt reads the immutable execution fence for exact late results.
func (e *Engine) AdmittedAttempt(id WorkID, token TurnToken) (AttemptIdentity, bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.admittedAttemptLocked(id, token)
}

// MaxDeclaredLease is the longest lease a Worker's own heartbeat sets. The
// owner's progress validation cuts to it already; this keeps a heartbeat from
// another computer, which was validated there, to the same bound.
const MaxDeclaredLease = 24 * time.Hour

// Heartbeat sets the live turn's lease to the one the Worker declared: the
// latest report counts, shorter or longer than the deadline before it. A
// report that declares none (leaseSeconds 0) changes nothing.
func (e *Engine) Heartbeat(id WorkID, attempt AttemptIdentity, leaseSeconds int) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if !currentAttempt(st, attempt) {
			return nil, ErrStaleInput
		}
		lease := time.Duration(leaseSeconds) * time.Second
		if lease > MaxDeclaredLease {
			lease, leaseSeconds = MaxDeclaredLease, int(MaxDeclaredLease/time.Second)
		}
		deadline, due := coalescedLeaseRenewal(st.Attempt.LeaseDeadline, now, lease)
		// A shorter lease is always written; only extensions are coalesced.
		if !due && lease > 0 && deadline.Before(st.Attempt.LeaseDeadline) {
			due = true
		}
		if !due {
			return nil, nil
		}
		return []Event{{
			WorkID: id, Kind: KTurnHeartbeat, TurnToken: attempt.TurnToken, Fence: attempt.Fence,
			SourceID: fmt.Sprintf("hb:%s:%d", attempt.TurnToken, deadline.UnixNano()), At: now,
			Payload: HeartbeatPayload{LeaseSeconds: leaseSeconds, Declared: true},
		}}, nil
	})
}

// Progress renews a live turn from exact provider-running evidence. Detailed
// provider evidence lives in the Turn ledger; Lifecycle persists only
// coalesced lease extensions, so observation frequency cannot drive revision
// growth.
func (e *Engine) Progress(id WorkID, attempt AttemptIdentity, note string) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if !currentAttempt(st, attempt) {
			return nil, ErrStaleInput
		}
		deadline, due := coalescedLeaseRenewal(st.Attempt.LeaseDeadline, now, LeaseGrace)
		if !due {
			return nil, nil
		}
		return []Event{{
			WorkID: id, Kind: KTurnProgress, TurnToken: attempt.TurnToken, Fence: attempt.Fence,
			SourceID: fmt.Sprintf("prog:%s:%d", attempt.TurnToken, deadline.UnixNano()), At: now,
			Payload: ProgressPayload{Note: note},
		}}, nil
	})
}

// coalescedLeaseRenewal admits at most two durable renewals per requested
// lease window. The target must advance the existing deadline by at least half
// a lease, making the result independent of how often an observation loop
// happens to report the same live provider phase.
func coalescedLeaseRenewal(current, observedAt time.Time, lease time.Duration) (time.Time, bool) {
	if lease <= 0 {
		return time.Time{}, false
	}
	target := observedAt.Add(lease).UTC()
	return target, !target.Before(current.Add(lease / 2))
}

// DoneInput settles the live turn.
type DoneInput struct {
	OK      bool
	Summary string
}

// ReportTurnDone applies the completion rule. Stale tokens are rejected
// idempotently: late results can never touch a newer turn (C). One upgrade is
// allowed: a turn provisionally settled as lost (execution-evidence loss) may
// be upgraded by later authoritative terminal evidence while it is still the
// latest turn, no newer Attempt exists, and the Work is non-terminal (C.2.4).
func (e *Engine) ReportTurnDone(id WorkID, attempt AttemptIdentity, in DoneInput) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if !currentAttempt(st, attempt) {
			historical, found, err := e.admittedAttemptLocked(id, attempt.TurnToken)
			if err != nil {
				return nil, err
			}
			if !found || historical != attempt {
				return nil, ErrStaleInput
			}
			if st.SeenSources["done:"+string(attempt.TurnToken)] {
				return nil, nil
			}
			if !recoverableTerminal(st, attempt.TurnToken, attempt.Fence) {
				return nil, ErrStaleInput
			}
		}
		return []Event{{
			WorkID: id, Kind: KTurnDone, TurnToken: attempt.TurnToken, Fence: attempt.Fence,
			SourceID: "done:" + string(attempt.TurnToken), At: now,
			Payload: DonePayload{OK: in.OK, Summary: in.Summary},
		}}, nil
	})
}

// CanRecoverTerminal checks durable producer eligibility, independent of whether
// Brain has dismissed the provisional loss review by choosing to wait.
func (e *Engine) CanRecoverTerminal(id WorkID, sessionID string, token TurnToken) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	identity, found, err := e.admittedAttemptLocked(id, token)
	// An ended Work recovers nothing, so its sources are never needed here.
	return err == nil && found && identity.SessionID == sessionID && recoverableTerminal(e.works[id], token, identity.Fence)
}

// lostSourceID names the loss of one execution generation. A turn that proved
// alive after a loss (ReviveLostAttempt) runs under a new generation, and that
// generation's loss is a distinct fact, not a replay of the first. Whether it
// is news for Brain is repeatLoss's call.
func lostSourceID(st *State, token TurnToken, generation uint64) string {
	if st != nil && st.SeenSources[reviveSourceID(token, generation)] {
		return fmt.Sprintf("lost:%s@%d", token, generation)
	}
	return "lost:" + string(token)
}

func reviveSourceID(token TurnToken, generation uint64) string {
	return fmt.Sprintf("revive:%s@%d", token, generation)
}

// ReviveLostAttempt re-admits a turn the lifecycle released as lost when the
// Worker itself proves it is alive by reporting on that exact turn. A loss is
// the supervisor's inference (a stall, a lapsed lease, a missing pane); the
// Worker's own exact report overrides it. Eligibility is the same durable
// proof as recoverableTerminal -- the loss is the latest transition on this
// Work -- and additionally no newer Worker submission may be waiting, so the
// revival can never take the slot a queued follow-up is about to claim. The
// loss review that told Brain the turn stopped is resolved in the same batch.
func (e *Engine) ReviveLostAttempt(id WorkID, sessionID string, token TurnToken) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if terminal(st) {
			return nil, ErrTerminal
		}
		if st.Attempt != nil {
			return nil, fmt.Errorf("%w: turn %s is not the active turn", ErrStaleInput, token)
		}
		identity, found, err := e.admittedAttemptLocked(id, token)
		if err != nil {
			return nil, err
		}
		if !found || identity.SessionID != sessionID {
			return nil, fmt.Errorf("%w: turn %s was never admitted on this Session", ErrStaleInput, token)
		}
		if !recoverableTerminal(st, token, identity.Fence) {
			return nil, fmt.Errorf("%w: turn %s was not released as lost, or execution moved on after it", ErrStaleInput, token)
		}
		// A lost turn that then reported its end is over: a later running
		// report cannot resume it (its next done would be deduped away and
		// the Attempt held until the lease lapsed again).
		if st.SeenSources["done:"+string(token)] {
			return nil, fmt.Errorf("%w: turn %s already reported its end", ErrStaleInput, token)
		}
		own := st.AdmissionByToken(token)
		for _, other := range st.Admissions {
			if other == nil || other.TurnToken == token || other.ClaimToken != "" {
				continue
			}
			if (own == nil || other.PreparedSeq > own.PreparedSeq) &&
				(other.Status == AdmissionPrepared || other.Status == AdmissionAmbiguous) {
				return nil, fmt.Errorf("%w: a newer prompt %s is waiting to be admitted", ErrAttemptActive, other.TurnToken)
			}
		}
		fence := st.Fence + 1
		var events []Event
		lossReview := st.Review != nil && st.Review.Ref == string(token) &&
			(st.Review.Reason == "turn_lost" || st.Review.Reason == "lease_expired")
		// Brain has the loss once its review was delivered, or once no loss
		// review is open any more (Brain disposed it, or a repeat opened none).
		revived := &RevivedLoss{
			Reason:   st.LastSummary,
			Reported: !lossReview || (st.Review.Handler != nil && st.Review.Handler.DeliveredAt != nil),
		}
		if lossReview {
			events = append(events, Event{WorkID: id, Kind: KReviewResolved,
				SourceID: fmt.Sprintf("revive-resolve:%s@%d", token, fence), At: now,
				Payload: ReviewResolvedPayload{EventID: st.Review.EventID, Disposition: DispositionContinue}})
		}
		return append(events, Event{WorkID: id, Kind: KTurnAdmitted, TurnToken: token, Fence: fence,
			SourceID: reviveSourceID(token, fence), At: now,
			Payload: AdmittedPayload{SessionID: sessionID, Delegated: true, Revived: revived}}), nil
	})
}

// lossClass is what kind of loss a reason names ("worker_stalled: stopped"
// and "worker_stalled: idle" are one kind; "process_loss" another).
func lossClass(reason string) string {
	class, _, _ := strings.Cut(reason, ":")
	return strings.TrimSpace(class)
}

// repeatLoss says a loss of the current Attempt is the loss Brain was already
// handed for this turn before it revived: the Worker reported on the turn
// again and its turn ended again the same way. Another kind of loss (the
// process gone, a newer prompt) is news and opens its own review.
func repeatLoss(st *State, reason string) bool {
	revived := st.Attempt.Revived
	return revived != nil && revived.Reported && st.Review == nil &&
		lossClass(revived.Reason) != "" && lossClass(revived.Reason) == lossClass(reason)
}

// ReportTurnLost releases an Attempt after evidence loss or lease escalation.
func (e *Engine) ReportTurnLost(id WorkID, attempt AttemptIdentity, reason string) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		source := lostSourceID(st, attempt.TurnToken, attempt.Fence)
		if st.SeenSources[source] {
			return nil, nil // already settled: idempotent no-op
		}
		if !currentAttempt(st, attempt) {
			return nil, ErrStaleInput
		}
		return []Event{{
			WorkID: id, Kind: KTurnLost, TurnToken: attempt.TurnToken, Fence: attempt.Fence,
			SourceID: source, At: now,
			Payload: LostPayload{Reason: reason, Repeat: repeatLoss(st, reason)},
		}}, nil
	})
}

// Amend patches mutable fields with an optional CAS revision pin.
func (e *Engine) Amend(id WorkID, expectedRevision uint64, in AmendedPayload) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if expectedRevision != 0 && expectedRevision != st.Revision {
			return nil, ErrRevisionConflict
		}
		if terminal(st) {
			return nil, ErrTerminal
		}
		policy, criteria := st.Policy, st.DoneCriteriaRef
		if in.Status != nil && !in.Status.Terminal() {
			return nil, fmt.Errorf("%w: only terminal status is an explicit Work decision", ErrInvalidCommand)
		}
		if in.Policy != nil {
			policy = *in.Policy
		}
		if in.DoneCriteriaRef != nil {
			criteria = strings.TrimSpace(*in.DoneCriteriaRef)
		}
		if policy != PolicyBounded && policy != PolicyUntilDone {
			return nil, fmt.Errorf("%w: invalid completion policy %q", ErrInvalidCommand, policy)
		}
		if policy == PolicyUntilDone && criteria == "" {
			return nil, fmt.Errorf("%w: until_done requires done_criteria_ref", ErrInvalidCommand)
		}
		return []Event{{
			WorkID: id, Kind: KWorkAmended, SourceID: "amend:" + e.newID(), At: now,
			Payload: in,
		}}, nil
	})
}

// Cancel terminalizes from any non-terminal state.
func (e *Engine) Cancel(id WorkID, expectedRevision uint64, actor, reason string) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if expectedRevision != 0 && expectedRevision != st.Revision {
			return nil, ErrRevisionConflict
		}
		if terminal(st) {
			return nil, ErrTerminal
		}
		fence := uint64(0)
		token := TurnToken("")
		if st.Attempt != nil {
			fence, token = st.Attempt.Generation, st.Attempt.TurnToken
		}
		return []Event{{
			WorkID: id, Kind: KWorkCancelled, TurnToken: token, Fence: fence,
			SourceID: "cancel:" + e.newID(), At: now,
			Payload: CancelledPayload{Actor: actor, Reason: reason},
		}}, nil
	})
}

// Complete terminalizes a Work as done by operator decision (CloseWork with
// done). It is the only completion path that bypasses the until_done rule,
// and it requires an explicit actor.
func (e *Engine) Complete(id WorkID, expectedRevision uint64, actor, reason string) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if expectedRevision != 0 && expectedRevision != st.Revision {
			return nil, ErrRevisionConflict
		}
		if terminal(st) {
			return nil, ErrTerminal
		}
		fence := uint64(0)
		token := TurnToken("")
		if st.Attempt != nil {
			fence, token = st.Attempt.Generation, st.Attempt.TurnToken
		}
		return []Event{{
			WorkID: id, Kind: KWorkCompleted, TurnToken: token, Fence: fence,
			SourceID: "complete:" + e.newID(), At: now,
			Payload: CancelledPayload{Actor: actor, Reason: reason},
		}}, nil
	})
}

// Reopen returns a runtime-settled Work to the open state. A Work closed by
// Brain or the user is final and refuses with ErrTerminal.
func (e *Engine) Reopen(id WorkID, reason string) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if !terminal(st) || st.ClosedBy != ActorRuntime {
			return nil, ErrTerminal
		}
		return []Event{{
			WorkID: id, Kind: KWorkReopened, SourceID: "reopen:" + e.newID(), At: now,
			Payload: CancelledPayload{Actor: "brain", Reason: reason},
		}}, nil
	})
}

// ReopenForPerson returns a closed Work to the open state because the person
// wrote to its Worker: whoever closed it, the person's follow-up reopens it.
func (e *Engine) ReopenForPerson(id WorkID, reason string) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if !terminal(st) {
			return nil, ErrTerminal
		}
		return []Event{{
			WorkID: id, Kind: KWorkReopened, SourceID: "reopen:" + e.newID(), At: now,
			Payload: CancelledPayload{Actor: ActorPerson, Reason: reason},
		}}, nil
	})
}

// SetWait parks a non-owned Work on a typed external producer.
func (e *Engine) SetWait(id WorkID, kind WakeKind, ref string) (*State, error) {
	return e.SetWaitUntil(id, kind, ref, nil)
}

// SetWaitUntil parks a non-owned Work on a typed external producer; a named
// wait also carries when it ends. Setting the standing wait again changes
// nothing; with another end it keeps its start and moves only the end.
func (e *Engine) SetWaitUntil(id WorkID, kind WakeKind, ref string, until *time.Time) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if terminal(st) {
			return nil, ErrTerminal
		}
		if st.Attempt != nil {
			return nil, ErrAttemptActive
		}
		if err := validateWaitUntil(kind, until); err != nil {
			return nil, err
		}
		if w := st.Wake; w != nil && w.Kind == kind && w.Ref == ref && sameEnd(w.Until, until) {
			return nil, nil
		}
		source := "wake:" + string(kind) + ":" + ref
		if until != nil {
			at := until.UTC()
			until = &at
			source += fmt.Sprintf(":until:%d", at.UnixNano())
		}
		return []Event{{
			WorkID: id, Kind: KWakeSet, SourceID: againSourceID(st, source), At: now,
			Payload: WakePayload{WakeKind: kind, Ref: ref, Until: until},
		}}, nil
	})
}

func sameEnd(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// ClearWait releases a matching wake; mismatched producers are no-ops.
func (e *Engine) ClearWait(id WorkID, kind WakeKind, ref, occurrence string) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if st.Wake == nil || st.Wake.Kind != kind || st.Wake.Ref != ref {
			return nil, nil
		}
		return []Event{{
			WorkID: id, Kind: KWakeCleared, SourceID: againSourceID(st, "unwake:"+string(kind)+":"+ref+":"+occurrence), At: now,
			Payload: WakeClearedPayload{WakeKind: kind, Ref: ref, Occurrence: occurrence},
		}}, nil
	})
}

// ClaimReview leases the open actionable Event to one Brain handling.
func (e *Engine) ClaimReview(id WorkID, hostSessionID, handlerID string, handlerToken TurnToken) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if st.Review == nil {
			return nil, ErrNoOpenReview
		}
		if handlerToken == "" {
			return nil, fmt.Errorf("%w: handler turn token required", ErrInvalidCommand)
		}
		if st.Review.Handler != nil || !st.Review.DeliveryReady(now) {
			return nil, ErrReviewLease
		}
		if handlerID == "" {
			return nil, fmt.Errorf("%w: handler identity required", ErrInvalidCommand)
		}
		if hostSessionID == "" {
			return nil, fmt.Errorf("%w: Host Session identity required", ErrInvalidCommand)
		}
		events := []Event{{
			WorkID: id, Kind: KReviewClaimed, SourceID: "claim:" + e.newID(), At: now,
			Payload: ReviewClaimedPayload{
				EventID: st.Review.EventID, HostSessionID: hostSessionID, HandlerID: handlerID,
				HandlerToken: handlerToken, ExpiresAt: now.Add(EventClaimTTL),
			},
		}}
		return events, nil
	})
}

// FailReviewDelivery releases only a definitely unsent exact capability and
// records bounded backoff in the same canonical commit. Ambiguous transport
// remains held; this command must never authorize a duplicate submission.
func (e *Engine) FailReviewDelivery(id WorkID, token TurnToken, cause string) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if st.Review == nil || st.Review.Handler == nil || st.Review.Handler.HandlerToken != token || st.Review.Handler.DeliveredAt != nil {
			return nil, ErrReviewLease
		}
		var events []Event
		if a := st.Admissions[token]; a != nil && a.Status != AdmissionAborted {
			if a.Status != AdmissionPrepared || a.TransportStartedAt != nil {
				return nil, ErrReviewLease
			}
			events = append(events, Event{WorkID: id, Kind: KAdmissionAborted, TurnToken: token,
				SourceID: againSourceID(st, "admission-abort:"+string(token)), At: now,
				Payload: AdmissionAbortedPayload{Reason: "review_proved_not_submitted"}})
		}
		attempts := 1
		if st.Review.DeliveryFailure != nil {
			attempts += st.Review.DeliveryFailure.Attempts
		}
		delays := [...]time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute}
		failure := ReviewDeliveryFailure{Attempts: attempts, Error: strings.TrimSpace(cause), LastFailedAt: now, Exhausted: attempts > len(delays)}
		if failure.Error == "" {
			return nil, fmt.Errorf("%w: delivery failure reason required", ErrInvalidCommand)
		}
		if len(failure.Error) > 1024 {
			failure.Error = failure.Error[:1024]
		}
		if !failure.Exhausted {
			failure.RetryAt = now.Add(delays[attempts-1])
		}
		return append(events, Event{WorkID: id, Kind: KReviewDeliveryFailed, SourceID: "delivery-failed:" + e.newID(), At: now,
			Payload: ReviewDeliveryFailedPayload{EventID: st.Review.EventID, HandlerToken: token, Failure: failure}}), nil
	})
}

// MarkReviewDelivered records that the leased handling reached its target.
func (e *Engine) MarkReviewDelivered(id WorkID, handlerToken TurnToken) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if st.Review == nil || st.Review.Handler == nil || st.Review.Handler.HandlerToken != handlerToken {
			return nil, ErrReviewLease
		}
		if st.Review.Handler.DeliveredAt != nil {
			return nil, nil
		}
		return []Event{{
			WorkID: id, Kind: KReviewDelivered, SourceID: "deliv:" + e.newID(), At: now,
			Payload: ReviewDeliveredPayload{EventID: st.Review.EventID, HandlerToken: handlerToken},
		}}, nil
	})
}

// ReleaseReview releases undelivered claims. Delivered handlings end without
// becoming automatically claimable; only explicit recovery can replay them.
func (e *Engine) ReleaseReview(id WorkID, handlerToken TurnToken) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if st.Review == nil || st.Review.Handler == nil || st.Review.Handler.HandlerToken != handlerToken {
			return nil, ErrReviewLease
		}
		if st.Review.Handler.EndedAt != nil {
			return nil, nil
		}
		return []Event{{
			WorkID: id, Kind: KReviewReleased, SourceID: "release:" + e.newID(), At: now,
			Payload: ReviewReleasedPayload{EventID: st.Review.EventID, HandlerToken: handlerToken},
		}}, nil
	})
}

// ReplayInterruptedReview ends a delivered handling whose Host turn the
// provider refused (a rate limit, an overload, a dropped connection) and makes
// the same review claimable again, in one commit: Brain never read it, so it
// is not "handled", and nothing between the two steps can see it as read.
// It is the one case where delivered input is delivered again; the caller
// gates the next claim on the provider answering.
func (e *Engine) ReplayInterruptedReview(id WorkID, handlerToken TurnToken, reason string) (*State, error) {
	if strings.TrimSpace(reason) == "" {
		return nil, fmt.Errorf("%w: reason required", ErrInvalidCommand)
	}
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if st.Review == nil || st.Review.Handler == nil || st.Review.Handler.HandlerToken != handlerToken {
			return nil, ErrReviewLease
		}
		h := st.Review.Handler
		if h.DeliveredAt == nil || h.EndedAt != nil {
			return nil, ErrReviewLease
		}
		release := "release:" + e.newID()
		return []Event{
			{
				WorkID: id, Kind: KReviewReleased, SourceID: release, At: now,
				Payload: ReviewReleasedPayload{EventID: st.Review.EventID, HandlerToken: handlerToken},
			},
			{
				WorkID: id, Kind: KReviewDeliveryResolved,
				SourceID: "delivery-resolution:" + st.Review.EventID + ":" + string(handlerToken), At: now,
				Payload: ReviewDeliveryResolvedPayload{
					EventID: st.Review.EventID, HandlerToken: handlerToken,
					Action: ReviewDeliveryReplay, Actor: ActorRuntime, Reason: reason,
				},
			},
		}, nil
	})
}

const (
	ReviewDeliveryMarkDelivered = "mark_delivered"
	ReviewDeliveryDiscard       = "discard"
	ReviewDeliveryReplay        = "replay"
)

// ResolveReviewDelivery records an explicit actor judgment for an ambiguous
// Host delivery. The append and state transition are one canonical commit.
// Retrying after that exact handler has already been released is a successful
// no-op, which makes the control command safe across lost responses/restarts.
func (e *Engine) ResolveReviewDelivery(id WorkID, action, actor, reason string) (*State, error) {
	if action != ReviewDeliveryMarkDelivered && action != ReviewDeliveryDiscard && action != ReviewDeliveryReplay {
		return nil, fmt.Errorf("%w: invalid review delivery resolution", ErrInvalidCommand)
	}
	if actor == "" || reason == "" {
		return nil, fmt.Errorf("%w: actor and reason required", ErrInvalidCommand)
	}
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if st.Review == nil || st.Review.Handler == nil {
			return nil, nil
		}
		h := st.Review.Handler
		if h.DeliveredAt != nil && h.EndedAt == nil {
			return nil, ErrReviewLease
		}
		return []Event{{
			WorkID: id, Kind: KReviewDeliveryResolved,
			SourceID: "delivery-resolution:" + st.Review.EventID + ":" + string(h.HandlerToken), At: now,
			Payload: ReviewDeliveryResolvedPayload{
				EventID: st.Review.EventID, HandlerToken: h.HandlerToken,
				Action: action, Actor: actor, Reason: reason,
			},
		}}, nil
	})
}

// ResolveReviewInput closes the open Event with a typed disposition.
type ResolveReviewInput struct {
	Disposition   Disposition
	Actor         string
	WakeKind      WakeKind
	WakeRef       string
	NextAttemptAt *time.Time
	// WakeUntil is when a named wait ends.
	WakeUntil *time.Time
}

// ResolveReview applies the disposition. Resolving an already-closed Event is an
// idempotent no-op.
func (e *Engine) ResolveReview(id WorkID, eventID string, in ResolveReviewInput) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if st.Review == nil || st.Review.EventID != eventID {
			return nil, nil
		}
		if err := validateWaitDisposition(in.Disposition, in.WakeKind, in.WakeRef, in.NextAttemptAt, now); err != nil {
			return nil, err
		}
		if in.Disposition != DispositionWait {
			in.WakeUntil = nil
		} else if err := validateWaitUntil(in.WakeKind, in.WakeUntil); err != nil {
			return nil, err
		}
		if in.WakeUntil != nil {
			at := in.WakeUntil.UTC()
			in.WakeUntil = &at
		}
		if in.Disposition == DispositionWait && st.Attempt != nil &&
			(in.WakeKind != WakeSessionTerminal ||
				in.WakeRef != "session:"+st.Attempt.SessionID+":turn:"+string(st.Attempt.TurnToken)) {
			return nil, fmt.Errorf("%w: active Attempt wait must name its exact Session Turn", ErrInvalidCommand)
		}
		return []Event{{
			WorkID: id, Kind: KReviewResolved, SourceID: "resolve:" + eventID, At: now,
			Payload: ReviewResolvedPayload{
				EventID: eventID, Disposition: in.Disposition, Actor: in.Actor,
				WakeKind: in.WakeKind, WakeRef: in.WakeRef, NextAttemptAt: in.NextAttemptAt, WakeUntil: in.WakeUntil,
			},
		}}, nil
	})
}

// validateWaitUntil allows an end only on a named wait: every other kind has
// a producer that ends it.
func validateWaitUntil(kind WakeKind, until *time.Time) error {
	if until != nil && kind != WakeNamed {
		return fmt.Errorf("%w: only a named wait has an end (until)", ErrInvalidCommand)
	}
	return nil
}

func validateWaitDisposition(disposition Disposition, kind WakeKind, ref string, nextAttemptAt *time.Time, now time.Time) error {
	if disposition != DispositionWait {
		return nil
	}
	if kind == "" || ref == "" {
		return fmt.Errorf("%w: wait requires a typed wake", ErrInvalidCommand)
	}
	if kind == WakeDueRetry {
		if nextAttemptAt == nil || !nextAttemptAt.After(now) {
			return fmt.Errorf("%w: due_retry requires a future next_attempt_at", ErrInvalidCommand)
		}
		return nil
	}
	if nextAttemptAt != nil {
		return fmt.Errorf("%w: next_attempt_at is valid only for due_retry", ErrInvalidCommand)
	}
	return nil
}

// OpenReview records an external judgment obligation (e.g. from an appended
// actionable Event). No-op while an Event is already open.
func (e *Engine) OpenReview(id WorkID, reason, ref string) (*State, error) {
	return e.openReview(id, reason, ref, "evt-"+e.newID(), false)
}

// OpenFailureReview is OpenReview for a failure that can come again in the
// same words (a launch that fails twice with one error): once the earlier
// review is decided, the next failure opens its own. OpenReview opens one per
// reason and ref, ever.
func (e *Engine) OpenFailureReview(id WorkID, reason, ref string) (*State, error) {
	return e.openReview(id, reason, ref, "evt-"+e.newID(), true)
}

// OpenReviewEvent opens judgment for an already-existing exact actionable
// Event. The supplied Event ID is preserved through review, delivery,
// card projection, and resolution.
func (e *Engine) OpenReviewEvent(id WorkID, reason, ref, eventID string) (*State, error) {
	if eventID == "" {
		return nil, fmt.Errorf("%w: actionable event identity required", ErrInvalidCommand)
	}
	return e.openReview(id, reason, ref, eventID, false)
}

func (e *Engine) openReview(id WorkID, reason, ref, eventID string, recurs bool) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if st.Review != nil && (st.Review.Handler == nil || st.Review.Handler.EndedAt == nil ||
			(st.Review.Reason == reason && st.Review.Ref == ref)) {
			return nil, nil
		}
		source := "fsmreview:" + reason + ":" + ref
		if recurs {
			source = againSourceID(st, source)
		}
		return []Event{{
			WorkID: id, Kind: KReviewOpened,
			SourceID: source, At: now,
			Payload: ReviewOpenedPayload{EventID: eventID, Reason: reason, Ref: ref},
		}}, nil
	})
}

// ---- supervisor ----

// ReportLeaseExpired records one idempotent lease-expiry fact for the live
// Attempt. It shares the sweep's source identity, so a supervisor probe
// and the periodic sweep dedupe to a single expiry per (turn, deadline).
func (e *Engine) ReportLeaseExpired(id WorkID, token TurnToken) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		if st.Attempt == nil || st.Attempt.TurnToken != token || now.Before(st.Attempt.LeaseDeadline) {
			return nil, nil
		}
		return []Event{{
			WorkID: id, Kind: KLeaseExpired, TurnToken: token, Fence: st.Attempt.Generation,
			SourceID: leaseExpiredSourceID(token, st.Attempt.LeaseDeadline), At: now,
			Payload: ExpiredPayload{Deadline: st.Attempt.LeaseDeadline},
		}}, nil
	})
}

func leaseExpiredSourceID(token TurnToken, deadline time.Time) string {
	return fmt.Sprintf("lease:%s:%d", token, deadline.UTC().Unix())
}

// Sweep reconciles durable timers across all Works: it expires claims, opens
// due-retry reviews, appends idempotent lease-expiry facts, and escalates
// persistently expired turns to lost. It never starts execution or creates a
// Session.
func (e *Engine) Sweep() error {
	now := e.nowUTC()
	e.putSourcesAway(now)
	states := e.ListViews()
	for _, st := range states {
		id := st.ID
		if st.Review != nil && st.Review.Handler != nil && st.Review.Handler.DeliveredAt == nil &&
			!now.Before(st.Review.Handler.ClaimExpiresAt) {
			if _, err := e.dispatch(id, func(current *State, at time.Time) ([]Event, error) {
				if current.Review == nil || current.Review.Handler == nil || current.Review.Handler.DeliveredAt != nil ||
					at.Before(current.Review.Handler.ClaimExpiresAt) {
					return nil, nil
				}
				// A live admission owns this exact capability until evidence
				// resolves or aborts it. Wall-clock expiry cannot erase it,
				// even before transport starts (which can race this sweep).
				if a := current.Admissions[current.Review.Handler.HandlerToken]; a != nil && a.Status != AdmissionAborted {
					return nil, nil
				}
				return []Event{{
					WorkID: id, Kind: KReviewReleased,
					SourceID: againSourceID(current, "claim-expired:"+current.Review.EventID), At: at,
					Payload: ReviewReleasedPayload{
						EventID: current.Review.EventID, HandlerToken: current.Review.Handler.HandlerToken,
					},
				}}, nil
			}); err != nil {
				return err
			}
		}
		if st.Wake != nil && st.Wake.Kind == WakeDueRetry && st.Wake.NextAttemptAt != nil &&
			!now.Before(*st.Wake.NextAttemptAt) {
			if _, err := e.dispatch(id, func(current *State, at time.Time) ([]Event, error) {
				if current.Wake == nil || current.Wake.Kind != WakeDueRetry ||
					current.Wake.NextAttemptAt == nil || at.Before(*current.Wake.NextAttemptAt) {
					return nil, nil
				}
				wake := current.Wake
				dueKey := fmt.Sprintf("%s:%d", wake.Ref, wake.NextAttemptAt.UTC().UnixNano())
				eventID := stableID("due-retry-event", string(id), dueKey)
				return []Event{{
					WorkID: id, Kind: KReviewOpened,
					SourceID: "due-retry:" + dueKey, At: at,
					Payload: ReviewOpenedPayload{EventID: eventID, Reason: "retry_due", Ref: wake.Ref},
				}}, nil
			}); err != nil {
				return err
			}
		}
		attempt := st.Attempt
		if attempt == nil {
			continue
		}
		if !now.Before(attempt.LeaseDeadline) {
			if _, err := e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
				if st.Attempt == nil || st.Attempt.TurnToken != attempt.TurnToken || now.Before(st.Attempt.LeaseDeadline) {
					return nil, nil
				}
				events := []Event{{
					WorkID: id, Kind: KLeaseExpired, TurnToken: attempt.TurnToken, Fence: st.Attempt.Generation,
					SourceID: leaseExpiredSourceID(attempt.TurnToken, st.Attempt.LeaseDeadline), At: now,
					Payload: ExpiredPayload{Deadline: st.Attempt.LeaseDeadline},
				}}
				if !now.Before(st.Attempt.LeaseDeadline.Add(LostGrace)) {
					events = append(events, Event{
						WorkID: id, Kind: KTurnLost, TurnToken: attempt.TurnToken, Fence: st.Attempt.Generation,
						SourceID: lostSourceID(st, attempt.TurnToken, st.Attempt.Generation), At: now,
						Payload: LostPayload{Reason: "lease_expired_escalation"},
					})
				}
				return events, nil
			}); err != nil && err != ErrStaleInput {
				return err
			}
		}
	}
	return nil
}

// NextWakeAt returns the earliest durable retry, claim-expiry, or Attempt
// liveness deadline. The daemon can sleep on one timer without keeping a Brain
// turn alive or polling Sessions.
func (e *Engine) NextWakeAt() (time.Time, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var next time.Time
	consider := func(at time.Time) {
		if at.IsZero() {
			return
		}
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	for _, st := range e.works {
		if st == nil {
			continue
		}
		if st.Attempt != nil {
			deadline := st.Attempt.LeaseDeadline
			if st.SeenSources[leaseExpiredSourceID(st.Attempt.TurnToken, deadline)] {
				deadline = deadline.Add(LostGrace)
			}
			consider(deadline)
		}
		if st.Wake != nil && st.Wake.Kind == WakeDueRetry && st.Wake.NextAttemptAt != nil {
			consider(*st.Wake.NextAttemptAt)
		}
		if st.Review != nil && st.Review.Handler != nil && st.Review.Handler.DeliveredAt == nil {
			consider(st.Review.Handler.ClaimExpiresAt)
		}
	}
	return next, !next.IsZero()
}

// ---- read models ----

// State returns a cloned view of one aggregate, without SeenSources.
func (e *Engine) State(id WorkID) (*State, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a := e.works[id]
	if a == nil {
		return nil, ErrUnknownWork
	}
	return a.cloneView(), nil
}

// ClosedAt is when the Work was closed; zero while it is open, or unknown.
func (e *Engine) ClosedAt(id WorkID) time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	if state := e.works[id]; state != nil && state.TerminalAt != nil {
		return *state.TerminalAt
	}
	return time.Time{}
}

// ListViews returns safe read views of all aggregates sorted by ID. It omits
// SeenSources, which is an internal dedupe index and can be much larger than
// the operational state used by schedulers and projections.
func (e *Engine) ListViews() []*State {
	e.mu.Lock()
	out := make([]*State, 0, len(e.works))
	for _, state := range e.works {
		out = append(out, state.cloneView())
	}
	e.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Seq is the sequence the next committed Event will take. Every command that
// changes an aggregate commits at least one Event, so an unchanged Seq means
// every aggregate is as it was: a reader may keep what it derived until Seq
// moves.
func (e *Engine) Seq() uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.nextSeq
}

// Each calls visit with every aggregate, in no particular order, without
// copying any of them. visit runs under the engine lock: it must only read,
// must not keep the *State or anything inside it, and must not call the
// engine. Collect what you need and act after Each returns.
func (e *Engine) Each(visit func(*State)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, state := range e.works {
		visit(state)
	}
}

// Find returns a view of the aggregate with the lowest ID for which match is
// true. match has the same limits as Each's visit. Only the match is copied,
// so looking up one Work costs a scan, not a clone of every Work.
func (e *Engine) Find(match func(*State) bool) (*State, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var best *State
	for _, state := range e.works {
		if (best == nil || state.ID < best.ID) && match(state) {
			best = state
		}
	}
	if best == nil {
		return nil, false
	}
	return best.cloneView(), true
}

// Saw reports whether the Work already has an Event from any of these sources.
// Views omit SeenSources; this asks without copying it.
func (e *Engine) Saw(id WorkID, sourceIDs ...string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	state := e.works[id]
	if state == nil || e.needSourcesLocked(state) != nil {
		// Unread is not seen: what a caller then sends again, the unique index
		// on the sources refuses.
		return false
	}
	return slices.ContainsFunc(sourceIDs, func(source string) bool { return state.SeenSources[source] })
}

// Card is the projected user-facing card. Exactly one exists per Work lineage;
// historical events never materialize additional cards (I6).
type Card struct {
	WorkID           WorkID    `json:"work_id"`
	Revision         uint64    `json:"revision"`
	Status           Status    `json:"status"`
	Title            string    `json:"title"`
	Actionable       bool      `json:"actionable"`
	Reason           string    `json:"reason,omitempty"`
	Summary          string    `json:"summary,omitempty"`
	AttemptSessionID string    `json:"attempt_session_id,omitempty"`
	Unread           bool      `json:"unread"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// ProjectCards derives the card projection from reduced state.
func ProjectCards(states []*State) []Card {
	cards := make([]Card, 0, len(states))
	for _, st := range states {
		card := Card{
			WorkID:    st.ID,
			Revision:  st.Revision,
			Status:    st.Status,
			Title:     st.Title,
			UpdatedAt: st.UpdatedAt,
		}
		if st.Attempt != nil {
			card.AttemptSessionID = st.Attempt.SessionID
		}
		switch {
		case st.Review != nil:
			card.Actionable = true
			card.Reason = st.Review.Reason
		case st.Status == StatusBlocked:
			card.Actionable = true
			card.Reason = "needs_input"
		}
		card.Summary = st.LastSummary
		if card.Summary == "" {
			card.Summary = st.Objective
		}
		card.Unread = card.Actionable
		cards = append(cards, card)
	}
	return cards
}

// Cards returns the current projection.
func (e *Engine) Cards() []Card {
	return ProjectCards(e.ListViews())
}

// WaitHistory returns every wait set on one Work, oldest first: what Brain
// said the Work waits for stays readable after the wait itself is released.
func (e *Engine) WaitHistory(id WorkID) ([]Event, error) {
	return eventsOf(e.db, id, KWakeSet, "")
}

// ReviewResolutions returns immutable resolution facts for one Work, including
// resolutions committed by accepted follow-ups rather than an operator resolve.
// Projection repair must not infer these decisions from current status alone.
func (e *Engine) ReviewResolutions(id WorkID) ([]Event, error) {
	return eventsOf(e.db, id, KReviewResolved, "")
}

// RetireAbsentPreparedAdmission consumes authoritative end-of-Session proof.
// Prepared historically also meant transport-submitted. Retirement preserves
// that uncertainty instead of asserting non-delivery, and fences late signals.
// Accepted, ambiguous and Host review deliveries retain their existing rules; a
// Worker send tagged with the review it answers is still a Worker send.
func (e *Engine) RetireAbsentPreparedAdmission(id WorkID, prior AdmissionState) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		a := st.AdmissionByToken(prior.TurnToken)
		if a == nil || a.SessionID != prior.SessionID || a.ProcessIdentity != prior.ProcessIdentity || a.PaneGeneration != prior.PaneGeneration || a.Receipt != prior.Receipt || a.PayloadSHA256 != prior.PayloadSHA256 || a.PreparedSeq != prior.PreparedSeq {
			return nil, ErrStaleInput
		}
		if a.Status == AdmissionRetired {
			return nil, nil
		}
		if a.Status != AdmissionPrepared || !a.WorkerSend() {
			return nil, ErrStaleInput
		}
		return []Event{{WorkID: id, Kind: KAdmissionRetired, TurnToken: a.TurnToken, SourceID: "admission-retire:" + string(a.TurnToken), At: now, Payload: AdmissionAbortedPayload{Reason: "prepared_session_absent_outcome_unknown"}}}, nil
	})
}

// ReleaseUnsentPreparedAdmission ends a Worker send that was prepared and never
// reached its transport marker. The marker is committed before the first byte
// can reach the provider and requires a prepared admission, so with no marker
// nothing was sent, and once this commits no sender can still mark and send
// it. The caller proves the sender is gone (a preparation older than this
// daemon process); this command checks the exact preparation is unchanged.
func (e *Engine) ReleaseUnsentPreparedAdmission(id WorkID, prior AdmissionState, reason string) (*State, error) {
	if strings.TrimSpace(reason) == "" {
		return nil, fmt.Errorf("%w: release reason required", ErrInvalidCommand)
	}
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		a := st.AdmissionByToken(prior.TurnToken)
		if a == nil || a.SessionID != prior.SessionID || a.Receipt != prior.Receipt ||
			a.PayloadSHA256 != prior.PayloadSHA256 || a.PreparedSeq != prior.PreparedSeq {
			return nil, ErrStaleInput
		}
		if a.Status == AdmissionAborted {
			return nil, nil
		}
		if a.Status != AdmissionPrepared || a.TransportStartedAt != nil || !a.WorkerSend() {
			return nil, ErrStaleInput
		}
		return []Event{{WorkID: id, Kind: KAdmissionAborted, TurnToken: a.TurnToken,
			SourceID: fmt.Sprintf("admission-unsent:%s:%d", a.TurnToken, a.PreparedSeq), At: now,
			Payload: AdmissionAbortedPayload{Reason: strings.TrimSpace(reason)}}}, nil
	})
}

// MarkAdmissionTransportStarted is persisted before starting the Session mutation.
// It deliberately retains the active preparation fence until admission or loss.
func (e *Engine) MarkAdmissionTransportStarted(id WorkID, token TurnToken) (*State, error) {
	return e.dispatch(id, func(st *State, now time.Time) ([]Event, error) {
		if st == nil {
			return nil, ErrUnknownWork
		}
		a := st.AdmissionByToken(token)
		if a == nil || a.Status != AdmissionPrepared {
			return nil, ErrStaleInput
		}
		if a.TransportStartedAt != nil {
			return nil, nil
		}
		return []Event{{WorkID: id, Kind: KAdmissionTransportStarted, TurnToken: token, SourceID: fmt.Sprintf("admission-transport:%s:%d", token, a.PreparedSeq), At: now, Payload: AdmissionAbortedPayload{}}}, nil
	})
}

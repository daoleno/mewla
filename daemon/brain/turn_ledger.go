package brain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/google/uuid"
)

// TurnRecord is the provider-facing read model for an accepted delegated turn
// in the presentation rows. Lifecycle State is the sole Work/Attempt/Event
// authority; these rows support transcript and Session presentation only and
// are rebuilt from accepted admissions after restart.
type TurnRecord struct {
	SessionID              string                   `json:"session_id"`
	TurnID                 string                   `json:"turn_id"`
	WorkID                 string                   `json:"work_id"`
	Status                 watcher.TurnStatus       `json:"status"`
	Receipt                string                   `json:"receipt,omitempty"`
	PaneGeneration         string                   `json:"pane_generation,omitempty"`
	ProcessIdentity        string                   `json:"process_identity,omitempty"`
	PayloadSHA256          string                   `json:"payload_sha256,omitempty"`
	Admission              watcher.TurnAdmission    `json:"admission,omitempty"`
	ActivityID             string                   `json:"activity_id,omitempty"`
	QueuedBehindActivityID string                   `json:"queued_behind_activity_id,omitempty"`
	Attention              string                   `json:"attention,omitempty"`
	ControlState           watcher.TurnControlState `json:"control_state,omitempty"`
	AcceptedAt             time.Time                `json:"accepted_at,omitempty"`
	SettledAt              *time.Time               `json:"settled_at,omitempty"`
	Summary                string                   `json:"summary,omitempty"`
	Facts                  []TurnFactRecord         `json:"facts"`
	// BlockedBy is the progress event id of the Control report that made the
	// turn Blocked (watcher.TurnSnapshot.BlockedBy).
	BlockedBy string `json:"blocked_by,omitempty"`
	// Asked is the last question the Worker raised by its own report, kept
	// after the turn goes on working (fsmRaiseOwedAsk). A prompt on its screen
	// is not one. AskedBy is that report's id.
	Asked   string             `json:"asked,omitempty"`
	AskedBy string             `json:"asked_by,omitempty"`
	AskedAt time.Time          `json:"asked_at,omitzero"`
	Hints   []watcher.TurnHint `json:"hints,omitempty"`
	// TranscriptBinding is the provider-native transcript identity recorded
	// at admission (Pi owned session flag/path), restored on rediscovery;
	// the equivalent Session label is only an advisory cache.
	TranscriptBinding watcher.TranscriptBinding `json:"transcript_binding,omitempty"`
	// SignalProtocol is true only when this Turn's random identity was carried
	// in its delegated prompt. It is an authority marker, not another identity.
	SignalProtocol bool `json:"signal_protocol,omitempty"`
	HostHandling   bool `json:"host_handling,omitempty"`
	// Reclaimed is set once this exact Turn's completed Session has been fully
	// torn down (pane gone, route released). Cleanup skips it from then on. It
	// is keyed by the Turn, not the pane id, so a reused pane id is never
	// mistaken for a finished teardown.
	Reclaimed bool `json:"reclaimed,omitempty"`
	// LeaseDeadline is the turn's own expected-next-check time (per-turn
	// liveness): minted fresh at admission, extended only by this turn's
	// Control lease facts, and the sole basis for session.stale. An old turn's
	// expired lease can never make a newer turn stale.
	LeaseDeadline time.Time `json:"lease_deadline,omitempty"`
	// DeclaredUntil is when the Worker said it would check in next, with its
	// latest report of this turn, and DeclaredPhase the phase of that report;
	// zero when it declared none. The watcher that runs the Worker holds the
	// same in memory only, so this is what outlives its restart.
	DeclaredUntil time.Time `json:"declared_until,omitzero"`
	DeclaredPhase string    `json:"declared_phase,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// turnReadCache finds a Turn of one committed turn table. It holds for as long
// as that table is the committed one: most writes change no Turn and keep it.
type turnReadCache struct {
	valid   bool
	turns   []TurnRecord
	current map[string]TurnRecord
	exact   map[string]*TurnRecord // into turns, which is never changed in place
}

// TurnFactRecord is one durable applied observation on a turn. FactID is the
// deterministic frozen identity (watcher.TurnFactID), so replayed and
// reordered facts dedupe identically across restart.
type TurnFactRecord struct {
	FactID  string                `json:"fact_id"`
	Kind    string                `json:"kind"`
	Class   watcher.EvidenceClass `json:"evidence_class"`
	Bound   bool                  `json:"bound,omitempty"`
	At      time.Time             `json:"at,omitempty"`
	Summary string                `json:"summary,omitempty"`
}

func validTurnStatus(status watcher.TurnStatus) bool {
	switch status {
	case watcher.TurnAdmitted, watcher.TurnAccepted, watcher.TurnRunning,
		watcher.TurnBlocked, watcher.TurnDone, watcher.TurnFailed, watcher.TurnUnknown:
		return true
	default:
		return false
	}
}

func validEvidenceClass(class watcher.EvidenceClass) bool {
	switch class {
	case watcher.EvidenceAbsent, watcher.EvidencePane,
		watcher.EvidenceControl, watcher.EvidenceReceipt, watcher.EvidenceLiveness,
		watcher.EvidenceProvider:
		return true
	default:
		return false
	}
}

func validateTurnLedger(turns []TurnRecord, workIDs map[string]struct{}) error {
	turnKeys := make(map[string]struct{}, len(turns))
	for index, turn := range turns {
		if err := validateTurnRecord(turn); err != nil {
			return fmt.Errorf("brain_turns[%d]: %w", index, err)
		}
		if _, exists := workIDs[turn.WorkID]; !exists {
			return fmt.Errorf("brain_turns[%d]: unknown work_id %q", index, turn.WorkID)
		}
		key := turn.SessionID + "\x00" + turn.TurnID
		if _, exists := turnKeys[key]; exists {
			return fmt.Errorf("brain_turns[%d]: duplicate session_id/turn_id %q/%q", index, turn.SessionID, turn.TurnID)
		}
		turnKeys[key] = struct{}{}
		factIDs := make(map[string]struct{}, len(turn.Facts))
		for factIndex, fact := range turn.Facts {
			if strings.TrimSpace(fact.FactID) == "" || strings.TrimSpace(fact.Kind) == "" {
				return fmt.Errorf("brain_turns[%d].facts[%d]: fact_id and kind are required", index, factIndex)
			}
			if !validEvidenceClass(fact.Class) {
				return fmt.Errorf("brain_turns[%d].facts[%d]: invalid evidence class %q", index, factIndex, fact.Class)
			}
			if _, exists := factIDs[fact.FactID]; exists {
				return fmt.Errorf("brain_turns[%d].facts[%d]: duplicate fact_id %q", index, factIndex, fact.FactID)
			}
			factIDs[fact.FactID] = struct{}{}
		}
		hintKinds := make(map[string]struct{}, len(turn.Hints))
		for hintIndex, hint := range turn.Hints {
			if !validEvidenceClass(hint.Class) {
				return fmt.Errorf("brain_turns[%d].hints[%d]: invalid evidence class %q", index, hintIndex, hint.Class)
			}
			if _, exists := hintKinds[hint.Kind]; exists {
				return fmt.Errorf("brain_turns[%d].hints[%d]: duplicate hint kind %q", index, hintIndex, hint.Kind)
			}
			hintKinds[hint.Kind] = struct{}{}
		}
	}
	return nil
}

func validateTurnRecord(turn TurnRecord) error {
	if strings.TrimSpace(turn.SessionID) == "" {
		return fmt.Errorf("session_id is required")
	}
	if strings.TrimSpace(turn.TurnID) == "" {
		return fmt.Errorf("turn_id is required")
	}
	if strings.TrimSpace(turn.WorkID) == "" {
		return fmt.Errorf("work_id is required")
	}
	if !validTurnStatus(turn.Status) {
		return fmt.Errorf("invalid status %q", turn.Status)
	}
	if turn.ControlState != watcher.TurnControlOwned &&
		turn.ControlState != watcher.TurnControlOwnershipLost {
		return fmt.Errorf("invalid control_state %q", turn.ControlState)
	}
	if turn.SignalProtocol {
		if turn.Receipt != turn.TurnID || len(turn.PayloadSHA256) != sha256.Size*2 {
			return fmt.Errorf("signal-protocol Turn requires its exact receipt identity and payload digest")
		}
		if _, err := hex.DecodeString(turn.PayloadSHA256); err != nil {
			return fmt.Errorf("signal-protocol Turn requires a SHA-256 payload digest")
		}
	}
	if turn.AcceptedAt.IsZero() || turn.UpdatedAt.IsZero() {
		return fmt.Errorf("accepted_at and updated_at are required")
	}
	switch turn.Status {
	case watcher.TurnDone, watcher.TurnFailed, watcher.TurnUnknown:
		if turn.SettledAt == nil {
			return fmt.Errorf("terminal turn requires settled_at")
		}
	}
	for _, fact := range turn.Facts {
		if fact.Class == watcher.EvidenceAbsent && strings.TrimSpace(fact.FactID) != "" {
			return fmt.Errorf("absent-class facts cannot be applied")
		}
	}
	if !turn.TranscriptBinding.Empty() {
		if strings.TrimSpace(turn.TranscriptBinding.Provider) != "pi" ||
			(turn.TranscriptBinding.PiFlag != "--session" && turn.TranscriptBinding.PiFlag != "--session-dir") ||
			!filepath.IsAbs(turn.TranscriptBinding.PiPath) {
			return fmt.Errorf("invalid transcript binding")
		}
	}
	return nil
}

// promptReport says a blocked report is about a prompt on the Worker's screen
// (watcher.PromptEventDetails): answering it ends it.
func promptReport(details string) bool {
	var report struct {
		Event string `json:"event"`
	}
	_ = json.Unmarshal([]byte(details), &report)
	return report.Event == "prompt_blocked"
}

// said is the Worker's own last words in this turn: the summary while it is
// one, else that of its latest report.
func (t TurnRecord) said() string {
	if words := classifier.PersonWords(t.Summary); words != "" {
		return words
	}
	for index := len(t.Facts) - 1; index >= 0; index-- {
		if t.Facts[index].Class != watcher.EvidenceControl {
			continue
		}
		if words := classifier.PersonWords(t.Facts[index].Summary); words != "" {
			return words
		}
	}
	return ""
}

func (t TurnRecord) snapshot() watcher.TurnSnapshot {
	snapshot := watcher.TurnSnapshot{
		SessionID:              t.SessionID,
		TurnID:                 t.TurnID,
		Status:                 t.Status,
		AcceptedAt:             t.AcceptedAt,
		SettledAt:              cloneTimePointer(t.SettledAt),
		Summary:                t.Summary,
		Said:                   t.said(),
		Attention:              t.Attention,
		ControlState:           t.ControlState,
		ActivityID:             t.ActivityID,
		QueuedBehindActivityID: t.QueuedBehindActivityID,
		Admission:              t.Admission,
		HasAdmission:           !t.Admission.Empty(),
		Hints:                  append([]watcher.TurnHint(nil), t.Hints...),
		PaneGeneration:         t.PaneGeneration,
		ProcessIdentity:        t.ProcessIdentity,
		TranscriptBinding:      t.TranscriptBinding,
		LeaseDeadline:          t.LeaseDeadline,
		DeclaredUntil:          t.DeclaredUntil,
		SignalProtocol:         t.SignalProtocol,
		PayloadSHA256:          t.PayloadSHA256,
		Reclaimed:              t.Reclaimed,
		BlockedBy:              t.BlockedBy,
		UpdatedAt:              t.UpdatedAt,
	}
	return snapshot
}

// turnLeaseGrace is the fresh per-turn liveness minted at admission: the
// turn's own expected-next-check deadline before its first progress lease
// arrives. It is per-turn, so a newly admitted turn can never inherit an old
// turn's expired lease (the false-stale incident).
const turnLeaseGrace = 10 * time.Minute

// turnEndedWithoutReport is a signal turn's summary once its provider turn
// ended (Claude's Stop hook, the transcript's end of turn) and the Worker has
// not reported: the Session is no longer running, and the turn waits for the
// report, or for the stall supervisor to tell Brain.
const turnEndedWithoutReport = "Turn ended without a progress report; waiting for the Worker's report"

// PrepareInputAdmission persists one exact pre-mutation input transaction
// for the current provider pane/process generation. A pending row is a
// transaction, not a Session or generation mutex: several distinct pending
// transactions may coexist for the same Session and provider generation, and
// each resolves, aborts, or retires only from its own exact evidence. An
// ambiguous older transaction never blocks a newer one. The method never
// appends to brain_turns and therefore cannot replace the current running
// Turn. The provider baseline already classified by the watcher is rechecked
// against the authoritative current row under the Store lock.
func (s *Store) PrepareInputAdmission(candidate watcher.InputAdmission) (watcher.InputAdmission, bool, error) {
	if s == nil || s.fsm == nil {
		return watcher.InputAdmission{}, false, fmt.Errorf("brain store is not configured")
	}
	candidate = normalizeInputAdmission(candidate)
	if err := validateInputAdmissionCandidate(candidate); err != nil {
		return watcher.InputAdmission{}, false, err
	}
	if candidate.ClaimToken == "" {
		// A delegated Worker's input; Brain's own Host turns carry a claim.
		if err := s.RefuseStandingWorker(candidate.WorkID); err != nil {
			return watcher.InputAdmission{}, false, err
		}
	}
	st, err := s.fsmStateForAdmission(candidate)
	if err != nil {
		return watcher.InputAdmission{}, false, err
	}
	mode := lifecycle.AdmissionFresh
	if candidate.Mode == watcher.InputAdmissionConditionalSteer {
		mode = lifecycle.AdmissionConditionalSteer
	}
	purpose := lifecycle.AdmissionPurpose(strings.TrimSpace(candidate.Purpose))
	purposeID := strings.TrimSpace(candidate.PurposeID)
	if st.Review != nil && st.Review.Handler != nil && candidate.ClaimToken == "" {
		purpose = lifecycle.AdmissionPurposeReview
		purposeID = st.Review.Handler.HandlerID
		// A review-bound correction is a new lifecycle Turn even when the
		// provider implements the input as steering within one Activity.
		mode = lifecycle.AdmissionFresh
	}
	input := lifecycle.PrepareAdmissionInput{
		SessionID: candidate.SessionID, TurnToken: lifecycle.TurnToken(candidate.ProposedTurnID),
		Receipt: candidate.Receipt, ClaimToken: candidate.ClaimToken, PayloadSHA256: candidate.PayloadSHA256,
		ProcessIdentity: candidate.ProcessIdentity, PaneGeneration: candidate.PaneGeneration,
		Mode: mode, ExistingTurnToken: lifecycle.TurnToken(candidate.ExistingTurnID),
		BaselineActivityID: candidate.BaselineActivityID, SignalProtocol: candidate.SignalProtocol,
		AttemptedAt:        candidate.AcceptedAt.UTC(),
		TranscriptProvider: candidate.TranscriptBinding.Provider, TranscriptFlag: candidate.TranscriptBinding.PiFlag,
		TranscriptPath: candidate.TranscriptBinding.PiPath, Purpose: purpose, PurposeID: purposeID,
	}
	if st.Status.Terminal() && admissionReopens(st) {
		// A follow-up to the Worker of a runtime-settled Work reopens it.
		if _, err := s.ReopenSettledWork(string(st.ID), "A follow-up was sent to the Worker."); err != nil {
			return watcher.InputAdmission{}, false, err
		}
	}
	applied, next, err := s.fsm.PrepareAdmission(st.ID, input)
	if err != nil {
		return watcher.InputAdmission{}, false, err
	}
	if err := s.SyncWorkProjection(string(st.ID)); err != nil {
		// The caller has not crossed the transport marker/mutation boundary.
		// Do not strand an active preparation when its read model failed.
		if applied {
			_, abortErr := s.fsm.AbortPreparedAdmission(st.ID, lifecycle.TurnToken(candidate.ProposedTurnID), candidate.Receipt, candidate.PayloadSHA256)
			err = errors.Join(err, abortErr)
		}
		return watcher.InputAdmission{}, false, err
	}
	return admissionSnapshot(next, next.AdmissionByToken(lifecycle.TurnToken(candidate.ProposedTurnID))), applied, nil
}

func normalizeInputAdmission(candidate watcher.InputAdmission) watcher.InputAdmission {
	candidate.WorkID = strings.TrimSpace(candidate.WorkID)
	candidate.SessionID = strings.TrimSpace(candidate.SessionID)
	candidate.ProposedTurnID = strings.TrimSpace(candidate.ProposedTurnID)
	candidate.Receipt = strings.TrimSpace(candidate.Receipt)
	candidate.ClaimToken = strings.TrimSpace(candidate.ClaimToken)
	candidate.PayloadSHA256 = strings.TrimSpace(candidate.PayloadSHA256)
	candidate.ProcessIdentity = strings.TrimSpace(candidate.ProcessIdentity)
	candidate.PaneGeneration = strings.TrimSpace(candidate.PaneGeneration)
	candidate.ExistingTurnID = strings.TrimSpace(candidate.ExistingTurnID)
	candidate.BaselineActivityID = strings.TrimSpace(candidate.BaselineActivityID)
	return candidate
}

func validateInputAdmissionCandidate(candidate watcher.InputAdmission) error {
	if candidate.SessionID == "" || candidate.ProposedTurnID == "" || candidate.Receipt == "" ||
		candidate.PayloadSHA256 == "" || candidate.ProcessIdentity == "" || candidate.PaneGeneration == "" || candidate.AcceptedAt.IsZero() {
		return fmt.Errorf("submission identity, receipt, payload digest, process, pane, and accepted_at are required")
	}
	if len(candidate.PayloadSHA256) != sha256.Size*2 {
		return fmt.Errorf("payload_sha256 must be a SHA-256 hex digest")
	}
	if _, err := hex.DecodeString(candidate.PayloadSHA256); err != nil {
		return fmt.Errorf("payload_sha256 must be a SHA-256 hex digest")
	}
	if candidate.Mode != watcher.InputAdmissionFresh && candidate.Mode != watcher.InputAdmissionConditionalSteer {
		return fmt.Errorf("invalid submission mode %q", candidate.Mode)
	}
	return nil
}

func (s *Store) fsmStateForAdmission(candidate watcher.InputAdmission) (*lifecycle.State, error) {
	st, found, err := s.fsmAdmissionTarget(candidate.WorkID, candidate.SessionID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("no active Brain Work owns delegated Session %s; input was not submitted", candidate.SessionID)
	}
	if candidate.WorkID != "" && candidate.ClaimToken != "" {
		if candidate.Receipt != candidate.ProposedTurnID || st.Review == nil || st.Review.Handler == nil ||
			st.Review.Handler.HandlerID != candidate.ClaimToken ||
			st.Review.Handler.HandlerToken != lifecycle.TurnToken(candidate.ProposedTurnID) {
			return nil, ErrEventClaim
		}
	}
	return st, nil
}

// fsmAdmissionTarget is the Work a delegated input is admitted on: the named
// Work, else the one whose Attempt runs on the Session.
func (s *Store) fsmAdmissionTarget(workID, sessionID string) (*lifecycle.State, bool, error) {
	if workID = strings.TrimSpace(workID); workID != "" {
		st, err := s.fsmState(workID)
		if err != nil {
			return nil, false, err
		}
		return st, true, nil
	}
	st, found := s.fsmWorkByAttemptSession(sessionID)
	return st, found, nil
}

// admissionReopens: a follow-up reopens a Work the runtime settled; a Work
// that Brain or the person closed stays closed.
func admissionReopens(st *lifecycle.State) bool {
	return st.ClosedBy == lifecycle.ActorRuntime
}

// DelegatedInputTakes reports whether a delegated input to sessionID (on
// workID, or on the Work whose Attempt runs on the Session when workID is
// empty) could be admitted at all. False means admission refuses it for good:
// no Work owns the Session, or its Work was closed and does not reopen. A
// named Work that does not exist is ErrWorkNotFound.
func (s *Store) DelegatedInputTakes(workID, sessionID string) (bool, error) {
	if s == nil || s.fsm == nil {
		return false, fmt.Errorf("brain store is not configured")
	}
	st, found, err := s.fsmAdmissionTarget(workID, sessionID)
	if errors.Is(err, lifecycle.ErrUnknownWork) {
		return false, ErrWorkNotFound
	}
	if err != nil || !found {
		return false, err
	}
	return !st.Status.Terminal() || admissionReopens(st), nil
}

// InputAdmission reads one exact ledger-owned submission transaction.
func (s *Store) InputAdmission(sessionID, proposedTurnID string) (watcher.InputAdmission, bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	proposedTurnID = strings.TrimSpace(proposedTurnID)
	if s == nil || sessionID == "" || proposedTurnID == "" {
		return watcher.InputAdmission{}, false, nil
	}
	st, found := s.fsm.Find(func(st *lifecycle.State) bool {
		admission := st.AdmissionByToken(lifecycle.TurnToken(proposedTurnID))
		return admission != nil && admission.SessionID == sessionID
	})
	if !found {
		return watcher.InputAdmission{}, false, nil
	}
	return admissionSnapshot(st, st.AdmissionByToken(lifecycle.TurnToken(proposedTurnID))), true, nil
}

// PendingInputAdmissions returns every unresolved submission for a Session in
// deterministic preparation order (AcceptedAt, then ProposedTurnID). It lets
// the normal provider poll resolve each post-mutation crash transaction from
// its own exact evidence without replaying input or consulting the Session for
// canonical ownership. Several distinct pending transactions may coexist for
// one Session; the caller resolves each only when its exact identity matches.
//
// The watcher asks for every Session on every poll; one pass over every Work
// answers all of them and holds until the lifecycle engine commits again.
func (s *Store) PendingInputAdmissions(sessionID string) ([]watcher.InputAdmission, error) {
	sessionID = strings.TrimSpace(sessionID)
	if s == nil || sessionID == "" {
		return nil, nil
	}
	return append(make([]watcher.InputAdmission, 0), s.pendingAdmissionsBySession()[sessionID]...), nil
}

// pendingAdmissions is every Session's unresolved submissions, as of the
// lifecycle engine's seq.
type pendingAdmissions struct {
	mu        sync.Mutex
	seq       uint64
	valid     bool
	bySession map[string][]watcher.InputAdmission
}

func (s *Store) pendingAdmissionsBySession() map[string][]watcher.InputAdmission {
	s.pending.mu.Lock()
	defer s.pending.mu.Unlock()
	// Seq is read before the pass, so what the pass sees is at least as new
	// as the seq it is kept under; a commit in between only makes the next
	// call pass again.
	seq := s.fsm.Seq()
	if s.pending.valid && s.pending.seq == seq {
		return s.pending.bySession
	}
	bySession := map[string][]watcher.InputAdmission{}
	s.fsm.Each(func(st *lifecycle.State) {
		admission := st.ActiveAdmission()
		if admission != nil && admission.SessionID != "" &&
			(admission.Status == lifecycle.AdmissionPrepared || admission.Status == lifecycle.AdmissionAmbiguous) {
			bySession[admission.SessionID] = append(bySession[admission.SessionID], admissionSnapshot(st, admission))
		}
	})
	for _, out := range bySession {
		sort.SliceStable(out, func(left, right int) bool {
			if out[left].AcceptedAt.Equal(out[right].AcceptedAt) {
				return out[left].ProposedTurnID < out[right].ProposedTurnID
			}
			return out[left].AcceptedAt.Before(out[right].AcceptedAt)
		})
	}
	s.pending.seq, s.pending.valid, s.pending.bySession = seq, true, bySession
	return bySession
}

func admissionSnapshot(st *lifecycle.State, admission *lifecycle.AdmissionState) watcher.InputAdmission {
	if st == nil || admission == nil {
		return watcher.InputAdmission{}
	}
	state := watcher.InputAdmissionPending
	switch admission.Status {
	case lifecycle.AdmissionAccepted:
		state = watcher.InputAdmissionResolved
	case lifecycle.AdmissionRetired:
		state = watcher.InputAdmissionRetired
	case lifecycle.AdmissionAborted:
		state = watcher.InputAdmissionAborted
	case lifecycle.AdmissionAmbiguous:
		state = watcher.InputAdmissionPending
	}
	mode := watcher.InputAdmissionFresh
	if admission.Mode == lifecycle.AdmissionConditionalSteer {
		mode = watcher.InputAdmissionConditionalSteer
	}
	return watcher.InputAdmission{
		WorkID: string(st.ID), SessionID: admission.SessionID, ProposedTurnID: string(admission.TurnToken),
		Receipt: admission.Receipt, ClaimToken: admission.ClaimToken, PayloadSHA256: admission.PayloadSHA256,
		ProcessIdentity: admission.ProcessIdentity, PaneGeneration: admission.PaneGeneration,
		AcceptedAt: admission.AttemptedAt, Mode: mode, ExistingTurnID: string(admission.ExistingTurnToken),
		BaselineActivityID: admission.BaselineActivityID, SignalProtocol: admission.SignalProtocol,
		Purpose: string(admission.Purpose), PurposeID: admission.PurposeID,
		State: state, ResolvedTurnID: string(admission.ResultTurnToken), ResolvedActivityID: admission.ActivityID,
		ResolvedAdmission: watcher.TurnAdmission{Stream: admission.AdmissionStream, ID: admission.AdmissionID,
			Cursor: admission.AdmissionCursor, SHA256: admission.PayloadSHA256, At: admission.AdmissionAt},
		TranscriptBinding: watcher.TranscriptBinding{Provider: admission.TranscriptProvider, PiFlag: admission.TranscriptFlag, PiPath: admission.TranscriptPath},
	}
}

// AbortInputAdmission permanently closes a pre-mutation transaction without
// creating a Turn. Only a successfully persisted Abort may be reported as
// NotSubmitted; an abort write failure leaves the outcome ambiguous.
func (s *Store) AbortInputAdmission(sessionID, proposedTurnID, receipt, payloadSHA256 string) (watcher.InputAdmission, error) {
	sessionID = strings.TrimSpace(sessionID)
	proposedTurnID = strings.TrimSpace(proposedTurnID)
	receipt = strings.TrimSpace(receipt)
	payloadSHA256 = strings.TrimSpace(payloadSHA256)
	if s == nil || s.fsm == nil {
		return watcher.InputAdmission{}, fmt.Errorf("brain store is not configured")
	}
	st, found := s.fsm.Find(func(st *lifecycle.State) bool {
		admission := st.AdmissionByToken(lifecycle.TurnToken(proposedTurnID))
		return admission != nil && admission.SessionID == sessionID
	})
	if !found {
		return watcher.InputAdmission{}, fmt.Errorf("pending submission not found")
	}
	next, err := s.fsm.AbortAdmission(st.ID, lifecycle.TurnToken(proposedTurnID), receipt, payloadSHA256, "proved_not_submitted")
	if err != nil {
		return watcher.InputAdmission{}, err
	}
	if err := s.SyncWorkProjection(string(st.ID)); err != nil {
		return watcher.InputAdmission{}, err
	}
	return admissionSnapshot(next, next.AdmissionByToken(lifecycle.TurnToken(proposedTurnID))), nil
}

// AbortUnmarkedInputAdmission is called only by the serialized transport owner
// after proving the same process/pane generation and absence of its pre-mutation
// marker. It closes a prepared transaction left by failed projection persistence;
// neither input nor prior accepted/ambiguous evidence can be replayed here.
func (s *Store) AbortUnmarkedInputAdmission(candidate watcher.InputAdmission) error {
	st, admission, err := s.fsmAdmission(candidate.SessionID, candidate.ProposedTurnID)
	if err != nil {
		return err
	}
	if string(st.ID) != candidate.WorkID || !admission.WorkerSend() ||
		admission.ProcessIdentity != candidate.ProcessIdentity || admission.PaneGeneration != candidate.PaneGeneration {
		return fmt.Errorf("unmarked admission identity mismatch")
	}
	if _, err := s.fsm.AbortPreparedAdmission(st.ID, admission.TurnToken, candidate.Receipt, candidate.PayloadSHA256); err != nil {
		return err
	}
	return s.SyncWorkProjection(string(st.ID))
}

// MarkInputAdmissionAmbiguous records that the target-bound mutation queue
// started but provider acceptance is not yet proven. This is canonical
// non-replayable state, not a Session receipt convention.
func (s *Store) MarkInputAdmissionAmbiguous(sessionID, proposedTurnID, reason string) error {
	st, _, err := s.fsmAdmission(strings.TrimSpace(sessionID), strings.TrimSpace(proposedTurnID))
	if err != nil {
		return err
	}
	if _, err := s.fsm.MarkAdmissionAmbiguous(st.ID, lifecycle.TurnToken(strings.TrimSpace(proposedTurnID)), strings.TrimSpace(reason)); err != nil {
		return err
	}
	return s.SyncWorkProjection(string(st.ID))
}

// ResolveInputAdmission atomically resolves provider admission and canonical
// ownership. Same exact baseline Activity resolves as steering to the
// existing Turn. Only a different confirmed Activity promotes the proposed
// fresh Turn. The provider admission digest must exactly match the pending
// payload digest.
func (s *Store) ResolveInputAdmission(resolution watcher.InputAdmissionResolution) (watcher.InputAdmission, error) {
	resolution.SessionID = strings.TrimSpace(resolution.SessionID)
	resolution.ProposedTurnID = strings.TrimSpace(resolution.ProposedTurnID)
	resolution.Receipt = strings.TrimSpace(resolution.Receipt)
	resolution.PayloadSHA256 = strings.TrimSpace(resolution.PayloadSHA256)
	resolution.ActivityID = strings.TrimSpace(resolution.ActivityID)
	resolution.Admission.SHA256 = strings.TrimSpace(resolution.Admission.SHA256)
	if s == nil || s.fsm == nil {
		return watcher.InputAdmission{}, fmt.Errorf("brain store is not configured")
	}
	if resolution.Admission.Empty() ||
		resolution.Admission.SHA256 == "" || resolution.Admission.SHA256 != resolution.PayloadSHA256 {
		return watcher.InputAdmission{}, fmt.Errorf("provider admission does not match the pending payload digest")
	}
	st, admission, err := s.fsmAdmission(resolution.SessionID, resolution.ProposedTurnID)
	if err != nil {
		return watcher.InputAdmission{}, err
	}
	if resolution.ActivityID == "" && (admission.ClaimToken == "" || admission.BaselineActivityID == "") {
		return watcher.InputAdmission{}, fmt.Errorf("provider admission has no Activity outside a queued Brain Review")
	}
	next, err := s.fsm.AcceptAdmission(st.ID, lifecycle.TurnToken(resolution.ProposedTurnID), lifecycle.AcceptAdmissionInput{
		SessionID: resolution.SessionID, Receipt: resolution.Receipt, PayloadSHA256: resolution.PayloadSHA256,
		ActivityID: resolution.ActivityID, AdmissionStream: resolution.Admission.Stream,
		AdmissionID: resolution.Admission.ID, AdmissionCursor: resolution.Admission.Cursor,
		AdmissionSHA256: resolution.Admission.SHA256, AdmissionAt: resolution.Admission.At,
	})
	if err != nil {
		return watcher.InputAdmission{}, err
	}
	accepted := next.AdmissionByToken(admission.TurnToken)
	if err := s.SyncWorkProjection(string(st.ID)); err != nil {
		return watcher.InputAdmission{}, err
	}
	if err := s.projectAcceptedAdmission(next, accepted, resolution); err != nil {
		return watcher.InputAdmission{}, err
	}
	// The accepted Turn row now exists, so the canonical review-nextAttempt
	// projection can bind its exact provider token without an inference window.
	if err := s.SyncWorkProjection(string(st.ID)); err != nil {
		return watcher.InputAdmission{}, err
	}
	s.broadcastWorkChange(string(st.ID))
	return admissionSnapshot(next, accepted), nil
}

// rebuildFSMProjections derives every mutable read model from Lifecycle after
// crash/restart. Work rows are projected before provider-facing Turn rows, so
// projection validation never mistakes accepted-but-not-admitted input for an
// active Attempt.
func (s *Store) rebuildFSMProjections(timing *openTiming) error {
	if s == nil || s.fsm == nil {
		return fmt.Errorf("brain store is not configured")
	}
	states := s.fsm.ListViews()
	if len(states) == 0 {
		return nil
	}
	// Recovery owns one private presentation image until every Work and accepted
	// admission has been projected. Persist it once before publishing cards;
	// readers cannot observe a partially repaired image.
	s.mu.Lock()
	defer s.mu.Unlock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		return err
	}
	timing.lap("repair_load")
	now := s.nowUTC()
	if database.resting != nil {
		// A Work that rests as Lifecycle has it needs no repair.
		rows := make(map[string]Work, len(database.BrainWork))
		for _, item := range database.BrainWork {
			rows[item.ID] = item
		}
		for _, st := range states {
			if work := database.resting.of(string(st.ID)); work != nil && !settledInLifecycle(rows[string(st.ID)], st, work.turns) {
				if err := database.whole(string(st.ID)); err != nil {
					return err
				}
			}
		}
		states = slices.DeleteFunc(states, func(st *lifecycle.State) bool { return database.resting.of(string(st.ID)) != nil })
	}
	database.indexForSync()
	for _, st := range states {
		if err := s.fsmSyncWorkLocked(&database, string(st.ID), now); err != nil {
			return fmt.Errorf("project Work %s: %w", st.ID, err)
		}
	}
	for _, st := range states {
		admissions := make([]*lifecycle.AdmissionState, 0, len(st.Admissions))
		for _, admission := range st.Admissions {
			admissions = append(admissions, admission)
		}
		// Acceptance sequence is authoritative even when wall clocks tie or move backward.
		sort.Slice(admissions, func(i, j int) bool {
			return admissions[i].AcceptedSeq < admissions[j].AcceptedSeq
		})
		for _, admission := range admissions {
			if admission != nil && admission.Status == lifecycle.AdmissionAccepted {
				resolvedAt := admission.AttemptedAt
				if admission.SettledAt != nil && !admission.SettledAt.IsZero() {
					resolvedAt = *admission.SettledAt
				}
				resolution := watcher.InputAdmissionResolution{
					SessionID: admission.SessionID, ProposedTurnID: string(admission.TurnToken),
					Receipt: admission.Receipt, PayloadSHA256: admission.PayloadSHA256,
					ActivityID: admission.ActivityID, ResolvedAt: resolvedAt,
					Admission: watcher.TurnAdmission{Stream: admission.AdmissionStream, ID: admission.AdmissionID,
						Cursor: admission.AdmissionCursor, SHA256: admission.PayloadSHA256, At: admission.AdmissionAt},
				}
				if err := projectAcceptedAdmission(&database, st, admission, resolution, now); err != nil {
					return fmt.Errorf("project admission %s: %w", admission.TurnToken, err)
				}
			}
		}
	}
	// Accepted admission rows are present now. Re-project Work once more so all
	// presentation fields reflect the final canonical aggregate image.
	for _, st := range states {
		if err := s.fsmSyncWorkLocked(&database, string(st.ID), now); err != nil {
			return fmt.Errorf("bind accepted Work projection %s: %w", st.ID, err)
		}
	}
	timing.lap("repair_project")
	if err := s.persistPresentationLocked(database); err != nil {
		return err
	}
	timing.lap("repair_persist")
	workIDs := make([]string, 0, len(states))
	for _, st := range states {
		workIDs = append(workIDs, string(st.ID))
	}
	err = s.rebuildWorkCardsLocked(database, workIDs)
	timing.lap("repair_cards")
	return err
}

func (s *Store) fsmAdmission(sessionID, proposedTurnID string) (*lifecycle.State, *lifecycle.AdmissionState, error) {
	st, found := s.fsm.Find(func(st *lifecycle.State) bool {
		admission := st.AdmissionByToken(lifecycle.TurnToken(proposedTurnID))
		return admission != nil && admission.SessionID == sessionID
	})
	if !found {
		return nil, nil, fmt.Errorf("pending submission not found")
	}
	return st, st.AdmissionByToken(lifecycle.TurnToken(proposedTurnID)), nil
}

// projectAcceptedAdmission maintains the provider-facing Turn read model.
// Failure cannot revoke the already-committed Lifecycle fact; restart repair
// deterministically rebuilds this projection from the exact State admission.
func (s *Store) projectAcceptedAdmission(st *lifecycle.State, admission *lifecycle.AdmissionState, resolution watcher.InputAdmissionResolution) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		return err
	}
	if err := projectAcceptedAdmission(&database, st, admission, resolution, s.nowUTC()); err != nil {
		return err
	}
	return s.persistPresentationLocked(database)
}

// projectAcceptedAdmission mutates only the caller's private projection image.
// Both single-admission commits and startup recovery use the same reducer.
func projectAcceptedAdmission(database *presentationDatabase, st *lifecycle.State, admission *lifecycle.AdmissionState, resolution watcher.InputAdmissionResolution, now time.Time) error {
	if st == nil || admission == nil {
		return fmt.Errorf("accepted admission projection is missing canonical state")
	}
	resultTurnID := string(admission.ResultTurnToken)
	if resultTurnID == "" {
		return fmt.Errorf("accepted admission %s has no aggregate result token", admission.TurnToken)
	}
	if err := database.whole(string(st.ID)); err != nil {
		return err
	}
	leaseFrom := resolution.ResolvedAt
	if leaseFrom.IsZero() {
		leaseFrom = now
	}
	if index := database.turnIndexOf(admission.SessionID, resultTurnID); index >= 0 {
		turn := &database.BrainTurns[index]
		before := *turn
		turn.ActivityID, turn.Admission = resolution.ActivityID, resolution.Admission
		turn.QueuedBehindActivityID = admission.BaselineActivityID
		if admission.ResultTurnToken == admission.TurnToken {
			turn.WorkID = string(st.ID)
			turn.Receipt = admission.Receipt
			turn.PaneGeneration = admission.PaneGeneration
			turn.ProcessIdentity = admission.ProcessIdentity
			turn.PayloadSHA256 = admission.PayloadSHA256
			turn.AcceptedAt = admission.AttemptedAt.UTC()
			turn.TranscriptBinding = watcher.TranscriptBinding{Provider: admission.TranscriptProvider,
				PiFlag: admission.TranscriptFlag, PiPath: admission.TranscriptPath}
			turn.SignalProtocol = admission.SignalProtocol
			turn.HostHandling = admission.ClaimToken != ""
		}
		lease := leaseFrom.Add(turnLeaseGrace).UTC()
		if lease.After(turn.LeaseDeadline) {
			turn.LeaseDeadline = lease
		}
		// updated_at is when the turn last changed. Re-projecting the same
		// admission, as every daemon start does for every accepted turn, leaves
		// the row as it was: stamping it rewrote every turn row in one
		// transaction on each start.
		if !reflect.DeepEqual(before, *turn) {
			turn.UpdatedAt = now
		}
		return nil
	}
	if admission.AttemptedAt.IsZero() {
		return fmt.Errorf("accepted admission %s has no attempted_at", admission.TurnToken)
	}
	acceptedAt := admission.AttemptedAt.UTC()
	fact := watcher.TurnFact{SessionID: admission.SessionID, TurnID: resultTurnID,
		Class: watcher.EvidenceReceipt, Kind: "admission",
		SourceID: "receipt\x00" + admission.Receipt + "\x00accepted\x00" + admission.PayloadSHA256}
	return database.addTurn(TurnRecord{
		SessionID: admission.SessionID, TurnID: resultTurnID, WorkID: string(st.ID),
		Status: watcher.TurnAccepted, Receipt: admission.Receipt, PaneGeneration: admission.PaneGeneration,
		ProcessIdentity: admission.ProcessIdentity, PayloadSHA256: admission.PayloadSHA256,
		Admission: resolution.Admission, ActivityID: resolution.ActivityID, AcceptedAt: acceptedAt,
		QueuedBehindActivityID: admission.BaselineActivityID,
		Summary:                "Delegated input accepted", Facts: []TurnFactRecord{{FactID: fact.TurnFactIDFor(),
			Kind: fact.Kind, Class: fact.Class, At: leaseFrom.UTC(), Summary: "Delegated input accepted"}},
		TranscriptBinding: watcher.TranscriptBinding{Provider: admission.TranscriptProvider, PiFlag: admission.TranscriptFlag, PiPath: admission.TranscriptPath},
		SignalProtocol:    admission.SignalProtocol, HostHandling: admission.ClaimToken != "",
		LeaseDeadline: leaseFrom.Add(turnLeaseGrace).UTC(), UpdatedAt: now,
	})
}

// Turn returns the canonical snapshot for the current turn of the session.
func (s *Store) Turn(sessionID string) (watcher.TurnSnapshot, bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	if s == nil || sessionID == "" {
		return watcher.TurnSnapshot{}, false, nil
	}
	// A live aggregate owner is the current prompt authority. Never select a
	// different Turn by projection timestamp or lexical token ordering.
	attemptState, hasAttempt := s.fsmWorkByAttemptSession(sessionID)
	s.mu.Lock()
	defer s.mu.Unlock()
	turns, err := s.turnRecordsLocked()
	if err != nil {
		return watcher.TurnSnapshot{}, false, err
	}
	if hasAttempt && attemptState.Attempt != nil {
		attemptToken := string(attemptState.Attempt.TurnToken)
		if turn, found := turns.exact[turnRecordKey(sessionID, attemptToken)]; found {
			snapshot := turn.snapshot()
			snapshot.LeaseDeadline = attemptState.Attempt.LeaseDeadline
			if admission := attemptState.AdmissionByToken(attemptState.Attempt.TurnToken); admission != nil &&
				admission.ResultTurnToken == attemptState.Attempt.TurnToken {
				snapshot.SignalProtocol = admission.SignalProtocol
			}
			return snapshot, true, nil
		}
		// Admission and ownership commit before the disposable Turn row. If a
		// concurrent read lands in that repair interval, derive the snapshot
		// directly from the exact aggregate token instead of returning an older
		// row or manufacturing an identity.
		current := attemptState.CurrentTurn()
		if current == nil || string(current.TurnToken) != attemptToken {
			return watcher.TurnSnapshot{}, false, fmt.Errorf("canonical Attempt %s has no matching aggregate Turn", attemptToken)
		}
		snapshot := watcher.TurnSnapshot{
			SessionID: sessionID, TurnID: attemptToken, Status: watcher.TurnAccepted,
			AcceptedAt: current.AdmittedAt, LeaseDeadline: attemptState.Attempt.LeaseDeadline,
			UpdatedAt: attemptState.UpdatedAt,
		}
		if admission := attemptState.AdmissionByToken(attemptState.Attempt.TurnToken); admission != nil &&
			admission.ResultTurnToken == attemptState.Attempt.TurnToken {
			snapshot.AcceptedAt = admission.AttemptedAt
			snapshot.ActivityID = admission.ActivityID
			snapshot.QueuedBehindActivityID = admission.BaselineActivityID
			snapshot.Admission = watcher.TurnAdmission{
				Stream: admission.AdmissionStream, ID: admission.AdmissionID, Cursor: admission.AdmissionCursor,
				SHA256: admission.PayloadSHA256, At: admission.AdmissionAt,
			}
			snapshot.HasAdmission = !snapshot.Admission.Empty()
			snapshot.PaneGeneration = admission.PaneGeneration
			snapshot.ProcessIdentity = admission.ProcessIdentity
			snapshot.TranscriptBinding = watcher.TranscriptBinding{
				Provider: admission.TranscriptProvider, PiFlag: admission.TranscriptFlag, PiPath: admission.TranscriptPath,
			}
			snapshot.SignalProtocol = admission.SignalProtocol
			snapshot.PayloadSHA256 = admission.PayloadSHA256
		}
		return snapshot, true, nil
	}
	turn, found := turns.current[sessionID]
	if !found && s.presentation.resting != nil {
		if mark, rests := s.presentation.resting.current[sessionID]; rests {
			if turn, found, err = readTurn(s.db, sessionID, mark.TurnID); err != nil {
				return watcher.TurnSnapshot{}, false, err
			}
		}
	}
	if !found {
		return watcher.TurnSnapshot{}, false, nil
	}
	snapshot := turn.snapshot()
	if turn.WorkID != "" && !watcher.TurnTerminal(snapshot.Status) {
		state, stateErr := s.fsmState(turn.WorkID)
		if stateErr != nil {
			return watcher.TurnSnapshot{}, false, stateErr
		}
		if state != nil && (state.Attempt == nil || state.Attempt.SessionID != sessionID ||
			string(state.Attempt.TurnToken) != turn.TurnID) {
			// Historical provider activity may outlive a lost/released Attempt.
			// It remains audit evidence (TurnByID), never authority to steer a
			// nonexistent owner. Signal-protocol reuse can prepare a fresh,
			// explicitly requested admission under the engine's current fence.
			snapshot.Status = watcher.TurnUnknown
		}
	}
	return snapshot, true, nil
}

// WorkOfSession names the Work a Session last took a prompt for, whether or not
// that Work still holds the Session as its Attempt. A Worker that reported done
// and stopped no longer is any Work's Attempt, yet a background sub-agent of it
// can still ask for something; the Work its last prompt belonged to is whose
// question that is.
func (s *Store) WorkOfSession(sessionID string) (string, bool) {
	sessionID = strings.TrimSpace(sessionID)
	if s == nil || s.fsm == nil || sessionID == "" {
		return "", false
	}
	var workID string
	var latest time.Time
	s.fsm.Each(func(st *lifecycle.State) {
		for _, admission := range st.Admissions {
			if admission.SessionID == sessionID && (workID == "" || admission.AttemptedAt.After(latest)) {
				workID, latest = string(st.ID), admission.AttemptedAt
			}
		}
	})
	return workID, workID != ""
}

// ActiveWorkOfSession is WorkOfSession for a Work that is not done or cancelled.
func (s *Store) ActiveWorkOfSession(sessionID string) (string, bool) {
	workID, ok := s.WorkOfSession(sessionID)
	if !ok {
		return "", false
	}
	item, err := s.Work(workID)
	if err != nil || item.Status == WorkDone || item.Status == WorkCancelled {
		return "", false
	}
	return workID, true
}

// TurnByID reads one exact canonical provider Turn. Host handling recovery
// must never substitute whichever Turn happens to be current for the Session.
func (s *Store) TurnByID(sessionID, turnID string) (watcher.TurnSnapshot, bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	turnID = strings.TrimSpace(turnID)
	if s == nil || sessionID == "" || turnID == "" {
		return watcher.TurnSnapshot{}, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	turn, found, err := s.turnLocked(sessionID, turnID)
	if err != nil || !found {
		return watcher.TurnSnapshot{}, false, err
	}
	return turn.snapshot(), true, nil
}

func (s *Store) turnRecordsLocked() (*turnReadCache, error) {
	turns := s.presentation.BrainTurns
	if s.turnCache.valid && sameTable(s.turnCache.turns, turns) {
		return &s.turnCache, nil
	}
	next := turnReadCache{
		valid: true, turns: turns,
		current: make(map[string]TurnRecord), exact: make(map[string]*TurnRecord, len(turns)),
	}
	for index := range turns {
		turn := turns[index]
		next.exact[turnRecordKey(turn.SessionID, turn.TurnID)] = &turns[index]
		current, found := next.current[turn.SessionID]
		if !found || turn.AcceptedAt.After(current.AcceptedAt) ||
			(turn.AcceptedAt.Equal(current.AcceptedAt) && turn.TurnID > current.TurnID) {
			next.current[turn.SessionID] = turn
		}
	}
	s.turnCache = next
	return &s.turnCache, nil
}

// TurnWorkID names the Work that owns one exact Turn of a Session.
func (s *Store) TurnWorkID(sessionID, turnID string) (string, bool) {
	if s == nil {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	turn, found, err := s.turnLocked(strings.TrimSpace(sessionID), strings.TrimSpace(turnID))
	if err != nil || !found || strings.TrimSpace(turn.WorkID) == "" {
		return "", false
	}
	return turn.WorkID, true
}

func turnRecordKey(sessionID, turnID string) string {
	return sessionID + "\x00" + turnID
}

// currentTurnsOf is each Session's current Turn, as currentTurnForSession
// picks it.
func currentTurnsOf(turns []TurnRecord) map[string]TurnRecord {
	current := make(map[string]TurnRecord)
	for _, turn := range turns {
		best, found := current[turn.SessionID]
		if !found || turn.AcceptedAt.After(best.AcceptedAt) ||
			(turn.AcceptedAt.Equal(best.AcceptedAt) && turn.TurnID > best.TurnID) {
			current[turn.SessionID] = turn
		}
	}
	return current
}

func currentTurnForSession(database presentationDatabase, sessionID string) (TurnRecord, bool) {
	if database.currentTurns != nil {
		turn, ok := database.currentTurns[sessionID]
		return turn, ok
	}
	best := TurnRecord{}
	bestSet := false
	for _, turn := range database.BrainTurns {
		if turn.SessionID != sessionID {
			continue
		}
		if !bestSet || turn.AcceptedAt.After(best.AcceptedAt) ||
			(turn.AcceptedAt.Equal(best.AcceptedAt) && turn.TurnID > best.TurnID) {
			best = turn
			bestSet = true
		}
	}
	return best, bestSet
}

// turnMutation is the pure decision of the single reducer for one fact.
type turnMutation struct {
	status          watcher.TurnStatus
	attention       string
	controlState    watcher.TurnControlState
	settledAt       *time.Time
	summary         string
	leaseDeadline   time.Time
	recordAdmission bool
	admission       watcher.TurnAdmission
	activityID      string
	eventKind       string
	eventActionable bool
	eventSummary    string
	hint            *watcher.TurnHint
	dropHintKind    string
	workUpdate      WorkUpdate
	recordFact      bool
	changed         bool
}

// declareCheckIn keeps what a Worker's own report says of its next check-in,
// as classifier.ApplyProgress keeps it on the Session: a lease is the latest
// word; a running report without one, in the same phase, only checks in and
// leaves a running lease standing; any other report declares none.
func declareCheckIn(turn *TurnRecord, fact watcher.TurnFact) {
	if fact.Class != watcher.EvidenceControl || fact.Kind != "running" && fact.Kind != "attention" {
		return
	}
	switch {
	case fact.Kind == "running" && fact.LeaseSeconds > 0:
		turn.DeclaredUntil = fact.At.UTC().Add(time.Duration(fact.LeaseSeconds) * time.Second)
	case fact.Kind == "running" && turn.Status != watcher.TurnBlocked &&
		turn.DeclaredPhase == fact.Phase && turn.DeclaredUntil.After(fact.At):
		return
	default:
		turn.DeclaredUntil = time.Time{}
	}
	turn.DeclaredPhase = fact.Phase
}

// reduceTurnFact is the canonical transition table (worklog C.2.3). It never
// mutates the input turn; the store applies the mutation atomically.
func reduceTurnFact(turn *TurnRecord, fact watcher.TurnFact, now time.Time) (turnMutation, error) {
	var mutation turnMutation
	if turn == nil || strings.TrimSpace(fact.TurnID) == "" {
		return mutation, nil
	}
	if strings.TrimSpace(fact.SourceID) == "" {
		return mutation, fmt.Errorf("fact source identity is required for deterministic FactID")
	}
	if !validEvidenceClass(fact.Class) {
		return mutation, fmt.Errorf("invalid fact evidence class %q", fact.Class)
	}
	controlOwnershipLoss := fact.Class == watcher.EvidenceLiveness && fact.Kind == "ownership_lost"
	if fact.Class == watcher.EvidenceLiveness && fact.Kind == watcher.TurnFactOwnershipReproved {
		// The watcher proved the gated Turn's own process is still the one in
		// the Session: the loss was a misreading, so the control gate lifts.
		// Status, settlement and Work are untouched; the fact stays as audit.
		if turn.ControlState != watcher.TurnControlOwnershipLost {
			return mutation, nil
		}
		mutation.status = turn.Status
		mutation.attention = turn.Attention
		mutation.controlState = watcher.TurnControlOwned
		mutation.settledAt = turn.SettledAt
		mutation.summary = turn.Summary
		if turn.Status == watcher.TurnUnknown {
			mutation.summary = "Delegated Session control was proven again; this turn's outcome is unknown"
		}
		mutation.changed = true
		return mutation, nil
	}
	switch turn.Status {
	case watcher.TurnDone, watcher.TurnFailed:
		// Provider outcome is globally final. A later ownership-loss observation
		// is retained only as audit evidence: the completed capability no longer
		// controls admission for the next turn.
		if !controlOwnershipLoss {
			return mutation, nil
		}
	case watcher.TurnUnknown:
		if controlOwnershipLoss {
			break
		}
		// Unknown is provisional, never permission to replay input. Only an
		// exact signal-contract terminal or a bound provider terminal upgrades
		// it. Store admission and lifecycle fences still reject superseded turns.
		exactControl := fact.Class == watcher.EvidenceControl && turn.SignalProtocol
		boundProvider := fact.Class == watcher.EvidenceProvider && providerFactBinds(turn, fact)
		if (fact.Kind != "done" && fact.Kind != "failed") || (!exactControl && !boundProvider) {
			return mutation, nil
		}
	}

	status := turn.Status
	attention := turn.Attention
	controlState := turn.ControlState
	settledAt := turn.SettledAt
	summary := turn.Summary
	admission := turn.Admission
	activityID := turn.ActivityID

	// Bound provider facts carry the turn's admission tuple (monotone cursor)
	// or prove the turn's own activity identity; an Admitted/Accepted turn with
	// no recorded tuple adopts the provider's newest observation that started
	// inside its admission window (C.6 poll-time adoption).
	binding := providerFactBinds(turn, fact)
	adopts := !binding && providerFactAdopts(turn, fact)

	applyEvent := func(kind string, actionable bool, eventSummary string) {
		mutation.eventKind = kind
		mutation.eventActionable = actionable
		mutation.eventSummary = eventSummary
	}
	hintOnly := func(kind, eventSummary string) {
		mutation.hint = &watcher.TurnHint{
			Kind:    kind,
			Class:   fact.Class,
			At:      fact.At,
			Summary: eventSummary,
		}
		applyEvent(kind, false, eventSummary)
	}

	switch fact.Class {
	case watcher.EvidenceProvider:
		switch fact.Kind {
		case "uncertain":
			// Bounded provider-evidence loss (transcript unlocatable or
			// unreadable for the current turn): end-of-evidence resolves
			// Unknown + one actionable session.uncertain — never silent
			// Admitted and never fabricated done/failed. A later readable
			// bound Provider terminal upgrades canonical status and derived
			// Work (C.2.4). Current-turn identity is enforced by
			// ApplyTurnFact before the reducer runs.
			if status != watcher.TurnUnknown {
				status = watcher.TurnUnknown
				attention = ""
				summary = "Delegated Session provider evidence is unavailable; outcome is unknown"
			}
			if fact.SettledAt.IsZero() {
				settledAt = &now
			} else {
				settled := fact.SettledAt.UTC()
				settledAt = &settled
			}
			mutation.changed = true
			applyEvent("session.uncertain", true, summary)
		case "admission":
			// The admission tuple must prove this input began inside the
			// turn's admission window; stale pre-window admissions never
			// promote a newer turn.
			if status != watcher.TurnAdmitted || fact.Admission.Empty() ||
				(!fact.Admission.At.IsZero() && fact.Admission.At.Before(turn.AcceptedAt)) {
				return mutation, nil
			}
			status = watcher.TurnAccepted
			admission = fact.Admission
			activityID = firstNonEmpty(activityID, fact.ActivityID)
			summary = firstNonEmpty(fact.Summary, "Delegated turn accepted")
			mutation.recordAdmission = true
			mutation.changed = true
		case "running":
			inWindow := fact.StartedAt.IsZero() || !fact.StartedAt.Before(turn.AcceptedAt)
			if !binding && !adopts {
				// An unbound running fact is diagnostic evidence only — except
				// that provider running inside the admission window
				// contradicts any provisional same-kind hint (history showing
				// the turn still running drops the false done hint).
				if inWindow {
					mutation.dropHintKind = "session.done"
					mutation.changed = true
				}
				return mutation, nil
			}
			if adopts {
				admission = fact.Admission
			}
			activityID = firstNonEmpty(activityID, fact.ActivityID)
			switch status {
			case watcher.TurnAdmitted:
				// Only an accepted Receipt or a turn-bound Provider admission
				// proves the input began; adoption is that proof.
				status = watcher.TurnAccepted
				mutation.recordAdmission = true
				fallthrough
			case watcher.TurnAccepted, watcher.TurnBlocked:
				status = watcher.TurnRunning
				attention = ""
				summary = firstNonEmpty(fact.Summary, "Delegated turn running")
				mutation.changed = true
			case watcher.TurnRunning:
				if fact.Summary != "" && fact.Summary != summary {
					summary = fact.Summary
					mutation.changed = true
				}
			}
			applyEvent("session.running", false, summary)
			if turn.Admission.Empty() && !admission.Empty() {
				mutation.recordAdmission = true
			}
			if strings.TrimSpace(turn.ActivityID) == "" && activityID != "" {
				mutation.activityID = activityID
			}
			mutation.dropHintKind = firstNonEmpty(mutation.dropHintKind, "session.done")
		case "attention":
			if !binding && !adopts {
				return mutation, nil
			}
			if status != watcher.TurnBlocked {
				status = watcher.TurnBlocked
				attention = "user_input"
				summary = firstNonEmpty(fact.Summary, "Delegated Session needs input")
				mutation.changed = true
			}
			applyEvent("session.needs_input", true, summary)
		case "done", "failed":
			kind := "session.done"
			if fact.Kind == "failed" {
				kind = "session.failed"
			}
			if !binding && !adopts {
				// Unbound provider terminal: provisional hint only. Canonical
				// status is unchanged; the non-actionable row is flipped in
				// place if a bound terminal of that kind arrives later.
				hintOnly(kind, "Delegated provider reported "+fact.Kind+" without turn binding")
				mutation.changed = true
				return mutation, nil
			}
			if turn.SignalProtocol && liveTurnStatus(status) {
				// A signal Turn is settled only by the Worker's own progress
				// report: a provider Activity ends whenever the model stops
				// answering, and a background wake or a retry resumes it. The
				// bound terminal is evidence; the stall supervisor tells Brain
				// when the Worker really stopped.
				if adopts {
					admission = fact.Admission
					mutation.recordAdmission = true
				}
				if activityID == "" && fact.ActivityID != "" {
					mutation.activityID = fact.ActivityID
				}
				hintOnly(kind, "Delegated provider reported "+fact.Kind+"; awaiting the Worker's progress report")
				// The Session no longer reads as running: its turn ended and
				// no report came. A late report still settles the turn.
				if summary != turnEndedWithoutReport {
					summary = turnEndedWithoutReport
				}
				mutation.changed = true
				break
			}
			if adopts {
				admission = fact.Admission
				mutation.recordAdmission = true
			}
			if status == watcher.TurnUnknown {
				// C.2.4: a later bound Provider terminal upgrades canonical
				// status and derived Work; the uncertain row stays as audit.
			}
			if activityID == "" && fact.ActivityID != "" {
				mutation.activityID = fact.ActivityID
			}
			status = watcher.TurnDone
			attention = ""
			if fact.Kind == "failed" {
				status = watcher.TurnFailed
			}
			if fact.SettledAt.IsZero() {
				settledAt = &now
			} else {
				settled := fact.SettledAt.UTC()
				settledAt = &settled
			}
			summary = firstNonEmpty(fact.Summary, kind)
			mutation.changed = true
			applyEvent(kind, true, summary)
			mutation.dropHintKind = firstNonEmpty(mutation.dropHintKind, kind)
		}
	case watcher.EvidenceControl:
		switch fact.Kind {
		case "running":
			// Attention cleared / lease renewal: refreshes Accepted, Running,
			// and Blocked. Control never promotes Admitted (only an accepted
			// Receipt or a bound Provider admission/activity proves the input
			// began) and never terminalizes. Every heartbeat is a distinct
			// durable fact (its progress_event_id is part of the FactID), so
			// later identical heartbeats still renew the lease record. The
			// caller-declared lease sets the turn's own per-turn deadline:
			// the latest report's lease applies, shorter or longer, mirroring
			// ApplyProgress.
			if fact.LeaseSeconds > 0 {
				mutation.leaseDeadline = fact.At.Add(time.Duration(fact.LeaseSeconds) * time.Second)
			}
			switch status {
			case watcher.TurnAccepted:
				status = watcher.TurnRunning
				if fact.Summary != "" {
					summary = fact.Summary
				} else {
					summary = firstNonEmpty(summary, "Delegated turn running")
				}
				attention = ""
				mutation.recordFact = true
			case watcher.TurnRunning:
				if fact.Summary != "" && fact.Summary != summary {
					summary = fact.Summary
				}
				attention = ""
				mutation.recordFact = true
			case watcher.TurnBlocked:
				status = watcher.TurnRunning
				attention = ""
				if fact.Summary != "" {
					summary = fact.Summary
				} else {
					summary = firstNonEmpty(summary, "Delegated turn running")
				}
				mutation.recordFact = true
			}
		case "attention":
			if fact.LeaseSeconds > 0 {
				mutation.leaseDeadline = fact.At.Add(time.Duration(fact.LeaseSeconds) * time.Second)
			}
			if status != watcher.TurnBlocked {
				status = watcher.TurnBlocked
				attention = "user_input"
				summary = firstNonEmpty(fact.Summary, "Delegated Session needs input")
				mutation.changed = true
			} else if asked := strings.TrimSpace(fact.Summary); asked != "" && asked != strings.TrimSpace(summary) {
				// Still blocked, on a new question: the turn says what it
				// asks now, so a repeat of it is told apart from news
				// (blockedRequestRepeats).
				summary = asked
				mutation.changed = true
			}
			applyEvent("session.needs_input", true, summary)
		case "done", "failed":
			kind := "session.done"
			if fact.Kind == "failed" {
				kind = "session.failed"
			}
			// A Turn whose random identity was carried in the delegated prompt
			// has already passed exact identity admission before reaching this
			// reducer. Its terminal Control fact is canonical without provider
			// confirmation. Pre-upgrade/provider-native Turns retain their
			// historical hint behavior because they never received that contract.
			if status == watcher.TurnAdmitted || fact.At.Before(turn.AcceptedAt) {
				return mutation, nil
			}
			if !turn.SignalProtocol {
				hintOnly(kind, "Delegated Session reported "+fact.Kind+"; awaiting provider confirmation")
				mutation.changed = true
				return mutation, nil
			}
			status = watcher.TurnDone
			attention = ""
			if fact.Kind == "failed" {
				status = watcher.TurnFailed
			}
			settled := now
			if !fact.SettledAt.IsZero() {
				settled = fact.SettledAt.UTC()
			}
			settledAt = &settled
			summary = firstNonEmpty(fact.Summary, kind)
			mutation.changed = true
			applyEvent(kind, true, summary)
			mutation.dropHintKind = firstNonEmpty(mutation.dropHintKind, kind)
		case "stale":
			// Check-in staleness is audit evidence. The lifecycle supervisor
			// alone decides when missing progress becomes loss of ownership.
			if now.Before(turn.LeaseDeadline) {
				return mutation, nil
			}
			applyEvent("session.stale", false, "Delegated Session check-in expired; supervision continues")
			mutation.changed = true
		}
	case watcher.EvidenceReceipt:
		if fact.Kind == "admission" && status == watcher.TurnAdmitted &&
			!fact.Admission.Empty() &&
			(fact.Admission.At.IsZero() || !fact.Admission.At.Before(turn.AcceptedAt)) {
			status = watcher.TurnAccepted
			admission = fact.Admission
			activityID = firstNonEmpty(activityID, fact.ActivityID)
			summary = firstNonEmpty(fact.Summary, "Delegated input accepted")
			mutation.recordAdmission = true
			mutation.changed = true
		}
	case watcher.EvidenceLiveness:
		switch fact.Kind {
		case "ownership_lost":
			if watcher.TurnImmutable(status) {
				// The provider outcome already ended this turn. Persist the exact
				// liveness fact for audit, but do not create a control gate, mutate
				// Work, or wake Brain. A fresh turn owns its own generation and
				// admission transaction.
				mutation.changed = true
				break
			}
			// Ownership loss is a control capability state only: it never
			// fabricates a terminal outcome. The canonical status becomes
			// Unknown (terminal for scheduling) and the review fact is
			// session.uncertain; only exact Control done/failed (signal
			// turns) or a bound Provider terminal (pre-contract turns) may
			// resolve it later.
			controlState = watcher.TurnControlOwnershipLost
			if !watcher.TurnImmutable(status) {
				status = watcher.TurnUnknown
				attention = ""
				summary = "Delegated Session control ownership was lost; outcome is unknown"
				if reason := strings.TrimSpace(fact.Summary); reason != "" && reason != watcher.OwnershipLostSummary {
					summary = reason + "; outcome is unknown"
				}
				settledAt = &now
			}
			mutation.changed = true
			applyEvent("session.uncertain", true, summary)
			needsInput := WorkNeedsInput
			next := "Recover or replace the delegated Session ownership before sending more control input."
			sessionWait := "Session " + turn.SessionID
			var noWake *WorkWake
			mutation.workUpdate = WorkUpdate{
				Status: &needsInput, NextAction: &next,
				WaitFor: &sessionWait, Wake: &noWake,
			}
		case "failed":
			// Liveness-derived Failed is removed entirely (Round 4): no
			// production primitive can prove a dead pane's exit status
			// belongs to the exact recorded process lifetime (wrapper panes
			// propagate replaced children, snapshots may be unreadable,
			// dead-pane identity reads fail closed). Such facts are ignored;
			// only a bound Provider terminal may decide Failed.
			return mutation, nil
		case "uncertain":
			// ProcessDead without a readable bound terminal, or SessionReplaced
			// with a different live identity: end-of-identity → Unknown, never
			// Failed. The uncertain event is actionable so Brain reconciles.
			// A transient/unreadable observation (for example PaneAbsent, or a
			// probe gap with no positive disappearance) is audit only and must
			// never end a known live Worker's Turn.
			if !fact.ProcessDead && !fact.SessionReplaced {
				return mutation, nil
			}
			if status != watcher.TurnUnknown {
				status = watcher.TurnUnknown
				attention = ""
				summary = firstNonEmpty(strings.TrimSpace(fact.Ended), "Delegated Session ended; outcome is unknown")
			}
			if fact.SettledAt.IsZero() {
				settledAt = &now
			} else {
				settled := fact.SettledAt.UTC()
				settledAt = &settled
			}
			mutation.changed = true
			applyEvent("session.uncertain", true, summary)
		}
	case watcher.EvidencePane, watcher.EvidenceAbsent:
		// Pane evidence refreshes only and can never promote Admitted, set
		// attention, or terminalize; PaneAbsent is not death. Absent never
		// acts. No durable mutation.
		return mutation, nil
	}

	// Canonical row mutation: status/attention/settlement/admission/activity
	// move only when the transition changed them. Hint-only facts never move
	// canonical values and never change Work status. A declared lease sets
	// the per-turn deadline (shorter or longer), so a renewal that moves it
	// counts as a row change.
	rowChanged := status != turn.Status ||
		attention != turn.Attention ||
		controlState != turn.ControlState ||
		!sameTime(settledAt, turn.SettledAt) ||
		summary != turn.Summary ||
		(!admission.Empty() && (turn.Admission.Empty() ||
			admission.Cursor != turn.Admission.Cursor ||
			admission.ID != turn.Admission.ID)) ||
		(activityID != "" && activityID != turn.ActivityID) ||
		(!mutation.leaseDeadline.IsZero() && !mutation.leaseDeadline.Equal(turn.LeaseDeadline))
	if rowChanged {
		mutation.status = status
		mutation.attention = attention
		mutation.controlState = controlState
		mutation.settledAt = settledAt
		mutation.summary = summary
		if mutation.recordAdmission && !admission.Empty() {
			mutation.admission = admission
		}
		if activityID != "" && activityID != turn.ActivityID {
			mutation.activityID = activityID
		}
		if mutation.status != "" && mutation.workUpdate.Status == nil {
			mutation.workUpdate = derivedWorkUpdate(status, turn.SessionID, mutation.eventKind)
		}
	} else if mutation.eventKind == "session.stale" {
		mutation.workUpdate = derivedWorkUpdate(status, turn.SessionID, mutation.eventKind)
	}
	if rowChanged || mutation.eventKind != "" || mutation.hint != nil || mutation.recordFact {
		mutation.changed = true
	}
	return mutation, nil
}

func sameTime(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.Equal(*right)
}

// providerFactBinds implements the frozen binding gate (C.1.2): a provider
// fact is turn-bound when it carries the recorded admission tuple with a
// monotone cursor and matching payload digest, or proves the turn's own
// recorded activity identity.
func providerFactBinds(turn *TurnRecord, fact watcher.TurnFact) bool {
	if fact.Class != watcher.EvidenceProvider {
		return false
	}
	if !turn.Admission.Empty() {
		if fact.Admission.Stream == turn.Admission.Stream &&
			strings.TrimSpace(fact.Admission.ID) != "" &&
			fact.Admission.Cursor >= turn.Admission.Cursor &&
			(strings.TrimSpace(turn.Admission.SHA256) == "" ||
				strings.TrimSpace(fact.Admission.SHA256) == turn.Admission.SHA256) {
			return true
		}
	}
	if strings.TrimSpace(turn.ActivityID) != "" &&
		strings.TrimSpace(fact.ActivityID) == turn.ActivityID {
		return true
	}
	return false
}

// liveTurnStatus reports a turn that has not settled and can still be bound to
// the provider Activity that carried its input.
func liveTurnStatus(status watcher.TurnStatus) bool {
	switch status {
	case watcher.TurnAdmitted, watcher.TurnAccepted, watcher.TurnRunning, watcher.TurnBlocked:
		return true
	}
	return false
}

// providerFactAdopts implements admission uncertainty reconciliation (C.6): an
// Admitted/Accepted turn with no recorded provider identity adopts the
// provider's newest observation that started inside its admission window.
// Blind replay is impossible: adoption only upgrades the turn from provider
// evidence, and stale (pre-admission-window) observations never bind.
func providerFactAdopts(turn *TurnRecord, fact watcher.TurnFact) bool {
	if fact.Class != watcher.EvidenceProvider {
		return false
	}
	if !liveTurnStatus(turn.Status) || turn.Status == watcher.TurnBlocked {
		return false
	}
	if !turn.Admission.Empty() {
		return false
	}
	if fact.StartedAt.IsZero() || fact.StartedAt.Before(turn.AcceptedAt) {
		return false
	}
	if turn.Status == watcher.TurnRunning {
		// The Worker's own check-in can outrun the first provider read, so a
		// running turn may still lack its provider identity. Only the Activity
		// that carried this turn's exact input adopts it.
		if strings.TrimSpace(turn.PayloadSHA256) == "" ||
			strings.TrimSpace(fact.Admission.SHA256) != strings.TrimSpace(turn.PayloadSHA256) {
			return false
		}
	}
	return !fact.Admission.Empty() || strings.TrimSpace(fact.ActivityID) != ""
}

func derivedWorkUpdate(status watcher.TurnStatus, sessionID, eventKind string) WorkUpdate {
	running := WorkRunning
	needsInput := WorkNeedsInput
	waiting := WorkWaiting
	sessionWait := "Session " + sessionID
	var noWake *WorkWake
	switch status {
	case watcher.TurnAccepted, watcher.TurnRunning:
		next := "Wait for the delegated Session."
		return WorkUpdate{Status: &running, NextAction: &next, WaitFor: &sessionWait, Wake: &noWake}
	case watcher.TurnBlocked:
		next := "Resolve the delegated Session request."
		return WorkUpdate{Status: &needsInput, NextAction: &next, WaitFor: &sessionWait, Wake: &noWake}
	case watcher.TurnDone:
		return terminalSessionWorkUpdate("session.done")
	case watcher.TurnFailed:
		return terminalSessionWorkUpdate("session.failed")
	case watcher.TurnUnknown:
		next := "Confirm whether the delegated Session received the prompt; delivery will not be replayed."
		return WorkUpdate{Status: &needsInput, NextAction: &next, WaitFor: &sessionWait, Wake: &noWake}
	}
	return WorkUpdate{Status: &waiting}
}

// ReassertLiveTurnOwnership renews only the exact current nonterminal Turn
// from bound provider-running evidence. Lifecycle coalesces the renewal, so
// repeated observations that cannot materially extend the deadline perform no
// durable projection write and do not advance the Work revision. Attention
// rows remain untouched and orthogonal.
func (s *Store) ReassertLiveTurnOwnership(workID, sessionID, turnID string) (Work, bool, error) {
	return s.reassertTurnOwnership(workID, sessionID, turnID, "provider activity remains running")
}

// reassertTurnOwnership is ReassertLiveTurnOwnership with the evidence note the
// renewal records: a running provider Activity, or a Worker waiting on its own
// background work.
func (s *Store) reassertTurnOwnership(workID, sessionID, turnID, note string) (Work, bool, error) {
	workID = strings.TrimSpace(workID)
	sessionID = strings.TrimSpace(sessionID)
	turnID = strings.TrimSpace(turnID)
	if workID == "" || sessionID == "" || turnID == "" {
		return Work{}, false, fmt.Errorf("Work, Session, and Turn identities are required")
	}
	state, err := s.fsmState(workID)
	if err != nil {
		return Work{}, false, err
	}
	if state.Attempt == nil || state.Attempt.SessionID != sessionID || string(state.Attempt.TurnToken) != turnID {
		item, readErr := s.Work(workID)
		return item, false, readErr
	}
	beforeRevision := state.Revision
	identity := lifecycle.AttemptIdentity{SessionID: sessionID, TurnToken: state.Attempt.TurnToken, Fence: state.Attempt.Generation}
	next, err := s.fsm.Progress(state.ID, identity, note)
	if err != nil {
		return Work{}, false, fsmObservationResult(err)
	}
	if next.Revision == beforeRevision {
		item, readErr := s.Work(workID)
		return item, false, readErr
	}
	if err := s.SyncWorkProjection(workID); err != nil {
		return Work{}, false, err
	}
	item, err := s.Work(workID)
	if err == nil {
		s.broadcastWorkChange(workID)
	}
	return item, err == nil, err
}

// prepareDelegatedSignalTurnLocked validates the one prompt-carried identity
// against authoritative lifecycle state. If it names the current pending
// delegated submission, this promotes that exact candidate to Accepted and
// resolves the submission in memory. Exact terminal evidence after loss uses
// the same canonical result path; it must still name the latest Session Turn.
func (s *Store) prepareDelegatedSignalTurnLocked(database *presentationDatabase, fact *watcher.TurnFact, now time.Time) (delegatedPrepOutcome, error) {
	var outcome delegatedPrepOutcome
	if database == nil {
		return outcome, errNoDelegatedSignalContract
	}
	original := fact.TurnID
	err := s.prepareDelegatedSignalTurnOnce(database, fact, now, &outcome)
	var rejection *delegatedTurnRejection
	if errors.As(err, &rejection) && rejection.redirect && rejection.currentTurn != "" && fact.Kind == "attention" {
		// An older turn of the same Session asked for attention while a newer
		// turn owns the Work. The Worker is alive and the ask is real: record
		// it on the turn that owns execution and tell the Worker which turn ID
		// to use from now on, rather than dropping an ask on a stale ID. Only
		// asks are redirected -- they add a request and cannot clear one. A
		// stale heartbeat would clear the newer turn's blocked state and a
		// stale terminal would settle it, so those are refused (loudly).
		fact.TurnID = rejection.currentTurn
		if err = s.prepareDelegatedSignalTurnOnce(database, fact, now, &outcome); err != nil {
			fact.TurnID = original
			return outcome, err
		}
		outcome.notice = fmt.Sprintf("Turn %s was superseded by turn %s; this report was recorded on %s. Use --turn-id %s from now on.",
			original, rejection.currentTurn, rejection.currentTurn, rejection.currentTurn)
	}
	return outcome, err
}

// delegatedPrepOutcome carries what the Worker must be told about an accepted
// report beyond the turn it landed on.
type delegatedPrepOutcome struct {
	notice  string
	revived bool
}

// delegatedTurnRejection is a refused delegated progress report. It says why
// and which turn ID the Worker should report on instead, so a rejection is
// never a bare "does not match".
type delegatedTurnRejection struct {
	message     string
	currentTurn string
	// redirect marks currentTurn as the active Attempt of this Session on the
	// same Work: a non-terminal report may be recorded there.
	redirect bool
}

func (r *delegatedTurnRejection) Error() string        { return r.message }
func (r *delegatedTurnRejection) Is(target error) bool { return target == errDelegatedTurnMismatch }

func (s *Store) rejectDelegatedTurn(fact *watcher.TurnFact, currentTurn string, redirect bool, why string) error {
	message := fmt.Sprintf("progress report refused: turn %s %s.", fact.TurnID, why)
	if fact.TurnID == "" {
		message = "progress report refused: no --turn-id was given for a Session that runs delegated prompts."
	}
	if currentTurn != "" {
		message += fmt.Sprintf(" The Session's current delegated turn is %s: report with --turn-id %s.", currentTurn, currentTurn)
	} else {
		message += " Brain has no active delegated turn on this Session, so nothing was recorded; state the ask in your final reply and wait for Brain's next prompt."
	}
	return &delegatedTurnRejection{message: message, currentTurn: currentTurn, redirect: redirect}
}

// latestSignalTurn names the newest delegated signal prompt sent to a Session.
func (s *Store) latestSignalTurn(sessionID string) string {
	var latest string
	var latestSeq uint64
	for _, candidate := range s.fsm.ListViews() {
		for _, a := range candidate.Admissions {
			if a != nil && a.SessionID == sessionID && a.SignalProtocol && a.ClaimToken == "" &&
				a.Status != lifecycle.AdmissionAborted && a.Status != lifecycle.AdmissionRetired &&
				(latest == "" || a.PreparedSeq > latestSeq) {
				latest, latestSeq = string(a.TurnToken), a.PreparedSeq
			}
		}
	}
	return latest
}

func (s *Store) prepareDelegatedSignalTurnOnce(database *presentationDatabase, fact *watcher.TurnFact, now time.Time, outcome *delegatedPrepOutcome) error {
	var state *lifecycle.State
	var admission *lifecycle.AdmissionState
	if candidate, found := s.fsm.Find(func(candidate *lifecycle.State) bool {
		exact := candidate.AdmissionByToken(lifecycle.TurnToken(fact.TurnID))
		return exact != nil && exact.SessionID == fact.SessionID && exact.SignalProtocol && exact.ClaimToken == ""
	}); found {
		state, admission = candidate, candidate.AdmissionByToken(lifecycle.TurnToken(fact.TurnID))
	}
	if state == nil || admission == nil {
		if latest := s.latestSignalTurn(fact.SessionID); latest != "" {
			return s.rejectDelegatedTurn(fact, latest, false, "is not a delegated prompt sent to this Session")
		}
		return errNoDelegatedSignalContract
	}
	if err := database.whole(string(state.ID)); err != nil {
		return err
	}
	token := lifecycle.TurnToken(fact.TurnID)
	if fact.At.Before(admission.AttemptedAt) {
		return s.rejectDelegatedTurn(fact, s.latestSignalTurn(fact.SessionID), false, "was reported before its prompt was sent")
	}
	if admission.Status == lifecycle.AdmissionPrepared || admission.Status == lifecycle.AdmissionAmbiguous {
		if err := s.claimSessionForTurnLocked(state, fact); err != nil {
			return err
		}
		next, err := s.fsm.AcceptAdmissionBySignal(state.ID, admission.TurnToken, admission.SessionID)
		var moved *lifecycle.SteerTargetMovedError
		switch {
		case errors.As(err, &moved):
			// A report the Worker made on its exact prompt is never refused
			// with a bare "stale fence": name the turn that runs instead.
			return s.rejectDelegatedTurn(fact, string(moved.Active), false,
				fmt.Sprintf("was steered into turn %s, but turn %s took over this Session first", moved.Steered, moved.Active))
		case errors.Is(err, lifecycle.ErrStaleInput):
			return s.rejectDelegatedTurn(fact, "", false, "could not be admitted: "+err.Error())
		case err != nil:
			return err
		}
		state, admission = next, next.AdmissionByToken(admission.TurnToken)
	}
	if admission.ResultTurnToken != token {
		return s.rejectDelegatedTurn(fact, s.latestSignalTurn(fact.SessionID), false, "was never accepted by the provider")
	}
	activeAttempt := state.Attempt != nil && state.Attempt.SessionID == fact.SessionID &&
		state.Attempt.TurnToken == token
	lateTerminal := state.Attempt == nil && (fact.Kind == "done" || fact.Kind == "failed") &&
		s.fsm.CanRecoverTerminal(state.ID, fact.SessionID, token)
	current, currentFound := currentTurnMark(*database, fact.SessionID)
	duplicateTerminal := state.Attempt == nil && (fact.Kind == "done" || fact.Kind == "failed") &&
		currentFound && current.TurnID == fact.TurnID && current.SignalProtocol &&
		(current.Status == watcher.TurnDone || current.Status == watcher.TurnFailed)
	if !activeAttempt && !lateTerminal && !duplicateTerminal && state.Attempt == nil &&
		(fact.Kind == "running" || fact.Kind == "attention") {
		// The supervisor released this turn as lost (a stall, a lapsed lease),
		// but the Worker is reporting on it: it is alive. The Worker's own exact
		// report overrides the inference and the turn resumes.
		if err := s.claimSessionForTurnLocked(state, fact); err != nil {
			return err
		}
		revived, err := s.fsm.ReviveLostAttempt(state.ID, fact.SessionID, token)
		switch {
		case err == nil:
			state, activeAttempt, outcome.revived = revived, true, true
		case errors.Is(err, lifecycle.ErrAttemptActive):
			return s.rejectDelegatedTurn(fact, s.latestSignalTurn(fact.SessionID), false,
				"was released and Brain has since sent a newer prompt that has not started yet")
		}
	}
	if !activeAttempt && !lateTerminal && !duplicateTerminal {
		return s.explainInactiveTurn(state, fact)
	}
	if activeAttempt {
		if err := s.takeSessionLocked(database, state, fact.SessionID, now); err != nil {
			return err
		}
	}
	if lateTerminal {
		if current, found := currentTurnMark(*database, fact.SessionID); !found ||
			current.TurnID != fact.TurnID || !current.SignalProtocol {
			return s.rejectDelegatedTurn(fact, s.latestSignalTurn(fact.SessionID), false, "is no longer the Session's current turn")
		}
	}
	if err := s.fsmSyncWorkLocked(database, string(state.ID), now); err != nil {
		return err
	}
	for _, turn := range database.BrainTurns {
		if turn.SessionID == fact.SessionID && turn.TurnID == fact.TurnID {
			return nil
		}
	}
	return database.addTurn(TurnRecord{
		SessionID: admission.SessionID, TurnID: fact.TurnID, WorkID: string(state.ID),
		Status: watcher.TurnAccepted, Receipt: admission.Receipt,
		PaneGeneration: admission.PaneGeneration, ProcessIdentity: admission.ProcessIdentity,
		PayloadSHA256: admission.PayloadSHA256, AcceptedAt: admission.AttemptedAt,
		Summary: "Delegated input admitted by matching control signal", Facts: []TurnFactRecord{},
		TranscriptBinding: watcher.TranscriptBinding{Provider: admission.TranscriptProvider,
			PiFlag: admission.TranscriptFlag, PiPath: admission.TranscriptPath},
		SignalProtocol: true, LeaseDeadline: now.Add(turnLeaseGrace).UTC(), UpdatedAt: now,
	})
}

// claimSessionForTurnLocked applies SESS-OWNER before a report admits or
// revives its turn: the newest prompt Brain sent a Session owns it, whichever
// Work it is for ("a reused Session that has since taken another Work's turn
// is finished for this one"). The lifecycle engine fences prompts within one
// Work only, so a turn older than the Session's newest prompt for another
// Work is refused here, naming that prompt, and admits or revives nothing.
// takeSessionLocked finishes the rule once the turn holds its Attempt.
func (s *Store) claimSessionForTurnLocked(state *lifecycle.State, fact *watcher.TurnFact) error {
	latest := s.latestSignalTurn(fact.SessionID)
	if latest == "" || latest == fact.TurnID {
		return nil
	}
	if newer, found := s.fsm.Find(func(candidate *lifecycle.State) bool {
		return candidate.AdmissionByToken(lifecycle.TurnToken(latest)) != nil
	}); found && newer.ID != state.ID {
		return s.rejectDelegatedTurn(fact, latest, false,
			"was superseded by a newer prompt Brain sent this Session for another Work")
	}
	return nil
}

// takeSessionLocked runs once a turn holds the active Attempt on its
// Session: another Work's Attempt still on that Session from an older prompt
// (a turn that never reported its end) is released as lost, which tells
// Brain. Only an older holder is released, so a stale report never takes the
// Session from a newer prompt.
func (s *Store) takeSessionLocked(database *presentationDatabase, state *lifecycle.State, sessionID string, now time.Time) error {
	if state.Attempt == nil || state.Attempt.SessionID != sessionID {
		return nil
	}
	own := state.AdmissionByToken(state.Attempt.TurnToken)
	if own == nil {
		return nil
	}
	var holders []*lifecycle.State
	s.fsm.Each(func(candidate *lifecycle.State) {
		if candidate.ID == state.ID || candidate.Attempt == nil || candidate.Attempt.SessionID != sessionID {
			return
		}
		if theirs := candidate.AdmissionByToken(candidate.Attempt.TurnToken); theirs != nil && theirs.PreparedSeq < own.PreparedSeq {
			holders = append(holders, candidate)
		}
	})
	for _, holder := range holders {
		identity := lifecycle.AttemptIdentity{SessionID: holder.Attempt.SessionID, TurnToken: holder.Attempt.TurnToken, Fence: holder.Attempt.Generation}
		if _, err := s.fsm.ReportTurnLost(holder.ID, identity, "session_taken_by_newer_prompt"); err != nil {
			return fmt.Errorf("release Work %s's turn %s from Session %s: %w", holder.ID, identity.TurnToken, sessionID, err)
		}
		if err := s.fsmSyncWorkLocked(database, string(holder.ID), now); err != nil {
			return err
		}
	}
	return nil
}

// explainInactiveTurn builds the rejection for a report on a turn that does
// not own execution, naming the real reason and the turn to use.
func (s *Store) explainInactiveTurn(state *lifecycle.State, fact *watcher.TurnFact) error {
	switch {
	case state.Status == lifecycle.StatusDone || state.Status == lifecycle.StatusCancelled:
		return s.rejectDelegatedTurn(fact, "", false, fmt.Sprintf("belongs to Work that is already %s", state.Status))
	case state.Attempt != nil && state.Attempt.SessionID == fact.SessionID:
		current := string(state.Attempt.TurnToken)
		return s.rejectDelegatedTurn(fact, current, true, "was superseded by a newer prompt")
	case state.Attempt != nil:
		return s.rejectDelegatedTurn(fact, "", false, "belongs to Work that another Session now owns")
	default:
		return s.rejectDelegatedTurn(fact, s.latestSignalTurn(fact.SessionID), false,
			"already ended (reported done/failed, or Brain closed it) and cannot be resumed by a "+fact.Kind+" report")
	}
}

// ApplyTurnFact is the single canonical reducer. Under one lock and one
// persist it: dedupes the deterministic FactID, validates the transition,
// mutates the turn, derives the Work update, and appends or upgrades the
// presentation event (non-actionable to actionable in-place flip for corrections).
// A replayed or reordered fact is a no-op; terminal turns are immutable.
//
// Terminal Work (done/cancelled) is a terminal scheduler decision: a later
// fact may advance the turn row and is retained as non-actionable presentation
// audit, but it never moves Work status/next_action/wait_for and never
// creates or flips an actionable wake (C.2.9).
var (
	errNoDelegatedSignalContract = errors.New("Session has no delegated signal contract")
	errDelegatedTurnMismatch     = errors.New("delegated turn identity does not match the current prompt")
)

func (s *Store) ApplyTurnFact(fact watcher.TurnFact) (watcher.TurnSnapshot, bool, error) {
	return s.applyTurnFact(s.withRemoteCommands(fact), false)
}

// ApplyDelegatedTurnProgress is the identity-gated Control entry point. It
// shares ApplyTurnFact's reducer and persistence transaction; when the first
// matching signal races provider confirmation, the pending submission is
// promoted and the fact is reduced in that same write.
func (s *Store) ApplyDelegatedTurnProgress(fact watcher.TurnFact) (watcher.TurnProgressResult, error) {
	var outcome delegatedPrepOutcome
	snapshot, changed, err := s.applyTurnFactOutcome(fact, true, &outcome)
	var rejection *delegatedTurnRejection
	switch {
	case errors.Is(err, errNoDelegatedSignalContract):
		return watcher.TurnProgressResult{}, nil
	case errors.As(err, &rejection):
		s.recordRefusedReport(fact, rejection.message)
		return watcher.TurnProgressResult{Owned: true, Rejection: rejection.message, CurrentTurnID: rejection.currentTurn}, nil
	case errors.Is(err, errDelegatedTurnMismatch):
		return watcher.TurnProgressResult{Owned: true}, nil
	case errors.Is(err, lifecycle.ErrTerminal):
		message := fmt.Sprintf("progress report refused: turn %s belongs to Work that is already closed, so nothing was recorded; state the ask in your final reply and wait for Brain's next prompt.", fact.TurnID)
		s.recordRefusedReport(fact, message)
		return watcher.TurnProgressResult{Owned: true, Rejection: message}, nil
	case err != nil:
		s.recordRefusedReport(fact, err.Error())
		return watcher.TurnProgressResult{}, err
	default:
		return watcher.TurnProgressResult{
			Turn: snapshot, Owned: true, Matched: true, Changed: changed,
			Notice: outcome.notice, CurrentTurnID: snapshot.TurnID,
		}, nil
	}
}

func (s *Store) applyTurnFact(fact watcher.TurnFact, delegatedSignal bool) (watcher.TurnSnapshot, bool, error) {
	return s.applyTurnFactOutcome(fact, delegatedSignal, nil)
}

func (s *Store) applyTurnFactOutcome(fact watcher.TurnFact, delegatedSignal bool, outcome *delegatedPrepOutcome) (watcher.TurnSnapshot, bool, error) {
	if s == nil {
		return watcher.TurnSnapshot{}, false, fmt.Errorf("brain store is not configured")
	}
	fact.SessionID = strings.TrimSpace(fact.SessionID)
	fact.TurnID = strings.TrimSpace(fact.TurnID)
	fact.Kind = strings.TrimSpace(fact.Kind)
	fact.SourceID = strings.TrimSpace(fact.SourceID)
	if fact.SessionID == "" || (!delegatedSignal && fact.TurnID == "") {
		return watcher.TurnSnapshot{}, false, fmt.Errorf("fact session_id and turn_id are required")
	}
	if fact.Kind == "" || fact.SourceID == "" {
		return watcher.TurnSnapshot{}, false, fmt.Errorf("fact kind and source identity are required")
	}
	factID := fact.TurnFactIDFor()
	now := s.nowUTC()
	if fact.At.IsZero() {
		fact.At = now
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		return watcher.TurnSnapshot{}, false, err
	}
	revived := false
	if delegatedSignal {
		if fact.Class != watcher.EvidenceControl {
			return watcher.TurnSnapshot{}, false, fmt.Errorf("delegated progress requires Control evidence")
		}
		prepared, prepareErr := s.prepareDelegatedSignalTurnLocked(&database, &fact, now)
		if prepareErr != nil {
			return watcher.TurnSnapshot{}, false, prepareErr
		}
		revived = prepared.revived
		if outcome != nil {
			*outcome = prepared
		}
	}
	if err := s.wholeForTurnLocked(&database, fact.SessionID, fact.TurnID); err != nil {
		return watcher.TurnSnapshot{}, false, err
	}
	turnIndex := -1
	for index := range database.BrainTurns {
		turn := &database.BrainTurns[index]
		if turn.SessionID == fact.SessionID && turn.TurnID == fact.TurnID {
			turnIndex = index
			break
		}
	}
	if turnIndex < 0 {
		if delegatedSignal {
			// Identity admission just ensured the row; an exact Worker report
			// is never dropped without telling the Worker.
			return watcher.TurnSnapshot{}, false, s.rejectDelegatedTurn(&fact, s.latestSignalTurn(fact.SessionID), false, "has no turn record")
		}
		// The fact targets a turn that is not the current (or any) ledger
		// record: per-turn identity means it is ignored, never applied to a
		// different turn.
		return watcher.TurnSnapshot{}, false, nil
	}
	if !isHostHandlingTurn(database.BrainTurns[turnIndex]) && (fact.Class == watcher.EvidenceControl || fact.Class == watcher.EvidenceProvider) {
		// Control and provider lifecycle facts may affect only the current
		// aggregate owner. A late previous-turn completion after Session reuse
		// is retained by its provider transcript, but cannot terminate the newer
		// canonical Turn, mutate Work, or wake Brain. Only ownerless historical
		// reconciliation consults the read model.
		attemptState, attemptSet := s.fsmWorkByAttemptSession(fact.SessionID)
		if attemptSet && attemptState.Attempt != nil && string(attemptState.Attempt.TurnToken) != fact.TurnID {
			if delegatedSignal {
				return watcher.TurnSnapshot{}, false, s.rejectDelegatedTurn(&fact, string(attemptState.Attempt.TurnToken), false, "was superseded by a newer prompt")
			}
			return watcher.TurnSnapshot{}, false, nil
		}
		if !attemptSet {
			current, currentSet := currentTurnMark(database, fact.SessionID)
			if currentSet && current.TurnID != fact.TurnID {
				if delegatedSignal {
					return watcher.TurnSnapshot{}, false, s.rejectDelegatedTurn(&fact, current.TurnID, false, "is no longer the Session's current turn")
				}
				return watcher.TurnSnapshot{}, false, nil
			}
		}
	}
	turn := database.BrainTurns[turnIndex]
	reawakened := false
	if revived && turn.Status == watcher.TurnUnknown {
		// The lifecycle released this turn as lost and the Worker's own report
		// resumed it: the provisional Unknown row follows the canonical state.
		turn.Status, turn.Attention, turn.SettledAt = watcher.TurnRunning, "", nil
		reawakened = true
	}
	for _, recorded := range turn.Facts {
		if recorded.FactID == factID {
			// Replay / reorder / restart re-read: identical deterministic
			// fact, no-op.
			return turn.snapshot(), false, nil
		}
	}
	mutation, reduceErr := reduceTurnFact(&turn, fact, now)
	if reduceErr != nil {
		return watcher.TurnSnapshot{}, false, reduceErr
	}
	if reawakened {
		mutation.changed = true
	}
	if !mutation.changed && mutation.eventKind == "" {
		return turn.snapshot(), false, nil
	}

	// Canonical lifecycle first (docs/work-lifecycle.md): translate the
	// canonical transition into engine commands. The engine is the only writer
	// of Work status, active Attempt, review, wake, and completion state; the ledger
	// row below remains evidence cache. Every command is an idempotent reject
	// against stale fences/tokens, so crash replays converge.
	if fact.Class == watcher.EvidenceProvider && turn.ActivityID == "" &&
		turn.QueuedBehindActivityID != "" && mutation.activityID != "" &&
		providerFactBinds(&turn, fact) {
		// Provider promotion is canonical admission enrichment, not merely a
		// presentation update. Persist the Activity on Lifecycle first so startup
		// projection repair cannot erase the queued Turn's exact correlation.
		if _, err := s.fsm.AcceptAdmission(lifecycle.WorkID(turn.WorkID), lifecycle.TurnToken(turn.TurnID), lifecycle.AcceptAdmissionInput{
			SessionID: fact.SessionID, Receipt: turn.Receipt, PayloadSHA256: turn.PayloadSHA256,
			ActivityID: mutation.activityID, AdmissionStream: fact.Admission.Stream,
			AdmissionID: fact.Admission.ID, AdmissionCursor: fact.Admission.Cursor,
			AdmissionSHA256: fact.Admission.SHA256, AdmissionAt: fact.Admission.At,
		}); err != nil {
			return watcher.TurnSnapshot{}, false, fmt.Errorf("persist queued provider promotion: %w", err)
		}
	}
	reproved := fact.Class == watcher.EvidenceLiveness && fact.Kind == watcher.TurnFactOwnershipReproved
	if !reproved {
		if err := s.fsmTranslateCanonicalTransition(&turn, fact, mutation.status, mutation.eventKind); err != nil {
			return watcher.TurnSnapshot{}, false, err
		}
	}

	// Apply the mutation to the ledger row.
	declareCheckIn(&turn, fact)
	if !mutation.admission.Empty() {
		turn.Admission = mutation.admission
		turn.ActivityID = firstNonEmpty(turn.ActivityID, mutation.activityID)
	}
	if mutation.activityID != "" {
		turn.ActivityID = mutation.activityID
	}
	if mutation.status != "" {
		turn.Status = mutation.status
		turn.Attention = mutation.attention
		turn.ControlState = mutation.controlState
		turn.SettledAt = mutation.settledAt
		turn.Summary = mutation.summary
		turn.BlockedBy = ""
		if mutation.status == watcher.TurnBlocked && fact.Class == watcher.EvidenceControl {
			turn.BlockedBy = strings.TrimPrefix(fact.SourceID, "control\x00")
			if fact.Kind == "attention" && strings.TrimSpace(fact.Summary) != "" && !promptReport(fact.DetailsJSON) {
				turn.Asked, turn.AskedBy, turn.AskedAt = mutation.summary, turn.BlockedBy, now
			}
		}
	}
	if !mutation.leaseDeadline.IsZero() {
		turn.LeaseDeadline = mutation.leaseDeadline.UTC()
	}
	if mutation.dropHintKind != "" || mutation.hint != nil {
		// The row's hints share their array with the committed image: a
		// later provider turn end of the same Turn replaced its hint in place.
		turn.Hints = append([]watcher.TurnHint(nil), turn.Hints...)
	}
	if mutation.dropHintKind != "" {
		kept := turn.Hints[:0]
		for _, hint := range turn.Hints {
			if hint.Kind == mutation.dropHintKind {
				continue
			}
			kept = append(kept, hint)
		}
		turn.Hints = kept
	}
	if mutation.hint != nil {
		replaced := false
		for index := range turn.Hints {
			if turn.Hints[index].Kind == mutation.hint.Kind {
				turn.Hints[index] = *mutation.hint
				replaced = true
				break
			}
		}
		if !replaced {
			turn.Hints = append(turn.Hints, *mutation.hint)
		}
	}
	turn.Facts = append(turn.Facts, TurnFactRecord{
		FactID:  factID,
		Kind:    fact.Kind,
		Class:   fact.Class,
		Bound:   fact.Bound,
		At:      fact.At,
		Summary: fact.Summary,
	})
	turn.UpdatedAt = now
	if isHostHandlingTurn(turn) {
		// Host provider Turns own only the delivery handling. Their lifecycle
		// may close/recover that exact handling, but must never be reinterpreted
		// as delegated Work progress or emit a second scheduler signal.
		database.BrainTurns[turnIndex] = turn
		if err := s.persistPresentationLocked(database); err != nil {
			return watcher.TurnSnapshot{}, false, err
		}
		return turn.snapshot(), true, nil
	}

	// Derive the Work update (status only on final-grade facts; hints only
	// adjust next-action text). WorkDone/WorkCancelled are terminal scheduler
	// decisions: no later fact may move the Work's status, next action, or
	// wait condition (C.2.9), so hints and derived updates are suppressed for
	// terminal Work while the turn row keeps the fact as audit.
	workIndex := workIndex(database.BrainWork, turn.WorkID)
	var workItem Work
	terminalWork := false
	if workIndex >= 0 {
		workItem = database.BrainWork[workIndex]
		terminalWork = workItem.Status == WorkDone || workItem.Status == WorkCancelled
	}

	// Presentation event: exactly one row per (work, dedupe key); corrections flip
	// the existing non-actionable row actionable in place. Terminal Work keeps
	// the late row as non-actionable audit only: it is never claimed and never
	// flips, so no second wake is possible (C.2.9).
	eventCreated := false
	eventID := ""
	workID := turn.WorkID
	if mutation.eventKind != "" {
		actionable := mutation.eventActionable && !terminalWork
		dedupeKey := sessionTurnEventDedupeKey(turn.SessionID, turn.TurnID, mutation.eventKind)
		eventIndex := -1
		for index := range database.BrainWorkEvents {
			event := database.BrainWorkEvents[index]
			if event.WorkID == workID && event.DedupeKey == dedupeKey {
				eventIndex = index
				break
			}
		}
		if eventIndex < 0 {
			event := WorkEvent{
				ID:          uuid.NewString(),
				WorkID:      workID,
				Kind:        mutation.eventKind,
				DedupeKey:   dedupeKey,
				PayloadRef:  "session:" + turn.SessionID,
				SourceName:  turn.SessionID,
				Summary:     mutation.eventSummary,
				Result:      factResult(fact, mutation.eventSummary),
				Phase:       fact.Phase,
				Attention:   fact.Attention,
				EventKind:   fact.EventKind,
				DetailsJSON: fact.DetailsJSON,
				Actionable:  actionable,
				CreatedAt:   now,
			}
			if workIndex >= 0 {
				event, err = appendWorkEventLocked(&database, workIndex, event, true)
				if err != nil {
					return watcher.TurnSnapshot{}, false, err
				}
			} else {
				return watcher.TurnSnapshot{}, false, ErrWorkNotFound
			}
			eventID = event.ID
			eventCreated = true
		} else if actionable &&
			!database.BrainWorkEvents[eventIndex].Actionable {
			// In-place correction flip: the same row becomes actionable; the
			// row count never changes, so no second wake or queue item is
			// possible (I7).
			database.BrainWorkEvents[eventIndex].Actionable = true
			database.BrainWorkEvents[eventIndex].Summary = mutation.eventSummary
			database.BrainWorkEvents[eventIndex].Result = factResult(fact, mutation.eventSummary)
			database.BrainWorkEvents[eventIndex].SourceName = turn.SessionID
			database.BrainWorkEvents[eventIndex].Phase = fact.Phase
			database.BrainWorkEvents[eventIndex].Attention = fact.Attention
			database.BrainWorkEvents[eventIndex].EventKind = fact.EventKind
			database.BrainWorkEvents[eventIndex].DetailsJSON = fact.DetailsJSON
			database.BrainWorkEvents[eventIndex].WorkRevision = workItem.Revision
			eventID = database.BrainWorkEvents[eventIndex].ID
			eventCreated = true
		}
	}
	// A Worker's report of something it produced is kept as its own Work
	// event, whatever the turn's lifecycle row holds: a turn keeps one row per
	// kind, so a second artifact in the same turn was lost. Not actionable,
	// not a result, and it never moves the Work's revision.
	artifactCreated := false
	if workIndex >= 0 && fact.Class == watcher.EvidenceControl && strings.TrimSpace(fact.EventKind) == "artifact" {
		if _, created, err := appendWorkerArtifactLocked(&database, workIndex, turn.SessionID, turn.TurnID, fact, now); err != nil {
			return watcher.TurnSnapshot{}, false, err
		} else if created {
			artifactCreated = true
		}
	}
	// Canonical producer terminalization and every matching cross-Work wake
	// share this one lifecycle persist. A crash cannot expose the producer
	// terminal without the consumer attention, and FactID makes replay a no-op.
	wokenWorkIDs := []string{}
	if mutation.eventKind == "session.done" ||
		mutation.eventKind == "session.failed" || mutation.eventKind == "session.uncertain" {
		// Waiting Works parked on this producer are released by the canonical
		// engine (wake.cleared), not by inline scheduler writes.
		s.fsmFanoutSessionTerminal(turn.SessionID, turn.TurnID)
	}

	database.BrainTurns[turnIndex] = turn
	if workIndex >= 0 {
		// Refresh the derived Work row from canonical engine state.
		if err := s.fsmSyncWorkLocked(&database, turn.WorkID, now); err != nil {
			return watcher.TurnSnapshot{}, false, err
		}
	}
	if err := s.persistPresentationLocked(database); err != nil {
		return watcher.TurnSnapshot{}, false, err
	}
	if eventCreated || artifactCreated {
		s.broadcastWorkChange(workID)
	}
	for _, wokenWorkID := range wokenWorkIDs {
		s.broadcastWorkChange(wokenWorkID)
	}
	if eventCreated && isProjectedWorkResultEvent(mutation.eventKind) {
		// One projected card per Work lineage, replaced in place from
		// canonical state; its identity follows the projected fact. Card
		// projection is not notification delivery and never acknowledges the Review
		// success; only confirmed Host delivery does that.
		projectedEvent := WorkEvent{
			ID:          eventID,
			WorkID:      workID,
			Kind:        mutation.eventKind,
			Summary:     mutation.eventSummary,
			Result:      factResult(fact, mutation.eventSummary),
			SourceName:  turn.SessionID,
			PayloadRef:  "session:" + turn.SessionID,
			Phase:       fact.Phase,
			Attention:   fact.Attention,
			EventKind:   fact.EventKind,
			DetailsJSON: fact.DetailsJSON,
			CreatedAt:   now,
			Actionable:  mutation.eventActionable,
		}
		if workIndex >= 0 && database.BrainWork[workIndex].Review != nil {
			projectedEvent.ID = database.BrainWork[workIndex].Review.EventID
		}
		if _, _, err := s.syncWorkCardLocked(workID, &projectedEvent); err != nil {
			return watcher.TurnSnapshot{}, false, err
		}
	}
	return turn.snapshot(), true, nil
}

// AppendDeliveryNote appends a deduped delivery diagnostic. Delivery notes are
// scheduler audit only: they never carry claim/lease state and never create a
// review obligation (the review event itself is the queue item; the lease
// quarantine is expressed in Work state). Returns the existing row on
// duplicate.
func (s *Store) AppendDeliveryNote(workID, eventID, kind, dedupeKey, summary string) (WorkEvent, bool, error) {
	if s == nil {
		return WorkEvent{}, false, fmt.Errorf("brain store is not configured")
	}
	eventID = strings.TrimSpace(eventID)
	if workID == "" || eventID == "" || kind == "" || dedupeKey == "" {
		return WorkEvent{}, false, fmt.Errorf("delivery note requires work_id, event_id, kind, and dedupe_key")
	}
	now := s.nowUTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	database, err := s.loadPresentationLocked(workID)
	if err != nil {
		return WorkEvent{}, false, err
	}
	for _, current := range database.BrainWorkEvents {
		if current.WorkID == workID && current.DedupeKey == dedupeKey {
			return current, false, nil
		}
	}
	event := WorkEvent{
		ID:         uuid.NewString(),
		WorkID:     workID,
		Kind:       kind,
		DedupeKey:  dedupeKey,
		PayloadRef: "delivery:" + eventID,
		Summary:    summary,
		Actionable: false, // a delivery note is an audit row, never a queue item
		CreatedAt:  now,
	}
	itemIndex := workIndex(database.BrainWork, workID)
	event, err = appendWorkEventLocked(&database, itemIndex, event, false)
	if err != nil {
		return WorkEvent{}, false, err
	}
	if err := s.persistPresentationLocked(database); err != nil {
		return WorkEvent{}, false, err
	}
	s.broadcastWorkChange(workID)
	return event, true, nil
}

// ResolveReviewLease is the explicit actor path (C.2.6, now Work-scoped) that
// closes a held review lease. Actor-recorded, never time-based. The fact row
// records the closure audit; the review event is the same queue item before
// and after.
//
//   - mark_delivered: the actor asserts the Host received the action; the
//     lease is cleared and the same unresolved action is re-claimable (row 11).
//   - replay: the actor authorizes re-delivery; the lease is cleared and the
//     same action identity is re-claimable (row 12) — no second fact is
//     created, so no second card is possible.
//   - discard: the actor abandons the current action; the event is cleared
//     with audit; a still-open Work settles by the usual rule (settle.go).
func (s *Store) ResolveReviewLease(workID string, resolution ReviewLeaseResolution, actor, reason string) (WorkReviewAction, bool, error) {
	workID = strings.TrimSpace(workID)
	actor = strings.TrimSpace(actor)
	if workID == "" || actor == "" || strings.TrimSpace(reason) == "" {
		return WorkReviewAction{}, false, fmt.Errorf("lease resolution requires work_id, actor, and reason")
	}
	if resolution != ReviewLeaseMarkDelivered && resolution != ReviewLeaseDiscard && resolution != ReviewLeaseReplay {
		return WorkReviewAction{}, false, fmt.Errorf("lease resolution must be mark_delivered, discard, or replay")
	}
	if _, err := s.fsm.State(lifecycle.WorkID(workID)); errors.Is(err, lifecycle.ErrUnknownWork) {
		return WorkReviewAction{}, false, ErrWorkNotFound
	} else if err != nil {
		return WorkReviewAction{}, false, err
	}
	if _, err := s.fsm.ResolveReviewDelivery(
		lifecycle.WorkID(workID), string(resolution), actor, strings.TrimSpace(reason),
	); err != nil {
		return WorkReviewAction{}, false, err
	}
	if err := s.SyncWorkProjection(workID); err != nil {
		return WorkReviewAction{}, false, err
	}
	s.mu.Lock()
	database, err := s.workImageLocked(workID)
	s.mu.Unlock()
	if err != nil {
		return WorkReviewAction{}, false, err
	}
	index := workIndex(database.BrainWork, workID)
	if index < 0 {
		return WorkReviewAction{}, false, ErrWorkNotFound
	}
	action, found := reviewActionFromReview(database, database.BrainWork[index].Review)
	s.broadcastWorkChange(workID)
	return action, found, nil
}

// ErrNoActiveTurn is returned when a session has no canonical turn.
var ErrNoActiveTurn = errors.New("no canonical turn for session")

// ReconcileAbsentPreparedAdmissions is used by explicit spawn/close and inventory
// reconciliation. Discovery alone is never proof: the supplied probe must read
// the authoritative session host and fail closed when it is unavailable.
//
// One Session whose host cannot be read (a remote computer offline) leaves
// only its own admissions unknown; the pass goes on to the rest.
func (s *Store) ReconcileAbsentPreparedAdmissions(workID string, absent func(string) (bool, error)) (int, error) {
	count := 0
	var errs []error
	for _, st := range s.fsm.ListViews() {
		if workID != "" && string(st.ID) != workID {
			continue
		}
		for _, a := range st.Admissions {
			if a.Status != lifecycle.AdmissionPrepared || !a.WorkerSend() {
				continue
			}
			gone, err := absent(a.SessionID)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if !gone {
				continue
			}
			if _, err = s.fsm.RetireAbsentPreparedAdmission(st.ID, *a); err != nil {
				if !errors.Is(err, lifecycle.ErrStaleInput) {
					errs = append(errs, err)
				}
				continue
			}
			if err = s.SyncWorkProjection(string(st.ID)); err != nil {
				errs = append(errs, err)
				continue
			}
			count++
		}
	}
	return count, errors.Join(errs...)
}

// workerSendUnsentKind is the Work Event left when a prompt to a Worker was
// prepared but never sent, because the daemon stopped between the two.
const workerSendUnsentKind = "worker_send_unsent"

// ReleaseUnsentPreparedAdmissions ends every Worker send prepared before
// bootedAt that never reached its transport marker. Only the process that
// prepared a send can send it, and that process has ended: the send is
// definitely unsent and, left prepared, would refuse every later prompt to the
// Work ("admission … is still prepared") for ever. Each release is told on
// its Work so Brain sends the message again (actionable unless a Worker turn
// still owns the Work, which a generic append never overrides); a marked send
// keeps its existing rules (its outcome is unknown, not unsent).
func (s *Store) ReleaseUnsentPreparedAdmissions(bootedAt time.Time) (int, error) {
	if s == nil || s.fsm == nil || bootedAt.IsZero() {
		return 0, nil
	}
	count := 0
	var errs []error
	for _, st := range s.fsm.ListViews() {
		for _, a := range st.Admissions {
			if a.Status != lifecycle.AdmissionPrepared || a.TransportStartedAt != nil || !a.WorkerSend() ||
				!a.PreparedAt.Before(bootedAt) {
				continue
			}
			if _, err := s.fsm.ReleaseUnsentPreparedAdmission(st.ID, *a, "daemon_stopped_before_send"); err != nil {
				if !errors.Is(err, lifecycle.ErrStaleInput) {
					errs = append(errs, fmt.Errorf("release unsent prompt %s of Work %s: %w", a.TurnToken, st.ID, err))
				}
				continue
			}
			count++
			logger.Warn("released a prompt that was prepared but never sent before the daemon stopped",
				applog.Work(string(st.ID)), applog.Session(a.SessionID), "turn", string(a.TurnToken))
			if err := s.SyncWorkProjection(string(st.ID)); err != nil {
				errs = append(errs, err)
				continue
			}
			if st.Status.Terminal() {
				// Released so a reopening follow-up is not refused; a closed
				// Work has nothing to send again.
				continue
			}
			if _, _, err := s.AppendWorkEvent(WorkEvent{
				WorkID:     string(st.ID),
				Kind:       workerSendUnsentKind,
				DedupeKey:  "send-unsent:" + string(a.TurnToken),
				SourceName: a.SessionID,
				Summary: fmt.Sprintf("A message to Worker %s was not sent: Mewla stopped before it reached the Worker (prompt %s, prepared %s). Nothing was typed; send it again.",
					a.SessionID, a.TurnToken, a.PreparedAt.UTC().Format(time.RFC3339)),
				Actionable: true,
			}); err != nil {
				errs = append(errs, fmt.Errorf("report unsent prompt %s of Work %s: %w", a.TurnToken, st.ID, err))
			}
		}
	}
	return count, errors.Join(errs...)
}

func (s *Store) MarkInputAdmissionTransportStarted(sessionID, turnID string) error {
	st, _, err := s.fsmAdmission(sessionID, turnID)
	if err != nil {
		return err
	}
	if _, err = s.fsm.MarkAdmissionTransportStarted(st.ID, lifecycle.TurnToken(turnID)); err != nil {
		return err
	}
	return s.answerBlockedTurn(sessionID, turnID)
}

// answerBlockedTurn ends the question of a Session whose current turn is
// blocked on its own report (--attention user_input) once new input is typed
// into its terminal: that input is the answer, and the turn runs again. The
// new turn still becomes current only with the Worker's next exact check-in
// (or the provider's admission), which can take minutes or never come; until
// now the turn stayed blocked, the Work "needs input" and Brain woken, for
// all that time (owner 2026-11-13, shot 11).
func (s *Store) answerBlockedTurn(sessionID, answerTurnID string) error {
	current, found, err := s.Turn(sessionID)
	if err != nil || !found || current.TurnID == answerTurnID ||
		current.Status != watcher.TurnBlocked || current.Attention != "user_input" {
		return err
	}
	_, _, err = s.ApplyTurnFact(watcher.TurnFact{
		SessionID: sessionID, TurnID: current.TurnID, Class: watcher.EvidenceControl, Kind: "running",
		SourceID: "answered:" + answerTurnID, Summary: "Answered; continuing", At: s.nowUTC(),
	})
	return err
}

// workerReportRefusedKind is the Work Event a refused delegated progress report
// leaves, so a Worker's report (above all an ask for the owner) is never lost
// between the Worker's CLI and Brain.
const workerReportRefusedKind = "worker_report_refused"

// recordRefusedReport appends the refused report to the Work its Session runs:
// what the Worker said and why it was not recorded. An ask (user_input,
// blocked) is actionable, so Brain reviews it even with no live turn; a retry
// of the same report is one Event.
func (s *Store) recordRefusedReport(fact watcher.TurnFact, reason string) {
	// The watcher logs the refusal and puts it on the Worker; this records it
	// on the Work.
	workID := s.workForSessionSignal(fact.SessionID, fact.TurnID)
	if workID == "" {
		return
	}
	digest := sha256.Sum256([]byte(fact.Kind + "\x00" + fact.Attention + "\x00" + fact.Summary))
	summary := strings.TrimSpace(fact.Summary)
	if summary == "" {
		summary = "(no summary)"
	}
	ask := fact.Attention == "user_input" || fact.Attention == "blocked" || fact.Kind == "failed"
	if _, _, err := s.AppendWorkEvent(WorkEvent{
		WorkID:     workID,
		Kind:       workerReportRefusedKind,
		DedupeKey:  "report-refused:" + fact.SessionID + ":" + fact.TurnID + ":" + hex.EncodeToString(digest[:8]),
		SourceName: fact.SessionID,
		Summary:    fmt.Sprintf("The Worker's report was not recorded: %s Worker said: %s", reason, summary),
		Attention:  fact.Attention,
		EventKind:  fact.EventKind,
		Actionable: ask,
	}); err != nil {
		logger.Warn("refused worker progress could not be recorded on its Work", applog.Session(fact.SessionID), applog.Work(workID), "turn", fact.TurnID, applog.Err(err))
	}
}

// workForSessionSignal is the Work a delegated report belongs to: the Work
// holding that exact prompt, else the Work of the newest prompt sent to the
// Session.
func (s *Store) workForSessionSignal(sessionID, turnID string) string {
	if s == nil || s.fsm == nil {
		return ""
	}
	var workID string
	var latestSeq uint64
	for _, candidate := range s.fsm.ListViews() {
		for _, a := range candidate.Admissions {
			if a == nil || a.SessionID != sessionID || a.ClaimToken != "" {
				continue
			}
			if string(a.TurnToken) == turnID {
				return string(candidate.ID)
			}
			if workID == "" || a.PreparedSeq > latestSeq {
				workID, latestSeq = string(candidate.ID), a.PreparedSeq
			}
		}
	}
	return workID
}

// SubmissionReach is how far a delegated submission got, from this
// computer's ledger: a Worker on another computer types a prompt only after
// its preparation and transport mark were written here.
type SubmissionReach string

const (
	// SubmissionNone: never prepared here, so never typed.
	SubmissionNone SubmissionReach = "none"
	// SubmissionPrepared: prepared, nothing typed yet (no transport mark).
	SubmissionPrepared SubmissionReach = "prepared"
	// SubmissionSent: its typing started (or the provider took it).
	SubmissionSent SubmissionReach = "sent"
	// SubmissionEnded: aborted or retired, never typed.
	SubmissionEnded SubmissionReach = "ended"
)

// SubmissionReached reports how far the submission turnID on sessionID got.
func (s *Store) SubmissionReached(sessionID, turnID string) SubmissionReach {
	if s == nil || s.fsm == nil {
		return SubmissionNone
	}
	st, admission, err := s.fsmAdmission(strings.TrimSpace(sessionID), strings.TrimSpace(turnID))
	if err != nil || st == nil || admission == nil {
		return SubmissionNone
	}
	switch {
	case admission.TransportStartedAt != nil || admission.Status == lifecycle.AdmissionAccepted || admission.Status == lifecycle.AdmissionAmbiguous:
		return SubmissionSent
	case admission.Status == lifecycle.AdmissionAborted || admission.Status == lifecycle.AdmissionRetired:
		return SubmissionEnded
	}
	return SubmissionPrepared
}

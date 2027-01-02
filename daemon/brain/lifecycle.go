package brain

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/trigger"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/google/uuid"
)

const presentationSchemaVersion = 13

var (
	ErrWorkNotFound         = errors.New("Brain Work not found")
	ErrWorkConflict         = errors.New("Brain Work already exists")
	ErrWorkAttemptConflict  = errors.New("Brain Work already has an active Attempt")
	ErrEventClaim           = errors.New("Brain Work event claim is no longer current")
	ErrEventHandled         = errors.New("Brain Work event is already handled")
	ErrWorkRevisionConflict = errors.New("Brain Work revision is no longer current")
	ErrWorkCloseConflict    = errors.New("Brain Work cannot be operator-closed while signal authority is in flight")
	// ErrSchedulerStateReset is returned when the lifecycle document is not
	// the current scheduler schema. Scheduler state is disposable by design:
	// no migration exists, so the state directory must be archived/reset.
	ErrSchedulerStateReset = errors.New("Brain scheduler state requires a reset (schema is not current)")
)

type WorkStatus string

const (
	WorkOpen       WorkStatus = "open"
	WorkRunning    WorkStatus = "running"
	WorkWaiting    WorkStatus = "waiting"
	WorkNeedsInput WorkStatus = "needs_input"
	WorkDone       WorkStatus = "done"
	WorkCancelled  WorkStatus = "cancelled"
)

type CompletionPolicy string

const (
	CompletionBounded   CompletionPolicy = "bounded"
	CompletionUntilDone CompletionPolicy = "until_done"
)

type WorkWakeKind string

const (
	WorkWakeSessionTerminal WorkWakeKind = "session_terminal"
	WorkWakeCalendarResult  WorkWakeKind = "calendar_result"
	WorkWakeUserInput       WorkWakeKind = "user_input"
	WorkWakeDueRetry        WorkWakeKind = "due_retry"
	// WorkWakeNamed is a wait Brain named that no producer ends; only Brain
	// clears it (lifecycle.WakeNamed).
	WorkWakeNamed WorkWakeKind = "named"
)

// WorkWake is the typed identity of the external producer that owns a true
// wait. WaitFor remains explanatory prose and never schedules Work.
type WorkWake struct {
	Kind          WorkWakeKind `json:"kind"`
	Ref           string       `json:"ref"`
	NextAttemptAt *time.Time   `json:"next_attempt_at,omitempty"`
	// Until is when a named wait ends (wait_end.go): -until, else the default
	// end. Past it the Work is listed for Brain once a day; nothing closes it.
	Until *time.Time `json:"until,omitempty"`
}

type BrainInputAdmissionState string

const (
	BrainInputAdmissionPending      BrainInputAdmissionState = "pending"
	BrainInputAdmissionAccepted     BrainInputAdmissionState = "accepted"
	BrainInputAdmissionNotSubmitted BrainInputAdmissionState = "not_submitted"
	BrainInputAdmissionUncertain    BrainInputAdmissionState = "uncertain"
)

// BrainInputAdmission is the restart-enumerable authority for one foreground
// Brain input. Pending is persisted before provider mutation and is a no-replay
// hold. Accepted is committed with every matching user-input Attention in the
// same lifecycle replacement. The timeline row is only its projection.
type BrainInputAdmission struct {
	RequestID          string `json:"request_id"`
	ThreadID           string `json:"thread_id"`
	HostSessionID      string `json:"host_session_id"`
	HostGeneration     string `json:"host_generation"`
	HostTurnID         string `json:"host_turn_id"`
	ProviderActivityID string `json:"provider_activity_id,omitempty"`
	SessionID          string `json:"session_id"`
	DisplayBody        string `json:"display_body"`
	BodySHA256         string `json:"body_sha256"`
	// WorkID is the Work the person attached to the message (Brain chat's
	// Work chip, a Work's answer): Brain received DisplayBody, the message
	// framed with that Work (WorkReplyBody), and the person's bubble shows
	// only PersonText, what they wrote, with the Work's title beside it.
	WorkID string `json:"work_id,omitempty"`
	// AskID is the ask an answer from its card is about; the bubble shows
	// PersonText then too.
	AskID string `json:"ask_id,omitempty"`
	// CardID is the feed card the person attached (feed.Card), CardTitle its
	// headline; the bubble shows PersonText and the headline then.
	CardID     string `json:"card_id,omitempty"`
	CardTitle  string `json:"card_title,omitempty"`
	PersonText string `json:"person_text,omitempty"`
	// AskedIn is the reply whose card an AskID answer was given on.
	AskedIn string `json:"asked_in,omitempty"`
	// ReplyTo is the piece of the thread the message answers; the bubble shows
	// it over PersonText.
	ReplyTo *work.ConversationReplyTo `json:"reply_to,omitempty"`
	// Emoji: the message is an emoji on a piece of the thread, which shows
	// there and not as a bubble (reactions.go).
	Emoji      bool                     `json:"emoji,omitempty"`
	State      BrainInputAdmissionState `json:"state"`
	CreatedAt  time.Time                `json:"created_at"`
	AcceptedAt *time.Time               `json:"accepted_at,omitempty"`
	SettledAt  *time.Time               `json:"settled_at,omitempty"`
}

// HostForegroundTurn is the durable admission event for one foreground Brain
// response. StartedAt is the persisted pre-provider-mutation Prepare boundary,
// not the later accepted-state write: provider Activity may naturally begin
// between those two commits. Multiple accepted steering inputs may share the
// same provider activity, but a terminal boundary closes this exact Host
// generation and turn once. It is not a provider input queue. It is closed
// only by strong exact terminal evidence (matching provider activity identity)
// inside the single Host-lane reducer.
type HostForegroundTurn struct {
	HostSessionID      string    `json:"host_session_id"`
	HostGeneration     string    `json:"host_generation"`
	HostTurnID         string    `json:"host_turn_id"`
	ProviderActivityID string    `json:"provider_activity_id,omitempty"`
	StartedAt          time.Time `json:"started_at"`
}

type WorkProgressMode string

const (
	WorkProgressOwned   WorkProgressMode = "owned"
	WorkProgressWaiting WorkProgressMode = "waiting"
	WorkProgressReady   WorkProgressMode = "ready"
)

type WorkDisposition string

const (
	WorkDispositionContinue WorkDisposition = "continue"
	WorkDispositionWait     WorkDisposition = "wait"
	WorkDispositionComplete WorkDisposition = "complete"
	WorkDispositionCancel   WorkDisposition = "cancel"
)

// Work is the only durable Brain commitment. It is intentionally small:
// detailed plans and evidence remain in the referenced worklog.
//
// SourceThreadID freezes the originating Brain thread at Work creation.
// Later Work Events materialize only into that persisted thread, even if the
// user has since created or switched to another Brain thread.
//
// Review is the canonical Brain review obligation (see work_review.go): it is
// the only scheduler truth. Session status and Event delivery never
// independently own scheduler state.
type Work struct {
	ID               string           `json:"work_id"`
	Revision         uint64           `json:"revision"`
	TerminalRevision uint64           `json:"terminal_revision,omitempty"`
	Title            string           `json:"title"`
	Objective        string           `json:"objective"`
	Status           WorkStatus       `json:"status"`
	AttemptSessionID string           `json:"attempt_session_id,omitempty"`
	AttemptDelegated bool             `json:"attempt_delegated,omitempty"`
	SourceThreadID   string           `json:"source_thread_id,omitempty"`
	CompletionPolicy CompletionPolicy `json:"completion_policy"`
	DoneCriteriaRef  string           `json:"done_criteria_ref,omitempty"`
	NextAction       string           `json:"next_action,omitempty"`
	WaitFor          string           `json:"wait_for,omitempty"`
	Wake             *WorkWake        `json:"wake,omitempty"`
	Review           *WorkReview      `json:"review,omitempty"`
	ContextRef       string           `json:"context_ref,omitempty"`
	// Question and Choices are what Brain asks the user about this Work; the
	// slip renders the choices as buttons. A user reply clears them.
	// QuestionAt is when it last asked, and stays when the question goes.
	Question   string     `json:"question,omitempty"`
	Choices    []string   `json:"choices,omitempty"`
	QuestionAt *time.Time `json:"question_at,omitempty"`
	// Recommended is the choice Brain recommends, one of Choices, or empty.
	Recommended string `json:"recommended,omitempty"`
	// SnoozedUntil hides the Work from Needs you until then. It is a user
	// preference only: nothing is scheduled and elapsed time writes nothing.
	SnoozedUntil *time.Time `json:"snoozed_until,omitempty"`
	// Progress is the judged progress (progress.go). It is presentation
	// state: setting it never moves Revision.
	Progress *WorkProgress `json:"progress,omitempty"`
	// Shown is how the Work reads in the person's list (shown.go). It is
	// presentation state: setting it never moves Revision.
	Shown *WorkShown `json:"shown,omitempty"`
	// Kept is the closure judge's newest keep verdict (settle.go). While the
	// Work's lifecycle revision is the one judged, it waits on what the judge
	// named; any lifecycle change retires it.
	Kept *WorkKept `json:"kept,omitempty"`
	// Unowned is what the no-owner list (no_owner.go) knows of the Work: the
	// revision it was listed at, and what a done Work left undone. It is
	// presentation state: setting it never moves Revision.
	Unowned *WorkUnowned `json:"unowned,omitempty"`
	// Acceptance is the newest acceptance read of a claim about the Work's
	// result (acceptance.go). Presentation state: it never moves Revision.
	Acceptance *WorkAcceptance `json:"acceptance,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
	UpdatedAt  time.Time       `json:"updated_at"`
}

// WorkKept is a keep verdict: what the Work still waits on, in the judge's
// words, for the lifecycle revision it judged.
type WorkKept struct {
	Reason   string    `json:"reason"`
	Revision uint64    `json:"revision"`
	At       time.Time `json:"at"`
	// Since is the first keep at this revision; Until is when the wait it
	// names ends (wait_end.go). A keep judged again at the same revision
	// carries both, so the end never slides.
	Since *time.Time `json:"since,omitempty"`
	Until *time.Time `json:"until,omitempty"`
}

// WorkEvent is an append-only fact and at most a one-shot wake/delivery
// signal. It never carries claim, lease, or delivery state: Work.Review is the
// only scheduler truth (I1). Event.ID is the delivery receipt identity and
// the review event anchor. Resolution/ResolvedBy/ResolvedAt/DiscardedAt are
// the durable actor-recorded audit trail for explicit lease closures
// (mark_delivered, discard, replay); HandledAt/Disposition/DispositionSummary
// are the Brain disposition audit. Both are written only with the atomic
// transition that closes the event; elapsed time never writes them.
type WorkEvent struct {
	ID         string `json:"event_id"`
	WorkID     string `json:"work_id"`
	Kind       string `json:"kind"`
	DedupeKey  string `json:"dedupe_key"`
	PayloadRef string `json:"payload_ref,omitempty"`
	SourceName string `json:"source_name,omitempty"`
	Summary    string `json:"summary,omitempty"`
	// Result is a Worker's report in full when it is longer than Summary
	// (which a Worker's progress line bounds); the Work's thread shows it.
	Result             string          `json:"result,omitempty"`
	Phase              string          `json:"phase,omitempty"`
	Attention          string          `json:"attention,omitempty"`
	EventKind          string          `json:"event_kind,omitempty"`
	DetailsJSON        string          `json:"details_json,omitempty"`
	Actionable         bool            `json:"actionable"`
	CreatedAt          time.Time       `json:"created_at"`
	Sequence           uint64          `json:"sequence"`
	WorkRevision       uint64          `json:"work_revision"`
	CoalescedInto      string          `json:"coalesced_into,omitempty"`
	HandledAt          *time.Time      `json:"handled_at,omitempty"`
	Disposition        WorkDisposition `json:"disposition,omitempty"`
	DispositionSummary string          `json:"disposition_summary,omitempty"`
	Resolution         string          `json:"resolution,omitempty"`
	ResolvedBy         string          `json:"resolved_by,omitempty"`
	ResolvedAt         *time.Time      `json:"resolved_at,omitempty"`
	DiscardedAt        *time.Time      `json:"discarded_at,omitempty"`
}

// WorkEventResolution values for actor lease closure audit (the C.2.6 path,
// now Work-scoped: the fact row records who closed the lease and how).
const (
	EventResolutionMarkDelivered = "mark_delivered"
	EventResolutionDiscard       = "discard"
	EventResolutionReplayed      = "replayed"
)

type WorkUpdate struct {
	Title            *string
	Objective        *string
	Status           *WorkStatus
	AttemptSessionID *string
	CompletionPolicy *CompletionPolicy
	DoneCriteriaRef  *string
	NextAction       *string
	WaitFor          *string
	// WaitUntil is when the named wait this update sets ends (-until); without
	// it the wait gets the default end.
	WaitUntil  *time.Time
	Wake       **WorkWake
	ContextRef *string
	// Question with Choices replaces what Brain asks the user; an empty
	// question clears both.
	Question *string
	Choices  *[]string
	// Recommended names the choice Brain recommends; one that is not among
	// the choices is dropped. A new question without one has none.
	Recommended *string
}

// WorkCloseRequest is the explicit operator path for terminalizing queued or
// historical Work that has no in-flight Host/provider authority. It is not a
// substitute for ResolveWorkReview: a claimed delivery, admitted Host handling,
// or unresolved provider submission must still finish through its exact
// capability. Actor and reason are persisted in a non-actionable audit Event.
type WorkCloseRequest struct {
	WorkID           string     `json:"work_id"`
	ExpectedRevision uint64     `json:"expected_work_revision"`
	Status           WorkStatus `json:"status"`
	Actor            string     `json:"actor"`
	Reason           string     `json:"reason"`
	// FromHostHandling is Brain closing the Work while handling the Event that
	// holds the Host lane: the close ends that handling (complete or cancel,
	// the reason as its summary) instead of being refused as an outside close.
	FromHostHandling bool `json:"-"`
}

type ActiveWork struct {
	ID               string           `json:"work_id"`
	Revision         uint64           `json:"revision"`
	Title            string           `json:"title"`
	Status           WorkStatus       `json:"status"`
	ProgressMode     WorkProgressMode `json:"progress_mode"`
	AttemptSessionID string           `json:"attempt_session_id,omitempty"`
	AttemptDelegated bool             `json:"attempt_delegated,omitempty"`
	WaitFor          string           `json:"wait_for,omitempty"`
	Wake             *WorkWake        `json:"wake,omitempty"`
	AttentionPending bool             `json:"attention_pending"`
	UnreadResult     bool             `json:"unread_result"`
}

type WorkAttentionState string

const (
	WorkAttentionQueued    WorkAttentionState = "queued"
	WorkAttentionReviewing WorkAttentionState = "reviewing"
)

// CurrentWork is the bounded operational relationship projection. Durable
// Work and result history remain in the Work ledger and are summarized by
// WorkBacklog; they are not execution relationships merely because they are
// unread or once named a Session.
type CurrentWork struct {
	ReviewDelivery   *lifecycle.ReviewDeliveryFailure `json:"review_delivery,omitempty"`
	ID               string                           `json:"work_id"`
	Revision         uint64                           `json:"revision"`
	Title            string                           `json:"title"`
	Status           WorkStatus                       `json:"status"`
	ProgressMode     WorkProgressMode                 `json:"progress_mode,omitempty"`
	AttemptSessionID string                           `json:"attempt_session_id,omitempty"`
	AttemptDelegated bool                             `json:"attempt_delegated,omitempty"`
	WaitFor          string                           `json:"wait_for,omitempty"`
	Wake             *WorkWake                        `json:"wake,omitempty"`
	AttentionState   WorkAttentionState               `json:"attention_state,omitempty"`
	UnreadResult     bool                             `json:"unread_result"`
	// Summary is the Worker-reported outcome on the Work's slip, when the
	// Worker reported one; lifecycle-only results leave it empty.
	Summary   string    `json:"summary,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
	// What Brain asks the user, with the buttons to offer.
	Question string   `json:"question,omitempty"`
	Choices  []string `json:"choices,omitempty"`
	// Recommended is the choice Brain recommends ("Brain's pick"), or empty.
	Recommended string `json:"recommended,omitempty"`
	// AttentionSince is when the Work started waiting on a decision (the
	// question, the open review or the wait), immutable while it waits;
	// UpdatedAt moves whenever the projected state changes, so it cannot age
	// a waiting Work.
	AttentionSince *time.Time `json:"attention_since,omitempty"`
	// AttentionReason is the open review's reason, e.g. turn_lost.
	AttentionReason string     `json:"attention_reason,omitempty"`
	SnoozedUntil    *time.Time `json:"snoozed_until,omitempty"`
	// UserAction is the user's newest decision, while no newer result has
	// come back since.
	UserAction *WorkUserAction `json:"user_action,omitempty"`
	// Progress is the judged progress while the Work is open (progress.go).
	Progress *WorkProgress `json:"progress,omitempty"`
	// Shown is how the Work reads in the person's list (shown.go).
	Shown *WorkShown `json:"shown,omitempty"`
	// Calendar names the schedule and run a Calendar occurrence's Work came
	// from, so the app can say which schedule it belongs to.
	Calendar *WorkCalendarRef `json:"calendar,omitempty"`
	// WorkerSessions are every Worker Session that joined this Work, live and
	// finished, in the order they joined (work_workers.go).
	WorkerSessions []WorkWorkerSession `json:"worker_sessions,omitempty"`
	// List is what NewWorkList reads besides (work_list.go).
	List WorkListFacts `json:"-"`
}

// WorkCalendarRef is the Calendar item and run behind a Calendar occurrence's
// Work.
type WorkCalendarRef struct {
	ItemID string `json:"item_id"`
	RunID  string `json:"run_id"`
}

// workCalendarRef reads the Calendar item and run from a Calendar
// occurrence's Work: its ID is derived from them and its context names them.
func workCalendarRef(item Work) *WorkCalendarRef {
	if !strings.HasPrefix(item.ID, calendarWorkPrefix) {
		return nil
	}
	ids := strings.SplitN(strings.TrimPrefix(strings.TrimSpace(item.ContextRef), "calendar:"), ":", 2)
	if !strings.HasPrefix(strings.TrimSpace(item.ContextRef), "calendar:") || len(ids) != 2 || ids[0] == "" || ids[1] == "" ||
		calendarWorkID(ids[0], ids[1]) != item.ID {
		return nil
	}
	return &WorkCalendarRef{ItemID: ids[0], RunID: ids[1]}
}

// WorkBacklog keeps durable history/repair truth explicit without projecting
// every historical row as a current relationship. Category counts are
// intentionally non-exclusive.
type WorkBacklog struct {
	Total             int `json:"total"`
	QueuedAttention   int `json:"queued_attention"`
	HistoricalResults int `json:"historical_results"`
}

// OpenWork is every unfinished Work the current projection leaves out: Work
// no Worker has picked up yet, or waiting on something that is not live.
// It is the user's list of what is still open (the app's Work rail); Brain's
// own context keeps the bounded CurrentWork.
type OpenWork struct {
	ID           string           `json:"work_id"`
	Title        string           `json:"title"`
	Status       WorkStatus       `json:"status"`
	ProgressMode WorkProgressMode `json:"progress_mode,omitempty"`
	WaitFor      string           `json:"wait_for,omitempty"`
	Wake         *WorkWake        `json:"wake,omitempty"`
	UpdatedAt    time.Time        `json:"updated_at,omitempty"`
	Calendar     *WorkCalendarRef `json:"calendar,omitempty"`
	// WorkerSessions are as on CurrentWork.
	WorkerSessions []WorkWorkerSession `json:"worker_sessions,omitempty"`
	// Progress and Shown are as on CurrentWork.
	Progress *WorkProgress `json:"progress,omitempty"`
	Shown    *WorkShown    `json:"shown,omitempty"`
	// List is as on CurrentWork.
	List WorkListFacts `json:"-"`
}

type WorkInventory struct {
	Current []CurrentWork
	Open    []OpenWork
	Backlog WorkBacklog
}

type WorkReviewState string

const (
	WorkReviewQueued    WorkReviewState = "queued"
	WorkReviewReviewing WorkReviewState = "reviewing"
	WorkReviewResolved  WorkReviewState = "resolved"
)

type WorkResultSessionState string

const (
	WorkResultSessionOpen        WorkResultSessionState = "open"
	WorkResultSessionClosing     WorkResultSessionState = "closing"
	WorkResultSessionFinalized   WorkResultSessionState = "finalized"
	WorkResultSessionCloseFailed WorkResultSessionState = "close_failed"
	WorkResultSessionNotRequired WorkResultSessionState = "not_required"
)

type WorkResultLifecycle struct {
	CurrentEventID string
	ReviewState    WorkReviewState
	SessionState   WorkResultSessionState
}

type WorkChange struct {
	WorkID string
}

const workResultSummaryRuneLimit = 360

type presentationDatabase struct {
	SchemaVersion        int                   `json:"schema_version"`
	NextEventSequence    uint64                `json:"next_event_sequence"`
	BrainInputAdmissions []BrainInputAdmission `json:"brain_input_admissions"`
	HostForegroundTurn   *HostForegroundTurn   `json:"host_foreground_turn,omitempty"`
	BrainWork            []Work                `json:"brain_work"`
	BrainWorkEvents      []WorkEvent           `json:"brain_work_events"`
	BrainTurns           []TurnRecord          `json:"brain_turns"`
	// currentTurns, when set, is each Session's current Turn of BrainTurns
	// (the Store's turn cache of the committed image). Only a reader's own
	// copy of the committed image sets it; a copy for writing never has it.
	currentTurns map[string]TurnRecord
	// syncIndex is rebuildFSMProjections' index of its own image.
	syncIndex *presentationSyncIndex
	// resting are the Works whose events and Turns are only in the database
	// (resting.go).
	resting *restingWorks
	// store and base are set in a writer's copy only: where whole reads a
	// resting Work from, and the committed image with what it read.
	store *Store
	base  *presentationDatabase
}

// workRecord is the on-disk Work shape during decode. Unknown never-released
// fields are ignored. SourceThreadID is required after Create/bind/persist.
type workRecord struct {
	ID               string           `json:"work_id"`
	Revision         uint64           `json:"revision"`
	TerminalRevision uint64           `json:"terminal_revision,omitempty"`
	Title            string           `json:"title"`
	Objective        string           `json:"objective"`
	Status           WorkStatus       `json:"status"`
	AttemptSessionID string           `json:"attempt_session_id,omitempty"`
	AttemptDelegated bool             `json:"attempt_delegated,omitempty"`
	SourceThreadID   string           `json:"source_thread_id,omitempty"`
	CompletionPolicy CompletionPolicy `json:"completion_policy"`
	DoneCriteriaRef  string           `json:"done_criteria_ref,omitempty"`
	NextAction       string           `json:"next_action,omitempty"`
	WaitFor          string           `json:"wait_for,omitempty"`
	Wake             *WorkWake        `json:"wake,omitempty"`
	Review           *WorkReview      `json:"review,omitempty"`
	ContextRef       string           `json:"context_ref,omitempty"`
	// Question and Choices are what Brain asks the user about this Work; the
	// slip renders the choices as buttons. A user reply clears them.
	// QuestionAt is when it last asked, and stays when the question goes.
	Question   string     `json:"question,omitempty"`
	Choices    []string   `json:"choices,omitempty"`
	QuestionAt *time.Time `json:"question_at,omitempty"`
	// Recommended is the choice Brain recommends, one of Choices, or empty.
	Recommended string `json:"recommended,omitempty"`
	// SnoozedUntil hides the Work from Needs you until then. It is a user
	// preference only: nothing is scheduled and elapsed time writes nothing.
	SnoozedUntil *time.Time      `json:"snoozed_until,omitempty"`
	Progress     *WorkProgress   `json:"progress,omitempty"`
	Shown        *WorkShown      `json:"shown,omitempty"`
	Kept         *WorkKept       `json:"kept,omitempty"`
	Unowned      *WorkUnowned    `json:"unowned,omitempty"`
	Acceptance   *WorkAcceptance `json:"acceptance,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
}

type presentationDatabaseRecord struct {
	SchemaVersion        int                   `json:"schema_version"`
	NextEventSequence    uint64                `json:"next_event_sequence"`
	BrainInputAdmissions []BrainInputAdmission `json:"brain_input_admissions"`
	HostForegroundTurn   *HostForegroundTurn   `json:"host_foreground_turn,omitempty"`
	BrainWork            []workRecord          `json:"brain_work"`
	BrainWorkEvents      []WorkEvent           `json:"brain_work_events"`
	BrainTurns           []TurnRecord          `json:"brain_turns"`
}

// worksFromRecords copies durable Work fields.
func worksFromRecords(records []workRecord) []Work {
	out := make([]Work, 0, len(records))
	for _, record := range records {
		out = append(out, Work{
			ID:               strings.TrimSpace(record.ID),
			Revision:         record.Revision,
			TerminalRevision: record.TerminalRevision,
			Title:            strings.TrimSpace(record.Title),
			Objective:        strings.TrimSpace(record.Objective),
			Status:           record.Status,
			AttemptSessionID: strings.TrimSpace(record.AttemptSessionID),
			AttemptDelegated: record.AttemptDelegated,
			SourceThreadID:   strings.TrimSpace(record.SourceThreadID),
			CompletionPolicy: record.CompletionPolicy,
			DoneCriteriaRef:  strings.TrimSpace(record.DoneCriteriaRef),
			NextAction:       strings.TrimSpace(record.NextAction),
			WaitFor:          strings.TrimSpace(record.WaitFor),
			Wake:             cloneWorkWake(record.Wake),
			Review:           cloneWorkReview(record.Review),
			ContextRef:       strings.TrimSpace(record.ContextRef),
			Question:         strings.TrimSpace(record.Question),
			Choices:          append([]string(nil), record.Choices...),
			QuestionAt:       cloneTimePointer(record.QuestionAt),
			Recommended:      strings.TrimSpace(record.Recommended),
			SnoozedUntil:     cloneTimePointer(record.SnoozedUntil),
			Progress:         cloneWorkProgress(record.Progress),
			Shown:            cloneWorkShown(record.Shown),
			Kept:             cloneWorkKept(record.Kept),
			Unowned:          cloneWorkUnowned(record.Unowned),
			Acceptance:       cloneWorkAcceptance(record.Acceptance),
			CreatedAt:        record.CreatedAt,
			UpdatedAt:        record.UpdatedAt,
		})
	}
	return out
}

func cloneWorkKept(kept *WorkKept) *WorkKept {
	if kept == nil {
		return nil
	}
	copied := *kept
	for _, at := range []**time.Time{&copied.Since, &copied.Until} {
		if *at != nil {
			value := **at
			*at = &value
		}
	}
	return &copied
}

func cloneWorkWake(wake *WorkWake) *WorkWake {
	if wake == nil {
		return nil
	}
	copy := *wake
	copy.Ref = strings.TrimSpace(copy.Ref)
	if wake.NextAttemptAt != nil {
		next := wake.NextAttemptAt.UTC()
		copy.NextAttemptAt = &next
	}
	if wake.Until != nil {
		until := wake.Until.UTC()
		copy.Until = &until
	}
	return &copy
}

func validateBrainInputAdmissions(admissions []BrainInputAdmission) error {
	identities := make(map[string]struct{}, len(admissions))
	for index, admission := range admissions {
		admission.RequestID = strings.TrimSpace(admission.RequestID)
		admission.ThreadID = strings.TrimSpace(admission.ThreadID)
		admission.HostSessionID = strings.TrimSpace(admission.HostSessionID)
		admission.HostGeneration = strings.TrimSpace(admission.HostGeneration)
		admission.HostTurnID = strings.TrimSpace(admission.HostTurnID)
		admission.ProviderActivityID = strings.TrimSpace(admission.ProviderActivityID)
		admission.SessionID = strings.TrimSpace(admission.SessionID)
		admission.DisplayBody = strings.TrimSpace(admission.DisplayBody)
		admission.BodySHA256 = strings.TrimSpace(admission.BodySHA256)
		if admission.RequestID == "" || admission.ThreadID == "" || admission.HostSessionID == "" ||
			admission.SessionID == "" || admission.DisplayBody == "" {
			return fmt.Errorf("brain_input_admissions[%d]: request, thread, host, session, and display body are required", index)
		}
		if admission.BodySHA256 != AdmissionDigest(admission.DisplayBody) {
			return fmt.Errorf("brain_input_admissions[%d]: display body digest mismatch", index)
		}
		if (admission.HostGeneration == "") != (admission.HostTurnID == "") {
			return fmt.Errorf("brain_input_admissions[%d]: host generation and turn identity must be paired", index)
		}
		if admission.CreatedAt.IsZero() {
			return fmt.Errorf("brain_input_admissions[%d]: created_at is required", index)
		}
		switch admission.State {
		case BrainInputAdmissionPending:
			if admission.AcceptedAt != nil || admission.SettledAt != nil {
				return fmt.Errorf("brain_input_admissions[%d]: pending admission cannot be settled", index)
			}
		case BrainInputAdmissionAccepted:
			if admission.AcceptedAt == nil || admission.AcceptedAt.IsZero() || admission.SettledAt != nil {
				return fmt.Errorf("brain_input_admissions[%d]: accepted admission requires accepted_at", index)
			}
		case BrainInputAdmissionNotSubmitted, BrainInputAdmissionUncertain:
			if admission.AcceptedAt != nil || admission.SettledAt == nil || admission.SettledAt.IsZero() {
				return fmt.Errorf("brain_input_admissions[%d]: terminal admission requires settled_at without accepted_at", index)
			}
		default:
			return fmt.Errorf("brain_input_admissions[%d]: invalid state %q", index, admission.State)
		}
		identity := admission.RequestID + "\x00" + admission.ThreadID
		if _, exists := identities[identity]; exists {
			return fmt.Errorf("brain_input_admissions[%d]: duplicate request_id/thread_id", index)
		}
		identities[identity] = struct{}{}
	}
	return nil
}

func validatePresentationDatabase(database presentationDatabase) error {
	return validatePresentationDatabaseWithSourceThread(database, true)
}

func validatePresentationDatabaseWithSourceThread(database presentationDatabase, requireSourceThread bool) error {
	// Every write validates the whole image: this copy gets indexes of its
	// own rows, so per-Work lookups below are not scans of every event and
	// Turn (about half of a write's cost on a long-lived Brain).
	database.indexForSync()
	database.currentTurns = currentTurnsOf(database.BrainTurns)
	if err := validateBrainInputAdmissions(database.BrainInputAdmissions); err != nil {
		return err
	}
	workIDs := make(map[string]struct{}, len(database.BrainWork))
	activeAttemptSessions := make(map[string]string, len(database.BrainWork))
	for index, item := range database.BrainWork {
		if err := validateWorkWithSourceThread(item, requireSourceThread); err != nil {
			return fmt.Errorf("brain_work[%d]: %w", index, err)
		}
		if _, exists := workIDs[item.ID]; exists {
			return fmt.Errorf("brain_work[%d]: duplicate work_id %q", index, item.ID)
		}
		workIDs[item.ID] = struct{}{}
		attemptSessionID := strings.TrimSpace(item.AttemptSessionID)
		if attemptSessionID != "" && item.Status != WorkDone && item.Status != WorkCancelled {
			if existingID := activeAttemptSessions[attemptSessionID]; existingID != "" {
				return fmt.Errorf(
					"brain_work[%d]: attempt_session_id %q already owns active Work %q",
					index,
					attemptSessionID,
					existingID,
				)
			}
			activeAttemptSessions[attemptSessionID] = item.ID
		}
	}
	eventIDs := make(map[string]struct{}, len(database.BrainWorkEvents))
	dedupeKeys := make(map[string]struct{}, len(database.BrainWorkEvents))
	sequences := make(map[uint64]string, len(database.BrainWorkEvents))
	for index, event := range database.BrainWorkEvents {
		if err := validateWorkEvent(event); err != nil {
			return fmt.Errorf("brain_work_events[%d]: %w", index, err)
		}
		if _, exists := workIDs[event.WorkID]; !exists {
			return fmt.Errorf("brain_work_events[%d]: unknown work_id %q", index, event.WorkID)
		}
		if _, exists := eventIDs[event.ID]; exists {
			return fmt.Errorf("brain_work_events[%d]: duplicate event_id %q", index, event.ID)
		}
		eventIDs[event.ID] = struct{}{}
		if existingID := sequences[event.Sequence]; existingID != "" {
			return fmt.Errorf("brain_work_events[%d]: sequence %d already belongs to event %q", index, event.Sequence, existingID)
		}
		sequences[event.Sequence] = event.ID
		if event.Sequence > database.NextEventSequence {
			return fmt.Errorf("brain_work_events[%d]: sequence %d exceeds next_event_sequence %d", index, event.Sequence, database.NextEventSequence)
		}
		key := event.WorkID + "\x00" + event.DedupeKey
		if _, exists := dedupeKeys[key]; exists {
			return fmt.Errorf("brain_work_events[%d]: duplicate dedupe_key %q", index, event.DedupeKey)
		}
		dedupeKeys[key] = struct{}{}
	}
	inFlightByWork := map[string]string{}
	for index, event := range database.BrainWorkEvents {
		if targetID := strings.TrimSpace(event.CoalescedInto); targetID != "" {
			targetIndex := workEventIndex(database.BrainWorkEvents, targetID)
			if targetIndex < 0 || targetID == event.ID || database.BrainWorkEvents[targetIndex].WorkID != event.WorkID {
				return fmt.Errorf("brain_work_events[%d]: invalid coalesced_into %q", index, targetID)
			}
		}
	}
	for index, item := range database.BrainWork {
		if err := validateWorkReview(database, item); err != nil {
			return fmt.Errorf("brain_work[%d]: %w", index, err)
		}
		if review := item.Review; review != nil && review.Lease != nil && review.Lease.HandlingEndedAt == nil {
			if existingID := inFlightByWork[item.ID]; existingID != "" {
				return fmt.Errorf("brain_work[%d]: Work %q already has an in-flight review lease", index, item.ID)
			}
			inFlightByWork[item.ID] = review.EventID
		}
	}
	for index, item := range database.BrainWork {
		if err := validateWorkSignalState(database, item); err != nil {
			return fmt.Errorf("brain_work[%d]: %w", index, err)
		}
	}
	if err := validateTurnLedger(database.BrainTurns, workIDs); err != nil {
		return err
	}
	if active := database.HostForegroundTurn; active != nil {
		if strings.TrimSpace(active.HostSessionID) == "" || strings.TrimSpace(active.HostGeneration) == "" ||
			strings.TrimSpace(active.HostTurnID) == "" || active.StartedAt.IsZero() {
			return fmt.Errorf("host_foreground_turn requires host session, generation, turn, and started_at")
		}
	}
	if err := validateActiveAttempts(database); err != nil {
		return err
	}
	return nil
}

func validateActiveAttempts(database presentationDatabase) error {
	activeByWork := map[string]map[string]struct{}{}
	// Every persisted write validates the whole image, so the lookups here are
	// indexes built once: a scan of all Work, Events and Turns per active Turn
	// was most of the validation's cost (about 14 ms per write on a 2000-Work
	// Brain).
	workAt := make(map[string]int, len(database.BrainWork))
	for index := range database.BrainWork {
		if _, seen := workAt[database.BrainWork[index].ID]; !seen {
			workAt[database.BrainWork[index].ID] = index
		}
	}
	var relinquished *relinquishmentIndex
	for _, turn := range database.BrainTurns {
		if watcher.TurnTerminal(turn.Status) || isHostHandlingTurn(turn) {
			continue
		}
		index, found := workAt[turn.WorkID]
		if !found {
			continue
		}
		item := database.BrainWork[index]
		if item.Status == WorkDone || item.Status == WorkCancelled {
			continue
		}
		attemptSessionID := strings.TrimSpace(item.AttemptSessionID)
		if turn.SessionID != attemptSessionID {
			state := reduceWorkProgressState(database, item)
			// The canonical Turn reducer may explicitly relinquish a blocked or
			// stale Attempt while retaining its exact Turn as lifecycle evidence.
			// Ready attention, a typed wait, or another canonical Attempt
			// then owns progress; exact continue may promote this same active
			// Session again.
			if relinquished == nil {
				relinquished = newRelinquishmentIndex(database)
			}
			if !relinquished.has(item.ID, turn) && !state.Ready && (attemptSessionID != "" || !state.Waiting) {
				return fmt.Errorf("brain_turns: active Session %q is not the active Attempt of Work %q", turn.SessionID, item.ID)
			}
			// Once ready attention, a typed wait, or explicit Session-result
			// evidence has replaced execution authority, another Turn is durable
			// lifecycle evidence only. An unrelated Turn beside an active Attempt still
			// fails above unless its own result Event proves relinquishment.
			continue
		}
		if activeByWork[item.ID] == nil {
			activeByWork[item.ID] = map[string]struct{}{}
		}
		activeByWork[item.ID][turn.SessionID] = struct{}{}
		if len(activeByWork[item.ID]) > 1 {
			return fmt.Errorf("brain_work: Work %q has more than one active execution Session", item.ID)
		}
	}
	return nil
}

func workTurnHasRelinquishmentEvidence(database presentationDatabase, workID string, turn TurnRecord) bool {
	return newRelinquishmentIndex(database).has(workID, turn)
}

type workKey struct{ work, other string }

type relinquishedResult struct{ kind, dedupe string }

type relinquishedTurn struct {
	turnID     string
	acceptedAt time.Time
}

// relinquishmentIndex answers workTurnHasRelinquishmentEvidence for many
// Turns of one image without rescanning its Events and Turns for each.
type relinquishmentIndex struct {
	results map[workKey][]relinquishedResult // (Work, Session) result Events
	turns   map[workKey][]relinquishedTurn   // (Work, Session) Turns
	lost    map[workKey]struct{}             // (Work, Turn) handled loss reviews
}

func newRelinquishmentIndex(database presentationDatabase) *relinquishmentIndex {
	index := &relinquishmentIndex{
		results: map[workKey][]relinquishedResult{},
		turns:   map[workKey][]relinquishedTurn{},
		lost:    map[workKey]struct{}{},
	}
	for _, event := range database.BrainWorkEvents {
		if isProjectedWorkResultEvent(event.Kind) {
			key := workKey{event.WorkID, strings.TrimSpace(event.SourceName)}
			index.results[key] = append(index.results[key], relinquishedResult{event.Kind, strings.TrimSpace(event.DedupeKey)})
		}
		if event.HandledAt != nil {
			switch strings.TrimSpace(event.Kind) {
			case "turn_lost", "lease_expired":
				index.lost[workKey{event.WorkID, strings.TrimSpace(event.PayloadRef)}] = struct{}{}
			}
		}
	}
	for _, candidate := range database.BrainTurns {
		key := workKey{candidate.WorkID, strings.TrimSpace(candidate.SessionID)}
		index.turns[key] = append(index.turns[key], relinquishedTurn{candidate.TurnID, candidate.AcceptedAt})
	}
	return index
}

func (index *relinquishmentIndex) has(workID string, turn TurnRecord) bool {
	workID = strings.TrimSpace(workID)
	sessionID := strings.TrimSpace(turn.SessionID)
	if workID == "" || sessionID == "" {
		return false
	}
	key := workKey{workID, sessionID}
	for _, event := range index.results[key] {
		if event.dedupe == sessionTurnEventDedupeKey(sessionID, turn.TurnID, event.kind) {
			return true
		}
	}
	// A delegated Session is reusable. Once that same Session has a later
	// accepted Turn for the Work, the older nonterminal row is historical
	// lifecycle evidence even if the provider never emitted a terminal fact for
	// it. The exact newer admission is sufficient: a result from merely an older
	// Turn must not relinquish a later rogue Turn.
	for _, candidate := range index.turns[key] {
		if candidate.turnID != turn.TurnID && candidate.acceptedAt.After(turn.AcceptedAt) {
			return true
		}
	}
	// A canonically resolved loss review for this exact Turn is durable
	// lifecycle evidence that the Turn no longer owns execution, even when the
	// provider session stayed alive and no terminal turn fact was ever
	// observed (for example sweep lease-expiry escalation). The handled review
	// already replaced execution authority; without this excuse the projection
	// that closed the review cannot persist, so canonical state advances while
	// the presentation keeps a ghost open review. Open loss reviews are Ready
	// attention and never reach this excuse. Identity is the exact canonical
	// payload: the loss projection carries the full Turn token as its
	// PayloadRef when no provider evidence exists, and provider evidence is
	// already covered by the result-event rule above. Substrings never confer
	// authority.
	turnID := strings.TrimSpace(turn.TurnID)
	if turnID == "" {
		return false
	}
	_, lost := index.lost[workKey{workID, turnID}]
	return lost
}

func isHostHandlingTurn(turn TurnRecord) bool {
	return turn.HostHandling
}

func validateWork(item Work) error {
	return validateWorkWithSourceThread(item, true)
}

func validateWorkWithSourceThread(item Work, requireSourceThread bool) error {
	item.ID = strings.TrimSpace(item.ID)
	item.Title = strings.TrimSpace(item.Title)
	item.Objective = strings.TrimSpace(item.Objective)
	item.SourceThreadID = strings.TrimSpace(item.SourceThreadID)
	if item.ID == "" {
		return fmt.Errorf("work_id is required")
	}
	if item.Title == "" {
		return fmt.Errorf("title is required")
	}
	if item.Objective == "" {
		return fmt.Errorf("objective is required")
	}
	if !validWorkStatus(item.Status) {
		return fmt.Errorf("invalid status %q", item.Status)
	}
	if !validCompletionPolicy(item.CompletionPolicy) {
		return fmt.Errorf("invalid completion_policy %q", item.CompletionPolicy)
	}
	if item.CompletionPolicy == CompletionUntilDone && strings.TrimSpace(item.DoneCriteriaRef) == "" {
		return fmt.Errorf("until_done requires done_criteria_ref")
	}
	if item.CreatedAt.IsZero() || item.UpdatedAt.IsZero() {
		return fmt.Errorf("created_at and updated_at are required")
	}
	if item.Revision == 0 {
		return fmt.Errorf("revision is required")
	}
	terminal := item.Status == WorkDone || item.Status == WorkCancelled
	if terminal {
		if item.TerminalRevision == 0 || item.TerminalRevision > item.Revision {
			return fmt.Errorf("terminal Work requires terminal_revision within its revision history")
		}
	} else if item.TerminalRevision != 0 {
		return fmt.Errorf("nonterminal Work cannot retain terminal_revision")
	}
	if item.Wake != nil {
		if err := validateWorkWake(item.Wake); err != nil {
			return err
		}
		if item.Status == WorkDone || item.Status == WorkCancelled {
			return fmt.Errorf("terminal Work cannot retain a wake")
		}
	}
	if requireSourceThread && item.SourceThreadID == "" {
		return fmt.Errorf("source_thread_id is required")
	}
	return nil
}

func validateWorkEvent(event WorkEvent) error {
	if strings.TrimSpace(event.ID) == "" {
		return fmt.Errorf("event_id is required")
	}
	if strings.TrimSpace(event.WorkID) == "" {
		return fmt.Errorf("work_id is required")
	}
	if strings.TrimSpace(event.Kind) == "" {
		return fmt.Errorf("kind is required")
	}
	if strings.TrimSpace(event.DedupeKey) == "" {
		return fmt.Errorf("dedupe_key is required")
	}
	if event.CreatedAt.IsZero() {
		return fmt.Errorf("created_at is required")
	}
	if event.Sequence == 0 || event.WorkRevision == 0 {
		return fmt.Errorf("sequence and work_revision are required")
	}
	if event.HandledAt != nil {
		if !validWorkDisposition(event.Disposition) {
			return fmt.Errorf("handled event requires a disposition")
		}
	}
	if event.Disposition != "" && event.HandledAt == nil {
		return fmt.Errorf("disposition requires handled_at")
	}
	if event.Resolution != "" {
		if event.ResolvedBy == "" || event.ResolvedAt == nil {
			return fmt.Errorf("resolved event requires resolved_by and resolved_at")
		}
	}
	if event.DiscardedAt != nil {
		if event.Resolution != EventResolutionDiscard || event.ResolvedAt == nil {
			return fmt.Errorf("discarded event requires discard resolution audit")
		}
	}
	return nil
}

func validateWorkWake(wake *WorkWake) error {
	if wake == nil {
		return nil
	}
	if strings.TrimSpace(wake.Ref) == "" {
		return fmt.Errorf("typed wake requires ref")
	}
	switch wake.Kind {
	case WorkWakeSessionTerminal, WorkWakeCalendarResult, WorkWakeUserInput, WorkWakeNamed:
		if wake.NextAttemptAt != nil {
			return fmt.Errorf("%s wake cannot set next_attempt_at", wake.Kind)
		}
		return nil
	case WorkWakeDueRetry:
		if wake.NextAttemptAt == nil || wake.NextAttemptAt.IsZero() {
			return fmt.Errorf("due_retry wake requires next_attempt_at")
		}
		return nil
	default:
		return fmt.Errorf("invalid typed wake kind %q", wake.Kind)
	}
}

// SessionTerminalWakeRef is the exact canonical producer identity for one
// Session Turn. A Session name alone is deliberately insufficient because it
// can be reused by later provider Turns.
func SessionTerminalWakeRef(sessionID, turnID string) string {
	return "session:" + strings.TrimSpace(sessionID) + ":turn:" + strings.TrimSpace(turnID)
}

func validateWorkWakeProducer(database presentationDatabase, item Work, wake *WorkWake, now time.Time) error {
	if err := validateWorkWake(wake); err != nil {
		return err
	}
	if wake == nil {
		return fmt.Errorf("wait disposition requires a typed wake")
	}
	ref := strings.TrimSpace(wake.Ref)
	switch wake.Kind {
	case WorkWakeUserInput:
		if ref != "brain-thread:"+strings.TrimSpace(item.SourceThreadID) {
			return fmt.Errorf("user_input wake must name the Work source Brain thread")
		}
	case WorkWakeSessionTerminal:
		named := false
		database.eachTurn(func(turn turnMark) {
			if watcher.TurnTerminal(turn.Status) || turn.HostHandling ||
				ref != SessionTerminalWakeRef(turn.SessionID, turn.TurnID) {
				return
			}
			producerIndex := workIndex(database.BrainWork, turn.WorkID)
			named = named || producerIndex >= 0 && database.BrainWork[producerIndex].SourceThreadID == item.SourceThreadID
		})
		if named {
			return nil
		}
		return fmt.Errorf("session_terminal wake does not name a permitted live canonical Session Turn")
	case WorkWakeCalendarResult:
		calendarIDs := strings.SplitN(strings.TrimPrefix(ref, "calendar:"), ":", 2)
		if len(calendarIDs) != 2 || calendarIDs[0] == "" || calendarIDs[1] == "" {
			return fmt.Errorf("calendar_result wake must name an exact Calendar item/run")
		}
		expectedProducerID := calendarWorkID(calendarIDs[0], calendarIDs[1])
		for _, producer := range database.BrainWork {
			if producer.ID != item.ID && producer.Status != WorkDone && producer.Status != WorkCancelled &&
				producer.ID == expectedProducerID && strings.TrimSpace(producer.ContextRef) == ref &&
				producer.SourceThreadID == item.SourceThreadID {
				return nil
			}
		}
		return fmt.Errorf("calendar_result wake does not name a permitted live canonical Calendar producer")
	case WorkWakeDueRetry:
		if !wake.NextAttemptAt.After(now) {
			return fmt.Errorf("due_retry next_attempt_at must be in the future")
		}
	}
	return nil
}

// waitWakeKind is the wake a wait gets when Brain names no producer: the
// person is waited on only when Brain asks them (a question, this update's or
// the standing one); any other wait is Brain's own named condition, which a
// reply on the Work does not end (owner 2026-11-19).
func waitWakeKind(item Work, question *string) WorkWakeKind {
	asked := strings.TrimSpace(item.Question) != ""
	if question != nil {
		asked = strings.TrimSpace(*question) != ""
	}
	if asked {
		return WorkWakeUserInput
	}
	return WorkWakeNamed
}

func workWakeEqual(left, right *WorkWake) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	if left.Kind != right.Kind || strings.TrimSpace(left.Ref) != strings.TrimSpace(right.Ref) {
		return false
	}
	return timesEqual(left.NextAttemptAt, right.NextAttemptAt) && timesEqual(left.Until, right.Until)
}

func timesEqual(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.Equal(*right)
}

func validWorkDisposition(disposition WorkDisposition) bool {
	switch disposition {
	case WorkDispositionContinue, WorkDispositionWait, WorkDispositionComplete, WorkDispositionCancel:
		return true
	default:
		return false
	}
}

func validateWorkSignalState(database presentationDatabase, item Work) error {
	if item.Status == WorkDone || item.Status == WorkCancelled {
		return nil
	}
	// Silent nonterminal Work (created before its first signal, or between
	// the Work row and its appended Event) is legal. What is unrepresentable
	// is dual progress authority: a typed wait beside a live canonical owner
	// or pending owner admission.
	state := reduceWorkProgressState(database, item)
	if state.Owned && state.Waiting {
		return fmt.Errorf("nonterminal Work cannot be simultaneously owned and waiting")
	}
	return nil
}

type workProgressState struct {
	Owned             bool
	Waiting           bool
	Ready             bool
	LiveCanonicalTurn bool
}

func workHasActiveCanonicalAttempt(database presentationDatabase, item Work) bool {
	attemptSessionID := strings.TrimSpace(item.AttemptSessionID)
	if attemptSessionID == "" {
		return false
	}
	turn, found := currentTurnForSession(database, attemptSessionID)
	if !found || turn.WorkID != item.ID || watcher.TurnTerminal(turn.Status) || isHostHandlingTurn(turn) {
		return false
	}
	return true
}

// reduceWorkProgressState derives the three progress predicates independently.
// AttemptSessionID text is not authority: only its current canonical nonterminal
// execution Turn or its exact pending initial submission carries progress. A
// bare Session string has no authority.
func reduceWorkProgressState(database presentationDatabase, item Work) workProgressState {
	if item.Status == WorkDone || item.Status == WorkCancelled {
		return workProgressState{}
	}
	activeAttempt := workHasActiveCanonicalAttempt(database, item)
	hasReview := item.Review != nil
	state := workProgressState{
		Owned:             activeAttempt,
		Waiting:           item.Wake != nil,
		Ready:             hasReview,
		LiveCanonicalTurn: activeAttempt,
	}
	return state
}

func deriveWorkProgressMode(database presentationDatabase, item Work) (WorkProgressMode, error) {
	if item.Status == WorkDone || item.Status == WorkCancelled {
		return "", nil
	}
	state := reduceWorkProgressState(database, item)
	// Attention is orthogonal to exact execution ownership. A live canonical
	// delegated turn may own execution while Brain also owes a stale/blocked
	// review. Only execution ownership and a typed external wait are mutually
	// exclusive; Ready becomes the primary progress mode only when neither is
	// present.
	if state.Owned && state.Waiting || !state.Owned && !state.Waiting && !state.Ready {
		return "", fmt.Errorf(
			"nonterminal Work requires exactly one owned, waiting, or ready progress mode (owned=%t waiting=%t ready=%t)",
			state.Owned,
			state.Waiting,
			state.Ready,
		)
	}
	if state.Owned {
		return WorkProgressOwned, nil
	}
	if state.Waiting {
		return WorkProgressWaiting, nil
	}
	return WorkProgressReady, nil
}

func mustDeriveWorkProgressMode(database presentationDatabase, item Work) WorkProgressMode {
	mode, _ := deriveWorkProgressMode(database, item)
	return mode
}

// workHasReviewObligation reports the canonical review obligation regardless
// of delivery stage. It drives the wire AttentionPending flag only; it never
// gates scheduling. A delivered review awaiting its typed disposition is the
// Host lane's stop gate; worker-side correction admissions stage under that
// exact handling instead of being rejected, and a pending review never gates
// either path.
func workHasReviewObligation(database presentationDatabase, workID string) bool {
	itemIndex := workIndex(database.BrainWork, workID)
	if itemIndex < 0 {
		return false
	}
	return database.BrainWork[itemIndex].Review != nil
}

// workHasDeliveredReview reports whether Work is currently owned by an exact
// delivered review awaiting its typed disposition.
func workHasDeliveredReview(database presentationDatabase, workID string) bool {
	itemIndex := workIndex(database.BrainWork, workID)
	if itemIndex < 0 {
		return false
	}
	return reviewDeliveredAwaitingDisposition(database.BrainWork[itemIndex].Review)
}

// WorkHasDeliveredReview reports whether Work is currently owned by an exact
// delivered review handling. Admission preparation performs the authoritative
// capability check at the lifecycle transaction boundary.
func (s *Store) WorkHasDeliveredReview(workID string) (bool, error) {
	workID = strings.TrimSpace(workID)
	if s == nil || workID == "" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	return workHasDeliveredReview(database, workID), nil
}

func validWorkStatus(status WorkStatus) bool {
	switch status {
	case WorkOpen, WorkRunning, WorkWaiting, WorkNeedsInput, WorkDone, WorkCancelled:
		return true
	default:
		return false
	}
}

func validCompletionPolicy(policy CompletionPolicy) bool {
	return policy == CompletionBounded || policy == CompletionUntilDone
}

// loadPresentationLocked returns a private copy of the committed presentation
// image for the caller to mutate and hand to persistPresentationLocked.
//
// The copy is of the row slices only: its rows share what they point to
// (times, reviews, facts) with the committed image, so a write replaces a
// row's pointer or slice to change it and never writes through one. Copying
// every row's pointees on every write was most of a write's garbage on a
// long-lived Brain; the commit's diff then finds the untouched rows by their
// bytes. The Store's tests check every write keeps to this (presentationAliasCheck).
//
// It names the Works the caller writes to: one that rests is read back first
// (resting.go). A caller that learns of a Work later calls whole on its copy.
func (s *Store) loadPresentationLocked(workIDs ...string) (presentationDatabase, error) {
	s.checkPresentationAliasLocked()
	if presentationAliasCheck {
		s.aliasSnapshot, s.aliasSnapshotSet = clonePresentationDatabase(s.presentation), true
	}
	database := shallowClonePresentation(s.presentation)
	database.store = s
	for _, id := range workIDs {
		if err := database.whole(id); err != nil {
			return presentationDatabase{}, err
		}
	}
	return database, nil
}

// shallowClonePresentation copies the row slices of database; the rows share
// their pointees with it.
func shallowClonePresentation(database presentationDatabase) presentationDatabase {
	clone := database
	clone.currentTurns, clone.syncIndex = nil, nil
	if database.HostForegroundTurn != nil {
		foreground := *database.HostForegroundTurn
		clone.HostForegroundTurn = &foreground
	}
	clone.BrainInputAdmissions = append([]BrainInputAdmission(nil), database.BrainInputAdmissions...)
	clone.BrainWork = append([]Work(nil), database.BrainWork...)
	clone.BrainWorkEvents = append([]WorkEvent(nil), database.BrainWorkEvents...)
	clone.BrainTurns = append([]TurnRecord(nil), database.BrainTurns...)
	return clone
}

// presentationAliasCheck makes every load and persist prove that no write
// changed the committed image through a pointer or slice its copy shares with
// it. Tests set it; it costs a deep copy per write.
var presentationAliasCheck bool

func (s *Store) checkPresentationAliasLocked() {
	if !presentationAliasCheck || !s.aliasSnapshotSet {
		return
	}
	// Both sides are deep copies, so they agree on nil against empty.
	now := clonePresentationDatabase(s.presentation)
	if !reflect.DeepEqual(s.aliasSnapshot, now) {
		panic("brain: a write changed the committed presentation image in place, through a pointer or slice its copy shares: " + firstPresentationDifference(s.aliasSnapshot, now))
	}
}

// readPresentationLocked is the committed presentation image itself, for a
// reader that only looks. Copying it whole for every read cost a few ms and
// tens of MB of garbage on a Brain with thousands of Works and Turns, and the
// daemon reads it several times a second. A committed image is never changed
// in place (persistPresentationLocked replaces it), so a reader that holds
// s.mu may read it; it must not change it, and must copy whatever it returns
// that points into it.
func (s *Store) readPresentationLocked() presentationDatabase {
	return s.presentation
}

// cloneWorks copies Work with the pointers and slices they own.
func cloneWorks(items []Work) []Work {
	out := append([]Work(nil), items...)
	for index := range out {
		out[index].Wake = cloneWorkWake(items[index].Wake)
		out[index].Review = cloneWorkReview(items[index].Review)
		out[index].Choices = append([]string(nil), items[index].Choices...)
		out[index].QuestionAt = cloneTimePointer(items[index].QuestionAt)
		out[index].SnoozedUntil = cloneTimePointer(items[index].SnoozedUntil)
		out[index].Progress = cloneWorkProgress(items[index].Progress)
		out[index].Shown = cloneWorkShown(items[index].Shown)
		out[index].Kept = cloneWorkKept(items[index].Kept)
		out[index].Unowned = cloneWorkUnowned(items[index].Unowned)
		out[index].Acceptance = cloneWorkAcceptance(items[index].Acceptance)
	}
	return out
}

// cloneWork copies one Work with the pointers and slices it owns.
func cloneWork(item Work) Work {
	return cloneWorks([]Work{item})[0]
}

// cloneBrainInputAdmission copies an admission with the times it points to.
func cloneBrainInputAdmission(admission BrainInputAdmission) BrainInputAdmission {
	admission.AcceptedAt = cloneTimePointer(admission.AcceptedAt)
	admission.SettledAt = cloneTimePointer(admission.SettledAt)
	return admission
}

// cloneWorkEvent copies a Work event with the times it points to.
func cloneWorkEvent(event WorkEvent) WorkEvent {
	event.HandledAt = cloneTimePointer(event.HandledAt)
	event.ResolvedAt = cloneTimePointer(event.ResolvedAt)
	event.DiscardedAt = cloneTimePointer(event.DiscardedAt)
	return event
}

func clonePresentationDatabase(database presentationDatabase) presentationDatabase {
	clone := database
	clone.currentTurns = nil
	clone.syncIndex = nil
	clone.store, clone.base = nil, nil
	clone.BrainInputAdmissions = append([]BrainInputAdmission(nil), database.BrainInputAdmissions...)
	for index := range clone.BrainInputAdmissions {
		clone.BrainInputAdmissions[index].AcceptedAt = cloneTimePointer(database.BrainInputAdmissions[index].AcceptedAt)
		clone.BrainInputAdmissions[index].SettledAt = cloneTimePointer(database.BrainInputAdmissions[index].SettledAt)
	}
	if database.HostForegroundTurn != nil {
		foreground := *database.HostForegroundTurn
		clone.HostForegroundTurn = &foreground
	}
	clone.BrainWork = cloneWorks(database.BrainWork)
	clone.BrainWorkEvents = append([]WorkEvent(nil), database.BrainWorkEvents...)
	for index := range clone.BrainWorkEvents {
		event := &clone.BrainWorkEvents[index]
		source := database.BrainWorkEvents[index]
		event.HandledAt = cloneTimePointer(source.HandledAt)
		event.ResolvedAt = cloneTimePointer(source.ResolvedAt)
		event.DiscardedAt = cloneTimePointer(source.DiscardedAt)
	}
	clone.BrainTurns = append([]TurnRecord(nil), database.BrainTurns...)
	for index := range clone.BrainTurns {
		turn := &clone.BrainTurns[index]
		source := database.BrainTurns[index]
		turn.SettledAt = cloneTimePointer(source.SettledAt)
		turn.Facts = append([]TurnFactRecord(nil), source.Facts...)
		turn.Hints = append([]watcher.TurnHint(nil), source.Hints...)
	}
	return clone
}

func cloneTimePointer(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	clone := *value
	return &clone
}

// persistPresentationLocked commits database, which the caller derived from
// loadPresentationLocked, as the new presentation image. Only rows that differ
// from the committed image are written, in one transaction.
func (s *Store) persistPresentationLocked(database presentationDatabase) error {
	prev := s.presentation
	if database.base != nil {
		prev = *database.base
	}
	database.currentTurns, database.syncIndex, database.store, database.base = nil, nil, nil, nil
	database.SchemaVersion = presentationSchemaVersion
	if database.BrainInputAdmissions == nil {
		database.BrainInputAdmissions = []BrainInputAdmission{}
	}
	if database.BrainWork == nil {
		database.BrainWork = []Work{}
	}
	if database.BrainWorkEvents == nil {
		database.BrainWorkEvents = []WorkEvent{}
	}
	if database.BrainTurns == nil {
		database.BrainTurns = []TurnRecord{}
	}
	s.checkPresentationAliasLocked()
	sortPresentation(&database)
	if err := validatePresentationDatabase(database); err != nil {
		return err
	}
	if s.presentationFault != nil {
		if err := s.presentationFault(); err != nil {
			return err
		}
	}
	committed, err := commitPresentation(s.db, s.presentationGen, prev, database)
	if err != nil {
		if errors.Is(err, errConcurrentWriter) {
			// Another process moved the database; whatever this Store holds is
			// stale. Fail the command and resume from what is durable.
			if image, generation, readErr := readLiveImage(s.db, s.nowUTC()); readErr == nil {
				s.presentation, s.presentationGen = image, generation
				s.aliasSnapshotSet = false
				s.presentationSeq++
				s.turnCache = turnReadCache{}
				s.rev.Add(1)
			}
		}
		return err
	}
	if !sameTable(s.presentation.BrainTurns, committed.BrainTurns) {
		s.turnCache = turnReadCache{}
	}
	s.presentation = committed
	s.aliasSnapshotSet = false
	s.presentationSeq++
	s.presentationGen++
	s.rev.Add(1)
	if restAtOnce {
		s.restWorksLocked(s.nowUTC())
	}
	return nil
}

func (s *Store) nowUTC() time.Time {
	if s != nil && s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

func normalizeWorkForCreate(item Work, now time.Time) (Work, error) {
	item.ID = strings.TrimSpace(item.ID)
	if item.ID == "" {
		item.ID = uuid.NewString()
	}
	item.Title = strings.TrimSpace(item.Title)
	item.Objective = strings.TrimSpace(item.Objective)
	// Ownership is admitted only by Lifecycle.AdmitTurn. Caller-provided owner
	// fields are caller input and never enter the canonical projection.
	item.AttemptSessionID = ""
	item.AttemptDelegated = false
	item.SourceThreadID = strings.TrimSpace(item.SourceThreadID)
	item.DoneCriteriaRef = strings.TrimSpace(item.DoneCriteriaRef)
	item.NextAction = strings.TrimSpace(item.NextAction)
	item.WaitFor = strings.TrimSpace(item.WaitFor)
	item.Wake = cloneWorkWake(item.Wake)
	item.ContextRef = strings.TrimSpace(item.ContextRef)
	// Definition creates an unowned aggregate. All lifecycle status changes,
	// including the first running state, are projections of Lifecycle commands.
	item.Status = WorkOpen
	if item.CompletionPolicy == "" {
		item.CompletionPolicy = CompletionBounded
	}
	item.CreatedAt = now
	item.UpdatedAt = now
	item.Revision = 1
	item.TerminalRevision = 0
	if err := validateWork(item); err != nil {
		return Work{}, err
	}
	return item, nil
}

func (s *Store) resolveSourceThreadID(item Work) (Work, error) {
	item.SourceThreadID = strings.TrimSpace(item.SourceThreadID)
	if item.SourceThreadID != "" {
		return item, nil
	}
	threadID, err := s.ChatThreadID()
	if err != nil {
		return Work{}, err
	}
	item.SourceThreadID = strings.TrimSpace(threadID)
	if item.SourceThreadID == "" {
		return Work{}, fmt.Errorf("source_thread_id is required")
	}
	return item, nil
}

func (s *Store) CreateWork(item Work) (Work, error) {
	now := s.nowUTC()
	var err error
	item, err = s.resolveSourceThreadID(item)
	if err != nil {
		return Work{}, err
	}
	item, err = normalizeWorkForCreate(item, now)
	if err != nil {
		return Work{}, err
	}
	s.mu.Lock()
	database, err := s.loadPresentationLocked()
	if err == nil {
		for _, current := range database.BrainWork {
			if current.ID == item.ID {
				err = ErrWorkConflict
				break
			}
		}
	}
	if err == nil {
		// Canonical aggregate first: the engine is the only writer of
		// delegated-Work lifecycle state. The lifecycle row is a derived
		// read model refreshed from engine state.
		if err = s.fsmDefine(item); err == nil {
			database.BrainWork = append(database.BrainWork, item)
			err = s.persistPresentationLocked(database)
		}
	}
	s.mu.Unlock()
	if err != nil {
		return Work{}, err
	}
	s.broadcastWorkChange(item.ID)
	return item, nil
}

// EnsureWork creates the deterministic Work once and returns the existing row
// on duplicate calls. The caller must use stable IDs for external occurrences.
func (s *Store) EnsureWork(item Work) (Work, bool, error) {
	if strings.TrimSpace(item.ID) == "" {
		return Work{}, false, fmt.Errorf("deterministic work_id is required")
	}
	now := s.nowUTC()
	var err error
	item, err = s.resolveSourceThreadID(item)
	if err != nil {
		return Work{}, false, err
	}
	item, err = normalizeWorkForCreate(item, now)
	if err != nil {
		return Work{}, false, err
	}
	s.mu.Lock()
	database, err := s.loadPresentationLocked()
	if err == nil {
		for _, current := range database.BrainWork {
			if current.ID == item.ID {
				s.mu.Unlock()
				return current, false, nil
			}
		}
		if err = s.fsmDefine(item); err == nil {
			database.BrainWork = append(database.BrainWork, item)
			err = s.persistPresentationLocked(database)
		}
	}
	s.mu.Unlock()
	if err != nil {
		return Work{}, false, err
	}
	s.broadcastWorkChange(item.ID)
	return item, true, nil
}

func (s *Store) Work(id string) (Work, error) {
	id = strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	for _, item := range database.BrainWork {
		if item.ID == id {
			return cloneWork(item), nil
		}
	}
	return Work{}, ErrWorkNotFound
}

func (s *Store) ListWork() ([]Work, error) {
	return s.listWork(s.committedWorks()), nil
}

// ListOpenWork is ListWork without the Works that ended: a hundred of
// thousands on a long-lived Brain, so a pass over open Work copies only those.
func (s *Store) ListOpenWork() ([]Work, error) {
	var open []Work
	for _, item := range s.committedWorks() {
		if item.Status != WorkDone && item.Status != WorkCancelled {
			open = append(open, item)
		}
	}
	return s.listWork(open), nil
}

// committedWorks are the Works of the committed image: only to look at, and
// never changed in place, so they may be read after the lock is let go.
func (s *Store) committedWorks() []Work {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readPresentationLocked().BrainWork
}

// listWork copies items, most recently updated first.
func (s *Store) listWork(items []Work) []Work {
	out := cloneWorks(items)
	sort.SliceStable(out, func(left, right int) bool {
		if out[left].UpdatedAt.Equal(out[right].UpdatedAt) {
			return out[left].ID < out[right].ID
		}
		return out[left].UpdatedAt.After(out[right].UpdatedAt)
	})
	return out
}

func (s *Store) UpdateWork(id string, update WorkUpdate) (Work, error) {
	id = strings.TrimSpace(id)
	s.mu.Lock()
	database, err := s.loadPresentationLocked(id)
	var item Work
	if err == nil {
		index := workIndex(database.BrainWork, id)
		if index < 0 {
			err = ErrWorkNotFound
		} else {
			now := s.nowUTC()
			item, err = s.applyWorkUpdateViaFSMLocked(&database, index, update, now)
			if err == nil {
				err = s.persistPresentationLocked(database)
			}
		}
	}
	s.mu.Unlock()
	if err != nil {
		return Work{}, err
	}
	s.broadcastWorkChange(item.ID)
	return item, nil
}

// applyWorkUpdateViaFSMLocked routes operator updates through the canonical
// engine. Lifecycle fields (status/owner/wait) are engine commands; prose
// fields are amendments. Hand-set owners are unrepresentable: ownership is
// admitted only through canonical turn admission.
func (s *Store) applyWorkUpdateViaFSMLocked(database *presentationDatabase, index int, update WorkUpdate, now time.Time) (Work, error) {
	item := database.BrainWork[index]
	if item.Status == WorkDone || item.Status == WorkCancelled {
		if update.Status != nil && *update.Status != item.Status {
			return Work{}, fmt.Errorf("%w: terminal Work cannot be reopened", ErrWorkConflict)
		}
	}
	if update.AttemptSessionID != nil && strings.TrimSpace(*update.AttemptSessionID) != "" {
		return Work{}, fmt.Errorf("%w: Attempt Sessions cannot be assigned by Work update; use canonical turn admission", ErrWorkConflict)
	}
	if update.Status != nil && *update.Status != WorkDone && *update.Status != WorkCancelled && *update.Status != WorkWaiting {
		return Work{}, fmt.Errorf("%w: status %q is derived", ErrWorkConflict, *update.Status)
	}

	// Persist a terminal decision and its prose in one canonical transaction.
	title, objective, dcr, nextAction := update.Title, update.Objective, update.DoneCriteriaRef, update.NextAction
	terminalUpdate := update.Status != nil && (*update.Status == WorkDone || *update.Status == WorkCancelled)
	if terminalUpdate && item.Status != *update.Status {
		if err := s.refuseStandingClose(item.ID, "status "+string(*update.Status)); err != nil {
			return Work{}, err
		}
	}
	if title != nil || objective != nil || dcr != nil || nextAction != nil || update.CompletionPolicy != nil || terminalUpdate {
		in := lifecycle.AmendedPayload{Title: title, Objective: objective, DoneCriteriaRef: dcr, NextAction: nextAction}
		if terminalUpdate {
			status := lifecycle.StatusDone
			if *update.Status == WorkCancelled {
				status = lifecycle.StatusCancelled
			}
			in.Status = &status
		}
		if update.CompletionPolicy != nil {
			policy := lifecycle.Policy(*update.CompletionPolicy)
			in.Policy = &policy
		}
		if _, err := s.fsm.Amend(lifecycle.WorkID(item.ID), 0, in); err != nil {
			return Work{}, err
		}
	}
	// An empty wait-for on its own ends the wait: wait_for is the wake's
	// projection, so clearing the text clears the wake it names.
	if update.Status == nil && update.Wake == nil && update.WaitFor != nil && strings.TrimSpace(*update.WaitFor) == "" {
		var noWake *WorkWake
		update.Wake = &noWake
	}
	// Asking the person is always allowed (Brain, 11-19 23:58): while a Worker's
	// Attempt still holds the Work (a Worker blocked on the person), the
	// question goes on the card and the Attempt stays; the Work is not parked
	// under it, since only the Attempt's end can hand it back.
	if update.Status != nil && *update.Status == WorkWaiting && update.Wake == nil &&
		update.Question != nil && strings.TrimSpace(*update.Question) != "" {
		st, err := s.fsmState(item.ID)
		if err != nil {
			return Work{}, err
		}
		if st.Attempt != nil {
			update.Status = nil
		}
	}
	// Status transitions.
	if update.Status != nil && !terminalUpdate {
		switch *update.Status {
		case WorkWaiting:
			var wake *WorkWake
			if update.Wake != nil {
				wake = cloneWorkWake(*update.Wake)
			}
			waitFor := ""
			if update.WaitFor != nil {
				waitFor = *update.WaitFor
			}
			if wake == nil {
				wake = &WorkWake{Kind: waitWakeKind(item, update.Question), Ref: firstNonEmpty(waitFor, "operator:"+item.ID)}
			}
			wake, err := withWaitEnd(wake, update.WaitUntil, now)
			if err != nil {
				return Work{}, err
			}
			if _, err := s.fsm.SetWaitUntil(lifecycle.WorkID(item.ID), lifecycle.WakeKind(wake.Kind), wake.Ref, wake.Until); err != nil {
				return Work{}, err
			}
		default:
			return Work{}, fmt.Errorf("%w: status %q is derived; only done/cancelled/waiting are operator-settable", ErrWorkConflict, string(*update.Status))
		}
	} else if !terminalUpdate && update.Wake != nil && *update.Wake != nil {
		wake, err := withWaitEnd(cloneWorkWake(*update.Wake), update.WaitUntil, now)
		if err != nil {
			return Work{}, err
		}
		if _, err := s.fsm.SetWaitUntil(lifecycle.WorkID(item.ID), lifecycle.WakeKind(wake.Kind), wake.Ref, wake.Until); err != nil {
			return Work{}, err
		}
	} else if !terminalUpdate && update.WaitUntil != nil {
		// -until alone moves the end of the standing named wait.
		st, err := s.fsmState(item.ID)
		if err != nil {
			return Work{}, err
		}
		if st.Wake == nil || st.Wake.Kind != lifecycle.WakeNamed {
			return Work{}, fmt.Errorf("%w: -until needs a named wait (-status waiting -wait-for \"<what>\")", ErrWorkConflict)
		}
		wake, err := withWaitEnd(&WorkWake{Kind: WorkWakeNamed, Ref: st.Wake.Ref}, update.WaitUntil, now)
		if err != nil {
			return Work{}, err
		}
		if _, err := s.fsm.SetWaitUntil(lifecycle.WorkID(item.ID), st.Wake.Kind, st.Wake.Ref, wake.Until); err != nil {
			return Work{}, err
		}
	} else if !terminalUpdate && update.Wake != nil && *update.Wake == nil {
		st, err := s.fsmState(item.ID)
		if err != nil {
			return Work{}, err
		}
		if st.Wake != nil {
			if _, err := s.fsm.ClearWait(lifecycle.WorkID(item.ID), st.Wake.Kind, st.Wake.Ref, "operator"); err != nil {
				return Work{}, err
			}
		}
	}

	if err := s.fsmSyncWorkLocked(database, item.ID, now); err != nil {
		return Work{}, err
	}
	updated := database.BrainWork[index]
	// ContextRef remains presentation metadata on the read model.
	if update.ContextRef != nil {
		updated.ContextRef = *update.ContextRef
		database.BrainWork[index] = updated
	}
	if update.Question != nil || update.Choices != nil || update.Recommended != nil {
		choices, recommended := update.Choices, update.Recommended
		if update.Question != nil && choices == nil {
			// A new question never inherits the last one's answers.
			choices = &[]string{}
		}
		if (update.Question != nil || update.Choices != nil) && recommended == nil {
			recommended = new(string)
		}
		updated = applyWorkQuestion(updated, update.Question, choices, recommended, now)
		database.BrainWork[index] = updated
	}
	return updated, nil
}

// CloseWork terminalizes one exact current Work revision without routing an
// artificial reconciliation turn through the Host. A live Host claim remains
// the one fail-closed boundary. Pending delegated provider submissions are
// subordinate to the explicit
// actor/revision decision: they are retired atomically so late evidence can
// never revive the Work. The terminal update, Attention settlement, retirement,
// Session finalization obligations, and audit Event share one replacement.
func (s *Store) CloseWork(request WorkCloseRequest) (Work, error) {
	request.WorkID = strings.TrimSpace(request.WorkID)
	request.Actor = strings.TrimSpace(request.Actor)
	request.Reason = strings.TrimSpace(request.Reason)
	if request.WorkID == "" || request.ExpectedRevision == 0 || request.Actor == "" || request.Reason == "" ||
		(request.Status != WorkDone && request.Status != WorkCancelled) {
		return Work{}, fmt.Errorf("work_id, expected_work_revision, terminal status, actor, and reason are required")
	}
	if err := s.refuseStandingClose(request.WorkID, "closing it"); err != nil {
		return Work{}, err
	}

	now := s.nowUTC()
	s.mu.Lock()
	database, err := s.loadPresentationLocked(request.WorkID)
	if err != nil {
		s.mu.Unlock()
		return Work{}, err
	}
	itemIndex := workIndex(database.BrainWork, request.WorkID)
	if itemIndex < 0 {
		s.mu.Unlock()
		return Work{}, ErrWorkNotFound
	}
	item := database.BrainWork[itemIndex]
	if item.Revision != request.ExpectedRevision {
		s.mu.Unlock()
		return Work{}, ErrWorkRevisionConflict
	}
	if item.Status == WorkDone || item.Status == WorkCancelled {
		s.mu.Unlock()
		return Work{}, fmt.Errorf("%w: Work %s is already terminal", ErrWorkCloseConflict, item.ID)
	}
	endsHandling := false
	if eventID, owned := activeHostLaneEvent(database, item.ID); owned {
		if !request.FromHostHandling || !reviewDeliveredAwaitingDisposition(item.Review) {
			s.mu.Unlock()
			return Work{}, fmt.Errorf("%w: Event %s still owns the Host lane", ErrWorkCloseConflict, eventID)
		}
		endsHandling = true
	}
	// Snapshot any projected review event before canonical close: the engine
	// clears it, and the audit row below still needs its settlement marking.
	reviewBeforeClose := item.Review
	// Canonical terminalization: the engine is the only writer of Work status.
	// The operator CAS above already pinned the exact projected revision, so
	// the engine command carries no second revision pin (the projected
	// revision and the canonical event count are different sequences).
	var fsmErr error
	if endsHandling {
		disposition := lifecycle.DispositionComplete
		if request.Status == WorkCancelled {
			disposition = lifecycle.DispositionCancel
		}
		fsmErr = s.fsmResolveReview(item.ID, disposition, nil)
	} else if request.Status == WorkDone {
		_, fsmErr = s.fsm.Complete(lifecycle.WorkID(item.ID), 0, request.Actor, request.Reason)
	} else {
		_, fsmErr = s.fsm.Cancel(lifecycle.WorkID(item.ID), 0, request.Actor, request.Reason)
	}
	if fsmErr != nil {
		s.mu.Unlock()
		return Work{}, fmt.Errorf("%w: canonical close rejected: %v", ErrWorkCloseConflict, fsmErr)
	}
	if err := s.fsmSyncWorkLocked(&database, item.ID, now); err != nil {
		s.mu.Unlock()
		return Work{}, err
	}
	item = database.BrainWork[itemIndex]
	settledAt := now.UTC()
	terminalDisposition := WorkDispositionCancel
	if request.Status == WorkDone {
		terminalDisposition = WorkDispositionComplete
	}
	// The operator's exact Work revision supplies the terminal disposition for
	// the review event (ended or undelivered) and the canonical review
	// obligation is cleared atomically (row 15).
	if review := reviewBeforeClose; review != nil {
		eventIndex := workEventIndex(database.BrainWorkEvents, review.EventID)
		if eventIndex >= 0 {
			event := &database.BrainWorkEvents[eventIndex]
			if event.HandledAt == nil && event.DiscardedAt == nil && event.Resolution == "" {
				event.HandledAt = &settledAt
				event.Disposition = terminalDisposition
				event.DispositionSummary = request.Reason
			} else if endsHandling && event.DispositionSummary == "" {
				// The engine settled the handling; the reason is its summary.
				event.DispositionSummary = request.Reason
			}
		}
	}
	audit := WorkEvent{
		ID: uuid.NewString(), WorkID: item.ID, Kind: "brain.work_closed",
		DedupeKey:  fmt.Sprintf("brain:work-close:%s:%d", request.Status, item.Revision),
		SourceName: request.Actor, Summary: request.Reason, Actionable: false, CreatedAt: now,
	}
	if _, err := appendWorkEventLocked(&database, itemIndex, audit, false); err != nil {
		s.mu.Unlock()
		return Work{}, err
	}
	if err := s.persistPresentationLocked(database); err != nil {
		s.mu.Unlock()
		return Work{}, err
	}
	item = database.BrainWork[itemIndex]
	s.mu.Unlock()
	s.broadcastWorkChange(item.ID)
	return item, nil
}

// activeHostLaneEvent identifies the sole fail-closed boundary shared by
// operator closure and internal Work updates. Once a review lease is in
// flight, neither a metadata producer nor an operator may advance the Work
// revision until the exact Host capability is consumed and disposed (or the
// ended handling is explicitly recovered).
func activeHostLaneEvent(database presentationDatabase, workID string) (string, bool) {
	itemIndex := workIndex(database.BrainWork, workID)
	if itemIndex < 0 {
		return "", false
	}
	review := database.BrainWork[itemIndex].Review
	if review == nil || review.Lease == nil {
		return "", false
	}
	if review.Lease.HandlingEndedAt == nil {
		return review.EventID, true
	}
	return "", false
}

func workHostLaneOwned(database presentationDatabase, workID string) bool {
	_, owned := activeHostLaneEvent(database, workID)
	return owned
}

func workIndex(items []Work, id string) int {
	for index := range items {
		if items[index].ID == id {
			return index
		}
	}
	return -1
}

func (s *Store) WorkByAttemptSession(sessionID string) (Work, bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	for _, item := range database.BrainWork {
		if item.AttemptSessionID == sessionID && item.Status != WorkDone && item.Status != WorkCancelled {
			return cloneWork(item), true, nil
		}
	}
	// A canonical attention transition relinquishes progress ownership but
	// retains the exact Turn as lifecycle/finalization evidence. Preserve this
	// lookup contract for callers reconciling that Session without restoring
	// AttemptSessionID or treating it as a second progress owner.
	if turn, found := currentTurnForSession(database, sessionID); found {
		if index := workIndex(database.BrainWork, turn.WorkID); index >= 0 {
			item := database.BrainWork[index]
			state := reduceWorkProgressState(database, item)
			if strings.TrimSpace(item.AttemptSessionID) == "" &&
				item.Status != WorkDone && item.Status != WorkCancelled &&
				(state.Ready || state.Waiting) {
				return cloneWork(item), true, nil
			}
		}
	}
	return Work{}, false, nil
}

func (s *Store) WorkByContextRef(contextRef string) (Work, bool, error) {
	contextRef = strings.TrimSpace(contextRef)
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	for _, item := range database.BrainWork {
		if item.ContextRef == contextRef {
			return cloneWork(item), true, nil
		}
	}
	return Work{}, false, nil
}

func normalizeBrainInputAdmission(admission BrainInputAdmission, now time.Time) (BrainInputAdmission, error) {
	admission.RequestID = strings.TrimSpace(admission.RequestID)
	admission.ThreadID = strings.TrimSpace(admission.ThreadID)
	admission.HostSessionID = strings.TrimSpace(admission.HostSessionID)
	admission.HostGeneration = strings.TrimSpace(admission.HostGeneration)
	admission.HostTurnID = strings.TrimSpace(admission.HostTurnID)
	admission.ProviderActivityID = strings.TrimSpace(admission.ProviderActivityID)
	if admission.HostGeneration != "" && admission.HostTurnID == "" {
		admission.HostTurnID = admission.HostSessionID + ":foreground:" + uuid.NewString()
	}
	admission.SessionID = strings.TrimSpace(admission.SessionID)
	admission.DisplayBody = strings.TrimSpace(admission.DisplayBody)
	admission.BodySHA256 = AdmissionDigest(admission.DisplayBody)
	admission.State = BrainInputAdmissionPending
	admission.AcceptedAt = nil
	admission.SettledAt = nil
	if admission.CreatedAt.IsZero() {
		admission.CreatedAt = now.UTC()
	} else {
		admission.CreatedAt = admission.CreatedAt.UTC()
	}
	if err := validateBrainInputAdmissions([]BrainInputAdmission{admission}); err != nil {
		return BrainInputAdmission{}, err
	}
	return admission, nil
}

func brainInputAdmissionIndex(admissions []BrainInputAdmission, requestID, threadID string) int {
	requestID = strings.TrimSpace(requestID)
	threadID = strings.TrimSpace(threadID)
	for index := range admissions {
		if admissions[index].RequestID == requestID && admissions[index].ThreadID == threadID {
			return index
		}
	}
	return -1
}

func sameBrainInputAdmission(left, right BrainInputAdmission) bool {
	return left.RequestID == right.RequestID && left.ThreadID == right.ThreadID &&
		left.HostSessionID == right.HostSessionID && left.SessionID == right.SessionID &&
		left.HostGeneration == right.HostGeneration && left.DisplayBody == right.DisplayBody &&
		left.BodySHA256 == right.BodySHA256
}

func samePersistedBrainInputAdmission(left, right BrainInputAdmission) bool {
	if !sameBrainInputAdmission(left, right) || left.HostTurnID != right.HostTurnID ||
		left.ProviderActivityID != right.ProviderActivityID || left.State != right.State ||
		!left.CreatedAt.Equal(right.CreatedAt) {
		return false
	}
	if (left.AcceptedAt == nil) != (right.AcceptedAt == nil) ||
		(left.SettledAt == nil) != (right.SettledAt == nil) {
		return false
	}
	if left.AcceptedAt != nil && !left.AcceptedAt.Equal(*right.AcceptedAt) {
		return false
	}
	return left.SettledAt == nil || left.SettledAt.Equal(*right.SettledAt)
}

func samePreparedBrainInputAdmission(left, right BrainInputAdmission) bool {
	return sameBrainInputAdmission(left, right) && left.HostTurnID == right.HostTurnID &&
		left.CreatedAt.Equal(right.CreatedAt)
}

// brainInputAdmissionOwnerOnOtherThread finds the admission that already owns
// candidate's request id on another thread. Only a Pending, Accepted or
// Uncertain row owns it: a NotSubmitted one provably never reached the
// provider. The Accepted row that projected the input wins, then the earliest.
// The same id carrying a different input fails closed.
func brainInputAdmissionOwnerOnOtherThread(admissions []BrainInputAdmission, candidate BrainInputAdmission) (BrainInputAdmission, bool, error) {
	var owner BrainInputAdmission
	found := false
	for _, existing := range admissions {
		if existing.RequestID != candidate.RequestID || existing.ThreadID == candidate.ThreadID ||
			existing.State == BrainInputAdmissionNotSubmitted {
			continue
		}
		if existing.DisplayBody != candidate.DisplayBody || existing.BodySHA256 != candidate.BodySHA256 {
			return BrainInputAdmission{}, false, fmt.Errorf("Brain input admission identity belongs to different input")
		}
		better := !found
		if found {
			ownerAccepted, existingAccepted := owner.State == BrainInputAdmissionAccepted, existing.State == BrainInputAdmissionAccepted
			better = (existingAccepted && !ownerAccepted) ||
				(existingAccepted == ownerAccepted && existing.CreatedAt.Before(owner.CreatedAt))
		}
		if better {
			owner, found = existing, true
		}
	}
	return owner, found, nil
}

// PrepareBrainInputAdmission persists the exact no-replay intent before the
// provider mutation boundary. Duplicate request/thread identities are returned
// without another write and must never cause another provider submission.
//
// One exception is the retry contract: an admission durably settled as
// NotSubmitted (the provider provably never mutated) is the same logical input
// retried. It is re-armed in place (same request id, same payload identity)
// with the caller's current host generation so the retry may cross the
// mutation boundary again. Accepted and Uncertain are monotonic and are never
// re-armed; a different payload with the same identity still fails closed.
func (s *Store) PrepareBrainInputAdmission(candidate BrainInputAdmission) (BrainInputAdmission, bool, error) {
	prepared, created, err := s.prepareBrainInputAdmission(candidate)
	if err == nil && created && personAdmission(prepared) {
		s.personSpoke.Store(true)
		s.tellPersonAsk()
		if offers := s.offers(); offers != nil && !strings.HasPrefix(prepared.RequestID, emojiReceipt) {
			offers.PersonSpoke()
		}
	}
	return prepared, created, err
}

func (s *Store) prepareBrainInputAdmission(candidate BrainInputAdmission) (BrainInputAdmission, bool, error) {
	var err error
	candidate, err = normalizeBrainInputAdmission(candidate, s.nowUTC())
	if err != nil {
		return BrainInputAdmission{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		return BrainInputAdmission{}, false, err
	}
	if index := brainInputAdmissionIndex(database.BrainInputAdmissions, candidate.RequestID, candidate.ThreadID); index >= 0 {
		existing := database.BrainInputAdmissions[index]
		samePayload := existing.RequestID == candidate.RequestID && existing.ThreadID == candidate.ThreadID &&
			existing.HostSessionID == candidate.HostSessionID && existing.SessionID == candidate.SessionID &&
			existing.DisplayBody == candidate.DisplayBody && existing.BodySHA256 == candidate.BodySHA256
		if !samePayload {
			return BrainInputAdmission{}, false, fmt.Errorf("Brain input admission identity belongs to different input")
		}
		if existing.State == BrainInputAdmissionNotSubmitted {
			// Re-arm the exact never-mutated intent. Host generation/turn are
			// ambient session identity, not payload identity: the retry adopts
			// the caller's current generation so a replaced host pane does not
			// permanently strand the same logical input.
			rearmed := existing
			rearmed.State = BrainInputAdmissionPending
			rearmed.SettledAt = nil
			rearmed.HostGeneration = candidate.HostGeneration
			rearmed.HostTurnID = candidate.HostTurnID
			if candidate.HostGeneration != "" {
				if active := database.HostForegroundTurn; active != nil &&
					active.HostSessionID == candidate.HostSessionID && active.HostGeneration == candidate.HostGeneration {
					rearmed.HostTurnID = active.HostTurnID
				}
			}
			database.BrainInputAdmissions[index] = rearmed
			if err := s.persistPresentationLocked(database); err != nil {
				return BrainInputAdmission{}, false, err
			}
			return rearmed, true, nil
		}
		return existing, false, nil
	}
	// A receipt names one input, whichever conversation is current when it
	// arrives. The same input delivered again after the thread changed is the
	// original admission, not a second provider submission.
	if owner, found, err := brainInputAdmissionOwnerOnOtherThread(database.BrainInputAdmissions, candidate); err != nil {
		return BrainInputAdmission{}, false, err
	} else if found {
		return owner, false, nil
	}
	if candidate.HostGeneration != "" {
		if active := database.HostForegroundTurn; active != nil &&
			active.HostSessionID == candidate.HostSessionID && active.HostGeneration == candidate.HostGeneration {
			candidate.HostTurnID = active.HostTurnID
		} else {
			candidate.HostTurnID = candidate.HostSessionID + ":foreground:" + uuid.NewString()
		}
	}
	database.BrainInputAdmissions = append(database.BrainInputAdmissions, candidate)
	if err := s.persistPresentationLocked(database); err != nil {
		return BrainInputAdmission{}, false, err
	}
	return candidate, true, nil
}

// AcceptBrainInputAdmission commits provider acceptance and all matching
// user_input Attentions in one lifecycle replacement. If an older direct
// caller has no prepared row, the accepted row is still created atomically
// with its Attentions; the live server always prepares before mutation.
func (s *Store) AcceptBrainInputAdmission(candidate BrainInputAdmission) (BrainInputAdmission, []WorkEvent, bool, error) {
	now := s.nowUTC()
	var err error
	candidate, err = normalizeBrainInputAdmission(candidate, now)
	if err != nil {
		return BrainInputAdmission{}, nil, false, err
	}
	s.mu.Lock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		s.mu.Unlock()
		return BrainInputAdmission{}, nil, false, err
	}
	index := brainInputAdmissionIndex(database.BrainInputAdmissions, candidate.RequestID, candidate.ThreadID)
	if index < 0 {
		database.BrainInputAdmissions = append(database.BrainInputAdmissions, candidate)
		index = len(database.BrainInputAdmissions) - 1
	} else if !sameBrainInputAdmission(database.BrainInputAdmissions[index], candidate) {
		s.mu.Unlock()
		return BrainInputAdmission{}, nil, false, fmt.Errorf("Brain input admission identity belongs to different input")
	} else if database.BrainInputAdmissions[index].State == BrainInputAdmissionAccepted {
		existing := database.BrainInputAdmissions[index]
		s.mu.Unlock()
		return existing, nil, false, nil
	} else if database.BrainInputAdmissions[index].State != BrainInputAdmissionPending {
		existing := database.BrainInputAdmissions[index]
		s.mu.Unlock()
		return BrainInputAdmission{}, nil, false, fmt.Errorf("Brain input admission is terminal with state %q", existing.State)
	}
	acceptedAt := now.UTC()
	prepared := database.BrainInputAdmissions[index]
	candidate.CreatedAt = prepared.CreatedAt
	candidate.State = BrainInputAdmissionAccepted
	candidate.AcceptedAt = &acceptedAt
	candidate.SettledAt = nil
	if candidate.HostGeneration != "" {
		turnID := prepared.HostTurnID
		if active := database.HostForegroundTurn; active != nil {
			if active.HostSessionID != candidate.HostSessionID || active.HostGeneration != candidate.HostGeneration {
				s.mu.Unlock()
				return BrainInputAdmission{}, nil, false, fmt.Errorf("foreground Host generation changed before input acceptance")
			}
			turnID = active.HostTurnID
			if candidate.ProviderActivityID != "" && active.ProviderActivityID != "" &&
				candidate.ProviderActivityID != active.ProviderActivityID {
				s.mu.Unlock()
				return BrainInputAdmission{}, nil, false, fmt.Errorf("foreground Host provider turn changed before its terminal boundary")
			}
		} else {
			database.HostForegroundTurn = &HostForegroundTurn{
				HostSessionID: candidate.HostSessionID, HostGeneration: candidate.HostGeneration,
				HostTurnID: turnID, ProviderActivityID: candidate.ProviderActivityID, StartedAt: prepared.CreatedAt.UTC(),
			}
		}
		if database.HostForegroundTurn.ProviderActivityID == "" {
			database.HostForegroundTurn.ProviderActivityID = candidate.ProviderActivityID
		}
		candidate.HostTurnID = turnID
	}
	database.BrainInputAdmissions[index] = candidate
	woken, changedIDs, err := s.wakeWaitingWorkLocked(
		&database,
		WorkWake{Kind: WorkWakeUserInput, Ref: "brain-thread:" + candidate.ThreadID},
		"user.input",
		candidate.RequestID,
		"User input arrived on the waiting Brain thread.",
		now,
	)
	if err != nil {
		s.mu.Unlock()
		return BrainInputAdmission{}, nil, false, err
	}
	if err := s.persistPresentationLocked(database); err != nil {
		s.mu.Unlock()
		return BrainInputAdmission{}, nil, false, err
	}
	s.mu.Unlock()
	for _, workID := range changedIDs {
		s.broadcastWorkChange(workID)
	}
	return candidate, woken, true, nil
}

// AbortBrainInputAdmission terminalizes only a pending intent after the
// provider owner proved mutation did not begin. Terminal admission identity is
// retained so a duplicate request cannot cross the mutation boundary again.
func (s *Store) AbortBrainInputAdmission(requestID, threadID string) error {
	requestID = strings.TrimSpace(requestID)
	threadID = strings.TrimSpace(threadID)
	if requestID == "" || threadID == "" {
		return fmt.Errorf("Brain input admission request and thread are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		return err
	}
	index := brainInputAdmissionIndex(database.BrainInputAdmissions, requestID, threadID)
	if index < 0 {
		return nil
	}
	if database.BrainInputAdmissions[index].State == BrainInputAdmissionAccepted {
		return fmt.Errorf("accepted Brain input admission cannot be aborted")
	}
	if database.BrainInputAdmissions[index].State != BrainInputAdmissionPending {
		return nil
	}
	settledAt := s.nowUTC()
	database.BrainInputAdmissions[index].State = BrainInputAdmissionNotSubmitted
	database.BrainInputAdmissions[index].SettledAt = &settledAt
	return s.persistPresentationLocked(database)
}

// PendingBrainInputAdmissions returns the durable user-input intents whose
// provider mutation outcome still needs exact receipt reconciliation.
func (s *Store) PendingBrainInputAdmissions() ([]BrainInputAdmission, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	out := make([]BrainInputAdmission, 0)
	for _, admission := range database.BrainInputAdmissions {
		if admission.State == BrainInputAdmissionPending {
			out = append(out, cloneBrainInputAdmission(admission))
		}
	}
	return out, nil
}

// SettleBrainInputAdmission applies one exact terminal receipt outcome. Only a
// pending row may move; accepted/not_submitted/uncertain are monotonic. When an
// old Host identity is already superseded, accepted evidence remains history
// and does not recreate its foreground gate.
func (s *Store) SettleBrainInputAdmission(
	requestID, threadID string,
	state BrainInputAdmissionState,
	createForeground bool,
) (BrainInputAdmission, bool, error) {
	requestID = strings.TrimSpace(requestID)
	threadID = strings.TrimSpace(threadID)
	if requestID == "" || threadID == "" {
		return BrainInputAdmission{}, false, fmt.Errorf("Brain input admission request and thread are required")
	}
	if state != BrainInputAdmissionAccepted && state != BrainInputAdmissionNotSubmitted && state != BrainInputAdmissionUncertain {
		return BrainInputAdmission{}, false, fmt.Errorf("invalid Brain input settlement %q", state)
	}
	now := s.nowUTC()
	s.mu.Lock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		s.mu.Unlock()
		return BrainInputAdmission{}, false, err
	}
	index := brainInputAdmissionIndex(database.BrainInputAdmissions, requestID, threadID)
	if index < 0 {
		s.mu.Unlock()
		return BrainInputAdmission{}, false, nil
	}
	admission := database.BrainInputAdmissions[index]
	if admission.State != BrainInputAdmissionPending {
		s.mu.Unlock()
		return admission, false, nil
	}
	changedWorkIDs := []string{}
	if state == BrainInputAdmissionAccepted {
		acceptedAt := now.UTC()
		admission.State = state
		admission.AcceptedAt = &acceptedAt
		admission.SettledAt = nil
		if createForeground && admission.HostGeneration != "" {
			if active := database.HostForegroundTurn; active != nil {
				if active.HostSessionID != admission.HostSessionID || active.HostGeneration != admission.HostGeneration {
					s.mu.Unlock()
					return BrainInputAdmission{}, false, fmt.Errorf("foreground Host generation changed before recovered input acceptance")
				}
				admission.HostTurnID = active.HostTurnID
			} else {
				database.HostForegroundTurn = &HostForegroundTurn{
					HostSessionID:      admission.HostSessionID,
					HostGeneration:     admission.HostGeneration,
					HostTurnID:         admission.HostTurnID,
					ProviderActivityID: admission.ProviderActivityID,
					StartedAt:          admission.CreatedAt.UTC(),
				}
			}
		}
		_, changedWorkIDs, err = s.wakeWaitingWorkLocked(
			&database,
			WorkWake{Kind: WorkWakeUserInput, Ref: "brain-thread:" + admission.ThreadID},
			"user.input",
			admission.RequestID,
			"User input arrived on the waiting Brain thread.",
			now,
		)
		if err != nil {
			s.mu.Unlock()
			return BrainInputAdmission{}, false, err
		}
	} else {
		settledAt := now.UTC()
		admission.State = state
		admission.AcceptedAt = nil
		admission.SettledAt = &settledAt
		if state == BrainInputAdmissionUncertain {
			_, err = s.appendTimelineItemLocked(TimelineItem{
				ID:        "brain-input-uncertain:" + admission.RequestID,
				ThreadID:  admission.ThreadID,
				SessionID: admission.SessionID,
				Role:      "assistant",
				Kind:      timelineKindAssistantMessage,
				Title:     "Input delivery uncertain",
				Body:      "Mewla could not prove whether this message reached the previous Host. It was not replayed automatically.",
				CreatedAt: settledAt,
			})
			if err != nil {
				s.mu.Unlock()
				return BrainInputAdmission{}, false, err
			}
		}
	}
	database.BrainInputAdmissions[index] = admission
	if err := s.persistPresentationLocked(database); err != nil {
		s.mu.Unlock()
		return BrainInputAdmission{}, false, err
	}
	s.mu.Unlock()
	for _, workID := range changedWorkIDs {
		s.broadcastWorkChange(workID)
	}
	return admission, true, nil
}

func (s *Store) BrainInputAdmission(requestID, threadID string) (BrainInputAdmission, bool, error) {
	requestID = strings.TrimSpace(requestID)
	threadID = strings.TrimSpace(threadID)
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	index := brainInputAdmissionIndex(database.BrainInputAdmissions, requestID, threadID)
	if index < 0 {
		return BrainInputAdmission{}, false, nil
	}
	return cloneBrainInputAdmission(database.BrainInputAdmissions[index]), true, nil
}

// UnprojectedBrainInputAdmissions returns a bounded restart batch. Projection
// membership is derived from the idempotent timeline identity plus any provider
// echo reconcileAdmissionEchoes would still credit from durable rows, so no
// second durable acknowledgement field or repair queue is needed.
//
// An admission whose identity another input already holds is never selected:
// a replay of the same input needs no row of its own, and a different input is
// returned by unprojectedBrainInputAdmissions as a conflict, so one bad record
// cannot hide the admissions behind it.
func (s *Store) UnprojectedBrainInputAdmissions(limit int) ([]BrainInputAdmission, bool, error) {
	out, more, _, err := s.unprojectedBrainInputAdmissions(limit)
	return out, more, err
}

func (s *Store) unprojectedBrainInputAdmissions(limit int) ([]BrainInputAdmission, bool, []error, error) {
	if limit <= 0 {
		return nil, false, nil, fmt.Errorf("positive Brain input admission limit required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rev := s.rev.Load()
	if memo := s.unprojectedMemo; memo.valid && memo.rev == rev && memo.limit == limit {
		return cloneBrainInputAdmissions(memo.out), memo.more, slices.Clone(memo.conflicts), nil
	}
	out, more, conflicts, err := s.unprojectedBrainInputAdmissionsLocked(limit)
	if err != nil {
		return nil, false, nil, err
	}
	s.unprojectedMemo = unprojectedAdmissionsMemo{
		valid: true, rev: rev, limit: limit, out: cloneBrainInputAdmissions(out), more: more, conflicts: slices.Clone(conflicts),
	}
	return out, more, conflicts, nil
}

// threadsWithOpenAdmissions names the threads holding an admission row still
// waiting for its provider echo: the only rows reconcileAdmissionEchoes can
// credit, so the other threads need no echo pass.
func threadsWithOpenAdmissions(items []TimelineItem) map[string]bool {
	open := map[string]bool{}
	for _, item := range items {
		if IsBrainInputAdmission(item) && strings.TrimSpace(item.AdmissionEchoEventID) == "" {
			open[strings.TrimSpace(item.ThreadID)] = true
		}
	}
	return open
}

type unprojectedAdmissionsMemo struct {
	valid     bool
	rev       uint64
	limit     int
	out       []BrainInputAdmission
	more      bool
	conflicts []error
}

func cloneBrainInputAdmissions(admissions []BrainInputAdmission) []BrainInputAdmission {
	out := make([]BrainInputAdmission, len(admissions))
	for index, admission := range admissions {
		out[index] = cloneBrainInputAdmission(admission)
	}
	return out
}

func (s *Store) unprojectedBrainInputAdmissionsLocked(limit int) ([]BrainInputAdmission, bool, []error, error) {
	// Only looks: the committed images, uncopied. Nothing below writes to
	// them (reconcileThreadAdmissionEchoes works on its own copy).
	database := s.readPresentationLocked()
	if err := s.loadTimelineCacheLocked(); err != nil {
		return nil, false, nil, err
	}
	allItems := s.timelineCache.items
	byID := timelineFirstIndexByID(allItems)
	echoPending := map[string]bool{}
	reconciledThreads := map[string]bool{}
	var openThreads map[string]bool
	out := make([]BrainInputAdmission, 0, limit)
	var conflicts []error
	for _, admission := range database.BrainInputAdmissions {
		if admission.State != BrainInputAdmissionAccepted {
			continue
		}
		canonicalIndex, err := brainInputAdmissionCanonicalIndexIn(allItems, byID, admission)
		if errors.Is(err, errBrainInputAdmissionReplay) {
			continue
		}
		var conflict *admissionIdentityConflict
		if errors.As(err, &conflict) {
			conflicts = append(conflicts, err)
			continue
		}
		if err != nil {
			return nil, false, nil, err
		}
		if canonicalIndex >= 0 {
			if !reconciledThreads[admission.ThreadID] {
				reconciledThreads[admission.ThreadID] = true
				// Only a row still waiting for its echo can be credited one.
				if openThreads == nil {
					openThreads = threadsWithOpenAdmissions(allItems)
				}
				if openThreads[admission.ThreadID] {
					_, claims, _ := reconcileThreadAdmissionEchoes(allItems, database.BrainInputAdmissions, admission.ThreadID, "", nil)
					for rowID := range claims {
						echoPending[rowID] = true
					}
				}
			}
			if !echoPending[AdmissionTimelineItemID(admission.RequestID)] {
				continue
			}
		}
		if len(out) == limit {
			return out, true, conflicts, nil
		}
		out = append(out, cloneBrainInputAdmission(admission))
	}
	return out, false, conflicts, nil
}

func (s *Store) AppendWorkEvent(event WorkEvent) (WorkEvent, bool, error) {
	return s.appendWorkEvent(event, false)
}

// AppendProducerWorkEvent appends an event from the producer the Work waits
// on (a Trigger firing on its own Work): unlike a generic append it keeps the
// event actionable over a parked typed wake, which opening its Review then
// consumes. A Work owned by a Worker's turn still takes it as history only.
func (s *Store) AppendProducerWorkEvent(event WorkEvent) (WorkEvent, bool, error) {
	return s.appendWorkEvent(event, true)
}

func (s *Store) appendWorkEvent(event WorkEvent, producer bool) (WorkEvent, bool, error) {
	var err error
	event, err = normalizeWorkEventForAppend(event, s.nowUTC())
	if err != nil {
		return WorkEvent{}, false, err
	}

	s.mu.Lock()
	database, err := s.loadPresentationLocked(event.WorkID)
	itemIndex := -1
	if err == nil {
		itemIndex = workIndex(database.BrainWork, event.WorkID)
	}
	if err == nil && itemIndex < 0 {
		err = ErrWorkNotFound
	}
	if err == nil {
		for _, current := range database.BrainWorkEvents {
			if current.WorkID == event.WorkID && current.DedupeKey == event.DedupeKey {
				s.mu.Unlock()
				return current, false, nil
			}
		}
		item := database.BrainWork[itemIndex]
		if event.Actionable && ((item.Wake != nil && !producer) || reduceWorkProgressState(database, item).Owned) {
			// Generic append is an audit/attention operation, not a producer or
			// owner-transition authority. It cannot clear a typed wait or place
			// ready attention over an existing execution owner. A producer may
			// end the wait it is (but never an execution owner).
			event.Actionable = false
		}
		event, err = appendWorkEventLocked(&database, itemIndex, event, true)
		if err == nil {
			if syncErr := s.fsmSyncWorkLocked(&database, item.ID, event.CreatedAt); syncErr == nil {
				event.WorkRevision = database.BrainWork[itemIndex].Revision
			}
		}
		if err == nil {
			err = s.persistPresentationLocked(database)
		}
	}
	s.mu.Unlock()
	if err != nil {
		return WorkEvent{}, false, err
	}
	s.broadcastWorkChange(event.WorkID)
	return event, true, nil
}

func normalizeWorkEventForAppend(event WorkEvent, now time.Time) (WorkEvent, error) {
	event.ID = strings.TrimSpace(event.ID)
	if event.ID == "" {
		event.ID = uuid.NewString()
	}
	event.WorkID = strings.TrimSpace(event.WorkID)
	event.Kind = strings.TrimSpace(event.Kind)
	event.DedupeKey = strings.TrimSpace(event.DedupeKey)
	event.PayloadRef = strings.TrimSpace(event.PayloadRef)
	event.SourceName = strings.TrimSpace(event.SourceName)
	event.Summary = strings.TrimSpace(event.Summary)
	event.CreatedAt = now.UTC()
	event.Sequence = 0
	event.WorkRevision = 0
	event.HandledAt = nil
	event.Disposition = ""
	event.DispositionSummary = ""
	event.CoalescedInto = ""
	event.Resolution = ""
	event.ResolvedBy = ""
	event.ResolvedAt = nil
	event.DiscardedAt = nil
	if isSessionLifecycleKind(event.Kind) && !isTurnScopedSessionDedupeKey(event.DedupeKey) {
		// A delegated lifecycle Event is unrepresentable without the
		// canonical current TurnID: the dedupe key must be turn-scoped
		// (session:<sid>:turn:<tid>:<kind>). Raw-state routing and
		// occurrence-counting keys are deleted.
		return WorkEvent{}, fmt.Errorf("delegated lifecycle event %q requires a canonical turn-scoped dedupe key", event.Kind)
	}
	return event, nil
}

// ApplyProducerTransition ensures or loads a deterministic producer Work and
// commits its state change, canonical event, and every exact typed consumer
// wake in one lifecycle replacement. The producer dedupe key is the
// transaction identity: once present, the full transition is a replay no-op.
func (s *Store) ApplyProducerTransition(
	candidate *Work,
	update *WorkUpdate,
	event WorkEvent,
	wake *WorkWake,
	occurrenceID string,
) (Work, WorkEvent, bool, []WorkEvent, error) {
	now := s.nowUTC()
	var err error
	event, err = normalizeWorkEventForAppend(event, now)
	if err != nil {
		return Work{}, WorkEvent{}, false, nil, err
	}
	var normalizedCandidate Work
	if candidate != nil {
		normalizedCandidate, err = s.resolveSourceThreadID(*candidate)
		if err != nil {
			return Work{}, WorkEvent{}, false, nil, err
		}
		normalizedCandidate, err = normalizeWorkForCreate(normalizedCandidate, now)
		if err != nil {
			return Work{}, WorkEvent{}, false, nil, err
		}
		if normalizedCandidate.ID != event.WorkID {
			return Work{}, WorkEvent{}, false, nil, fmt.Errorf("producer candidate work_id does not match event")
		}
	}
	occurrenceID = strings.TrimSpace(occurrenceID)
	if wake != nil {
		wake = cloneWorkWake(wake)
		if err := validateWorkWake(wake); err != nil {
			return Work{}, WorkEvent{}, false, nil, err
		}
		if wake.Kind == WorkWakeSessionTerminal {
			return Work{}, WorkEvent{}, false, nil, fmt.Errorf("session_terminal producer authority belongs to the canonical Turn reducer")
		}
		if occurrenceID == "" {
			return Work{}, WorkEvent{}, false, nil, fmt.Errorf("producer wake requires occurrence identity")
		}
	}

	s.mu.Lock()
	database, err := s.loadPresentationLocked(event.WorkID)
	if err != nil {
		s.mu.Unlock()
		return Work{}, WorkEvent{}, false, nil, err
	}
	itemIndex := workIndex(database.BrainWork, event.WorkID)
	if itemIndex < 0 {
		if candidate == nil {
			s.mu.Unlock()
			return Work{}, WorkEvent{}, false, nil, ErrWorkNotFound
		}
		if err := s.fsmDefine(normalizedCandidate); err != nil {
			s.mu.Unlock()
			return Work{}, WorkEvent{}, false, nil, err
		}
		database.BrainWork = append(database.BrainWork, normalizedCandidate)
		itemIndex = len(database.BrainWork) - 1
	} else if candidate != nil && strings.TrimSpace(database.BrainWork[itemIndex].ContextRef) != strings.TrimSpace(normalizedCandidate.ContextRef) {
		s.mu.Unlock()
		return Work{}, WorkEvent{}, false, nil, fmt.Errorf("%w: producer Work context does not match deterministic candidate", ErrWorkConflict)
	}
	for _, current := range database.BrainWorkEvents {
		if current.WorkID == event.WorkID && current.DedupeKey == event.DedupeKey {
			item := database.BrainWork[itemIndex]
			s.mu.Unlock()
			return item, current, false, nil, nil
		}
	}

	item := database.BrainWork[itemIndex]
	if update != nil {
		item, err = s.applyWorkUpdateViaFSMLocked(&database, itemIndex, *update, now)
		if err != nil {
			s.mu.Unlock()
			return Work{}, WorkEvent{}, false, nil, err
		}
	}
	event, err = appendWorkEventLocked(&database, itemIndex, event, update == nil)
	if err != nil {
		s.mu.Unlock()
		return Work{}, WorkEvent{}, false, nil, err
	}
	woken := []WorkEvent{}
	changedIDs := []string{event.WorkID}
	if wake != nil {
		var wakeChanged []string
		wakeSummary := event.Summary
		if wakeSummary == "" {
			wakeSummary = event.Kind
		}
		woken, wakeChanged, err = s.wakeWaitingWorkLocked(
			&database, *wake, event.Kind, occurrenceID, wakeSummary, now,
		)
		if err != nil {
			s.mu.Unlock()
			return Work{}, WorkEvent{}, false, nil, err
		}
		changedIDs = append(changedIDs, wakeChanged...)
	}
	if err := s.persistPresentationLocked(database); err != nil {
		s.mu.Unlock()
		return Work{}, WorkEvent{}, false, nil, err
	}
	item = database.BrainWork[itemIndex]
	s.mu.Unlock()
	seen := map[string]struct{}{}
	for _, workID := range changedIDs {
		if _, exists := seen[workID]; exists {
			continue
		}
		seen[workID] = struct{}{}
		s.broadcastWorkChange(workID)
	}
	return item, event, true, woken, nil
}

func appendWorkEventLocked(database *presentationDatabase, itemIndex int, event WorkEvent, bumpRevision bool) (WorkEvent, error) {
	if database == nil || itemIndex < 0 || itemIndex >= len(database.BrainWork) {
		return WorkEvent{}, ErrWorkNotFound
	}
	if err := database.whole(event.WorkID); err != nil {
		return WorkEvent{}, err
	}
	item := &database.BrainWork[itemIndex]
	hostLaneOwned := workHostLaneOwned(*database, item.ID)
	if bumpRevision && !hostLaneOwned {
		item.Revision++
		item.UpdatedAt = event.CreatedAt.UTC()
	}
	database.NextEventSequence++
	event.Sequence = database.NextEventSequence
	event.WorkRevision = item.Revision
	if hostLaneOwned {
		event.WorkRevision++
	}
	if err := validateWorkEvent(event); err != nil {
		return WorkEvent{}, err
	}
	database.BrainWorkEvents = append(database.BrainWorkEvents, event)
	return event, nil
}

func (s *Store) wakeWaitingWorkLocked(database *presentationDatabase, wake WorkWake, kind, occurrenceID, summary string, now time.Time) ([]WorkEvent, []string, error) {
	recorded := []WorkEvent{}
	changedIDs := []string{}
	for index := range database.BrainWork {
		item := database.BrainWork[index]
		if !workWakeEqual(item.Wake, &wake) {
			continue
		}
		if wake.Kind == WorkWakeUserInput && strings.TrimSpace(item.Question) == "" {
			// Only a Work that asks the person waits on their input; a park
			// that asks nothing is Brain's to end, whatever they write.
			continue
		}
		dedupeKey := fmt.Sprintf("wake:%s:%s:%s", wake.Kind, wake.Ref, occurrenceID)
		exists := false
		for _, current := range database.BrainWorkEvents {
			if current.WorkID == item.ID && current.DedupeKey == dedupeKey {
				exists = true
				break
			}
		}
		if exists {
			continue
		}
		event := WorkEvent{
			ID: uuid.NewString(), WorkID: item.ID, Kind: kind, DedupeKey: dedupeKey,
			PayloadRef: wake.Ref, SourceName: wake.Ref, Summary: summary,
			Actionable: true, CreatedAt: now,
		}
		if _, err := s.fsm.ClearWait(lifecycle.WorkID(item.ID), lifecycle.WakeKind(wake.Kind), wake.Ref, occurrenceID); err != nil {
			return nil, nil, err
		}
		var err error
		event, err = appendWorkEventLocked(database, index, event, true)
		if err != nil {
			return nil, nil, err
		}
		if err := s.fsmSyncWorkLocked(database, item.ID, now); err != nil {
			return nil, nil, err
		}
		recorded = append(recorded, event)
		changedIDs = append(changedIDs, item.ID)
	}
	return recorded, changedIDs, nil
}

func (s *Store) ListWorkEvents(workID string) ([]WorkEvent, error) {
	workID = strings.TrimSpace(workID)
	if workID == "" {
		return s.WorkEventsAfter(0)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	out := []WorkEvent{}
	if database.resting.of(workID) != nil {
		events, err := readWorkEvents(s.db, []string{workID})
		return append(out, events...), err
	}
	for _, event := range database.BrainWorkEvents {
		if event.WorkID == workID {
			out = append(out, cloneWorkEvent(event))
		}
	}
	return out, nil
}

// WorkEventsAfter are every Work's events after a sequence, oldest first.
func (s *Store) WorkEventsAfter(sequence uint64) ([]WorkEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	out := []WorkEvent{}
	for _, event := range database.BrainWorkEvents {
		if event.Sequence > sequence {
			out = append(out, cloneWorkEvent(event))
		}
	}
	if database.resting == nil {
		return out, nil
	}
	var ids []string
	for id, work := range database.resting.works {
		if work.newest > sequence {
			ids = append(ids, id)
		}
	}
	events, err := readWorkEvents(s.db, ids)
	if err != nil {
		return nil, err
	}
	for _, event := range events {
		if event.Sequence > sequence {
			out = append(out, event)
		}
	}
	sortWorkEvents(out)
	return out, nil
}

// A message can join a running Host turn. Deadlines and failures go first
// at the next free turn. Routine results and retry_due stay in birth order.
func messageReview(reason string) bool {
	return reason == trigger.KindMessage || reason == personMessageKind
}

func priorityReview(reason string) bool {
	switch reason {
	case "calendar.due", "calendar.failure", trigger.KindFailing, "turn_failed", "turn_lost", "submission_failed", "session.failed":
		return true
	}
	return messageReview(reason)
}

// ClaimNextReviewAction claims the oldest eligible review within the first
// ready class. Claiming mints a disposable lease carrying the exact capability
// and the frozen Work revision fence. The same unresolved action is
// re-claimable after an undelivered claim expires or explicit actor recovery,
// never merely because a delivered handling ended.
func (s *Store) ClaimNextReviewAction(hostSessionID string) (WorkReviewAction, bool, error) {
	return s.claimNextReviewAction(hostSessionID, false)
}

func (s *Store) claimNextReviewAction(hostSessionID string, busy bool) (WorkReviewAction, bool, error) {
	hostSessionID = strings.TrimSpace(hostSessionID)
	if hostSessionID == "" {
		return WorkReviewAction{}, false, fmt.Errorf("delivery host Session is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	type candidate struct {
		id       string
		priority bool
		openedAt time.Time
	}
	candidates := []candidate{}
	now := s.nowUTC()
	// The machine's own alerts wait for a person's first message (heldReviewReasons).
	held := func() bool { return !s.personSpokeLocked(s.readPresentationLocked()) }
	s.fsm.Each(func(st *lifecycle.State) {
		if st.Review == nil || st.Review.Handler != nil || !st.Review.DeliveryReady(now) || st.Status.Terminal() || st.ActiveAdmission() != nil {
			return
		}
		if busy && !messageReview(st.Review.Reason) {
			return
		}
		if heldReviewReasons[st.Review.Reason] && held() {
			return
		}
		candidates = append(candidates, candidate{id: string(st.ID), priority: priorityReview(st.Review.Reason), openedAt: st.Review.OpenedAt})
	})
	if len(candidates) == 0 {
		return WorkReviewAction{}, false, nil
	}
	sort.Slice(candidates, func(left, right int) bool {
		if candidates[left].priority != candidates[right].priority {
			return candidates[left].priority
		}
		if candidates[left].openedAt.Equal(candidates[right].openedAt) {
			return candidates[left].id < candidates[right].id
		}
		return candidates[left].openedAt.Before(candidates[right].openedAt)
	})
	handlingID := "handling:" + uuid.NewString()
	handlerToken := hostSessionID + ":turn:" + uuid.NewString()
	var claimed *lifecycle.State
	for _, c := range candidates {
		st, err := s.fsm.ClaimReview(
			lifecycle.WorkID(c.id), hostSessionID, handlingID, lifecycle.TurnToken(handlerToken),
		)
		if err != nil {
			continue // lost a race or event closed; try next
		}
		claimed = st
		break
	}
	if claimed == nil {
		return WorkReviewAction{}, false, nil
	}
	// Copy the image only once there is a claim to project: the Host lane
	// asks on every Session event and almost always finds nothing.
	database, err := s.loadPresentationLocked()
	if err != nil {
		return WorkReviewAction{}, false, err
	}
	itemIndex := workIndex(database.BrainWork, string(claimed.ID))
	if itemIndex < 0 {
		return WorkReviewAction{}, false, ErrWorkNotFound
	}
	if err := s.fsmSyncWorkLocked(&database, string(claimed.ID), s.nowUTC()); err != nil {
		return WorkReviewAction{}, false, err
	}
	item := &database.BrainWork[itemIndex]
	if claimed.Review != nil && heldReviewReasons[claimed.Review.Reason] && item.Question != "" {
		// The line the tray showed while the alert waited for the person's
		// first message is the daemon's, not Brain's question: Brain has the
		// alert now and asks what it decides to.
		if held, ok := reviewActionFromReview(database, item.Review); ok && heldResourceLineOf(held.DetailsJSON) == item.Question {
			*item = applyWorkQuestion(*item, new(string), nil, nil, s.nowUTC())
		}
	}
	if err := s.persistPresentationLocked(database); err != nil {
		return WorkReviewAction{}, false, err
	}
	action, found := reviewActionFromReview(database, item.Review)
	return action, found, nil
}

// HasLiveDeliveredReview reports unfinished delivery history, not whether
// Brain is executing. It must never be used as an admission gate.
func (s *Store) HasLiveDeliveredReview() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	return reviewDeliveredInFlightIndex(database) >= 0, nil
}

// BindHostForegroundActivity persists the exact provider activity identity of
// the accepted foreground Host turn once it is first observed running. The
// binding is the identity anchor for later strong exact terminal evidence; it
// is never overwritten and never inferred from ambient state.
func (s *Store) BindHostForegroundActivity(hostSessionID, hostGeneration, hostTurnID, providerActivityID string) error {
	hostSessionID = strings.TrimSpace(hostSessionID)
	hostGeneration = strings.TrimSpace(hostGeneration)
	hostTurnID = strings.TrimSpace(hostTurnID)
	providerActivityID = strings.TrimSpace(providerActivityID)
	if hostSessionID == "" || hostGeneration == "" || hostTurnID == "" || providerActivityID == "" {
		return fmt.Errorf("foreground Host identity and provider activity are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		return err
	}
	active := database.HostForegroundTurn
	if active == nil {
		return nil
	}
	if active.HostSessionID != hostSessionID || active.HostGeneration != hostGeneration || active.HostTurnID != hostTurnID {
		return fmt.Errorf("foreground Host turn identity changed before activity binding")
	}
	if active.ProviderActivityID == providerActivityID {
		return nil
	}
	if active.ProviderActivityID != "" {
		return fmt.Errorf("foreground Host provider activity is already bound")
	}
	active.ProviderActivityID = providerActivityID
	return s.persistPresentationLocked(database)
}

// CurrentHostForegroundTurn returns the one durable foreground response event,
// or nil when the Host lane is idle. The reducer uses it to recover the same
// admission boundary after daemon reopen; the record itself never authorizes
// replay and is closed only by strong exact terminal evidence.
func (s *Store) CurrentHostForegroundTurn() (*HostForegroundTurn, error) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Only looks, and Screen in Quick Chat asks several times a second while Brain is on the person's screen:
	// the committed image, with the one turn copied.
	turn := s.readPresentationLocked().HostForegroundTurn
	if turn == nil {
		return nil, nil
	}
	copy := *turn
	return &copy, nil
}

// RetireHostForegroundTurn clears only the exact foreground identity observed
// by the Host-lane reducer after the Host binding, pane, or generation was
// proven superseded. A delayed retirement can never clear a newer turn.
func (s *Store) RetireHostForegroundTurn(expected HostForegroundTurn) (bool, error) {
	expected.HostSessionID = strings.TrimSpace(expected.HostSessionID)
	expected.HostGeneration = strings.TrimSpace(expected.HostGeneration)
	expected.HostTurnID = strings.TrimSpace(expected.HostTurnID)
	expected.ProviderActivityID = strings.TrimSpace(expected.ProviderActivityID)
	if expected.HostSessionID == "" || expected.HostGeneration == "" || expected.HostTurnID == "" {
		return false, fmt.Errorf("foreground Host session, generation, and turn are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		return false, err
	}
	active := database.HostForegroundTurn
	if active == nil {
		return false, nil
	}
	if active.HostSessionID != expected.HostSessionID ||
		active.HostGeneration != expected.HostGeneration ||
		active.HostTurnID != expected.HostTurnID ||
		active.ProviderActivityID != expected.ProviderActivityID ||
		!active.StartedAt.Equal(expected.StartedAt) {
		return false, nil
	}
	database.HostForegroundTurn = nil
	if err := s.persistPresentationLocked(database); err != nil {
		return false, err
	}
	return true, nil
}

// PendingHostInputAdmission reports whether any Brain input admission for the
// Host is still pending. Pending is persisted before provider mutation and is
// the durable user-steering gate that replaced the process-local
// foregroundInput flag: while it exists, the Host lane must not admit an
// internal Event ahead of the user's message.
func (s *Store) PendingHostInputAdmission(hostSessionID string) (bool, error) {
	hostSessionID = strings.TrimSpace(hostSessionID)
	if hostSessionID == "" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	for _, admission := range database.BrainInputAdmissions {
		if admission.State == BrainInputAdmissionPending && admission.HostSessionID == hostSessionID {
			return true, nil
		}
	}
	return false, nil
}

// CloseHostForegroundTurn atomically closes the exact accepted foreground Host
// turn at its terminal boundary. The caller (the serialized Host-lane reducer)
// must already hold strong exact terminal evidence; this method validates the
// exact durable identity so a second close, a late edge, or a mismatched
// generation can never clear a newer turn.
func (s *Store) CloseHostForegroundTurn(hostSessionID, hostGeneration, hostTurnID, providerActivityID string) error {
	hostSessionID = strings.TrimSpace(hostSessionID)
	hostGeneration = strings.TrimSpace(hostGeneration)
	hostTurnID = strings.TrimSpace(hostTurnID)
	providerActivityID = strings.TrimSpace(providerActivityID)
	if hostSessionID == "" || hostGeneration == "" || hostTurnID == "" {
		return fmt.Errorf("foreground Host session, generation, and turn are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		return err
	}
	active := database.HostForegroundTurn
	if active == nil {
		return nil
	}
	if active.HostSessionID != hostSessionID || active.HostGeneration != hostGeneration || active.HostTurnID != hostTurnID ||
		(active.ProviderActivityID != "" && providerActivityID != "" && active.ProviderActivityID != providerActivityID) {
		return fmt.Errorf("foreground Host terminal boundary does not match the durable active turn")
	}
	database.HostForegroundTurn = nil
	return s.persistPresentationLocked(database)
}

// LeasedReviewActions returns every review lease currently held (claimed or
// delivered), the dispatching surface the reducer reconciles against the
// receipt ledger.
func (s *Store) LeasedReviewActions() ([]WorkReviewAction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	out := []WorkReviewAction{}
	for _, item := range database.BrainWork {
		review := item.Review
		if review == nil || review.Lease == nil {
			continue
		}
		if action, found := reviewActionFromReview(database, review); found {
			out = append(out, detachReviewAction(action))
		}
	}
	return out, nil
}

// detachReviewAction copies the times an action points to, which the action
// built from a review points into the review itself.
func detachReviewAction(action WorkReviewAction) WorkReviewAction {
	action.ClaimedAt = cloneTimePointer(action.ClaimedAt)
	action.DeliveredAt = cloneTimePointer(action.DeliveredAt)
	action.HandlingEndedAt = cloneTimePointer(action.HandlingEndedAt)
	return action
}

// LiveReviewHandlings returns unfinished delivered history for bounded startup
// reconciliation. Multiple independent results may await model decisions;
// none of these records establishes execution ownership.
func (s *Store) LiveReviewHandlings(limit int) ([]WorkReviewAction, bool, error) {
	if limit <= 0 {
		return nil, false, fmt.Errorf("Host handling batch limit must be positive")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	out := make([]WorkReviewAction, 0, limit)
	more := false
	for _, item := range database.BrainWork {
		review := item.Review
		if !reviewDeliveredAwaitingDisposition(review) {
			continue
		}
		action, found := reviewActionFromReview(database, review)
		if !found {
			continue
		}
		if len(out) == limit {
			more = true
			break
		}
		out = append(out, detachReviewAction(action))
	}
	return out, more, nil
}

// ReleaseReviewLease atomically makes the exact lease claimable again only
// when Session Input proved that provider mutation never started. If canonical
// Host preparation already persisted the exact five-part pending submission,
// that submission is aborted in this same replacement. A resolved provider
// admission is ambiguous and keeps the lease held.
func (s *Store) ReleaseReviewLease(workID, claimToken, providerTurnID string) error {
	workID = strings.TrimSpace(workID)
	claimToken = strings.TrimSpace(claimToken)
	providerTurnID = strings.TrimSpace(providerTurnID)
	if workID == "" || claimToken == "" || providerTurnID == "" {
		return ErrEventClaim
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		return err
	}
	itemIndex := reviewLeaseByCapability(database, workID, claimToken, providerTurnID)
	if itemIndex < 0 {
		return ErrEventClaim
	}
	item := &database.BrainWork[itemIndex]
	review := item.Review
	lease := review.Lease
	if lease.DeliveredAt != nil || lease.HandlingEndedAt != nil {
		return ErrEventClaim
	}
	if _, err := s.fsm.ReleaseReview(lifecycle.WorkID(workID), lifecycle.TurnToken(providerTurnID)); err != nil {
		return err
	}
	if err := s.fsmSyncWorkLocked(&database, workID, s.nowUTC()); err != nil {
		return err
	}
	return s.persistPresentationLocked(database)
}

// ConsumeReviewDelivery atomically marks the exact review lease delivered.
// The complete lease capability is the authorization boundary; delivery proof
// is the canonical handler lease itself (the Lifecycle-admission receipt check
// was removed with the fact-receipt event identity).
func (s *Store) ConsumeReviewDelivery(workID, claimToken, providerTurnID string) (WorkReviewAction, Work, error) {
	workID = strings.TrimSpace(workID)
	claimToken = strings.TrimSpace(claimToken)
	providerTurnID = strings.TrimSpace(providerTurnID)
	if workID == "" || claimToken == "" || providerTurnID == "" {
		return WorkReviewAction{}, Work{}, ErrEventClaim
	}
	s.mu.Lock()
	database, err := s.loadPresentationLocked()
	var action WorkReviewAction
	var item Work
	if err == nil {
		itemIndex := reviewLeaseByCapability(database, workID, claimToken, providerTurnID)
		if itemIndex < 0 {
			err = ErrEventClaim
		} else {
			review := database.BrainWork[itemIndex].Review
			lease := review.Lease
			if lease.DeliveredAt != nil || lease.HandlingEndedAt != nil {
				err = ErrEventClaim
			} else if _, fsmErr := s.fsm.MarkReviewDelivered(lifecycle.WorkID(workID), lifecycle.TurnToken(providerTurnID)); fsmErr != nil {
				err = fmt.Errorf("%w: canonical delivery rejected: %v", ErrEventClaim, fsmErr)
			} else {
				if syncErr := s.fsmSyncWorkLocked(&database, workID, s.nowUTC()); syncErr != nil {
					err = syncErr
				} else {
					item = database.BrainWork[itemIndex]
					action, _ = reviewActionFromReview(database, item.Review)
					err = s.persistPresentationLocked(database)
					if err == nil {
						err = s.rebuildWorkCardsLocked(database, []string{workID})
					}
				}
			}
		}
	}
	s.mu.Unlock()
	if err == nil && item.ID != "" {
		s.broadcastWorkChange(item.ID)
	}
	return action, item, err
}

// EndReviewDelivery ends exactly the admitted review lease without a typed
// disposition (Host turn ended or Host died after delivery). The delivered
// bytes remain permanently consumed and are never replayed (I7), with one
// exception: a Host turn the provider refused never let Brain read them, and
// Service.endHostHandling replays those instead (ReplayInterruptedReviewDelivery).
// Ending the handling is what lets the Host lane pass settle the Work
// (settle.go).
func (s *Store) EndReviewDelivery(workID, handlingID, providerTurnID string) (WorkReviewAction, bool, error) {
	workID = strings.TrimSpace(workID)
	handlingID = strings.TrimSpace(handlingID)
	providerTurnID = strings.TrimSpace(providerTurnID)
	if workID == "" || handlingID == "" || providerTurnID == "" {
		return WorkReviewAction{}, false, nil
	}
	now := s.nowUTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		return WorkReviewAction{}, false, err
	}
	itemIndex := reviewLeaseByCapability(database, workID, handlingID, providerTurnID)
	if itemIndex < 0 {
		return WorkReviewAction{}, false, nil
	}
	review := database.BrainWork[itemIndex].Review
	lease := review.Lease
	if lease.DeliveredAt == nil || lease.HandlingEndedAt != nil {
		action, _ := reviewActionFromReview(database, review)
		return action, false, nil
	}
	// A follow-up Brain already sent is a disposition in flight: its provider
	// acceptance resolves this review. If it is aborted instead, the next lane
	// pass finds the Host Turn ended and ends the handling here.
	if st, stateErr := s.fsmState(workID); stateErr == nil && followUpInFlight(st) {
		action, _ := reviewActionFromReview(database, review)
		return action, false, nil
	}
	// Delivered input stays consumed, never a reason to spend another Host turn.
	if _, releaseErr := s.fsm.ReleaseReview(lifecycle.WorkID(workID), lifecycle.TurnToken(providerTurnID)); releaseErr != nil {
		return WorkReviewAction{}, false, releaseErr
	}
	if syncErr := s.fsmSyncWorkLocked(&database, workID, now); syncErr != nil {
		return WorkReviewAction{}, false, syncErr
	}
	if err := s.persistPresentationLocked(database); err != nil {
		return WorkReviewAction{}, false, err
	}
	action, _ := reviewActionFromReview(database, database.BrainWork[itemIndex].Review)
	s.broadcastWorkChange(workID)
	return action, true, nil
}

// ReplayInterruptedReviewDelivery ends the exact delivered handling whose Host
// turn the provider refused before Brain could act on it, and makes the same
// review claimable again (lifecycle ReplayInterruptedReview). Brain never read
// it: unlike EndReviewDelivery it does not count as handled, so the Work is
// not settled on it, and Brain receives it once the provider answers again
// (the Host lane gates claims on the provider's availability). It reports
// whether it replayed; anything else about the lease is left alone.
func (s *Store) ReplayInterruptedReviewDelivery(workID, handlingID, providerTurnID, reason string) (bool, error) {
	workID = strings.TrimSpace(workID)
	handlingID = strings.TrimSpace(handlingID)
	providerTurnID = strings.TrimSpace(providerTurnID)
	if workID == "" || handlingID == "" || providerTurnID == "" {
		return false, nil
	}
	now := s.nowUTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		return false, err
	}
	itemIndex := reviewLeaseByCapability(database, workID, handlingID, providerTurnID)
	if itemIndex < 0 {
		return false, nil
	}
	lease := database.BrainWork[itemIndex].Review.Lease
	if lease.DeliveredAt == nil || lease.HandlingEndedAt != nil {
		return false, nil
	}
	if st, stateErr := s.fsmState(workID); stateErr == nil && followUpInFlight(st) {
		return false, nil
	}
	if _, err := s.fsm.ReplayInterruptedReview(lifecycle.WorkID(workID), lifecycle.TurnToken(providerTurnID), reason); err != nil {
		return false, err
	}
	if err := s.fsmSyncWorkLocked(&database, workID, now); err != nil {
		return false, err
	}
	if err := s.persistPresentationLocked(database); err != nil {
		return false, err
	}
	s.broadcastWorkChange(workID)
	return true, nil
}

// LiveReviewHandling returns the delivered, un-ended handling of one Work: the
// review Brain is reading right now.
func (s *Store) LiveReviewHandling(workID string) (WorkReviewAction, bool, error) {
	workID = strings.TrimSpace(workID)
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	index := workIndex(database.BrainWork, workID)
	if index < 0 || !reviewDeliveredAwaitingDisposition(database.BrainWork[index].Review) {
		return WorkReviewAction{}, false, nil
	}
	action, found := reviewActionFromReview(database, database.BrainWork[index].Review)
	return detachReviewAction(action), found, nil
}

// followUpInFlight reports a Brain-directed submission (no review claim) that
// is prepared but not yet accepted or aborted.
func followUpInFlight(st *lifecycle.State) bool {
	if st == nil {
		return false
	}
	for _, admission := range st.Admissions {
		if admission.Status == lifecycle.AdmissionPrepared && admission.ClaimToken == "" {
			return true
		}
	}
	return false
}

// HostTurnEnded reports whether the exact Host Turn is terminal in the ledger
// (done, failed or unknown) or its control ownership is lost.
func (s *Store) HostTurnEnded(hostSessionID, providerTurnID string) (bool, error) {
	turn, found, err := s.TurnByID(hostSessionID, providerTurnID)
	if err != nil || !found {
		return false, err
	}
	return watcher.TurnTerminal(turn.Status) || turn.ControlState == watcher.TurnControlOwnershipLost, nil
}

func (s *Store) WorkEvent(eventID string) (WorkEvent, bool, error) {
	eventID = strings.TrimSpace(eventID)
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	index := workEventIndex(database.BrainWorkEvents, eventID)
	if index < 0 {
		if database.resting == nil {
			return WorkEvent{}, false, nil
		}
		return readRow[WorkEvent](s.db, `SELECT body FROM pres_event WHERE id = ?`, eventID)
	}
	return cloneWorkEvent(database.BrainWorkEvents[index]), true, nil
}

// WorkResultLifecycles derives the single visible card for each Work from
// canonical Work state. Card IDs identify timeline facts; lifecycle identity
// is Work-scoped and must never be recovered from an Event kind or ID.
func (s *Store) WorkResultLifecycles(workIDs []string) (map[string]WorkResultLifecycle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	if s.lifecycleMemo.image != s.presentationSeq || s.lifecycleMemo.byWork == nil {
		s.lifecycleMemo = workResultLifecycleMemo{image: s.presentationSeq, byWork: map[string]workResultLifecycleEntry{}}
	}
	memo := &s.lifecycleMemo
	out := map[string]WorkResultLifecycle{}
	for _, workID := range workIDs {
		workID = strings.TrimSpace(workID)
		if workID == "" {
			continue
		}
		entry, known := memo.byWork[workID]
		if !known {
			if memo.latestResult == nil {
				memo.latestResult = latestWorkResultEvents(database)
			}
			entry.lifecycle, entry.found = workResultLifecycle(database, memo.latestResult, workID)
			memo.byWork[workID] = entry
		}
		if entry.found {
			out[workID] = entry.lifecycle
		}
	}
	return out, nil
}

// workResultLifecycleMemo is what WorkResultLifecycles derived from one
// committed presentation image. The image is replaced, never changed, so the
// answer for a Work stays right until the Store holds another one.
type workResultLifecycleMemo struct {
	image        uint64
	latestResult map[string]WorkEvent
	byWork       map[string]workResultLifecycleEntry
}

type workResultLifecycleEntry struct {
	lifecycle WorkResultLifecycle
	found     bool
}

// latestWorkResultEvents is the newest result Event of every Work that has one.
func latestWorkResultEvents(database presentationDatabase) map[string]WorkEvent {
	latestResult := map[string]WorkEvent{}
	for _, event := range database.BrainWorkEvents {
		if !isProjectedWorkResultEvent(event.Kind) {
			continue
		}
		if current, found := latestResult[event.WorkID]; !found || event.Sequence > current.Sequence {
			latestResult[event.WorkID] = event
		}
	}
	return latestResult
}

// workResultLifecycle is the lifecycle of one Work's current result Event, and
// false when the Work has no result Event.
func workResultLifecycle(database presentationDatabase, latestResult map[string]WorkEvent, workID string) (WorkResultLifecycle, bool) {
	if work := database.resting.of(workID); work != nil {
		// Closed and settled long ago, with nothing left to review.
		return WorkResultLifecycle{CurrentEventID: work.result, ReviewState: WorkReviewResolved, SessionState: WorkResultSessionFinalized}, work.result != ""
	}
	event := latestResult[workID]
	if event.ID == "" || workID == "" {
		return WorkResultLifecycle{}, false
	}
	itemIndex := workIndex(database.BrainWork, workID)
	item := Work{}
	if itemIndex >= 0 {
		item = database.BrainWork[itemIndex]
	}
	reviewState := WorkReviewResolved
	review := item.Review
	if review != nil {
		reviewState = WorkReviewQueued
		if reviewDeliveredAwaitingDisposition(review) {
			reviewState = WorkReviewReviewing
		}
	}
	sessionState := WorkResultSessionNotRequired
	if itemIndex >= 0 {
		sessionID := firstNonEmpty(event.SourceName, strings.TrimPrefix(event.PayloadRef, "session:"))
		if item.Status == WorkDone || item.Status == WorkCancelled {
			sessionState = WorkResultSessionFinalized
		} else if sessionID != "" && item.AttemptSessionID == sessionID &&
			!sessionHasImmutableTurn(database, sessionID) {
			// "Session open" reflects a live delegated owner only: a completed
			// Session (immutable canonical Turn) or a terminal Work is never
			// shown as open.
			sessionState = WorkResultSessionOpen
		} else if sessionHasImmutableTurn(database, sessionID) {
			// The Session completed/closed; teardown is owed or done. It is
			// never shown as open.
			sessionState = WorkResultSessionClosing
		}
	}
	lifecycle := WorkResultLifecycle{
		CurrentEventID: event.ID,
		ReviewState:    reviewState,
		SessionState:   sessionState,
	}
	if review != nil {
		lifecycle.CurrentEventID = review.EventID
	}
	return lifecycle, true
}

func sessionHasImmutableTurn(database presentationDatabase, sessionID string) bool {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return false
	}
	turn, found := currentTurnMark(database, sessionID)
	return found && watcher.TurnImmutable(turn.Status)
}

// ResolveWorkReview is the single Work/Disposition transaction. It CASes the
// exact delivered review lease, applies one typed Work outcome, audits the
// event fact, and atomically clears the canonical review obligation. Facts
// appended during the lease (sequence > fence) re-require a fresh event in the
// same replacement.
func (s *Store) ResolveWorkReview(request WorkReviewDispositionRequest) (WorkEvent, Work, error) {
	request.WorkID = strings.TrimSpace(request.WorkID)
	request.HandlingID = strings.TrimSpace(request.HandlingID)
	request.ProviderTurnID = strings.TrimSpace(request.ProviderTurnID)
	request.NextAction = strings.TrimSpace(request.NextAction)
	request.Summary = strings.TrimSpace(request.Summary)
	if request.WorkID == "" || request.HandlingID == "" || request.ProviderTurnID == "" || request.ExpectedWorkRevision == 0 ||
		!validWorkDisposition(request.Disposition) {
		return WorkEvent{}, Work{}, fmt.Errorf("work_id, handling_id, provider_turn_id, expected_work_revision, and a valid disposition are required")
	}
	if request.Disposition == WorkDispositionComplete || request.Disposition == WorkDispositionCancel {
		if err := s.refuseStandingClose(request.WorkID, "disposition "+string(request.Disposition)); err != nil {
			return WorkEvent{}, Work{}, err
		}
	}
	if request.Disposition == WorkDispositionWait {
		if err := validateWorkWake(request.Wake); err != nil || request.Wake == nil {
			if err == nil {
				err = fmt.Errorf("wait disposition requires a typed wake")
			}
			return WorkEvent{}, Work{}, err
		}
	}
	now := s.nowUTC()
	s.mu.Lock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		s.mu.Unlock()
		return WorkEvent{}, Work{}, err
	}
	itemIndex := reviewLeaseByCapability(database, request.WorkID, request.HandlingID, request.ProviderTurnID)
	if itemIndex < 0 {
		// A stale capability after the event already committed reads as
		// handled; a capability that never existed reads as a claim conflict.
		if itemIndex2 := workIndex(database.BrainWork, request.WorkID); itemIndex2 >= 0 &&
			database.BrainWork[itemIndex2].Revision > request.ExpectedWorkRevision {
			s.mu.Unlock()
			return WorkEvent{}, Work{}, ErrEventHandled
		}
		s.mu.Unlock()
		return WorkEvent{}, Work{}, ErrEventClaim
	}
	review := database.BrainWork[itemIndex].Review
	lease := review.Lease
	item := database.BrainWork[itemIndex]
	eventIndex := workEventIndex(database.BrainWorkEvents, review.EventID)
	event := WorkEvent{}
	if eventIndex >= 0 {
		event = database.BrainWorkEvents[eventIndex]
		if event.HandledAt != nil {
			s.mu.Unlock()
			return WorkEvent{}, Work{}, ErrEventHandled
		}
	} else {
		s.mu.Unlock()
		return WorkEvent{}, Work{}, fmt.Errorf("review Event %q is missing", review.EventID)
	}
	if lease.DeliveredAt == nil || lease.HandlingEndedAt != nil {
		s.mu.Unlock()
		return WorkEvent{}, Work{}, ErrEventClaim
	}
	// Fence the delivered capability, not the aggregate's current revision:
	// valid progress can advance Work while this exact handling is in flight.
	if request.ExpectedWorkRevision != lease.DeliveryWorkRevision {
		s.mu.Unlock()
		return WorkEvent{}, Work{}, ErrEventClaim
	}
	wasTerminal := item.Status == WorkDone || item.Status == WorkCancelled
	if wasTerminal && request.Disposition != WorkDispositionComplete && request.Disposition != WorkDispositionCancel {
		s.mu.Unlock()
		return WorkEvent{}, Work{}, fmt.Errorf("terminal Work cannot return to a nonterminal disposition")
	}
	if request.Disposition == WorkDispositionWait {
		st, stateErr := s.fsmState(item.ID)
		if stateErr != nil {
			s.mu.Unlock()
			return WorkEvent{}, Work{}, stateErr
		}
		if st.Attempt != nil {
			if request.Wake.Kind != WorkWakeSessionTerminal || request.Wake.Ref != SessionTerminalWakeRef(st.Attempt.SessionID, string(st.Attempt.TurnToken)) {
				s.mu.Unlock()
				return WorkEvent{}, Work{}, fmt.Errorf("%w: active Attempt wait must name its exact Session Turn", ErrWorkAttemptConflict)
			}
		} else if err := validateWorkWakeProducer(database, item, request.Wake, now); err != nil {
			s.mu.Unlock()
			return WorkEvent{}, Work{}, err
		}
	}
	// Canonical dispositions: the engine is the only writer of Work status,
	// ownership, and wait state. The projected row below is refreshed from
	// canonical state after the event closes.
	nextAction := request.NextAction
	switch request.Disposition {
	case WorkDispositionContinue:
		if err := s.fsmResolveReview(item.ID, lifecycle.DispositionContinue, nil); err != nil {
			s.mu.Unlock()
			return WorkEvent{}, Work{}, err
		}
	case WorkDispositionWait:
		if err := s.fsmResolveReview(item.ID, lifecycle.DispositionWait, request.Wake); err != nil {
			s.mu.Unlock()
			return WorkEvent{}, Work{}, err
		}
	case WorkDispositionComplete:
		if err := s.fsmResolveReview(item.ID, lifecycle.DispositionComplete, nil); err != nil {
			s.mu.Unlock()
			return WorkEvent{}, Work{}, err
		}
	case WorkDispositionCancel:
		if err := s.fsmResolveReview(item.ID, lifecycle.DispositionCancel, nil); err != nil {
			s.mu.Unlock()
			return WorkEvent{}, Work{}, err
		}
	}
	// Refresh the whole projected row from canonical state; disposition prose
	// is applied on top as presentation.
	if err := s.fsmSyncWorkLocked(&database, item.ID, now); err != nil {
		s.mu.Unlock()
		return WorkEvent{}, Work{}, err
	}
	item = database.BrainWork[itemIndex]
	item.NextAction = firstNonEmpty(nextAction, item.NextAction)
	handledAt := now.UTC()
	event.Actionable = false
	event.HandledAt = &handledAt
	event.Disposition = request.Disposition
	event.DispositionSummary = request.Summary
	if eventIndex >= 0 {
		database.BrainWorkEvents[eventIndex] = event
	}
	database.BrainWork[itemIndex] = item
	if err := s.persistPresentationLocked(database); err != nil {
		s.mu.Unlock()
		return WorkEvent{}, Work{}, err
	}
	resolvedEvent := event
	s.mu.Unlock()
	s.broadcastWorkChange(item.ID)
	return resolvedEvent, item, nil
}

func workEventIndex(events []WorkEvent, eventID string) int {
	for index := range events {
		if events[index].ID == eventID {
			return index
		}
	}
	return -1
}

// ReconcileAbsentWorkAttempt reports process loss against the exact canonical
// owner token. Inventory is observation only; Lifecycle releases the owner and
// opens the review event atomically. Repeated inventories are no-ops.
func (s *Store) ReconcileAbsentWorkAttempt(workID, sessionID string) (Work, bool, error) {
	workID = strings.TrimSpace(workID)
	sessionID = strings.TrimSpace(sessionID)
	if workID == "" || sessionID == "" {
		return Work{}, false, fmt.Errorf("work_id and absent session_id are required")
	}
	state, err := s.fsmState(workID)
	if errors.Is(err, lifecycle.ErrUnknownWork) {
		return Work{}, false, ErrWorkNotFound
	}
	if err != nil {
		return Work{}, false, err
	}
	if state.Attempt == nil || state.Attempt.SessionID != sessionID || state.Status.Terminal() {
		item, readErr := s.Work(workID)
		return item, false, readErr
	}
	identity := lifecycle.AttemptIdentity{SessionID: state.Attempt.SessionID, TurnToken: state.Attempt.TurnToken, Fence: state.Attempt.Generation}
	if _, err := s.fsm.ReportTurnLost(state.ID, identity, "process_loss"); err != nil {
		return Work{}, false, err
	}
	if err := s.SyncWorkProjection(workID); err != nil {
		return Work{}, false, err
	}
	item, err := s.Work(workID)
	if err != nil {
		return Work{}, false, err
	}
	s.broadcastWorkChange(workID)
	return item, true, nil
}

func (s *Store) ActiveWork() ([]ActiveWork, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	if turns, err := s.turnRecordsLocked(); err == nil {
		database.currentTurns = turns.current
	}
	unread := map[string]bool{}
	cards, err := s.readTimelineWorkCardsLocked()
	if err != nil {
		return nil, fmt.Errorf("read Work timeline projection: %w", err)
	}
	for _, item := range cards {
		if item.Unread {
			unread[item.WorkID] = true
		}
	}
	out := []ActiveWork{}
	for _, item := range database.BrainWork {
		hasUnread := unread[item.ID]
		if (item.Status == WorkDone || item.Status == WorkCancelled) && !hasUnread {
			continue
		}
		out = append(out, ActiveWork{
			ID:               item.ID,
			Revision:         item.Revision,
			Title:            item.Title,
			Status:           item.Status,
			AttemptSessionID: item.AttemptSessionID,
			AttemptDelegated: item.AttemptDelegated,
			WaitFor:          item.WaitFor,
			Wake:             cloneWorkWake(item.Wake),
			ProgressMode:     mustDeriveWorkProgressMode(database, item),
			AttentionPending: workHasReviewObligation(database, item.ID),
			UnreadResult:     hasUnread,
		})
	}
	workAt := make(map[string]int, len(database.BrainWork))
	for index, item := range database.BrainWork {
		if _, ok := workAt[item.ID]; !ok {
			workAt[item.ID] = index
		}
	}
	sort.SliceStable(out, func(left, right int) bool {
		leftIndex := workAt[out[left].ID]
		rightIndex := workAt[out[right].ID]
		leftWork := database.BrainWork[leftIndex]
		rightWork := database.BrainWork[rightIndex]
		if leftWork.UpdatedAt.Equal(rightWork.UpdatedAt) {
			return leftWork.ID < rightWork.ID
		}
		return leftWork.UpdatedAt.After(rightWork.UpdatedAt)
	})
	return out, nil
}

const currentWorkQueuedAttentionLimit = 4

// ProjectWorkInventory separates bounded current operational relationships
// from the durable Work ledger. workers must come from one successful, fresh
// Session inventory; its delegated Sessions are the present ones, and a
// stored Session string is never enough to manufacture an endpoint.
func (s *Store) ProjectWorkInventory(workers []WorkerRef) (WorkInventory, error) {
	records, err := s.workWorkerRecords()
	if err != nil {
		return WorkInventory{}, fmt.Errorf("read Work Workers: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Only looks: the committed image, uncopied; everything returned below is
	// built fresh or copied from it.
	database := s.readPresentationLocked()
	if turns, err := s.turnRecordsLocked(); err == nil {
		database.currentTurns = turns.current
	}
	workAt := make(map[string]int, len(database.BrainWork))
	for index, item := range database.BrainWork {
		if _, ok := workAt[item.ID]; !ok {
			workAt[item.ID] = index
		}
	}
	present := presentDelegatedSessions(workers)
	host, err := s.readHostSessionLocked()
	if err != nil {
		return WorkInventory{}, err
	}
	workerIndex := newWorkWorkerIndex(database, records, workers, host.ID)
	workerSessions := func(workID string) []WorkWorkerSession {
		st, err := s.fsmState(workID)
		if err != nil {
			st = nil
		}
		return workerIndex.workWorkerSessions(workID, st)
	}

	unread := map[string]bool{}
	hasResult := map[string]bool{}
	for _, event := range database.BrainWorkEvents {
		if isResultEvent(event.Kind) {
			hasResult[event.WorkID] = true
		}
	}
	cards, err := s.readTimelineWorkCardsLocked()
	if err != nil {
		return WorkInventory{}, fmt.Errorf("read Work timeline projection: %w", err)
	}
	slipSummary := map[string]string{}
	for _, item := range cards {
		if item.Unread {
			unread[item.WorkID] = true
		}
		if strings.TrimSpace(item.WorkerEventKind) != "" || strings.TrimSpace(item.Phase) != "" {
			slipSummary[item.WorkID] = classifier.PersonWords(item.Summary)
		}
	}
	reviewing := map[string]bool{}
	for _, item := range database.BrainWork {
		if item.Review != nil && reviewDeliveredAwaitingDisposition(item.Review) {
			reviewing[item.ID] = true
		}
	}
	queued := projectedAttentionWork(database, currentWorkQueuedAttentionLimit)
	queueRank := map[string]int{}
	for index, workID := range queued {
		queueRank[workID] = index
	}

	current := make([]CurrentWork, 0, len(database.BrainWork))
	currentIDs := map[string]bool{}
	userActions := latestWorkUserActions(database)
	for _, item := range database.BrainWork {
		if readOnceWork(item.ID) {
			continue // Brain's own lists (no_owner.go) reach Brain by their event, never the person
		}
		mode := mustDeriveWorkProgressMode(database, item)
		attentionState := WorkAttentionState("")
		if reviewing[item.ID] {
			attentionState = WorkAttentionReviewing
		} else if _, selected := queueRank[item.ID]; selected {
			attentionState = WorkAttentionQueued
		}
		include := attentionState != "" || item.Review != nil && item.Review.DeliveryFailure != nil
		terminal := item.Status == WorkDone || item.Status == WorkCancelled
		// A question for the user, or a result Brain read and left without a
		// decision, is current however old: past the queue window it would
		// otherwise sit invisible forever.
		// A terminal Work's action only matters when it is shown anyway.
		var userAction *WorkUserAction
		if !terminal || include {
			userAction = workUserActionFromEvent(userActions[item.ID])
		}
		include = include || !terminal && (item.Question != "" || reviewHandlingEnded(item.Review) ||
			userAction != nil && userAction.Kind == WorkUserReply)
		if !terminal {
			switch mode {
			case WorkProgressOwned:
				include = include || item.AttemptDelegated && present[item.AttemptSessionID]
			case WorkProgressWaiting:
				include = include || currentWakePresent(item.Wake, present)
			case WorkProgressReady:
				// Only the bounded fair queue window is operationally current.
			}
		}
		if !include {
			continue
		}
		currentIDs[item.ID] = true
		var deliveryFailure *lifecycle.ReviewDeliveryFailure
		if review := cloneWorkReview(item.Review); review != nil {
			deliveryFailure = review.DeliveryFailure
		}
		current = append(current, CurrentWork{
			ReviewDelivery:   deliveryFailure,
			ID:               item.ID,
			Revision:         item.Revision,
			Title:            item.Title,
			Status:           item.Status,
			ProgressMode:     mode,
			AttemptSessionID: currentAttemptSessionID(item, present),
			AttemptDelegated: item.AttemptDelegated && present[item.AttemptSessionID],
			WaitFor:          item.WaitFor,
			Wake:             cloneWorkWake(item.Wake),
			AttentionState:   attentionState,
			UnreadResult:     unread[item.ID],
			Summary:          slipSummary[item.ID],
			UpdatedAt:        item.UpdatedAt.UTC(),
			Question:         item.Question,
			Choices:          append([]string(nil), item.Choices...),
			Recommended:      item.Recommended,
			SnoozedUntil:     cloneTimePointer(item.SnoozedUntil),
			UserAction:       userAction,
			Calendar:         workCalendarRef(item),
			WorkerSessions:   workerSessions(item.ID),
			Progress:         item.Progress.view(),
			Shown:            item.Shown.view(),
			List:             s.workListFacts(item),
		})
		s.projectWorkAttention(&current[len(current)-1], item)
	}
	sort.SliceStable(current, func(left, right int) bool {
		leftReview := current[left].AttentionState == WorkAttentionReviewing
		rightReview := current[right].AttentionState == WorkAttentionReviewing
		if leftReview != rightReview {
			return leftReview
		}
		leftRank, leftQueued := queueRank[current[left].ID]
		rightRank, rightQueued := queueRank[current[right].ID]
		if leftQueued != rightQueued {
			return leftQueued
		}
		if leftQueued && leftRank != rightRank {
			return leftRank < rightRank
		}
		leftIndex := workAt[current[left].ID]
		rightIndex := workAt[current[right].ID]
		if database.BrainWork[leftIndex].UpdatedAt.Equal(database.BrainWork[rightIndex].UpdatedAt) {
			return current[left].ID < current[right].ID
		}
		return database.BrainWork[leftIndex].UpdatedAt.After(database.BrainWork[rightIndex].UpdatedAt)
	})

	open := make([]OpenWork, 0)
	for _, item := range database.BrainWork {
		if currentIDs[item.ID] || item.Status == WorkDone || item.Status == WorkCancelled {
			continue
		}
		open = append(open, OpenWork{
			ID:             item.ID,
			Title:          item.Title,
			Status:         item.Status,
			ProgressMode:   mustDeriveWorkProgressMode(database, item),
			WaitFor:        item.WaitFor,
			Wake:           cloneWorkWake(item.Wake),
			UpdatedAt:      item.UpdatedAt.UTC(),
			Calendar:       workCalendarRef(item),
			WorkerSessions: workerSessions(item.ID),
			Progress:       item.Progress.view(),
			Shown:          item.Shown.view(),
			List:           s.workListFacts(item),
		})
	}
	sort.SliceStable(open, func(left, right int) bool {
		if open[left].UpdatedAt.Equal(open[right].UpdatedAt) {
			return open[left].ID < open[right].ID
		}
		return open[left].UpdatedAt.After(open[right].UpdatedAt)
	})

	backlog := WorkBacklog{}
	for _, item := range database.BrainWork {
		if currentIDs[item.ID] {
			continue
		}
		backlog.Total++
		if item.Review != nil {
			backlog.QueuedAttention++
		}
		if item.Status == WorkDone || item.Status == WorkCancelled || hasResult[item.ID] {
			backlog.HistoricalResults++
		}
	}
	return WorkInventory{Current: current, Open: open, Backlog: backlog}, nil
}

func reviewHandlingEnded(review *WorkReview) bool {
	return review != nil && review.Lease != nil && review.Lease.HandlingEndedAt != nil
}

// projectWorkAttention dates the decision a Work waits on from immutable
// facts: Brain's question, the open review's birth, or the wait's start.
func (s *Store) projectWorkAttention(current *CurrentWork, item Work) {
	if current.Status == WorkDone || current.Status == WorkCancelled {
		return
	}
	var since *time.Time
	if st, err := s.fsmState(item.ID); err == nil && st != nil {
		if st.Review != nil {
			current.AttentionReason = st.Review.Reason
			at := st.Review.OpenedAt.UTC()
			since = &at
		} else if st.Wake != nil && !st.Wake.Since.IsZero() {
			at := st.Wake.Since.UTC()
			since = &at
		}
	}
	if since == nil && item.Review != nil && !item.Review.RequiredAt.IsZero() {
		at := item.Review.RequiredAt.UTC()
		since = &at
	}
	if item.Question != "" && item.QuestionAt != nil {
		since = cloneTimePointer(item.QuestionAt)
	}
	if since == nil && current.UserAction != nil {
		at := current.UserAction.At
		since = &at
	}
	current.AttentionSince = since
}

// projectedAttentionWork returns the bounded queue window of review-required
// Work, oldest event birth first. Every returned Work is claimable or
// recoverable (I6): leased-undelivered items are still the same single queue
// item, delivered items sort first as reviewing.
func projectedAttentionWork(database presentationDatabase, limit int) []string {
	if limit <= 0 {
		return nil
	}
	type candidate struct {
		workID     string
		requiredAt time.Time
		delivered  bool
	}
	candidates := make([]candidate, 0, len(database.BrainWork))
	for _, item := range database.BrainWork {
		review := item.Review
		if review == nil {
			continue
		}
		candidates = append(candidates, candidate{
			workID:     item.ID,
			requiredAt: review.RequiredAt,
			delivered:  reviewDeliveredAwaitingDisposition(review),
		})
	}
	sort.Slice(candidates, func(left, right int) bool {
		if candidates[left].delivered != candidates[right].delivered {
			return candidates[left].delivered
		}
		if candidates[left].requiredAt.Equal(candidates[right].requiredAt) {
			return candidates[left].workID < candidates[right].workID
		}
		return candidates[left].requiredAt.Before(candidates[right].requiredAt)
	})
	out := make([]string, 0, limit)
	for _, candidate := range candidates {
		if len(out) == limit {
			break
		}
		out = append(out, candidate.workID)
	}
	return out
}

func currentAttemptSessionID(item Work, present map[string]bool) string {
	if item.AttemptDelegated && present[item.AttemptSessionID] {
		return item.AttemptSessionID
	}
	return ""
}

func currentWakePresent(wake *WorkWake, present map[string]bool) bool {
	if wake == nil {
		return false
	}
	switch wake.Kind {
	case WorkWakeUserInput, WorkWakeCalendarResult, WorkWakeNamed:
		return true
	case WorkWakeSessionTerminal:
		ref := strings.TrimPrefix(strings.TrimSpace(wake.Ref), "session:")
		marker := strings.Index(ref, ":turn:")
		return marker > 0 && present[ref[:marker]]
	default:
		return false
	}
}

func compactWorkResultText(value string) string {
	// Older progress summaries could end in a partial UTF-8 rune. Keep an
	// honest abbreviation in presentation without rewriting durable evidence.
	if strings.HasSuffix(value, "...") {
		prefix := strings.TrimSuffix(value, "...")
		prefix = strings.ToValidUTF8(prefix, "\ufffd")
		value = strings.TrimRight(prefix, "\ufffd") + "..."
	}
	normalized := strings.ReplaceAll(value, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	paragraphs := strings.Split(normalized, "\n\n")
	selected := ""
	for _, paragraph := range paragraphs {
		if selected = strings.Join(strings.Fields(paragraph), " "); selected != "" {
			break
		}
	}
	runes := []rune(selected)
	if len(runes) <= workResultSummaryRuneLimit {
		return selected
	}
	return string(runes[:workResultSummaryRuneLimit-1]) + "…"
}

func isProjectedWorkResultEvent(kind string) bool {
	switch strings.TrimSpace(kind) {
	case "session.done", "session.failed", "session.needs_input", "session.stale", "session.uncertain":
		return true
	default:
		return false
	}
}

func isResultEvent(kind string) bool {
	switch strings.TrimSpace(kind) {
	case "session.done", "session.failed", "session.needs_input", "session.stale",
		"session.uncertain", "delivery.uncertain",
		"calendar.result", "calendar.failure":
		return true
	default:
		return false
	}
}

// MarkWorkRead clears the presentation read state for one Work. Read state
// lives only in the timeline work-card projection; the append-only Event
// fact never carries it, so reading can never mutate scheduler state.
func (s *Store) MarkWorkRead(workID string) (bool, error) {
	return s.MarkTimelineWorkCardsRead(workID)
}

// readTimelineWorkCardsLocked returns every materialized work card. It is the
// read projection consumed by ActiveWork/ProjectWorkInventory unread labels.
// The caller must hold s.mu.
func (s *Store) readTimelineWorkCardsLocked() ([]TimelineItem, error) {
	if err := s.loadTimelineCacheLocked(); err != nil {
		return nil, err
	}
	// Pick the cards from the cache and copy only them: copying every chat
	// row first cost tens of MB per snapshot on a long-lived Brain.
	var out []TimelineItem
	for _, item := range s.timelineCache.items {
		if item.Kind == timelineKindWorkCard {
			out = append(out, item)
		}
	}
	return cloneTimelineItems(out), nil
}

func (s *Store) SubscribeWork() (int, <-chan WorkChange) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	id := s.nextSub
	s.nextSub++
	ch := make(chan WorkChange, 32)
	s.subs[id] = ch
	return id, ch
}

func (s *Store) UnsubscribeWork(id int) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	if ch, ok := s.subs[id]; ok {
		delete(s.subs, id)
		close(ch)
	}
}

func (s *Store) broadcastWorkChange(workID string) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	change := WorkChange{WorkID: workID}
	for _, ch := range s.subs {
		select {
		case ch <- change:
		default:
		}
	}
}

func firstPresentationDifference(before, after presentationDatabase) string {
	for index := range min(len(before.BrainWork), len(after.BrainWork)) {
		if !reflect.DeepEqual(before.BrainWork[index], after.BrainWork[index]) {
			return fmt.Sprintf("Work %s: %+v -> %+v", before.BrainWork[index].ID, before.BrainWork[index], after.BrainWork[index])
		}
	}
	for index := range min(len(before.BrainWorkEvents), len(after.BrainWorkEvents)) {
		if !reflect.DeepEqual(before.BrainWorkEvents[index], after.BrainWorkEvents[index]) {
			return fmt.Sprintf("event %s: %+v -> %+v", before.BrainWorkEvents[index].ID, before.BrainWorkEvents[index], after.BrainWorkEvents[index])
		}
	}
	for index := range min(len(before.BrainTurns), len(after.BrainTurns)) {
		if !reflect.DeepEqual(before.BrainTurns[index], after.BrainTurns[index]) {
			return fmt.Sprintf("turn %s: %+v -> %+v", before.BrainTurns[index].TurnID, before.BrainTurns[index], after.BrainTurns[index])
		}
	}
	for index := range min(len(before.BrainInputAdmissions), len(after.BrainInputAdmissions)) {
		if !reflect.DeepEqual(before.BrainInputAdmissions[index], after.BrainInputAdmissions[index]) {
			return fmt.Sprintf("admission %s", before.BrainInputAdmissions[index].RequestID)
		}
	}
	if !reflect.DeepEqual(before.HostForegroundTurn, after.HostForegroundTurn) {
		return fmt.Sprintf("host foreground turn: %+v -> %+v", before.HostForegroundTurn, after.HostForegroundTurn)
	}
	return "lengths or meta"
}

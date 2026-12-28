package calendar

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

type Kind string

const (
	KindEvent           Kind = "event"
	KindReminder        Kind = "reminder"
	KindDeadline        Kind = "deadline"
	KindScheduledAction Kind = "scheduled_action"
)

type Status string

const (
	StatusScheduled Status = "scheduled"
	StatusWaiting   Status = "waiting"
	StatusRunning   Status = "running"
	StatusCompleted Status = "completed"
	StatusFailed    Status = "failed"
	StatusCancelled Status = "cancelled"
)

// OwnerWatchBrief owns Watch's morning brief: when the item is due, Watch
// sends the brief instead of a reminder.
const OwnerWatchBrief = "watch_brief"

type Recurrence string

const (
	RecurrenceNone     Recurrence = "none"
	RecurrenceDaily    Recurrence = "daily"
	RecurrenceWeekly   Recurrence = "weekly"
	RecurrenceWeekdays Recurrence = "weekdays"
)

var (
	ErrNotFound = errors.New("calendar item not found")
	ErrConflict = errors.New("calendar item revision conflict")
	ErrClaimed  = errors.New("calendar occurrence already claimed")
	// ErrInvalidDeliveryTarget marks a captured Brain thread that is not present
	// in the thread registry. Validation happens before Work is launched.
	ErrInvalidDeliveryTarget = errors.New("invalid Brain delivery target")
)

// Item is the canonical durable calendar series. Times are absolute instants;
// Timezone preserves the wall-clock intent used to calculate recurrence.
type Item struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	Kind       Kind       `json:"kind"`
	Status     Status     `json:"status"`
	StartAt    *time.Time `json:"start_at,omitempty"`
	EndAt      *time.Time `json:"end_at,omitempty"`
	NotifyAt   *time.Time `json:"notify_at,omitempty"`
	DueAt      *time.Time `json:"due_at,omitempty"`
	Timezone   string     `json:"timezone"`
	Recurrence Recurrence `json:"recurrence"`
	Notes      string     `json:"notes,omitempty"`
	// Summary is one line in the user's language saying what a scheduled
	// action does; ActionInstruction is the full prompt its agent receives.
	Summary           string `json:"summary,omitempty"`
	ActionInstruction string `json:"action_instruction,omitempty"`
	ActionCwd         string `json:"action_cwd,omitempty"`
	// ActionExecutor, ActionModel and ActionReasoning are the choice a
	// scheduled_action runs with, meaning what mewla worker spawn's -executor,
	// -model and -reasoning mean. All empty: the "Scheduled action" row of the
	// Brain workspace's routing.md, else the executor Brain runs on.
	ActionExecutor  string `json:"action_executor,omitempty"`
	ActionModel     string `json:"action_model,omitempty"`
	ActionReasoning string `json:"action_reasoning,omitempty"`
	SourceThreadID  string `json:"source_thread_id,omitempty"`
	SourceMessageID string `json:"source_message_id,omitempty"`
	LinkedWorkID    string `json:"linked_work_id,omitempty"`
	// Results is where a scheduled_action's results are read: "" in the chat of
	// SourceThreadID, ResultsFeed in the person's feed while that is on.
	Results string `json:"results,omitempty"`
	// SkippedAt is the last occurrence that was let pass because the result
	// before it was not looked at yet; the next run clears it. Only the daemon
	// sets it.
	SkippedAt *time.Time `json:"skipped_at,omitempty"`
	// Owner names the part of Mewla that created and acts on this item. Only
	// the daemon sets it; clients cannot create or change it. An owned item
	// is an ordinary reminder the user can move, repeat differently or cancel.
	Owner string `json:"owner,omitempty"`
	// AlertLeadMinutes is how long before an event starts or a deadline falls
	// due the phone is alerted; nil means the kind's default (see AlertLead).
	// A reminder alerts at its time. Brain sets it from chat.
	AlertLeadMinutes *int `json:"alert_lead_minutes,omitempty"`
	// A quiet reminder never rings: Brain hears of one with a message the person
	// sends near its time (passing.go).
	Quiet bool `json:"quiet,omitempty"`
	// NotedAt is when the item last went to Brain with a message, EditedAt when
	// it was last changed, and CountsFrom the day from which a repeating quiet
	// item is told: its first, the one it was moved to, or the one after it was
	// done. Only the daemon sets them.
	NotedAt    *time.Time `json:"noted_at,omitempty"`
	EditedAt   *time.Time `json:"edited_at,omitempty"`
	CountsFrom *time.Time `json:"counts_from,omitempty"`
	// SnoozedUntil moves the next alert to that instant. Only Snooze sets it;
	// the alert it fires, an edit or the next occurrence clears it.
	SnoozedUntil *time.Time `json:"snoozed_until,omitempty"`
	// AlertedAt is the alert instant the daemon last fired and AckedAt the
	// last one the user acted on (Done, Snooze or an edit). An alert is open
	// while AlertedAt is later than AckedAt: every phone shows its card until
	// one of them acts. Only the daemon sets both.
	AlertedAt     *time.Time `json:"alerted_at,omitempty"`
	AckedAt       *time.Time `json:"acked_at,omitempty"`
	FailureReason string     `json:"failure_reason,omitempty"`
	NextAt        time.Time  `json:"next_at"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	CancelledAt   *time.Time `json:"cancelled_at,omitempty"`
	Revision      int64      `json:"revision"`
	Runs          []Run      `json:"runs,omitempty"`
}

type Run struct {
	ID             string     `json:"id"`
	Title          string     `json:"title,omitempty"`
	SourceThreadID string     `json:"source_thread_id,omitempty"`
	ScheduledFor   time.Time  `json:"scheduled_for"`
	StartedAt      time.Time  `json:"started_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
	Status         Status     `json:"status"`
	Manual         bool       `json:"manual,omitempty"`
	WorkID         string     `json:"work_id,omitempty"`
	WorkerSession  string     `json:"worker_session,omitempty"`
	Result         string     `json:"result,omitempty"`
	// ResultPreview is set only on the wire, where a run's Result is left out.
	ResultPreview string `json:"result_preview,omitempty"`
	FailureReason string `json:"failure_reason,omitempty"`
	// Outcome is what the run's agent said of how it went, when it said
	// (RunOutcome*): a completed run whose check could not run is failed in
	// the agent's words, never by reading its result.
	Outcome string `json:"outcome,omitempty"`
	// Results is ResultsFeed on a completed run whose result the feed takes:
	// it is in no chat and no push. The feed gives back what it can make
	// nothing of (Store.ResultToChat).
	Results        string `json:"results,omitempty"`
	PreviousStatus Status `json:"previous_status,omitempty"`
	// Held is set while the run's agent is refused by its model provider (a
	// rate limit, an overload, a dropped network): the run waits for it to
	// answer instead of failing (held.go).
	Held *RunHold `json:"held,omitempty"`
}

// ResultsFeed is Results for the feed.
const ResultsFeed = "feed"

// The outcomes a scheduled action's agent may state in its Work's front
// matter (`run_outcome:`) when it writes its result.
const (
	RunOutcomeSucceeded = "succeeded"
	RunOutcomeFailed    = "failed"
	RunOutcomeNeedsYou  = "needs_you"
)

// NormalizeRunOutcome is the outcome an agent stated, or "" for none or one
// the Calendar does not know.
func NormalizeRunOutcome(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case RunOutcomeSucceeded:
		return RunOutcomeSucceeded
	case RunOutcomeFailed:
		return RunOutcomeFailed
	case RunOutcomeNeedsYou, "needs-you", "needs you":
		return RunOutcomeNeedsYou
	}
	return ""
}

// MaxSummaryRunes bounds Summary: it is a line, not a description.
const MaxSummaryRunes = 120

func (i Item) Validate() error {
	i.Title = strings.TrimSpace(i.Title)
	if i.Title == "" {
		return fmt.Errorf("title is required")
	}
	if summary := strings.TrimSpace(i.Summary); utf8.RuneCountInString(summary) > MaxSummaryRunes || strings.ContainsAny(summary, "\r\n") {
		return fmt.Errorf("summary must be one line of at most %d characters", MaxSummaryRunes)
	}
	if i.Kind != KindScheduledAction && i.HasActionChoice() {
		return fmt.Errorf("only a scheduled_action takes an executor, model or reasoning")
	}
	if i.Results != "" && (i.Kind != KindScheduledAction || i.Results != ResultsFeed) {
		return fmt.Errorf("results is %q or chat, and only for a scheduled_action", ResultsFeed)
	}
	if i.Quiet && i.Kind != KindReminder {
		return fmt.Errorf("only a reminder can be quiet: an event or a deadline rings, and a scheduled_action runs")
	}
	switch i.Kind {
	case KindEvent:
		if i.StartAt == nil || i.EndAt == nil {
			return fmt.Errorf("event requires start_at and end_at")
		}
		if !i.EndAt.After(*i.StartAt) {
			return fmt.Errorf("event end_at must be after start_at")
		}
	case KindReminder:
		if i.NotifyAt == nil {
			return fmt.Errorf("reminder requires notify_at")
		}
	case KindDeadline:
		if i.DueAt == nil {
			return fmt.Errorf("deadline requires due_at")
		}
	case KindScheduledAction:
		if i.DueAt == nil {
			return fmt.Errorf("scheduled_action requires due_at")
		}
		if strings.TrimSpace(i.ActionInstruction) == "" {
			return fmt.Errorf("scheduled_action requires action_instruction")
		}
		if strings.TrimSpace(i.SourceThreadID) == "" {
			return fmt.Errorf("scheduled_action requires source_thread_id")
		}
	default:
		return fmt.Errorf("invalid kind %q", i.Kind)
	}
	if strings.TrimSpace(i.Timezone) == "" {
		return fmt.Errorf("timezone is required")
	}
	loc, err := time.LoadLocation(i.Timezone)
	if err != nil {
		return fmt.Errorf("invalid timezone %q", i.Timezone)
	}
	if i.Recurrence == "" {
		i.Recurrence = RecurrenceNone
	}
	switch i.Recurrence {
	case RecurrenceNone, RecurrenceDaily, RecurrenceWeekly, RecurrenceWeekdays:
	default:
		return fmt.Errorf("invalid recurrence %q", i.Recurrence)
	}
	if i.AlertLeadMinutes != nil && (*i.AlertLeadMinutes < 0 || *i.AlertLeadMinutes > MaxAlertLeadMinutes) {
		return fmt.Errorf("alert_lead_minutes must be between 0 and %d", MaxAlertLeadMinutes)
	}
	for name, value := range map[string]*time.Time{
		"start_at": i.StartAt, "end_at": i.EndAt, "notify_at": i.NotifyAt, "due_at": i.DueAt,
	} {
		if value == nil {
			continue
		}
		_, expected := value.Zone()
		_, actual := value.In(loc).Zone()
		if expected != actual {
			return fmt.Errorf("%s offset does not match timezone %s at that instant", name, i.Timezone)
		}
	}
	return nil
}

// HasActionChoice reports whether the item names any of its own executor,
// model or reasoning.
func (i Item) HasActionChoice() bool {
	return strings.TrimSpace(i.ActionExecutor) != "" || strings.TrimSpace(i.ActionModel) != "" || strings.TrimSpace(i.ActionReasoning) != ""
}

func (i Item) TriggerAt() time.Time {
	switch i.Kind {
	case KindEvent:
		if i.StartAt != nil {
			return *i.StartAt
		}
	case KindReminder:
		if i.NotifyAt != nil {
			return *i.NotifyAt
		}
	default:
		if i.DueAt != nil {
			return *i.DueAt
		}
	}
	return time.Time{}
}

func cloneItem(item Item) Item {
	cloneTime := func(value *time.Time) *time.Time {
		if value == nil {
			return nil
		}
		copy := *value
		return &copy
	}
	item.StartAt = cloneTime(item.StartAt)
	item.EndAt = cloneTime(item.EndAt)
	item.NotifyAt = cloneTime(item.NotifyAt)
	item.DueAt = cloneTime(item.DueAt)
	item.CancelledAt = cloneTime(item.CancelledAt)
	item.SnoozedUntil = cloneTime(item.SnoozedUntil)
	item.AlertedAt = cloneTime(item.AlertedAt)
	item.AckedAt = cloneTime(item.AckedAt)
	item.NotedAt, item.EditedAt, item.CountsFrom = cloneTime(item.NotedAt), cloneTime(item.EditedAt), cloneTime(item.CountsFrom)
	if item.AlertLeadMinutes != nil {
		lead := *item.AlertLeadMinutes
		item.AlertLeadMinutes = &lead
	}
	item.Runs = append([]Run(nil), item.Runs...)
	for index := range item.Runs {
		item.Runs[index].FinishedAt = cloneTime(item.Runs[index].FinishedAt)
	}
	return item
}

// WithoutStaleFailure drops an item-level failure that belongs to one of its
// runs: before failures stayed with their runs, a series that went on after a
// failed run kept the run's failure on the item, scheduled and failed at once.
func WithoutStaleFailure(item Item) Item {
	if item.Status != StatusFailed {
		item.FailureReason = ""
	}
	return item
}

// WithRunsFollowingWork is the item as a client reads it: a completed run whose
// agent said it needs the person (RunOutcomeNeedsYou) reads that only while the
// Work Brain keeps for it is open. Brain keeps that Work open until it, or the
// person, closes it, so a closed (or missing) Work means the ask was dealt with
// and the run reads as one that stated nothing. open says whether a run's Work
// is open; the stored outcome is the agent's word and is never rewritten.
func WithRunsFollowingWork(item Item, open func(itemID, runID string) bool) Item {
	if open == nil {
		return item
	}
	var runs []Run
	for index, run := range item.Runs {
		if run.Status != StatusCompleted || run.Outcome != RunOutcomeNeedsYou || open(item.ID, run.ID) {
			continue
		}
		if runs == nil {
			runs = append([]Run(nil), item.Runs...)
		}
		runs[index].Outcome = ""
	}
	if runs != nil {
		item.Runs = runs
	}
	return item
}

// HasNeedsYouRun says whether a run of the item still says it needs the person
// as stored.
func HasNeedsYouRun(item Item) bool {
	for _, run := range item.Runs {
		if run.Status == StatusCompleted && run.Outcome == RunOutcomeNeedsYou {
			return true
		}
	}
	return false
}

const maxResultPreviewRunes = 160

// ResultPreview is the first line of a run's result worth reading: markdown
// headings, list markers and images are dropped, and it is cut to one line.
func ResultPreview(result string) string {
	for _, line := range strings.Split(result, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimSpace(strings.TrimLeft(line, "#>"))
		for _, marker := range []string{"- ", "* ", "+ "} {
			line = strings.TrimSpace(strings.TrimPrefix(line, marker))
		}
		if line == "" || strings.HasPrefix(line, "![") || strings.HasPrefix(line, "```") || strings.HasPrefix(line, "<!--") || strings.Trim(line, "-*_=|: ") == "" {
			continue
		}
		if utf8.RuneCountInString(line) > maxResultPreviewRunes {
			line = strings.TrimSpace(string([]rune(line)[:maxResultPreviewRunes-1])) + "…"
		}
		return line
	}
	return ""
}

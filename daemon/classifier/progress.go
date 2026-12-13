package classifier

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

type WorkerProgress struct {
	// TurnID is the random identity printed in one delegated prompt. It is
	// empty for ordinary/provider-native Sessions that do not participate in
	// the delegated signal contract.
	TurnID    string
	Status    string
	Phase     string
	Attention string
	Summary   string
	// Result is the report in full when Summary (one bounded line) cut it;
	// the Work's thread shows it. Empty when the summary was whole.
	Result       string
	TaskClass    string
	EventKind    string
	DetailsJSON  string
	LeaseSeconds int
	// LeaseCapped is set by ValidateProgress when LeaseSeconds asked for more
	// than MaxProgressLease and was cut to it.
	LeaseCapped bool
	// ProgressEventID is the caller-minted logical event identity: created
	// once per logical progress submission and reused on transport retry, so
	// identical later heartbeats are distinct facts while a retry dedupes.
	// It is audit metadata for the deterministic FactID (C.3.1); the payload
	// hash is never identity.
	ProgressEventID string
}

// ProgressResultLimit bounds a report kept in full (bytes).
const ProgressResultLimit = 12000

// progressSummaryLimit bounds a report's one line (bytes).
const progressSummaryLimit = 160

// ProgressSummaryCut says a report's line is the cut its validation makes of
// a longer report (truncate: up to 160 bytes, ending "..."). A record with
// only that line and no full report kept lost the rest (reports before the
// double validation kept them), so a reader can say so instead of passing the
// line off as the whole report.
func ProgressSummaryCut(summary string) bool {
	return strings.HasSuffix(summary, "...") && len(summary) <= progressSummaryLimit && len(summary) > progressSummaryLimit-utf8.UTFMax
}

func ValidateProgress(progress WorkerProgress) (WorkerProgress, error) {
	progress.TurnID = strings.TrimSpace(progress.TurnID)
	progress.Status = strings.TrimSpace(progress.Status)
	progress.Phase = strings.TrimSpace(progress.Phase)
	progress.Attention = strings.TrimSpace(progress.Attention)
	full := strings.TrimSpace(progress.Summary)
	// A progress validated once already carries its cut summary and the full
	// report; validating it again (the control socket validates, then the
	// watcher does) keeps that report instead of losing it to the cut line.
	if result := strings.TrimSpace(progress.Result); result != "" && truncate(result, progressSummaryLimit) == full {
		full = result
	}
	progress.Summary = truncate(full, progressSummaryLimit)
	progress.Result = ""
	if progress.Summary != full {
		progress.Result = truncate(full, ProgressResultLimit)
	}
	progress.TaskClass = strings.TrimSpace(progress.TaskClass)
	progress.EventKind = strings.TrimSpace(progress.EventKind)
	progress.DetailsJSON = strings.TrimSpace(progress.DetailsJSON)
	progress.ProgressEventID = strings.TrimSpace(progress.ProgressEventID)

	if !validProgressStatus(progress.Status) {
		return WorkerProgress{}, fmt.Errorf("invalid status %q; valid values are running, done, failed, blocked", progress.Status)
	}
	if !validProgressPhase(progress.Phase) {
		// A Worker that reports its turn over ("--status done --phase done") has
		// said the one thing that matters; refusing it for the phase word would
		// leave the turn without its report and read as lost.
		if !progressStatusEndsTurn(progress.Status) {
			return WorkerProgress{}, fmt.Errorf("invalid phase %q; valid values are starting, reading, planning, working, verifying, reporting", progress.Phase)
		}
		progress.Phase = "reporting"
	}
	if !validProgressAttention(progress.Attention) {
		return WorkerProgress{}, fmt.Errorf("invalid attention %q; valid values are none, done, blocked, failed, user_input, stale", progress.Attention)
	}
	if progress.TaskClass != "" && !validProgressTaskClass(progress.TaskClass) {
		return WorkerProgress{}, fmt.Errorf("invalid task_class %q; valid values are exploration, mechanical_change, lasting_design", progress.TaskClass)
	}
	if progress.EventKind != "" && !validProgressEventKind(progress.EventKind) {
		return WorkerProgress{}, fmt.Errorf("invalid event_kind %q; valid values are progress, invariant, artifact, risk, needs_judgment, verification, done", progress.EventKind)
	}
	if progress.DetailsJSON != "" && !json.Valid([]byte(progress.DetailsJSON)) {
		return WorkerProgress{}, fmt.Errorf("details_json must be valid JSON")
	}
	if progress.LeaseSeconds < 0 {
		return WorkerProgress{}, fmt.Errorf("lease seconds must be zero or greater")
	}
	if progress.LeaseSeconds > MaxProgressLeaseSeconds {
		progress.LeaseSeconds, progress.LeaseCapped = MaxProgressLeaseSeconds, true
	}
	return progress, nil
}

// MaxProgressLease is the longest check-in a progress report can declare. A
// longer one is cut to it, not refused, so a Worker is never stuck on it: a
// Worker waiting longer stays running and renews the lease before it lapses.
const MaxProgressLease = 24 * time.Hour

// MaxProgressLeaseSeconds is MaxProgressLease in seconds, as --lease takes it.
const MaxProgressLeaseSeconds = int(MaxProgressLease / time.Second)

func ApplyProgress(worker *Worker, progress WorkerProgress, now time.Time) {
	if worker == nil {
		return
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	previousState := worker.State
	previousPhase := worker.Phase
	previousLeaseSeconds := worker.LeaseSeconds
	previousExpectedNextCheckAt := worker.ExpectedNextCheckAt
	worker.State = ProgressState(progress)
	worker.Phase = progress.Phase
	worker.Attention = progress.Attention
	worker.NeedsAttention = ProgressNeedsAttention(progress)
	worker.Summary = truncate(strings.TrimSpace(progress.Summary), 160)
	worker.TaskClass = progress.TaskClass
	worker.EventKind = progress.EventKind
	worker.DetailsJSON = progress.DetailsJSON
	worker.LeaseSeconds = progress.LeaseSeconds
	progressAt := now.UTC()
	worker.LastProgressAt = &progressAt
	if progress.LeaseSeconds > 0 {
		expected := progressAt.Add(time.Duration(progress.LeaseSeconds) * time.Second)
		worker.ExpectedNextCheckAt = &expected
	} else {
		worker.ExpectedNextCheckAt = nil
	}
	// The latest report's lease is the lease, shorter or longer than the one
	// before. A running report that declares none leaves a still-active lease
	// alone: it is a check-in, not a withdrawal.
	if progress.LeaseSeconds == 0 &&
		previousState == StateRunning &&
		worker.State == StateRunning &&
		previousPhase == worker.Phase &&
		previousExpectedNextCheckAt != nil &&
		previousExpectedNextCheckAt.After(progressAt) {
		expected := previousExpectedNextCheckAt.UTC()
		worker.ExpectedNextCheckAt = &expected
		worker.LeaseSeconds = previousLeaseSeconds
	}
	worker.UpdatedAt = progressAt
}

func ProgressState(progress WorkerProgress) WorkerState {
	switch progress.Status {
	case "done":
		return StateDone
	case "failed":
		return StateFailed
	case "blocked":
		return StateBlocked
	case "running":
		return StateRunning
	default:
		return StateUnknown
	}
}

// ProgressNeedsAttention reports whether a progress report waits on the person.
// Done is a result, not a request: it shows as finished like any ended Session
// (no Needs you row, no open-request count). Failed and blocked keep asking:
// the person likely has to act (Brain 2026-11-14).
func ProgressNeedsAttention(progress WorkerProgress) bool {
	switch progress.Status {
	case "blocked", "failed":
		return true
	}
	switch progress.Attention {
	case "blocked", "failed", "user_input", "stale":
		return true
	default:
		return false
	}
}

func validProgressStatus(value string) bool {
	switch value {
	case "running", "done", "failed", "blocked":
		return true
	default:
		return false
	}
}

func validProgressPhase(value string) bool {
	switch value {
	case "starting", "reading", "planning", "working", "verifying", "reporting":
		return true
	default:
		return false
	}
}

func validProgressAttention(value string) bool {
	switch value {
	case "none", "done", "blocked", "failed", "user_input", "stale":
		return true
	default:
		return false
	}
}

func validProgressTaskClass(value string) bool {
	switch value {
	case "exploration", "mechanical_change", "lasting_design":
		return true
	default:
		return false
	}
}

func validProgressEventKind(value string) bool {
	switch value {
	case "progress", "invariant", "artifact", "risk", "needs_judgment", "verification", "done":
		return true
	default:
		return false
	}
}

// progressStatusEndsTurn is a status that ends the Worker's turn: done,
// failed, or blocked on the person.
func progressStatusEndsTurn(status string) bool {
	return status == "done" || status == "failed" || status == "blocked"
}

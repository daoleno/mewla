package classifier

import (
	"strings"
	"testing"
	"time"
)

func TestValidateProgressAcceptsStrictValues(t *testing.T) {
	progress, err := ValidateProgress(WorkerProgress{
		Status:       "running",
		Phase:        "working",
		Attention:    "none",
		Summary:      "Adding close guard",
		TaskClass:    "lasting_design",
		EventKind:    "invariant",
		DetailsJSON:  `{"invariants":["state is durable"]}`,
		LeaseSeconds: 900,
	})
	if err != nil {
		t.Fatalf("ValidateProgress returned error: %v", err)
	}
	if progress.Status != "running" || progress.Phase != "working" || progress.Attention != "none" {
		t.Fatalf("progress = %#v", progress)
	}
	if progress.Summary != "Adding close guard" || progress.LeaseSeconds != 900 {
		t.Fatalf("progress metadata = %#v", progress)
	}
	if progress.TaskClass != "lasting_design" || progress.EventKind != "invariant" || progress.DetailsJSON == "" {
		t.Fatalf("semantic progress metadata = %#v", progress)
	}
}

func TestValidateProgressRejectsAliasesAndCamelCaseLeaseIsNotAField(t *testing.T) {
	cases := []WorkerProgress{
		{Status: "completed", Phase: "working", Attention: "none"},
		{Status: "running", Phase: "coding", Attention: "none"},
		{Status: "running", Phase: "working", Attention: "waiting"},
		{Status: "RUNNING", Phase: "working", Attention: "none"},
		{Status: "running", Phase: "working", Attention: "none", LeaseSeconds: -1},
		{Status: "running", Phase: "working", Attention: "none", TaskClass: "bugfix"},
		{Status: "running", Phase: "working", Attention: "none", EventKind: "checkpoint"},
		{Status: "running", Phase: "working", Attention: "none", DetailsJSON: `{"broken"`},
	}

	for _, progress := range cases {
		if got, err := ValidateProgress(progress); err == nil {
			t.Fatalf("ValidateProgress(%#v) = %#v, want error", progress, got)
		}
	}
}

func TestApplyProgressUpdatesLifecycleFields(t *testing.T) {
	now := time.Date(2026, 6, 8, 9, 0, 0, 0, time.UTC)
	worker := &Worker{
		ID:      "mewla-worker-worker:@1",
		State:   StateRunning,
		Summary: "previous",
	}

	ApplyProgress(worker, WorkerProgress{
		Status:       "blocked",
		Phase:        "working",
		Attention:    "user_input",
		Summary:      "Need confirmation",
		TaskClass:    "lasting_design",
		EventKind:    "needs_judgment",
		DetailsJSON:  `{"question":"root design or patch"}`,
		LeaseSeconds: 300,
	}, now)

	if worker.State != StateBlocked {
		t.Fatalf("agent state = %q", worker.State)
	}
	if worker.Phase != "working" || worker.Attention != "user_input" || !worker.NeedsAttention {
		t.Fatalf("worker progress fields = %#v", worker)
	}
	if worker.Summary != "Need confirmation" {
		t.Fatalf("summary = %q", worker.Summary)
	}
	if worker.TaskClass != "lasting_design" || worker.EventKind != "needs_judgment" || worker.DetailsJSON == "" {
		t.Fatalf("semantic progress fields = %#v", worker)
	}
	if worker.LastProgressAt == nil || !worker.LastProgressAt.Equal(now) {
		t.Fatalf("last progress = %#v, want %s", worker.LastProgressAt, now)
	}
	if worker.ExpectedNextCheckAt == nil || !worker.ExpectedNextCheckAt.Equal(now.Add(300*time.Second)) {
		t.Fatalf("next check = %#v", worker.ExpectedNextCheckAt)
	}
}

func TestApplyProgressLatestLeaseWinsShorterOrLonger(t *testing.T) {
	start := time.Date(2026, 8, 3, 10, 0, 0, 0, time.UTC)
	longDeadline := start.Add(999999 * time.Second)
	worker := &Worker{
		State:               StateRunning,
		Phase:               "working",
		LeaseSeconds:        999999,
		ExpectedNextCheckAt: &longDeadline,
	}

	// Same state and phase, shorter lease: the shorter one applies.
	at := start.Add(time.Minute)
	ApplyProgress(worker, WorkerProgress{
		Status: "running", Phase: "working", Attention: "none", Summary: "Shortened", LeaseSeconds: 300,
	}, at)
	if worker.ExpectedNextCheckAt == nil || !worker.ExpectedNextCheckAt.Equal(at.Add(300*time.Second)) {
		t.Fatalf("shorter lease did not apply: next check %#v", worker.ExpectedNextCheckAt)
	}
	if worker.LeaseSeconds != 300 {
		t.Fatalf("lease seconds = %d, want 300", worker.LeaseSeconds)
	}

	// Longer applies too.
	at = start.Add(2 * time.Minute)
	ApplyProgress(worker, WorkerProgress{
		Status: "running", Phase: "working", Attention: "none", Summary: "Longer", LeaseSeconds: 3600,
	}, at)
	if worker.ExpectedNextCheckAt == nil || !worker.ExpectedNextCheckAt.Equal(at.Add(time.Hour)) || worker.LeaseSeconds != 3600 {
		t.Fatalf("longer lease: next check %#v, lease %d", worker.ExpectedNextCheckAt, worker.LeaseSeconds)
	}

	// A running report that declares no lease keeps the one still running.
	kept := *worker.ExpectedNextCheckAt
	ApplyProgress(worker, WorkerProgress{
		Status: "running", Phase: "working", Attention: "none", Summary: "No lease",
	}, start.Add(3*time.Minute))
	if worker.ExpectedNextCheckAt == nil || !worker.ExpectedNextCheckAt.Equal(kept) || worker.LeaseSeconds != 3600 {
		t.Fatalf("no-lease report changed the lease: %#v, %d", worker.ExpectedNextCheckAt, worker.LeaseSeconds)
	}
}

func TestValidateProgressCapsLeaseAtTwentyFourHours(t *testing.T) {
	base := WorkerProgress{Status: "running", Phase: "working", Attention: "none", Summary: "Waiting"}

	over := base
	over.LeaseSeconds = 999999
	got, err := ValidateProgress(over)
	if err != nil {
		t.Fatalf("a long lease must be cut, not refused: %v", err)
	}
	if got.LeaseSeconds != 86400 || !got.LeaseCapped {
		t.Fatalf("lease = %d capped=%v, want 86400 capped", got.LeaseSeconds, got.LeaseCapped)
	}

	atCap := base
	atCap.LeaseSeconds = 86400
	got, err = ValidateProgress(atCap)
	if err != nil || got.LeaseSeconds != 86400 || got.LeaseCapped {
		t.Fatalf("lease at the cap = %d capped=%v err=%v, want 86400 not capped", got.LeaseSeconds, got.LeaseCapped, err)
	}
}

func TestProgressNeedsAttentionIncludesFailedBlockedAndAsks(t *testing.T) {
	for _, progress := range []WorkerProgress{
		{Status: "failed", Attention: "none"},
		{Status: "failed", Attention: "failed"},
		{Status: "blocked", Attention: "none"},
		{Status: "running", Attention: "user_input"},
		{Status: "running", Attention: "blocked"},
		{Status: "running", Attention: "stale"},
	} {
		if !ProgressNeedsAttention(progress) {
			t.Fatalf("ProgressNeedsAttention(%#v) = false, want true", progress)
		}
	}
	if ProgressNeedsAttention(WorkerProgress{Status: "running", Attention: "none"}) {
		t.Fatal("normal running progress should not need attention")
	}
}

// A Session that reports done has a result, not a request: no Needs you row, no Answer, no open-request count. It
// reads as finished like any ended Session (Brain 2026-11-14).
func TestProgressDoneIsAResultNotARequest(t *testing.T) {
	for _, progress := range []WorkerProgress{
		{Status: "done", Attention: "done"},
		{Status: "done", Attention: "none"},
		{Status: "done"},
		{Status: "running", Attention: "done"},
	} {
		if ProgressNeedsAttention(progress) {
			t.Fatalf("ProgressNeedsAttention(%#v) = true, want false", progress)
		}
	}
	worker := &Worker{ID: "w", State: StateRunning}
	ApplyProgress(worker, WorkerProgress{Status: "done", Phase: "reporting", Attention: "done", Summary: "Shipped"}, time.Time{})
	if worker.State != StateDone || worker.NeedsAttention {
		t.Fatalf("done progress = state %s needs_attention %v, want done without needs_attention", worker.State, worker.NeedsAttention)
	}
}

// The control socket validates a report and the watcher validates it again;
// the second pass must keep the full report the first one set aside.
func TestValidateProgressTwiceKeepsTheFullReport(t *testing.T) {
	long := strings.Repeat("Gate ran green on most suites. ", 8) + "The last sentence names marker R-9."
	once, err := ValidateProgress(WorkerProgress{TurnID: "turn:x", Status: "done", Phase: "reporting", Attention: "done", Summary: long})
	if err != nil {
		t.Fatal(err)
	}
	twice, err := ValidateProgress(once)
	if err != nil {
		t.Fatal(err)
	}
	if twice.Result != strings.TrimSpace(long) || twice.Summary != once.Summary || len(twice.Summary) > 160 {
		t.Fatalf("second pass: summary %q, result %q", twice.Summary, twice.Result)
	}
	short, _ := ValidateProgress(WorkerProgress{TurnID: "turn:x", Status: "done", Phase: "reporting", Attention: "done", Summary: "short", Result: "something else entirely"})
	if short.Result != "" || short.Summary != "short" {
		t.Fatalf("a result that the summary does not cut from is not kept: %+v", short)
	}
}

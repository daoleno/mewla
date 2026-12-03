package classifier

import (
	"testing"
	"time"
)

func TestMergeProgressAndClassification_RunningWithoutLeaseIsNotDurable(t *testing.T) {
	now := time.Date(2026, 7, 12, 12, 0, 0, 0, time.UTC)
	progressAt := now
	worker := &Worker{
		PaneAlive:      true,
		State:          StateRunning,
		Summary:        "No lease",
		LastProgressAt: &progressAt,
		LeaseSeconds:   0,
	}
	got, _ := MergeProgressAndClassification(worker, StateUnknown, "idle", now)
	if got != StateUnknown {
		t.Fatalf("state = %q, want unknown when running progress has no lease", got)
	}
}

func TestMergeProgressAndClassification_PriorityTable(t *testing.T) {
	now := time.Date(2026, 7, 12, 12, 0, 0, 0, time.UTC)
	progressAt := now.Add(-time.Minute)
	activeLease := now.Add(2 * time.Minute)
	expiredLease := now.Add(-time.Minute)

	tests := []struct {
		name       string
		worker     *Worker
		classified WorkerState
		want       WorkerState
	}{
		{
			name: "classify blocked overrides active running lease",
			worker: &Worker{
				PaneAlive:           true,
				State:               StateRunning,
				Summary:             "working",
				LastProgressAt:      &progressAt,
				ExpectedNextCheckAt: &activeLease,
			},
			classified: StateBlocked,
			want:       StateBlocked,
		},
		{
			name: "active running lease outranks classify failed",
			worker: &Worker{
				PaneAlive:           true,
				State:               StateRunning,
				Summary:             "working",
				LastProgressAt:      &progressAt,
				ExpectedNextCheckAt: &activeLease,
			},
			classified: StateFailed,
			want:       StateRunning,
		},
		{
			name: "classify blocked overrides sticky done",
			worker: &Worker{
				PaneAlive:      true,
				State:          StateDone,
				Summary:        "Was done",
				LastProgressAt: &progressAt,
			},
			classified: StateBlocked,
			want:       StateBlocked,
		},
		{
			name: "sticky done outranks classify failed",
			worker: &Worker{
				PaneAlive:      true,
				State:          StateDone,
				Summary:        "Was done",
				LastProgressAt: &progressAt,
			},
			classified: StateFailed,
			want:       StateDone,
		},
		{
			name: "classify unknown keeps sticky done",
			worker: &Worker{
				PaneAlive:      true,
				State:          StateDone,
				Summary:        "Delegated finished",
				LastProgressAt: &progressAt,
			},
			classified: StateUnknown,
			want:       StateDone,
		},
		{
			name: "classify unknown keeps sticky failed",
			worker: &Worker{
				PaneAlive:      true,
				State:          StateFailed,
				Summary:        "Boom",
				LastProgressAt: &progressAt,
			},
			classified: StateUnknown,
			want:       StateFailed,
		},
		{
			name: "expired running + classify unknown => unknown",
			worker: &Worker{
				PaneAlive:           true,
				State:               StateRunning,
				Summary:             "stale running",
				LastProgressAt:      &progressAt,
				ExpectedNextCheckAt: &expiredLease,
			},
			classified: StateUnknown,
			want:       StateUnknown,
		},
		{
			name: "alive pane with no progress stays classified unknown",
			worker: &Worker{
				PaneAlive: true,
				State:     StateUnknown,
			},
			classified: StateUnknown,
			want:       StateUnknown,
		},
		{
			name: "dead pane uses classified done",
			worker: &Worker{
				PaneAlive:           false,
				State:               StateRunning,
				LastProgressAt:      &progressAt,
				ExpectedNextCheckAt: &activeLease,
			},
			classified: StateDone,
			want:       StateDone,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := MergeProgressAndClassification(tt.worker, tt.classified, "detail", now)
			if got != tt.want {
				t.Fatalf("state = %q, want %q", got, tt.want)
			}
		})
	}
}

// Grok always-approve chrome must classify as Unknown so an active progress
// lease can keep the session Running instead of being wiped as blocked.
func TestResolveSessionStatus_GrokAlwaysApproveChromeKeepsRunningLease(t *testing.T) {
	now := time.Date(2026, 7, 12, 12, 0, 0, 0, time.UTC)
	progressAt := now.Add(-30 * time.Second)
	leaseUntil := now.Add(270 * time.Second)
	worker := &Worker{
		PaneAlive:           true,
		State:               StateRunning,
		Summary:             "Reading delegated lifecycle",
		Command:             "grok",
		LastProgressAt:      &progressAt,
		ExpectedNextCheckAt: &leaseUntil,
		LeaseSeconds:        300,
		Delegated:           true,
	}
	lines := []string{
		"│ ❯                                                                        │",
		"╰─────────────────────────────────────── Grok 4.5 (high) · always-approve ─╯",
		"Shift+Tab:mode  │  Ctrl+c:cancel  │  Ctrl+x:shortcuts",
	}
	classified, classifiedSummary := Classify(true, lines, worker.Command)
	if classified != StateUnknown {
		t.Fatalf("classified = %q (%q), want unknown for always-approve chrome", classified, classifiedSummary)
	}
	got, summary := ResolveSessionStatus(worker, classified, classifiedSummary, now, ActivitySignal{})
	if got != StateRunning {
		t.Fatalf("resolved = %q, want running under lease", got)
	}
	if summary != "Reading delegated lifecycle" {
		t.Fatalf("summary = %q", summary)
	}
}

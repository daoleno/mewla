package classifier

import (
	"testing"

	"pgregory.net/rapid"
)

// Bug cf9ea7adf: a Session reporting --status done or --attention done was
// marked needs_attention, so a finished result showed as a "Needs you" request.
// Property: "done" asks nothing: for any report, saying done (as status,
// attention or both) needs attention exactly when the same report without the
// done does, while a blocked or failed status still asks.
func TestPropProgressDoneAsksNothing(t *testing.T) {
	values := []string{"", "running", "done", "failed", "blocked", "user_input", "stale", "none", "other"}
	rapid.Check(t, func(t *rapid.T) {
		report := WorkerProgress{
			Status:    rapid.SampledFrom(values).Draw(t, "status"),
			Attention: rapid.SampledFrom(values).Draw(t, "attention"),
			Summary:   rapid.String().Draw(t, "summary"),
		}
		withoutDone := report
		if withoutDone.Status == "done" {
			withoutDone.Status = ""
		}
		if withoutDone.Attention == "done" {
			withoutDone.Attention = ""
		}
		if got, want := ProgressNeedsAttention(report), ProgressNeedsAttention(withoutDone); got != want {
			t.Fatalf("status %q attention %q: needs attention %v, without the done %v", report.Status, report.Attention, got, want)
		}
		if (report.Status == "blocked" || report.Status == "failed") && !ProgressNeedsAttention(report) {
			t.Fatalf("status %q no longer asks", report.Status)
		}
	})
}

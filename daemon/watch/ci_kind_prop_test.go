package watch

import (
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bug 1de859f9e: GitHub ends a run "failure" when a job never got a runner
// (no macOS arm64 capacity), and Watch made it a red CI though nothing of the
// project ran. Property: for any workflow history, a failed or timed-out run
// whose unsuccessful jobs never got a runner is a wait, never a red CI (one
// that ran is red); a success is a pass exactly when it comes after the
// workflow's latest open mark, red or waiting, with no pass since.
func TestPropCIRunThatNeverGotARunnerIsAWait(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	at := func(t *rapid.T, label string) time.Time {
		if rapid.Bool().Draw(t, label+" set") {
			return base.Add(time.Duration(rapid.IntRange(1, 50).Draw(t, label)) * time.Hour)
		}
		return time.Time{}
	}
	rapid.Check(t, func(t *rapid.T) {
		name := "CI"
		lastFailed := map[string]time.Time{}
		lastPassed := map[string]time.Time{}
		lastWaiting := map[string]time.Time{}
		if v := at(t, "failed"); !v.IsZero() {
			lastFailed[name] = v
		}
		if v := at(t, "passed"); !v.IsZero() {
			lastPassed[name] = v
		}
		if v := at(t, "waiting"); !v.IsZero() {
			lastWaiting[name] = v
		}
		run := githubRun{Name: name, UpdatedAt: base.Add(time.Duration(rapid.IntRange(0, 60).Draw(t, "run at")) * time.Hour)}

		run.Conclusion = rapid.SampledFrom([]string{"failure", "timed_out"}).Draw(t, "failed conclusion")
		noRunner := rapid.Bool().Draw(t, "never got a runner")
		got := ciKind(run, lastFailed, lastPassed, lastWaiting, func() bool { return noRunner })
		if noRunner && got != "ci_waiting" || !noRunner && got != kindCIFailed {
			t.Fatalf("a %s run, never got a runner %v, is %q", run.Conclusion, noRunner, got)
		}

		run.Conclusion = "success"
		open := lastFailed[name]
		if lastWaiting[name].After(open) {
			open = lastWaiting[name]
		}
		want := !open.IsZero() && run.UpdatedAt.After(open) && !lastPassed[name].After(open)
		got = ciKind(run, lastFailed, lastPassed, lastWaiting, func() bool { return false })
		if (got == kindCIPassed) != want {
			t.Fatalf("a success at %s with failed %s waiting %s passed %s is %q", run.UpdatedAt, lastFailed[name], lastWaiting[name], lastPassed[name], got)
		}
	})
}

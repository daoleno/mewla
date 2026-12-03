package brain

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bug 0ee43ebea: the progress judge waited for 20 s without a newer report,
// so a Worker reporting more often than that was never judged while it ran.
// Property: whatever the cadence of a Work's reports, its first judgment is
// due no later than 45 s after its first unjudged report, and never before
// a report arrived.
func TestPropProgressJudgedWithinMaxWait(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		start := time.Date(2026, 11, 13, 9, 0, 0, 0, time.UTC)
		now := start
		service := NewService(nil, nil, nil)
		service.now = func() time.Time { return now }
		service.SetProgressAsker(func(context.Context, string, string, string) (json.RawMessage, float64, error) {
			return nil, 0, nil
		})
		// One report in every `every` seconds on average: chatty Workers report
		// more often than the 20 s quiet gap.
		every := rapid.IntRange(1, 40).Draw(t, "every")
		if service.nextProgressDue() != "" {
			t.Fatal("due with no report")
		}
		first := time.Time{}
		for second := 0; second <= 120; second++ {
			now = start.Add(time.Duration(second) * time.Second)
			report := second == 0 || rapid.IntRange(1, every).Draw(t, "report this second") == 1
			if report {
				if first.IsZero() {
					first = now
				}
				service.requestProgress("work-1", "turn-1", false)
			}
			if service.nextProgressDue() == "work-1" {
				return
			}
			if !first.IsZero() && now.Sub(first) >= 45*time.Second {
				t.Fatalf("reports since %s (one in %d s): still not judged %s later", first.Format("15:04:05"), every, now.Sub(first))
			}
		}
	})
}

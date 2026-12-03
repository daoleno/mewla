package watch

import (
	"fmt"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"pgregory.net/rapid"
)

// Bug 1b2a063b9: any accepted Work tied to a problem fixed it, the Work the
// problem merely happened in included, and the acceptance time was read from
// Work.UpdatedAt, which every lifecycle projection stamps. Property: for any
// problem and linked Works, applyWorkState marks the problem fixed only when a
// Work linked to fix it (context, brain, user or subject) was accepted after
// the problem was last seen, and the fix time is the latest such acceptance.
func TestPropOnlyWorkForAProblemFixesItWhenItClosed(t *testing.T) {
	base := time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC)
	at := func(t *rapid.T, label string) time.Time {
		return base.Add(time.Duration(rapid.IntRange(0, 100).Draw(t, label)) * time.Minute)
	}
	fixes := map[string]bool{LinkContext: true, LinkBrain: true, LinkUser: true, LinkSubject: true}
	rapid.Check(t, func(t *rapid.T) {
		problem := &Problem{
			Status:   rapid.SampledFrom([]string{StatusNew, StatusConfirmed, StatusRecurred}).Draw(t, "status"),
			LastSeen: at(t, "last seen"),
		}
		byID := map[string]brain.Work{}
		closed := map[string]time.Time{}
		for i := range rapid.IntRange(1, 4).Draw(t, "works") {
			id := fmt.Sprintf("work-%d", i)
			problem.Works = append(problem.Works, WorkLink{WorkID: id,
				By: rapid.SampledFrom([]string{LinkSubject, LinkEvidence, LinkMention, LinkContext, LinkBrain, LinkUser}).Draw(t, "by")})
			byID[id] = brain.Work{ID: id,
				Status:    rapid.SampledFrom([]brain.WorkStatus{brain.WorkDone, brain.WorkCancelled}).Draw(t, "work status"),
				UpdatedAt: at(t, "updated")}
			closed[id] = at(t, "closed")
		}
		var want time.Time
		for _, link := range problem.Works {
			work := byID[link.WorkID]
			if work.Status == brain.WorkDone && fixes[link.By] && closed[work.ID].After(problem.LastSeen) && closed[work.ID].After(want) {
				want = closed[work.ID]
			}
		}
		applyWorkState(problem, byID, func(work brain.Work) time.Time { return closed[work.ID] }, base.Add(200*time.Minute))
		switch {
		case want.IsZero() && problem.Status == StatusFixed:
			t.Fatalf("fixed at %s by Work none of which was opened for it or closed after it was last seen at %s: %+v", problem.FixedAt, problem.LastSeen, problem.Works)
		case !want.IsZero() && (problem.Status != StatusFixed || !problem.FixedAt.Equal(want)):
			t.Fatalf("status %s fixed at %s, want fixed at %s", problem.Status, problem.FixedAt, want)
		}
	})
}

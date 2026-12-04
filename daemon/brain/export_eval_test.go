package brain

import (
	"context"
	"encoding/json"
	"time"

	"github.com/daoleno/mewla/daemon/work"
)

// LeftoversForEval asks the progress judge, through ask, what a Work closed
// done left undone, from the same brief the daemon builds (leftovers_eval_test.go).
func LeftoversForEval(ctx context.Context, ask ProgressAskFunc, title, objective, line string, events []WorkEvent, files map[string]string) ([]string, string, error) {
	now := time.Now().UTC()
	item := Work{ID: "eval", Title: title, Objective: objective, Status: WorkDone, CreatedAt: now.Add(-time.Hour),
		Progress: &WorkProgress{Stage: ProgressMoving, Outcomes: []ProgressOutcome{{ID: "o1", Text: title, Weight: 1, State: OutcomeDoing}}},
		Shown:    &WorkShown{Title: title, Line: line, Status: "active"}}
	for index := range events {
		events[index].CreatedAt = now.Add(-time.Duration(len(events)-index) * time.Minute)
	}
	brief, _ := buildProgressBrief(item, work.CodexConversation{}, events, files, now)
	brief += buildShownContext(item, nil, nil, now, "")
	raw, _, err := ask(ctx, progressInstructions, brief, progressSchema)
	if err != nil {
		return nil, "", err
	}
	var verdict progressVerdict
	if err := json.Unmarshal(raw, &verdict); err != nil {
		return nil, "", err
	}
	return verdict.Leftovers, verdict.Reason, nil
}

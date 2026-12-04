package brain

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/daoleno/mewla/daemon/work"
)

// LeftoversForEval asks the progress judge, through ask, what a Work closed
// done left undone, from the same brief the daemon builds (leftovers_eval_test.go).
func LeftoversForEval(ctx context.Context, ask ProgressAskFunc, title, objective, line string, events []WorkEvent, files map[string]string, open []string, workID string, note WorkspaceNote) ([]string, string, error) {
	now := time.Now().UTC()
	if workID == "" {
		workID = "eval"
	}
	item := Work{ID: workID, Title: title, Objective: objective, Status: WorkDone, CreatedAt: now.Add(-time.Hour),
		Progress: &WorkProgress{Stage: ProgressMoving, Outcomes: []ProgressOutcome{{ID: "o1", Text: title, Weight: 1, State: OutcomeDoing}}},
		Shown:    &WorkShown{Title: title, Line: line, Status: "active"}}
	for index := range events {
		events[index].CreatedAt = now.Add(-time.Duration(len(events)-index) * time.Minute)
	}
	brief, _ := buildProgressBrief(item, work.CodexConversation{}, events, files, now)
	var others []Work
	for index, title := range open {
		others = append(others, Work{ID: fmt.Sprintf("open-%d", index), Title: title, Status: WorkRunning})
	}
	brief += openWorksContext(item, others) + buildShownContext(item, nil, nil, now, "") + noteCompactionContext(item, note)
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

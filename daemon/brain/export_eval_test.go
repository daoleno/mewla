package brain

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	brief, _ := buildProgressBrief(item, work.CodexConversation{}, nil, events, files, now)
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

// AcceptanceReplay is one acceptance read of a real Work as it stood at a
// claim (acceptance_replay_test.go).
type AcceptanceReplay struct {
	WorkID   string   `json:"work_id"`
	Title    string   `json:"title"`
	Claim    string   `json:"claim"`
	Relayed  bool     `json:"relayed,omitempty"`
	ClosedBy string   `json:"closed_by,omitempty"`
	Reason   string   `json:"close_reason,omitempty"`
	Checked  string   `json:"checked"`
	Gap      string   `json:"gap"`
	Why      string   `json:"why"`
	Late     []string `json:"late_files,omitempty"` // files read as they are now, written after the claim
	Prompt   string   `json:"-"`
}

// AcceptanceReplayForEval reads, through ask, the claim the daemon would read
// on workID at at, from store (a copy of a real Brain database) and the Brain
// workspace at workspace (its files read through pin, which may cut what was
// written after the claim). read is false when the daemon would read no
// claim of that Work then.
func AcceptanceReplayForEval(ctx context.Context, ask ProgressAskFunc, store *Store, workspace, workID string, at time.Time,
	pin func(path, text string) string) (AcceptanceReplay, bool, error) {
	claims, err := store.acceptanceClaims(at)
	if err != nil {
		return AcceptanceReplay{}, false, err
	}
	var claim acceptanceClaim
	for _, candidate := range claims {
		if candidate.WorkID == workID {
			claim = candidate
		}
	}
	if claim.Key == "" {
		return AcceptanceReplay{}, false, nil
	}
	service := &Service{store: store, now: func() time.Time { return at }}
	item, ok := service.workByID(workID)
	if !ok {
		return AcceptanceReplay{}, false, fmt.Errorf("work %s not found", workID)
	}
	// The brief names files by their real paths: match them against the
	// real workspace, read only.
	paths := &Service{store: &Store{Root: filepath.Dir(workspace)}}
	events, _ := store.ListWorkEvents(workID)
	objective := strings.TrimSpace(lifecycleSuffix.ReplaceAllString(item.Objective, ""))
	files := map[string]string{}
	var late []string
	for _, path := range paths.briefFiles(objective, item.ContextRef, lastResult(eventsUntil(events, at))) {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if info, err := os.Stat(path); err == nil && info.ModTime().After(at) {
			late = append(late, path)
		}
		files[path] = pin(path, string(raw))
	}
	var bars acceptanceBars
	policy := filepath.Join(workspace, "policies", "delegation.md")
	if override := os.Getenv("MEWLA_ACCEPTANCE_POLICY"); override != "" {
		policy = override // a policy text not yet in the workspace
	}
	if raw, err := os.ReadFile(policy); err == nil {
		bars.Policy = markdownSection(string(raw), "## Review")
	}
	if raw, err := os.ReadFile(filepath.Join(workspace, "profile.md")); err == nil {
		bars.Profile = string(raw)
	}
	prompt := service.acceptanceInput(item, claim, at, files, bars)
	replay := AcceptanceReplay{WorkID: workID, Title: item.Title, Claim: claim.Key, Relayed: claim.Relayed, ClosedBy: claim.ClosedBy,
		Reason: claim.Reason, Late: late, Prompt: prompt}
	raw, _, err := ask(ctx, acceptanceInstructions, prompt, acceptanceSchema)
	if err != nil {
		return replay, true, err
	}
	verdict, err := parseAcceptanceVerdict(raw)
	if err != nil {
		return replay, true, err
	}
	replay.Checked, replay.Gap, replay.Why = verdict.Checked, verdict.Gap, verdict.Reason
	return replay, true, nil
}

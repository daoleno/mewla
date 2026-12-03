package work

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bug 4e38ec8d1: a Codex turn interrupted without a terminal row kept the
// conversation's Activity on its own running clock forever, even after newer
// turns started and finished. Property: for any rollout of turns, each ended
// by task_complete, turn_aborted or nothing (interrupted), the Activity is the
// latest started turn's: its id, its start, and settled exactly when that turn
// ended.
func TestPropCodexActivityFollowsLatestTurn(t *testing.T) {
	dir := t.TempDir()
	rapid.Check(t, func(t *rapid.T) {
		at := time.Date(2026, 5, 20, 10, 0, 0, 0, time.UTC)
		var lines []string
		record := func(kind, turn string) {
			raw, _ := json.Marshal(map[string]any{
				"type": "event_msg", "timestamp": at.Format(time.RFC3339),
				"payload": map[string]any{"type": kind, "turn_id": turn},
			})
			lines = append(lines, string(raw))
		}
		turns := rapid.IntRange(1, 6).Draw(t, "turns")
		var lastTurn, lastStart, lastEnd string
		for index := 0; index < turns; index++ {
			at = at.Add(time.Duration(rapid.IntRange(1, 300).Draw(t, "gap seconds")) * time.Second)
			lastTurn, lastStart, lastEnd = fmt.Sprintf("turn-%d", index), at.Format(time.RFC3339), ""
			record("task_started", lastTurn)
			switch rapid.IntRange(0, 2).Draw(t, "ending") {
			case 0:
				at = at.Add(time.Duration(rapid.IntRange(1, 60).Draw(t, "run seconds")) * time.Second)
				lastEnd = at.Format(time.RFC3339)
				record("task_complete", lastTurn)
			case 1:
				at = at.Add(time.Duration(rapid.IntRange(1, 60).Draw(t, "run seconds")) * time.Second)
				lastEnd = at.Format(time.RFC3339)
				record("turn_aborted", lastTurn)
			}
		}
		path := filepath.Join(dir, "rollout.jsonl")
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := parseCodexConversation(path)
		if err != nil {
			t.Fatal(err)
		}
		activity := got.Activity
		if activity == nil || !strings.Contains(activity.ID, lastTurn) || activity.StartedAt != lastStart {
			t.Fatalf("latest turn %s started %s, Activity %#v", lastTurn, lastStart, activity)
		}
		if settled := activity.Status != ProviderActivityRunning; settled != (lastEnd != "") || activity.SettledAt != lastEnd {
			t.Fatalf("latest turn %s ended at %q, Activity %s settled at %q", lastTurn, lastEnd, activity.Status, activity.SettledAt)
		}
	})
}

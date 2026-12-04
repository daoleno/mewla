package brain_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/watch"
)

// The leftovers eval asks the real progress judge, with the person's own
// agent CLI, what invented Works closed done left undone. It calls a model
// (one call per case), so it runs only when asked:
//
//	MEWLA_LEFTOVERS_EVAL=1 go test ./brain -run TestLeftoversEval -v -timeout 20m
//
// A leftover is a step nobody owns yet: not one the close reason hands to
// another Work, nor one a person outside Mewla was already told to do. It is
// a step someone must still do; a check the result already
// shows done, or something only nice to know, is not (12-04: two such cases
// reached Brain's no-owner list).
func TestLeftoversEval(t *testing.T) {
	if os.Getenv("MEWLA_LEFTOVERS_EVAL") != "1" {
		t.Skip("calls a model; set MEWLA_LEFTOVERS_EVAL=1 to run")
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "leftovers_eval.json"))
	if err != nil {
		t.Fatal(err)
	}
	var set struct {
		Cases []struct {
			ID         string            `json:"id"`
			Expect     string            `json:"expect"` // none | some
			Title      string            `json:"title"`
			Objective  string            `json:"objective"`
			Line       string            `json:"line"`
			Result     string            `json:"result"`
			Closed     string            `json:"closed"` // Brain's close reason, when it gave one
			Files      map[string]string `json:"files"`
			Open       []string          `json:"open"`        // titles of the other open Works
			WorkID     string            `json:"work_id"`     // a compaction Work's id, when the case is one
			NoteBytes  int64             `json:"note_bytes"`  // its note's size now
			NoteBudget int64             `json:"note_budget"` // and budget
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatal(err)
	}
	asker := watch.NewAsker(watch.AskerOptions{
		Task: "Work progress", Workdir: t.TempDir(), Preferred: func() string { return "claude" }, BudgetUSD: "0.5", Effort: "low",
	})
	ask := func(ctx context.Context, system, prompt, schema string) (json.RawMessage, float64, error) {
		answer, usage, err := asker.Ask(ctx, system, prompt, schema)
		return answer, usage.CostUSD, err
	}
	wrong := 0
	for _, c := range set.Cases {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		events := []brain.WorkEvent{{Kind: "turn_lost", SourceName: "worker", Summary: c.Result}}
		if c.Closed != "" {
			events = append(events, brain.WorkEvent{Kind: "brain.work_closed", SourceName: "brain", Summary: c.Closed})
		}
		leftovers, reason, err := brain.LeftoversForEval(ctx, ask, c.Title, c.Objective, c.Line, events, c.Files, c.Open, c.WorkID, brain.WorkspaceNote{Bytes: c.NoteBytes, BudgetBytes: c.NoteBudget})
		cancel()
		if err != nil {
			t.Errorf("%s: %v", c.ID, err)
			continue
		}
		got := "none"
		if len(leftovers) > 0 {
			got = "some"
		}
		if got != c.Expect {
			wrong++
		}
		t.Logf("%s expect=%s got=%s leftovers=%q reason=%s", c.ID, c.Expect, got, leftovers, reason)
	}
	if wrong > 0 {
		t.Errorf("%d of %d cases wrong", wrong, len(set.Cases))
	}
}

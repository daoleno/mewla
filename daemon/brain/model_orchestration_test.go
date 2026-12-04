package brain

import (
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
)

func TestUnknownSendRestartAllowsModelRetryAndDoesNotReviveOlderInput(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateWork(Work{Title: "unknown send", Objective: "model chooses retry"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-time.Second)
	first := delegatedSubmissionCandidate(item.ID, "worker", "turn-old", "first", at)
	first.SignalProtocol = true
	if _, _, err := store.PrepareInputAdmission(first); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkInputAdmissionAmbiguous("worker", "turn-old", "transport response lost"); err != nil {
		t.Fatal(err)
	}
	store, err = NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	second := delegatedSubmissionCandidate(item.ID, "worker", "turn-retry", "Brain chose retry", at)
	second.SignalProtocol = true
	if _, _, err := store.PrepareInputAdmission(second); err != nil {
		t.Fatal(err)
	}
	store, err = NewStore(root)
	if err != nil {
		t.Fatalf("restart with ambiguous original and prepared retry: %v", err)
	}
	if err := store.MarkInputAdmissionAmbiguous("worker", "turn-retry", "retry response also lost"); err != nil {
		t.Fatal(err)
	}
	store, err = NewStore(root)
	if err != nil {
		t.Fatalf("restart with both outcomes ambiguous: %v", err)
	}
	if result, err := store.ApplyDelegatedTurnProgress(watcher.TurnFact{SessionID: "worker", TurnID: "turn-retry", Class: watcher.EvidenceControl,
		Kind: "done", SourceID: "retry-report", Summary: "retry verified", At: at.Add(time.Second)}); err != nil || !result.Matched {
		t.Fatalf("retry=%+v %v", result, err)
	}
	if result, err := store.ApplyDelegatedTurnProgress(watcher.TurnFact{SessionID: "worker", TurnID: "turn-old", Class: watcher.EvidenceControl,
		Kind: "done", SourceID: "late-old-report", Summary: "late original result", At: at.Add(time.Second)}); err != nil || result.Matched {
		t.Fatalf("old input revived: %+v %v", result, err)
	}
	state, _ := store.FSM().State(lifecycle.WorkID(item.ID))
	if state.Attempt != nil || state.Review == nil || state.Review.Ref != "turn-retry" || state.LastSummary != "retry verified" {
		t.Fatalf("current model-directed result replaced: %+v", state)
	}
}

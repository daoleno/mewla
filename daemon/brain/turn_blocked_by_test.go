package brain

import (
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/watcher"
)

// The turn keeps which report blocked it, across a restart of the store, so a
// daemon started again knows a Blocked turn was its pane gate's (12-08: a
// reload left an answered Worker "Waiting for your choice"). Any other report
// that moves the turn clears it.
func TestTurnKeepsTheReportThatBlockedIt(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC()
	store.now = func() time.Time { return base }
	item := createSignalTestWork(t, store, "reviewer login", "worker")
	sessionID, turnID := "worker", "turn:blocked-by"
	if _, created, err := store.PrepareInputAdmission(watcher.InputAdmission{
		WorkID: item.ID, SessionID: sessionID, ProposedTurnID: turnID, Receipt: turnID,
		PayloadSHA256: pendingSubmissionDigest("brief"), ProcessIdentity: "proc", PaneGeneration: "pane",
		AcceptedAt: base, Mode: watcher.InputAdmissionFresh, SignalProtocol: true,
	}); err != nil || !created {
		t.Fatalf("prepare created=%v err=%v", created, err)
	}
	gate := "pane-gate:" + turnID + ":d13e7a26b7b3:1"
	if _, err := store.ApplyDelegatedTurnProgress(watcher.TurnFact{
		SessionID: sessionID, TurnID: turnID, Class: watcher.EvidenceControl, Kind: "attention", Attention: "user_input",
		SourceID: "control\x00" + gate, Summary: "Waiting for your choice", At: base.Add(time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	if turn, _, _ := store.Turn(sessionID); turn.Status != watcher.TurnBlocked || turn.BlockedBy != gate {
		t.Fatalf("blocked turn: %+v", turn)
	}

	again, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	again.now = func() time.Time { return base.Add(time.Minute) }
	if turn, _, _ := again.Turn(sessionID); turn.Status != watcher.TurnBlocked || turn.BlockedBy != gate {
		t.Fatalf("after a restart: %+v", turn)
	}
	if _, err := again.ApplyDelegatedTurnProgress(watcher.TurnFact{
		SessionID: sessionID, TurnID: turnID, Class: watcher.EvidenceControl, Kind: "running", Attention: "none",
		SourceID: "control\x00pane-gate-clear:" + turnID, Summary: "The prompt was answered", At: base.Add(2 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if turn, _, _ := again.Turn(sessionID); turn.Status != watcher.TurnRunning || turn.BlockedBy != "" {
		t.Fatalf("answered turn: %+v", turn)
	}
}

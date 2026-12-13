package server

import (
	"crypto/sha256"
	"fmt"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/watcher"
)

// A computer's list of Workers opens each Worker's Work by asking which Work
// each Session served. A Worker on another computer is known here by its
// "rw-" id; a finished Work (no longer current) is still named, a Session a
// later Work prompted names the later one, and a Session no Work of this
// Brain prompted is left out (never guessed).
func TestBrainSessionWorksNamesEachSessionsWork(t *testing.T) {
	f := newBrainWorkFixture(t)
	admit := func(workID, sessionID, turn string, at time.Time) {
		t.Helper()
		_, created, err := f.store.PrepareInputAdmission(watcher.InputAdmission{
			WorkID: workID, SessionID: sessionID, ProposedTurnID: turn, Receipt: turn,
			PayloadSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(turn))), ProcessIdentity: "process-" + turn,
			PaneGeneration: "pane-" + turn, AcceptedAt: at, Mode: watcher.InputAdmissionFresh, SignalProtocol: true,
		})
		if err != nil || !created {
			t.Fatalf("admit %s to %s: created=%v err=%v", sessionID, workID, created, err)
		}
	}
	at := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	finished, err := f.store.CreateWork(brain.Work{Title: "Proof on the Mini", Objective: "prove it", CompletionPolicy: brain.CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	admit(finished.ID, "rw-5f0c1d2e3a4b6c7d80", "turn:a", at)
	done := brain.WorkDone
	if _, err := f.store.UpdateWork(finished.ID, brain.WorkUpdate{Status: &done}); err != nil {
		t.Fatal(err)
	}
	first, _ := f.store.CreateWork(brain.Work{Title: "First brief", Objective: "one", CompletionPolicy: brain.CompletionBounded})
	later, _ := f.store.CreateWork(brain.Work{Title: "Second brief", Objective: "two", CompletionPolicy: brain.CompletionBounded})
	admit(first.ID, "rw-9a8b7c6d5e4f30a1b2", "turn:b", at)
	admit(later.ID, "rw-9a8b7c6d5e4f30a1b2", "turn:c", at.Add(time.Hour))

	reply := f.request(t, map[string]any{
		"type": "brain_session_works", "request_id": "works",
		"session_ids": []string{"rw-5f0c1d2e3a4b6c7d80", "rw-9a8b7c6d5e4f30a1b2", "rw-none", "worker:@lent", ""},
	})
	if reply["type"] != "brain_session_works" {
		t.Fatalf("reply = %#v", reply)
	}
	works, _ := reply["works"].([]any)
	if len(works) != 2 {
		t.Fatalf("works = %#v, want the two prompted Sessions only", reply["works"])
	}
	one, _ := works[0].(map[string]any)
	if one["session_id"] != "rw-5f0c1d2e3a4b6c7d80" || one["work_id"] != finished.ID || one["title"] != "Proof on the Mini" || one["status"] != "done" {
		t.Fatalf("finished Work = %#v", one)
	}
	two, _ := works[1].(map[string]any)
	if two["session_id"] != "rw-9a8b7c6d5e4f30a1b2" || two["work_id"] != later.ID || two["title"] != "Second brief" || two["asks"] != nil {
		t.Fatalf("a Session that changed Work names its latest = %#v", two)
	}

	// Brain asks the person about a Work: its Session's row says so.
	asking, _ := f.store.CreateWork(brain.Work{Title: "Asking", Objective: "three", CompletionPolicy: brain.CompletionBounded})
	question := "Keep the old head?"
	if _, err := f.store.UpdateWork(asking.ID, brain.WorkUpdate{Question: &question}); err != nil {
		t.Fatal(err)
	}
	admit(asking.ID, "rw-asks", "turn:d", at)
	asked := f.request(t, map[string]any{"type": "brain_session_works", "request_id": "asks", "session_ids": []string{"rw-asks"}})
	if list, _ := asked["works"].([]any); len(list) != 1 || list[0].(map[string]any)["asks"] != true || list[0].(map[string]any)["work_id"] != asking.ID {
		t.Fatalf("asks = %#v", asked)
	}
	none := f.request(t, map[string]any{"type": "brain_session_works", "request_id": "none", "session_ids": []string{"rw-unknown"}})
	if list, ok := none["works"].([]any); none["type"] != "brain_session_works" || !ok || len(list) != 0 {
		t.Fatalf("no Work = %#v, want an empty list", none)
	}
}

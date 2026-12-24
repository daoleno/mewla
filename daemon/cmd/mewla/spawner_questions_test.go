package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/watcher"
)

// Against the real store, where a question has two rows (the report's and the
// delivery copy for Brain) and a newer one rewrites the first: the spawner is
// told each question once (#181 review).
func TestASubWorkersQuestionsReachItsSpawnerOnceEach(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// running is a Work with a Worker's turn on it.
	running := func(session string) brain.Work {
		t.Helper()
		item, err := store.CreateWork(brain.Work{Title: session, Objective: "ask"})
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256([]byte("brief"))
		if _, created, err := store.PrepareInputAdmission(watcher.InputAdmission{
			WorkID: item.ID, SessionID: session, ProposedTurnID: "turn:" + session, Receipt: "turn:" + session,
			PayloadSHA256: hex.EncodeToString(digest[:]), ProcessIdentity: "proc", PaneGeneration: "pane",
			AcceptedAt: time.Now(), Mode: watcher.InputAdmissionFresh, SignalProtocol: true,
		}); err != nil || !created {
			t.Fatalf("prepare %s created=%v err=%v", session, created, err)
		}
		return item
	}
	item := running("mh-sub")
	running("mh-parent")
	var got []string
	r := openSpawnerResults(filepath.Join(t.TempDir(), "spawned-by.json"),
		store,
		func(_, _, text string) error { got = append(got, text); return nil })
	r.works[item.ID] = &spawnedWork{Spawner: "mh-parent", At: time.Now()}
	reports := 0
	ask := func(words string) {
		t.Helper()
		reports++
		if _, err := store.ApplyDelegatedTurnProgress(watcher.TurnFact{
			SessionID: "mh-sub", TurnID: "turn:mh-sub", Class: watcher.EvidenceControl, Kind: "attention",
			SourceID: fmt.Sprintf("control\x00%d", reports), Summary: words, At: time.Now(), LeaseSeconds: 300,
		}); err != nil {
			t.Fatal(err)
		}
		r.check(item.ID)
		r.check(item.ID)
	}
	ask("Which key do I use?")
	ask("Which key do I use?")
	ask("Which branch do I merge into?")
	ask("Which branch do I merge into?")
	if len(got) != 2 || !strings.Contains(got[0], "Which key do I use?") || !strings.Contains(got[1], "Which branch do I merge into?") {
		t.Fatalf("the spawner was told %d times: %q", len(got), got)
	}
}

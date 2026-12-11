package brain

import (
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
)

// 12-11: Brain's Session was left holding the Attempt of a closed sub-Worker's
// Work, then took a turn of another Work. Both Works named the Session, so
// the presentation refused every write after: a send to another Work's
// Worker, the supervisor sweep, progress ("attempt_session_id … already owns
// active Work"). The newer turn releases the older Attempt, and writes to
// other Works go on.
func TestAStaleAttemptDoesNotBlockWritesToOtherWorks(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC()
	store.now = func() time.Time { return base }
	stale := createSignalTestWork(t, store, "closed sub-Worker's Work", "")
	current := createSignalTestWork(t, store, "Work Brain is on now", "")
	other := createSignalTestWork(t, store, "another Work", "")
	bootstrapAdmittedTurnFixture(t, store, stale.ID, watcher.AdmittedTurn{SessionID: "brain", TurnID: "relayed-notice", AcceptedAt: base})
	bootstrapAdmittedTurnFixture(t, store, current.ID, watcher.AdmittedTurn{SessionID: "brain", TurnID: "next-turn", AcceptedAt: base.Add(time.Minute)})

	works, err := store.ListWork()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range works {
		switch item.ID {
		case stale.ID:
			if item.AttemptSessionID != "" {
				t.Fatalf("the stale Work still holds the Session: %+v", item)
			}
		case current.ID:
			if item.AttemptSessionID != "brain" {
				t.Fatalf("the current Work lost its Attempt: %+v", item)
			}
		}
	}
	if st, _ := store.FSM().State(lifecycle.WorkID(stale.ID)); st == nil || st.Review == nil || st.Review.Reason != "turn_lost" {
		t.Fatalf("Brain is not told the stale turn ended: %+v", st)
	}
	// A write to another Work goes through.
	bootstrapAdmittedTurnFixture(t, store, other.ID, watcher.AdmittedTurn{SessionID: "worker", TurnID: "other-turn", AcceptedAt: base.Add(2 * time.Minute)})
	if err := store.SyncWorkProjection(other.ID); err != nil {
		t.Fatalf("a write to another Work: %v", err)
	}
}

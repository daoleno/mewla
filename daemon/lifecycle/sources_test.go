package lifecycle

import (
	"database/sql"
	"strings"
	"testing"
	"time"
)

// withSources is a copy of st with its sources, wherever they are.
func withSources(db *sql.DB, st *State) (*State, error) {
	out := st.Clone()
	if terminal(st) && st.SeenSources == nil {
		seen, err := sourcesOf(db, st.ID)
		if err != nil {
			return nil, err
		}
		out.SeenSources = seen
	}
	return out, nil
}

func inMemory(e *Engine, id WorkID) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.works[id].SeenSources)
}

func TestSourcesOfAnEndedWorkAreReadWhenACommandComes(t *testing.T) {
	e, root := newTestEngine(t)
	at := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	setNow(e, at)
	define(t, e, "open", PolicyBounded)
	define(t, e, "ended", PolicyBounded)
	for _, id := range []WorkID{"open", "ended"} {
		if _, err := e.OpenReviewEvent(id, "session.needs_input", "ask", "ask"); err != nil {
			t.Fatal(err)
		}
	}
	done := StatusDone
	if _, err := e.Amend("ended", 0, AmendedPayload{Status: &done}); err != nil {
		t.Fatal(err)
	}

	reopened, err := openAt(t, root)
	if err != nil {
		t.Fatal(err)
	}
	setNow(reopened, at)
	if inMemory(reopened, "open") == 0 || inMemory(reopened, "ended") != 0 {
		t.Fatalf("after a start: open Work has %d sources in memory, ended one %d; want some and none", inMemory(reopened, "open"), inMemory(reopened, "ended"))
	}
	before, err := reopened.State("ended")
	if err != nil {
		t.Fatal(err)
	}
	// The Work's own first event again: it was seen, so nothing is written.
	again, err := reopened.dispatch("ended", func(st *State, now time.Time) ([]Event, error) {
		return []Event{{WorkID: "ended", Kind: KWorkDefined, SourceID: "defined", At: now, Payload: DefinedPayload{Title: "other"}}}, nil
	})
	if err != nil || again.Revision != before.Revision || again.Title != before.Title {
		t.Fatalf("a repeated source on an ended Work: %+v, %v; want it unchanged from %+v", again, err, before)
	}
	if inMemory(reopened, "ended") == 0 {
		t.Fatal("the command did not read the ended Work's sources")
	}
	setNow(reopened, at.Add(sourcesKept/2))
	if err := reopened.Sweep(); err != nil || inMemory(reopened, "ended") == 0 {
		t.Fatalf("sources let go too soon (sweep: %v)", err)
	}
	setNow(reopened, at.Add(sourcesKept))
	if err := reopened.Sweep(); err != nil || inMemory(reopened, "ended") != 0 || inMemory(reopened, "open") == 0 {
		t.Fatalf("after an hour: ended Work keeps %d sources, open one %d (sweep: %v)", inMemory(reopened, "ended"), inMemory(reopened, "open"), err)
	}
}

func TestACommandThatMissesTheSourcesFails(t *testing.T) {
	e, _ := newTestEngine(t)
	define(t, e, "w", PolicyBounded)
	e.mu.Lock()
	// As if someone had put the sources away and forgotten to say so.
	e.works["w"].SeenSources = nil
	e.mu.Unlock()
	_, err := e.dispatch("w", func(_ *State, now time.Time) ([]Event, error) {
		return []Event{{WorkID: "w", Kind: KWorkDefined, SourceID: "defined", At: now, Payload: DefinedPayload{Title: "other"}}}, nil
	})
	if err == nil || !strings.Contains(err.Error(), "UNIQUE") {
		t.Fatalf("a source written twice: %v; want the log to refuse it", err)
	}
}

func TestALogOfAnUnknownWorkDoesNotOpen(t *testing.T) {
	e, root := newTestEngine(t)
	for _, id := range []WorkID{"a", "b", "c"} {
		define(t, e, id, PolicyBounded)
	}
	if _, err := e.db.Exec(`DELETE FROM lc_work WHERE id = 'b'`); err != nil {
		t.Fatal(err)
	}
	if _, err := openAt(t, root); err == nil || !strings.Contains(err.Error(), `unknown Work "b"`) {
		t.Fatalf("opened with events of a Work that has no row: %v", err)
	}
}

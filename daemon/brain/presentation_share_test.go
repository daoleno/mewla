package brain

import (
	"database/sql"
	"fmt"
	"math/rand"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/daoleno/mewla/daemon/sqlitedb"
)

// A write changes a row or two of tables that hold the whole history. The
// tables it leaves alone stay the ones already in memory: copying them on every
// write was tens of MB of garbage, several times a second, and the daemon's
// memory is what is live plus the garbage it lets gather.
func TestAWriteKeepsTheTablesItDoesNotChange(t *testing.T) {
	store, sessionID, turnID := ledgerTestStore(t)
	if _, _, err := store.AppendWorkEvent(WorkEvent{
		WorkID: store.presentation.BrainWork[0].ID, Kind: "worker_progress", Summary: "Half done.", DedupeKey: "share:1",
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.TurnByID(sessionID, turnID); err != nil {
		t.Fatal(err)
	}
	before := store.presentation
	if len(before.BrainTurns) == 0 || len(before.BrainWorkEvents) == 0 {
		t.Fatalf("fixture has %d turns and %d events", len(before.BrainTurns), len(before.BrainWorkEvents))
	}
	if err := store.updateWorkProgressLocked(before.BrainWork[0].ID, func(item *Work) (*WorkEvent, bool) {
		item.ContextRef = "changed"
		return nil, false
	}); err != nil {
		t.Fatal(err)
	}
	after := store.presentation
	if after.BrainWork[0].ContextRef != "changed" || before.BrainWork[0].ContextRef == "changed" {
		t.Fatalf("Work before %q, after %q", before.BrainWork[0].ContextRef, after.BrainWork[0].ContextRef)
	}
	if !sameTable(before.BrainTurns, after.BrainTurns) || !sameTable(before.BrainWorkEvents, after.BrainWorkEvents) {
		t.Fatal("a write of one Work copied the turns or the events")
	}
	if !store.turnCache.valid {
		t.Fatal("a write that changed no Turn dropped the turn cache")
	}
	if durable, err := readPresentationRowsForTest(store); err != nil || !reflect.DeepEqual(durable.BrainWork, after.BrainWork) {
		t.Fatalf("durable Work differs from the resident one: %v", err)
	}
}

type shareRow struct {
	ID    string
	Order int
	Note  *string
}

// The table diffTable returns is what the database now holds, the writer's own
// copy is left alone, and an untouched table is the previous one.
func TestDiffTableReturnsWhatTheDatabaseHolds(t *testing.T) {
	db, err := sqlitedb.Open(filepath.Join(t.TempDir(), "rows.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`PRAGMA synchronous = OFF`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE rows(id TEXT PRIMARY KEY, body TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	random := rand.New(rand.NewSource(1))
	var prev []shareRow
	nextID, shared := 0, 0
	for round := range 300 {
		next := append([]shareRow(nil), prev...)
		for range random.Intn(4) {
			note := fmt.Sprint("round ", round)
			switch at := random.Intn(len(next) + 1); random.Intn(5) {
			case 0, 1: // a new row, anywhere
				nextID++
				next = append(next[:at:at], append([]shareRow{{ID: fmt.Sprint(nextID), Note: &note}}, next[at:]...)...)
			case 2: // a changed row
				if at < len(next) {
					next[at].Note = &note
				}
			case 3: // a row equal by value, built anew
				if at < len(next) && next[at].Note != nil {
					same := *next[at].Note
					next[at].Note = &same
				}
			case 4: // a row gone, or two swapped
				if at+1 < len(next) {
					if random.Intn(2) == 0 {
						next = append(next[:at:at], next[at+1:]...)
					} else {
						next[at], next[at+1] = next[at+1], next[at]
					}
				}
			}
		}
		writer := append([]shareRow(nil), next...)
		var committed []shareRow
		if err := sqlitedb.Tx(db, func(tx *sql.Tx) (err error) {
			committed, err = diffTable(tx, prev, next,
				func(row shareRow) string { return row.ID }, decodeRow[shareRow],
				func(shareRow) error { return nil },
				`INSERT INTO rows(id, body) VALUES(?, ?)`, ` ON CONFLICT(id) DO UPDATE SET body = excluded.body`,
				func(row shareRow, body string) []any { return []any{row.ID, body} },
				`DELETE FROM rows WHERE id = ?`, func(key string) []any { return []any{key} })
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if len(committed) != len(next) || len(next) > 0 && !reflect.DeepEqual(committed, next) {
			t.Fatalf("round %d: committed %+v, want %+v", round, committed, next)
		}
		if len(next) > 0 && !reflect.DeepEqual(writer, next) {
			t.Fatalf("round %d: the writer's rows were changed", round)
		}
		stored, err := decodeRows[shareRow](db, `SELECT body FROM rows`)
		if err != nil {
			t.Fatal(err)
		}
		held := map[string]shareRow{}
		for _, row := range stored {
			held[row.ID] = row
		}
		if len(held) != len(committed) {
			t.Fatalf("round %d: the database holds %d rows, the table %d", round, len(held), len(committed))
		}
		for _, row := range committed {
			if !reflect.DeepEqual(held[row.ID], row) {
				t.Fatalf("round %d: the database holds %+v, the table %+v", round, held[row.ID], row)
			}
		}
		if len(prev) > 0 && reflect.DeepEqual(prev, next) {
			shared++
			if !sameTable(prev, committed) {
				t.Fatalf("round %d: an unchanged table was copied", round)
			}
		} else if len(prev) > 0 && len(committed) > 0 && sameTable(prev, committed) {
			t.Fatalf("round %d: a changed table was written over the previous one", round)
		}
		prev = committed
	}
	if shared < 25 {
		t.Fatalf("only %d rounds left the table unchanged", shared)
	}
}

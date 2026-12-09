package memorysearch

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// writePreviousIndex makes an index of the previous schema (no shown text) in
// stateDir and catches it up with src as that schema's daemon did.
func writePreviousIndex(t *testing.T, stateDir string, src Source) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(stateDir, IndexName)))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE cursors(source TEXT PRIMARY KEY, seq INTEGER NOT NULL)`,
		`CREATE TABLE msg(
			seq INTEGER PRIMARY KEY, id TEXT NOT NULL UNIQUE, at INTEGER NOT NULL,
			who TEXT NOT NULL, work_id TEXT NOT NULL DEFAULT '', body TEXT NOT NULL,
			dedupe TEXT NOT NULL, backfilled INTEGER NOT NULL DEFAULT 0,
			conv TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX msg_at ON msg(at, seq)`,
		`CREATE INDEX msg_conv ON msg(conv, at, seq)`,
		`CREATE INDEX msg_dedupe ON msg(dedupe)`,
		`CREATE VIRTUAL TABLE msg_fts USING fts5(body, content='msg', content_rowid='seq', tokenize='trigram')`,
		`PRAGMA user_version = 4`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()
	if err := Use(context.Background(), stateDir, src, func(ix *Index) error {
		if !ix.previous {
			t.Fatal("the previous schema's index was not opened as it is")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func migrateRows() []ChatRow {
	return []ChatRow{
		threadRow(1, "t", "u1", "user_message", "2026-12-09T09:50:00Z", "keep **this** as typed", map[string]any{"brain_admission": true}),
		threadRow(2, "t", "b1", "assistant_message", "2026-12-09T09:52:00Z",
			"[E16 analysis](mewla://brain/work/cf0c6f87-cdef) I've **reopened** the same Work.\n\n- **Numbers:** see [the sheet](https://example.com/s)", nil),
		threadRow(3, "t", "w1", "work_card", "2026-12-09T09:53:00Z", "## Result\n\nThe ~~old~~ *new* analysis", map[string]any{"work_id": "w"}),
	}
}

var migrateQueries = []string{"reopened", "E16 analysis I've", "Numbers: see the sheet", "cf0c6f87", "mewla", "example.com", "**", "ld", "new analysis", "**this**", "later"}

func findAll(t *testing.T, stateDir string, src Source) map[string]FindResult {
	t.Helper()
	out := map[string]FindResult{}
	if err := Use(context.Background(), stateDir, src, func(ix *Index) error {
		for _, query := range migrateQueries {
			result, err := ix.Find(context.Background(), FindOptions{Query: query})
			if err != nil {
				return err
			}
			out[query] = result
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// An index of the previous schema answers Find as the new one does, before
// and after Migrate, and Migrate keeps what the chat gained while it built.
func TestMigrateKeepsTheOldIndexAnsweringAndMatchesAFreshOne(t *testing.T) {
	src := &memSource{rows: migrateRows()}
	fresh := t.TempDir()
	stateDir := t.TempDir()
	writePreviousIndex(t, stateDir, src)

	// Before the migration: the old index already gives the new hits.
	if got, want := findAll(t, stateDir, src), findAll(t, fresh, src); !reflect.DeepEqual(got, want) {
		t.Fatalf("old index finds\n%+v\nwant\n%+v", got, want)
	}

	// The chat gains a row while the new index is built; Find answers from
	// the old one then (useMu is free), and the new one has the row after.
	later := threadRow(4, "t", "b2", "assistant_message", "2026-12-09T10:00:00Z", "**later** reply", nil)
	migrateBuilt = func() {
		src.rows = append(src.rows, later)
		if got := findAll(t, stateDir, src)["later"]; hitIDs(got) != "b2" || marked(got.Hits[0]) != "[later] reply" {
			t.Errorf("during the migration: %s %+v", hitIDs(got), got.Hits)
		}
	}
	t.Cleanup(func() { migrateBuilt = func() {} })
	migrated, err := Migrate(context.Background(), stateDir)
	if err != nil || !migrated {
		t.Fatalf("Migrate = %v, %v", migrated, err)
	}
	if version, err := fileVersion(filepath.Join(stateDir, IndexName)); err != nil || version != schemaVersion {
		t.Fatalf("version = %d, %v", version, err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if _, err := os.Stat(filepath.Join(stateDir, IndexName+migrateSuffix+suffix)); !os.IsNotExist(err) {
			t.Fatalf("%s%s left: %v", migrateSuffix, suffix, err)
		}
	}
	if Stale(stateDir) {
		t.Fatal("migrated index reads as stale")
	}
	got, want := findAll(t, stateDir, src), findAll(t, fresh, src)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("migrated index finds\n%+v\nwant\n%+v", got, want)
	}
	if hitIDs(got["later"]) != "b2" {
		t.Fatalf("the row added during the migration: %s", hitIDs(got["later"]))
	}
	// Brain's memory search reads the stored text in the migrated index.
	if err := Use(context.Background(), stateDir, src, func(ix *Index) error {
		hits, err := ix.Search(context.Background(), SearchOptions{Query: "mewla://brain/work/cf0c6f87"})
		if err != nil || len(hits) != 1 || hits[0].ID != "b1" {
			t.Errorf("memory search = %+v, %v", hits, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Nothing to do the second time, nor for a current or missing index.
	for _, dir := range []string{stateDir, fresh, t.TempDir()} {
		if migrated, err := Migrate(context.Background(), dir); migrated || err != nil {
			t.Fatalf("Migrate(%s) = %v, %v", dir, migrated, err)
		}
	}
}

// A migration cut short leaves its file behind; the next one starts over.
func TestMigrateStartsOverAfterALeftover(t *testing.T) {
	src := &memSource{rows: migrateRows()}
	stateDir := t.TempDir()
	writePreviousIndex(t, stateDir, src)
	if err := os.WriteFile(filepath.Join(stateDir, IndexName+migrateSuffix), []byte("half a file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if migrated, err := Migrate(context.Background(), stateDir); err != nil || !migrated {
		t.Fatalf("Migrate = %v, %v", migrated, err)
	}
	if got := findAll(t, stateDir, src)["reopened"]; hitIDs(got) != "b1" {
		t.Fatalf("after: %s", hitIDs(got))
	}
}

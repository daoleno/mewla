package memorysearch

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

func fromUser(t *testing.T, ix *Index, from string) []string {
	t.Helper()
	hits, err := ix.Search(context.Background(), SearchOptions{Query: "release", From: from})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, hit := range hits {
		ids = append(ids, hit.ID)
	}
	slices.Sort(ids)
	return ids
}

// What a machine sent Brain is never from the user, in a new index and in one
// that had labelled it so before.
func TestMachineRowsAreNotFromTheUser(t *testing.T) {
	path := filepath.Join(t.TempDir(), "memory.sqlite")
	ix, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	src := &memSource{rows: []ChatRow{
		row(1, "watch:triage:1", "2026-12-29T01:00:00Z", "release benchmark prompt"),
		row(2, "typed", "2026-12-29T02:00:00Z", "release it tonight"),
	}}
	// As the earlier labelling left it: every user row the user's.
	if _, err := ix.Refresh(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.db.Exec(`PRAGMA application_id = 0`); err != nil {
		t.Fatal(err)
	}
	if got := fromUser(t, ix, WhoUser); !slices.Equal(got, []string{"typed", "watch:triage:1"}) {
		t.Fatalf("setup = %q", got)
	}

	src.machines = []string{"watch:"}
	src.rows = append(src.rows, row(3, "watch:triage:2", "2026-12-29T03:00:00Z", "release benchmark again"))
	if _, err := ix.Refresh(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if got := fromUser(t, ix, WhoUser); !slices.Equal(got, []string{"typed"}) {
		t.Fatalf("from user = %q", got)
	}
	if got := fromUser(t, ix, WhoContext); !slices.Equal(got, []string{"watch:triage:1", "watch:triage:2"}) {
		t.Fatalf("still searchable = %q", got)
	}
}

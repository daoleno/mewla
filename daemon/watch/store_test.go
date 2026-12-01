package watch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// A project the store hands out is the caller's own: changing it, or what it
// points to, must not change the store's.
func TestCloneProjectSharesNothingWithTheOriginal(t *testing.T) {
	confirmed := &LinearTeam{AccountID: "a", Key: "ENG"}
	original := Project{
		ID:      "p",
		Remotes: []Remote{{Name: "origin", URL: "https://example.com/r.git"}},
		GitHub:  &GitHub{Owner: "o", Repo: "r", Endpoints: map[string]string{"issues": "ok"}},
		Linear:  &Linear{Suggested: []LinearTeam{{AccountID: "a", Key: "ENG"}}, Confirmed: confirmed},
	}
	clone := cloneProject(original)
	if !reflect.DeepEqual(clone, original) {
		t.Fatalf("clone differs: %+v vs %+v", clone, original)
	}
	clone.Remotes[0].URL = "changed"
	clone.GitHub.Endpoints["issues"] = "changed"
	clone.GitHub.Owner = "changed"
	clone.Linear.Suggested[0].Key = "changed"
	clone.Linear.Confirmed.Key = "changed"
	if original.Remotes[0].URL != "https://example.com/r.git" || original.GitHub.Endpoints["issues"] != "ok" || original.GitHub.Owner != "o" ||
		original.Linear.Suggested[0].Key != "ENG" || confirmed.Key != "ENG" {
		t.Fatalf("the clone shares state with the original: %+v", original)
	}
	if empty := cloneProject(Project{ID: "q"}); empty.Remotes != nil || empty.GitHub != nil || empty.Linear != nil {
		t.Fatalf("an empty project grew fields: %+v", empty)
	}
}

// A pass that changes no cursor, project or place must not rewrite those
// files: the cursors and the place index are about 2.5 MB together, and
// rewriting them every pass was a third of the daemon's disk writes.
func TestFlushAndCursorsLeaveUnchangedFilesAlone(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetCursor("human:a", map[string]int{"offset": 10}); err != nil {
		t.Fatal(err)
	}
	store.Place("turn", "t1", "/work/a")
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}
	files := []string{cursorsFile, indexFile, projectsFile}
	before := map[string]os.FileInfo{}
	for _, name := range files {
		info, err := os.Stat(filepath.Join(store.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		before[name] = info
	}
	for i := 0; i < 3; i++ {
		if err := store.SetCursor("human:a", map[string]int{"offset": 10}); err != nil {
			t.Fatal(err)
		}
		store.mu.Lock()
		store.dirtyMeta = true
		store.mu.Unlock()
		if err := store.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range files {
		info, err := os.Stat(filepath.Join(store.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if !before[name].ModTime().Equal(info.ModTime()) || !os.SameFile(before[name], info) {
			t.Errorf("%s was written again with the same content", name)
		}
	}
	if err := store.SetCursor("human:a", map[string]int{"offset": 11}); err != nil {
		t.Fatal(err)
	}
	// Not by modification time: a file system that stamps files with a coarse
	// clock gives two writes within a tick the same time. A write replaces the
	// file through a rename, so the file is a new one, and it holds the cursor.
	info, err := os.Stat(filepath.Join(store.dir, cursorsFile))
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before[cursorsFile], info) {
		t.Error("a moved cursor was not written")
	}
	raw, err := os.ReadFile(filepath.Join(store.dir, cursorsFile))
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]map[string]int
	if err := json.Unmarshal(raw, &saved); err != nil || saved["human:a"]["offset"] != 11 {
		t.Errorf("cursors.json holds %s (%v), want offset 11", raw, err)
	}
}

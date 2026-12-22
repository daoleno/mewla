package brain

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A comic is one row of Brain's thread that changes in place: its followers
// get the new state, and it is never a second row.
func TestAComicIsOneRowThatChanges(t *testing.T) {
	store, service := grantTestService(t)
	at := time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC)
	for _, view := range []string{`{"id":"mc-1","state":"thinking"}`, `{"id":"mc-1","state":"ready"}`} {
		if err := service.ShowComic("mc-1", "Comic", "A comic is being drawn.", view, true, at); err != nil {
			t.Fatal(err)
		}
	}
	threadID, _ := store.ChatThreadID()
	items, err := store.ThreadTimeline(threadID, defaultThreadTimelineLimit)
	if err != nil {
		t.Fatal(err)
	}
	var shown []string
	for _, event := range TimelineItemsToConversationEvents(items) {
		if event.Source == "comic" {
			if event.Kind != "status" || event.ID != "comic:mc-1" || event.Title != "Comic" || event.Body == "" {
				t.Fatalf("event %+v", event)
			}
			shown = append(shown, event.ComicJSON)
		}
	}
	if len(shown) != 1 || shown[0] != `{"id":"mc-1","state":"ready"}` {
		t.Fatalf("shown %q", shown)
	}
}

// Shown again, a comic whose row is gone stays away, and a deleted one takes
// its row and no other with it.
func TestAComicsRowGoesAndStaysAway(t *testing.T) {
	store, service := grantTestService(t)
	at := time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC)
	rows := func() (ids []string) {
		threadID, _ := store.ChatThreadID()
		items, err := store.ThreadTimeline(threadID, defaultThreadTimelineLimit)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if item.Kind == timelineKindComic {
				ids = append(ids, item.ID)
			}
		}
		return ids
	}
	for _, id := range []string{"mc-1", "mc-2", "mc-3"} {
		if err := service.ShowComic(id, "Comic", "a", `{}`, true, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := service.RemoveComic("mc-2"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"mc-2", "mc-3"} {
		if err := service.ShowComic(id, "Comic", "b", `{}`, false, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := service.RemoveComic("mc-2"); err != nil {
		t.Fatal(err)
	}
	if got := rows(); !slices.Equal(got, []string{"comic:mc-1", "comic:mc-3"}) {
		t.Fatalf("rows %q", got)
	}
}

// Comics are off until the person turns them on, and what Brain is always
// given to read does not say that they exist (comics.BrainLine does, while
// they are on). Friends' own playbook names the comics it posts.
func TestBrainsStandingInstructionsSayNothingOfComics(t *testing.T) {
	err := filepath.WalkDir("templates", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if strings.Contains(strings.ToLower(string(raw)), "comic") {
			t.Errorf("%s names comics", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

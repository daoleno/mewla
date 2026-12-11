package trigger

import (
	"fmt"
	"testing"
)

// Each walks the same Triggers as List, in the same order, without List's
// copy of each Trigger and its firings (it is asked once per Work).
func TestEachSeesWhatListSees(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, err := store.Create(Trigger{Title: fmt.Sprintf("watch %d", i), Check: "./poll.sh", IntervalSeconds: 60, WorkID: fmt.Sprintf("work-%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	listed := store.List()
	var walked []Trigger
	store.Each(func(item *Trigger) { walked = append(walked, *item) })
	if len(walked) != len(listed) {
		t.Fatalf("Each saw %d, List %d", len(walked), len(listed))
	}
	for i := range listed {
		if walked[i].ID != listed[i].ID || walked[i].WorkID != listed[i].WorkID {
			t.Fatalf("at %d: Each %s/%s, List %s/%s", i, walked[i].ID, walked[i].WorkID, listed[i].ID, listed[i].WorkID)
		}
		ls, lt, lok := listed[i].Held()
		ws, wt, wok := walked[i].Held()
		if !ls.Equal(ws) || lt != wt || lok != wok {
			t.Fatalf("held differs at %d", i)
		}
	}
	if !store.HasWork("work-3") || store.HasWork("work-9") {
		t.Fatal("HasWork")
	}
}

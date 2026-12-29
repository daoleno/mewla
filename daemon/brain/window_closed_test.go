package brain

import (
	"testing"
	"time"
)

// The closing of an unused browser window is history in the record of the Work
// its Session last worked on: nothing for Brain to handle, also when that Work
// is done, and nothing for a Session of no Work.
func TestAnUnusedWindowsClosingIsOnlyHistory(t *testing.T) {
	f := newRelaunchFixture(t)
	f.startTurn(t)
	events := func() (found []WorkEvent) {
		t.Helper()
		all, err := f.store.ListWorkEvents("")
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range all {
			if event.Kind == workEventKindWindowClosed {
				found = append(found, event)
			}
		}
		return found
	}
	before, err := f.store.Work(f.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	for range 2 { // one closing is one line
		if err := f.service.RecordWindowClosed("worker", "Franklin's browser window closed: nobody used it for an hour.", at); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.service.RecordWindowClosed("personal", "A browser window closed: nobody used it for an hour.", at); err != nil {
		t.Fatal(err)
	}
	got := events()
	if len(got) != 1 || got[0].WorkID != f.item.ID || got[0].Actionable || got[0].Summary != "Franklin's browser window closed: nobody used it for an hour." {
		t.Fatalf("events = %+v", got)
	}
	after, err := f.store.Work(f.item.ID)
	if err != nil || after.Status != before.Status || after.Revision != before.Revision || after.Review != nil {
		t.Fatalf("the Work changed: %+v, %v", after, err)
	}
}

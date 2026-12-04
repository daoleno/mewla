package brain

import (
	"strings"
	"testing"
)

func TestOpenWorksContextNamesOnlyOtherOpenWorksForAClosedWork(t *testing.T) {
	closed := Work{ID: "w1", Title: "Account check", Status: WorkDone}
	all := []Work{
		closed,
		{ID: "w2", Title: "raw title", Status: WorkRunning, Shown: &WorkShown{Title: "Balance top-up"}},
		{ID: "w3", Title: "Digest layout", Status: WorkWaiting},
		{ID: "w4", Title: "Finished one", Status: WorkDone},
		{ID: "w5", Title: "Dropped one", Status: WorkCancelled},
		{ID: noOwnerWorkPrefix + "20261204T033232Z", Title: "Works with no owner", Status: WorkRunning},
	}
	got := openWorksContext(closed, all)
	for _, want := range []string{"- Balance top-up", "- Digest layout"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	for _, not := range []string{"Account check", "raw title", "Finished one", "Dropped one", "no owner"} {
		if strings.Contains(got, not) {
			t.Errorf("%q must not be listed: %q", not, got)
		}
	}
	if open := openWorksContext(Work{ID: "w2", Status: WorkRunning}, all); open != "" {
		t.Errorf("an open Work reads no titles: %q", open)
	}
	if none := openWorksContext(closed, []Work{closed}); !strings.Contains(none, "(none)") {
		t.Errorf("no other open Work should say so: %q", none)
	}
}

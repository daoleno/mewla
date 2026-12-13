package screen

import (
	"testing"
	"time"
)

func TestSettingsAskMacOSFirstOnceThenTheList(t *testing.T) {
	long := time.Minute
	cases := []struct {
		name   string
		listed bool
		asked  bool
		ago    time.Duration
		want   settingsAsk
	}{
		{"never asked, not in the list: macOS's request", false, false, 0, settingsRequest},
		{"in the list (switched off): the list", true, false, 0, settingsOpen},
		{"asked long ago, still not in the list: the list", false, true, long, settingsOpen},
		{"asked long ago, in the list now: the list", true, true, long, settingsOpen},
		{"a press again while the dialog is up: nothing", true, true, time.Second, settingsLeave},
		{"a double press before macOS listed Mewla: nothing", false, true, 200 * time.Millisecond, settingsLeave},
	}
	for _, c := range cases {
		if got := settingsFirst(c.listed, c.asked, c.ago, false); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
		// macOS's dialog on screen (for this permission or the other): nothing, however long ago the request was.
		if got := settingsFirst(c.listed, c.asked, c.ago, true); got != settingsLeave {
			t.Errorf("%s, a dialog up: got %d, want nothing", c.name, got)
		}
	}
	if settingsAfterRequest(true) != settingsLeave {
		t.Error("macOS listed Mewla after the request: its dialog leads, nothing opens")
	}
	if settingsAfterRequest(false) != settingsOpen {
		t.Error("macOS did not list Mewla: the list opens")
	}
}

func TestScreensGuideNeverOpensSettingsUnderMacOSDialog(t *testing.T) {
	// Listed only by this request: macOS's dialog is up, its button leads.
	if guideOpens(false, true, 8*time.Second, false, false) {
		t.Error("opened System Settings under macOS's dialog")
	}
	// Listed before (a dialog macOS will not show again) or not listed at all: the list.
	if !guideOpens(true, true, 8*time.Second, false, false) || !guideOpens(false, false, 8*time.Second, false, false) {
		t.Error("the list did not open where macOS shows nothing")
	}
	// Listed by the request, no dialog seen for long: none shown; the list after all.
	if !guideOpens(false, true, guideNoDialog, false, false) {
		t.Error("nothing opened where macOS listed Mewla and showed no dialog")
	}
	// The hosted macOS 26 run (12-14): the dialog stayed over a minute. Up: never, by any clock.
	for _, waited := range []time.Duration{8 * time.Second, guideNoDialog, 5 * time.Minute} {
		if guideOpens(false, true, waited, true, true) || guideOpens(true, false, waited, true, false) {
			t.Errorf("opened System Settings under macOS's dialog after %s", waited)
		}
	}
	// Seen and gone: Open System Settings opened the list, or Deny was the answer. Nothing more.
	if guideOpens(false, true, guideNoDialog, false, true) {
		t.Error("opened System Settings after the person answered macOS's dialog")
	}
}

func TestMacOSDialogIsKnownByItsWindowsOwner(t *testing.T) {
	if !dialogOwnerOn([]string{"Finder", "universalAccessAuthWarn"}) || !dialogOwnerOn([]string{"UserNotificationCenter"}) {
		t.Error("macOS's permission dialog not seen")
	}
	if dialogOwnerOn([]string{"System Settings", "Mewla", "Dock"}) || dialogOwnerOn(nil) {
		t.Error("a dialog seen where none is")
	}
}

func TestScreensGuideAsksOnePermissionAtATime(t *testing.T) {
	cases := []struct {
		name    string
		missing string
		asked   bool
		dialog  bool
		want    bool
	}{
		{"the first missing, not asked, no dialog: asked", "screen_recording", false, false, true},
		{"asked already: not again", "screen_recording", true, false, false},
		{"another's dialog up: wait for it", "accessibility", false, true, false},
		{"the next once the first is done and its dialog gone", "accessibility", false, false, true},
	}
	for _, c := range cases {
		if got := guideAsks(c.missing, c.asked, c.dialog); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestScreensGuideGoesOnToTheNextOnceThePersonAnswered(t *testing.T) {
	both := []string{"screen_recording", "accessibility"}
	none := map[string]bool{}
	asked := map[string]bool{"screen_recording": true}
	seen := map[string]bool{"screen_recording": true}
	if got := guideTarget(both, none, none, none, false); got != "screen_recording" {
		t.Errorf("first: %q", got)
	}
	// Screen Recording asked, its dialog up: still its turn (nothing else is asked under it).
	if got := guideTarget(both, asked, seen, none, true); got != "screen_recording" {
		t.Errorf("under its dialog: %q", got)
	}
	// Its dialog answered (Deny, or Open System Settings): Accessibility next.
	if got := guideTarget(both, asked, seen, none, false); got != "accessibility" {
		t.Errorf("after the answer: %q", got)
	}
	// Its list opened by the guide: Accessibility next.
	if got := guideTarget(both, asked, none, map[string]bool{"screen_recording": true}, false); got != "accessibility" {
		t.Errorf("after the list: %q", got)
	}
	// Both answered: nothing more, until the person gives them or the guide's time is up.
	allAsked := map[string]bool{"screen_recording": true, "accessibility": true}
	if got := guideTarget(both, allAsked, allAsked, none, false); got != "" {
		t.Errorf("both answered: %q", got)
	}
	// The sequence: Screen Recording answered, Accessibility asked only with no dialog up.
	next := guideTarget(both, asked, seen, none, false)
	if !guideAsks(next, false, false) || guideAsks(next, false, true) {
		t.Error("Accessibility was not asked next, or was asked under a dialog")
	}
}

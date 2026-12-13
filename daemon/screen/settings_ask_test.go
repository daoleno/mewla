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
		if got := settingsFirst(c.listed, c.asked, c.ago); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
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
	if guideOpens(false, true, 8*time.Second) {
		t.Error("opened System Settings under macOS's dialog")
	}
	// Listed before (a dialog macOS will not show again) or not listed at all: the list.
	if !guideOpens(true, true, 8*time.Second) || !guideOpens(false, false, 8*time.Second) {
		t.Error("the list did not open where macOS shows nothing")
	}
	// Listed by the request but no answer for long: no dialog shown, or left; the list after all.
	if !guideOpens(false, true, guideNoDialog) {
		t.Error("nothing opened where macOS listed Mewla and showed no dialog")
	}
}

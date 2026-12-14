package screen

import "testing"

// Each state the Mac app shows comes from what macOS answers this process (own), a fresh process (live), whether
// Mewla has a row in the list at all, and whether capture was refused to this process.
func TestPermissionStateReadsGrantedOffMissingAndRestart(t *testing.T) {
	for _, c := range []struct {
		name                     string
		own, live, listed, stale bool
		want                     string
	}{
		{"never asked, or the row removed with −", false, false, false, false, PermissionMissing},
		{"a row of another signature (ignored by macOS)", false, false, false, false, PermissionMissing},
		{"in the list, switched off", false, false, true, false, PermissionOff},
		{"denied when macOS asked", false, false, true, false, PermissionOff},
		{"allowed and counting", true, true, true, false, PermissionGranted},
		{"allowed, this process still answered from its start", false, true, true, false, PermissionRestart},
		{"allowed, capture refused to this process", true, true, true, true, PermissionRestart},
	} {
		if got := permissionState(c.own, c.live, c.listed, c.stale); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestUnderAReplacedHostOnlyAGivenGrantStands(t *testing.T) {
	for _, state := range []string{PermissionOff, PermissionMissing, PermissionRestart} {
		if got := underReplacedHost(state, true); got != PermissionRestart {
			t.Errorf("%s under a replaced host = %s", state, got)
		}
		if got := underReplacedHost(state, false); got != state {
			t.Errorf("%s under the installed host = %s", state, got)
		}
	}
	if got := underReplacedHost(PermissionGranted, true); got != PermissionGranted {
		t.Errorf("granted under a replaced host = %s", got)
	}
}

// REVIEW-8b48a13f0 2: a restart because an update replaced the app must not read as given.
func TestRestartSaysWhyItWaits(t *testing.T) {
	cases := []struct {
		base, state, want string
	}{
		{PermissionRestart, PermissionRestart, "grant"},
		{PermissionOff, PermissionRestart, "update"},
		{PermissionMissing, PermissionRestart, "update"},
		{PermissionGranted, PermissionGranted, ""},
		{PermissionOff, PermissionOff, ""},
	}
	for _, c := range cases {
		if got := restartReason(c.base, c.state); got != c.want {
			t.Errorf("restartReason(%s, %s) = %q, want %q", c.base, c.state, got, c.want)
		}
	}
	// Through a replaced host: given before reads grant, anything else update.
	for base, want := range map[string]string{PermissionRestart: "grant", PermissionOff: "update", PermissionMissing: "update"} {
		if got := restartReason(base, underReplacedHost(base, true)); got != want {
			t.Errorf("replaced host, %s: %q, want %q", base, got, want)
		}
	}
}

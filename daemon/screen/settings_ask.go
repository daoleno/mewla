package screen

import "time"

// What a person's Fix for a Mac permission does on the computer that has it
// (macBackend.OpenSettings, from a phone or another computer; Mewla for Mac on
// this Mac has its own guide, client/macos permission_flow.rs, the same order):
// macOS's own request where Mewla is not in the list and has not asked since
// the daemon started, which lists Mewla and shows macOS's dialog, whose Open
// System Settings leads on; else System Settings on the list.
type settingsAsk int

const (
	// settingsOpen opens System Settings on the permission's list.
	settingsOpen settingsAsk = iota
	// settingsRequest makes macOS's own request first.
	settingsRequest
	// settingsLeave opens nothing: macOS's dialog is up (just asked).
	settingsLeave
)

// askRepeat is how long after macOS's request a press again is the same
// press: it leaves the dialog alone instead of opening System Settings under it.
const askRepeat = 3 * time.Second

// settingsFirst is the step for a press: listed is whether macOS lists Mewla
// for the permission (on or off), asked whether the daemon made macOS's
// request for it since it started, askedAgo how long ago.
func settingsFirst(listed, asked bool, askedAgo time.Duration) settingsAsk {
	switch {
	case asked && askedAgo < askRepeat:
		return settingsLeave
	case listed:
		return settingsOpen
	case !asked:
		return settingsRequest
	default:
		return settingsOpen
	}
}

// settingsAfterRequest is the step once macOS was asked: listed now, its
// dialog leads; still not (a restriction, a row of another signature, a
// request macOS let go by), the list opens.
func settingsAfterRequest(listed bool) settingsAsk {
	if listed {
		return settingsLeave
	}
	return settingsOpen
}

// guideNoDialog is how long Screen's guide waits on a row its request made
// before it opens System Settings anyway: macOS may list Mewla and show no
// dialog, and a dialog left that long is not being answered.
const guideNoDialog = 25 * time.Second

// guideOpens is whether Screen's own guide (macBackend.guide, after turning
// Screen on) opens System Settings for a permission still missing, `waited`
// after its request: where no dialog of macOS's can be up, so the two never
// stack. Listed before the request (macOS showed nothing), or still not listed
// after it (macOS showed nothing either), or listed by it and guideNoDialog
// gone by.
func guideOpens(listedBefore, listedNow bool, waited time.Duration) bool {
	return listedBefore || !listedNow || waited >= guideNoDialog
}

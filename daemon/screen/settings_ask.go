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
// request for it since it started, askedAgo how long ago, dialogUp whether a
// dialog of macOS's is on screen now (dialogOwnerOn). While one is up nothing
// opens and nothing is asked, whatever the clock says: its Open System
// Settings and Deny are the person's, and a second request would stack on it.
func settingsFirst(listed, asked bool, askedAgo time.Duration, dialogUp bool) settingsAsk {
	switch {
	case dialogUp:
		return settingsLeave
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

// dialogOwners are the processes that draw macOS's permission dialogs: the
// Screen Recording one ("would like to record this computer's screen and
// audio") and the older alerts. Their windows' owner names are readable
// without any permission.
var dialogOwners = []string{"universalAccessAuthWarn", "UserNotificationCenter"}

// dialogOwnerOn is whether any of the on-screen windows' owners draws macOS's
// permission dialogs.
func dialogOwnerOn(owners []string) bool {
	for _, owner := range owners {
		for _, dialog := range dialogOwners {
			if owner == dialog {
				return true
			}
		}
	}
	return false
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
// before it opens System Settings anyway, where it saw no dialog of macOS's
// (one it cannot see, on a macOS whose dialogs are drawn by another process,
// is given this long).
const guideNoDialog = 25 * time.Second

// guideOpens is whether Screen's own guide (macBackend.guide, after turning
// Screen on) opens System Settings for a permission still missing, `waited`
// after its request. Never while a dialog of macOS's is up (dialogUp), however
// long it stays, and never after one was seen (dialogSeen): its Open System
// Settings opened the list, or its Deny was the person's answer. Else where
// macOS showed nothing: listed before the request, still not listed after it,
// or listed by it and guideNoDialog gone by.
func guideOpens(listedBefore, listedNow bool, waited time.Duration, dialogUp, dialogSeen bool) bool {
	if dialogUp || dialogSeen {
		return false
	}
	return listedBefore || !listedNow || waited >= guideNoDialog
}

// guideAsks is whether Screen's guide makes macOS's request for `missing`, the
// first permission still missing: once, and only with no dialog of macOS's up.
// One at a time: the next is asked after the first is given or its dialog is
// answered, never two dialogs stacked.
func guideAsks(missing string, asked, dialogUp bool) bool {
	return missing != "" && !asked && !dialogUp
}

// guideTarget is the permission Screen's guide deals with now: the first of
// the missing ones (in order) not yet the person's. One whose dialog was seen
// and is gone (its Open System Settings, or Deny) or whose list was opened is
// theirs now: the guide goes on to the next, and asks it once no dialog is up.
func guideTarget(missing []string, asked, dialogSeen, opened map[string]bool, dialogUp bool) string {
	for _, id := range missing {
		if opened[id] || (asked[id] && dialogSeen[id] && !dialogUp) {
			continue
		}
		return id
	}
	return ""
}

package macupdate

// Mewla for Mac moves once: from the app the friend's Apple team signed
// (com.daoleno.mewla, team HD84J3DJ2B) to Mewla's own (ai.mewla, team
// 79Z33YB7DZ), the id every platform has (scripts/lib/release_identity.py).
// An installed app takes an update only of its own id and team, so this
// release teaches it exactly one successor, compiled in: nothing a manifest
// says can name another.
//
// macOS keeps the daemon's launchd job tied to the app that registered it
// (its launch constraint names that app's identifier and team), so after the
// swap the old job cannot start the new app. The guard therefore boots the
// old job out and opens the new app, whose window registers its own job
// (SuccessorLabels); put back, it does the reverse.

const (
	// LegacyID is the bundle id every Mewla for Mac before the move has.
	LegacyID = "com.daoleno.mewla"
	// SuccessorID and SuccessorTeam are what it moves to.
	SuccessorID   = "ai.mewla"
	SuccessorTeam = "79Z33YB7DZ"
)

// successorRequirement is the designated requirement of a Developer ID app
// ai.mewla signed by SuccessorTeam, which a staged successor must satisfy
// (tests replace it).
var successorRequirement = `identifier "` + SuccessorID + `" and anchor apple generic` +
	` and certificate 1[field.1.2.840.113635.100.6.2.6] and certificate leaf[field.1.2.840.113635.100.6.1.13]` +
	` and certificate leaf[subject.OU] = "` + SuccessorTeam + `"`

// SuccessorLabels are the successor app's launchd jobs: its bundle job and
// its installed copy (client/macos/package.sh).
var SuccessorLabels = []string{SuccessorID + ".daemon", SuccessorID + ".installed-daemon"}

// successorOf is the one app an app of id may become, or "".
func successorOf(id string) string {
	if id == LegacyID {
		return SuccessorID
	}
	return ""
}

// Moves reports whether the staged app is the installed app's successor
// rather than its next version of the same id.
func Moves(bundle, staged string, run Run) bool {
	installed, err := bundleID(bundle, run)
	if err != nil {
		return false
	}
	next, err := bundleID(staged, run)
	return err == nil && next != installed && next == successorOf(installed)
}

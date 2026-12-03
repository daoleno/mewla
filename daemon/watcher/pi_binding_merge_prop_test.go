package watcher

import (
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Bug 1b1a9d08e: Pi rewrites its own argv, so each poll read a plain "pi"
// from the process table and replaced the launch command with it, and the
// Session lost the --session path that binds its transcript. Property: from
// a launch command that owns a Pi session path, any number of polls that
// detect a Pi process keep a command naming the same flag and path; a poll
// that detects another program takes its command as detected.
func TestPropPiOwnedSessionSurvivesEveryPoll(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		path := "/" + strings.Join(rapid.SliceOfN(rapid.StringMatching(`[a-z0-9._-]{1,8}`), 1, 4).Draw(t, "segments"), "/")
		flag := rapid.SampledFrom([]string{"--session", "--session-dir"}).Draw(t, "flag")
		command := rapid.SampledFrom([]string{"", "env PI_HOME=/tmp/pi ", "/usr/local/bin/"}).Draw(t, "prefix") + "pi " + flag + " " + path
		polls := rapid.SliceOfN(rapid.SampledFrom([]string{"pi", "pi --mode rpc", "/usr/bin/pi", "pi --continue"}), 1, 6).Draw(t, "polls")
		for _, detected := range polls {
			command = mergeWorkerCommandOwnership(command, detected)
			if !strings.HasSuffix(command, " "+flag+" "+path) || commandExecutableBase(command) != "pi" {
				t.Fatalf("after a poll that saw %q the command is %q, want pi %s %s", detected, command, flag, path)
			}
		}
		other := rapid.SampledFrom([]string{"claude", "codex --yolo", "bash"}).Draw(t, "another program")
		if got := mergeWorkerCommandOwnership(command, other); got != other {
			t.Fatalf("a poll that saw %q kept %q", other, got)
		}
	})
}

package server

import (
	"testing"

	"github.com/daoleno/mewla/daemon/watcher"
)

// A Shell the person opens from the app is their own terminal: it never
// carries a Worker identity, so person-only commands (mewla computers add,
// allow, pairing) work there. An agent the app starts keeps its identity for
// its browser tools on a computer with the virtual screen.
func TestAShellThePersonOpensCarriesNoWorkerIdentity(t *testing.T) {
	for _, tc := range []struct {
		name          string
		opts          watcher.CreateSessionOptions
		virtualScreen bool
		want          bool
	}{
		{"shell, screen on", watcher.CreateSessionOptions{Command: ""}, true, false},
		{"shell of spaces, screen on", watcher.CreateSessionOptions{Command: "  "}, true, false},
		{"agent, screen on", watcher.CreateSessionOptions{Command: "claude"}, true, true},
		{"agent, no virtual screen", watcher.CreateSessionOptions{Command: "claude"}, false, false},
		{"hidden agent, screen on", watcher.CreateSessionOptions{Command: "claude", Hidden: true}, true, false},
	} {
		if got := workerIdentityForScreen(tc.opts, tc.virtualScreen); got != tc.want {
			t.Errorf("%s: identity = %v, want %v", tc.name, got, tc.want)
		}
	}
}

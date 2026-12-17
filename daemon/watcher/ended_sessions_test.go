package watcher

import (
	"runtime"
	"testing"

	"github.com/daoleno/mewla/daemon/sessionhost"
)

// How a Session's program ended decides whether it leaves the list at once
// (owner 12-17: an exit or Ctrl-D is the person's) or stays as failed.
func TestEndedNormallyIsThePersonsEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("signal codes are Unix's")
	}
	cases := []struct {
		name   string
		code   int
		signal string
		agent  bool
		want   bool
	}{
		{"shell exit", 0, "", false, true},
		{"shell Ctrl-D after a failed command", 1, "", false, true},
		{"shell Ctrl-D after Ctrl-C", 130, "", false, true},
		{"shell window closed", 129, sessionhost.SignalHangup, false, true},
		{"shell killed", 137, sessionhost.SignalKill, false, false},
		{"shell segfault", 139, "SIGSEGV", false, false},
		{"agent quit", 0, "", true, true},
		{"agent Ctrl-C", 130, "", true, true},
		{"agent Ctrl-C, exec'd", 130, sessionhost.SignalInterrupt, true, true},
		{"agent stopped", 143, "", true, true},
		{"agent error", 1, "", true, false},
		{"agent killed under the shell", 137, "", true, false},
		{"agent killed, exec'd", 137, sessionhost.SignalKill, true, false},
	}
	for _, c := range cases {
		if got := endedNormally(c.code, c.signal, c.agent); got != c.want {
			t.Errorf("%s: endedNormally(%d, %q, agent=%v) = %v, want %v", c.name, c.code, c.signal, c.agent, got, c.want)
		}
	}
}

package main

import (
	"fmt"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bug 5b62ba415: a tap on Restart terminals that the app still showed after
// the host was already replaced restarted the current host and ended every
// terminal opened since. Property: whatever version the host runs and however
// many terminals are open, the tap restarts the host only when it is behind.
func TestPropRestartTerminalsOnlyWhenTheHostIsBehind(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		version := fmt.Sprintf("0.%d.%d", rapid.IntRange(3, 5).Draw(t, "minor"), rapid.IntRange(0, 20).Draw(t, "patch"))
		alive := make([]string, rapid.IntRange(0, 4).Draw(t, "terminals"))
		for i := range alive {
			alive[i] = fmt.Sprintf("mh-%d", i)
		}
		h, host, _, _ := newHostUpgraderFixture(version, alive...)
		if err := h.RestartNow(); err == nil {
			// A tap that was taken restarts in the background.
			deadline := time.Now().Add(200 * time.Millisecond)
			for host.count() == 0 && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
		}
		if restarted := host.count() > 0; restarted && !hostBehind(version) {
			t.Fatalf("host %s (behind=%v) with %d terminals was restarted by a tap", version, hostBehind(version), len(alive))
		}
	})
}

//go:build !windows

package computers_test

import (
	"context"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
)

// The computer that may use another lists how busy that one is, as it said;
// the other way round, without that yes, nothing is told.
func TestAComputerInUseTellsItsLoadOnlyToTheOneAllowed(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	cpu := 37.5
	sampled := time.Now().UTC().Truncate(time.Second)
	mac.load.Store(&computers.Load{SampledAt: sampled, State: "ok", CPUPercent: &cpu, Load1: 6.2, Cores: 18, MemoryTotal: 64 << 30, MemoryUsed: 20 << 30, DiskTotal: 900 << 30, DiskFree: 300 << 30})
	linux.load.Store(&computers.Load{SampledAt: sampled, Load1: 1, Cores: 8})
	var started []string
	bind(linux, &started)
	bind(mac, &started)
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "mac's load on linux", func() bool { view := linux.peer("mac"); return view.Online && view.Load != nil })
	got := linux.peer("mac").Load
	if got.Cores != 18 || got.MemoryUsed != 20<<30 || got.CPUPercent == nil || *got.CPUPercent != cpu || !got.SampledAt.Equal(sampled) {
		t.Fatalf("mac's load on linux = %+v", got)
	}
	// mac may not use linux: linux's load never reaches it.
	time.Sleep(300 * time.Millisecond)
	if view := mac.peer("linux"); view.Load != nil {
		t.Fatalf("linux told its load to a computer it never allowed: %+v", view.Load)
	}
}

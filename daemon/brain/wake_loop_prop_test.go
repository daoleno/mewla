package brain

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bug a50184b0f: the lifecycle scheduler re-armed on a wake time that a pass
// could not settle (a held claim, a failing reconcile), so it ran passes back
// to back at full CPU. Property: for any backoff base and cap, a wake time
// that stays due through every pass is retried at most 1 + log2(cap/base) +
// window/cap times in a window (twice that, for slack). Late timers only
// lower the count, so the bound holds on a loaded machine.
func TestPropWakeLoopBacksOffAStuckWakeTime(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		base := time.Duration(rapid.IntRange(100, 400).Draw(t, "base µs")) * time.Microsecond
		doublings := rapid.IntRange(0, 3).Draw(t, "doublings")
		ceiling := base << doublings
		const window = 15 * time.Millisecond
		stuck := time.Now().Add(-time.Duration(rapid.IntRange(0, 1000).Draw(t, "overdue ms")) * time.Millisecond)
		var passes atomic.Int64
		ctx, cancel := context.WithTimeout(context.Background(), window)
		defer cancel()
		runWakeLoop(ctx, wakeLoop{
			next:    func() (time.Time, bool) { return stuck, true },
			wakeups: make(chan struct{}),
			now:     time.Now,
			pass:    func() { passes.Add(1) },
			base:    base,
			max:     ceiling,
			logf:    func(string, ...any) {},
		})
		bound := int64(2 * (1 + doublings + 1 + int(window/ceiling)))
		if got := passes.Load(); got > bound {
			t.Fatalf("base %s cap %s: %d passes in %s on a wake time no pass settles (bound %d)", base, ceiling, got, window, bound)
		}
	})
}

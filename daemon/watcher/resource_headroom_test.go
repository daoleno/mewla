package watcher

import (
	"strings"
	"testing"
	"time"
)

const gib = uint64(1 << 30)

// A 30 GiB machine with 15 GiB of swap, the shape of 12-01.
func headroomFixture(available, swapUsed uint64) MachineResourceSnapshot {
	return MachineResourceSnapshot{Memory: &MemoryResource{TotalBytes: 30 * gib, AvailableBytes: available, SwapTotalBytes: 15 * gib, SwapUsedBytes: swapUsed}}
}

// Swap used up with half the memory available is not pressure (12-11: the
// kernel leaves pages in swap after a peak). Headroom under two heavy starts
// is told once it holds, saying swap is used up; memory then collapsing to
// under one heavy start is told on the next sample, with the sentence about
// what the next start will do. On 12-01 neither was said: the kill came 17 s
// after the last of it started to go.
func TestSwapExhaustedThenCollapseIsToldBeforeTheKill(t *testing.T) {
	m := NewPressureMachine(DefaultResourceThresholds())
	at := time.Unix(10_000, 0)
	step := func(seconds int, available uint64) (PressureState, []PressureSignal, bool) {
		return m.Step(headroomFixture(available, 15*gib), at.Add(time.Duration(seconds)*time.Second))
	}
	step(0, 148*gib/10)
	if state, signals, notify := step(20, 148*gib/10); state != PressureNormal || notify || len(signals) != 0 {
		t.Fatalf("full swap, 14.8 of 30 GiB available: state=%s notify=%v signals=%+v", state, notify, signals)
	}
	step(21, 11*gib)
	state, signals, notify := step(41, 11*gib)
	if state != PressureElevated || !notify || signals[len(signals)-1].Name != "memory.headroom_gib" {
		t.Fatalf("headroom under two heavy starts: state=%s notify=%v signals=%+v", state, notify, signals)
	}
	if warning := MemoryWarning(ResourcePressureEvent{Crossed: signals, Memory: headroomFixture(11*gib, 15*gib).Memory}); !strings.HasPrefix(warning, "Swap is used up: the 11.0 GiB of memory available is all that is left") {
		t.Fatal(warning)
	}
	step(45, 9*gib)
	if state, _, notify = step(50, 55*gib/10); state != PressureElevated || notify {
		t.Fatalf("first critical sample: %s %v", state, notify)
	}
	state, signals, notify = step(55, 2*gib)
	if state != PressureCritical || !notify {
		t.Fatalf("collapse not told on the next sample: %s %v %+v", state, notify, signals)
	}
	warning := MemoryWarning(ResourcePressureEvent{Crossed: signals, Memory: headroomFixture(2*gib, 15*gib).Memory})
	if !strings.HasPrefix(warning, "Only 2.0 GiB of memory and swap is left: the next emulator or VM start") {
		t.Fatal(warning)
	}
}

// Plenty of RAM with an old small swap full is not pressure; swap with room
// left keeps low available memory a matter for available_percent alone.
func TestFullSwapWithHalfTheMemoryFreeAndFreeSwapAreNotHeadroomSignals(t *testing.T) {
	m := NewPressureMachine(DefaultResourceThresholds())
	if signals := m.signals(headroomFixture(20*gib, 15*gib)); len(signals) != 0 {
		t.Fatalf("full swap, 20 of 30 GiB available: %+v", signals)
	}
	for _, signal := range m.signals(headroomFixture(5*gib, 2*gib)) {
		if signal.Name == "memory.headroom_gib" {
			t.Fatalf("13 GiB of swap free: %+v", signal)
		}
	}
}

// A climb from elevated to critical keeps the time it began.
func TestEscalatingClimbKeepsItsStart(t *testing.T) {
	m := NewPressureMachine(DefaultResourceThresholds())
	at := time.Unix(10_000, 0)
	m.Step(pressureFixture(140), at)                   // 14%: elevated begins
	m.Step(pressureFixture(60), at.Add(5*time.Second)) // 6%: critical, same climb
	state, _, notify := m.Step(pressureFixture(60), at.Add(10*time.Second))
	if state != PressureCritical || !notify {
		t.Fatalf("critical memory 10 s into a climb: %s %v", state, notify)
	}
}

// A restart keeps a climb's start (a dev reload must not reset the wait).
func TestPressureClimbSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	first := NewResourceSampler()
	first.ConfigureResourceFiles(dir)
	at := time.Unix(10_000, 0)
	first.machine.Step(pressureFixture(140), at)
	if err := first.saveResourceState(); err != nil {
		t.Fatal(err)
	}
	second := NewResourceSampler()
	second.ConfigureResourceFiles(dir)
	if second.machine.candidate != PressureElevated || !second.machine.since.Equal(at) {
		t.Fatalf("climb lost: %q since %s", second.machine.candidate, second.machine.since)
	}
	if state, _, notify := second.machine.Step(pressureFixture(140), at.Add(20*time.Second)); state != PressureElevated || !notify {
		t.Fatalf("after restart: %s %v", state, notify)
	}
}

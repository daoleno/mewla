package watcher

import (
	"testing"
	"time"
)

// 12-11 on the dev machine: 30.5 GiB of RAM, 15.2 GiB of swap left ~96% used
// after a peak (the kernel does not page it back), available memory swinging
// 13.5-16.6 GiB with CPU idle. That is not pressure, and Brain was woken
// about it every ~15 minutes.
func TestFullSwapAfterAPeakWithMemoryToSpareIsNotPressure(t *testing.T) {
	m := NewPressureMachine(DefaultResourceThresholds())
	at := time.Unix(10_000, 0)
	total, swap := uint64(305)*gib/10, uint64(152)*gib/10
	told := 0
	for second := 0; second <= 3600; second += 5 {
		// a few minutes under half of RAM, a few over, for an hour
		available := uint64(135) * gib / 10
		if (second/240)%2 == 1 {
			available = 166 * gib / 10
		}
		snap := MachineResourceSnapshot{Memory: &MemoryResource{TotalBytes: total, AvailableBytes: available, SwapTotalBytes: swap, SwapUsedBytes: swap * 96 / 100}}
		if _, signals, notify := m.Step(snap, at.Add(time.Duration(second)*time.Second)); notify {
			told++
			t.Logf("t=%ds told %s %+v", second, m.State, signals)
		}
	}
	if told != 0 {
		t.Fatalf("full swap with 13.5-16.6 of 30.5 GiB available was told %d times", told)
	}
}

// A signal that comes and goes is told once: going back to elevated with
// nothing new, soon after it was last elevated, changes the state without
// waking Brain, and so does leaving it again. A new signal, critical, or a
// return after a quiet half hour is told.
func TestElevatedFlappingIsToldOnce(t *testing.T) {
	m := NewPressureMachine(DefaultResourceThresholds())
	at := time.Unix(10_000, 0)
	io := func(full float64) MachineResourceSnapshot {
		return MachineResourceSnapshot{Memory: &MemoryResource{TotalBytes: 30 * gib, AvailableBytes: 20 * gib}, PSI: &PressureSnapshot{IO: PressureResource{Full: &PressureAverages{Avg10: full}}}}
	}
	told := []PressureState{}
	run := func(from, to int, snap MachineResourceSnapshot) {
		for s := from; s < to; s += 5 {
			state, sig, notify := m.Step(snap, at.Add(time.Duration(s)*time.Second))
			if notify {
				t.Logf("t=%d %s %+v", s, state, sig)
				told = append(told, state)
			}
		}
	}
	run(0, 60, io(25))    // elevated, told
	run(60, 120, io(1))   // recovery, told
	run(120, 180, io(25)) // back with nothing new: quiet
	if m.State != PressureElevated {
		t.Fatalf("the state still follows the machine: %s", m.State)
	}
	run(180, 240, io(1)) // and its recovery: quiet
	if len(told) != 2 || told[0] != PressureElevated || told[1] != PressureNormal {
		t.Fatalf("flap told %v", told)
	}
	cpu := io(25)
	cpu.CPU = &CPUResource{UtilizationPercent: ptr(95)}
	run(240, 300, cpu) // a new signal is news
	if len(told) != 3 || told[2] != PressureElevated {
		t.Fatalf("a new signal: %v", told)
	}
	run(300, 360, io(1))
	run(360, 2400, io(1)) // a quiet half hour
	run(2400, 2460, io(25))
	if len(told) != 5 || told[4] != PressureElevated {
		t.Fatalf("after a quiet half hour: %v", told)
	}
}

func ptr(v float64) *float64 { return &v }

package brain

import (
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/watcher"
)

// brainTakesNextReview is Brain's host taking the next review it is handed
// (one Brain turn) and closing it. It reports whether there was one.
func brainTakesNextReview(t *testing.T, store *Store) (string, bool) {
	t.Helper()
	claimed, ok, err := store.ClaimNextReviewAction("brain-host:@pressure")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		return "", false
	}
	resolveClaimedHostTurnForTest(t, store, claimed)
	if _, _, err := store.ConsumeReviewDelivery(claimed.WorkID, claimed.HandlingID, claimed.ProviderTurnID); err != nil {
		t.Fatal(err)
	}
	resolveDeliveredReview(t, store, claimed.WorkID, WorkDispositionComplete)
	return claimed.WorkID, true
}

// A Mac whose memory pressure moves between warn and critical every few
// minutes, with nobody at it, wakes Brain once per change of what it knows,
// not at every flip: v0.4.5 took 960 Brain turns a day over this, each one
// re-reading Brain's whole context on the person's Claude key (12-20). A
// flip that is no news makes no Work (so no tray line and no live push), and
// pressure that returns after a quiet half hour is news again.
func TestFlappingPressureWakesBrainOncePerChange(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const thread = "pressure-news"
	if err := store.SetChatState(ChatState{ThreadID: thread}); err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return clock }
	personHasSpoken(t, store, thread)
	service := NewService(store, &fakeWatcher{}, nil)
	service.now = func() time.Time { return clock }
	machine := watcher.NewPressureMachine(watcher.DefaultResourceThresholds())
	quiet := 10.0
	sample := func(level string) (string, bool) {
		clock = clock.Add(5 * time.Second)
		state, signals, notify := machine.Step(watcher.MachineResourceSnapshot{
			SampledAt:      clock,
			Memory:         &watcher.MemoryResource{TotalBytes: 36 << 30, AvailableBytes: 12 << 30},
			MemoryPressure: &watcher.MemoryPressure{Level: level},
			CPU:            &watcher.CPUResource{UtilizationPercent: &quiet},
		}, clock)
		if !notify {
			return "", false
		}
		previous := watcher.PressureNormal
		if err := service.RouteResourcePressure(watcher.ResourcePressureEvent{
			State: state, PreviousState: previous, SampledAt: clock, Crossed: signals,
			MemoryPressure: &watcher.MemoryPressure{Level: level},
		}); err != nil {
			t.Fatal(err)
		}
		return resourcePressureWorkPrefix + clock.UTC().Format("20060102T150405.000000000Z"), true
	}

	turns, events := 0, 0
	lastEvent := ""
	for i := 0; i < 6*60*60/5; i++ { // six hours, critical one minute in every three
		level := "warn"
		if i%36 >= 24 {
			level = "critical"
		}
		if id, ok := sample(level); ok {
			events++
			lastEvent = id
		}
		if _, ok := brainTakesNextReview(t, store); ok {
			turns++
		}
	}
	if events < 200 {
		t.Fatalf("the sampler told only %d changes; the test does not flap", events)
	}
	if turns != 2 {
		t.Fatalf("%d pressure changes woke Brain %d times; want 2 (elevated, then critical)", events, turns)
	}
	// A flip that is no news makes nothing: no Work, no tray line and so no
	// live push to the phone (Resources shows the pressure as it is).
	items, err := store.ListWork()
	if err != nil {
		t.Fatal(err)
	}
	made := 0
	for _, item := range items {
		if strings.HasPrefix(item.ID, resourcePressureWorkPrefix) {
			made++
		}
	}
	if made != 2 {
		t.Fatalf("%d pressure changes made %d pressure Works; want 2", events, made)
	}
	if _, err := store.Work(lastEvent); err == nil {
		t.Fatal("a repeat flip made a Work")
	}
	// Clear for longer than the quiet half hour, then back: news again.
	for range 45 * 60 / 5 {
		sample("normal")
	}
	turns = 0
	for range 60 / 5 {
		sample("warn")
		if _, ok := brainTakesNextReview(t, store); ok {
			turns++
		}
	}
	if turns != 1 {
		t.Fatalf("pressure back after a quiet hour woke Brain %d times; want 1", turns)
	}
	// A sample left pending across a month's stop is not told at start.
	stale := clock.Add(-31 * 24 * time.Hour)
	if err := service.RouteResourcePressure(watcher.ResourcePressureEvent{
		State: watcher.PressureCritical, PreviousState: watcher.PressureNormal, SampledAt: stale,
		Crossed: []watcher.PressureSignal{{Name: "disk.free_percent:/", State: watcher.PressureCritical}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Work(resourcePressureWorkPrefix + stale.Format("20060102T150405.000000000Z")); err == nil {
		t.Fatal("a month-old pending sample was told")
	}
}

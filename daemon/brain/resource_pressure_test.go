package brain

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

func TestResourcePressureUsesDurableEventLaneAndKeepsPayload(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SetChatState(ChatState{ThreadID: "resource-test-thread"}); err != nil {
		t.Fatal(err)
	}
	service := newTestService(t, store, &fakeWatcher{}, nil)
	now := time.Now().UTC()
	event := watcher.ResourcePressureEvent{State: "elevated", PreviousState: "normal", SampledAt: now, SnapshotEndpoint: "get_resource_telemetry", Memory: &watcher.MemoryResource{TotalBytes: 32 << 30, AvailableBytes: 4 << 30}, Consumers: []watcher.ProcessConsumer{{WorkerID: "worker1", Owner: "worker", Commands: []string{"qemu-system-x86"}, RSSBytes: 700}}}
	// A missing host leaves the event pending; no user-input path is involved.
	_ = service.RouteResourcePressure(event)
	items, err := store.ListWork()
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	events, err := store.ListWorkEvents(items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var found WorkEvent
	for _, e := range events {
		if e.Kind == "resource_pressure" {
			found = e
		}
	}
	if found.ID == "" || !found.Actionable || !json.Valid([]byte(found.DetailsJSON)) {
		t.Fatalf("missing durable resource event %+v", events)
	}
	_ = service.RouteResourcePressure(event)
	again, _ := store.ListWorkEvents(items[0].ID)
	if len(again) != len(events) {
		t.Fatal("duplicate transition event")
	}
	action := WorkReviewAction{EventID: found.ID, WorkID: items[0].ID, Kind: found.Kind, DetailsJSON: found.DetailsJSON, DeliveryWorkRevision: 1, HandlingID: "handling", ProviderTurnID: "turn"}
	text, err := marshalDirectWorkEventInput(action, items[0])
	if err != nil {
		t.Fatal(err)
	}
	input, ok := work.ParseCanonicalDirectWorkEventInput(text)
	if !ok || !work.IsDirectWorkEventPresentationInput(text) {
		t.Fatal("not a reserved event envelope")
	}
	var payload resourcePressureBrief
	if err = json.Unmarshal(input.ResourcePressure, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.State != "elevated" || payload.MemoryGiB == 0 || len(payload.Consumers) != 1 || payload.Consumers[0].WorkerID != "worker1" || payload.Snapshot != "mewla resources --json" {
		t.Fatal(payload)
	}
	// Process rows, trend and PSI stay in mewla resources --json.
	for _, detail := range []string{"commands", "trend", "psi", "qemu"} {
		if strings.Contains(string(input.ResourcePressure), detail) {
			t.Fatalf("envelope kept snapshot detail %q: %s", detail, input.ResourcePressure)
		}
	}
	event.State = "normal"
	event.PreviousState = "elevated"
	event.SampledAt = now.Add(time.Minute)
	_ = service.RouteResourcePressure(event)
	items, _ = store.ListWork()
	if len(items) != 1 || items[0].Status != WorkCancelled {
		t.Fatal("recovery must close the unreviewed pressure Work without queuing a turn", items)
	}
}

func TestResourcePressureSupersedesOnlyUnengagedEarlierWork(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SetChatState(ChatState{ThreadID: "resource-test-thread"}); err != nil {
		t.Fatal(err)
	}
	service := newTestService(t, store, &fakeWatcher{}, nil)
	personHasSpoken(t, store, "resource-test-thread")
	now := time.Now().UTC()
	route := func(state watcher.PressureState, at time.Time, crossed ...string) string {
		event := watcher.ResourcePressureEvent{State: state, PreviousState: "normal", SampledAt: at, SnapshotEndpoint: "get_resource_telemetry"}
		for _, name := range crossed {
			event.Crossed = append(event.Crossed, watcher.PressureSignal{Name: name, State: state})
		}
		_ = service.RouteResourcePressure(event)
		return resourcePressureWorkPrefix + at.UTC().Format("20060102T150405.000000000Z")
	}
	status := func(id string) WorkStatus {
		item, err := store.Work(id)
		if err != nil {
			t.Fatal(err)
		}
		return item.Status
	}

	first := route("elevated", now)
	second := route("critical", now.Add(time.Minute))
	if status(first) != WorkCancelled {
		t.Fatalf("unreviewed earlier pressure Work stays %s", status(first))
	}
	if s := status(second); s == WorkDone || s == WorkCancelled {
		t.Fatalf("latest pressure Work must stay open, got %s", status(second))
	}

	// A Host delivery lease means Brain is handling it; a newer event must not
	// cancel it underneath that turn.
	if _, claimed, err := store.ClaimNextReviewAction("host:@1"); err != nil || !claimed {
		t.Fatalf("claim=%v err=%v", claimed, err)
	}
	// A new signal is news to Brain (resourceHeard), so it is made.
	third := route("elevated", now.Add(2*time.Minute), "disk.free_percent:/")
	if status(second) == WorkCancelled || status(third) == WorkCancelled {
		t.Fatalf("engaged=%s latest=%s", status(second), status(third))
	}

	// The undelivered test claim was released by lane reconciliation; hold it
	// again so recovery meets an engaged Work.
	if _, claimed, err := store.ClaimNextReviewAction("host:@1"); err != nil || !claimed {
		t.Fatalf("reclaim=%v err=%v", claimed, err)
	}
	// Recovery closes unreviewed pressure Work and queues nothing new.
	route("normal", now.Add(3*time.Minute))
	items, err := store.ListWork()
	if err != nil || len(items) != 3 {
		t.Fatalf("recovery created Work: %d %v", len(items), err)
	}
	if status(third) != WorkCancelled || status(second) == WorkCancelled {
		t.Fatalf("after recovery engaged=%s unreviewed=%s", status(second), status(third))
	}
}

// A first run's Brain thread is the person's: a resource alert before their
// first message stays off it (the thread stays blank) and is a
// tray card instead; the first message hands Brain the alert. Watch's and an
// outside agent's inputs are not a person speaking.
func TestAResourceAlertWaitsForThePersonsFirstMessage(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const (
		hostID   = "brain-host:@first-message"
		threadID = "first-message-thread"
	)
	if err := store.SetChatState(ChatState{ThreadID: threadID}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetHostSession(hostID, "codex"); err != nil {
		t.Fatal(err)
	}
	fw := &fakeWatcher{
		sessions:         map[string]*classifier.Worker{hostID: {ID: hostID, Hidden: true, State: classifier.StateDone}},
		ownedGenerations: map[string]string{hostID: "host-generation"},
		outcomes:         map[string]watcher.InputOutcome{},
		turnStore:        store,
	}
	service := newTestService(t, store, fw, nil)
	now := time.Now().UTC()
	event := watcher.ResourcePressureEvent{State: watcher.PressureElevated, PreviousState: watcher.PressureNormal, SampledAt: now,
		Crossed: []watcher.PressureSignal{{Name: "disk.free_percent:/", Value: 4, Threshold: 10, State: watcher.PressureElevated}}}
	if err := service.RouteResourcePressure(event); err != nil {
		t.Fatal(err)
	}
	id := resourcePressureWorkPrefix + now.Format("20060102T150405.000000000Z")
	if delivered, err := service.ReconcileHostLane(); err != nil || delivered {
		t.Fatalf("delivered before the first message: %v %v", delivered, err)
	}
	if len(fw.sentCalls) != 0 {
		t.Fatalf("Brain's agent was sent %+v", fw.sentCalls)
	}
	if rows, err := store.ThreadTimeline(threadID, 0); err != nil || len(rows) != 0 {
		t.Fatalf("the empty thread got rows: %+v %v", rows, err)
	}
	item, err := store.Work(id)
	if err != nil || item.Question != "Disk / is 96% full." || item.Review == nil {
		t.Fatalf("the tray card: %+v %v", item, err)
	}

	// Watch and an outside agent are not the person.
	for _, receipt := range []string{"watch:triage:0123456789abcdef", "agent:req-1:0"} {
		if _, err := service.SubmitExternalUserInput(receipt, "machine input "+receipt); err != nil {
			t.Fatal(err)
		}
	}
	if store.PersonHasSpoken() {
		t.Fatal("a machine input counted as the person")
	}
	if lease := reviewLeaseOf(t, store, id); lease != nil {
		t.Fatalf("claimed on a machine input: %+v", lease)
	}

	if disposition, err := service.SubmitExternalUserInput("app:first", "Hello"); err != nil || disposition != ExternalInputAccepted {
		t.Fatalf("first message: %v %v", disposition, err)
	}
	if !store.PersonHasSpoken() {
		t.Fatal("the first message did not count")
	}
	requireReviewDelivered(t, store, id)
	last := fw.sentCalls[len(fw.sentCalls)-1]
	if input, ok := work.ParseCanonicalDirectWorkEventInput(last.text); !ok || input.ResourcePressure == nil {
		t.Fatalf("Brain did not get the alert after the first message: %+v", fw.sentCalls)
	}
	// The tray's line was the daemon's: Brain asks what it decides to.
	if item, err := store.Work(id); err != nil || item.Question != "" {
		t.Fatalf("the held line outlived the hold: %q %v", item.Question, err)
	}
}

// Answering the tray card is the person's first message: Brain gets the
// answer about the alert and the alert itself.
func TestAnsweringAHeldResourceAlertHandsItToBrain(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const hostID = "brain-host:@answer-card"
	if err := store.SetChatState(ChatState{ThreadID: "answer-card-thread"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetHostSession(hostID, "codex"); err != nil {
		t.Fatal(err)
	}
	fw := &fakeWatcher{
		sessions:         map[string]*classifier.Worker{hostID: {ID: hostID, Hidden: true, State: classifier.StateDone}},
		ownedGenerations: map[string]string{hostID: "host-generation"},
		outcomes:         map[string]watcher.InputOutcome{},
		turnStore:        store,
	}
	service := newTestService(t, store, fw, nil)
	now := time.Now().UTC()
	if err := service.RouteResourcePressure(watcher.ResourcePressureEvent{State: watcher.PressureElevated, PreviousState: watcher.PressureNormal, SampledAt: now,
		Warning: "Only 1.2 GiB of memory and swap is left before the kernel's OOM killer kills a process: an emulator or VM start takes 2-5 GiB of it."}); err != nil {
		t.Fatal(err)
	}
	id := resourcePressureWorkPrefix + now.Format("20060102T150405.000000000Z")
	if item, _ := store.Work(id); item.Question != "Only 1.2 GiB of memory and swap is left before the kernel's OOM killer kills a process." {
		t.Fatalf("the tray card: %q", item.Question)
	}
	if _, err := service.ActOnWork(WorkUserActionRequest{WorkID: id, Kind: WorkUserReply, Text: "Free some memory"}); err != nil {
		t.Fatal(err)
	}
	if !store.PersonHasSpoken() {
		t.Fatal("an answer on the card did not count")
	}
	requireReviewDelivered(t, store, id)
	if item, _ := store.Work(id); item.Question != "" {
		t.Fatalf("the card stays after the answer: %q", item.Question)
	}
}

// personHasSpoken records one message a person sent Brain, so the machine's
// own alerts are not held for the first one.
func personHasSpoken(t *testing.T, store *Store, threadID string) {
	t.Helper()
	if _, _, err := store.PrepareBrainInputAdmission(BrainInputAdmission{
		RequestID: "person-spoke", ThreadID: threadID, HostSessionID: "host:@0", SessionID: "host:@0", DisplayBody: "hello",
	}); err != nil {
		t.Fatal(err)
	}
}

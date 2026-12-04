package server

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/attachment"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/calendar"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

func TestSubscriptionPublishesProviderTranscriptWithBrainOverlay(t *testing.T) {
	baseTime := time.Date(2026, 7, 16, 6, 0, 0, 0, time.UTC)
	service, calendarStore := newBrainCalendarFixture(t, "thread-1")
	result := finishScheduledResult(t, calendarStore, "item", "Provider check", "thread-1", "Calendar result from Brain.", "")

	var loads atomic.Int32
	srv := &Server{
		watcher:  watcher.New(time.Second),
		brain:    service,
		calendar: calendarStore,
		providerConversationLoader: func(_ *work.ProviderConversationReader, workerID string) (work.CodexConversation, error) {
			loads.Add(1)
			if workerID != "provider-agent" {
				return work.CodexConversation{}, fmt.Errorf("unexpected provider agent %q", workerID)
			}
			return work.CodexConversation{
				Available: true,
				Source:    "claude_transcript",
				Path:      "/provider/session.jsonl",
				SessionID: "provider-session",
				CWD:       "/provider/workspace",
				Activity: &work.ProviderActivity{
					ID:        "provider-activity",
					Status:    work.ProviderActivityRunning,
					StartedAt: baseTime.Format(time.RFC3339Nano),
				},
				Events: []work.CodexConversationEvent{{
					ID:        "provider-event",
					Seq:       1,
					Timestamp: baseTime.Format(time.RFC3339Nano),
					Kind:      "assistant_message",
					Role:      "assistant",
					Body:      "Provider-owned history.",
					Source:    "claude_transcript",
				}},
			}, nil
		},
	}
	conn := openThinProxyTestSocket(t, srv)
	request := clientMessage{
		Type:                 "codex_conversation_subscribe",
		RequestID:            "subscription-1",
		TargetID:             "provider-agent",
		Cwd:                  "/provider/workspace",
		Command:              "claude",
		StartedAt:            json.RawMessage(`"2026-07-16T06:00:00Z"`),
		ConversationScopeKey: "brain-thread:thread-1",
	}
	if err := conn.WriteJSON(request); err != nil {
		t.Fatal(err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var response struct {
		Type         string                 `json:"type"`
		RequestID    string                 `json:"request_id"`
		Conversation work.CodexConversation `json:"conversation"`
	}
	if err := conn.ReadJSON(&response); err != nil {
		t.Fatal(err)
	}
	if response.Type != "codex_conversation_snapshot" || response.RequestID != request.RequestID {
		t.Fatalf("subscription response = %#v", response)
	}
	conversation := response.Conversation
	if conversation.Source != "brain_chat" || conversation.Path != "/provider/session.jsonl" ||
		conversation.CWD != "/provider/workspace" || conversation.SessionID != "brain-thread:thread-1" {
		t.Fatalf("provider/Brain fields = %#v", conversation)
	}
	if ids := fmt.Sprint(conversationEventIDs(conversation.Events)); ids != fmt.Sprintf("[provider-event %s]", result.ID) {
		t.Fatalf("subscription events = %s", ids)
	}
	if conversation.Events[0].Body != "Provider-owned history." ||
		conversation.Events[1].Source != "calendar_result" {
		t.Fatalf("subscription event sources = %#v", conversation.Events)
	}
	if conversation.Activity != nil {
		t.Fatalf("detached provider transcript retained Activity: %#v", conversation.Activity)
	}
	if got := loads.Load(); got != 1 {
		t.Fatalf("provider transcript loads before first snapshot = %d, want 1", got)
	}
}

func TestConversationSubscriptionOwnsReaderForExactlyItsLifetime(t *testing.T) {
	loads := make(chan *work.ProviderConversationReader, 128)
	srv := &Server{
		watcher: watcher.New(time.Second),
		providerConversationLoader: func(reader *work.ProviderConversationReader, workerID string) (work.CodexConversation, error) {
			if workerID != "provider-agent" {
				return work.CodexConversation{}, fmt.Errorf("unexpected provider agent %q", workerID)
			}
			loads <- reader
			return work.CodexConversation{
				Available: true,
				Source:    "test_provider",
				Path:      "/test/provider/session.jsonl",
				SessionID: "test-provider-session",
				Events:    []work.CodexConversationEvent{},
			}, nil
		},
	}
	conn := openThinProxyTestSocket(t, srv)
	subscribe := clientMessage{
		Type:      "codex_conversation_subscribe",
		RequestID: "reader-lifetime",
		TargetID:  "provider-agent",
		Cwd:       "/provider/workspace",
		Command:   "codex",
		StartedAt: json.RawMessage(`"2026-07-17T00:00:00Z"`),
	}

	writeConversationSubscriptionRequest(t, conn, subscribe)
	readConversationSubscriptionSnapshot(t, conn, subscribe.RequestID)
	first := waitForProviderReaderLoad(t, loads)

	writeConversationSubscriptionRequest(t, conn, clientMessage{
		Type:      "codex_conversation_unsubscribe",
		RequestID: subscribe.RequestID,
	})
	waitForConversationSubscriptionCount(t, srv, 0)
	drainProviderReaderLoads(loads)
	assertNoProviderReaderLoad(t, loads)

	writeConversationSubscriptionRequest(t, conn, subscribe)
	readConversationSubscriptionSnapshot(t, conn, subscribe.RequestID)
	second := waitForProviderReaderLoad(t, loads)
	if second == first {
		t.Fatal("later subscription reused the ended subscription's provider reader")
	}

	// Replacing the same subscription ID cancels the old goroutine and starts a
	// fresh ownership lifetime.
	writeConversationSubscriptionRequest(t, conn, subscribe)
	readConversationSubscriptionSnapshot(t, conn, subscribe.RequestID)
	third := waitForDifferentProviderReader(t, loads, second)
	if third == first {
		t.Fatal("replacement subscription reused an earlier provider reader")
	}
	time.Sleep(codexConversationSubscriptionInterval + 40*time.Millisecond)
	for {
		select {
		case reader := <-loads:
			if reader != third {
				t.Fatalf("replaced subscription continued loading with old reader %p; current %p", reader, third)
			}
		default:
			goto replacementChecked
		}
	}

replacementChecked:
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	waitForConversationSubscriptionCount(t, srv, 0)
	drainProviderReaderLoads(loads)
	assertNoProviderReaderLoad(t, loads)
}

func writeConversationSubscriptionRequest(t *testing.T, conn interface{ WriteJSON(any) error }, request clientMessage) {
	t.Helper()
	if err := conn.WriteJSON(request); err != nil {
		t.Fatal(err)
	}
}

func readConversationSubscriptionSnapshot(t *testing.T, conn interface {
	SetReadDeadline(time.Time) error
	ReadJSON(any) error
}, requestID string) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var response struct {
		Type      string `json:"type"`
		RequestID string `json:"request_id"`
	}
	if err := conn.ReadJSON(&response); err != nil {
		t.Fatal(err)
	}
	if response.Type != "codex_conversation_snapshot" || response.RequestID != requestID {
		t.Fatalf("subscription response = %#v", response)
	}
}

func waitForProviderReaderLoad(t *testing.T, loads <-chan *work.ProviderConversationReader) *work.ProviderConversationReader {
	t.Helper()
	select {
	case reader := <-loads:
		return reader
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for provider reader load")
		return nil
	}
}

func waitForDifferentProviderReader(t *testing.T, loads <-chan *work.ProviderConversationReader, previous *work.ProviderConversationReader) *work.ProviderConversationReader {
	t.Helper()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case reader := <-loads:
			if reader != previous {
				return reader
			}
		case <-deadline.C:
			t.Fatal("timed out waiting for fresh replacement provider reader")
			return nil
		}
	}
}

func waitForConversationSubscriptionCount(t *testing.T, srv *Server, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		srv.mu.Lock()
		count := 0
		for _, subscriptions := range srv.codexSubs {
			count += len(subscriptions)
		}
		srv.mu.Unlock()
		if count == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("conversation subscription count did not reach %d", want)
}

func drainProviderReaderLoads(loads <-chan *work.ProviderConversationReader) {
	for {
		select {
		case <-loads:
		default:
			return
		}
	}
}

func assertNoProviderReaderLoad(t *testing.T, loads <-chan *work.ProviderConversationReader) {
	t.Helper()
	select {
	case reader := <-loads:
		t.Fatalf("ended subscription loaded provider conversation with reader %p", reader)
	case <-time.After(codexConversationSubscriptionInterval + 40*time.Millisecond):
	}
}

func TestProviderActivityWireLifecycleHasOneCurrentOwner(t *testing.T) {
	running := &work.ProviderActivity{
		ID:        "provider-activity-a",
		Status:    work.ProviderActivityRunning,
		StartedAt: "2026-07-16T06:00:00Z",
	}
	conversation := work.CodexConversation{
		Available: true,
		SessionID: "provider-session",
		Activity:  running,
		Events:    []work.CodexConversationEvent{},
	}
	snapshot := codexConversationSnapshotPayload(
		"subscription-1",
		"generation-1",
		"provider-agent",
		1,
		conversation,
	)
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(encoded, &wire); err != nil {
		t.Fatal(err)
	}
	wireConversation, ok := wire["conversation"].(map[string]any)
	if !ok {
		t.Fatalf("snapshot conversation = %#v", wire["conversation"])
	}
	wireActivity, ok := wireConversation["activity"].(map[string]any)
	if !ok || wireActivity["id"] != running.ID || wireActivity["status"] != string(work.ProviderActivityRunning) {
		t.Fatalf("snapshot Activity = %#v", wireConversation["activity"])
	}
	for _, rejected := range []string{"active", "turn", "queued_turns", "turn_epoch", "turn_revision"} {
		if _, exists := wireConversation[rejected]; exists {
			t.Fatalf("snapshot published rejected lifecycle field %q", rejected)
		}
	}

	previous := codexConversationSubscriptionSnapshot{
		conversation: conversation,
		revision:     1,
	}
	terminalConversation := conversation
	terminalConversation.Activity = &work.ProviderActivity{
		ID:        running.ID,
		Status:    work.ProviderActivityCompleted,
		StartedAt: running.StartedAt,
		SettledAt: "2026-07-16T06:00:02Z",
	}
	terminal := codexConversationSubscriptionSnapshot{
		conversation: terminalConversation,
		revision:     2,
	}
	delta := codexConversationDeltaPayload(
		"subscription-1",
		"generation-1",
		"provider-agent",
		previous,
		terminal,
		nil,
		nil,
	)
	if got, ok := delta["activity"].(*work.ProviderActivity); !ok || got.Status != work.ProviderActivityCompleted {
		t.Fatalf("terminal delta Activity = %#v", delta["activity"])
	}
	unchanged := codexConversationDeltaPayload(
		"subscription-1",
		"generation-1",
		"provider-agent",
		terminal,
		codexConversationSubscriptionSnapshot{conversation: terminalConversation, revision: 3},
		nil,
		nil,
	)
	if _, exists := unchanged["activity"]; exists {
		t.Fatalf("unchanged delta unexpectedly published Activity: %#v", unchanged["activity"])
	}
	clearedConversation := terminalConversation
	clearedConversation.Activity = nil
	cleared := codexConversationDeltaPayload(
		"subscription-1",
		"generation-1",
		"provider-agent",
		terminal,
		codexConversationSubscriptionSnapshot{conversation: clearedConversation, revision: 3},
		nil,
		nil,
	)
	if _, exists := cleared["activity"]; !exists {
		t.Fatal("clear delta omitted Activity")
	}
	encodedClear, err := json.Marshal(cleared)
	if err != nil {
		t.Fatal(err)
	}
	var wireClear map[string]any
	if err := json.Unmarshal(encodedClear, &wireClear); err != nil {
		t.Fatal(err)
	}
	if value := wireClear["activity"]; value != nil {
		t.Fatalf("clear delta Activity = %#v; want JSON null", value)
	}
	syncStatus := codexConversationSyncStatusPayload(
		"subscription-1",
		"generation-1",
		"provider-agent",
		4,
		"session_not_ready",
	)
	if _, exists := syncStatus["activity"]; exists {
		t.Fatalf("sync status claimed Activity: %#v", syncStatus["activity"])
	}
	if got := conversationForProviderAttachment(conversation, false); got.Activity != nil {
		t.Fatalf("detached conversation retained Activity: %#v", got.Activity)
	}
	if got := conversationForProviderAttachment(conversation, true); got.Activity == nil {
		t.Fatal("attached provider conversation lost Activity")
	}
}

func TestBrainScopedConversationOrdersCalendarResultBeforeLaterChat(t *testing.T) {
	service, calendarStore := newBrainCalendarFixture(t, "thread-1")
	result := finishScheduledResult(t, calendarStore, "item", "Daily Hacker News", "thread-1", "", "Linked Work is no longer observable.")
	baseTime := result.CreatedAt.Add(-time.Minute)
	srv := &Server{brain: service, calendar: calendarStore}
	base := work.CodexConversation{Available: true, Events: []work.CodexConversationEvent{
		{ID: "user-before", Seq: 40, Timestamp: baseTime.Format(time.RFC3339Nano), Kind: "user_message", Role: "user", Body: "Before"},
		{ID: "assistant-after", Seq: 41, Timestamp: baseTime.Add(2 * time.Minute).Format(time.RFC3339Nano), Kind: "assistant_message", Role: "assistant", Body: "Later answer"},
	}}

	got := srv.brainScopedConversation("brain-thread:thread-1", base, baseTime.Add(3*time.Minute))
	if ids := conversationEventIDs(got.Events); fmt.Sprint(ids) != fmt.Sprintf("[user-before %s assistant-after]", result.ID) {
		t.Fatalf("event order = %v", ids)
	}
	event := got.Events[1]
	if event.Kind != "status" || event.Title != "Daily Hacker News failed" || event.Body != "Linked Work is no longer observable." || event.Status != "failed" {
		t.Fatalf("calendar result presentation = %#v", event)
	}
	if got.Activity != nil {
		t.Fatalf("calendar rendering synthesized Activity: %#v", got.Activity)
	}

	reloaded := srv.brainScopedConversation("brain-thread:thread-1", base, baseTime.Add(4*time.Minute))
	if fmt.Sprint(conversationEventIDs(reloaded.Events)) != fmt.Sprint(conversationEventIDs(got.Events)) ||
		codexConversationEventsFingerprint(reloaded.Events) != codexConversationEventsFingerprint(got.Events) {
		t.Fatalf("reload changed provider/Brain timeline: first=%#v reload=%#v", got.Events, reloaded.Events)
	}
}

func TestBrainScopedConversationOrdersAndDeduplicatesCalendarResultsDeterministically(t *testing.T) {
	service, calendarStore := newBrainCalendarFixture(t, "thread-1")
	finishScheduledResult(t, calendarStore, "item-old", "Old", "thread-1", "", "old")
	first := finishScheduledResult(t, calendarStore, "item-a", "First", "thread-1", "first", "")
	finishScheduledResult(t, calendarStore, "item-b", "Second", "thread-1", "second", "")
	canonical := calendarStore.ScheduledResults("thread-1", 0)
	if len(canonical) != 3 {
		t.Fatalf("canonical results = %#v", canonical)
	}
	baseTime := canonical[0].CreatedAt
	latestTime := canonical[len(canonical)-1].CreatedAt
	srv := &Server{brain: service, calendar: calendarStore}
	base := work.CodexConversation{Available: true, Events: []work.CodexConversationEvent{
		{ID: first.ID, Seq: 99, Timestamp: latestTime.Add(time.Minute).Format(time.RFC3339Nano), Kind: "assistant_message", Body: "stale duplicate"},
		{ID: "normal", Seq: 100, Timestamp: latestTime.Add(time.Minute).Format(time.RFC3339Nano), Kind: "assistant_message", Body: "normal"},
	}}

	got := srv.brainScopedConversation("brain-thread:thread-1", base, baseTime)
	want := make([]string, 0, len(canonical)+1)
	for _, result := range canonical {
		want = append(want, result.ID)
	}
	want = append(want, "normal")
	if ids := conversationEventIDs(got.Events); !reflect.DeepEqual(ids, want) {
		t.Fatalf("event order = %v, want %v", ids, want)
	}
	for idx := range canonical {
		if got.Events[idx].Seq != 0 {
			t.Fatalf("calendar projection gained provider sequence identity: %#v", got.Events)
		}
	}
	if got.Events[len(canonical)].Seq != 100 {
		t.Fatalf("merge mutated provider sequence identity: %#v", got.Events)
	}
}

func newBrainCalendarFixture(t *testing.T, currentThread string, historicalThreads ...string) (*brain.Service, *calendar.Store) {
	t.Helper()
	brainStore, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := brainStore.SetChatState(brain.ChatState{ThreadID: currentThread, ThreadIDs: historicalThreads}); err != nil {
		t.Fatal(err)
	}
	calendarStore, err := calendar.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return brain.NewService(brainStore, nil, nil), calendarStore
}

func finishScheduledResult(t *testing.T, store *calendar.Store, itemID, title, threadID, result, failure string) calendar.ScheduledResult {
	t.Helper()
	due := time.Now().UTC().Add(time.Hour)
	item, err := store.Create(calendar.Item{
		ID: itemID, Title: title, Kind: calendar.KindScheduledAction,
		DueAt: &due, Timezone: "UTC", Recurrence: calendar.RecurrenceNone,
		ActionInstruction: "Run", SourceThreadID: threadID,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := store.Claim(item.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishRun(item.ID, run.ID, result, failure); err != nil {
		t.Fatal(err)
	}
	wantID := "calendar_result:" + item.ID + ":" + run.ID
	for _, projected := range store.ScheduledResults(threadID, 0) {
		if projected.ID == wantID {
			return projected
		}
	}
	t.Fatalf("missing Calendar projection %q", wantID)
	return calendar.ScheduledResult{}
}

func conversationEventIDs(events []work.CodexConversationEvent) []string {
	ids := make([]string, 0, len(events))
	for _, event := range events {
		ids = append(ids, event.ID)
	}
	return ids
}

func TestCodexConversationSubscriptionFingerprintTracksProviderPathWithinLogicalScope(t *testing.T) {
	first := work.CodexConversation{
		Available: true,
		SessionID: "brain-thread:logical",
		Path:      "/rollouts/host-a.jsonl",
		Events:    []work.CodexConversationEvent{},
	}
	second := first
	second.Path = "/rollouts/host-b.jsonl"
	if codexConversationSubscriptionFingerprint(first) == codexConversationSubscriptionFingerprint(second) {
		t.Fatal("provider path replacement inside a logical scope must publish a new snapshot")
	}
}

func TestCodexConversationEventFingerprintTracksFileChangeFacts(t *testing.T) {
	zero := 0
	one := 1
	base := work.CodexConversationEvent{
		ID:   "session-1:patch",
		Seq:  10,
		Kind: "patch",
		FileChanges: []work.CodexConversationFileChange{
			{
				Path:      "src/ledger/quote.ts",
				Operation: "update",
				Additions: &zero,
				Deletions: &zero,
			},
		},
	}
	next := base
	next.FileChanges = append([]work.CodexConversationFileChange(nil), base.FileChanges...)
	next.FileChanges[0].Additions = &one

	if codexConversationEventFingerprint(base) == codexConversationEventFingerprint(next) {
		t.Fatal("file-change facts must update the existing event in place")
	}
	if base.ID != next.ID || base.Seq != next.Seq {
		t.Fatal("file-change facts must not replace stable event identity")
	}
}

func TestCodexConversationSubscriptionFingerprintTracksCurrentActivity(t *testing.T) {
	base := work.CodexConversation{
		Available: true,
		SessionID: "provider-session",
		Events:    []work.CodexConversationEvent{},
	}
	running := base
	running.Activity = &work.ProviderActivity{
		ID:        "provider-activity-a",
		Status:    work.ProviderActivityRunning,
		StartedAt: "2026-07-16T06:00:00Z",
	}
	terminal := running
	terminal.Activity = &work.ProviderActivity{
		ID:        running.Activity.ID,
		Status:    work.ProviderActivityCompleted,
		StartedAt: running.Activity.StartedAt,
		SettledAt: "2026-07-16T06:00:02Z",
	}
	if codexConversationSubscriptionFingerprint(base) == codexConversationSubscriptionFingerprint(running) {
		t.Fatal("starting provider Activity did not change subscription fingerprint")
	}
	if codexConversationSubscriptionFingerprint(running) == codexConversationSubscriptionFingerprint(terminal) {
		t.Fatal("settling provider Activity did not change subscription fingerprint")
	}
}

func TestConversationEventFingerprintCoversAttachments(t *testing.T) {
	base := work.CodexConversationEvent{ID: "u1", Kind: "user_message", Body: "look"}
	withFile := base
	withFile.Attachments = []attachment.File{{Name: "a.png", Path: "/uploads/a.png"}}
	other := base
	other.Attachments = []attachment.File{{Name: "a.png", Path: "/uploads/b.png"}}
	a, b, c := codexConversationEventFingerprint(base), codexConversationEventFingerprint(withFile), codexConversationEventFingerprint(other)
	if a == b || b == c {
		t.Fatalf("attachment changes do not change the fingerprint: %s %s %s", a, b, c)
	}
}

func TestConversationEventFingerprintCoversSubagentWork(t *testing.T) {
	base := work.CodexConversationEvent{ID: "t1", Kind: "tool", ToolName: "Task", CallID: "toolu_task"}
	withSub := base
	withSub.Subagent = &work.CodexConversationSubagent{
		AgentID: "a1",
		Steps:   []work.CodexConversationEvent{{ID: "s1", Kind: "tool", ToolName: "Read", Status: "running"}},
	}
	settled := base
	settled.Subagent = &work.CodexConversationSubagent{
		AgentID: "a1",
		Steps:   []work.CodexConversationEvent{{ID: "s1", Kind: "tool", ToolName: "Read", Status: "completed"}},
	}
	finished := settled
	finished.Subagent = &work.CodexConversationSubagent{
		AgentID: "a1", Finished: true, EndedAt: "2026-10-17T10:02:00Z",
		Steps: settled.Subagent.Steps,
	}
	seen := map[string]bool{}
	for _, event := range []work.CodexConversationEvent{base, withSub, settled, finished} {
		fingerprint := codexConversationEventFingerprint(event)
		if seen[fingerprint] {
			t.Fatalf("a subagent change leaves the fingerprint alone, so no delta is sent: %+v", event.Subagent)
		}
		seen[fingerprint] = true
	}
}

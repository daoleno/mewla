package brain

import (
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/attachment"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/outsideagents"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

// The Host is a hidden Session with no agent hooks, so its turn ends never
// reach the agent event Hub: a usage count of the first Brain reply hung on
// that Hub never fired (first_reply stayed 0 for every install). Brain sees
// its Host's replies as they land in Chat; OnHostReply hears each one once.
func TestOnHostReplyHearsEachHostReplyOnceAsItLandsInChat(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const threadID = "brain_thread_host_reply"
	if err := store.SetChatState(ChatState{ThreadID: threadID}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceHostSessionBinding("mh-host", "claude", "provider-1", "/t/provider-1.jsonl", "/t"); err != nil {
		t.Fatal(err)
	}
	var heard []HostReply
	store.OnHostReply(func(reply HostReply) { heard = append(heard, reply) })

	first := work.CodexConversation{Available: true, SessionID: "provider-1", Events: []work.CodexConversationEvent{
		{ID: "u1", Timestamp: "2026-12-03T09:00:00Z", Kind: "user_message", Role: "user", Body: "hello"},
		{ID: "a1", Timestamp: "2026-12-03T09:00:05Z", Kind: "assistant_message", Role: "assistant", Body: "Hi, I'm Brain."},
	}}
	// The App's read path (server) materializes what it shows.
	if err := store.MaterializeProviderConversation(threadID, first); err != nil {
		t.Fatal(err)
	}
	if len(heard) != 1 || heard[0].ExecutorID != "claude" || heard[0].Failure != nil {
		t.Fatalf("after the first reply heard %+v, want one claude reply", heard)
	}
	// A replay of rows already in Chat (the capture loop, a restart) tells nothing.
	if err := store.MaterializeProviderConversation(threadID, first); err != nil {
		t.Fatal(err)
	}
	binding := hostTranscriptBinding{ThreadID: threadID, ProviderSessionID: "provider-1", TranscriptPath: "/t/provider-1.jsonl", ProviderDataRoot: "/t"}
	if applied, err := store.materializeProviderConversationBound(binding, first); err != nil || !applied {
		t.Fatalf("bound replay = %v, %v", applied, err)
	}
	if len(heard) != 1 {
		t.Fatalf("a replay was heard again: %+v", heard)
	}

	// The daemon's own capture loop (no App watching) hears the next ones: a
	// progress update is not a reply, a provider refusal is a failed one.
	next := first
	next.Events = append(append([]work.CodexConversationEvent(nil), first.Events...),
		work.CodexConversationEvent{ID: "u2", Timestamp: "2026-12-03T09:01:00Z", Kind: "user_message", Role: "user", Body: "again"},
		work.CodexConversationEvent{ID: "p2", Timestamp: "2026-12-03T09:01:01Z", Kind: "update", Role: "assistant", Body: "Looking."},
		work.CodexConversationEvent{ID: "a2", Timestamp: "2026-12-03T09:01:02Z", Kind: "assistant_message", Role: "assistant", Body: "API Error: 401",
			ProviderError: &work.ProviderActivityError{Code: "authentication_failed", HTTPStatus: 401}},
	)
	if applied, err := store.materializeProviderConversationBound(binding, next); err != nil || !applied {
		t.Fatalf("bound capture = %v, %v", applied, err)
	}
	if len(heard) != 2 || heard[1].Failure == nil || heard[1].Failure.Code != "authentication_failed" || heard[1].ExecutorID != "claude" {
		t.Fatalf("after a refused reply heard %+v", heard)
	}

	// A capture read for a Host that is no longer bound appends nothing and tells nothing.
	stale := binding
	stale.ProviderSessionID = "provider-old"
	gone := next
	gone.Events = append(append([]work.CodexConversationEvent(nil), next.Events...),
		work.CodexConversationEvent{ID: "a3", Timestamp: "2026-12-03T09:02:00Z", Kind: "assistant_message", Role: "assistant", Body: "late"})
	if applied, err := store.materializeProviderConversationBound(stale, gone); err != nil || applied {
		t.Fatalf("stale capture = %v, %v", applied, err)
	}
	if len(heard) != 2 {
		t.Fatalf("a stale Host read was heard: %+v", heard)
	}
}

// Every agent's turn failure is a reply in Chat and a failed HostReply, not
// only Claude's: Codex, Pi, Grok, OpenCode and agy end a refused turn with a
// failure row (a status carrying ProviderError). Chat keeps it, in the
// agent's words, after the live row is gone; a plain status row stays out.
func TestFailureRowsOfEveryAgentLandInChatAsFailedReplies(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const threadID = "brain_thread_failure_rows"
	if err := store.SetChatState(ChatState{ThreadID: threadID}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetHostSession("mh-host", "codex"); err != nil {
		t.Fatal(err)
	}
	var heard []HostReply
	store.OnHostReply(func(reply HostReply) { heard = append(heard, reply) })
	conversation := work.CodexConversation{Available: true, SessionID: "provider-1", Events: []work.CodexConversationEvent{
		{ID: "u1", Timestamp: "2026-12-03T09:00:00Z", Kind: "user_message", Role: "user", Body: "hello"},
		{ID: "s1", Timestamp: "2026-12-03T09:00:01Z", Kind: "status", Title: "Task started", Status: "done", Body: "x"},
		{ID: "e1", Timestamp: "2026-12-03T09:00:02Z", Kind: "status", Title: "Codex error", Status: "failed", Body: "unexpected status 401 Unauthorized",
			ProviderError: &work.ProviderActivityError{Code: "unauthorized", HTTPStatus: 401}},
		{ID: "u2", Timestamp: "2026-12-03T09:01:00Z", Kind: "user_message", Role: "user", Body: "again"},
		// Grok's live-only failed request is a transient row; still the reply.
		{ID: "e2", Timestamp: "2026-12-03T09:01:01Z", Kind: "status", Title: "Provider request failed", Status: "failed", Body: "provider request failed",
			Transient: true, ProviderError: &work.ProviderActivityError{Code: "retry_failed"}},
		// A failed status without a failure (a failed patch) is no reply.
		{ID: "s2", Timestamp: "2026-12-03T09:01:02Z", Kind: "status", Title: "Patch failed", Status: "failed", Body: "conflict"},
		{ID: "u3", Timestamp: "2026-12-03T09:02:00Z", Kind: "user_message", Role: "user", Body: "once more"},
		{ID: "e3", Timestamp: "2026-12-03T09:02:01Z", Kind: "status", Title: "error", Status: "failed", Body: "401 invalid x-api-key",
			ProviderError: &work.ProviderActivityError{Message: "401 invalid x-api-key"}},
	}}
	if err := store.MaterializeProviderConversation(threadID, conversation); err != nil {
		t.Fatal(err)
	}
	if len(heard) != 3 {
		items, _ := store.ThreadTimeline(threadID, 0)
		t.Fatalf("heard %+v, want three failed replies; timeline %+v", heard, items)
	}
	for _, reply := range heard {
		if reply.Failure == nil || reply.ExecutorID != "codex" {
			t.Fatalf("heard %+v, want failed codex replies", heard)
		}
	}
	items, err := store.ThreadTimeline(threadID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var replies []string
	for _, item := range items {
		if item.Kind == timelineKindAssistantMessage {
			replies = append(replies, item.Body)
		}
		if item.ID == "s1" || item.ID == "s2" {
			t.Fatalf("a status row without a failure landed in Chat: %+v", item)
		}
	}
	want := []string{"Codex error: unexpected status 401 Unauthorized", "Provider request failed: provider request failed", "401 invalid x-api-key"}
	if strings.Join(replies, "|") != strings.Join(want, "|") {
		t.Fatalf("Chat replies = %q, want %q", replies, want)
	}
	// A replay tells nothing again.
	if err := store.MaterializeProviderConversation(threadID, conversation); err != nil {
		t.Fatal(err)
	}
	if len(heard) != 3 {
		t.Fatalf("a replay was heard again: %+v", heard)
	}
}

// A transient refusal of a Work delivery is replayed, so it stays out of Chat
// whether the agent records it as a reply (Claude) or a failure row (others).
func TestSuppressRefusedWorkRepliesCoversFailureRows(t *testing.T) {
	events := []work.CodexConversationEvent{
		{ID: "u1", Kind: "user_message", Body: work.FormatDirectWorkEventInput(work.DirectWorkEventInput{
			EventID: "ev1", WorkID: "w1", WorkRevision: 1, HandlingID: "h1", ProviderTurnID: "t1", WorkTitle: "W", Kind: "session.done",
		})},
		{ID: "e1", Kind: "status", Status: "failed", Body: "rate limited", ProviderError: &work.ProviderActivityError{Code: "rate_limit", HTTPStatus: 429}},
		{ID: "u2", Kind: "user_message", Body: "hello"},
		{ID: "e2", Kind: "status", Status: "failed", Body: "rate limited", ProviderError: &work.ProviderActivityError{Code: "rate_limit", HTTPStatus: 429}},
	}
	got := SuppressRefusedWorkReplies(events)
	if len(got) != 3 || got[1].ID != "u2" || got[2].ID != "e2" {
		t.Fatalf("kept %#v", got)
	}
}

// Brain with no agent that can answer (its agent is not installed here) is a
// failed reply of class no_agent, told once per problem however often the
// snapshot is read; the problem clearing and coming back tells it again.
func TestHostProblemTellsNoAgentOncePerProblem(t *testing.T) {
	processStartedAt = processStartedAt.Add(-time.Hour)
	t.Cleanup(func() { processStartedAt = processStartedAt.Add(time.Hour) })
	service := hostFixture(t, map[string]bool{"claude": true})
	if err := service.store.SetHostSession("brain-host:@9", "grok"); err != nil {
		t.Fatal(err)
	}
	service.watcher = &fakeWatcher{}
	var heard []HostReply
	service.store.OnHostReply(func(reply HostReply) { heard = append(heard, reply) })
	for range 3 {
		if _, err := service.Snapshot(); err != nil {
			t.Fatal(err)
		}
	}
	if len(heard) != 1 || heard[0].ExecutorID != "grok" || heard[0].Failure == nil ||
		heard[0].Failure.Code != HostReplyNoAgent || heard[0].Failure.Message != "not_installed" {
		t.Fatalf("heard %+v, want one grok no_agent", heard)
	}
	service.watcher = &fakeWatcher{sessions: map[string]*classifier.Worker{
		"brain-host:@9": {ID: "brain-host:@9", Hidden: true, Command: "claude"},
	}}
	if _, err := service.Snapshot(); err != nil {
		t.Fatal(err)
	}
	service.watcher = &fakeWatcher{}
	if _, err := service.Snapshot(); err != nil {
		t.Fatal(err)
	}
	if len(heard) != 2 {
		t.Fatalf("heard %+v, want the returning problem told again", heard)
	}
}

// first_reply counts Brain answering a person; a fresh install's Brain also
// answers Work events it is handed (a Session done, a pressure change), and
// those replies are not a person's answer (12-12 funnel). OnHostReply marks
// which is which by the message that opened the turn.
func TestHostReplyMarksWhetherItAnswersAPerson(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const threadID = "brain_thread_person"
	if err := store.SetChatState(ChatState{ThreadID: threadID}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceHostSessionBinding("mh-host", "codex", "provider-1", "/t/provider-1.jsonl", "/t"); err != nil {
		t.Fatal(err)
	}
	var heard []HostReply
	store.OnHostReply(func(reply HostReply) { heard = append(heard, reply) })
	workEvent := work.FormatDirectWorkEventInput(work.DirectWorkEventInput{
		EventID: "ev1", WorkID: "w1", WorkRevision: 1, HandlingID: "h1", ProviderTurnID: "t1", WorkTitle: "W", Kind: "session.done",
	})
	conversation := work.CodexConversation{Available: true, SessionID: "provider-1", Events: []work.CodexConversationEvent{
		{ID: "u1", Timestamp: "2026-12-12T09:00:00Z", Kind: "user_message", Role: "user", Body: workEvent},
		{ID: "a1", Timestamp: "2026-12-12T09:00:05Z", Kind: "assistant_message", Role: "assistant", Body: "The docs Session is done."},
		{ID: "u2", Timestamp: "2026-12-12T09:01:00Z", Kind: "user_message", Role: "user", Body: "hello"},
		{ID: "a2", Timestamp: "2026-12-12T09:01:05Z", Kind: "assistant_message", Role: "assistant", Body: "Hi."},
		{ID: "u3", Timestamp: "2026-12-12T09:02:00Z", Kind: "user_message", Role: "user", Body: "Conversation compacted", Origin: work.ConversationOriginProvider},
		{ID: "a3", Timestamp: "2026-12-12T09:02:05Z", Kind: "assistant_message", Role: "assistant", Body: "Continuing."},
	}}
	if err := store.MaterializeProviderConversation(threadID, conversation); err != nil {
		t.Fatal(err)
	}
	if len(heard) != 3 || heard[0].Person || !heard[1].Person || heard[2].Person {
		t.Fatalf("heard %+v, want Work reply, person reply, compaction reply", heard)
	}
	if heard[1].Message != MessageKey(" hello\n") || heard[0].Message == heard[1].Message {
		t.Fatalf("a reply does not name the message it answers: %+v", heard)
	}
}

// The onboarding counts after pairing: the person's first message (a new
// admission, not its retry) and Brain's agent coming up (its activation).
func TestStoreTellsPersonAsksAndHostActivations(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetHostSession("mh-host", "claude"); err != nil {
		t.Fatal(err)
	}
	var activated []string
	store.OnHostActivated(func(executorID string) { activated = append(activated, executorID) })
	if err := store.MarkHostActivation(HostActivation{SessionID: "mh-host", ActivatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if len(activated) != 1 || activated[0] != "claude" {
		t.Fatalf("activated = %v", activated)
	}
	asks := 0
	store.OnPersonAsk(func() { asks++ })
	admission := BrainInputAdmission{RequestID: "r1", ThreadID: "brain_t", HostSessionID: "mh-host", HostGeneration: "g1", HostTurnID: "mh-host:foreground:1",
		SessionID: "mh-host", DisplayBody: "hello"}
	if _, created, err := store.PrepareBrainInputAdmission(admission); err != nil || !created {
		t.Fatalf("prepare = %v, %v", created, err)
	}
	if _, _, err := store.PrepareBrainInputAdmission(admission); err != nil {
		t.Fatal(err)
	}
	if asks != 1 {
		t.Fatalf("asks = %d, want 1 (the same admission again is not a new message)", asks)
	}
}

// A turn that failed is the person's only when they wrote what opened it: Watch
// and an outside agent write into Brain's conversation too. A file they sent is
// theirs.
func TestOnlyThePersonsOwnMessageOpensTheirTurn(t *testing.T) {
	failed := &work.ProviderActivityError{Code: "overloaded", Message: "529"}
	file := attachment.Message{Text: "what is this?", Files: []attachment.File{{Path: "/tmp/a.png", Name: "a.png"}}}
	for name, test := range map[string]struct {
		opened string
		files  []attachment.File
		person bool
	}{
		"typed":            {opened: "when does the shop close?", person: true},
		"a file":           {opened: file.Render(), person: true},
		"a file alone":     {files: file.Files, person: true},
		"Watch":            {opened: "<mewla_watch kind=\"problems\" count=\"1\" local_time=\"x\">\ndisk\n</mewla_watch>"},
		"an outside agent": {opened: outsideagents.Envelope("claude", "r1", "ask", "please build it")},
		"a continuation":   {opened: watcher.TurnContinuationPrompt},
	} {
		t.Run(name, func(t *testing.T) {
			store, err := NewStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := store.SetChatState(ChatState{ThreadID: "brain_thread_x"}); err != nil {
				t.Fatal(err)
			}
			if err := store.ReplaceHostSessionBinding("mh-host", "claude", "provider-1", "/t/provider-1.jsonl", "/t"); err != nil {
				t.Fatal(err)
			}
			var heard []HostReply
			store.OnHostReply(func(reply HostReply) { heard = append(heard, reply) })
			if err := store.MaterializeProviderConversation("brain_thread_x", work.CodexConversation{Available: true, SessionID: "provider-1", Events: []work.CodexConversationEvent{
				{ID: "u1", Timestamp: "2026-12-12T09:00:00Z", Kind: "user_message", Role: "user", Body: test.opened, Attachments: test.files},
				{ID: "a1", Timestamp: "2026-12-12T09:00:05Z", Kind: "assistant_message", Role: "assistant", Body: "API Error: 529", ProviderError: failed},
			}}); err != nil {
				t.Fatal(err)
			}
			if len(heard) != 1 || heard[0].Failure == nil || heard[0].Person != test.person {
				t.Fatalf("heard %+v, want person %v", heard, test.person)
			}
		})
	}
}

package server

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/work"
)

// What Brain writes on a Work's event waits aside while it runs, live text and
// Working with it; when the turn ends it stays aside, for ending as progress,
// or it is in the chat. Its text goes out whole either way.
func TestAWorksEventIsNotInTheChatWhileBrainIsOnIt(t *testing.T) {
	root := t.TempDir()
	store, err := brain.NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	const threadID = "brain-thread-aside"
	if err := store.SetChatState(brain.ChatState{ThreadID: threadID}); err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateWork(brain.Work{Title: "Upload limit", Objective: "raise it", CompletionPolicy: brain.CompletionBounded, SourceThreadID: threadID})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	began := time.Now().UTC().Add(time.Second) // after its Work
	at := func(second int) string {
		return began.Add(time.Duration(second) * time.Second).Format(time.RFC3339Nano)
	}
	onEvent := func(settled *time.Time) *Server {
		db, err := sql.Open("sqlite", filepath.Join(root, "state", "brain.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		back := began.Add(30 * time.Second)
		for _, turn := range []brain.TurnRecord{
			{SessionID: "host", TurnID: "t1", WorkID: item.ID, HostHandling: true, Status: "running", AcceptedAt: began, SettledAt: settled, UpdatedAt: began},
			{SessionID: "mh-a", TurnID: "t2", WorkID: item.ID, Status: "done", AcceptedAt: began.Add(3 * time.Second), SettledAt: &back, UpdatedAt: began},
		} {
			body, _ := json.Marshal(turn)
			if _, err := db.Exec(`INSERT OR REPLACE INTO pres_turn(session_id, turn_id, body) VALUES(?, ?, ?)`, turn.SessionID, turn.TurnID, string(body)); err != nil {
				t.Fatal(err)
			}
		}
		opened, err := brain.NewStore(root)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = opened.Close() })
		return &Server{brain: brain.NewService(opened, nil, nil)}
	}
	provider := func(status work.ProviderActivityStatus, end string) work.CodexConversation {
		events := []work.CodexConversationEvent{
			{ID: "first", Seq: 0, Timestamp: at(-30), Kind: "user_message", Role: "user", Body: "Raise the upload limit."},
			{ID: "step", Seq: 1, Timestamp: at(2), Kind: "command", Command: "mewla work list"},
			{ID: "end", Seq: 2, Timestamp: at(5), Kind: "assistant_message", Role: "assistant", Body: end},
		}
		return work.CodexConversation{Available: true, SessionID: "s", Events: events, Activity: &work.ProviderActivity{ID: "a", Status: status, StartedAt: at(0)}}
	}
	read := func(srv *Server, conversation work.CodexConversation) (string, *work.ProviderActivity) {
		merged := srv.brainScopedConversation("brain-thread:"+threadID, projectProviderConversation(conversation, true), began)
		var out []string
		for _, event := range merged.Events {
			if event.Aside {
				out = append(out, event.ID)
			}
			if event.ID == "end" && event.Body != "Sent back to the Worker." {
				t.Fatalf("the message goes out as %q", event.Body)
			}
		}
		return strings.Join(out, " "), merged.Activity
	}

	running := provider(work.ProviderActivityRunning, "Sent back to the Worker.\n\n<!--progress-->")
	aside, activity := read(onEvent(nil), running)
	if aside != "step end" || activity == nil || !activity.Aside {
		t.Fatalf("while it runs %q is aside, activity %+v", aside, activity)
	}
	if running.Activity.Aside {
		t.Fatal("the provider's own activity was changed")
	}
	rows := []work.CodexConversationEvent{{ID: "live:1", Partial: true, Body: "Sent"}}
	if asideWhileOnEvent(rows, activity); !rows[0].Aside {
		t.Fatal("its live text is in the chat")
	}
	rows[0].Aside = false
	if asideWhileOnEvent(rows, running.Activity); rows[0].Aside {
		t.Fatal("live text for the person is aside")
	}
	if providerActivitiesEqual(activity, running.Activity) {
		t.Fatal("an app is not told that Working is about the person now")
	}

	// Brain stopped and its turn's end is not stored yet: nothing is drawn for
	// that moment, by an app that was there and by one that opens now.
	stopped := provider(work.ProviderActivityCompleted, "Sent back to the Worker.\n\n<!--progress-->")
	there := onEvent(nil)
	read(there, running)
	for name, srv := range map[string]*Server{"there": there, "opens now": onEvent(nil)} {
		if aside, activity := read(srv, stopped); aside != "step end" || activity.Aside {
			t.Errorf("stopped, for an app that %s: %q aside, activity %+v", name, aside, activity)
		}
		if !srv.brainProjectionKey("brain-thread:" + threadID).held {
			t.Errorf("for an app that %s nothing brings the rows back when the end is lost", name)
		}
	}

	ended := began.Add(6 * time.Second)
	if aside, activity := read(onEvent(&ended), provider(work.ProviderActivityCompleted, "Sent back to the Worker.\n\n<!--progress-->")); aside != "step end" || activity.Aside {
		t.Fatalf("ended as progress: %q aside, activity %+v", aside, activity)
	}
}

// A Worker's result comes to the chat's reader and to a page of its history
// left out until something makes it news; with the Work's end its card is
// there, and the chat is told to look.
func TestAResultWithoutNewsIsAside(t *testing.T) {
	root := t.TempDir()
	store, err := brain.NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	const threadID = "brain-thread-cards"
	if err := store.SetChatState(brain.ChatState{ThreadID: threadID}); err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateWork(brain.Work{Title: "Upload limit", Objective: "raise it", CompletionPolicy: brain.CompletionBounded, SourceThreadID: threadID})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	// Brain was handed something before: turns are recorded.
	db, err := sql.Open("sqlite", filepath.Join(root, "state", "brain.db"))
	if err != nil {
		t.Fatal(err)
	}
	then := time.Now().UTC().Add(-time.Minute)
	body, _ := json.Marshal(brain.TurnRecord{SessionID: "host", TurnID: "t0", WorkID: item.ID, HostHandling: true, Status: "done", AcceptedAt: then, SettledAt: &then, UpdatedAt: then})
	if _, err := db.Exec(`INSERT INTO pres_turn(session_id, turn_id, body) VALUES('host', 't0', ?)`, string(body)); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if store, err = brain.NewStore(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	service := brain.NewService(store, nil, nil)
	srv := &Server{brain: service}
	seed := work.CodexConversation{Available: true, SessionID: "s", Events: []work.CodexConversationEvent{
		{ID: "first", Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Kind: "user_message", Role: "user", Body: "Raise the upload limit."}}}
	cards := func(events []work.CodexConversationEvent) string {
		var out []string
		for _, event := range events {
			if event.Source == "work_result" {
				out = append(out, event.ID+map[bool]string{true: " aside"}[event.Aside])
			}
		}
		return strings.Join(out, ", ")
	}
	want := func(when, card string) {
		t.Helper()
		if got := cards(srv.brainScopedConversation("brain-thread:"+threadID, seed, time.Now()).Events); got != card {
			t.Errorf("%s: %q, want %q", when, got, card)
		}
		page, err := service.ThreadTimelinePage(threadID, "result", 5, 5)
		if err != nil {
			t.Fatal(err)
		}
		if got := cards(brain.TimelineItemsToConversationEvents(page.Items)); got != card {
			t.Errorf("%s, on a page: %q, want %q", when, got, card)
		}
	}
	if _, _, err := service.AppendWorkEvent(brain.WorkEvent{ID: "result", WorkID: item.ID, Kind: "session.done", DedupeKey: "session:a:turn:one:session.done", Summary: "Half done"}); err != nil {
		t.Fatal(err)
	}
	want("it came back", "result aside")
	key := srv.brainProjectionKey("brain-thread:" + threadID)
	if item, err = store.Work(item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CloseWork(brain.WorkCloseRequest{WorkID: item.ID, ExpectedRevision: item.Revision, Status: brain.WorkDone, Actor: "user", Reason: "Good."}); err != nil {
		t.Fatal(err)
	}
	if srv.brainProjectionKey("brain-thread:"+threadID) == key {
		t.Error("nothing tells the chat that the Work ended")
	}
	want("the Work ended", "result")
}

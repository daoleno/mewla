package server

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/gorilla/websocket"
)

// A Chat that asks for suggestions is told the one its agent's input box
// shows, told again when it goes, and told nothing while a turn runs.
func TestPromptSuggestionFollowsTheInputBox(t *testing.T) {
	f := newResumeFixture(t)
	var shown atomic.Value
	shown.Store("run the tests")
	f.srv.promptSuggestionOverride = func(target string) string {
		if target != "agent" {
			t.Errorf("read the input box of %q", target)
		}
		return shown.Load().(string)
	}
	conn := f.dial(t)
	frame := subscribeFrame("s1", "", 0)
	frame.PromptSuggestion = true
	if err := conn.WriteJSON(frame); err != nil {
		t.Fatal(err)
	}
	next := func() any {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			got := conversationFrame(t, conn, "s1", time.Until(deadline))
			if got != nil && got["type"] == "codex_conversation_suggestion" {
				return got["suggestion"]
			}
		}
		t.Fatal("no suggestion frame")
		return nil
	}
	if got := next(); got != "run the tests" {
		t.Fatalf("first suggestion = %v", got)
	}
	// Unchanged: nothing more is sent.
	if more := conversationFrame(t, conn, "s1", 2*promptSuggestionInterval); more != nil {
		t.Fatalf("an unchanged box sent %v", more)
	}
	shown.Store("")
	if got := next(); got != "" {
		t.Fatalf("after the box emptied = %v", got)
	}
}

func TestPromptSuggestionNeedsToBeAskedFor(t *testing.T) {
	f := newResumeFixture(t)
	var reads atomic.Int32
	f.srv.promptSuggestionOverride = func(string) string { reads.Add(1); return "run the tests" }
	conn := f.dial(t)
	if err := conn.WriteJSON(subscribeFrame("s1", "", 0)); err != nil {
		t.Fatal(err)
	}
	if got := conversationFrame(t, conn, "s1", 5*time.Second); got == nil || got["type"] != "codex_conversation_snapshot" {
		t.Fatalf("first frame = %v", got)
	}
	if more := conversationFrame(t, conn, "s1", 3*codexConversationSubscriptionInterval); more != nil || reads.Load() != 0 {
		t.Fatalf("unasked: frame %v, %d reads", more, reads.Load())
	}
}

func TestPromptSuggestionIsSentAgainForTheNextTurn(t *testing.T) {
	f := newResumeFixture(t)
	f.srv.promptSuggestionOverride = func(string) string { return "run the tests" }
	conn := f.dial(t)
	if err := conn.WriteJSON(subscribeFrame("s1", "", 0)); err != nil {
		t.Fatal(err)
	}
	_ = conversationFrame(t, conn, "s1", 5*time.Second)
	// The follower alone, over a subscription the server holds open.
	raw := subscribeFrame("s1", "", 0)
	raw.PromptSuggestion = true
	var socket *websocket.Conn
	var generation string
	f.srv.mu.Lock()
	for client, subscriptions := range f.srv.codexSubs {
		if subscription, ok := subscriptions["s1"]; ok {
			socket, generation = client, subscription.generation
		}
	}
	f.srv.mu.Unlock()
	if socket == nil {
		t.Fatal("no subscription")
	}
	turn := func(id string, status work.ProviderActivityStatus) *codexConversationSubscriptionSnapshot {
		return &codexConversationSubscriptionSnapshot{conversation: work.CodexConversation{Available: true, Activity: &work.ProviderActivity{ID: id, Status: status}}}
	}
	var follower promptSuggestionFollower
	now := time.Now()
	tell := func(snapshot *codexConversationSubscriptionSnapshot, want any) {
		t.Helper()
		now = now.Add(promptSuggestionInterval)
		f.srv.publishPromptSuggestion(socket, raw, "s1", generation, snapshot, &follower, now)
		got := conversationFrame(t, conn, "s1", 500*time.Millisecond)
		if want == nil {
			if got != nil {
				t.Fatalf("sent %v", got)
			}
		} else if got == nil || got["suggestion"] != want {
			t.Fatalf("frame = %v, want %q", got, want)
		}
	}
	tell(turn("a", work.ProviderActivityCompleted), "run the tests")
	tell(turn("a", work.ProviderActivityCompleted), nil)
	tell(turn("b", work.ProviderActivityRunning), "")
	tell(turn("b", work.ProviderActivityRunning), nil)
	tell(turn("b", work.ProviderActivityCompleted), "run the tests")
	// A turn so short it was never seen running.
	tell(turn("c", work.ProviderActivityCompleted), "run the tests")
}

// While comics are off, Brain's Chat never suggests one, not even in a thread
// that had some; the switch counts at once, and other Sessions are left alone.
func TestNoComicIsSuggestedWhileComicsAreOff(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetHostSession("host", "claude"); err != nil {
		t.Fatal(err)
	}
	fake := &fakeComics{}
	shown := "把电梯那个也画成漫画吧"
	srv := &Server{brain: brain.NewService(store, nil, nil), comics: fake, promptSuggestionOverride: func(string) string { return shown }}
	if got := srv.promptSuggestion("host"); got != "" {
		t.Errorf("off: suggests %q", got)
	}
	if got := srv.promptSuggestion("other"); got != shown {
		t.Errorf("off: another Session's %q is lost", got)
	}
	fake.setting.Enabled = true
	if got := srv.promptSuggestion("host"); got != shown {
		t.Errorf("on: %q", got)
	}
	fake.setting.Enabled, shown = false, "run the tests"
	if got := srv.promptSuggestion("host"); got != shown {
		t.Errorf("off: %q", got)
	}
}

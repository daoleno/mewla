package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/work"
)

// While a Session's shell starts, its Worker's command does not name agy's
// program yet, and once that program was killed it never will. The program
// says which Session it runs in, so what it announces is not lost.
func TestAgyFirstContactFindsItsSessionWhileItsShellStarts(t *testing.T) {
	dir, err := os.MkdirTemp("", "fc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := agentevents.NewHub()
	const host, session = "mh-0123456789abcdef01234567", "agy-0b6a3c1e-0000-4000-8000-00000000abcd"
	workers := []*classifier.Worker{{ID: "mh-aaaaaaaaaaaaaaaaaaaaaaaa", Command: "claude"}, {ID: host, Command: "/bin/zsh"}}
	events := newAgyEvents(ctx, hub, nil, func() []*classifier.Worker { return workers })
	socket := filepath.Join(dir, "e.sock")
	if err := events.Listen(socket); err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	hello := work.AntigravityLinkMessage{T: "hello", Session: session, Host: host, Conversation: "conv-1"}
	if err := json.NewEncoder(conn).Encode(hello); err != nil {
		t.Fatal(err)
	}
	conn.Close() // killed at once
	deadline := time.Now().Add(2 * time.Second)
	for {
		if state, ok := hub.State(host); ok && state.Bound && state.Binding.ConversationID == "conv-1" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the conversation was not taken for the Session it runs in")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// A Session that runs another agy program is not taken for this one.
	workers[1].Command = "mewla agy-session --agy-session agy-0b6a3c1e-0000-4000-8000-00000000ffff"
	if got := events.workerFor(session, host); got != "" {
		t.Fatalf("found %q for another program's Session", got)
	}
}

// An agy started inside another agent's Worker (a Claude Worker that runs one
// in its terminal) says that Worker is its Session: its conversation is not
// the Worker's.
func TestAnAgyInsideAnotherAgentsWorkerIsNotItsConversation(t *testing.T) {
	const host, session = "mh-0123456789abcdef01234567", "agy-0b6a3c1e-0000-4000-8000-00000000abcd"
	execs, err := work.LoadExecutors(filepath.Join(t.TempDir(), "none.toml"))
	if err != nil {
		t.Fatal(err)
	}
	worker := &classifier.Worker{ID: host}
	events := newAgyEvents(context.Background(), agentevents.NewHub(), nil, func() []*classifier.Worker { return []*classifier.Worker{worker} })
	events.provider = func(w *classifier.Worker) string { return providerOf(execs, w.ExecutorID, w.Command) }
	for _, test := range []struct{ executor, command, want string }{
		{"claude", "claude --session-id 1", ""},
		{"claude", "/bin/zsh", ""}, // its shell starts Claude, or Claude ended
		{"codex", "node", ""},
		{"", "claude", ""},
		{"", "vim", ""},
		{"agy", "/bin/zsh", host},
		{"agy", "node", host},
		{"", "agy --model m", host},
		{"", "/bin/zsh", host},
		{"claude", "mewla agy-session --agy-session " + session, host}, // named by its command
	} {
		worker.ExecutorID, worker.Command = test.executor, test.command
		if got := events.workerFor(session, host); got != test.want {
			t.Errorf("executor %q, command %q: found %q, want %q", test.executor, test.command, got, test.want)
		}
	}
}

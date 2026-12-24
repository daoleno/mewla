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

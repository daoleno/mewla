package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/codexctl"
)

// A turn of Brain's Codex whose reply does not say what it needs gets one turn
// of its own with that note and no message, and no more. A Worker's never does.
func TestCodexReplyThatStatesNothingGoesBackOnce(t *testing.T) {
	server, socket := startStopAppServer(t, nil, 0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client, err := codexctl.Open(ctx, socket, codexctl.DialOptions{ClientName: "test", DialTimeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	events := newCodexEvents(ctx, agentevents.NewHub())
	events.stated = func(id string) bool { return id == "host" }
	events.notes = func(string, string) map[string]string { return map[string]string{"mewla.asks": "Asks still open"} }
	answered := 0
	events.answered = func() { answered++ }
	turn := func(s *codexSession, id, reply, status string) {
		item, _ := json.Marshal(map[string]any{"threadId": "t-1", "turnId": id, "item": map[string]any{"type": "agentMessage", "id": "i-" + id, "text": reply}})
		s.checkStatement(ctx, client, "item/completed", item, "t-1")
		ended, _ := json.Marshal(map[string]any{"threadId": "t-1", "turn": map[string]any{"id": id, "status": status}})
		s.checkStatement(ctx, client, "turn/completed", ended, "t-1")
	}
	settled := func(s *codexSession) int {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			s.mu.Lock()
			sending := s.statement.sending
			s.mu.Unlock()
			if !sending {
				methods, _ := server.calls()
				count := 0
				for _, method := range methods {
					if method == "turn/start" {
						count++
					}
				}
				return count
			}
		}
		t.Fatal("still sending")
		return 0
	}
	host := &codexSession{owner: events, workerID: "host"}
	turn(host, "t1", "Merged.\n\n"+asks.Nothing, "completed")
	turn(host, "t2", "Ready.\n\n```mewla-ask\nPost it?\n+ Post it\n```", "completed")
	turn(host, "t3", "Shall I post", "interrupted")
	turn(&codexSession{owner: events, workerID: "worker"}, "t4", "Shall I post it?", "completed")
	if got := settled(host); got != 0 {
		t.Fatalf("%d turns went back", got)
	}
	// Neither the stopped turn nor the Worker's answered the person.
	if answered != 2 {
		t.Fatalf("%d turns ended with an answer, want 2", answered)
	}
	turn(host, "t5", "Shall I post it?", "completed")
	if got := settled(host); got != 1 {
		t.Fatalf("%d turns went back", got)
	}
	_, params := server.calls()
	sent := params[len(params)-1]
	notes, _ := sent["additionalContext"].(map[string]any)
	missing, _ := notes["mewla.asks.missing"].(map[string]any)
	if input, ok := sent["input"].([]any); !ok || len(input) != 0 || sent["threadId"] != "t-1" || missing["value"] != asks.SendBack || notes["mewla.asks"] == nil {
		t.Fatalf("sent %+v", sent)
	}
	// It still does not say: it stands.
	turn(host, "turn-sent-back", "I said it.", "completed")
	if got := settled(host); got != 1 {
		t.Fatalf("it went back again: %d", got)
	}
}

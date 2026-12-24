package server

import (
	"fmt"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// Stop in a Worker elsewhere whose link is dead waits for its computer. The
// app's other requests do not wait with it, nor does it wait behind a message;
// keys keep their order among themselves, and one that waited too long behind
// others is not pressed at whatever the agent does by then.
func TestStopForAWorkerElsewhereHoldsNothingElse(t *testing.T) {
	defer func(was time.Duration) { remoteKeyWait = was }(remoteKeyWait)
	remoteKeyWait = 300 * time.Millisecond
	pressed, answer := make(chan string, 10), make(chan error)
	srv := &Server{sendActionOverride: func(_ string, action string) error {
		pressed <- action
		return <-answer
	}}
	conn := openThinProxyTestSocket(t, srv)
	// A message under way holds the Worker's own lane.
	message := make(chan struct{})
	defer close(message)
	srv.inputLanes.submit(testRemoteID, func() { <-message })

	send := func(frame map[string]any) {
		t.Helper()
		if err := conn.WriteJSON(frame); err != nil {
			t.Fatal(err)
		}
	}
	stop := func(n int) {
		send(map[string]any{"type": "send_action", "request_id": fmt.Sprint("stop-", n), "worker_id": testRemoteID, "action": fmt.Sprint("pause-", n)})
	}
	stop(1)
	if got := <-pressed; got != "pause-1" {
		t.Fatalf("pressed %q", got)
	}
	stop(2)
	send(map[string]any{"type": "link_ping", "request_id": "ping"})
	expect(t, conn, "link_pong", "ping")

	answer <- nil
	expect(t, conn, "action_sent", "stop-1")
	if got := <-pressed; got != "pause-2" {
		t.Fatalf("pressed %q", got)
	}
	stop(3)
	time.Sleep(2 * remoteKeyWait)
	answer <- nil
	expect(t, conn, "action_sent", "stop-2")
	expect(t, conn, "action_failed", "stop-3")
	select {
	case got := <-pressed:
		t.Fatalf("%q was pressed long after it was asked", got)
	default:
	}
}

func expect(t *testing.T, conn *websocket.Conn, kind, request string) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		var frame map[string]any
		if err := conn.ReadJSON(&frame); err != nil {
			t.Fatalf("no %s for %s: %v", kind, request, err)
		}
		if frame["request_id"] == request {
			if frame["type"] != kind {
				t.Fatalf("%s was answered %v", request, frame)
			}
			return
		}
	}
}

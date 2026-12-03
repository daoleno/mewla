package relay

import (
	"context"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/linkproto"
	"pgregory.net/rapid"
)

// Bug 90ad122e1: the relay wrote a refused connector's rejection before it
// freed the connector's handshake slot, so a connector that read why it was
// refused and dialed again found its own finished handshake still holding the
// slot, and the accept loop closed it unread. Property: for any handshake
// message the relay refuses, its slot is free by the time the connector reads
// the refusal.
func TestPropRelayRefusalFreesSlotFirst(t *testing.T) {
	server, err := New(DefaultConfig(strings.Repeat("t", 32)))
	if err != nil {
		t.Fatal(err)
	}
	types := []string{
		linkproto.TypeRegister, linkproto.TypeAdmissionRequest, linkproto.TypeAdmissionConsume,
		linkproto.TypeAttachStream, linkproto.TypePing, "nonsense",
	}
	rapid.Check(t, func(t *rapid.T) {
		message := linkproto.Message{
			Type:           rapid.SampledFrom(types).Draw(t, "type"),
			ConnectorToken: rapid.SampledFrom([]string{"", "wrong", strings.Repeat("x", 32)}).Draw(t, "token"),
			RouteID:        rapid.StringMatching(`[a-z0-9]{0,8}`).Draw(t, "route"),
			StreamID:       rapid.StringMatching(`[a-z0-9]{0,4}`).Draw(t, "stream"),
			StreamTicket:   rapid.StringMatching(`[a-z0-9]{0,4}`).Draw(t, "ticket"),
			Alias:          rapid.StringMatching(`[a-z0-9]{0,4}`).Draw(t, "alias"),
		}
		relaySide, connector := net.Pipe()
		defer connector.Close()
		var released atomic.Bool
		done := make(chan struct{})
		go func() {
			defer close(done)
			server.handleConnectorWithRelease(context.Background(), relaySide, func() { released.Store(true) }, &connectionOutcome{server: server})
		}()
		_ = connector.SetDeadline(time.Now().Add(5 * time.Second))
		if err := linkproto.WriteMessage(connector, message); err != nil {
			t.Fatalf("send %s: %v", message.Type, err)
		}
		answer, err := linkproto.ReadMessage(connector)
		if err != nil {
			t.Fatalf("%s: no answer: %v", message.Type, err)
		}
		if answer.Type != linkproto.TypeError {
			t.Fatalf("%s was not refused: %+v", message.Type, answer)
		}
		if !released.Load() {
			t.Fatalf("%s refused (%s) while its handshake slot was still held", message.Type, answer.Code)
		}
		connector.Close()
		<-done
	})
}

package screencast

import (
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/stun/v4"
)

type peerAddress struct{ addr *net.UDPAddr }

func (p peerAddress) AddTo(m *stun.Message) error {
	return (&stun.XORMappedAddress{IP: p.addr.IP, Port: p.addr.Port}).AddToAs(m, stun.AttrXORPeerAddress)
}

func buildPermissionRequest(t *testing.T, peers ...*net.UDPAddr) *stun.Message {
	t.Helper()
	setters := []stun.Setter{stun.TransactionID, stun.NewType(stun.MethodCreatePermission, stun.ClassRequest)}
	for _, p := range peers {
		setters = append(setters, peerAddress{p})
	}
	setters = append(setters, stun.NewUsername("u"), stun.NewRealm("mewla"), stun.NewNonce("n"),
		stun.NewLongTermIntegrity("u", "mewla", "p"), stun.Fingerprint)
	m, err := stun.Build(setters...)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The socket under a TURN client answers its first permission for an address
// at once, signed as the relay would; sends the request on, again until the
// relay answers; and leaves a refresh (the same address again) to the relay.
func TestTURNSocketAnswersFirstPermissions(t *testing.T) {
	relay, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	inner, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var refused atomic.Int32
	c := newPermitConn(inner, func(u string) (string, bool) { return "p", u == "u" }, func(code int) { refused.Store(int32(code)) })
	defer c.Close()
	peer := &net.UDPAddr{IP: net.ParseIP("192.168.1.3"), Port: 5000}

	first := buildPermissionRequest(t, peer)
	if _, err := c.WriteTo(first.Raw, relay.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1500)
	_ = c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	n, from, err := c.ReadFrom(buf)
	if err != nil {
		t.Fatalf("no answer from the socket: %v", err)
	}
	answer := &stun.Message{Raw: buf[:n]}
	if err := answer.Decode(); err != nil {
		t.Fatal(err)
	}
	if answer.Type != stun.NewType(stun.MethodCreatePermission, stun.ClassSuccessResponse) || answer.TransactionID != first.TransactionID {
		t.Fatalf("answer %v, want the request's success", answer)
	}
	if err := stun.NewLongTermIntegrity("u", "mewla", "p").Check(answer); err != nil {
		t.Fatalf("the answer is not signed with the credential: %v", err)
	}
	if from.String() != relay.LocalAddr().String() {
		t.Fatalf("answer from %s, want the relay %s", from, relay.LocalAddr())
	}

	// The relay has the request, and has it again while it does not answer.
	got := 0
	_ = relay.SetReadDeadline(time.Now().Add(800 * time.Millisecond))
	var sender net.Addr
	for {
		n, addr, err := relay.ReadFrom(buf)
		if err != nil {
			break
		}
		if m := (&stun.Message{Raw: buf[:n]}); m.Decode() == nil && m.TransactionID == first.TransactionID {
			got++
			sender = addr
		}
	}
	if got < 2 {
		t.Fatalf("the relay had the request %d times in 800 ms unanswered, want it sent again", got)
	}
	// The relay refuses it: heard, and not sent again.
	refusal, _ := stun.Build(stun.NewTransactionIDSetter(first.TransactionID),
		stun.NewType(stun.MethodCreatePermission, stun.ClassErrorResponse), stun.CodeForbidden)
	if _, err := relay.WriteTo(refusal.Raw, sender); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if _, _, err := c.ReadFrom(buf); err != nil {
		t.Fatalf("the relay's refusal did not pass to the client: %v", err)
	}
	if refused.Load() != 403 {
		t.Fatalf("refusal heard as %d, want 403", refused.Load())
	}
	_ = relay.SetReadDeadline(time.Now().Add(1200 * time.Millisecond))
	for {
		n, _, err := relay.ReadFrom(buf)
		if err != nil {
			break
		}
		if m := (&stun.Message{Raw: buf[:n]}); m.Decode() == nil && m.TransactionID == first.TransactionID {
			t.Fatal("the request was sent again after the relay answered")
		}
	}

	// A refresh of the same address, and one of several: the relay's.
	for _, m := range []*stun.Message{buildPermissionRequest(t, peer), buildPermissionRequest(t, peer, &net.UDPAddr{IP: net.ParseIP("1.2.3.100"), Port: 1})} {
		if _, err := c.WriteTo(m.Raw, relay.LocalAddr()); err != nil {
			t.Fatal(err)
		}
		_ = c.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
		if _, _, err := c.ReadFrom(buf); err == nil {
			t.Fatal("the socket answered a refresh")
		}
	}
	// A credential it does not hold: the relay's.
	other := buildPermissionRequest(t, &net.UDPAddr{IP: net.ParseIP("10.0.0.9"), Port: 1})
	c.password = func(string) (string, bool) { return "", false }
	if _, err := c.WriteTo(other.Raw, relay.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	if _, _, err := c.ReadFrom(buf); err == nil {
		t.Fatal("the socket answered for a credential it does not hold")
	}
}

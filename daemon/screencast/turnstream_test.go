package screencast

import (
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/stun/v4"
	"github.com/pion/webrtc/v4"
)

// Over TCP, the connection answers the client's first permission for an
// address at once, between two whole frames of the relay's, and leaves the
// relay's own answer to pass; a refusal is heard; a refresh is the relay's.
func TestTURNStreamAnswersFirstPermissions(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	relayed := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			relayed <- c
		}
	}()
	var refused atomic.Int32
	d := newTURNDialer([]webrtc.ICEServer{{URLs: []string{"turn:" + ln.Addr().String() + "?transport=tcp"}}},
		func(u string) (string, bool) { return "p", u == "u" }, func(code int) { refused.Store(int32(code)) }, nil)
	conn, err := d.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	relay := <-relayed
	defer relay.Close()

	// The relay is mid-frame: half a ChannelData frame (6 bytes of data, padded to 8) has come.
	frame := []byte{0x40, 0x00, 0x00, 0x06, 1, 2, 3, 4, 5, 6, 0, 0}
	if _, err := relay.Write(frame[:7]); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	peer := &net.UDPAddr{IP: net.ParseIP("192.168.1.3"), Port: 5000}
	first := buildPermissionRequest(t, peer)
	if _, err := conn.Write(first.Raw); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1500)
	_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("no answer from the connection: %v", err)
	}
	answer := &stun.Message{Raw: append([]byte(nil), buf[:n]...)}
	if answer.Decode() != nil || answer.Type != stun.NewType(stun.MethodCreatePermission, stun.ClassSuccessResponse) || answer.TransactionID != first.TransactionID {
		t.Fatalf("read %x, want the request's success answer before the relay's half frame", buf[:n])
	}
	if err := stun.NewLongTermIntegrity("u", "mewla", "p").Check(answer); err != nil {
		t.Fatalf("the answer is not signed with the credential: %v", err)
	}
	// The rest of the frame: the client reads it whole.
	if _, err := relay.Write(frame[7:]); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	n, err = conn.Read(buf)
	if err != nil || string(buf[:n]) != string(frame) {
		t.Fatalf("read %x, %v; want the relay's frame whole", buf[:n], err)
	}
	// The relay had the request; it refuses it: heard, and passed on.
	got := make([]byte, len(first.Raw))
	_ = relay.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := relay.Read(got); err != nil || string(got) != string(first.Raw) {
		t.Fatalf("the relay did not get the request: %v", err)
	}
	refusal, _ := stun.Build(stun.NewTransactionIDSetter(first.TransactionID),
		stun.NewType(stun.MethodCreatePermission, stun.ClassErrorResponse), stun.CodeForbidden)
	if _, err := relay.Write(refusal.Raw); err != nil {
		t.Fatal(err)
	}
	n, err = conn.Read(buf)
	if err != nil || string(buf[:n]) != string(refusal.Raw) {
		t.Fatalf("the relay's refusal did not pass: %v", err)
	}
	if refused.Load() != 403 {
		t.Fatalf("refusal heard as %d, want 403", refused.Load())
	}
	// A refresh of the same address: the relay's to answer.
	if _, err := conn.Write(buildPermissionRequest(t, peer).Raw); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	if _, err := conn.Read(buf); err == nil {
		t.Fatal("the connection answered a refresh")
	}
}

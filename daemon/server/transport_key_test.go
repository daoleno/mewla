package server

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/link"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/gorilla/websocket"
)

// An app paired at a plain address hears the computer's transport key, signed by the daemon key it pinned.
func TestAppHearsTheSignedTransportKey(t *testing.T) {
	authManager, privateKey := enrolledTestDevice(t)
	srv := New(authManager, watcher.New(time.Second), nil, nil, nil, nil, nil)
	identity, err := link.LoadOrCreateTransportIdentity(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.SetTLSConfig(identity.ServerTLSConfig())
	srv.SetTransportPin(identity.SPKISHA256)
	srv.SetDirectEndpoints(func() []DirectEndpoint { return nil })
	httpServer := httptest.NewServer(http.HandlerFunc(srv.handleWS))
	defer httpServer.Close()
	got := transportKeyFrame(t, "ws"+strings.TrimPrefix(httpServer.URL, "http"), websocket.DefaultDialer, authManager, privateKey)
	if got == nil || got["transport_pin"] != identity.SPKISHA256 {
		t.Fatalf("transport_key = %v", got)
	}
	issued := int64(got["issued_at_ms"].(float64))
	payload, err := link.TransportKeyBindingPayload(authManager.DaemonID(), authManager.PublicKeyHex(), identity.SPKISHA256, issued)
	if err != nil {
		t.Fatal(err)
	}
	if !auth.VerifyTransportKeySignature(authManager.PublicKeyHex(), payload, got["signature"].(string)) {
		t.Fatal("the key's signature does not verify with the daemon key")
	}
	forged, _ := link.TransportKeyBindingPayload(authManager.DaemonID(), authManager.PublicKeyHex(), strings.Repeat("5", 64), issued)
	if auth.VerifyTransportKeySignature(authManager.PublicKeyHex(), forged, got["signature"].(string)) {
		t.Fatal("another transport key verified")
	}
	// The signature is for this message alone, not for a route.
	if auth.VerifyLinkRouteSignature(authManager.PublicKeyHex(), payload, got["signature"].(string)) {
		t.Fatal("the key's signature passes for a route's")
	}
}

func TestNoTransportKeyWithoutTLS(t *testing.T) {
	authManager, privateKey := enrolledTestDevice(t)
	srv := New(authManager, watcher.New(time.Second), nil, nil, nil, nil, nil)
	srv.SetDirectEndpoints(func() []DirectEndpoint { return nil })
	httpServer := httptest.NewServer(http.HandlerFunc(srv.handleWS))
	defer httpServer.Close()
	if got := transportKeyFrame(t, "ws"+strings.TrimPrefix(httpServer.URL, "http"), websocket.DefaultDialer, authManager, privateKey); got != nil {
		t.Fatalf("told a key: %v", got)
	}
}

// One port, as mewla --lan has it: a phone that holds the pin connects through TLS with a header bound to it, a browser
// or an older app goes on in plain HTTP, and the pinned header is refused there.
func TestOnePortTakesThePinnedPhoneAndThePlainOne(t *testing.T) {
	authManager, privateKey := enrolledTestDevice(t)
	srv := New(authManager, watcher.New(time.Second), nil, nil, nil, nil, nil)
	identity, err := link.LoadOrCreateTransportIdentity(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.SetTLSConfig(identity.ServerTLSConfig())
	srv.SetTransportPin(identity.SPKISHA256)
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserved.Addr().String()
	_ = reserved.Close()
	ctx, cancel := context.WithCancel(context.Background())
	ready, done := make(chan struct{}), make(chan error, 1)
	go func() { done <- srv.RunWithReady(ctx, address, func() { close(ready) }) }()
	defer func() { cancel(); <-done }()
	<-ready

	pinned, err := link.PinnedClientTLSConfig(link.LinkIdentityServerName, identity.SPKISHA256)
	if err != nil {
		t.Fatal(err)
	}
	secure := &websocket.Dialer{TLSClientConfig: pinned, HandshakeTimeout: 5 * time.Second}
	bound := func(binding string) http.Header {
		header, _ := boundConnectHeader(privateKey, authManager.DaemonID(), "device-direct", binding)
		return http.Header{"Authorization": {header}}
	}
	conn, _, err := secure.Dial("wss://"+address+"/ws", bound("pin:"+identity.SPKISHA256))
	if err != nil {
		t.Fatalf("the pinned phone: %v", err)
	}
	_ = conn.Close()
	host, _, _ := net.SplitHostPort(address)
	conn, _, err = websocket.DefaultDialer.Dial("ws://"+address+"/ws", bound("host:"+host))
	if err != nil {
		t.Fatalf("the plain app: %v", err)
	}
	_ = conn.Close()
	if conn, _, err = websocket.DefaultDialer.Dial("ws://"+address+"/ws", bound("pin:"+identity.SPKISHA256)); err == nil {
		_ = conn.Close()
		t.Fatal("a header bound to the key was taken over plain HTTP")
	}
	other, err := link.PinnedClientTLSConfig(link.LinkIdentityServerName, hex.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	if conn, _, err = (&websocket.Dialer{TLSClientConfig: other}).Dial("wss://"+address+"/ws", nil); err == nil {
		_ = conn.Close()
		t.Fatal("a phone pinned to another key connected")
	}
}

func transportKeyFrame(t *testing.T, address string, dialer *websocket.Dialer, authManager *auth.Manager, privateKey ed25519.PrivateKey) map[string]any {
	t.Helper()
	header := http.Header{"Authorization": {calendarAuthHeader(privateKey, authManager.DaemonID(), "device-direct", "mewla-connect")}}
	conn, _, err := dialer.Dial(address, header)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var got map[string]any
	for message := range messageSink(t, conn) {
		if message["type"] == "transport_key" {
			got = message
		}
		if message["type"] == "direct_addresses" {
			return got
		}
	}
	t.Fatal("no direct_addresses message")
	return nil
}

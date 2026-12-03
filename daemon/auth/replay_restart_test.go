package auth

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"testing"
	"time"
)

// AUTH-REPLAY (spec/INVARIANTS.md), found by TestPairingAndDeviceTrustInvariants:
// a signed device request is accepted at most once. The used-nonce record
// lived only in memory, so a daemon restart forgot it and the same captured
// header was accepted again while its timestamp was inside the allowed
// window (5 minutes by default). It is now written with the request's
// LastSeenAt and reloaded at start.
func TestASignedRequestIsNotAcceptedAgainAfterARestart(t *testing.T) {
	dir := t.TempDir()
	manager, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	token, err := manager.IssuePairingToken(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.EnrollDevice(token.Value, manager.DaemonID(), "", "phone", "phone", hex.EncodeToString(public)); err != nil {
		t.Fatal(err)
	}
	header := buildTestAuthorizationHeader(t, private, manager.DaemonID(), "phone", "mewla")
	if _, err := manager.VerifyAuthorization(header, "mewla", 0, nil); err != nil {
		t.Fatalf("first use: %v", err)
	}
	restarted, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.VerifyAuthorization(header, "mewla", 0, nil); !errors.Is(err, ErrReplayDetected) {
		t.Fatalf("replay after restart = %v, want %v", err, ErrReplayDetected)
	}
}

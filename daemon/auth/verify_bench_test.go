package auth

import (
	"crypto/ed25519"
	"encoding/hex"
	"testing"
	"time"
)

// BenchmarkVerifyAuthorization times one accepted device request, the path
// every authorized HTTP request takes (it already persists the device's
// LastSeenAt atomically). AUTH-REPLAY's durable nonce record rides that same
// write; compare before/after with -count and benchstat.
func BenchmarkVerifyAuthorization(b *testing.B) {
	manager, err := NewManager(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		b.Fatal(err)
	}
	token, err := manager.IssuePairingToken(time.Minute)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := manager.EnrollDevice(token.Value, manager.DaemonID(), "", "phone", "phone", hex.EncodeToString(public)); err != nil {
		b.Fatal(err)
	}
	t := &testing.T{}
	headers := make([]string, b.N)
	for i := range headers {
		headers[i] = buildTestAuthorizationHeader(t, private, manager.DaemonID(), "phone", "mewla")
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := manager.VerifyAuthorization(headers[i], "mewla", 0, nil); err != nil {
			b.Fatal(err)
		}
	}
}

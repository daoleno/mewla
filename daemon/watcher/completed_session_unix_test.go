//go:build linux || darwin

package watcher

import (
	"os"
	"testing"
)

func TestCompletedCleanupMissingScratchAfterAbsenceSucceeds(t *testing.T) {
	manager := newTestPortableResourceManager(t, "abc123")
	unit := delegatedResourceUnit("abc123", "0123456789abcdef0123456789abcdef")
	tempDir, err := manager.createOwnedTempDir(unit)
	if err != nil {
		t.Fatal(err)
	}
	manager.Bind("%1", unit)
	if err := os.RemoveAll(tempDir); err != nil {
		t.Fatal(err)
	}
	w := New(0)
	w.resources = manager
	w.SetTurnLedger(&fakeTurnLedger{turns: map[string]TurnSnapshot{
		"%1": {SessionID: "%1", TurnID: "completed", Status: TurnDone, SignalProtocol: true},
	}})
	if err := w.KillCompletedSession("%1", "completed"); err != nil {
		t.Fatalf("temp dir already gone: %v", err)
	}
}

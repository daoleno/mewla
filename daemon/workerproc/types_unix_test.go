//go:build linux || darwin

package workerproc

import (
	"os"
	"testing"
)

func TestStopLeaseRemovesOldBootMetadataWithoutSignaling(t *testing.T) {
	dir := t.TempDir()
	resourceID := "mewla-worker-abc123-fedcba9876543210fedcba9876543210.scope"
	path, err := LeasePath(dir, resourceID)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeLease(path, Lease{
		Version:    1,
		ResourceID: resourceID,
		BootID:     "definitely-not-the-current-boot",
	}); err != nil {
		t.Fatal(err)
	}
	if err := StopLease(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("old-boot lease still exists: %v", err)
	}
}

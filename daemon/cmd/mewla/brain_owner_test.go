package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/control"
)

func TestDaemonRefusesSharedBrainBeforeOpeningStore(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	brainRoot := filepath.Join(home, ".mewla", "brain")
	owner, ok, err := control.TryAcquireLifecycleLock(brainRoot)
	if err != nil || !ok {
		t.Fatalf("owner=%v err=%v", ok, err)
	}
	defer owner.Close()
	for range 2 {
		err := runDaemon([]string{"-state-dir", t.TempDir(), "-addr", "127.0.0.1:0"}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "already owned by another daemon") {
			t.Fatalf("err=%v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(brainRoot, "state")); !os.IsNotExist(err) {
		t.Fatalf("Brain store was opened: %v", err)
	}
}

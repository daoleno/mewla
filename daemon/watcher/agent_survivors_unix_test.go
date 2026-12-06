//go:build linux || darwin

package watcher

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/workerproc"
)

// Survivors lists a process the unit owns and leaves it running: a relaunch
// stops nothing it did not start.
func TestPortableSurvivorsListsAndLeavesTheUnitsProcesses(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("process ownership is read from /proc")
	}
	owner := "abc123"
	unit := delegatedResourceUnit(owner, "0123456789abcdef0123456789abcdef")
	root := t.TempDir()
	leaseDir := filepath.Join(root, "leases")
	if err := os.MkdirAll(leaseDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path, err := workerproc.LeasePath(leaseDir, unit)
	if err != nil {
		t.Fatal(err)
	}
	if err := workerproc.WriteOwnershipLease(path, unit); err != nil {
		t.Fatal(err)
	}
	manager := &portableDelegatedResourceManager{owner: owner, leaseDir: leaseDir, tempRoot: root,
		byTarget: map[string]string{}, reserved: map[string]time.Time{}, now: time.Now}
	server := exec.Command("sleep", "300")
	server.Env = append(os.Environ(), delegatedResourceUnitEnv+"="+unit)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Process.Kill(); _ = server.Wait() })
	var survivors []agentSurvivor
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if survivors, err = manager.Survivors(unit); err == nil && len(survivors) == 1 {
			break
		}
	}
	if len(survivors) != 1 {
		t.Fatalf("survivors = %+v, %v", survivors, err)
	}
	if survivors[0].PID != server.Process.Pid || survivors[0].Command != "sleep 300" || survivors[0].Started.IsZero() {
		t.Fatalf("survivors = %+v", survivors)
	}
	if err := server.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("listing stopped the process: %v", err)
	}
}

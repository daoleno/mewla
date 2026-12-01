package watcher

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/gc"
)

// A lost Session's list names its scratch, what is in it and the processes
// it started that still run, and taking it touches none of them.
func TestLeftBehindListsScratchAndRunningAndTouchesNothing(t *testing.T) {
	manager := newTestPortableResourceManager(t, "abc123")
	spec, err := manager.Prepare(0)
	if err != nil {
		t.Fatal(err)
	}
	manager.Bind("mh-lost", spec.Unit)
	made := filepath.Join(spec.TempDir, "tmp.k2J9xQ")
	if err := os.Mkdir(made, 0o700); err != nil {
		t.Fatal(err)
	}
	background := exec.Command("sleep", "300")
	background.Env = append(os.Environ(), delegatedResourceUnitEnv+"="+spec.Unit)
	if err := background.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = background.Process.Kill(); _ = background.Wait() })

	var left *LeftBehind
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if left = unitLeftBehind(manager, manager.UnitForTarget("mh-lost"), true, time.Now()); left != nil && len(left.Running) == 1 {
			break
		}
	}
	if left == nil || left.Scratch != spec.TempDir {
		t.Fatalf("left = %+v, want scratch %s", left, spec.TempDir)
	}
	if len(left.InScratch) != 1 || left.InScratch[0] != "tmp.k2J9xQ/" {
		t.Fatalf("in scratch = %q (the marker is Mewla's, not the Session's)", left.InScratch)
	}
	if len(left.Running) != 1 || !strings.HasPrefix(left.Running[0], "pid ") || !strings.Contains(left.Running[0], ": sleep 300 (running ") {
		t.Fatalf("running = %q", left.Running)
	}
	if left.Then != leftBehindThenGone {
		t.Fatalf("then = %q", left.Then)
	}
	if err := background.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("listing stopped the process: %v", err)
	}
	if _, err := os.Stat(made); err != nil {
		t.Fatalf("listing moved the scratch: %v", err)
	}
	if details := ParseLeftBehind(leftBehindDetails(left)); details == nil || details.Scratch != spec.TempDir {
		t.Fatalf("details round trip = %+v", details)
	}
}

// After a restart the in-memory binding is gone; the GC ledger still names
// the Session's unit.
func TestLeftBehindFindsTheUnitInTheLedgerAfterARestart(t *testing.T) {
	manager := newTestPortableResourceManager(t, "abc123")
	spec, err := manager.Prepare(0)
	if err != nil {
		t.Fatal(err)
	}
	gc.BindSession(manager.stateRoot(), spec.Unit, "mh-before", time.Now())
	if got := manager.unitOfSession("mh-before"); got != spec.Unit {
		t.Fatalf("unit of Session = %q, want %q", got, spec.Unit)
	}
	gc.EndSession(manager.stateRoot(), spec.Unit, time.Now())
	if got := manager.unitOfSession("mh-before"); got != "" {
		t.Fatalf("an ended unit was named: %q", got)
	}
	if got := manager.unitOfSession("mh-never"); got != "" {
		t.Fatalf("an unknown Session got unit %q", got)
	}
}

// A Session that held nothing (no scratch, nothing running) has no list.
func TestLeftBehindIsNothingForAnEmptyUnit(t *testing.T) {
	manager := newTestPortableResourceManager(t, "abc123")
	unit := delegatedResourceUnit("abc123", "0123456789abcdef0123456789abcdef")
	if left := unitLeftBehind(manager, unit, false, time.Now()); left != nil {
		t.Fatalf("left = %+v", left)
	}
}

//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A heavy job's lock is found in /proc/locks with the process that holds
// it and when that process started; a second job is refused with both.
func TestHeavyLockNamesItsHolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "heavy.lock")
	held, err := openHeavyLock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if ok, err := held.try(); !ok || err != nil {
		t.Fatalf("first take = %v, %v", ok, err)
	}
	other, err := openHeavyLock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if ok, err := other.try(); ok || err != nil {
		t.Fatalf("a second job took a held lock: %v, %v", ok, err)
	}
	pid, since, ok := heavyLockHolder(path)
	if !ok || pid != os.Getpid() {
		t.Fatalf("holder = %d, %v; want this test's pid %d", pid, ok, os.Getpid())
	}
	if since.IsZero() || time.Since(since) < 0 || time.Since(since) > 24*time.Hour {
		t.Fatalf("since = %v", since)
	}
	t.Setenv("MEWLA_STATE_DIR", t.TempDir())
	said := describeHeavyHolder(path)
	if !strings.Contains(said, "pid ") || !strings.Contains(said, ", since ") {
		t.Fatalf("holder said as %q", said)
	}
	held.unlock()
	if ok, _ := other.try(); !ok {
		t.Fatal("the lock stayed taken after its holder let go")
	}
}

func TestFlockHolderOf(t *testing.T) {
	if pid, ok := flockHolderOf("1: FLOCK  ADVISORY  WRITE 4242 103:02:5767203 0 EOF", "103:02:5767203"); !ok || pid != 4242 {
		t.Fatalf("holder = %d %v", pid, ok)
	}
	if _, ok := flockHolderOf("1: -> FLOCK  ADVISORY  WRITE 99 103:02:5767203 0 EOF", "103:02:5767203"); ok {
		t.Fatal("a waiter counted as the holder")
	}
	if _, ok := flockHolderOf("2: POSIX  ADVISORY  WRITE 7 103:02:5767203 0 EOF", "103:02:5767203"); ok {
		t.Fatal("a POSIX lock counted")
	}
}

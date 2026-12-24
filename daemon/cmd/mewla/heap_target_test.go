package main

import (
	"runtime/debug"
	"testing"
)

func TestHeapTargetIsSetUnlessTheEnvironmentNamesOne(t *testing.T) {
	before := debug.SetGCPercent(100)
	t.Cleanup(func() { debug.SetGCPercent(before) })

	t.Setenv("GOGC", "80")
	applyHeapTarget()
	if got := debug.SetGCPercent(100); got != 100 {
		t.Fatalf("GOGC in the environment was overridden: %d", got)
	}
	t.Setenv("GOGC", "")
	applyHeapTarget()
	if got := debug.SetGCPercent(100); got != daemonGCPercent {
		t.Fatalf("heap target = %d, want %d", got, daemonGCPercent)
	}
}

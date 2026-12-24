package main

import (
	"os"
	"runtime/debug"
	"strings"
)

// daemonGCPercent is how much the daemon's heap may grow, in percent of what is
// live, before it is collected. Go's default of 100 lets a daemon that holds
// its person's whole history take twice that history in memory, for as long as
// it runs, on a computer it shares with agents and their builds. At 50 it takes
// one and a half times it, for a collection a little more often. The target
// follows what is live, so unlike a fixed memory limit it can never leave a
// large Brain collecting without end.
const daemonGCPercent = 50

// applyHeapTarget sets the daemon's collection target. A GOGC in the
// environment wins.
func applyHeapTarget() {
	if strings.TrimSpace(os.Getenv("GOGC")) != "" {
		return
	}
	debug.SetGCPercent(daemonGCPercent)
}

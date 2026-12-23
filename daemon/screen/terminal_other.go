//go:build !darwin || screenfake

package screen

// Only a Mac keeps its shortcuts apart from a terminal's.
var terminalInFront func() bool

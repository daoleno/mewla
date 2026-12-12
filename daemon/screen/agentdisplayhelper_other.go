//go:build !darwin || screenfake

package screen

// RunAgentDisplayHelperIfAsked is the Mac's agent display helper (agentdisplayhelper_darwin.go); elsewhere no process
// is one.
func RunAgentDisplayHelperIfAsked() bool { return false }

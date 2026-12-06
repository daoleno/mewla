package main

import (
	"os"
	"testing"

	"github.com/daoleno/mewla/daemon/brain"
)

// TestMain makes every Brain executor command "installed", so these tests do
// not depend on which agent CLIs the machine running them has (CI has none).
func TestMain(m *testing.M) {
	// Run from inside a Mewla Session (a Worker, an app terminal), every
	// control request would carry that Session's mark and be refused what only
	// the person does; the tests play the person unless they set a mark.
	// A test binary started again as a fixture's helper keeps the mark its
	// test gave it.
	if os.Getenv("MEWLA_COMPUTER_MCP_FIXTURE") == "" && os.Getenv("MEWLA_PHONE_MCP_FIXTURE") == "" {
		for _, mark := range []string{"MEWLA_WORKER_ID", "MEWLA_CALLER", "MEWLA_SESSION_ID"} {
			_ = os.Unsetenv(mark)
		}
	}
	restore := brain.SetHostLookPath(func(name string) (string, error) { return "/usr/bin/" + name, nil })
	code := m.Run()
	restore()
	parityCleanup()
	os.Exit(code)
}

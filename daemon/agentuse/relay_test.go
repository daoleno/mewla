package agentuse

import (
	"os/exec"
	"strings"
	"testing"
)

// Chrome takes an agent's tab from the extension's debugger when a frame of
// another extension starts loading in it (2026-12-01: Bitwarden's inline menu
// in a code field ended the agent's page 44 ms after it typed, four times out
// of four). The relay takes the frames out, attaches again and puts back what
// Playwright had turned on: the same page goes on. A page it cannot have back
// is told to the agent, and the window stays.
func TestRelayHeal(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	out, err := exec.Command(node, "--no-warnings", "testdata/relay_test.mjs", "extension/relay.js").CombinedOutput()
	if err != nil || !strings.HasSuffix(strings.TrimSpace(string(out)), "ok") {
		t.Fatalf("relay_test.mjs: %v\n%s", err, out)
	}
}

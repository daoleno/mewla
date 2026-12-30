package agentuse

import (
	"os"
	"testing"

	"github.com/daoleno/mewla/daemon/screen"
)

// The agent display's helper is this same program started again: without this it ran every test a second time beside
// the first, with a Chrome of its own that came to the front.
func TestMain(m *testing.M) {
	if screen.RunAgentDisplayHelperIfAsked() {
		return
	}
	os.Exit(m.Run())
}

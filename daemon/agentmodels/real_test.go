package agentmodels

import (
	"os"
	"testing"
)

// TestRealAgents prints what the agents installed here say (by hand:
// MEWLA_REAL_AGENTS=1 go test ./agentmodels -run RealAgents -v).
func TestRealAgents(t *testing.T) {
	if os.Getenv("MEWLA_REAL_AGENTS") == "" {
		t.Skip("asks the installed agents")
	}
	for provider, program := range map[string]string{"codex": "codex", "claude": "claude", "pi": "pi", "antigravity": "agy", "grok": "grok"} {
		levels, known := Levels(provider, program, "")
		t.Logf("%s: known=%v %v", provider, known, levels)
		if _, _, err := Resolve(program); err == nil && !known && provider != "grok" {
			t.Errorf("%s is installed and its levels could not be read", provider)
		}
	}
}

package brain

import (
	"os"
	"testing"

	"github.com/daoleno/mewla/daemon/work"
	"pgregory.net/rapid"
)

// Bug 516529de5: MEWLA_BRAIN_HOST_EXECUTOR naming an executor that is not
// configured (the removed "agent", or "none" for a test copy) fell back to the
// first installed agent, so a daemon that must run no agent ran a real one as
// Brain. Property: for any configured executors and any override, Brain's
// host executor is the one the override names, never another agent.
func TestPropHostOverrideNeverFallsBackToAnotherAgent(t *testing.T) {
	t.Setenv("MEWLA_BRAIN_HOST_EXECUTOR", "")
	agents := []string{"claude", "codex", "grok", "opencode", "pi", "agy", "dsh"}
	rapid.Check(t, func(t *rapid.T) {
		configured := map[string]work.Executor{}
		for _, name := range rapid.SliceOfDistinct(rapid.SampledFrom(agents), func(name string) string { return name }).Draw(t, "configured") {
			configured[name] = work.Executor{Name: name, Command: name}
		}
		override := rapid.OneOf(
			rapid.SampledFrom(agents),
			rapid.SampledFrom([]string{"none", "agent", "cursor"}),
			rapid.StringMatching(`[a-z][a-z0-9-]{0,8}`),
		).Draw(t, "override")
		if err := os.Setenv("MEWLA_BRAIN_HOST_EXECUTOR", override); err != nil {
			t.Fatal(err)
		}
		service := NewService(nil, nil, work.NewExecutorConfig(configured))
		if got := service.hostExecutor(); got.ID != override {
			t.Fatalf("override %q with %d executors configured runs %q (%q)", override, len(configured), got.ID, got.Command)
		}
	})
}

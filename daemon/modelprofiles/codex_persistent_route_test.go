package modelprofiles

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

const persistentCatalog = `{"models":[
 {"slug":"gpt-p","display_name":"GPT-P","visibility":"list","priority":1,"default_reasoning_level":"low","context_window":1000,
  "supported_reasoning_levels":[{"effort":"low"},{"effort":"ultra"},{"effort":"persistent"}],
  "experimental_supported_tools":["other_tool","clock"],
  "model_messages":{"instructions_template":"not carried","persistent_instructions":"carry on","persistent_turn_budget":{"budget_seconds":86400}}},
 {"slug":"gpt-q","display_name":"GPT-Q","visibility":"list","priority":2,"default_reasoning_level":"low","context_window":1000,
  "supported_reasoning_levels":[{"effort":"low"},{"effort":"persistent"}]}]}`

// A Codex on a Session route reads its models from Mewla's file. Persistent
// mode is there only with what it runs on: the clock it sleeps with, and the
// mode's own instructions and budget, as the installed Codex has them.
func TestRouteModelFileCarriesWhatPersistentModeRunsOn(t *testing.T) {
	file, _ := routeModelFile(t, ProviderPresetCustom, []string{"gpt-p", "gpt-q", "vendor/x"}, persistentCatalog)
	levels := func(slug string) (out []string) {
		for _, level := range file[slug].SupportedReasoningLevels {
			out = append(out, level.Effort)
		}
		return out
	}
	p := file["gpt-p"]
	if got := levels("gpt-p"); !slices.Equal(got, []string{"low", "ultra", "persistent"}) {
		t.Fatalf("levels = %v", got)
	}
	var messages map[string]json.RawMessage
	if err := json.Unmarshal(p.ModelMessages, &messages); err != nil || len(messages) != 2 ||
		string(messages["persistent_instructions"]) != `"carry on"` || messages["persistent_turn_budget"] == nil {
		t.Fatalf("messages = %s err=%v", p.ModelMessages, err)
	}
	if !slices.Equal(p.ExperimentalSupportedTools, []string{"clock"}) {
		t.Fatalf("tools = %v", p.ExperimentalSupportedTools)
	}
	// Without a clock the level would be a name only.
	if got := levels("gpt-q"); !slices.Equal(got, []string{"low"}) {
		t.Fatalf("gpt-q levels = %v", got)
	}
	if x := file["vendor/x"]; x.ModelMessages != nil || len(x.ExperimentalSupportedTools) != 0 {
		t.Fatalf("vendor/x = %+v", x)
	}
}

// A person's pick is held against the installed Codex's own list, and the
// refusal names what it has; a model Codex does not know takes any level.
func TestALevelIsHeldAgainstTheInstalledCodexOnly(t *testing.T) {
	r := liveAliasRouteFor(t, []string{"openai/gpt-6.3-astra", "vendor/x"})
	pick := func(model, level string) error {
		_, err := r.owner.PrepareThreadRuntime("live-alias", ThreadRuntimeChoice{ConnectionID: "live-openrouter", ModelID: model, Effect: level})
		return err
	}
	if err := pick("openai/gpt-6.3-astra", "xhigh"); err != nil {
		t.Fatal(err)
	}
	err := pick("openai/gpt-6.3-astra", "persistent")
	if !errors.Is(err, ErrReasoningEffortUnsupported) || !strings.Contains(err.Error(), "it has: low, xhigh") {
		t.Fatalf("err = %v", err)
	}
	if err := pick("vendor/x", "persistent"); err != nil {
		t.Fatal(err)
	}
}

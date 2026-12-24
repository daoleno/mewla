package modelprofiles

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const describedCatalog = `{"models":[
 {"slug":"gpt-p","display_name":"GPT-P","visibility":"list","priority":1,"default_reasoning_level":"low","context_window":1000,
  "supported_reasoning_levels":[{"effort":"low","description":"Codex's word for low"},{"effort":"ultra"},{"effort":"persistent","description":"Codex's word for persistent"}],
  "experimental_supported_tools":["clock"]}]}`

// Codex does not start on a level without a description key; an empty one is
// fine. The words are the installed Codex's own.
func TestEveryLevelInTheRouteModelFileHasADescription(t *testing.T) {
	raw, err := os.ReadFile(writeRouteModelFile(t, ProviderPresetCustom, []string{"gpt-p", "vendor/x"}, describedCatalog))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Models []struct {
			Slug   string              `json:"slug"`
			Levels []map[string]string `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	words := map[string]string{}
	for _, model := range file.Models {
		for _, level := range model.Levels {
			description, ok := level["description"]
			if !ok {
				t.Errorf("%s: level %q has no description key", model.Slug, level["effort"])
			}
			words[model.Slug+" "+level["effort"]] = description
		}
	}
	if len(words) != 3 || words["gpt-p low"] != "Codex's word for low" || words["gpt-p persistent"] != "Codex's word for persistent" || words["gpt-p ultra"] != "" {
		t.Fatalf("levels = %v", words)
	}
}

// The installed Codex reads the file a route launches it with, for every
// model and level it lists itself (by hand, offline and without a sign-in:
// MEWLA_REAL_AGENTS=1 go test ./modelprofiles -run InstalledCodexReads -v).
func TestTheInstalledCodexReadsTheRouteModelFile(t *testing.T) {
	if os.Getenv("MEWLA_REAL_AGENTS") == "" {
		t.Skip("runs the installed Codex")
	}
	official, err := exec.Command("codex", "debug", "models", "--bundled").Output()
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := parseCodexCatalog(official)
	if err != nil {
		t.Fatal(err)
	}
	for preset, prefix := range map[string]string{ProviderPresetOpenAI: "", ProviderPresetCustom: "", ProviderPresetOpenRouter: openRouterOpenAIPrefix} {
		listed := []string{"vendor/x"}
		for _, id := range catalog.IDs {
			listed = append(listed, prefix+id)
		}
		path := writeRouteModelFile(t, preset, listed, string(official))
		cmd := exec.Command("codex", "-c", `model_catalog_json="`+path+`"`, "debug", "models")
		cmd.Env = append(os.Environ(), "CODEX_HOME="+t.TempDir())
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v: %s", preset, err, stderr.String())
		}
		read, err := parseCodexCatalog(out)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range catalog.IDs {
			if got, want := len(read.Metadata[prefix+id].SupportedReasoningLevels), len(catalog.Metadata[id].SupportedReasoningLevels); got != want {
				t.Errorf("%s: Codex reads %d levels for %s, has %d itself", preset, got, prefix+id, want)
			}
		}
		t.Logf("%s: Codex reads %d models", preset, len(read.Metadata))
	}
}

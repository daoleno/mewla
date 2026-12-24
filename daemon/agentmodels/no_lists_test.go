package agentmodels

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Which models and levels an agent takes is the agent's own fact (Levels,
// Models). A list of them in our code goes stale with the next version and
// then refuses what the person's agent can do, as "persistent" was refused.
func TestNoListOfLevelsOrModelsInOurCode(t *testing.T) {
	const word = `(?:none|off|minimal|low|medium|high|xhigh|max|ultra|persistent)`
	// Three quoted levels in a row, or one text naming three ("low, medium, high").
	levels := regexp.MustCompile("(?:[\"'`]?\\b" + word + "\\b[\"'`]?(?:\\s*:[^,\\n]{0,60})?\\s*(?:[,|/]|:)\\s*(?:case\\s*)?){2,}[\"'`]?\\b" + word + "\\b")
	models := regexp.MustCompile("[\"'`]((?:gpt-|claude-(?:opus|sonnet|haiku|fable)-|deepseek-v?|grok-|gemini-|kimi-k|glm-)\\d[\\w.\\-]*)[\"'`]")
	comment := regexp.MustCompile(`(?m)^\s*(?://|\*).*$`)
	allowed := map[string]string{
		"daemon/stats/collector.go":                             "prices for before the catalog was ever downloaded, and of retired models",
		"daemon/modelprofiles/translate/chat.go":                "a Chat Completions server's own scale, which has no level above high",
		"daemon/cmd/mewla-model-gate/main.go":                   "a test tool's made-up catalog",
		"daemon/opencodeapi/opencodeapitest/opencodeapitest.go": "a test server",
	}
	root := filepath.Join("..", "..")
	read := 0
	for _, dir := range []string{"daemon", "client/core", "client/ui"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := entry.Name()
			if entry.IsDir() {
				if name == "node_modules" || name == "testdata" || name == "fixture" || name == "dist" || strings.HasPrefix(name, ".") {
					return fs.SkipDir
				}
				return nil
			}
			if ext := filepath.Ext(name); ext != ".go" && ext != ".ts" && ext != ".tsx" || strings.HasSuffix(name, "_test.go") || strings.Contains(name, ".test.") {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			if allowed[filepath.ToSlash(rel)] != "" {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			read++
			code := comment.ReplaceAllString(string(raw), "")
			if found := levels.FindString(code); found != "" {
				t.Errorf("%s lists reasoning levels (%.60q): ask the agent (agentmodels.Levels) instead", rel, found)
			}
			if found := models.FindString(code); found != "" {
				t.Errorf("%s names the model %s: take it from the agent's or the provider's list instead", rel, found)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if read < 500 {
		t.Fatalf("read only %d files", read)
	}
}

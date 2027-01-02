package watch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/work"
)

func TestJudgmentsFollowTheSelectedBrainAccount(t *testing.T) {
	t.Setenv("MEWLA_BRAIN_HOST_EXECUTOR", "")
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfg := work.NewExecutorConfig(map[string]work.Executor{
		"home": {Name: "home", Command: "claude", ConfigDir: dir},
		"desk": {Name: "desk", Command: "codex", ConfigDir: dir},
	})
	service := brain.NewService(store, nil, cfg)
	host := BrainChoice(service)
	for _, tc := range []struct{ id, name, model string }{{"home", "claude", "opus"}, {"desk", "codex", "chosen"}} {
		if err := store.SetHostExecutorID(tc.id); err != nil {
			t.Fatal(err)
		}
		if err := store.SetHostModelChoice(tc.id, brain.HostModelChoice{Model: tc.model}); err != nil {
			t.Fatal(err)
		}
		for _, task := range []string{"Watch judgment", "Work acceptance", "Work progress", "Feed reading", "Feed finding", "Friends facts"} {
			j := NewAsker(AskerOptions{Task: task, Host: host, Strict: true, Web: task == "Feed finding" || task == "Friends facts"}).judge
			j.lookPath = func(name string) (string, error) { return name, nil }
			order, r, err := j.selectAgents()
			if err != nil || len(order) != 1 || order[0].name != tc.name || r.Model != tc.model || r.configDir != dir {
				t.Fatalf("%s: %+v %v", task, r, err)
			}
		}
	}
}

func TestCodexSearchRemovesLocalTools(t *testing.T) {
	raw := []byte(`{"models":[{"slug":"chosen","shell_type":"unified_exec","tool_mode":"code_mode_only","apply_patch_tool_type":"freeform","experimental_supported_tools":["other"]}]}`)
	data, err := limitedCatalog(raw, "chosen")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Models []struct {
			Slug   string
			Shell  string   `json:"shell_type"`
			Patch  *string  `json:"apply_patch_tool_type"`
			Mode   *string  `json:"tool_mode"`
			Extras []string `json:"experimental_supported_tools"`
		}
	}
	if err := json.Unmarshal(data, &got); err != nil || len(got.Models) != 1 {
		t.Fatal("missing model")
	}
	m := got.Models[0]
	if m.Slug != "chosen" || m.Shell != "disabled" || m.Patch != nil || m.Mode != nil || len(m.Extras) > 0 {
		t.Fatal("local tools remain")
	}
	if _, err := limitedCatalog(raw, "other"); err == nil {
		t.Fatal("unknown tool set")
	}
}

func TestSmallStepDoesNotRetryAccessDenialsOrExplicitModels(t *testing.T) {
	for _, tc := range []struct{ out, row, want string }{
		{"API Error: 403", "", "haiku"},
		{"blocked by policy", "", "haiku"},
		{"no access to this model", "| Feed finding | claude | picked | default |", "picked"},
		{"no access to this model", "", "haiku opus"},
	} {
		j, path := routedFixture(t, map[string]string{"claude": `while [ $# -gt 1 ]; do if [ "$1" = --model ]; then echo "$2" >> "$0.log"; break; fi; shift; done
cat >/dev/null
echo '{"is_error":true,"result":"` + tc.out + `","total_cost_usd":0,"usage":{"output_tokens":0}}'`}, tc.row)
		j.host = func() HostChoice { return HostChoice{Agent: "claude", Model: "opus"} }
		j.routingPath = path
		j.routingTask = "Feed finding"
		j.strict, j.small, j.web, j.searchOnly = true, true, true, true
		if _, _, err := j.runAgents(t.Context(), "s", "p", "{}"); err == nil {
			t.Fatal("missing error")
		}
		bin, _ := j.lookPath("claude")
		log, err := os.ReadFile(filepath.Clean(bin + ".log"))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(strings.Fields(string(log)), " "); got != tc.want {
			t.Fatalf("models %q, want %q", got, tc.want)
		}
	}
}

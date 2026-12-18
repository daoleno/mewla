package modelprofiles

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"pgregory.net/rapid"
)

var propTopProvider = regexp.MustCompile(`(?m)^model_provider\s*=\s*"([^"]*)"\s*$`)

// propCodexStarts is Codex's own check at start: the model_provider it names
// is a built-in or has a [model_providers.<name>] table.
func propCodexStarts(raw string) (string, bool) {
	var doc struct {
		ModelProvider  string         `toml:"model_provider"`
		ModelProviders map[string]any `toml:"model_providers"`
	}
	if _, err := toml.Decode(raw, &doc); err != nil {
		return "(not TOML: " + err.Error() + ")", false
	}
	switch doc.ModelProvider {
	case "", "openai", "oss", "ollama", "lmstudio":
		return doc.ModelProvider, true
	}
	_, ok := doc.ModelProviders[doc.ModelProvider]
	return doc.ModelProvider, ok
}

// Bug 04fa4d8b0: the Codex takeover and another tool that points Codex at a
// gateway of its own (Magpie) clobbered each other's model_provider: a restart
// took Codex back from the tool, a disconnect left the tool's value or Mewla's,
// and the tool, giving back what it saw, could leave Codex naming
// "mewla-gateway" after Mewla's table was gone ("Model provider mewla-gateway
// not found"). Property: from any config Codex starts with, after any
// interleaving of Mewla connecting, restarting and disconnecting and the other
// tool connecting and disconnecting (Mewla's config watch healing after each
// change), Codex still starts.
func TestPropCodexTakeoverAndAnotherToolKeepCodexStarting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", t.TempDir())
	g := newTestGateway("127.0.0.1:0", NewMemoryCredentialStore())
	if err := g.Listen(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.Close() })
	// Every write is fsynced: on tmpfs, where there is one, that costs nothing.
	base := t.TempDir()
	if shm, err := os.MkdirTemp("/dev/shm", "takeover-prop"); err == nil {
		base = shm
		t.Cleanup(func() { _ = os.RemoveAll(shm) })
	}
	rapid.Check(t, func(t *rapid.T) {
		root, err := os.MkdirTemp(base, "codex")
		if err != nil {
			t.Fatal(err)
		}
		configPath := filepath.Join(root, "config.toml")
		stateDir := filepath.Join(root, "gateway-state")
		config := "model = \"gpt-5\"\n"
		switch rapid.IntRange(0, 2).Draw(t, "provider") {
		case 1:
			config = "model_provider = \"openai\"\n" + config
		case 2:
			config = "model_provider = \"yescode\"\n" + config +
				"\n[model_providers.yescode]\nname = \"yescode\"\nbase_url = \"https://example.invalid/v1\"\nwire_api = \"responses\"\n"
		}
		if rapid.Bool().Draw(t, "projects") {
			config += "\n[projects.\"/home/someone/work\"]\ntrust_level = \"trusted\"\n"
		}
		write := func(raw string) {
			if err := os.WriteFile(configPath, []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		read := func() string {
			raw, err := os.ReadFile(configPath)
			if err != nil {
				t.Fatal(err)
			}
			return string(raw)
		}
		write(config)

		takeover := NewTakeover(configPath, stateDir, g)
		toolOn, toolLeft := false, ""
		var log []string
		steps := rapid.IntRange(1, 8).Draw(t, "steps")
		for i := 0; i < steps; i++ {
			op := rapid.SampledFrom([]string{"connect", "restart", "disconnect", "tool on", "tool off"}).Draw(t, fmt.Sprintf("op%d", i))
			switch op {
			case "connect":
				_, _ = takeover.Enable(DefaultGatewayListenAddr)
			case "restart":
				takeover = NewTakeover(configPath, stateDir, g)
				if state, err := takeover.LoadState(); err == nil && state.Enabled {
					_, _ = takeover.Repair(DefaultGatewayListenAddr)
				}
			case "disconnect":
				_, _ = takeover.Disable()
			case "tool on":
				// The other tool remembers what Codex named and points it at its own provider.
				if toolOn {
					continue
				}
				raw := read()
				if m := propTopProvider.FindStringSubmatch(raw); m != nil {
					toolLeft = m[1]
					raw = propTopProvider.ReplaceAllString(raw, `model_provider = "magpie"`)
				} else {
					toolLeft = ""
					raw = "model_provider = \"magpie\"\n" + raw
				}
				if !strings.Contains(raw, "[model_providers.magpie]") {
					raw += "\n[model_providers.magpie]\nname = \"magpie\"\nbase_url = \"http://127.0.0.1:3435/v1\"\nwire_api = \"responses\"\n"
				}
				write(raw)
				toolOn = true
			case "tool off":
				// It writes back what it remembered, whatever the config holds now.
				if !toolOn {
					continue
				}
				raw := read()
				if toolLeft == "" {
					raw = propTopProvider.ReplaceAllString(raw, "")
				} else {
					raw = propTopProvider.ReplaceAllString(raw, `model_provider = "`+toolLeft+`"`)
				}
				write(raw)
				toolOn = false
			}
			log = append(log, op)
			takeover.Heal() // Mewla's watch of the config
			if name, ok := propCodexStarts(read()); !ok {
				t.Fatalf("after %v Codex names %q, which it cannot start with:\n%s", log, name, read())
			}
		}
	})
}

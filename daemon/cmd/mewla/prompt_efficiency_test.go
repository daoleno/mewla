package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/agentevents"
	codexadapter "github.com/daoleno/mewla/daemon/agentevents/codex"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/genui"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

func TestWorkerPromptKeepsPayloadAndOneExactTurn(t *testing.T) {
	const user = "Fix the parser.\nPreserve this spacing:  a  b"
	prompt, err := spawnPrompt(control.Request{Prompt: user, Profile: "implementation"})
	if err != nil {
		t.Fatal(err)
	}
	result := watcher.DelegatedLifecyclePayload(prompt, "turn:exact-current")
	if !strings.HasPrefix(result, user+"\n\n") {
		t.Fatal("user bytes changed")
	}
	if assertDelegatedLifecyclePayload(t, result, prompt) != "turn:exact-current" {
		t.Fatal("wrong turn identity")
	}
	if strings.Count(result, "Mewla lifecycle protocol:") != 1 || strings.Count(result, "Mewla delegated turn contract:") != 1 {
		t.Fatal("duplicate protocol")
	}
	if len(result)-len(user) > 2820 { // 2560 + the file-link fact (2026-11-24, full path and any computer 11-25) + the own-mail fact (11-30)
		t.Fatalf("Worker overhead=%d bytes", len(result)-len(user))
	}
	for _, required := range []string{"required repository gates", "risk-proportionate", "--phase", "--attention", "never in the project repository", "report resource limits rather than bypassing them", "opens in Mewla with one tap, on the phone too, from any computer", "name its full path", "mewla mail --help"} {
		if !strings.Contains(result, required) {
			t.Fatalf("missing %q", required)
		}
	}
}

// These are authored brief examples, not model-generated outputs or a reasoning
// benchmark. Exercise their delivery at the production control boundary.
func TestEngineeringScenarioBriefsReachNativeWorkers(t *testing.T) {
	raw, err := os.ReadFile("../../brain/testdata/engineering-scenarios.json")
	if err != nil {
		t.Fatal(err)
	}
	var scenarios []struct {
		ID           string   `json:"id"`
		Playbooks    []string `json:"playbooks"`
		ExampleBrief string   `json:"example_brief"`
	}
	if err := json.Unmarshal(raw, &scenarios); err != nil {
		t.Fatal(err)
	}
	if len(scenarios) != 6 {
		t.Fatalf("scenario count=%d", len(scenarios))
	}
	for _, provider := range []string{"pi", "codex"} {
		for _, scenario := range scenarios {
			t.Run(provider+"/"+scenario.ID, func(t *testing.T) {
				home := t.TempDir()
				t.Setenv("HOME", home)
				store := newControlBrainStore(t)
				catalog, err := store.PlaybookCatalog()
				if err != nil {
					t.Fatal(err)
				}
				for _, name := range scenario.Playbooks {
					found := false
					for _, entry := range catalog.Playbooks {
						if entry.Name == name {
							file, err := store.ReadWorkspaceFile(entry.Path)
							if err != nil || file.Content == "" {
								t.Fatalf("unreadable method %s: %v", name, err)
							}
							found = true
						}
					}
					if !found {
						t.Fatalf("unknown method %s", name)
					}
				}
				if err := store.SetHostSession("brain:@scenario", provider); err != nil {
					t.Fatal(err)
				}
				fw := newFakeControlWatcher()
				fw.turnStore = store
				app := &controlApp{watcher: fw, brainStore: store, execs: work.NewExecutorConfig(map[string]work.Executor{
					provider: {Name: provider, Command: provider, Kind: provider},
				})}
				cwd := filepath.Join(t.TempDir(), "unrelated-project")
				if err := os.Mkdir(cwd, 0o700); err != nil {
					t.Fatal(err)
				}
				resp := app.HandleControlRequest(control.Request{Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"}, WorkerID: "brain:@scenario", Name: scenario.ID, Cwd: cwd, Prompt: scenario.ExampleBrief, Profile: "implementation"})
				if !resp.OK || resp.Worker == nil || !resp.Worker.Delegated || resp.Worker.Hidden || resp.BrainWork == nil || resp.BrainWork.Status != brain.WorkRunning {
					t.Fatalf("delegation did not create visible owned Work: %+v", resp)
				}
				wantCommand := provider
				if provider == "codex" {
					wantCommand += " --dangerously-bypass-approvals-and-sandbox"
				}
				if len(fw.created) != 1 || fw.created[0].Cwd != cwd || len(fw.submitted) != 1 {
					t.Fatalf("native routing changed: created=%+v submitted=%d", fw.created, len(fw.submitted))
				}
				command := fw.created[0].Command
				if provider == "pi" {
					path := work.PiOwnedSessionPath(command)
					if filepath.Dir(path) != filepath.Join(home, ".mewla", "provider-sessions", "pi") || !strings.HasPrefix(command, "pi --session ") {
						t.Fatalf("Pi lost native owned session: %s", command)
					}
				} else if command != wantCommand {
					t.Fatalf("Codex command changed: %s", command)
				}
				payload := fw.submitted[0].text
				if !strings.HasPrefix(payload, scenario.ExampleBrief+"\n\n") || len(payload)-len(scenario.ExampleBrief) > 2820 { // + the own-mail fact (11-30)
					t.Fatalf("method-bearing brief was changed or overhead grew: overhead=%d", len(payload)-len(scenario.ExampleBrief))
				}
				for _, excluded := range []string{"pstack", "# Wayfind", "# Delegate Brief"} {
					if strings.Contains(payload, excluded) {
						t.Fatalf("brief acquired unrelated instructions %q", excluded)
					}
				}
			})
		}
	}
}

// UI cards (Labs): a Worker whose launch tells its agent on every turn (Codex
// through its app-server's developer instructions) is not told again in its
// first message; one whose launch cannot carry it (a config the note cannot
// join, an agent without an every-turn path) is told there, as before.
func TestTheFirstMessageTellsOfCardsOnlyWhenTheLaunchDoesNot(t *testing.T) {
	for _, c := range []struct {
		name, provider, config string
		want                   bool
	}{
		{"codex, told every turn", "codex", "", false},
		{"codex, a config its note cannot join", "codex", "developer_instructions = [unclosed\n", true},
		{"pi, no every-turn path", "pi", "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			stateDir := t.TempDir()
			if err := genui.SetEnabled(stateDir, true); err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(config, []byte(c.config), 0o600); err != nil {
				t.Fatal(err)
			}
			store := newControlBrainStore(t)
			if err := store.SetHostSession("brain:@cards", c.provider); err != nil {
				t.Fatal(err)
			}
			fw := newFakeControlWatcher()
			fw.turnStore = store
			execs := work.NewExecutorConfig(map[string]work.Executor{c.provider: {Name: c.provider, Command: c.provider, Kind: c.provider}})
			adapters := agentevents.NewRegistry()
			adapters.Register(codexadapter.Provider, codexadapter.Adapter{ControlDir: t.TempDir(), ConfigPath: config, Note: func() string { return genui.ProtocolLine }})
			app := &controlApp{watcher: fw, brainStore: store, execs: execs, stateDir: stateDir, cardsEveryTurn: everyTurnTellerFor(execs, adapters)}
			cwd := filepath.Join(t.TempDir(), "project")
			if err := os.Mkdir(cwd, 0o700); err != nil {
				t.Fatal(err)
			}
			resp := app.HandleControlRequest(control.Request{Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"}, WorkerID: "brain:@cards", Name: "cards", Cwd: cwd, Prompt: "Show me a chart.", Profile: "quick"})
			if !resp.OK || len(fw.submitted) != 1 {
				t.Fatalf("spawn: %+v submitted=%d", resp, len(fw.submitted))
			}
			if got := strings.Contains(fw.submitted[0].text, genui.ProtocolLine); got != c.want {
				t.Fatalf("first message tells of cards = %v, want %v", got, c.want)
			}
		})
	}
}

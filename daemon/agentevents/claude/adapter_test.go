package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/shellquote"
)

func TestAdapterDeclaresWhatHooksCanAndCannotDo(t *testing.T) {
	d := Adapter{}.Descriptor()
	for capability, want := range map[agentevents.Capability]agentevents.Level{
		agentevents.CapBinding:   agentevents.LevelStructured,
		agentevents.CapEvents:    agentevents.LevelHook,
		agentevents.CapApprove:   agentevents.LevelHook,
		agentevents.CapSend:      agentevents.LevelKeystroke,
		agentevents.CapInterrupt: agentevents.LevelKeystroke,
	} {
		if got := d.Level(capability); got != want {
			t.Fatalf("%s = %s, want %s", capability, got, want)
		}
	}
}

func TestPrepareLaunchAddsTheHookFileOnce(t *testing.T) {
	a := Adapter{SettingsPath: "/state/agent events/claude settings.json"}
	launched, err := a.PrepareLaunch("claude --session-id abc")
	got := launched.Command
	if err != nil || got != "claude --session-id abc --settings '/state/agent events/claude settings.json'" {
		t.Fatalf("got %q, %v", got, err)
	}
	ownLaunch, _ := a.PrepareLaunch("claude --settings /mine.json --session-id abc")
	own := ownLaunch.Command
	if own != "claude --settings /mine.json --session-id abc" {
		t.Fatalf("the user's own --settings was changed: %q", own)
	}
	if bareLaunch, _ := (Adapter{}).PrepareLaunch("claude --session-id abc"); bareLaunch.Command != "claude --session-id abc" {
		t.Fatalf("no settings path, yet %q", bareLaunch.Command)
	}
}

func TestPrepareLaunchGivesAFreshLaunchItsOwnSession(t *testing.T) {
	launched, err := Adapter{SettingsPath: "/s.json"}.PrepareLaunch("claude --permission-mode bypassPermissions")
	if err != nil {
		t.Fatal(err)
	}
	got := launched.Command
	fields := strings.Fields(got)
	if !strings.Contains(got, " --session-id ") || fields[len(fields)-2] != "--settings" {
		t.Fatalf("a fresh launch must carry a session id and the hook file: %q", got)
	}
	resumedLaunch, _ := Adapter{SettingsPath: "/s.json"}.PrepareLaunch("claude --resume 11111111-1111-1111-1111-111111111111")
	resumed := resumedLaunch.Command
	if strings.Contains(resumed, "--session-id") {
		t.Fatalf("a resumed conversation keeps its own id: %q", resumed)
	}
}

func TestSettingsJSONRegistersEveryHookAcknowledgesBypassAndAllowsPermissionToWait(t *testing.T) {
	raw, err := SettingsJSON(`'/bin/mewla' agent-event claude`)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		SkipDangerousModePermissionPrompt bool `json:"skipDangerousModePermissionPrompt"`
		Hooks                             map[string][]struct {
			Hooks []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Hooks) != len(HookEvents) {
		t.Fatalf("hooks = %v", parsed.Hooks)
	}
	if !parsed.SkipDangerousModePermissionPrompt {
		t.Fatalf("settings do not acknowledge Claude's bypass-mode warning: %s", raw)
	}
	if _, ok := parsed.Hooks["PermissionDenied"]; ok {
		t.Fatal("PermissionDenied only existed for Auto mode's classifier and is not registered")
	}
	for _, name := range HookEvents {
		entry := parsed.Hooks[name][0].Hooks[0]
		if entry.Type != "command" || !strings.Contains(entry.Command, "agent-event claude") {
			t.Fatalf("%s = %+v", name, entry)
		}
		if (name == "PermissionRequest") != (entry.Timeout == 600) {
			t.Fatalf("%s timeout = %d", name, entry.Timeout)
		}
	}
}

func TestWriteSettingsIsPrivateAndIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-events", "claude-settings.json")
	if err := WriteSettings(path, "mewla agent-event claude"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("info = %v, err = %v", info, err)
	}
	first, _ := os.ReadFile(path)
	if err := WriteSettings(path, "mewla agent-event claude"); err != nil {
		t.Fatal(err)
	}
	if second, _ := os.ReadFile(path); string(first) != string(second) {
		t.Fatal("rewrite changed the file")
	}
	if err := WriteSettings(path, "other"); err != nil {
		t.Fatal(err)
	}
	if third, _ := os.ReadFile(path); !strings.Contains(string(third), "other") {
		t.Fatal("changed command not written")
	}
}

func TestExecFormHookFile(t *testing.T) {
	raw, err := HookSettingsJSON(Hook{Command: `C:\m\mewla.exe`, Args: []string{"agent-event", "claude"}})
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Type    string   `json:"type"`
				Command string   `json:"command"`
				Args    []string `json:"args"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	for _, name := range HookEvents {
		entry := file.Hooks[name][0].Hooks[0]
		if entry.Type != "command" || entry.Command != `C:\m\mewla.exe` || strings.Join(entry.Args, " ") != "agent-event claude" {
			t.Fatalf("%s = %+v", name, entry)
		}
	}
	plain, _ := SettingsJSON("mewla agent-event claude")
	if strings.Contains(string(plain), `"args"`) {
		t.Fatalf("a command line hook carries args: %s", plain)
	}
}

// routedClaudeCommand is the shape every routed Claude launch has (Brain's
// Workers and app Sessions alike): the route env, permission mode and bypass
// acknowledgement as one inline --settings JSON, then the agent tools.
const routedClaudeCommand = `claude --model claude-opus-5-6 --effort high --permission-mode bypassPermissions --resume 68197d1b-d079-4cd2-9c44-c93a18189b6e --settings '{"env":{"ANTHROPIC_API_KEY":"sk-ant-mewla-loopback-placeholder-not-a-secret","ANTHROPIC_AUTH_TOKEN":"mewla-loopback-placeholder-not-a-secret","ANTHROPIC_BASE_URL":"http://127.0.0.1:42403/r/rt_61e64bed36c8d219a55593755f497abb"},"permissions":{"defaultMode":"bypassPermissions"},"skipDangerousModePermissionPrompt":true}' --mcp-config '{"mcpServers":{}}'`

// A routed launch got no hooks: its inline --settings made PrepareLaunch leave
// the hook file off, and Claude reads only one --settings anyway. Every Brain
// Worker ran without SessionStart binding, hook events or hook approvals
// (2026-11-13). The hooks now go into that one JSON.
func TestPrepareLaunchMergesTheHooksIntoARoutedLaunchSettings(t *testing.T) {
	a := Adapter{SettingsPath: "/state/agent-events/claude-settings.json", Hook: Hook{Command: `'/bin/mewla' agent-event -state-dir /state claude`}}
	launched, err := a.PrepareLaunch(routedClaudeCommand)
	if err != nil {
		t.Fatal(err)
	}
	fields, ok := shellquote.Fields(launched.Command)
	if !ok {
		t.Fatalf("unparseable launch: %q", launched.Command)
	}
	var settings []string
	for i, field := range fields {
		if field == "--settings" && i+1 < len(fields) {
			settings = append(settings, fields[i+1])
		}
	}
	if len(settings) != 1 {
		t.Fatalf("want exactly one --settings, got %d in %q", len(settings), launched.Command)
	}
	var parsed struct {
		Env         map[string]string          `json:"env"`
		Permissions map[string]string          `json:"permissions"`
		Skip        bool                       `json:"skipDangerousModePermissionPrompt"`
		Hooks       map[string]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(settings[0]), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Env["ANTHROPIC_BASE_URL"] != "http://127.0.0.1:42403/r/rt_61e64bed36c8d219a55593755f497abb" ||
		parsed.Env["ANTHROPIC_AUTH_TOKEN"] != "mewla-loopback-placeholder-not-a-secret" ||
		parsed.Permissions["defaultMode"] != "bypassPermissions" || !parsed.Skip {
		t.Fatalf("route settings changed: %+v", parsed)
	}
	for _, name := range HookEvents {
		if !strings.Contains(string(parsed.Hooks[name]), "agent-event -state-dir /state claude") {
			t.Fatalf("hook %s missing from %s", name, settings[0])
		}
	}
	// Every other argument is kept as written.
	if !strings.HasPrefix(launched.Command, "claude --model claude-opus-5-6 --effort high --permission-mode bypassPermissions --resume 68197d1b-d079-4cd2-9c44-c93a18189b6e --settings ") ||
		!strings.HasSuffix(launched.Command, ` --mcp-config '{"mcpServers":{}}'`) {
		t.Fatalf("other arguments changed: %q", launched.Command)
	}
	// Preparing it again changes nothing (a relaunch of a saved command).
	again, err := a.PrepareLaunch(launched.Command)
	if err != nil || again.Command != launched.Command {
		t.Fatalf("second prepare changed the launch:\n%q\n%q", launched.Command, again.Command)
	}
}

func TestPrepareLaunchLeavesSettingsThatChoseTheirOwnHooksAlone(t *testing.T) {
	a := Adapter{SettingsPath: "/s.json", Hook: Hook{Command: "/bin/mewla agent-event claude"}}
	for _, command := range []string{
		`claude --resume x --settings /mine.json`,
		`claude --resume x --settings '{"hooks":{}}'`,
		`claude --resume x --settings '{"disableAllHooks":true}'`,
		`claude --resume x --settings '{"env":{}}' --settings '{"env":{}}'`,
	} {
		launched, err := a.PrepareLaunch(command)
		if err != nil || launched.Command != command {
			t.Fatalf("%q became %q (%v)", command, launched.Command, err)
		}
	}
	// --settings=<json> is merged like the spaced form.
	launched, _ := a.PrepareLaunch(`claude --resume x '--settings={"env":{"A":"b"}}'`)
	if !strings.Contains(launched.Command, `--settings={"env":{"A":"b"},"hooks":`) {
		t.Fatalf("--settings= form not merged: %q", launched.Command)
	}
}

// Brain's host gets the two hooks of a turn and the permission one, in the
// --settings Claude reads: the last, as a routed host's launch has two.
func TestWithTurnHooksAddsThoseThreeAlone(t *testing.T) {
	hook := Hook{Command: "/bin/mewla agent-event -state-dir /state brain"}
	read := func(command string) (last map[string]any, options []settingsOption) {
		t.Helper()
		options = inlineSettings(command)
		if len(options) == 0 || json.Unmarshal([]byte(options[len(options)-1].value), &last) != nil {
			t.Fatalf("no inline settings: %s", command)
		}
		return last, options
	}
	for _, command := range []string{
		`env PATH='/opt/mewla':$PATH claude --add-dir /brain`,
		`claude --settings '{"skipDangerousModePermissionPrompt":true}' --add-dir /brain`,
		`claude --settings '{"a":1}' --session-id s --settings '{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:1"}}'`,
		`claude --settings='{"a":1}'`,
	} {
		got := WithTurnHooks(command, hook)
		settings, options := read(got)
		hooks, _ := settings["hooks"].(map[string]any)
		if len(hooks) != 3 || hooks["UserPromptSubmit"] == nil || hooks["Stop"] == nil || hooks["PermissionRequest"] == nil || !strings.Contains(options[len(options)-1].value, hook.Command) {
			t.Errorf("%s\n-> %s", command, got)
		}
		if before := inlineSettings(command); len(before) > 1 && (options[0].value != before[0].value || settings["env"] == nil) {
			t.Errorf("other settings changed: %s", got)
		}
	}
	for _, command := range []string{
		`claude --settings /home/ana/own.json`,
		`claude --settings '{"hooks":{"Stop":[]}}'`,
		`claude --settings '{"disableAllHooks":true}'`,
	} {
		if got := WithTurnHooks(command, hook); got != command {
			t.Errorf("the person's settings changed: %s", got)
		}
	}
}

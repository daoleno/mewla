package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/shellquote"
	"github.com/daoleno/mewla/daemon/work"
)

// Provider is the executor provider this adapter serves.
const Provider = "claude"

// Adapter follows a Claude Worker through the hooks in SettingsPath.
type Adapter struct {
	// SettingsPath is the hook file passed to each launch with --settings.
	SettingsPath string
	// Hook is what that file runs. A launch that already carries inline
	// --settings JSON (a routed Session's env) gets the same hooks merged into
	// it: Claude reads only one --settings.
	Hook Hook
}

// Descriptor declares Claude's capabilities at the levels the hooks give.
// Sending input and interrupting have no supported typed interface for the
// interactive TUI, so they stay keystrokes; the hook still proves delivery.
func (Adapter) Descriptor() agentevents.Descriptor {
	return agentevents.Descriptor{
		Provider: Provider,
		Capabilities: map[agentevents.Capability]agentevents.Level{
			agentevents.CapBinding:   agentevents.LevelStructured,
			agentevents.CapEvents:    agentevents.LevelHook,
			agentevents.CapSend:      agentevents.LevelKeystroke,
			agentevents.CapApprove:   agentevents.LevelHook,
			agentevents.CapInterrupt: agentevents.LevelKeystroke,
			// Its interrupt leaves Bash run_in_background shells running:
			// Mewla ends the turn's own (TurnCommand).
			agentevents.CapStopCommands: agentevents.LevelProcess,
		},
	}
}

// PrepareLaunch gives a fresh launch its own session id, so its conversation
// is known from the first moment, and the hooks. A command that already names
// or continues a session keeps it. Claude reads only one --settings, so a
// command whose --settings is inline JSON (the route env and permission mode
// Mewla gives every routed Session) gets the hooks merged into that JSON; one
// that names its own settings file, or whose JSON brings its own hooks or
// turns hooks off, is left as it is, so the user's choice stands and that
// Worker is followed by the fallback.
func (a Adapter) PrepareLaunch(command string) (agentevents.Launch, error) {
	command, err := work.EnsureClaudeSessionLaunchCommand(command)
	if err != nil {
		return agentevents.Launch{}, err
	}
	if a.SettingsPath == "" {
		return agentevents.Launch{Command: command}, nil
	}
	if !hasSettingsFlag(command) {
		return agentevents.Launch{Command: strings.TrimSpace(command) + " --settings " + shellquote.Word(a.SettingsPath)}, nil
	}
	if merged, ok := a.withInlineHooks(command); ok {
		return agentevents.Launch{Command: merged}, nil
	}
	return agentevents.Launch{Command: command}, nil
}

// TellsEveryTurn says whether a launch of command carries Mewla's hooks, whose
// prompt hook tells Claude the note (UI cards) with every message.
func (a Adapter) TellsEveryTurn(command string) bool {
	command, err := work.EnsureClaudeSessionLaunchCommand(command)
	if err != nil || a.SettingsPath == "" {
		return false
	}
	if !hasSettingsFlag(command) {
		return true
	}
	_, ok := a.withInlineHooks(command)
	return ok
}

func hasSettingsFlag(command string) bool {
	fields, ok := shellquote.Fields(command)
	if !ok {
		fields = strings.Fields(command)
	}
	for _, field := range fields {
		if field == "--settings" || strings.HasPrefix(field, "--settings=") {
			return true
		}
	}
	return false
}

// withInlineHooks merges the hooks into the command's one inline --settings
// JSON object, keeping every other byte of the command as written.
func (a Adapter) withInlineHooks(command string) (string, bool) {
	if a.Hook.Command == "" {
		return "", false
	}
	file, err := HookSettingsJSON(a.Hook)
	if err != nil {
		return "", false
	}
	settings := inlineSettings(command)
	if len(settings) != 1 {
		// Of two, which one Claude keeps is not ours to guess.
		return "", false
	}
	return mergeInlineSettings(command, settings[0], file)
}

// WithTurnHooks gives a launch one hook alone, run with every prompt, where what
// it prints (PromptContext) Claude reads with that prompt, at the end of every
// turn, where it may send the turn back (SendTurnBack), and at a permission
// prompt, which it may answer (Decision, DenyPrompt). It is for Brain's host,
// which is followed from its transcript and carries none of the other hooks. Of
// several --settings Claude reads the last, so that one gets it (a routed host
// has two). A launch whose settings are a file, bring hooks of their own or
// turn hooks off is left as it is.
func WithTurnHooks(command string, hook Hook) string {
	entry := map[string]any{"type": "command", "command": hook.Command, "timeout": 10}
	if hook.Args != nil {
		entry["args"] = hook.Args
	}
	file, err := json.Marshal(map[string]any{"hooks": map[string]any{
		"UserPromptSubmit":  []any{map[string]any{"hooks": []any{entry}}},
		"Stop":              []any{map[string]any{"hooks": []any{entry}}},
		"PermissionRequest": []any{map[string]any{"hooks": []any{entry}}},
	}})
	if err != nil || hook.Command == "" {
		return command
	}
	settings := inlineSettings(command)
	if len(settings) == 0 {
		return strings.TrimSpace(command) + " --settings " + shellquote.Word(string(file))
	}
	if merged, ok := mergeInlineSettings(command, settings[len(settings)-1], file); ok {
		return merged
	}
	return command
}

// settingsOption is one --settings of a command: the field its value is in,
// what stands before the value there, and the value.
type settingsOption struct {
	field         int
	prefix, value string
}

func inlineSettings(command string) []settingsOption {
	fields, ok := shellquote.Fields(command)
	if !ok {
		return nil
	}
	var out []settingsOption
	for i := 1; i < len(fields) && fields[i] != "--"; i++ {
		if fields[i] == "--settings" && i+1 < len(fields) {
			i++
			out = append(out, settingsOption{field: i, value: fields[i]})
		} else if value, found := strings.CutPrefix(fields[i], "--settings="); found {
			out = append(out, settingsOption{field: i, prefix: "--settings=", value: value})
		}
	}
	return out
}

// mergeInlineSettings adds file, a settings JSON with hooks, to one inline
// --settings of command; what that one sets itself stays.
func mergeInlineSettings(command string, option settingsOption, file []byte) (string, bool) {
	var settings map[string]json.RawMessage
	if !strings.HasPrefix(strings.TrimSpace(option.value), "{") || json.Unmarshal([]byte(option.value), &settings) != nil || settings == nil {
		return "", false
	}
	if _, own := settings["hooks"]; own {
		return "", false
	}
	if _, off := settings["disableAllHooks"]; off {
		return "", false
	}
	var hooked map[string]json.RawMessage
	if json.Unmarshal(file, &hooked) != nil {
		return "", false
	}
	for key, value := range hooked {
		if _, set := settings[key]; !set {
			settings[key] = value
		}
	}
	merged, err := json.Marshal(settings)
	if err != nil {
		return "", false
	}
	return shellquote.ReplaceFields(command, map[int]string{option.field: option.prefix + string(merged)})
}

// Hook is what Claude runs for each hook (it receives the payload on stdin):
// a shell command line, or with Args a program run directly with those
// arguments and no shell (Claude's exec form). Windows uses the exec form:
// there Claude runs a command line in PowerShell, or Git Bash when installed,
// and no one quoting reads the same in both.
type Hook struct {
	Command string
	Args    []string
}

// SettingsJSON is the hook file for hookCommand, a shell command line.
func SettingsJSON(hookCommand string) ([]byte, error) {
	return HookSettingsJSON(Hook{Command: hookCommand})
}

// HookSettingsJSON is the hook file for hook. PermissionRequest may wait on
// Brain or a person, so it gets the longest timeout Claude allows by default.
// The file also acknowledges Claude's one-time bypass-mode warning, which
// every Mewla-launched Claude starts in, so a first Worker on a fresh install
// is never left at that dialog.
func HookSettingsJSON(hook Hook) ([]byte, error) {
	hooks := map[string]any{}
	for _, name := range HookEvents {
		entry := map[string]any{"type": "command", "command": hook.Command}
		if hook.Args != nil {
			entry["args"] = hook.Args
		}
		if name == "PermissionRequest" {
			entry["timeout"] = 600
		} else {
			entry["timeout"] = 10
		}
		hooks[name] = []any{map[string]any{"hooks": []any{entry}}}
	}
	return json.MarshalIndent(map[string]any{"hooks": hooks, "skipDangerousModePermissionPrompt": true}, "", "  ")
}

// WriteSettings writes the hook file for a shell command line.
func WriteSettings(path, hookCommand string) error {
	return WriteHookSettings(path, Hook{Command: hookCommand})
}

// WriteHookSettings writes the hook file when its content changed, so
// concurrent launches never see a half-written file.
func WriteHookSettings(path string, hook Hook) error {
	want, err := HookSettingsJSON(hook)
	if err != nil {
		return err
	}
	if have, err := os.ReadFile(path); err == nil && string(have) == string(want) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".claude-settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(want); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

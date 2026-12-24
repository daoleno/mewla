package watcher

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/daoleno/mewla/daemon/platform"
	"github.com/daoleno/mewla/daemon/shellquote"
)

// An `ask` rule in Claude Code's settings is a person's or an organisation's own
// wish to be asked, and Claude keeps it in bypass mode too. Mewla answers no
// prompt such a rule may have raised. The hook is not told why Claude asks, so
// this reads the rules that apply to the Session and takes them generously:
// wherever it cannot tell, the prompt is left alone.

// claudeAnyRule stands for settings that may hold rules and cannot be read.
const claudeAnyRule = "*"

// ClaudeRulesOf says which settings apply to a Claude Code Session.
type ClaudeRulesOf struct {
	// Command is the Session's launch command, Args its process's command line
	// ("" when it cannot be read).
	Command, Args string
	// Dirs are its project and working directories.
	Dirs []string
	// ConfigDir is its CLAUDE_CONFIG_DIR, "" when not known.
	ConfigDir string
}

var (
	// claudeManagedPreferences is where macOS keeps configuration profiles.
	claudeManagedPreferences = "/Library/Managed Preferences"
	// An ask list with something in it, in settings that are not parsed.
	claudeAskText = regexp.MustCompile(`"ask"\s*:\s*\[\s*"`)
)

// ClaudeAskRules are the permissions.ask rules of the settings that apply to a
// Session: managed, --settings, the project's and the user's.
func ClaudeAskRules(of ClaudeRulesOf) []string {
	var rules []string
	files := claudeManagedSettingsFiles()
	for _, dir := range of.Dirs {
		files = append(files, claudeProjectSettingsFiles(dir)...)
	}
	inline, _ := parseClaudeCommand(of.Command)
	config := cmp.Or(of.ConfigDir, inline["CLAUDE_CONFIG_DIR"], os.Getenv("CLAUDE_CONFIG_DIR"))
	if config == "" {
		if home, err := os.UserHomeDir(); err == nil {
			config = filepath.Join(home, ".claude")
		}
	}
	if config != "" {
		// remote-settings.json is the cache of what an organisation's admin
		// console set.
		files = append(files, filepath.Join(config, "settings.json"), filepath.Join(config, "remote-settings.json"))
	}
	for _, value := range claudeSettingsArguments(of.Command) {
		if !strings.HasPrefix(value, "{") && !filepath.IsAbs(value) && len(of.Dirs) > 0 {
			value = filepath.Join(of.Dirs[0], value)
		}
		files = append(files, value)
	}
	for _, source := range files {
		rules = append(rules, claudeAskRulesIn(source)...)
	}
	// A process started by hand may carry --settings its command does not say,
	// and its command line cannot be taken apart again.
	if claudeAskText.MatchString(of.Args) || claudeProfileAsks() {
		rules = append(rules, claudeAnyRule)
	}
	return rules
}

// claudeSettingsArguments are all the --settings of a command. Claude Code keeps
// the last; reading each only asks more.
func claudeSettingsArguments(command string) []string {
	fields, ok := shellquote.Fields(command)
	if !ok {
		fields = strings.Fields(command)
	}
	var out []string
	for i := 0; i < len(fields); i++ {
		if fields[i] == "--settings" && i+1 < len(fields) {
			i++
			out = append(out, fields[i])
		} else if value, found := strings.CutPrefix(fields[i], "--settings="); found {
			out = append(out, value)
		}
	}
	return out
}

// claudeAskRulesIn reads the ask rules of one settings source, a file or inline
// JSON.
func claudeAskRulesIn(source string) []string {
	source = strings.TrimSpace(source)
	if source == "" {
		return nil
	}
	raw := []byte(source)
	if !strings.HasPrefix(source, "{") {
		data, err := os.ReadFile(source)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return []string{claudeAnyRule}
		}
		raw = data
	}
	var parsed struct {
		Permissions struct {
			Ask []string `json:"ask"`
		} `json:"permissions"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		if claudeAskText.Match(raw) {
			return []string{claudeAnyRule}
		}
		return nil
	}
	return parsed.Permissions.Ask
}

// claudeProfileAsks reports an organisation's policy that may hold ask rules
// where it is not a settings file: a macOS profile (a binary plist) or the
// Windows registry.
func claudeProfileAsks() bool {
	const name = "com.anthropic.claudecode.plist"
	paths := []string{filepath.Join(claudeManagedPreferences, name)}
	users, _ := filepath.Glob(filepath.Join(claudeManagedPreferences, "*", name))
	for _, profile := range append(paths, users...) {
		data, err := os.ReadFile(profile)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || bytes.Contains(data, []byte("ask")) {
			return true
		}
	}
	if runtime.GOOS != "windows" {
		return false
	}
	for _, key := range []string{`HKLM\SOFTWARE\Policies\ClaudeCode`, `HKCU\SOFTWARE\Policies\ClaudeCode`} {
		out, err := platform.WithoutConsoleWindow(exec.Command("reg", "query", key, "/v", "Settings")).Output()
		if err == nil && claudeAskText.Match(out) {
			return true
		}
	}
	return false
}

// ClaudeRulesMayCover reports whether one of the rules may be why Claude asks
// about a call of tool. command is a Bash call's whole command, "" when it is
// not known whole: then a rule for the tool is enough.
func ClaudeRulesMayCover(rules []string, tool, command string) bool {
	return slices.ContainsFunc(rules, func(rule string) bool { return claudeRuleMayCover(rule, tool, command) })
}

var (
	claudeEditTools = []string{"Edit", "Write", "MultiEdit", "NotebookEdit"}
	claudeReadTools = []string{"Read", "Grep", "Glob", "LS", "NotebookRead"}
)

func claudeRuleMayCover(rule, tool, command string) bool {
	name, specifier, _ := strings.Cut(strings.TrimSpace(rule), "(")
	name = strings.TrimSpace(name)
	specifier = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(specifier), ")"))
	// Monitor runs a shell command, under Bash's rules.
	shell := tool == "Bash" || tool == "Monitor"
	named, _ := path.Match(name, tool)
	named = named || tool == "Monitor" && name == "Bash" ||
		strings.HasPrefix(name, "mcp__") && strings.HasPrefix(tool, name+"__") ||
		slices.Contains(claudeEditTools, name) && slices.Contains(claudeEditTools, tool) ||
		name == "Read" && slices.Contains(claudeReadTools, tool)
	// A rule about files also covers what a shell command reads and writes.
	files := !named && shell && (name == "Read" || slices.Contains(claudeEditTools, name))
	if !named && !files {
		return false
	}
	if !shell || command == "" {
		return true
	}
	// Whatever Claude's matching makes of a pattern, the command it matches
	// holds the pattern's plain words.
	specifier = strings.TrimSuffix(specifier, ":*")
	words := strings.FieldsFunc(unquoted(specifier), func(r rune) bool {
		return r == '*' || r == ' ' || r == '\t' || r == '\n' || files && r == '/'
	})
	plain := unquoted(command)
	for _, word := range words {
		if files && (word == "." || word == ".." || word == "~") {
			continue
		}
		if !strings.Contains(plain, word) {
			return false
		}
	}
	return true
}

// unquoted is a command without its quoting, so `git "push"` reads as git push.
func unquoted(text string) string {
	return strings.NewReplacer("\\\n", "", `"`, "", "'", "", `\`, "").Replace(text)
}

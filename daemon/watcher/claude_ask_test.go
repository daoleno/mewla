package watcher

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestAskRulesAreReadFromEverySettingsThatApplies(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	managed, profiles := claudeManagedSettingsDir, claudeManagedPreferences
	claudeManagedSettingsDir, claudeManagedPreferences = filepath.Join(home, "managed"), filepath.Join(home, "profiles")
	t.Cleanup(func() { claudeManagedSettingsDir, claudeManagedPreferences = managed, profiles })

	project := filepath.Join(home, "repo")
	worktree := filepath.Join(home, "tree")
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rule := func(name string) string { return `{"permissions":{"ask":["Bash(` + name + `:*)"]}}` }
	write(filepath.Join(home, "managed", "managed-settings.json"), rule("managed"))
	write(filepath.Join(home, "managed", "managed-settings.d", "10.json"), rule("dropin"))
	write(filepath.Join(home, ".claude", "settings.json"), rule("user"))
	write(filepath.Join(home, ".claude", "remote-settings.json"), rule("console"))
	write(filepath.Join(project, ".claude", "settings.json"), rule("shared"))
	write(filepath.Join(project, ".claude", "settings.local.json"), rule("local"))
	write(filepath.Join(project, ".git", "HEAD"), "ref: x\n")
	write(filepath.Join(worktree, ".git"), "gitdir: "+filepath.Join(project, ".git", "worktrees", "tree")+"\n")
	write(filepath.Join(project, "flag.json"), rule("file"))

	got := ClaudeAskRules(ClaudeRulesOf{
		Command: `claude --settings '` + rule("inline") + `' --settings=` + filepath.Join(project, "flag.json"),
		Dirs:    []string{worktree, project},
	})
	for _, name := range []string{"managed", "dropin", "user", "console", "shared", "local", "inline", "file"} {
		if !slices.Contains(got, "Bash("+name+":*)") {
			t.Errorf("%s is missing from %q", name, got)
		}
	}

	// A config directory of its own replaces ~/.claude.
	other := filepath.Join(home, "other")
	write(filepath.Join(other, "settings.json"), rule("other"))
	for _, of := range []ClaudeRulesOf{{ConfigDir: other}, {Command: "env CLAUDE_CONFIG_DIR=" + other + " claude"}} {
		got := ClaudeAskRules(of)
		if !slices.Contains(got, "Bash(other:*)") || slices.Contains(got, "Bash(user:*)") {
			t.Errorf("%+v: %q", of, got)
		}
	}
}

func TestRulesThatCannotBeReadStandForAnyRule(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	managed, profiles := claudeManagedSettingsDir, claudeManagedPreferences
	claudeManagedSettingsDir, claudeManagedPreferences = "", filepath.Join(home, "profiles")
	t.Cleanup(func() { claudeManagedSettingsDir, claudeManagedPreferences = managed, profiles })

	if got := ClaudeAskRules(ClaudeRulesOf{Command: "claude", Args: `claude --settings {"permissions":{"ask":[]}}`}); len(got) != 0 {
		t.Fatalf("no rules anywhere: %q", got)
	}
	if got := ClaudeAskRules(ClaudeRulesOf{Args: `claude --settings {"permissions":{"ask": ["Bash"]}}`}); !slices.Equal(got, []string{claudeAnyRule}) {
		t.Fatalf("a process that carries rules: %q", got)
	}
	profile := filepath.Join(home, "profiles", "ana", "com.anthropic.claudecode.plist")
	if err := os.MkdirAll(filepath.Dir(profile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(profile, []byte("bplist00 permissions ask Bash"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ClaudeAskRules(ClaudeRulesOf{}); !slices.Equal(got, []string{claudeAnyRule}) {
		t.Fatalf("a macOS profile: %q", got)
	}
}

func TestWhichAskRulesMayCoverACall(t *testing.T) {
	for _, c := range []struct {
		rule, tool, command string
		covers              bool
	}{
		{"Bash", "Bash", "rm -rf x", true},
		{"Bash(*)", "Bash", "ls", true},
		{"*", "Bash", "ls", true},
		{"Bash(git push:*)", "Bash", `cd /x && git "push" origin`, true},
		{"Bash(git push *)", "Bash", "echo a; timeout 5 git push", true},
		{"Bash(git push:*)", "Bash", `rm -rf "$D"/*`, false},
		{"Bash(rm *)", "Bash", `rm -rf "$D"/*`, true},
		{"Bash(npm run test*)", "Bash", "npm run test:ui", true},
		{"Bash(* --force)", "Bash", "git push --force", true},
		{"Bash(* --force)", "Bash", "git push", false},
		{"Bash(git push:*)", "Bash", "", true},
		{"Read(./.env)", "Bash", "cat .env", true},
		{"Read(./secrets/**)", "Bash", "cd secrets && cat key", true},
		{"Edit(src/**)", "Bash", "rm -rf /tmp/x", false},
		{"Edit(src/**)", "Write", "", true},
		{"Read(./.env)", "Grep", "", true},
		{"Read", "Edit", "", false},
		{"WebFetch(domain:example.com)", "WebFetch", "", true},
		{"WebFetch", "Bash", "curl example.com", false},
		{"mcp__github", "mcp__github__create_issue", "", true},
		{"mcp__github__*", "mcp__github__create_issue", "", true},
		{"mcp__git", "mcp__github__create_issue", "", false},
		{"Bash(rm:*)", "Edit", "", false},
		{"Bash(git push:*)", "Monitor", "git push", true},
		{"Bash(git push:*)", "Monitor", "tail -f log", false},
	} {
		if got := ClaudeRulesMayCover([]string{c.rule}, c.tool, c.command); got != c.covers {
			t.Errorf("%s on %s %q: %v", c.rule, c.tool, c.command, got)
		}
	}
}

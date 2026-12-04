package skills

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func bundledActions(results []BundledResult) map[string]string {
	out := map[string]string{}
	for _, r := range results {
		if r.Err != nil {
			out[string(r.Agent)+"/"+r.Skill] = "error: " + r.Err.Error()
			continue
		}
		out[string(r.Agent)+"/"+r.Skill] = r.Action
	}
	return out
}

func TestInstallBundledOnlyIntoPresentAgentsAndRespectsThePerson(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, ".mewla")
	for _, dir := range []string{".claude", ".codex", filepath.Join(".pi", "agent")} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	env := func(string) string { return "" }
	options := BundledOptions{Home: home, Env: env, StateDir: state, Mewla: "/opt/mewla/bin/mewla"}

	got := bundledActions(InstallBundled(options))
	want := map[string]string{"codex/repo-map": "installed", "claude-code/repo-map": "installed", "pi/repo-map": "installed"}
	if len(got) != len(want) {
		t.Fatalf("results = %v, want %v", got, want)
	}
	for key, action := range want {
		if got[key] != action {
			t.Fatalf("%s = %q, want %q (all: %v)", key, got[key], action, got)
		}
	}
	skill := filepath.Join(home, ".claude", "skills", "repo-map", "SKILL.md")
	content, err := os.ReadFile(skill)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(content), bundledMewlaToken) || !strings.Contains(string(content), "/opt/mewla/bin/mewla repo-map scan") {
		t.Fatalf("SKILL.md does not name this Mewla:\n%s", content[:400])
	}
	if _, err := os.Stat(filepath.Join(home, ".grok", "skills")); !os.IsNotExist(err) {
		t.Fatalf("installed for an agent this home does not have: %v", err)
	}
	if info, err := os.Stat(filepath.Dir(skill)); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o755 {
		t.Fatalf("Skill folder mode = %v, %v; want 0755", info.Mode(), err)
	}
	entries, _ := os.ReadDir(filepath.Join(home, ".claude", "skills"))
	if len(entries) != 1 {
		t.Fatalf("staging left behind: %v", entries)
	}

	// The inventory finds it as an ordinary global Skill.
	inventory, err := DiscoverInventory(InventoryOptions{Home: home, StateDir: state, CodexHome: filepath.Join(home, ".codex"), ClaudeHome: filepath.Join(home, ".claude"), Env: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, s := range inventory.Skills {
		if s.Name == "repo-map" {
			found++
		}
	}
	if found != 3 {
		t.Fatalf("inventory has %d repo-map copies, want 3", found)
	}

	again := bundledActions(InstallBundled(options))
	if again["claude-code/repo-map"] != "current" {
		t.Fatalf("second run = %v, want current", again)
	}

	// A new Mewla path is an update of Mewla's own copy.
	options.Mewla = "mewla"
	updated := bundledActions(InstallBundled(options))
	if updated["claude-code/repo-map"] != "updated" {
		t.Fatalf("after a new command = %v, want updated", updated)
	}
	content, _ = os.ReadFile(skill)
	if !strings.Contains(string(content), "`mewla repo-map`") {
		t.Fatalf("update did not land:\n%s", content[:400])
	}

	// The person edits Codex's copy and removes Pi's: both stay that way.
	codexSkill := filepath.Join(home, ".codex", "skills", "repo-map", "SKILL.md")
	if err := os.WriteFile(codexSkill, []byte("my own notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(home, ".pi", "agent", "skills", "repo-map")); err != nil {
		t.Fatal(err)
	}
	options.Mewla = "/usr/local/bin/mewla"
	last := bundledActions(InstallBundled(options))
	if last["codex/repo-map"] != "kept" || last["pi/repo-map"] != "removed" || last["claude-code/repo-map"] != "updated" {
		t.Fatalf("after the person's changes = %v", last)
	}
	if content, _ := os.ReadFile(codexSkill); string(content) != "my own notes\n" {
		t.Fatalf("the person's edit was overwritten: %q", content)
	}
	if _, err := os.Stat(filepath.Join(home, ".pi", "agent", "skills", "repo-map")); !os.IsNotExist(err) {
		t.Fatal("a removed Skill was put back")
	}
}

func TestInstallBundledNeverTouchesThePersonsOwnSkillOfTheSameName(t *testing.T) {
	home := t.TempDir()
	own := filepath.Join(home, ".claude", "skills", "repo-map")
	if err := os.MkdirAll(own, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(own, "SKILL.md"), []byte("---\nname: repo-map\n---\nmine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	results := bundledActions(InstallBundled(BundledOptions{Home: home, Env: func(string) string { return "" }, StateDir: filepath.Join(home, ".mewla"), Mewla: "mewla"}))
	if results["claude-code/repo-map"] != "kept" {
		t.Fatalf("results = %v, want kept", results)
	}
	if content, _ := os.ReadFile(filepath.Join(own, "SKILL.md")); !strings.Contains(string(content), "mine") {
		t.Fatalf("own Skill changed: %q", content)
	}
}

func TestMewlaCommandQuotesAPathWithSpaces(t *testing.T) {
	got := MewlaCommand("/Applications/Mewla Dev.app/Contents/MacOS/mewla")
	if filepath.Separator == '/' && got != "'/Applications/Mewla Dev.app/Contents/MacOS/mewla'" {
		t.Fatalf("MewlaCommand = %q", got)
	}
}

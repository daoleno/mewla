package skills

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func findCopy(t *testing.T, inventory Inventory, name, root string) InstalledSkill {
	t.Helper()
	for _, copy := range inventory.Skills {
		if copy.Name == name && (root == "" || copy.RootPath == root) {
			return copy
		}
	}
	t.Fatalf("copy %q at %q not found: %+v", name, root, inventory.Skills)
	return InstalledSkill{}
}

func TestEverySupportedAgentGlobalRootIsDiscoveredAndDeletable(t *testing.T) {
	f := newFixture(t)
	for _, agent := range supportedAgents {
		name := strings.ReplaceAll(string(agent), "-", "_") + "_global"
		root := f.agentGlobalDir(agent)
		path := f.writeSkill(root, name, "global")
		inventory, err := DiscoverInventory(f.options(""))
		if err != nil {
			t.Fatal(err)
		}
		copy := findCopy(t, inventory, name, path)
		if !copy.Capability.CanDelete || !slices.Contains(copy.Agents, agent) || copy.AllowedRoot != root || copy.Scope != ScopeGlobal {
			t.Fatalf("%s global root contract = %+v", agent, copy)
		}
	}
}

func TestEverySupportedAgentProjectRootIsDiscovered(t *testing.T) {
	f := newFixture(t)
	for _, agent := range supportedAgents {
		name := strings.ReplaceAll(string(agent), "-", "_") + "_project"
		root := f.agentProjectDir(agent, f.Project)
		path := f.writeSkill(root, name, "project")
		inventory, err := DiscoverInventory(f.options(f.Project))
		if err != nil {
			t.Fatal(err)
		}
		copy := findCopy(t, inventory, name, path)
		if !copy.Capability.CanDelete || !slices.Contains(copy.Agents, agent) || copy.Scope != ScopeProject {
			t.Fatalf("%s project root contract = %+v", agent, copy)
		}
	}
}

func TestSharedRootIsOneCopyAvailableToCodexAndPi(t *testing.T) {
	f := newFixture(t)
	root := filepath.Join(f.Home, ".agents", "skills")
	path := f.writeSkill(root, "shared", "shared")
	inventory, err := DiscoverInventory(f.options(""))
	if err != nil {
		t.Fatal(err)
	}
	copy := findCopy(t, inventory, "shared", path)
	if len(copy.Agents) != 2 || copy.Agents[0] != AgentCodex || copy.Agents[1] != AgentPi {
		t.Fatalf("shared Agents = %v", copy.Agents)
	}
	count := 0
	for _, current := range inventory.Skills {
		if current.Name == "shared" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("shared physical entry emitted %d copies", count)
	}
}

func TestDuplicateNamesRemainSeparatePhysicalCopies(t *testing.T) {
	f := newFixture(t)
	codex := f.writeSkill(f.agentGlobalDir(AgentCodex), "same", "codex")
	pi := f.writeSkill(f.agentGlobalDir(AgentPi), "same", "pi")
	inventory, err := DiscoverInventory(f.options(""))
	if err != nil {
		t.Fatal(err)
	}
	a := findCopy(t, inventory, "same", codex)
	b := findCopy(t, inventory, "same", pi)
	if a.ID == b.ID || a.AllowedRoot == b.AllowedRoot {
		t.Fatalf("copies did not retain exact identity: %+v / %+v", a, b)
	}
}

func TestBuiltinAndPluginSkillsAreReadableButNotDeletable(t *testing.T) {
	f := newFixture(t)
	builtin := f.writeSkill(filepath.Join(f.Home, ".codex", "skills", ".system"), "builtin", "builtin")
	plugin := f.writeSkill(filepath.Join(f.Home, ".codex", "plugins", "cache", "market", "demo", "1", "skills"), "hosted", "plugin")
	inventory, err := DiscoverInventory(f.options(""))
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []struct{ name, path, provider string }{
		{"builtin", builtin, "Codex"}, {"hosted", plugin, "plugin"},
	} {
		copy := findCopy(t, inventory, expected.name, expected.path)
		if copy.Capability.CanDelete || !strings.Contains(copy.Capability.Reason, expected.provider) || strings.TrimSpace(copy.Location) == "" {
			t.Fatalf("readonly capability = %+v", copy)
		}
	}
}

func TestLegacyManagedStoreIsAnOrdinaryDiscoverableRoot(t *testing.T) {
	f := newFixture(t)
	root := filepath.Join(f.StateDir, "skills", "store")
	path := f.writeSkill(root, "legacy", "legacy")
	inventory, err := DiscoverInventory(f.options(""))
	if err != nil {
		t.Fatal(err)
	}
	copy := findCopy(t, inventory, "legacy", path)
	if !copy.Capability.CanDelete || copy.AllowedRoot != root || copy.Location != "Local Skills storage" || len(copy.Agents) != 0 {
		t.Fatalf("legacy store copy = %+v", copy)
	}
}

func TestDirectoryMetadataMismatchDisablesDelete(t *testing.T) {
	f := newFixture(t)
	root := f.agentGlobalDir(AgentClaudeCode)
	path := filepath.Join(root, "directory-name")
	writeTestSkill(t, path, "different-name", "mismatch")
	inventory, err := DiscoverInventory(f.options(""))
	if err != nil {
		t.Fatal(err)
	}
	copy := findCopy(t, inventory, "directory-name", path)
	if copy.Capability.CanDelete || !strings.Contains(copy.Capability.Reason, "metadata") {
		t.Fatalf("mismatch capability = %+v", copy.Capability)
	}
}

func TestSymlinkEntriesKeepDistinctEntryIdentity(t *testing.T) {
	f := newFixture(t)
	target := f.writeSkill(filepath.Join(f.Home, "source"), "linked", "target")
	for _, root := range []string{f.agentGlobalDir(AgentCodex), f.agentGlobalDir(AgentPi)} {
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(root, "linked")); err != nil {
			t.Fatal(err)
		}
	}
	inventory, err := DiscoverInventory(f.options(""))
	if err != nil {
		t.Fatal(err)
	}
	a := findCopy(t, inventory, "linked", filepath.Join(f.agentGlobalDir(AgentCodex), "linked"))
	b := findCopy(t, inventory, "linked", filepath.Join(f.agentGlobalDir(AgentPi), "linked"))
	if a.ID == b.ID || a.CanonicalPath != target || b.CanonicalPath != target {
		t.Fatalf("symlink identities = %+v / %+v", a, b)
	}
}

func TestIncompleteInventoryDisablesAllDeleteAuthority(t *testing.T) {
	f := newFixture(t)
	f.writeSkill(f.agentGlobalDir(AgentCodex), "bounded", "bounded")
	options := f.options("")
	options.MaxWork = 1
	inventory, err := DiscoverInventory(options)
	if err != nil {
		t.Fatal(err)
	}
	for _, copy := range inventory.Skills {
		if copy.Capability.CanDelete {
			t.Fatalf("incomplete inventory retained delete: %+v", copy)
		}
	}
}

func TestCanceledInventoryReturnsContextError(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	options := f.options("")
	options.Context = ctx
	if _, err := DiscoverInventory(options); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled discovery error = %v", err)
	}
}

func TestInventoryAdvertisesDeleteOnly(t *testing.T) {
	f := newFixture(t)
	inventory, err := DiscoverInventory(f.options(""))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(inventory.MutationOperations, []MutationOperation{OperationDelete}) {
		t.Fatalf("mutation operations = %v", inventory.MutationOperations)
	}
}

func TestAntigravitySkillsAreWhereAgyReadsThem(t *testing.T) {
	f := newFixture(t)
	global := f.writeSkill(filepath.Join(f.Home, ".gemini", "config", "skills"), "agy_global", "global")
	project := f.writeSkill(filepath.Join(f.Project, ".agents", "skills"), "agy_project", "project")
	inventory, err := DiscoverInventory(f.options(f.Project))
	if err != nil {
		t.Fatal(err)
	}
	if copy := findCopy(t, inventory, "agy_global", global); !slices.Equal(copy.Agents, []Agent{AgentAntigravity}) {
		t.Fatalf("~/.gemini/config/skills serves agy alone: %v", copy.Agents)
	}
	if copy := findCopy(t, inventory, "agy_project", project); !slices.Contains(copy.Agents, AgentAntigravity) || !slices.Contains(copy.Agents, AgentCodex) {
		t.Fatalf("a project's .agents/skills serves agy and Codex: %v", copy.Agents)
	}
	if resolveExecutorAgent("", "agy --model gemini-4-neon-low", "") != AgentAntigravity || executorKindAgent("antigravity") != AgentAntigravity {
		t.Fatal("an agy executor is the Antigravity Skills agent")
	}
}

// Every shared project .agents/skills root, from the working directory up to
// the git root, serves exactly Codex, Pi and agy; the shared user root above
// it stays Codex and Pi.
func TestSharedProjectRootsServeCodexPiAndAgy(t *testing.T) {
	f := newFixture(t)
	if err := os.MkdirAll(filepath.Join(f.Project, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	cwd := filepath.Join(f.Project, "app", "src")
	if err := os.MkdirAll(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	top := f.writeSkill(filepath.Join(f.Project, ".agents", "skills"), "project_top", "top")
	nested := f.writeSkill(filepath.Join(f.Project, "app", ".agents", "skills"), "project_nested", "nested")
	user := f.writeSkill(filepath.Join(f.Home, ".agents", "skills"), "user_shared", "user")
	inventory, err := DiscoverInventory(f.options(cwd))
	if err != nil {
		t.Fatal(err)
	}
	want := []Agent{AgentCodex, AgentPi, AgentAntigravity}
	for name, path := range map[string]string{"project_top": top, "project_nested": nested} {
		if copy := findCopy(t, inventory, name, path); !slices.Equal(copy.Agents, want) {
			t.Fatalf("%s Agents = %v, want %v", name, copy.Agents, want)
		}
	}
	if copy := findCopy(t, inventory, "user_shared", user); !slices.Equal(copy.Agents, []Agent{AgentCodex, AgentPi}) {
		t.Fatalf("~/.agents/skills Agents = %v", copy.Agents)
	}
}

func TestMissingProjectFolderDropsOnlyTheProjectScope(t *testing.T) {
	f := newFixture(t)
	global := f.writeSkill(f.agentGlobalDir(supportedAgents[0]), "kept_global", "global")
	gone := filepath.Join(f.Project, "deleted-worktree")
	inventory, err := DiscoverInventory(f.options(gone))
	if err != nil {
		t.Fatalf("a missing project folder must not fail the inventory: %v", err)
	}
	findCopy(t, inventory, "kept_global", global)
	if inventory.CWD != "" {
		t.Fatalf("cwd = %q, want it dropped", inventory.CWD)
	}
	if !slices.Contains(inventory.Warnings, projectMissingWarning) {
		t.Fatalf("warnings = %#v", inventory.Warnings)
	}
}

func TestMissingProjectFolderKeepsInspectingGlobalSkills(t *testing.T) {
	f := newFixture(t)
	f.writeSkill(f.agentGlobalDir(supportedAgents[0]), "kept_global", "global")
	if _, err := InspectPackage(f.options(filepath.Join(f.Project, "deleted-worktree")), "kept_global"); err != nil {
		t.Fatalf("inspect with a missing project folder: %v", err)
	}
}

func TestProjectFolderThatIsAFileIsDroppedToo(t *testing.T) {
	f := newFixture(t)
	file := filepath.Join(f.Project, "plain-file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	inventory, err := DiscoverInventory(f.options(file))
	if err != nil || !slices.Contains(inventory.Warnings, projectMissingWarning) {
		t.Fatalf("inventory = %+v err = %v", inventory.Warnings, err)
	}
}

func TestPresentProjectFolderRaisesNoMissingWarning(t *testing.T) {
	f := newFixture(t)
	inventory, err := DiscoverInventory(f.options(f.Project))
	if err != nil || slices.Contains(inventory.Warnings, projectMissingWarning) || inventory.CWD != f.Project {
		t.Fatalf("inventory = %+v err = %v", inventory, err)
	}
}

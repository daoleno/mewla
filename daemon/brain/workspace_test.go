package brain

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWorkspaceTreeListsDefaultMarkdownFiles(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}

	tree, err := store.WorkspaceTree()
	if err != nil {
		t.Fatalf("WorkspaceTree() error = %v", err)
	}

	if tree.Workspace != store.WorkspacePath() {
		t.Fatalf("WorkspaceTree().Workspace = %q, want %q", tree.Workspace, store.WorkspacePath())
	}
	if !workspaceTreeHasFile(tree.Entries, "memory.md") {
		t.Fatal("WorkspaceTree() missing memory.md")
	}
	if !workspaceTreeHasFile(tree.Entries, "profile.md") {
		t.Fatal("WorkspaceTree() missing profile.md")
	}
	if !workspaceTreeHasFile(tree.Entries, "current.md") {
		t.Fatal("WorkspaceTree() missing current.md")
	}
	if !workspaceTreeHasDirectory(tree.Entries, "policies") {
		t.Fatal("WorkspaceTree() missing policies directory")
	}
	policies, err := store.WorkspaceTree("policies")
	if err != nil {
		t.Fatalf("WorkspaceTree(policies) error = %v", err)
	}
	if policies.Path != "policies" {
		t.Fatalf("WorkspaceTree(policies).Path = %q, want policies", policies.Path)
	}
	if !workspaceTreeHasFile(policies.Entries, "policies/delegation.md") {
		t.Fatal("WorkspaceTree() missing policies/delegation.md")
	}
	if !workspaceTreeHasFile(policies.Entries, "policies/engine.md") {
		t.Fatal("WorkspaceTree() missing policies/engine.md")
	}
	if !workspaceTreeHasFile(policies.Entries, "policies/handoff.md") {
		t.Fatal("WorkspaceTree() missing policies/handoff.md")
	}
	if !workspaceTreeHasDirectory(tree.Entries, "worklog") {
		t.Fatal("WorkspaceTree() missing worklog directory")
	}
	worklog, err := store.WorkspaceTree("worklog")
	if err != nil {
		t.Fatalf("WorkspaceTree(worklog) error = %v", err)
	}
	if !workspaceTreeHasFile(worklog.Entries, "worklog/README.md") {
		t.Fatal("WorkspaceTree() missing worklog/README.md")
	}
	if !workspaceTreeHasDirectory(tree.Entries, "playbooks") {
		t.Fatal("WorkspaceTree() missing playbooks directory")
	}
	playbooks, err := store.WorkspaceTree("playbooks")
	if err != nil {
		t.Fatalf("WorkspaceTree(playbooks) error = %v", err)
	}
	if !workspaceTreeHasFile(playbooks.Entries, "playbooks/delegate-brief.md") {
		t.Fatal("WorkspaceTree() missing playbooks/delegate-brief.md")
	}
}

func TestWorkspaceTreeDoesNotRecursivelyLoadLargeFolders(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}

	crowded := filepath.Join(store.WorkspacePath(), "crowded")
	if err := os.MkdirAll(crowded, 0o700); err != nil {
		t.Fatalf("create crowded directory: %v", err)
	}
	for index := 0; index <= maxWorkspaceUnpagedEntries; index++ {
		name := filepath.Join(crowded, fmt.Sprintf("file-%04d.md", index))
		if err := os.WriteFile(name, nil, 0o600); err != nil {
			t.Fatalf("write crowded file %d: %v", index, err)
		}
	}

	tree, err := store.WorkspaceTree()
	if err != nil {
		t.Fatalf("WorkspaceTree() recursively traversed crowded folder: %v", err)
	}
	if !workspaceTreeHasDirectory(tree.Entries, "crowded") {
		t.Fatal("WorkspaceTree() missing crowded directory")
	}
}

// A folder of 20,000 (the owner's worklog held 4,037 and would not open: the
// listing refused anything over 2,000) comes a page at a time, folders first,
// every entry exactly once, and an entry added or removed between pages never
// makes one skipped or shown twice.
func TestWorkspaceFolderPagesAHugeFolder(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	huge := filepath.Join(store.WorkspacePath(), "huge")
	want := map[string]bool{}
	for index := 0; index < 20000; index++ {
		if index%10 == 0 {
			name := fmt.Sprintf("Run-%05d", index)
			if err := os.MkdirAll(filepath.Join(huge, name), 0o700); err != nil {
				t.Fatal(err)
			}
			want["huge/"+name] = true
			continue
		}
		name := fmt.Sprintf("note-%05d.md", index)
		if err := os.WriteFile(filepath.Join(huge, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		want["huge/"+name] = true
	}

	seen := map[string]bool{}
	var order []WorkspaceEntry
	after := ""
	for page := 0; ; page++ {
		tree, err := store.WorkspaceFolder(WorkspaceFolderRequest{Path: "huge", Limit: 200, After: after})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		if page == 0 {
			if tree.Total != 20000 || tree.Folders != 2000 {
				t.Fatalf("first page total=%d folders=%d, want 20000 and 2000", tree.Total, tree.Folders)
			}
			if len(tree.Entries) != 200 {
				t.Fatalf("first page holds %d entries, want 200", len(tree.Entries))
			}
		}
		if page == 3 {
			// Between pages: one folder ahead appears, one ahead goes, one already shown goes.
			if err := os.MkdirAll(filepath.Join(huge, "Run-99999-late"), 0o700); err != nil {
				t.Fatal(err)
			}
			want["huge/Run-99999-late"] = true
			if err := os.Remove(filepath.Join(huge, "Run-19990")); err != nil {
				t.Fatal(err)
			}
			delete(want, "huge/Run-19990")
			if err := os.Remove(filepath.Join(huge, "Run-00000")); err != nil {
				t.Fatal(err)
			}
		}
		for _, entry := range tree.Entries {
			if seen[entry.Path] {
				t.Fatalf("page %d shows %s again", page, entry.Path)
			}
			seen[entry.Path] = true
			order = append(order, entry)
		}
		if tree.Next == "" {
			break
		}
		after = tree.Next
		if page > 200 {
			t.Fatal("pages never end")
		}
	}
	for path := range want {
		if !seen[path] && path != "huge/Run-00000" {
			t.Fatalf("never shown: %s", path)
		}
	}
	for index := 1; index < len(order); index++ {
		previous, current := order[index-1], order[index]
		if previous.Kind != "directory" && current.Kind == "directory" {
			t.Fatalf("folder %s comes after file %s", current.Path, previous.Path)
		}
		if previous.Kind == current.Kind && strings.ToLower(previous.Name) > strings.ToLower(current.Name) {
			t.Fatalf("%s comes after %s", current.Name, previous.Name)
		}
	}
	if order[0].Kind != "directory" || order[len(order)-1].Kind != "file" || order[0].ModifiedAt.IsZero() {
		t.Fatalf("first %+v, last %+v", order[0], order[len(order)-1])
	}
}

func TestWorkspaceFolderQueryMatchesNamesAcrossPages(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	folder := filepath.Join(store.WorkspacePath(), "logs")
	for index := 0; index < 3000; index++ {
		name := fmt.Sprintf("mewla-run-%04d", index)
		if index%3 == 0 {
			name = fmt.Sprintf("other-%04d", index)
		}
		if err := os.MkdirAll(filepath.Join(folder, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	tree, err := store.WorkspaceFolder(WorkspaceFolderRequest{Path: "logs", Limit: 50, Query: " RUN-01 "})
	if err != nil {
		t.Fatal(err)
	}
	// mewla-run-0100..0199 less every third index.
	if tree.Total != 67 || tree.Folders != 67 || len(tree.Entries) != 50 || tree.Next == "" {
		t.Fatalf("total=%d folders=%d entries=%d next=%q", tree.Total, tree.Folders, len(tree.Entries), tree.Next)
	}
	rest, err := store.WorkspaceFolder(WorkspaceFolderRequest{Path: "logs", Limit: 50, Query: "run-01", After: tree.Next})
	if err != nil {
		t.Fatal(err)
	}
	if len(rest.Entries) != 17 || rest.Next != "" || !strings.Contains(rest.Entries[0].Name, "run-01") {
		t.Fatalf("second page: %d entries, next %q", len(rest.Entries), rest.Next)
	}
	if _, err := store.WorkspaceFolder(WorkspaceFolderRequest{Path: "logs", Limit: 50, After: "nonsense"}); err == nil {
		t.Fatal("a cursor that is not one was taken")
	}
}

// An app from before paging asks without a limit: the whole folder, up to what it can show; above that a reason it can act on.
func TestWorkspaceFolderUnpagedRequestFromAnOlderApp(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	folder := filepath.Join(store.WorkspacePath(), "worklog")
	for index := 0; index < 4037; index++ {
		if err := os.MkdirAll(filepath.Join(folder, fmt.Sprintf("work-%04d", index)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	tree, err := store.WorkspaceTree("worklog")
	if err != nil {
		t.Fatalf("a 4,037-entry worklog: %v", err)
	}
	if len(tree.Entries) < 4037 || tree.Next != "" {
		t.Fatalf("%d entries, next %q", len(tree.Entries), tree.Next)
	}
	for index := 4037; index <= maxWorkspaceUnpagedEntries; index++ {
		if err := os.MkdirAll(filepath.Join(folder, fmt.Sprintf("work-%04d", index)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.WorkspaceTree("worklog"); err == nil || !strings.Contains(err.Error(), "Update the app") {
		t.Fatalf("over the unpaged cap: %v", err)
	}
}

func TestNewStoreCreatesMinimalUserOwnedProfile(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}

	raw, err := os.ReadFile(store.profileNotesPath())
	if err != nil {
		t.Fatalf("read profile.md: %v", err)
	}
	if string(raw) != defaultProfileNotes {
		t.Fatalf("profile.md = %q, want minimal profile %q", raw, defaultProfileNotes)
	}
	if strings.Contains(string(raw), "## Voice") || strings.Contains(string(raw), "## Response Shape") {
		t.Fatalf("profile.md contains product communication policy:\n%s", raw)
	}
}

func TestWorkspaceCommunicationGuidanceLivesInAgents(t *testing.T) {
	for _, marker := range []string{"## Communication", "user's language", "Lead with the answer", "Mark what is inferred rather than observed"} {
		if !strings.Contains(productWorkspaceInstructions, marker) {
			t.Fatalf("AGENTS.md missing %q", marker)
		}
	}
}

func TestNewStoreNeverAppendsPolicyToExistingUserProfile(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	customProfile := "# Brain Profile\n\nKeep my custom note.\n"
	if err := os.WriteFile(filepath.Join(workspace, "profile.md"), []byte(customProfile), 0o600); err != nil {
		t.Fatalf("write profile.md: %v", err)
	}

	if _, err := NewStore(root); err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(workspace, "profile.md"))
	if err != nil {
		t.Fatalf("read profile.md: %v", err)
	}
	if string(raw) != customProfile {
		t.Fatalf("profile.md changed user-owned content:\n%s", raw)
	}
}

func TestNewStoreKeepsStatePersonalityWithoutImportingStateNotes(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatalf("create state directory: %v", err)
	}
	stateProfilePath := filepath.Join(stateDir, "profile.json")
	stateProfile := []byte("{\n  \"personality\": \"focused and concise\",\n  \"notes\": \"must not become workspace profile\"\n}\n")
	if err := os.WriteFile(stateProfilePath, stateProfile, 0o600); err != nil {
		t.Fatalf("write state profile: %v", err)
	}
	before, err := os.Stat(stateProfilePath)
	if err != nil {
		t.Fatalf("stat state profile: %v", err)
	}

	store, err := NewStore(root)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	workspaceProfile, err := os.ReadFile(store.profileNotesPath())
	if err != nil {
		t.Fatalf("read workspace profile: %v", err)
	}
	if string(workspaceProfile) != defaultProfileNotes {
		t.Fatalf("workspace profile imported state notes: got %q, want %q", workspaceProfile, defaultProfileNotes)
	}
	snapshot, err := store.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	if snapshot.Personality != "focused and concise" {
		t.Fatalf("snapshot personality = %q, want state personality", snapshot.Personality)
	}
	stateProfileAfter, err := os.ReadFile(stateProfilePath)
	if err != nil {
		t.Fatalf("read state profile after NewStore: %v", err)
	}
	after, err := os.Stat(stateProfilePath)
	if err != nil {
		t.Fatalf("stat state profile after NewStore: %v", err)
	}
	if string(stateProfileAfter) != string(stateProfile) || after.Mode() != before.Mode() || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("state profile changed: bytes_equal=%t mode=%v->%v mtime=%v->%v", string(stateProfileAfter) == string(stateProfile), before.Mode(), after.Mode(), before.ModTime(), after.ModTime())
	}
}

func TestGeneratedWorkspaceDirectRepositoryAndDelivery(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"AGENTS.md"} {
		raw, err := os.ReadFile(filepath.Join(store.WorkspacePath(), path))
		if err != nil {
			t.Fatal(err)
		}
		for _, required := range []string{
			"edit the supplied checkout in place",
			"preserve unrelated changes",
			"only on request, for concrete conflicting edits or a stated isolation need",
			"integrate it into the owning repository before calling it delivered",
		} {
			if !strings.Contains(string(raw), required) {
				t.Errorf("generated %s missing %q", path, required)
			}
		}
	}
}

func TestNewStoreEnsuresWorkspaceCommunicationRules(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}

	raw, err := os.ReadFile(store.workspaceInstructionsPath())
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	content := string(raw)
	if strings.Count(content, managedStartMarker(brainWorkersManagedID)) != 1 ||
		strings.Count(content, managedEndMarker(brainWorkersManagedID)) != 1 {
		t.Fatalf("AGENTS.md does not contain one managed block:\n%s", content)
	}
	for _, marker := range []string{
		"## Role",
		"## Communication",
		"## Context",
		"## Lifecycle",
		"## Workspace",
		"## Tools",
		"policies/delegation.md",
		"policies/engine.md",
		"$MEWLA_WORKTREE_ROOT",
		"TMPDIR",
		"$MEWLA_BUILD_TMPDIR",
	} {
		if !strings.Contains(content, marker) {
			t.Fatalf("AGENTS.md missing %q:\n%s", marker, content)
		}
	}
	for _, unexpected := range []string{
		"resource admission is a ceiling",
		"Resource-Aware Scheduling",
	} {
		if strings.Contains(content, unexpected) {
			t.Fatalf("AGENTS.md should not include %q:\n%s", unexpected, content)
		}
	}
}

func TestNewStoreEnsuresCurrentAndPolicyDocs(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}

	current, err := os.ReadFile(store.currentPath())
	if err != nil {
		t.Fatalf("read current.md: %v", err)
	}
	for _, marker := range []string{
		"# Current Brain Context",
		"Work/Event state is authoritative",
		"delete finished items",
	} {
		if !strings.Contains(string(current), marker) {
			t.Fatalf("current.md missing %q:\n%s", marker, current)
		}
	}

	for _, policy := range []struct {
		path   string
		marker string
	}{
		{store.policyPath("delegation.md"), "Required repository gates are part of acceptance"},
		{store.policyPath("delegation.md"), "Check each result against its acceptance criteria"},
		{store.policyPath("engine.md"), "read routing.md and pass -executor, -model and -reasoning"},
		{store.policyPath("handoff.md"), "The visible Brain chat survives a Host executor switch."},
		{store.policyPath("calendar.md"), "-source-thread"},
	} {
		raw, err := os.ReadFile(policy.path)
		if err != nil {
			t.Fatalf("read policy %s: %v", policy.path, err)
		}
		if !strings.Contains(string(raw), policy.marker) {
			t.Fatalf("policy %s missing %q:\n%s", policy.path, policy.marker, raw)
		}
	}
}

func TestNewStoreUpgradesExistingDelegationPolicyWithoutOverwriting(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	policies := filepath.Join(workspace, "policies")
	if err := os.MkdirAll(policies, 0o700); err != nil {
		t.Fatalf("create policies: %v", err)
	}
	customDelegation := "# Custom Delegation\n\nKeep my local rule.\n"
	if err := os.WriteFile(filepath.Join(policies, "delegation.md"), []byte(customDelegation), 0o600); err != nil {
		t.Fatalf("write delegation policy: %v", err)
	}

	if _, err := NewStore(root); err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	readDelegation, err := os.ReadFile(filepath.Join(policies, "delegation.md"))
	if err != nil {
		t.Fatalf("read delegation policy: %v", err)
	}
	content := string(readDelegation)
	for _, want := range []string{
		"Keep my local rule.",
		"## Brief",
		"## Review",
		"Check each result against its acceptance criteria",
		"acceptance criteria, constraints, the proof you need",
		"Required repository gates are part of acceptance",
		"Reuse a capable Worker across stages",
		"## Continuation",
		"weigh the cost of a duplicate effect",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("delegation policy missing %q:\n%s", want, content)
		}
	}
	for _, unexpected := range []string{
		"large build roots",
		"Resource-Aware Scheduling",
		"resource admission is a ceiling",
	} {
		if strings.Contains(content, unexpected) {
			t.Fatalf("delegation policy should not include %q:\n%s", unexpected, content)
		}
	}
}

func TestNewStoreEnsuresWorklogReadme(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}

	raw, err := os.ReadFile(store.worklogReadmePath())
	if err != nil {
		t.Fatalf("read worklog README: %v", err)
	}
	content := string(raw)
	for _, marker := range []string{
		"# Brain Worklog",
		"YYYY-MM-DD-topic.md",
		"delete records that no longer matter",
	} {
		if !strings.Contains(content, marker) {
			t.Fatalf("worklog README missing %q:\n%s", marker, content)
		}
	}

	if _, err := NewStore(root); err != nil {
		t.Fatalf("second NewStore() error = %v", err)
	}
	secondRaw, err := os.ReadFile(store.worklogReadmePath())
	if err != nil {
		t.Fatalf("read worklog README after second NewStore: %v", err)
	}
	if string(secondRaw) != content {
		t.Fatal("second NewStore() rewrote worklog README")
	}
}

func TestNewStoreCreatesMissingWorklogForExistingWorkspace(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatalf("create existing workspace: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "memory.md"), []byte("# Existing Memory\n\n"), 0o600); err != nil {
		t.Fatalf("write existing memory: %v", err)
	}

	store, err := NewStore(root)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	if info, err := os.Stat(store.worklogPath()); err != nil {
		t.Fatalf("stat worklog directory: %v", err)
	} else if !info.IsDir() {
		t.Fatalf("worklog path is not a directory: %s", store.worklogPath())
	}
	if _, err := os.Stat(store.worklogReadmePath()); err != nil {
		t.Fatalf("stat worklog README: %v", err)
	}
}

func TestNewStoreDoesNotOverwriteExistingWorklogFiles(t *testing.T) {
	root := t.TempDir()
	worklog := filepath.Join(root, "workspace", "worklog")
	if err := os.MkdirAll(worklog, 0o700); err != nil {
		t.Fatalf("create existing worklog: %v", err)
	}
	customReadme := "# Custom Worklog\n\nKeep my structure.\n"
	taskRecord := "# Existing Task\n\n## Result\n\nDone.\n"
	if err := os.WriteFile(filepath.Join(worklog, "README.md"), []byte(customReadme), 0o600); err != nil {
		t.Fatalf("write custom README: %v", err)
	}
	if err := os.WriteFile(filepath.Join(worklog, "2026-06-09-existing-task.md"), []byte(taskRecord), 0o600); err != nil {
		t.Fatalf("write task record: %v", err)
	}

	if _, err := NewStore(root); err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	readme, err := os.ReadFile(filepath.Join(worklog, "README.md"))
	if err != nil {
		t.Fatalf("read custom README: %v", err)
	}
	if string(readme) != customReadme {
		t.Fatalf("custom README was overwritten:\n%s", string(readme))
	}
	task, err := os.ReadFile(filepath.Join(worklog, "2026-06-09-existing-task.md"))
	if err != nil {
		t.Fatalf("read task record: %v", err)
	}
	if string(task) != taskRecord {
		t.Fatalf("task record was overwritten:\n%s", string(task))
	}
}

func TestNewStorePreservesCurrentAndUpgradesExistingPolicyDocs(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	policies := filepath.Join(workspace, "policies")
	if err := os.MkdirAll(policies, 0o700); err != nil {
		t.Fatalf("create policies: %v", err)
	}
	customCurrent := "# Custom Current\n\nKeep this.\n"
	customEngine := "# Custom Engine Policy\n\nKeep this too.\n"
	customHandoff := "# Custom Handoff Policy\n\nKeep this handoff rule.\n"
	if err := os.WriteFile(filepath.Join(workspace, "current.md"), []byte(customCurrent), 0o600); err != nil {
		t.Fatalf("write current.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(policies, "engine.md"), []byte(customEngine), 0o600); err != nil {
		t.Fatalf("write engine policy: %v", err)
	}
	if err := os.WriteFile(filepath.Join(policies, "handoff.md"), []byte(customHandoff), 0o600); err != nil {
		t.Fatalf("write handoff policy: %v", err)
	}

	if _, err := NewStore(root); err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	readCurrent, err := os.ReadFile(filepath.Join(workspace, "current.md"))
	if err != nil {
		t.Fatalf("read current.md: %v", err)
	}
	if string(readCurrent) != customCurrent {
		t.Fatalf("current.md was overwritten:\n%s", readCurrent)
	}
	readEngine, err := os.ReadFile(filepath.Join(policies, "engine.md"))
	if err != nil {
		t.Fatalf("read engine policy: %v", err)
	}
	engineContent := string(readEngine)
	for _, want := range []string{
		"Keep this too.",
		"Policy",
		"read routing.md and pass -executor, -model and -reasoning",
		"The task's nature and difficulty are reasons to pick a different executor",
		"Replace outdated entries instead of appending",
	} {
		if !strings.Contains(engineContent, want) {
			t.Fatalf("engine policy missing %q:\n%s", want, engineContent)
		}
	}
	for _, retired := range []string{"the kind of task alone is not a reason to switch", "Keep the configured executor", "mewla worker defaults"} {
		if strings.Contains(engineContent, retired) {
			t.Fatalf("engine policy keeps retired %q:\n%s", retired, engineContent)
		}
	}
	readHandoff, err := os.ReadFile(filepath.Join(policies, "handoff.md"))
	if err != nil {
		t.Fatalf("read handoff policy: %v", err)
	}
	handoffContent := string(readHandoff)
	for _, want := range []string{
		"Keep this handoff rule.",
		"Policy",
		"The visible Brain chat survives a Host executor switch.",
		"The handoff prompt is private",
	} {
		if !strings.Contains(handoffContent, want) {
			t.Fatalf("handoff policy missing %q:\n%s", want, handoffContent)
		}
	}
}

func TestReadWorkspaceFileReadsMarkdown(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}

	file, err := store.ReadWorkspaceFile("memory.md")
	if err != nil {
		t.Fatalf("ReadWorkspaceFile() error = %v", err)
	}
	if file.Path != "memory.md" {
		t.Fatalf("Path = %q, want memory.md", file.Path)
	}
	if file.Language != "markdown" {
		t.Fatalf("Language = %q, want markdown", file.Language)
	}
	if file.Content == "" {
		t.Fatal("Content is empty")
	}

	worklogReadme, err := store.ReadWorkspaceFile("worklog/README.md")
	if err != nil {
		t.Fatalf("ReadWorkspaceFile(worklog/README.md) error = %v", err)
	}
	if worklogReadme.Language != "markdown" {
		t.Fatalf("Worklog README language = %q, want markdown", worklogReadme.Language)
	}
	if !strings.Contains(worklogReadme.Content, "# Brain Worklog") {
		t.Fatalf("Worklog README content missing title:\n%s", worklogReadme.Content)
	}
}

func TestReadWorkspaceFileRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(filepath.Join(root, "brain"))
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "outside.md"), []byte("# Outside\n"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}

	if _, err := store.ReadWorkspaceFile("../outside.md"); err == nil {
		t.Fatal("ReadWorkspaceFile() accepted parent traversal")
	}
	if _, err := store.ReadWorkspaceFile(filepath.Join(root, "outside.md")); err == nil {
		t.Fatal("ReadWorkspaceFile() accepted absolute path")
	}
}

func TestReadWorkspaceFileRejectsSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink permissions vary on windows")
	}

	root := t.TempDir()
	store, err := NewStore(filepath.Join(root, "brain"))
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	outside := filepath.Join(root, "outside.md")
	if err := os.WriteFile(outside, []byte("# Outside\n"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(store.WorkspacePath(), "outside.md")); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	if _, err := store.ReadWorkspaceFile("outside.md"); err == nil {
		t.Fatal("ReadWorkspaceFile() accepted symlink")
	}
}

func TestReadWorkspaceFileRejectsSymlinkDirectoryTraversal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink permissions vary on windows")
	}

	root := t.TempDir()
	store, err := NewStore(filepath.Join(root, "brain"))
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	outsideDir := filepath.Join(root, "outside")
	if err := os.MkdirAll(outsideDir, 0o700); err != nil {
		t.Fatalf("create outside dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(outsideDir, "secret.md"), []byte("# Outside\n"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(store.WorkspacePath(), "linked")); err != nil {
		t.Fatalf("create symlink dir: %v", err)
	}

	if _, err := store.ReadWorkspaceFile("linked/secret.md"); err == nil {
		t.Fatal("ReadWorkspaceFile() accepted symlink directory traversal")
	}
}

func workspaceTreeHasFile(entries []WorkspaceEntry, path string) bool {
	for _, entry := range entries {
		if entry.Kind == "file" && entry.Path == path {
			return true
		}
		if workspaceTreeHasFile(entry.Children, path) {
			return true
		}
	}
	return false
}

func workspaceTreeHasDirectory(entries []WorkspaceEntry, path string) bool {
	for _, entry := range entries {
		if entry.Kind == "directory" && entry.Path == path {
			return true
		}
		if workspaceTreeHasDirectory(entry.Children, path) {
			return true
		}
	}
	return false
}

func TestWorkspaceImageUsesExistingPathBoundary(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../testdata/reading-normal.png")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(store.WorkspacePath(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.WorkspacePath(), "preview.png"), data, 0600); err != nil {
		t.Fatal(err)
	}
	file, err := store.ReadWorkspaceFile("preview.png")
	if err != nil {
		t.Fatal(err)
	}
	if file.Kind != "image" || !strings.HasPrefix(file.DataURL, "data:image/png;base64,") || file.Content != "" {
		t.Fatalf("unexpected image metadata: kind=%s", file.Kind)
	}
	if _, err := store.ReadWorkspaceFile("../preview.png"); err == nil {
		t.Fatal("traversal accepted")
	}
}

func TestWorkspaceSVGUsesExistingPathBoundary(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 10"/>`)
	if err := os.WriteFile(filepath.Join(store.WorkspacePath(), "preview.svg"), data, 0600); err != nil {
		t.Fatal(err)
	}
	file, err := store.ReadWorkspaceFile("preview.svg")
	if err != nil || file.Kind != "image" || !strings.HasPrefix(file.DataURL, "data:image/svg+xml;base64,") {
		t.Fatalf("workspace SVG = %+v, %v", file, err)
	}
	if _, err := store.ReadWorkspaceFile("../preview.svg"); err == nil {
		t.Fatal("SVG escaped workspace")
	}
}

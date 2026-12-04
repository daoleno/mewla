package brain

import (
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

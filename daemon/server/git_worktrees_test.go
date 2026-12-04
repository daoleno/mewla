package server

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/work"
)

// A repository with one commit and two linked worktrees, "tree-a" on a branch and "tree-b" detached.
func newWorktreeRepo(t *testing.T) (repo, treeA, treeB string) {
	t.Helper()
	repo = newActionRepo(t)
	writeGitDiffTestFile(t, repo, "a.txt", "one\n")
	commitAll(t, repo, "init")
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	treeA = filepath.Join(parent, "tree-a")
	treeB = filepath.Join(parent, "tree-b")
	runGitDiffTestGit(t, repo, "worktree", "add", "-q", "-b", "feature", treeA)
	runGitDiffTestGit(t, repo, "worktree", "add", "-q", "--detach", treeB)
	return repo, treeA, treeB
}

// serverWorkingIn is a server whose Session wrote files in these folders, the newest first.
func serverWorkingIn(paths ...string) *Server {
	return &Server{sessionActionsOverride: func(string) []work.ConversationAction {
		actions := make([]work.ConversationAction, len(paths))
		for index, path := range paths {
			actions[index] = work.ConversationAction{Text: `{"file_path":"` + path + `/a.txt"}`, Edit: true}
		}
		return actions
	}}
}

func TestGitFolderFollowsTheWorktreeASessionLastWorkedIn(t *testing.T) {
	repo, treeA, treeB := newWorktreeRepo(t)

	// Launched in the shared checkout, last wrote in tree-a (newest first), before that in tree-b.
	s := serverWorkingIn(treeA, treeB)
	if got := s.gitFolder("s1", repo, ""); got != treeA {
		t.Fatalf("followed %q, want %q", got, treeA)
	}
	// What the person chose wins; one that is gone is the main checkout.
	if got := s.gitFolder("s1", repo, treeB); got != treeB {
		t.Fatalf("chosen %q, want %q", got, treeB)
	}
	if got := s.gitFolder("s1", repo, filepath.Join(filepath.Dir(treeA), "removed")); got != repo {
		t.Fatalf("a worktree that is gone gave %q, want the main checkout %q", got, repo)
	}
	// A Session that worked nowhere else stays where it was launched, in any worktree.
	if got := (&Server{}).gitFolder("s1", treeB, ""); got != treeB {
		t.Fatalf("untouched gave %q, want %q", got, treeB)
	}
	// Launched inside a folder of the checkout, it stays there until it works in another worktree.
	sub := filepath.Join(repo, "pkg")
	writeGitDiffTestFile(t, repo, "pkg/x.txt", "x\n")
	if got := serverWorkingIn(repo).gitFolder("s1", sub, ""); got != repo {
		t.Fatalf("worked in the main checkout, folder %q, want %q", got, repo)
	}
}

func TestGitFolderOfOneWorktreeIsTheFolderReported(t *testing.T) {
	repo := newActionRepo(t)
	writeGitDiffTestFile(t, repo, "a.txt", "one\n")
	commitAll(t, repo, "init")
	s := serverWorkingIn("/somewhere/else")
	if got := s.gitFolder("s1", repo, "/somewhere/else"); got != repo {
		t.Fatalf("one worktree gave %q, want %q", got, repo)
	}
	status, err := s.buildGitDiffStatus("s1", repo)
	if err != nil {
		t.Fatal(err)
	}
	s.attachWorktrees(&status, "s1", repo)
	if status.Worktrees != nil {
		t.Fatalf("one worktree listed %+v", status.Worktrees)
	}
	if got := s.gitFolder("s1", t.TempDir(), ""); got == "" {
		t.Fatal("a folder that is not a repository is still the folder reported")
	}
}

func TestStatusListsWorktreesTouchedFirstWithTheirChanges(t *testing.T) {
	repo, treeA, treeB := newWorktreeRepo(t)
	writeGitDiffTestFile(t, treeA, "a.txt", "changed in a\n")
	writeGitDiffTestFile(t, treeA, "new.txt", "new\n")
	writeGitDiffTestFile(t, repo, "stray.txt", "stray\n")

	s := serverWorkingIn(treeA)
	folder := s.gitFolder("s1", repo, "")
	status, err := s.buildGitDiffStatus("s1", folder)
	if err != nil {
		t.Fatal(err)
	}
	s.attachWorktrees(&status, "s1", folder)

	if status.RepoRoot != treeA || status.FileCount != 2 || status.Branch != "feature" {
		t.Fatalf("status of %q branch %q with %d files, want tree-a's 2 changes", status.RepoRoot, status.Branch, status.FileCount)
	}
	if status.RepoName != filepath.Base(repo) {
		t.Fatalf("repository named %q, want the main checkout's %q", status.RepoName, filepath.Base(repo))
	}
	if len(status.Worktrees) != 3 {
		t.Fatalf("worktrees = %+v", status.Worktrees)
	}
	want := []struct {
		path, name string
		touched    bool
		changes    int
	}{
		{treeA, "feature", true, 2},
		{repo, "main", false, 1},
		{treeB, "tree-b", false, 0},
	}
	for index, w := range want {
		got := status.Worktrees[index]
		if got.Path != w.path || got.Name != w.name || got.Touched != w.touched || got.Changes == nil || *got.Changes != w.changes {
			t.Fatalf("worktree %d = %+v (changes %v), want %+v", index, got, got.Changes, w)
		}
	}
	if !status.Worktrees[1].Main || status.Worktrees[0].Main || !status.Worktrees[2].Detached {
		t.Fatalf("main/detached flags wrong: %+v", status.Worktrees)
	}
}

func TestStatusOfAChosenWorktreeAndOfARemovedOne(t *testing.T) {
	repo, treeA, treeB := newWorktreeRepo(t)
	writeGitDiffTestFile(t, treeB, "b.txt", "b\n")
	s := serverWorkingIn(treeA)

	status, err := s.buildGitDiffStatus("s1", s.gitFolder("s1", repo, treeB))
	if err != nil || status.RepoRoot != treeB || status.FileCount != 1 {
		t.Fatalf("chosen tree-b: %+v, %v", status, err)
	}
	runGitDiffTestGit(t, repo, "worktree", "remove", "--force", treeB)
	folder := s.gitFolder("s1", repo, treeB)
	if folder != repo {
		t.Fatalf("removed worktree gave %q, want the main checkout", folder)
	}
	status, err = s.buildGitDiffStatus("s1", folder)
	if err != nil || status.RepoRoot != repo {
		t.Fatalf("after removal: %+v, %v", status, err)
	}
}

func TestGitActionsActOnTheChosenWorktreeAndKeepTheirGuard(t *testing.T) {
	repo, treeA, treeB := newWorktreeRepo(t)
	s := serverWorkingIn(treeA)

	// The page read tree-a and pins it: the Session moving to tree-b meanwhile does not redirect a commit.
	s = serverWorkingIn(treeB, treeA)
	got, err := s.resolveGitActionRepo(clientMessage{TargetID: "s1", Cwd: repo, Worktree: treeA, GitRepoRoot: treeA})
	if err != nil || got != treeA {
		t.Fatalf("pinned tree-a: %q, %v", got, err)
	}
	// Without the pin it follows the Session, and a page still on another worktree is refused.
	if _, err = s.resolveGitActionRepo(clientMessage{TargetID: "s1", Cwd: repo, GitRepoRoot: treeA}); err == nil || !strings.Contains(err.Error(), "no longer in") {
		t.Fatalf("a page of tree-a after the Session moved: %v", err)
	}
	// A pin outside this repository's worktrees is the main checkout, so the guard refuses it.
	other := newActionRepo(t)
	if _, err = s.resolveGitActionRepo(clientMessage{TargetID: "s1", Cwd: repo, Worktree: other, GitRepoRoot: other}); err == nil {
		t.Fatal("a folder that is not one of the repository's worktrees was acted on")
	}
}

func TestTouchedWorktreesNameOnlyTheFoldersMentioned(t *testing.T) {
	list := []gitWorktree{
		{Path: "/w/proj", Main: true},
		{Path: "/w/proj/.trees/a"},
		{Path: "/w/proj-2"},
		{Path: "/w/old/proj"},
	}
	paths := func(touched []gitWorktree) string {
		var out []string
		for _, w := range touched {
			out = append(out, w.Path)
		}
		return strings.Join(out, ",")
	}
	// names reads calls that wrote files, the newest first.
	names := func(texts ...string) string {
		var actions []work.ConversationAction
		for _, text := range texts {
			actions = append(actions, work.ConversationAction{Text: text, Edit: true})
		}
		return paths(touchedWorktrees(actions, list))
	}
	for _, c := range []struct{ name, got, want string }{
		{"a folder under the checkout", names(`{"file_path":"/w/proj/src/x.go"}`), "/w/proj"},
		{"the nested worktree is not the checkout around it", names(`{"file_path":"/w/proj/.trees/a/x.go"}`), "/w/proj/.trees/a"},
		{"a name that only begins the same", names("cd /w/proj-2 && ls"), "/w/proj-2"},
		{"a longer path it ends", names("cat /x/w/proj/y"), ""},
		{"newest call first", names("cd /w/proj-2", "cd /w/proj"), "/w/proj-2,/w/proj"},
		{"the last mention of one call", names("git -C /w/proj-2 diff && cd /w/proj"), "/w/proj,/w/proj-2"},
		{"quoted", names(`echo "/w/old/proj"`), "/w/old/proj"},
		// A Worker in its worktree that runs a command on the shared checkout has not moved there.
		{"writes before commands", paths(touchedWorktrees([]work.ConversationAction{
			{Text: "cd /w/proj && git log"},
			{Text: `{"file_path":"/w/proj-2/x.go"}`, Edit: true},
			{Text: "cd /w/old/proj && make"},
			{Text: `{"file_path":"/w/proj-2/y.go"}`, Edit: true},
		}, list)), "/w/proj-2,/w/proj,/w/old/proj"},
	} {
		if c.got != c.want {
			t.Errorf("%s: %q, want %q", c.name, c.got, c.want)
		}
	}
}

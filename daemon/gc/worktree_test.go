//go:build unix

package gc

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/sqlitedb"
)

// treeRig is a state root, a person's checkout with a submodule, their
// remotes, and one finished worktree of it as a Worker leaves it: merged,
// clean, two days old.
type treeRig struct {
	t            *testing.T
	root, home   string
	remotes      string
	app, tree    string // the checkout, the worktree
	usage        Usage
	sessions     []SessionPlace
	sessionsErr  error
	holdersErr   error
	beforeSecond func() // runs before the second reading of the holders
	reads        int
}

func (r *treeRig) git(dir string, args ...string) string {
	r.t.Helper()
	// No maintenance in the background: it would touch what a test made old.
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "protocol.file.allow=always", "-c", "maintenance.auto=false", "-c", "gc.auto=0"}, args...)...)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@a", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@a")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *treeRig) write(path, text string) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

var treeTemplate string // made by the first rig, deleted by TestMain

func TestMain(m *testing.M) {
	code := m.Run()
	if treeTemplate != "" {
		_ = os.RemoveAll(treeTemplate)
	}
	os.Exit(code)
}

// treeRemotes makes the bare repositories lib and app, where app has lib as
// its submodule vendor/lib.
func treeRemotes(r *treeRig) string {
	r.t.Helper()
	if treeTemplate != "" {
		return treeTemplate
	}
	dir, err := os.MkdirTemp("", "gc-remotes-")
	if err != nil {
		r.t.Fatal(err)
	}
	dir = resolved(dir)
	for _, name := range []string{"lib", "app"} {
		src := filepath.Join(dir, "src-"+name)
		r.git(dir, "init", "-q", "-b", "main", src)
		r.write(filepath.Join(src, "file"), name)
		r.write(filepath.Join(src, ".gitignore"), "node_modules\n")
		if name == "app" {
			r.git(src, "submodule", "add", "-q", filepath.Join(dir, "lib"), "vendor/lib")
		}
		r.git(src, "add", ".")
		r.git(src, "commit", "-q", "-m", "first")
		r.git(dir, "clone", "-q", "--bare", src, filepath.Join(dir, name))
	}
	treeTemplate = dir
	return dir
}

func newTreeRig(t *testing.T) *treeRig {
	t.Helper()
	base := resolved(t.TempDir())
	r := &treeRig{t: t, root: filepath.Join(base, "state"), home: filepath.Join(base, "home"), remotes: filepath.Join(base, "remotes"), app: filepath.Join(base, "app")}
	t.Setenv("HOME", r.home) // no configuration of the person who runs the test
	t.Setenv("XDG_CONFIG_HOME", "")
	for _, dir := range []string{r.root, r.home, r.remotes} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The remotes are the same for every test; only app is pushed to.
	template := treeRemotes(r)
	if err := os.CopyFS(filepath.Join(r.remotes, "app"), os.DirFS(filepath.Join(template, "app"))); err != nil {
		t.Fatal(err)
	}
	r.git(base, "clone", "-q", filepath.Join(r.remotes, "app"), r.app)
	r.tree = r.addTree("done")
	return r
}

// addTree adds a finished worktree: its branch's commit is on origin/main.
func (r *treeRig) addTree(name string) string {
	tree := filepath.Join(r.root, "worktrees", name)
	r.git(r.app, "worktree", "add", "-q", "-b", name, tree, "origin/main")
	r.git(tree, "submodule", "update", "-q", "--init")
	r.write(filepath.Join(tree, "work-"+name), "work")
	r.write(filepath.Join(tree, "node_modules", "dep", "index.js"), "1")
	r.git(tree, "add", ".")
	r.git(tree, "commit", "-q", "-m", name)
	r.git(tree, "push", "-q", "origin", name+":main")
	r.old(tree)
	return tree
}

func (r *treeRig) gitDir(tree string) string {
	return filepath.Join(r.app, ".git", "worktrees", filepath.Base(tree))
}

func (r *treeRig) old(tree string) {
	age(r.t, tree, 48*time.Hour)
	age(r.t, r.gitDir(tree), 48*time.Hour)
}

func (r *treeRig) look() Look {
	return Look{Root: r.root, Home: r.home,
		Sessions: func() ([]SessionPlace, error) { return r.sessions, r.sessionsErr },
		Holders: func() (Usage, error) {
			r.reads++
			if r.reads > 1 && r.beforeSecond != nil {
				r.beforeSecond()
			}
			return r.usage, r.holdersErr
		}}
}

func (r *treeRig) round(take bool) map[string]Verdict {
	r.t.Helper()
	r.reads = 0
	run := Plan
	if take {
		run = Collect
	}
	round, err := run(context.Background(), r.look())
	if err != nil {
		r.t.Fatal(err)
	}
	byName := map[string]Verdict{}
	for _, v := range round.Worktrees {
		byName[filepath.Base(v.Path)] = v
	}
	return byName
}

func (r *treeRig) there(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestAFinishedWorktreeGoesToTheTrashAndComesBack(t *testing.T) {
	r := newTreeRig(t)
	if v := r.round(false)["done"]; !v.Takes || v.Bytes == 0 || !r.there(r.tree) {
		t.Fatalf("plan: %+v", v)
	}
	if v := r.round(true)["done"]; !v.Takes || v.Why != ReasonWorktree {
		t.Fatalf("round: %+v", v)
	}
	if r.there(r.tree) || r.there(r.gitDir(r.tree)) {
		t.Fatal("the worktree or its git folder is still there")
	}
	// Its branch stays, and is free for another worktree meanwhile.
	other := filepath.Join(r.home, "again")
	r.git(r.app, "worktree", "prune")
	r.git(r.app, "worktree", "add", "-q", other, "done")
	r.git(r.app, "worktree", "remove", "--force", other)

	items, err := List(r.root)
	if err != nil || len(items) != 1 || items[0].Kind != KindWorktree || !items[0].Moved {
		t.Fatalf("trash = %+v, %v", items, err)
	}
	if _, err := Restore(r.root, items[0].ID); err != nil {
		t.Fatal(err)
	}
	if out := r.git(r.tree, "status", "--porcelain", "--ignore-submodules=none"); out != "" {
		t.Fatalf("restored tree is not clean: %s", out)
	}
	if head := r.git(filepath.Join(r.tree, "vendor", "lib"), "rev-parse", "HEAD"); head == "" {
		t.Fatal("restored submodule has no commit")
	}
	if v := r.round(true)["done"]; v.Takes || !strings.HasPrefix(v.Why, "changed less than an hour ago") {
		t.Fatalf("right after a restore: %+v", v)
	}
}

func TestATrashedWorktreeIsDeletedWithItsGitFolder(t *testing.T) {
	r := newTreeRig(t)
	r.round(true)
	items, _ := List(r.root)
	if deleted, _, err := Finalize(r.root, time.Now().Add(TrashGrace+time.Minute)); err != nil || len(deleted) != 1 {
		t.Fatalf("deleted %+v, %v", deleted, err)
	}
	if r.there(items[0].Path) || r.there(items[0].gitPath()) {
		t.Fatal("the trash still holds it")
	}
	if out := r.git(r.app, "branch", "--list", "done"); !strings.Contains(out, "done") {
		t.Fatalf("branch is gone: %q", out)
	}
	if out := r.git(r.app, "worktree", "list"); strings.Contains(out, r.tree) {
		t.Fatalf("still registered: %s", out)
	}
}

// Where the git folder could not move with the tree, deleting the item
// deletes it in its repository, and only while it is still that tree's.
func TestAGitFolderThatStayedIsDeletedWithItsTree(t *testing.T) {
	r := newTreeRig(t)
	r.round(true)
	items, _ := List(r.root)
	if err := os.MkdirAll(filepath.Dir(items[0].GitDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(items[0].gitPath(), items[0].GitDir); err != nil {
		t.Fatal(err)
	}
	if err := removeGitDir(Item{GitDir: items[0].GitDir, Original: r.tree + "-other", Path: items[0].Path}); err != nil || !r.there(items[0].GitDir) {
		t.Fatalf("another tree's git folder was deleted (%v)", err)
	}
	if _, _, err := Finalize(r.root, time.Now().Add(TrashGrace+time.Minute)); err != nil {
		t.Fatal(err)
	}
	if r.there(items[0].GitDir) {
		t.Fatal("its git folder is still in the repository")
	}
}

func TestRestoreNeverReplacesANewWorktreeOfThatName(t *testing.T) {
	r := newTreeRig(t)
	r.round(true)
	r.git(r.app, "worktree", "add", "-q", "--detach", filepath.Join(r.home, "done"), "origin/main") // git names it done
	items, _ := List(r.root)
	if _, err := Restore(r.root, items[0].ID); err == nil || !strings.Contains(err.Error(), "another worktree of that name") {
		t.Fatalf("restore: %v", err)
	}
	if r.there(r.tree) || !r.there(items[0].Path) || !r.there(items[0].gitPath()) {
		t.Fatal("a refused restore moved something")
	}
}

// Each case breaks one condition of a finished worktree.
func TestAWorktreeStaysAndSaysWhy(t *testing.T) {
	lib := func(r *treeRig) string { return filepath.Join(r.tree, "vendor", "lib") }
	cases := []struct {
		name  string
		setup func(r *treeRig)
		why   string
	}{
		{"changed file", func(r *treeRig) { r.write(filepath.Join(r.tree, "file"), "mine") }, "1 changed or untracked file"},
		{"untracked files", func(r *treeRig) {
			r.write(filepath.Join(r.tree, "a"), "")
			r.write(filepath.Join(r.tree, "b"), "")
		}, "2 changed or untracked files"},
		{"staged file", func(r *treeRig) {
			r.write(filepath.Join(r.tree, "a"), "")
			r.git(r.tree, "add", "a")
		}, "1 changed or untracked file"},
		{"untracked file that git is told to hide", func(r *treeRig) {
			r.write(filepath.Join(r.tree, "a"), "")
			r.git(r.tree, "config", "status.showUntrackedFiles", "no")
		}, "1 changed or untracked file"},
		{"untracked file in a submodule git is told to ignore", func(r *treeRig) {
			r.write(filepath.Join(lib(r), "a"), "")
			r.git(r.tree, "config", "submodule.vendor/lib.ignore", "all")
			r.git(r.tree, "config", "diff.ignoreSubmodules", "all")
		}, "1 changed or untracked file"},
		{"commit not pushed", func(r *treeRig) { r.git(r.tree, "commit", "-q", "--allow-empty", "-m", "x") }, "1 commit not pushed"},
		{"pushed, not merged", func(r *treeRig) {
			r.git(r.tree, "commit", "-q", "--allow-empty", "-m", "x")
			r.git(r.tree, "push", "-q", "origin", "done")
		}, "pushed, but not merged into origin/main"},
		{"commit of a submodule not pushed", func(r *treeRig) {
			r.git(lib(r), "checkout", "-q", "-b", "side")
			r.git(lib(r), "commit", "-q", "--allow-empty", "-m", "x")
			r.git(lib(r), "checkout", "-q", "--detach", "origin/main")
		}, "1 commit not pushed in vendor/lib"},
		{"stash in a submodule", func(r *treeRig) {
			r.write(filepath.Join(lib(r), "file"), "mine")
			r.git(lib(r), "stash", "-q")
		}, "2 commits not pushed in vendor/lib"},
		{"commit of a submodule whose files are gone", func(r *treeRig) {
			r.git(lib(r), "commit", "-q", "--allow-empty", "-m", "x")
			r.git(r.tree, "submodule", "deinit", "-q", "-f", "vendor/lib")
		}, "1 commit not pushed in vendor/lib"},
		{"merge not finished", func(r *treeRig) { r.write(filepath.Join(r.gitDir(r.tree), "MERGE_HEAD"), "") }, "a merge is not finished"},
		{"locked", func(r *treeRig) { r.git(r.app, "worktree", "lock", "--reason", "for the demo", r.tree) }, "locked with git worktree lock for the demo"},
		{"kept", func(r *treeRig) {
			if _, err := AddKeep(r.root, r.tree, "u", time.Now().Add(48*time.Hour), "the demo", time.Now()); err != nil {
				r.t.Fatal(err)
			}
		}, "kept until "},
		{"a keep that cannot be read", func(r *treeRig) { r.write(filepath.Join(r.root, "gc", "keep", "x.json"), "{") }, "cannot read what is kept"},
		{"a Session in it", func(r *treeRig) {
			r.sessions = []SessionPlace{{ID: "mh-1", Name: "fix-it", Cwd: filepath.Join(r.tree, "vendor")}}
		}, "Session fix-it works in it"},
		{"made by a Session that still runs", func(r *treeRig) {
			r.write(filepath.Join(r.root, "agent-events", "owned-worktrees.json"), `{"mh-1":["`+r.tree+`"]}`)
			r.sessions = []SessionPlace{{ID: "mh-1", Name: "lead", Cwd: r.app}}
		}, "Session lead, which made it, still runs"},
		{"who made it cannot be read", func(r *treeRig) { r.write(filepath.Join(r.root, "agent-events", "owned-worktrees.json"), `[`) }, "cannot read which Session made it"},
		{"Sessions cannot be read", func(r *treeRig) { r.sessionsErr = errors.New("no daemon") }, "cannot read which Sessions run"},
		{"a process holds a file", func(r *treeRig) {
			r.usage = newUsage(map[string]int{filepath.Join(r.tree, "node_modules/dep/index.js"): 42})
		}, "process 42 uses it"},
		{"processes cannot be read", func(r *treeRig) { r.holdersErr = errors.New("no /proc") }, "cannot read which processes use it"},
		{"a service runs from it", func(r *treeRig) {
			r.write(filepath.Join(r.home, ".config/systemd/user/nightly.service"), "[Service]\nWorkingDirectory=%h/state/worktrees/done/app\n")
		}, "nightly.service runs from it"},
		{"a trigger runs from it", func(r *treeRig) {
			dir := filepath.Join(r.root, "triggers")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				r.t.Fatal(err)
			}
			db, err := sqlitedb.Open(filepath.Join(dir, "triggers.db"))
			if err == nil {
				_, err = db.Exec(`CREATE TABLE trg_item (id TEXT PRIMARY KEY, body TEXT NOT NULL); INSERT INTO trg_item VALUES('1', '{"title":"daily","check":"` + r.tree + `/check.sh"}')`)
			}
			if err != nil {
				r.t.Fatal(err)
			}
			_ = db.Close()
		}, "trigger daily runs from it"},
		{"the remote's default branch is not known", func(r *treeRig) { r.git(r.app, "remote", "set-head", "origin", "-d") }, "the default branch of origin is not known here"},
		{"its git folder is gone", func(r *treeRig) {
			if err := os.RemoveAll(r.gitDir(r.tree)); err != nil {
				r.t.Fatal(err)
			}
		}, "cannot read its repository"},
		{"its index is broken", func(r *treeRig) { r.write(filepath.Join(r.gitDir(r.tree), "index"), "not an index") }, "cannot read"},
		{"a submodule without its git file", func(r *treeRig) {
			if err := os.Remove(filepath.Join(lib(r), ".git")); err != nil {
				r.t.Fatal(err)
			}
		}, ""},
		{"a folder that cannot be read", func(r *treeRig) {
			if os.Getuid() == 0 {
				r.t.Skip("root reads everything")
			}
			dir := filepath.Join(r.tree, "node_modules", "dep")
			if err := os.Chmod(dir, 0); err != nil {
				r.t.Fatal(err)
			}
			r.t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		}, "cannot read it"},
		{"an untracked folder git only warns about", func(r *treeRig) {
			if os.Getuid() == 0 {
				r.t.Skip("root reads everything")
			}
			dir := filepath.Join(r.tree, "drafts")
			r.write(filepath.Join(dir, "a"), "x")
			r.old(r.tree)
			if err := os.Chmod(dir, 0); err != nil {
				r.t.Fatal(err)
			}
			r.t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		}, "cannot read its changes: warning: could not open directory"},
		{"another repository in a folder git ignores", func(r *treeRig) {
			nested := filepath.Join(r.tree, "node_modules", "tool")
			r.git(r.tree, "init", "-q", nested)
			r.git(nested, "commit", "-q", "--allow-empty", "-m", "only here")
		}, "1 commit not pushed in node_modules/tool"},
		{"a worktree of its submodule elsewhere", func(r *treeRig) {
			r.git(lib(r), "worktree", "add", "-q", "--detach", filepath.Join(r.home, "elsewhere"))
		}, "another worktree belongs to vendor/lib"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newTreeRig(t)
			c.setup(r)
			if r.there(r.gitDir(r.tree)) {
				r.old(r.tree)
			}
			v := r.round(true)["done"]
			if v.Takes || !strings.HasPrefix(v.Why, c.why) || v.Why == "" || strings.Contains(v.Why, "\n") {
				t.Fatalf("takes %v, why %q; want %q", v.Takes, v.Why, c.why)
			}
			if !r.there(r.tree) {
				t.Fatal("it was taken")
			}
		})
	}
}

// 31 Dec 2026: one tree's submodule borrowed the objects of another's. The
// first tree went, and the second one's git status, broken by that, printed
// nothing, which was taken for clean.
func TestAWorktreeWhoseObjectsAreBorrowedStays(t *testing.T) {
	r := newTreeRig(t)
	lender := filepath.Join(r.gitDir(r.tree), "modules", "vendor", "lib", "objects")
	borrower := r.addTree("review")
	alternates := filepath.Join(r.gitDir(borrower), "modules", "vendor", "lib", "objects", "info", "alternates")
	r.write(alternates, lender+"\n")
	objects := filepath.Dir(filepath.Dir(alternates))
	for _, name := range []string{"pack"} {
		if err := os.RemoveAll(filepath.Join(objects, name)); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(objects)
	for _, entry := range entries {
		if len(entry.Name()) == 2 {
			_ = os.RemoveAll(filepath.Join(objects, entry.Name()))
		}
	}
	r.old(borrower)
	r.git(borrower, "status") // it reads, through the lender

	// The borrower is in use, so only the loan keeps the lender.
	r.usage = newUsage(map[string]int{borrower: 7})
	got := r.round(true)
	if v := got["done"]; v.Takes || !strings.HasPrefix(v.Why, "another repository borrows its git objects: ") {
		t.Fatalf("lender: %+v", v)
	}
	r.usage = Usage{}

	// A clone in a Session's scratch borrows from the tree the same way.
	r.write(alternates, "")
	scratch := filepath.Join(r.root, "t", "abc", "copy")
	r.git(r.app, "clone", "-q", "--shared", filepath.Join(r.tree, "vendor", "lib"), scratch)
	if v := r.round(true)["done"]; v.Takes || !strings.Contains(v.Why, scratch) {
		t.Fatalf("lender of a scratch clone: %+v", v)
	}

	// With the lender's objects gone the borrower cannot be read, and stays.
	r.write(alternates, lender+"\n")
	r.old(borrower)
	if err := os.Rename(lender, lender+".gone"); err != nil {
		t.Fatal(err)
	}
	if v := r.round(true)["review"]; v.Takes || !strings.HasPrefix(v.Why, "cannot read") {
		t.Fatalf("broken borrower: %+v", v)
	}
	if !r.there(borrower) || !r.there(r.tree) {
		t.Fatal("a tree was taken")
	}
}

// Both trees are finished and one borrows from the other: the borrower may
// go, and the lender goes a round later.
func TestALenderGoesAfterItsBorrower(t *testing.T) {
	r := newTreeRig(t)
	borrower := r.addTree("review")
	r.write(filepath.Join(r.gitDir(borrower), "modules/vendor/lib/objects/info/alternates"), filepath.Join(r.gitDir(r.tree), "modules/vendor/lib/objects")+"\n")
	r.old(borrower)
	got := r.round(true)
	if got["done"].Takes || !got["review"].Takes {
		t.Fatalf("first round: %+v", got)
	}
	if got = r.round(true); !got["done"].Takes {
		t.Fatalf("second round: %+v", got)
	}
}

// Trees share a .venv by link, and a submodule folder copied from another
// tree keeps the .git file that names that tree's git folder.
func TestAWorktreeAnotherFolderLinksIntoStays(t *testing.T) {
	r := newTreeRig(t)
	other := filepath.Join(r.root, "worktrees", "other", "app")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(other, ".venv")
	if err := os.Symlink(filepath.Join(r.tree, "node_modules"), link); err != nil {
		t.Fatal(err)
	}
	if v := r.round(true)["done"]; v.Takes || v.Why != "another folder links into it: "+link {
		t.Fatalf("%+v", v)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(other, "lib", ".git")
	r.write(copied, "gitdir: "+filepath.Join(r.gitDir(r.tree), "modules", "vendor", "lib")+"\n")
	if v := r.round(true)["done"]; v.Takes || v.Why != "another folder uses its git folder: "+copied {
		t.Fatalf("%+v", v)
	}
}

func TestOnlyWorktreesUnderTheRootAreJudged(t *testing.T) {
	r := newTreeRig(t)
	root := WorktreeRoot(r.root)
	r.git(r.app, "clone", "-q", filepath.Join(r.remotes, "app"), filepath.Join(root, "clone"))
	r.write(filepath.Join(root, "notes", "a.txt"), "x")
	r.write(filepath.Join(root, "file"), "x")
	outside := filepath.Join(r.home, "outside")
	r.git(r.app, "worktree", "add", "-q", "--detach", outside, "origin/main")
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	age(t, outside, 48*time.Hour)
	for _, name := range []string{"clone", "notes", "file"} {
		age(t, filepath.Join(root, name), 48*time.Hour)
	}
	got := r.round(true)
	for name, why := range map[string]string{"clone": "a clone of its own", "notes": "not a git worktree", "file": "not a git worktree", "link": "not a git worktree"} {
		if v := got[name]; v.Takes || !strings.HasPrefix(v.Why, why) {
			t.Fatalf("%s: %+v", name, v)
		}
	}
	if !got["done"].Takes || !r.there(outside) || !r.there(r.app) || len(got) != 5 {
		t.Fatalf("round = %+v", got)
	}
}

func TestAWorktreeTouchedTodayStays(t *testing.T) {
	r := newTreeRig(t)
	recent := time.Now().Add(-5 * time.Hour)
	if err := os.Chtimes(filepath.Join(r.tree, "node_modules", "dep", "index.js"), recent, recent); err != nil {
		t.Fatal(err)
	}
	if v := r.round(true)["done"]; v.Takes || v.Why != "changed 5 h ago (node_modules/dep/index.js)" {
		t.Fatalf("%+v", v)
	}
	r.old(r.tree)
	if err := os.Chtimes(filepath.Join(r.gitDir(r.tree), "index"), recent, recent); err != nil {
		t.Fatal(err)
	}
	if v := r.round(true)["done"]; v.Takes || v.Why != "changed 5 h ago" {
		t.Fatalf("%+v", v)
	}
	// Its own look moves no date that the next look would take for work.
	r.old(r.tree)
	r.round(false)
	if v := r.round(true)["done"]; !v.Takes {
		t.Fatalf("after a plan: %+v", v)
	}
}

func TestAWorktreeSomebodyEntersDuringTheRoundStays(t *testing.T) {
	r := newTreeRig(t)
	r.beforeSecond = func() { r.usage = newUsage(map[string]int{r.tree: 9}) }
	if v := r.round(true)["done"]; v.Takes || v.Why != "process 9 uses it" || !r.there(r.tree) {
		t.Fatalf("%+v", v)
	}
}

func TestARoundThatRanOutOfTimeTakesNothingItDidNotSee(t *testing.T) {
	r := newTreeRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	round, err := Collect(ctx, r.look())
	if err != nil || len(round.Worktrees) != 1 || round.Worktrees[0].Why != NotLooked || !r.there(r.tree) {
		t.Fatalf("%+v, %v", round, err)
	}
}

// A keep that ends gives a worktree back to its rule; it is not trashed for
// that, as a path in t/ is.
func TestAWorktreeWhoseKeepEndedIsJudgedAgain(t *testing.T) {
	r := newTreeRig(t)
	r.write(filepath.Join(r.tree, "mine"), "not committed")
	if _, err := AddKeep(r.root, r.tree, OwnerBrain, time.Now().Add(time.Hour), "the demo", time.Now()); err != nil {
		t.Fatal(err)
	}
	if ended, err := ExpireKeeps(r.root, time.Now().Add(2*time.Hour)); err != nil || len(ended) != 1 {
		t.Fatalf("ended %v, %v", ended, err)
	}
	if !r.there(filepath.Join(r.tree, "mine")) {
		t.Fatal("the end of its keep trashed it")
	}
}

func TestWhyTellsAWorktreesReason(t *testing.T) {
	r := newTreeRig(t)
	r.write(filepath.Join(r.tree, "a"), "")
	r.old(r.tree)
	r.round(true)
	why, err := WhyPath(WhyLookup{Root: r.root}, filepath.Join(r.tree, "file"))
	if err != nil || len(why.Chain) != 2 || why.Chain[1].State != "stays: 1 changed or untracked file" {
		t.Fatalf("%+v, %v", why, err)
	}
}

func TestReadHoldersSeesAnotherProcess(t *testing.T) {
	dir := filepath.Join(resolved(t.TempDir()), "é ü")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sleep", "60")
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	usage, err := ReadHolders()
	if err != nil {
		t.Fatal(err)
	}
	if pid, ok := usage.Uses(dir); !ok || pid != cmd.Process.Pid {
		t.Fatalf("Uses = %d, %v; want %d", pid, ok, cmd.Process.Pid)
	}
}

func TestARoundIsDueAFewTimesADay(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	if !RoundDue(root, now) {
		t.Fatal("the first round is due")
	}
	if _, err := Collect(context.Background(), Look{Root: root, Home: root, Now: func() time.Time { return now }}); err != nil {
		t.Fatal(err)
	}
	if RoundDue(root, now.Add(RoundEvery-time.Minute)) || !RoundDue(root, now.Add(RoundEvery)) {
		t.Fatal("the next one is due after RoundEvery")
	}
}

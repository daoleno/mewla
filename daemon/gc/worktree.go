package gc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/sqlitedb"
	"github.com/daoleno/mewla/daemon/statedir"
)

// A Worker's git worktree under the state root goes to the trash once its
// work is in the remote's default branch and nobody uses it. Every condition
// must be read and hold; what cannot be read counts as not holding. Its branch
// stays in the repository, and nothing is fetched: a remote branch that is
// behind only makes a tree stay longer.
//
// A linked worktree is two folders: the tree, and its git folder in the
// repository (<common>/worktrees/<name>), which holds its HEAD, its index and
// its submodules' repositories. Both go to the trash and both come back. With
// the second one gone from the repository the branch can be checked out
// elsewhere, and a git worktree prune in between destroys nothing.
const (
	KindWorktree = "worktree"
	// WorktreeGrace is how long nothing may have been touched in a worktree.
	WorktreeGrace = 24 * time.Hour
	// ReasonWorktree is the trash reason of a worktree.
	ReasonWorktree = "its work is in the remote's default branch; clean and untouched for 24 h"
)

// WorktreeRoot is where Workers keep git worktrees.
func WorktreeRoot(stateRoot string) string { return filepath.Join(stateRoot, "worktrees") }

// WorktreeOf is the worktree under the state root that path is or is in.
func WorktreeOf(stateRoot, path string) (string, bool) {
	root := WorktreeRoot(resolved(stateRoot))
	path, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	path = statedir.Canonical(path) // it may be gone
	if !within(path, root) {
		return "", false
	}
	rel, _ := filepath.Rel(root, path)
	return filepath.Join(root, strings.Split(rel, string(filepath.Separator))[0]), true
}

// WorktreesMade are the worktrees each Session made with its own commands, by
// Session id, as the daemon recorded them (cmd/mewla/unasked.go).
func WorktreesMade(stateRoot string) (map[string][]string, error) {
	raw, err := os.ReadFile(filepath.Join(stateRoot, "agent-events", "owned-worktrees.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	made := map[string][]string{}
	return made, json.Unmarshal(raw, &made)
}

// treeJudge holds what one round reads once for every tree.
type treeJudge struct {
	look     Look
	now      time.Time
	keeps    []Keep
	sessions []SessionPlace
	made     map[string]string // worktree -> the live Session that made it
	usage    Usage
	services []service
	unread   string // why nothing can be told of any tree, "" when it can
	loans    func() ([]loan, error)
}

func worktreeRound(ctx context.Context, l Look, take bool) ([]Verdict, error) {
	root := WorktreeRoot(l.Root)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) || err == nil && len(entries) == 0 {
		return []Verdict{}, nil
	}
	if err != nil {
		return []Verdict{}, err
	}
	paths := make([]string, len(entries))
	for i, entry := range entries {
		paths[i] = filepath.Join(root, entry.Name())
	}
	// What the last round had no time for comes first.
	waited := map[string]bool{}
	if last, ok := LastRound(l.Root); ok {
		for _, v := range last.Worktrees {
			waited[v.Path] = v.Why == NotLooked
		}
	}
	sort.SliceStable(paths, func(a, b int) bool { return waited[paths[a]] && !waited[paths[b]] })

	j := newTreeJudge(l, paths)
	verdicts := make([]Verdict, 0, len(paths))
	due := map[int]repo{} // by index in verdicts
	for _, path := range paths {
		v := Verdict{Path: path}
		if ctx.Err() != nil {
			v.Why = NotLooked
			verdicts = append(verdicts, v)
			continue
		}
		r, bytes, why := j.judge(ctx, path)
		if ctx.Err() != nil && why != "" {
			why = NotLooked
		}
		v.Bytes, v.Why = bytes, why
		if why == "" {
			v.Takes, v.Why = true, ReasonWorktree
			due[len(verdicts)] = r
		}
		verdicts = append(verdicts, v)
	}
	if !take || len(due) == 0 {
		return verdicts, nil
	}
	// Reading the trees took minutes: ask again who uses them, right before
	// they move.
	again := newTreeJudge(l, nil)
	var errs []error
	for i := range verdicts {
		r, ok := due[i]
		if !ok {
			continue
		}
		v := &verdicts[i]
		why := again.unread
		if why == "" {
			why = again.used(v.Path)
		}
		if why == "" {
			why = again.touched(r)
		}
		if why == "" {
			if _, err := trash(l.Root, Item{Kind: KindWorktree, Original: v.Path, Reason: ReasonWorktree, GitDir: r.gitDir, Bytes: v.Bytes}, l.now()); err != nil {
				errs = append(errs, err)
				why = "it could not be moved to the trash: " + err.Error()
			}
		}
		if why != "" {
			v.Takes, v.Why = false, why
		}
	}
	return verdicts, errors.Join(errs...)
}

func newTreeJudge(l Look, paths []string) *treeJudge {
	j := &treeJudge{look: l, now: l.now(), made: map[string]string{}}
	unread := func(what string, err error) {
		if err != nil && j.unread == "" {
			j.unread = "cannot read " + what + ": " + err.Error()
		}
	}
	var err error
	j.keeps, err = readKeeps(l.Root)
	unread("what is kept", err)
	j.sessions, err = l.sessions()
	unread("which Sessions run", err)
	j.sessions = slices.Clone(j.sessions)
	for i, s := range j.sessions {
		if s.Cwd != "" {
			j.sessions[i].Cwd = resolved(s.Cwd)
		}
	}
	made, err := WorktreesMade(l.Root)
	unread("which Session made it", err)
	for _, s := range j.sessions {
		if s.Brain {
			continue
		}
		for _, path := range made[s.ID] {
			if tree, ok := WorktreeOf(l.Root, path); ok {
				j.made[tree] = s.Name
			}
		}
	}
	j.usage, err = l.holders()
	unread("which processes use it", err)
	j.services, err = readServices(l.Home, l.Root)
	unread("what runs as a service", err)

	var loans []loan
	var loansErr error
	read := false
	j.loans = func() ([]loan, error) {
		if !read {
			read = true
			loans, loansErr = j.readLoans(paths)
		}
		return loans, loansErr
	}
	return j
}

// judge says why the worktree at path stays; "" when every condition holds.
// The cheap questions come first, the walk of the whole tree last.
func (j *treeJudge) judge(ctx context.Context, path string) (r repo, bytes int64, why string) {
	cannot := func(what string, err error) (repo, int64, string) {
		return r, 0, "cannot read " + what + ": " + err.Error()
	}
	info, err := os.Lstat(path)
	if err != nil {
		return cannot("it", err)
	}
	dotGit, err := os.Lstat(filepath.Join(path, ".git"))
	switch {
	case !info.IsDir() || errors.Is(err, os.ErrNotExist):
		return r, 0, "not a git worktree"
	case err != nil:
		return cannot("it", err)
	case dotGit.IsDir():
		return r, 0, "a clone of its own, not a worktree: its branches would go with it"
	case j.unread != "":
		return r, 0, j.unread
	}
	if why := j.used(path); why != "" {
		return r, 0, why
	}
	if r, err = openRepo(ctx, path); err != nil {
		return cannot("its repository", err)
	}
	if !r.linked() || filepath.Dir(r.gitDir) != filepath.Join(r.common, "worktrees") {
		return r, 0, "not a git worktree"
	}
	if why := j.touched(r); why != "" {
		return r, 0, why
	}
	if raw, err := os.ReadFile(filepath.Join(r.gitDir, "locked")); err == nil {
		return r, 0, strings.TrimSpace("locked with git worktree lock " + firstLine(string(raw)))
	} else if !errors.Is(err, os.ErrNotExist) {
		return cannot("its lock", err)
	}
	// Its commits.
	head, err := readGit(ctx, path, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return cannot("its commit", err)
	}
	branch, err := r.defaultBranch(ctx)
	if err != nil {
		return r, 0, err.Error()
	}
	merged, err := r.contains(ctx, branch, head)
	if err != nil {
		return cannot("whether it is merged", err)
	}
	if !merged {
		n, err := unpushed(ctx, r.gitDir, true)
		if err != nil {
			return cannot("its commits", err)
		}
		if n > 0 {
			return r, 0, plural(n, "commit") + " not pushed"
		}
		return r, 0, "pushed, but not merged into " + strings.TrimPrefix(branch, "refs/remotes/")
	}
	// Its files, and those of its submodules.
	if why := inHand(ctx, r, ""); why != "" {
		return r, 0, why
	}
	looked := map[string]bool{}
	modules, err := gitDirsUnder(filepath.Join(r.gitDir, "modules"))
	if err != nil {
		return cannot("its submodules", err)
	}
	for _, dir := range modules {
		if why := judgeModule(ctx, r, dir, looked); why != "" {
			return r, 0, why
		}
	}
	loans, err := j.loans()
	if err != nil {
		return cannot("what else needs it", err)
	}
	for _, l := range loans {
		if r.holds(l.from) && !r.holds(l.to) {
			return r, 0, l.what + ": " + l.to
		}
	}
	bytes, nested, why := j.walk(path)
	if why != "" {
		return r, 0, why
	}
	// Repositories git status does not speak of, in a folder it ignores.
	for _, dir := range nested {
		if why := judgeNested(ctx, r, dir, looked); why != "" {
			return r, 0, why
		}
	}
	return r, bytes, ""
}

// holds reports whether path is in the tree or in its git folder.
func (r repo) holds(path string) bool {
	return path == r.top || within(path, r.top) || path == r.gitDir || within(path, r.gitDir)
}

// used says who still needs the tree at path, "" for nobody.
func (j *treeJudge) used(path string) string {
	for _, k := range j.keeps {
		if k.Moved == "" && (k.Path == path || within(k.Path, path) || within(path, k.Path)) {
			return "kept until " + k.Until.Local().Format("2006-01-02") + ": " + k.Why
		}
	}
	for _, s := range j.sessions {
		if s.Cwd == path || within(s.Cwd, path) {
			return "Session " + s.Name + " works in it"
		}
	}
	if name, ok := j.made[path]; ok {
		return "Session " + name + ", which made it, still runs"
	}
	if pid, used := j.usage.Uses(path); used {
		return "process " + itoa(pid) + " uses it"
	}
	for _, s := range j.services {
		if s.names(path) {
			return s.name + " runs from it"
		}
	}
	return ""
}

// touched looks at the few files that any work in the tree moves, before the
// whole tree is walked.
func (j *treeJudge) touched(r repo) string {
	for _, path := range []string{r.top, filepath.Join(r.gitDir, "HEAD"), filepath.Join(r.gitDir, "index"), filepath.Join(r.gitDir, "ORIG_HEAD")} {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "cannot read it: " + err.Error()
		}
		if why := j.recent(info.ModTime(), ""); why != "" {
			return why
		}
	}
	return ""
}

// recent says when at is inside the grace, "" when it is not.
func (j *treeJudge) recent(at time.Time, name string) string {
	age := j.now.Sub(at)
	if age >= WorktreeGrace {
		return ""
	}
	if name != "" {
		name = " (" + name + ")"
	}
	switch {
	case age < -time.Hour:
		return "a file in it is dated " + at.Local().Format("2006-01-02") + ", in the future" + name
	case age < time.Hour:
		return "changed less than an hour ago" + name
	}
	return fmt.Sprintf("changed %d h ago%s", int(age.Hours()), name)
}

// walk reads the whole tree once: its size, whether anything in it changed
// within the grace, and the repositories inside it.
func (j *treeJudge) walk(root string) (bytes int64, nested []string, why string) {
	use := newDiskUse()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if why = j.recent(info.ModTime(), strings.TrimPrefix(rel, ".")); why != "" {
			return fs.SkipAll
		}
		use.add(info)
		if entry.Name() == ".git" && rel != ".git" {
			nested = append(nested, filepath.Dir(path))
		}
		return nil
	})
	if err != nil {
		return 0, nil, "cannot read it: " + err.Error()
	}
	return use.bytes, nested, why
}

// inHand says what of r is in no commit yet. name is where it lies in the
// tree, "" for the tree itself.
func inHand(ctx context.Context, r repo, name string) string {
	in := ""
	if name != "" {
		in = " in " + name
	}
	if op := r.unfinished(); op != "" {
		return "a " + op + " is not finished" + in
	}
	n, err := r.changes(ctx)
	if err != nil {
		return "cannot read its changes" + in + ": " + err.Error()
	}
	if n > 0 {
		return plural(n, "changed or untracked file") + in
	}
	return ""
}

// judgeModule judges one submodule's git folder of tree t: with or without
// its files in the tree, its commits must be on its remote. The folder its
// files are in is added to looked.
func judgeModule(ctx context.Context, t repo, dir string, looked map[string]bool) string {
	name, _ := filepath.Rel(filepath.Join(t.gitDir, "modules"), dir)
	cannot := func(err error) string { return "cannot read submodule " + name + ": " + err.Error() }
	top, err := readGit(ctx, dir, "--git-dir="+dir, "config", "--get", "core.worktree")
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		// Not set: git takes it away with the submodule's files. Files that
		// are there all the same are found by the walk.
		return judgeCommits(ctx, dir, name, false)
	case err != nil:
		return cannot(err)
	case !filepath.IsAbs(top):
		top = filepath.Join(dir, top)
	}
	entries, err := os.ReadDir(top)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return cannot(err)
	}
	if len(entries) > 0 {
		r, err := openRepo(ctx, top)
		if err != nil {
			return cannot(err)
		}
		if r.gitDir != dir {
			return cannot(errors.New("its files belong to " + r.gitDir))
		}
		if why := inHand(ctx, r, name); why != "" {
			return why
		}
		looked[r.top] = true
	}
	return judgeCommits(ctx, dir, name, false)
}

// judgeNested judges a repository the walk found in tree t, unless it was
// looked at as a submodule.
func judgeNested(ctx context.Context, t repo, dir string, looked map[string]bool) string {
	name, _ := filepath.Rel(t.top, dir)
	r, err := openRepo(ctx, dir)
	if err != nil {
		return "cannot read the repository in " + name + ": " + err.Error()
	}
	if looked[r.top] {
		return ""
	}
	if why := inHand(ctx, r, name); why != "" {
		return why
	}
	return judgeCommits(ctx, r.gitDir, name, r.linked())
}

// judgeCommits says why the git folder dir cannot go: commits on no remote,
// or worktrees of it elsewhere.
func judgeCommits(ctx context.Context, dir, name string, linked bool) string {
	n, err := unpushed(ctx, dir, linked)
	if err != nil {
		return "cannot read the commits of " + name + ": " + err.Error()
	}
	if n > 0 {
		return plural(n, "commit") + " not pushed in " + name
	}
	if linked {
		return ""
	}
	trees, err := os.ReadDir(filepath.Join(dir, "worktrees"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "cannot read the worktrees of " + name + ": " + err.Error()
	}
	if len(trees) > 0 {
		return "another worktree belongs to " + name
	}
	return ""
}

// readLoans finds what would break when a tree goes, where Workers leave
// such things: repositories that borrow objects (those the trees belong to
// with all their worktrees and submodules, the clones beside them, and what
// lies in Session scratch, keeps and the shared cache or is a Session's own
// folder), and links from one of those places into a tree (a .venv shared by
// link, a submodule folder copied with its .git file).
func (j *treeJudge) readLoans(paths []string) ([]loan, error) {
	repos := map[string]bool{}
	var loans []loan
	for _, path := range paths {
		loans = append(loans, linksIn(path, linkDepth, WorktreeRoot(j.look.Root))...)
		common, err := commonOf(filepath.Join(path, ".git"))
		if err != nil {
			continue // no repository, or a broken tree: it borrows nothing that still works
		}
		repos[common] = true
	}
	for _, dir := range []string{"t", filepath.Join("gc", "kept"), filepath.Join("gc", "cache")} {
		findRepos(filepath.Join(j.look.Root, dir), 4, repos)
		loans = append(loans, linksIn(filepath.Join(j.look.Root, dir), linkDepth, WorktreeRoot(j.look.Root))...)
	}
	for _, s := range j.sessions {
		for dir := s.Cwd; dir != "" && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			if common, err := commonOf(filepath.Join(dir, ".git")); err == nil {
				repos[common] = true
				break
			}
		}
	}
	for common := range repos {
		more, err := loansOf(common)
		if err != nil {
			return nil, err
		}
		loans = append(loans, more...)
	}
	return loans, nil
}

// linkDepth is how deep links are looked for. They are made by hand near the
// top; the depths of a tree are only walked for a tree that is about to go.
const linkDepth = 6

// linksIn lists the links at most depth folders below dir that lead into
// treesRoot, and the .git files there that name a git folder. A package
// manager's own folders link only within themselves.
func linksIn(dir string, depth int, treesRoot string) []loan {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var loans []loan
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		switch {
		case entry.Type()&os.ModeSymlink != 0:
			if target := resolved(path); within(target, treesRoot) {
				loans = append(loans, loan{what: "another folder links into it", from: target, to: path})
			}
		case entry.Name() == ".git":
			if entry.Type().IsRegular() {
				if target, err := gitFileTarget(path); err == nil {
					loans = append(loans, loan{what: "another folder uses its git folder", from: resolved(target), to: path})
				}
			}
		case entry.IsDir() && depth > 1 && entry.Name() != "node_modules" && entry.Name() != ".venv":
			loans = append(loans, linksIn(path, depth-1, treesRoot)...)
		}
	}
	return loans
}

// findRepos adds the repositories at most depth folders below dir. What it
// may not read holds no repository of ours that works.
func findRepos(dir string, depth int, found map[string]bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.Name() == ".git" {
			if common, err := commonOf(filepath.Join(dir, ".git")); err == nil {
				found[common] = true
			}
		}
	}
	if isGitDir(dir) {
		found[resolved(dir)] = true
		return
	}
	if depth == 0 {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != ".git" && entry.Name() != "node_modules" {
			findRepos(filepath.Join(dir, entry.Name()), depth-1, found)
		}
	}
}

// service is something the computer starts by itself: it may be between two
// runs, with no process that shows it uses a tree.
type service struct{ name, text string }

// names reports whether the service's definition names path. %h and ~ stand
// for the home folder there, so the end of the path decides.
func (s service) names(path string) bool {
	want := filepath.Base(filepath.Dir(path)) + "/" + filepath.Base(path)
	for rest := s.text; ; {
		i := strings.Index(rest, want)
		if i < 0 {
			return false
		}
		rest = rest[i+len(want):]
		if rest == "" || !strings.ContainsRune("-._", rune(rest[0])) && !isAlnum(rest[0]) {
			return true
		}
	}
}

func isAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// readServices reads the person's systemd units and LaunchAgents, and
// Mewla's own triggers.
func readServices(home, stateRoot string) ([]service, error) {
	var services []service
	for _, dir := range []string{filepath.Join(home, ".config", "systemd", "user"), filepath.Join(home, "Library", "LaunchAgents")} {
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil || entry.IsDir() {
				return err
			}
			switch filepath.Ext(path) {
			case ".service", ".timer", ".path", ".socket", ".conf", ".plist":
			default:
				return nil
			}
			raw, err := os.ReadFile(path)
			if errors.Is(err, os.ErrNotExist) {
				return nil // a link to a unit that is gone
			}
			if err != nil {
				return err
			}
			name, _ := filepath.Rel(dir, path)
			services = append(services, service{name: name, text: string(raw)})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	path := filepath.Join(stateRoot, "triggers", "triggers.db")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return services, nil
	}
	db, err := sqlitedb.Open(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT body FROM trg_item`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		// Only what it runs: what it once said may name any path.
		var t struct{ Title, Check, Cwd, Instruction string }
		if err := json.Unmarshal([]byte(body), &t); err != nil {
			return nil, err
		}
		services = append(services, service{name: "trigger " + t.Title, text: strings.Join([]string{t.Check, t.Cwd, t.Instruction}, "\n")})
	}
	return services, rows.Err()
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func plural(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return itoa(n) + " " + thing + "s"
}

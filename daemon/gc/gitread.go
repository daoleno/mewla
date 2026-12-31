package gc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/procspawn"
)

// gitTimeout bounds one git read on a host at full load.
const gitTimeout = 2 * time.Minute

// readGit runs a git command that only reads, in dir. An exit other than 0
// is an error, whatever was printed: an empty answer from a broken
// repository is not a clean one. So is a warning: git status exits 0 after
// "could not open directory", with what is in it left out.
func readGit(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	args = append([]string{"-C", dir, "-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull}, args...)
	cmd := procspawn.CommandContext(ctx, "gc git", "git", args...)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "LC_ALL=C",
		// A read never takes the index lock, nor moves the index's date, which
		// is one of the signs that somebody works there.
		"GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1",
		// A folder whose .git is gone must not answer for a repository above it.
		"GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	said := firstLine(stderr.String())
	switch {
	case err != nil && said != "":
		return "", fmt.Errorf("%s: %w", said, err)
	case err != nil:
		return "", err
	case said != "":
		return "", errors.New(said)
	}
	return strings.TrimRight(stdout.String(), "\n"), nil
}

// readGitCount is readGit for a command that prints one number.
func readGitCount(ctx context.Context, dir string, args ...string) (int, error) {
	out, err := readGit(ctx, dir, args...)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out)
}

// repo is one opened repository or worktree.
type repo struct {
	top    string // its working folder
	gitDir string // its own git folder: a linked worktree's is <common>/worktrees/<name>
	common string
}

func (r repo) linked() bool { return r.gitDir != r.common }

// openRepo opens the repository whose working folder is exactly dir.
func openRepo(ctx context.Context, dir string) (repo, error) {
	out, err := readGit(ctx, dir, "rev-parse", "--path-format=absolute", "--show-toplevel", "--absolute-git-dir", "--git-common-dir")
	if err != nil {
		return repo{}, err
	}
	lines := strings.Split(out, "\n")
	if len(lines) != 3 {
		return repo{}, fmt.Errorf("git named %d folders, not 3", len(lines))
	}
	r := repo{top: resolved(lines[0]), gitDir: resolved(lines[1]), common: resolved(lines[2])}
	if r.top != resolved(dir) {
		return repo{}, fmt.Errorf("it belongs to %s", r.top)
	}
	return r, nil
}

// changes counts what git status lists in r, submodules included and
// whatever the repository's own configuration would leave out.
func (r repo) changes(ctx context.Context) (int, error) {
	out, err := readGit(ctx, r.top, "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return 0, err
	}
	return strings.Count(out, "\x00"), nil
}

// unfinished is the git operation r is in the middle of, "" for none.
func (r repo) unfinished() string {
	for _, op := range []struct{ file, name string }{
		{"rebase-merge", "rebase"}, {"rebase-apply", "rebase"}, {"MERGE_HEAD", "merge"},
		{"CHERRY_PICK_HEAD", "cherry-pick"}, {"REVERT_HEAD", "revert"}, {"BISECT_LOG", "bisect"},
	} {
		if _, err := os.Lstat(filepath.Join(r.gitDir, op.file)); !errors.Is(err, os.ErrNotExist) {
			return op.name
		}
	}
	return ""
}

// unpushed counts the commits only gitDir has: reachable from its HEAD, a
// branch or the stash, and from no branch of a remote as last fetched. A
// linked worktree's branches and stash stay with its repository, so only its
// HEAD counts.
func unpushed(ctx context.Context, gitDir string, linked bool) (int, error) {
	// The work tree is named because a submodule's own may be gone, and git
	// would stop at that.
	args := []string{"--git-dir=" + gitDir, "--work-tree=" + gitDir, "rev-list", "--count", "HEAD"}
	if !linked {
		args = append(args, "--branches", "--glob=refs/stas[h]")
	}
	return readGitCount(ctx, gitDir, append(args, "--not", "--remotes")...)
}

// defaultBranch is the remote's default branch as last fetched
// (refs/remotes/origin/main): origin's, or the only remote's.
func (r repo) defaultBranch(ctx context.Context) (string, error) {
	out, err := readGit(ctx, r.top, "remote")
	if err != nil {
		return "", err
	}
	remotes := strings.Fields(out)
	name := ""
	for _, remote := range remotes {
		if remote == "origin" || len(remotes) == 1 {
			name = remote
		}
	}
	if name == "" {
		return "", errors.New("it has no remote origin")
	}
	branch, err := readGit(ctx, r.top, "symbolic-ref", "refs/remotes/"+name+"/HEAD")
	if err != nil {
		return "", fmt.Errorf("the default branch of %s is not known here (git remote set-head %s -a)", name, name)
	}
	return branch, nil
}

// contains reports whether branch has commit.
func (r repo) contains(ctx context.Context, branch, commit string) (bool, error) {
	_, err := readGit(ctx, r.top, "merge-base", "--is-ancestor", commit, branch)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

// gitDirsUnder finds the git folders below dir (a modules/ folder), never
// looking inside their objects. A folder that cannot be read is an error.
func gitDirsUnder(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var found []string
	if isGitDir(dir) {
		found = append(found, dir)
		// A submodule's own submodules, and its linked worktrees'.
		subs := []string{filepath.Join(dir, "modules")}
		trees, err := os.ReadDir(filepath.Join(dir, "worktrees"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		for _, tree := range trees {
			subs = append(subs, filepath.Join(dir, "worktrees", tree.Name(), "modules"))
		}
		for _, sub := range subs {
			more, err := gitDirsUnder(sub)
			if err != nil {
				return nil, err
			}
			found = append(found, more...)
		}
	}
	for _, entry := range entries {
		// A submodule named "lib/x" lies inside the git folder of one named
		// "lib": only git's own folders are passed over.
		if !entry.IsDir() || len(found) > 0 && gitOwnDirs[entry.Name()] {
			continue
		}
		more, err := gitDirsUnder(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		found = append(found, more...)
	}
	return found, nil
}

// gitOwnDirs are the folders git itself makes in a git folder.
var gitOwnDirs = map[string]bool{"objects": true, "refs": true, "logs": true, "hooks": true, "info": true, "lfs": true,
	"modules": true, "worktrees": true, "branches": true, "rr-cache": true, "reftable": true}

func isGitDir(dir string) bool {
	head, err := os.Stat(filepath.Join(dir, "HEAD"))
	if err != nil || !head.Mode().IsRegular() {
		return false
	}
	objects, err := os.Stat(filepath.Join(dir, "objects"))
	return err == nil && objects.IsDir()
}

// commonOf is the repository a .git entry (a folder, or the file a linked
// worktree or a submodule has) belongs to, read without git.
func commonOf(dotGit string) (string, error) {
	info, err := os.Stat(dotGit)
	if err != nil {
		return "", err
	}
	dir := dotGit
	if info.Mode().IsRegular() {
		if dir, err = gitFileTarget(dotGit); err != nil {
			return "", err
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "commondir"))
	if errors.Is(err, os.ErrNotExist) {
		if _, err := os.Stat(dir); err != nil {
			return "", err
		}
		return resolved(dir), nil
	}
	if err != nil {
		return "", err
	}
	common := strings.TrimSpace(string(raw))
	if !filepath.IsAbs(common) {
		common = filepath.Join(dir, common)
	}
	return resolved(common), nil
}

// gitFileTarget is the git folder a .git file names.
func gitFileTarget(dotGit string) (string, error) {
	raw, err := os.ReadFile(dotGit)
	if err != nil {
		return "", err
	}
	target, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir: ")
	if !ok {
		return "", fmt.Errorf("%s names no git folder", dotGit)
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(dotGit), target)
	}
	return target, nil
}

// loan is something that breaks when from goes.
type loan struct {
	what string // in the words of a verdict
	from string // what it needs
	to   string // where it is
}

// loansOf lists what the repository common and everything inside it (its
// submodules, its worktrees' submodules) borrow.
func loansOf(common string) ([]loan, error) {
	dirs, err := gitDirsUnder(common)
	if err != nil {
		return nil, err
	}
	var loans []loan
	for _, dir := range dirs {
		objects := filepath.Join(dir, "objects")
		raw, err := os.ReadFile(filepath.Join(objects, "info", "alternates"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if strings.HasPrefix(line, `"`) {
				if unquoted, err := strconv.Unquote(line); err == nil {
					line = unquoted
				}
			}
			if !filepath.IsAbs(line) {
				line = filepath.Join(objects, line)
			}
			loans = append(loans, loan{what: "another repository borrows its git objects", from: resolved(filepath.Clean(line)), to: dir})
		}
	}
	return loans, nil
}

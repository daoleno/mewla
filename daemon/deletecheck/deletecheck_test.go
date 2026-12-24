package deletecheck

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// layout is a home with Mewla's state, a workspace with a checkout in it, two
// Sessions' scratch folders and two worktrees, one of them this Session's.
type layout struct {
	home, state, workspace, checkout, mine, other, worktree, otherWorktree string
}

func newLayout(t *testing.T) layout {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the check reads POSIX shell commands")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l := layout{home: filepath.Join(root, "home", "ada")}
	l.state = filepath.Join(l.home, ".mewla")
	l.workspace = filepath.Join(l.home, "workspace")
	l.checkout = filepath.Join(l.workspace, "app")
	l.mine = filepath.Join(l.state, "t", "mine")
	l.other = filepath.Join(l.state, "t", "theirs")
	l.worktree = filepath.Join(l.state, "worktrees", "mine")
	l.otherWorktree = filepath.Join(l.state, "worktrees", "theirs")
	for _, dir := range []string{
		l.checkout + "/.git/objects", l.checkout + "/build", l.mine + "/out", l.mine + "/clone/.git", l.other + "/out",
		l.worktree + "/dist", l.otherWorktree, l.state + "/brain/state", l.state + "/brain/workspace/worklog/x", l.state + "/work/calendar",
		l.state + "/apk-share", l.home + "/.cache/build", l.home + "/projects/tool/.git",
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{l.worktree + "/.git", l.otherWorktree + "/.git", l.state + "/brain/state/brain.db", l.state + "/state.db", l.mine + "/name", l.home + "/.cache/build/a.o"} {
		if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		l.mine + "/to-workspace": l.workspace,
		l.mine + "/to-home":      l.home,
		l.mine + "/to-checkout":  l.checkout,
		l.home + "/ws":           l.workspace,
		l.mine + "/deep":         l.checkout + "/build",
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

func (l layout) places() Places {
	return Places{
		Home: l.home, State: []string{l.state}, Workspace: []string{l.workspace},
		ScratchRoots: []string{l.state + "/t"}, Own: []string{l.mine, l.worktree}, Cwd: l.worktree,
		Env: map[string]string{"TMPDIR": l.mine, "MEWLA_WORKTREE_ROOT": l.state + "/worktrees"},
	}
}

func (l layout) fill(command string) string {
	return strings.NewReplacer(
		"{home}", l.home, "{state}", l.state, "{ws}", l.workspace, "{checkout}", l.checkout,
		"{mine}", l.mine, "{other}", l.other, "{wt}", l.worktree, "{otherwt}", l.otherWorktree,
	).Replace(command)
}

func TestRefusedPlaces(t *testing.T) {
	l := newLayout(t)
	for _, command := range []string{
		// The places, as written.
		`rm -rf /`, `rm -rf /*`, `rm -rf /home`, `rm -rf /home/someone`, `rm -rf /Users/someone`, `rm -rf /root`,
		`rm -rf {home}`, `rm -rf {state}`, `rm -rf {ws}`, `rm -rf {checkout}`, `rm -rf {checkout}/.git`,
		`rm -rf {other}`, `rm -rf {otherwt}`, `rm -rf {state}/brain`, `rm -rf {state}/t`, `rm -rf {state}/worktrees`,
		`rm {state}/state.db`, `rm {state}/brain/state/brain.db`, `rm -rf {state}/work/calendar`, `rm -rf {state}/brain/workspace`,
		`rm -rf {home}/projects/tool`, `rmdir {other}`, `sudo rm -rf --no-preserve-root /`,
		// Tilde and variables.
		`rm -rf ~`, `rm -rf ~/`, `rm -rf ~/workspace`, `rm -rf ~/.mewla`, `rm -rf $HOME`, `rm -rf "${HOME}/workspace"`,
		`D=$HOME/workspace; rm -rf "$D"`, `export D=~ && rm -rf $D`, `rm -rf ${HOME:?}/.mewla`, `W={ws}; rm -rf $W/app`,
		`for d in {mine}/out {ws}; do rm -rf "$d"; done`, `rm -rf $MEWLA_WORKTREE_ROOT`, `rm -rf "$TMPDIR/../theirs"`,
		// ".." and working directories.
		`rm -rf {mine}/..`, `rm -rf {mine}/../..`, `rm -rf {mine}/../theirs`, `cd ~ && rm -rf workspace`,
		`cd {ws} && rm -rf app`, `cd {checkout}; rm -rf .git`, `cd {checkout}/build && rm -rf ..`, `cd && rm -rf .mewla`,
		`rm -rf ../theirs`, `(cd /; rm -rf home)`,
		// Globs.
		`rm -rf ~/*`, `rm -rf {ws}/*`, `rm -rf {checkout}/*`, `rm -rf {state}/*`, `rm -rf {state}/t/*`,
		`cd ~ && rm -rf *`, `cd {checkout} && rm -rf ./*`, `rm -rf {checkout}/.git/*`, `rm -rf {home}/work*`,
		`rm -rf {home}/{workspace,.cache}`, `rm -rf {state}/t/th*`, `rm -rf {ws}/.[!.]*`, `rm -rf "$HOME"/*`,
		// Symlinks.
		`rm -rf {mine}/to-workspace/`, `rm -rf {mine}/to-home/workspace`, `rm -rf {mine}/to-checkout/*`,
		`rm -rf {mine}/to-checkout/.git`, `rm -rf {mine}/deep/..`, `rm -rf {home}/ws/`,
		// Other ways to delete, and commands that hold one.
		`/bin/rm -rf ~`, `env X=1 timeout 5 rm -rf ~`, `nice -n 5 rm -rf {ws}`, `bash -c 'rm -rf ~'`,
		"bash <<'E'\nrm -rf ~/workspace\nE", `echo $(rm -rf ~)`, `true && rm -rf {ws} || echo no`, `find {ws} -delete`,
		`find ~ -mindepth 1 -exec rm -rf {} +`, `git worktree remove --force {otherwt}`, `git -C {checkout} worktree remove {otherwt}`,
		`xargs -r rm -rf ~/workspace`, `eval "rm -rf ~"`,
		// A zsh line this parser cannot read, with a plain delete beside it.
		"A=(${(f)\"$(ls)\"})\nrm -rf ~/workspace",
	} {
		if reason, refused := Refused(l.fill(command), l.places()); !refused {
			t.Errorf("allowed: %s", command)
		} else if !strings.Contains(reason, "Nobody was asked") {
			t.Errorf("reason for %s: %s", command, reason)
		}
	}
}

func TestAllowedDeletes(t *testing.T) {
	l := newLayout(t)
	for _, command := range []string{
		// The Session's own.
		`rm -rf {mine}`, `rm -rf {mine}/*`, `rm -rf "$TMPDIR"/*`, `rm -rf {mine}/clone`, `rm -rf {wt}`, `rm -rf {wt}/*`,
		`git worktree remove --force {wt}`, `cd {wt} && rm -rf dist`, `rm -rf dist`,
		// Parts of places, not whole ones.
		`rm -rf {checkout}/build`, `rm -f {checkout}/.git/index.lock`, `rm -rf {home}/.cache/build`, `rm {home}/.cache/build/*.o`,
		`rm -rf {state}/brain/workspace/worklog/x`, `rm -rf {state}/apk-share/old.apk`, `rm -rf {other}/out`,
		`find {ws} -name '*.pyc' -delete`, `find {checkout} -type d -name node_modules -exec rm -rf {} +`, `find {ws}`,
		// Removing a link leaves what it points to.
		`rm {mine}/to-workspace`, `rm -f {mine}/to-checkout`,
		// Nothing to read: asking would protect nothing.
		`rm -rf "$UNKNOWN"`, `rm -rf "$UNKNOWN"/*`, `rm -rf "$(cat {mine}/name)"`, `rm -rf $(cat x)/build`,
		`cd "$SOMEWHERE" && rm -rf *`, `python3 clean.py`, `cat list | xargs rm -rf`,
		// Words that only mention it.
		`echo "rm -rf ~"`, `git commit -m 'rm -rf / is refused'`, "cat > x.sh <<'E'\nrm -rf ~\nE",
		`D=/nonexistent; D=$(mktemp -d); rm -rf "$D"`, `X=~ true; rm -rf "$X"`,
	} {
		if reason, refused := Refused(l.fill(command), l.places()); refused {
			t.Errorf("refused: %s\n  %s", command, reason)
		}
	}
}

// Without a worktree of its own a Session may not delete any checkout.
func TestNoOwnWorktree(t *testing.T) {
	l := newLayout(t)
	places := l.places()
	places.Own = []string{l.mine}
	if _, refused := Refused(l.fill(`rm -rf {wt}`), places); !refused {
		t.Fatal("a worktree that is not this Session's was not protected")
	}
}

func TestWorktreeAdds(t *testing.T) {
	l := newLayout(t)
	root := l.state + "/worktrees"
	got := WorktreeAdds(l.fill(`cd {checkout} && git worktree add -b fix "$MEWLA_WORKTREE_ROOT/fix" origin/main && git -C {checkout} worktree add {wt} HEAD && git worktree add /tmp/elsewhere`), l.places(), root)
	if len(got) != 1 || got[0] != root+"/fix" {
		t.Fatalf("adds = %v", got)
	}
}

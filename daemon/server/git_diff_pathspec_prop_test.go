package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Bug 8a1c3e12a: a file's patch passed its path to git diff as a pathspec,
// so a name with glob or magic characters ("*", "?", "[a]", ":x") pulled in
// other files or none. Property: in any repo of staged files with such
// names, each file's patch holds exactly one file, that one.
func TestPropGitDiffPatchIsOnlyThatFile(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	run := 0
	rapid.Check(t, func(t *rapid.T) {
		run++
		names := rapid.SliceOfNDistinct(rapid.StringMatching(`[ab*?:\[\]]{1,3}`), 2, 4, rapid.ID[string]).Draw(t, "names")
		repo := filepath.Join(dir, strconv.Itoa(run))
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		gitProp(t, repo, "-c", "init.defaultBranch=main", "init", "-q")
		for _, name := range names {
			if err := os.WriteFile(filepath.Join(repo, name), []byte("line of "+name+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		gitProp(t, repo, "add", "-A")
		name := rapid.SampledFrom(names).Draw(t, "name")
		patch, err := (&Server{}).buildGitDiffPatch("", repo, name)
		if err != nil {
			t.Fatalf("patch for %q: %v", name, err)
		}
		if len(patch.Sections) == 0 {
			t.Fatalf("no patch for %q", name)
		}
		for _, section := range patch.Sections {
			if got := strings.Count("\n"+section.Patch, "\ndiff --git "); got != 1 {
				t.Fatalf("patch for %q holds %d files:\n%s", name, got, section.Patch)
			}
			if !strings.Contains(section.Patch, "\n+line of "+name+"\n") && !strings.HasSuffix(section.Patch, "\n+line of "+name) {
				t.Fatalf("patch for %q is another file's:\n%s", name, section.Patch)
			}
		}
	})
}

func gitProp(t *rapid.T, repo string, args ...string) {
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

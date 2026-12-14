package codextrust

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/daoleno/mewla/daemon/shellquote"
)

var awkwardDirs = []string{
	"/plain/dir",
	"/with space/dir",
	`/quote"and'apostrophe`,
	`/back\slash`,
	"/semi;colon & $(sub) `tick` #hash",
	"/ünï/日本語",
}

// The flag survives the launch-line splitter and Codex's TOML parser with every
// directory spelled exactly.
func TestFlagRoundTripsThroughTheShellAndTOML(t *testing.T) {
	for _, dir := range awkwardDirs {
		fields, ok := shellquote.Fields("codex " + Flag(dir, dir+"-real"))
		if !ok || len(fields) != 3 || fields[1] != "--config" {
			t.Fatalf("%q: fields=%q ok=%v", dir, fields, ok)
		}
		var cfg struct {
			Projects map[string]struct {
				TrustLevel string `toml:"trust_level"`
			} `toml:"projects"`
		}
		if _, err := toml.Decode(fields[2], &cfg); err != nil {
			t.Fatalf("%q: %v\n%s", dir, err, fields[2])
		}
		if len(cfg.Projects) != 2 || cfg.Projects[dir].TrustLevel != "trusted" || cfg.Projects[dir+"-real"].TrustLevel != "trusted" {
			t.Fatalf("%q: decoded %+v", dir, cfg.Projects)
		}
	}
}

func TestForwardedCarriesOnlyTheTrustOverride(t *testing.T) {
	dir := awkwardDirs[2]
	args := "--model gpt-6 -c check_for_update_on_startup=false " + Flag(dir) + " --dangerously-bypass-hook-trust"
	forwarded := Forwarded(args)
	if forwarded != " "+Flag(dir) {
		t.Fatalf("forwarded %q, want only %q", forwarded, Flag(dir))
	}
	for _, none := range []string{"", "--model gpt-6", "-c model=x", "--config 'projects.\"/a\".trust_level=\"trusted\"'", "-c 'oops", "-c a; rm -rf /"} {
		if got := Forwarded(none); got != "" {
			t.Errorf("Forwarded(%q) = %q, want none", none, got)
		}
	}
	if !strings.HasPrefix(Forwarded("-c "+shellquote.Word(Value("/a"))), " --config ") {
		t.Fatal("the short -c spelling is not forwarded")
	}
}

func TestUntrustedFlagRoundTripsAndRecordedReadsOnlyDecisions(t *testing.T) {
	for _, dir := range awkwardDirs {
		fields, ok := shellquote.Fields("codex " + UntrustedFlag(dir))
		if !ok || len(fields) != 3 {
			t.Fatalf("%q: fields=%q", dir, fields)
		}
		var cfg struct {
			Projects map[string]struct {
				TrustLevel string `toml:"trust_level"`
			} `toml:"projects"`
		}
		if _, err := toml.Decode(fields[2], &cfg); err != nil || cfg.Projects[dir].TrustLevel != "untrusted" {
			t.Fatalf("%q: %+v %v", dir, cfg.Projects, err)
		}
	}
	dir := t.TempDir()
	path := dir + "/config.toml"
	if recorded, err := Recorded(path, "/ws"); recorded || err != nil {
		t.Fatalf("missing file: %v %v", recorded, err)
	}
	for body, want := range map[string]bool{
		"model = \"m\"\n": false,
		"[projects.\"/other\"]\ntrust_level = \"trusted\"\n": false,
		"[projects.\"/ws\"]\nnote = \"x\"\n":                 false,
		"[projects.\"/ws\"]\ntrust_level = \"untrusted\"\n":  true,
		"[projects.\"/real\"]\ntrust_level = \"trusted\"\n":  true,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if recorded, err := Recorded(path, "/ws", "/real"); recorded != want || err != nil {
			t.Errorf("%q: recorded=%v err=%v, want %v", body, recorded, err, want)
		}
	}
	if err := os.WriteFile(path, []byte("[projects\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Recorded(path, "/ws"); err == nil {
		t.Fatal("an unparsable config is not an error")
	}
}

// Levels reads every recorded decision as the file spells it; a missing file
// records none and a broken one is an error.
func TestLevelsReadsEveryDecision(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/config.toml"
	if levels, err := Levels(path); err != nil || len(levels) != 0 {
		t.Fatalf("missing file: %v %v", levels, err)
	}
	config := "[projects.\"/a\"]\ntrust_level = \"untrusted\"\n[projects.\"/b\"]\ntrust_level = \"trusted\"\n[projects.\"/c\"]\nnote = 1\n"
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	levels, err := Levels(path)
	if err != nil || len(levels) != 2 || !Refused(levels["/a"]) || Refused(levels["/b"]) || Refused(levels["/c"]) {
		t.Fatalf("levels = %v, %v", levels, err)
	}
	if err := os.WriteFile(path, []byte("[projects\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Levels(path); err == nil {
		t.Fatal("a broken config read as no decisions")
	}
}

// ProjectRoot is the folder `git rev-parse --git-common-dir` names the parent
// of: the repository for a folder in it, the main one for a linked worktree
// (absolute or relative gitdir), and nothing outside a repository.
func TestProjectRootIsTheMainWorkingTree(t *testing.T) {
	root := t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	repo := filepath.Join(root, "repo")
	deep := filepath.Join(repo, "a", "b")
	gitDir := filepath.Join(repo, ".git", "worktrees", "wt")
	for _, dir := range []string{deep, gitDir, filepath.Join(root, "wt", "sub"), filepath.Join(root, "wt2"), filepath.Join(root, "plain")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, text string) {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(gitDir, "commondir"), "../..\n")
	write(filepath.Join(root, "wt", ".git"), "gitdir: "+gitDir+"\n")
	write(filepath.Join(root, "wt2", ".git"), "gitdir: ../repo/.git/worktrees/wt\n")
	for dir, want := range map[string]string{
		repo:                             repo,
		deep:                             repo,
		filepath.Join(root, "wt", "sub"): repo,
		filepath.Join(root, "wt2"):       repo,
		filepath.Join(root, "plain"):     "",
	} {
		if got := ProjectRoot(dir); got != want {
			t.Errorf("ProjectRoot(%s) = %q, want %q", dir, got, want)
		}
	}
}

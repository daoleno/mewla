package agentmodels

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/applog/applogtest"
)

// Help texts as the agents printed them on 2026-12-24.
const (
	claudeHelp = `  --disallowedTools, --disallowed-tools <tools...>  Comma or space-separated list of tool names to deny
  --effort <level>                      Effort level for the current session
                                        (low, medium, high, xhigh, max)
  --environment <environment_id>        Create a new cloud session (a, b, c)
`
	piHelp = `  --tools <names>                Tools, comma, separated: read, bash
  --thinking <level>             Set thinking level: off, minimal, low, medium, high, xhigh, max
  --extension, -e <path>         Load an extension file or builtin:<name> (can be used multiple times)
Examples:
  pi --thinking high "Solve this complex problem"
`
	agyHelp = `  --effort                        Reasoning effort for the current CLI session (none|low|medium|high|xhigh|max)
  --hub                           Serve the Web UI on a local port instead of the terminal UI
`
	grokHelp = `      --reasoning-effort <EFFORT>
          Reasoning effort for reasoning models [aliases: --effort]
      --restore-code
          Restore the original session's repository snapshot (one, two)
`
)

func TestHelpLevelsReadsTheOptionsOwnList(t *testing.T) {
	for _, tc := range []struct{ help, flag, want string }{
		{claudeHelp, "--effort", "low medium high xhigh max"},
		{piHelp, "--thinking", "off minimal low medium high xhigh max"},
		{agyHelp, "--effort", "none low medium high xhigh max"},
		{grokHelp, "--reasoning-effort", ""},
		{claudeHelp, "--thinking", ""},
		{"", "--effort", ""},
	} {
		if got := strings.Join(HelpLevels(tc.help, tc.flag), " "); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.flag, got, tc.want)
		}
	}
}

func program(t *testing.T, name, script string) (path, runs string) {
	t.Helper()
	dir := t.TempDir()
	path, runs = filepath.Join(dir, name), filepath.Join(dir, "runs")
	write(t, path, runs, script)
	return path, runs
}

func write(t *testing.T, path, runs, script string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho \"$*\" >> '"+runs+"'\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func ran(t *testing.T, runs string) int {
	t.Helper()
	raw, _ := os.ReadFile(runs)
	return strings.Count(string(raw), "\n")
}

const codexCatalog = `{"models":[
 {"slug":"gpt-a","visibility":"list","supported_reasoning_levels":[{"effort":"low"},{"effort":"persistent"}]},
 {"slug":"gpt-b","visibility":"list","supported_reasoning_levels":[{"effort":"low"},{"effort":"tomorrow"}]},
 {"slug":"gpt-h","visibility":"hide","supported_reasoning_levels":[{"effort":"hidden"}]}]}`

func TestALevelIsTheRunningAgentsToTake(t *testing.T) {
	codex, _ := program(t, "codex", "[ \"$3\" = --bundled ] || exit 1\ncat <<'EOF'\n"+codexCatalog+"\nEOF")
	claude, _ := program(t, "claude", "echo '  --effort <level>  Effort (low, brisk)'")
	for _, tc := range []struct {
		provider, program, model, level, refused string
	}{
		{"codex", codex, "gpt-a", "persistent", ""},
		{"codex", codex, "gpt-b", "persistent", `Codex with gpt-b has no reasoning level "persistent"; it has: low, tomorrow`},
		{"codex", codex, "gpt-b", "tomorrow", ""},
		// A model Codex does not list (a provider's own) and no model at all.
		{"codex", codex, "vendor/new", "anything", ""},
		{"codex", codex, "", "persistent", ""},
		{"codex", codex, "", "hidden", "it has: low, persistent, tomorrow"},
		{"claude", claude, "opus", "brisk", ""},
		{"claude", claude, "opus", "high", `Claude Code has no reasoning level "high"; it has: low, brisk`},
		// Nobody to ask, or nothing said: the word is passed on.
		{"claude", filepath.Join(t.TempDir(), "absent"), "", "high", ""},
		{"opencode", claude, "", "high", ""},
		{"claude", claude, "", "", ""},
		// The form only.
		{"claude", filepath.Join(t.TempDir(), "absent"), "", "a b", "is not a reasoning level"},
		{"claude", filepath.Join(t.TempDir(), "absent"), "", "x\ny", "is not a reasoning level"},
		{"claude", filepath.Join(t.TempDir(), "absent"), "", "--flag", "is not a reasoning level"},
	} {
		err := CheckLevel(tc.provider, tc.program, tc.model, tc.level)
		if tc.refused == "" && err != nil || tc.refused != "" && (err == nil || !strings.Contains(err.Error(), tc.refused)) {
			t.Errorf("%s %q %q: err = %v, want %q", tc.provider, tc.model, tc.level, err, tc.refused)
		}
	}
}

func TestALevelTheServerAddedIsNotRefused(t *testing.T) {
	codex, _ := program(t, "codex", `level=low; [ "$3" = --bundled ] || level=fresh
echo "{\"models\":[{\"slug\":\"gpt-a\",\"supported_reasoning_levels\":[{\"effort\":\"$level\"}]}]}"`)
	if err := CheckLevel("codex", codex, "gpt-a", "fresh"); err != nil {
		t.Fatal(err)
	}
	if err := CheckLevel("codex", codex, "gpt-a", "stale"); err == nil {
		t.Fatal("a level neither list has passed")
	}
}

func TestAnAnswerIsKeptPerVersionAndNotForever(t *testing.T) {
	clock := time.Now()
	now = func() time.Time { return clock }
	t.Cleanup(func() { now = time.Now })
	path, runs := program(t, "claude", "echo '  --effort <level>  (low, high)'")
	for range 3 {
		if levels, err := Levels("claude", path, ""); err != nil || len(levels) != 2 {
			t.Fatalf("levels = %v %v", levels, err)
		}
	}
	if n := ran(t, runs); n != 1 {
		t.Fatalf("asked %d times", n)
	}
	// An update answers anew at once.
	write(t, path, runs, "echo '  --effort <level>  (low, high, higher)'")
	if err := CheckLevel("claude", path, "", "higher"); err != nil {
		t.Fatal(err)
	}
	// A shim stays the same file: its answer ages, and a refusal asks again.
	before := ran(t, runs)
	clock = clock.Add(2 * refusalAge)
	if err := CheckLevel("claude", path, "", "nope"); err == nil {
		t.Fatal("nope passed")
	}
	if n := ran(t, runs); n != before+1 {
		t.Fatalf("a refusal asked %d times", n-before)
	}
}

// Behind a version manager's shim the answer is the copy's that runs, and
// another active version brings its own; asking the manager is not done for
// every question.
func TestAShimIsAskedForTheCopyItStarts(t *testing.T) {
	clock := time.Now()
	now = func() time.Time { return clock }
	t.Cleanup(func() { now = time.Now })
	home := t.TempDir()
	at := func(parts ...string) string { return filepath.Join(append([]string{home}, parts...)...) }
	put := func(path, script string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, path, path+".runs", script)
	}
	put(at("v1", "claude"), "echo '  --effort <level>  (low, high)'")
	put(at("v2", "claude"), "echo '  --effort <level>  (low, high, higher)'")
	put(at("mise", "shims", "claude"), "exit 9")
	put(at("bin", "mise"), "cat '"+at("active")+"'")
	use := func(version string) {
		if err := os.WriteFile(at("active"), []byte(at(version, "claude")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", at("mise", "shims")+":"+at("bin")+":/usr/bin:/bin")
	// By its name, and by the shim's own path as a launch command may have it.
	for _, name := range []string{"claude", at("mise", "shims", "claude")} {
		use("v1")
		for range 3 {
			if levels, err := Levels("claude", name, ""); err != nil || len(levels) != 2 {
				t.Fatalf("%s: levels = %v, %v", name, levels, err)
			}
		}
		use("v2")
		clock = clock.Add(copyAge)
		if levels, err := Levels("claude", name, ""); err != nil || len(levels) != 3 {
			t.Fatalf("%s: after the switch levels = %v, %v", name, levels, err)
		}
		clock = clock.Add(copyAge)
	}
	if asked := ran(t, at("bin", "mise.runs")); asked != 4 {
		t.Fatalf("the manager was asked %d times", asked)
	}
}

// A version manager that hangs is met once, by whoever asks first: the others
// get that answer, found or not, and the log says it once.
func TestAVersionManagerThatHangsIsMetOnce(t *testing.T) {
	claude, _ := program(t, "claude", "echo '  --effort <level>  (low, high)'")
	for name, tc := range map[string]struct {
		copy agentcopy.Copy
		err  error
	}{
		"none found":         {err: exec.ErrNotFound},
		"another copy found": {copy: agentcopy.Copy{Launcher: claude, Program: claude, Real: claude}},
	} {
		t.Run(name, func(t *testing.T) {
			log := applogtest.Capture(t)
			var mu sync.Mutex
			clock, lookups := time.Now(), 0
			now = func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
			pass := func(d time.Duration) { mu.Lock(); clock = clock.Add(d); mu.Unlock() }
			asking := make(chan struct{})
			resolveCopy = func(string) (agentcopy.Copy, error) {
				mu.Lock()
				lookups++
				mu.Unlock()
				<-asking
				pass(10 * time.Second)
				return tc.copy, tc.err
			}
			t.Cleanup(func() { now, resolveCopy = time.Now, agentcopy.Resolve })
			agent := claude + ", " + name
			var callers sync.WaitGroup
			for range 4 {
				callers.Go(func() {
					if _, _, err := Resolve(agent); !errors.Is(err, tc.err) {
						t.Errorf("err = %v", err)
					}
				})
			}
			close(asking)
			callers.Wait()
			pass(failureAge - time.Second)
			if err := CheckLevel("claude", agent, "", "high"); err != nil {
				t.Fatalf("the level was refused: %v", err)
			}
			if lookups != 1 {
				t.Fatalf("looked %d times", lookups)
			}
			pass(2 * time.Second)
			_, _, _ = Resolve(agent)
			if got := log.String(); lookups != 2 || strings.Count(got, "WARN") != 1 || !strings.Contains(got, "version manager") {
				t.Fatalf("looked %d times, log = %s", lookups, got)
			}
		})
	}
}

// An agent that is not installed is no fault: nothing is logged, and a fresh
// install shows within seconds.
func TestAnAgentThatIsNotInstalledIsLookedForAgainSoon(t *testing.T) {
	log := applogtest.Capture(t)
	claude, _ := program(t, "claude", "echo '  --effort <level>  (low, high)'")
	agent := claude + " soon"
	clock := time.Now()
	now = func() time.Time { return clock }
	t.Cleanup(func() { now, resolveCopy = time.Now, agentcopy.Resolve })
	resolveCopy = func(string) (agentcopy.Copy, error) { return agentcopy.Copy{}, exec.ErrNotFound }
	for range 3 {
		if _, err := Levels("claude", agent, ""); !errors.Is(err, exec.ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
	}
	resolveCopy = func(string) (agentcopy.Copy, error) {
		return agentcopy.Copy{Launcher: claude, Program: claude, Real: claude}, nil
	}
	clock = clock.Add(copyAge)
	if levels, err := Levels("claude", agent, ""); err != nil || len(levels) != 2 {
		t.Fatalf("levels = %v, %v", levels, err)
	}
	if log.String() != "" {
		t.Fatalf("log = %s", log.String())
	}
}

func TestAProgramThatDoesNotAnswerIsLeftAlone(t *testing.T) {
	log := applogtest.Capture(t)
	path, runs := program(t, "claude", "echo no such option >&2; exit 3")
	for range 3 {
		if _, err := Levels("claude", path, ""); err == nil || !strings.Contains(err.Error(), "exit status 3: no such option") {
			t.Fatalf("err = %v", err)
		}
	}
	if n := ran(t, runs); n != 1 {
		t.Fatalf("asked %d times", n)
	}
	if got := log.String(); strings.Count(got, "WARN") != 1 || !strings.Contains(got, "no such option") {
		t.Fatalf("log = %s", got)
	}
}

// Every way of not knowing says why, for `mewla brain executors`.
func TestLevelsSayWhyTheyAreNotKnown(t *testing.T) {
	for _, tc := range []struct{ provider, script, model, want string }{
		{"codex", "exit 0", "", "printed nothing"},
		{"codex", "echo not json", "", "no catalog Mewla can read"},
		{"codex", `echo '{"models":[]}'`, "gpt-a", "lists no levels for gpt-a"},
		{"grok", "echo '  --reasoning-effort <EFFORT>'", "", "lists no levels for --reasoning-effort"},
		{"opencode", "exit 0", "", "does not know how to ask"},
	} {
		path, _ := program(t, tc.provider, tc.script)
		if levels, err := Levels(tc.provider, path, tc.model); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s %q: levels = %v err = %v, want %q", tc.provider, tc.script, levels, err, tc.want)
		}
	}
}

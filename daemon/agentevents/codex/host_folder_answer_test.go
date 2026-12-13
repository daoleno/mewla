package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/codextrust"
	"github.com/daoleno/mewla/daemon/shellquote"
)

// 0.4.76 release gate (first-run, Codex 0.172.0): Brain's hidden Codex host,
// now a TUI on an app-server of its own, stopped on "Trust this folder?" for
// the Brain workspace, and Brain's first message could not be sent. Its
// app-server is told "untrusted" for that folder, per launch, unless the
// person's Codex config already decided.

func writeCodexConfig(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func hostCommand(workspace string) string {
	return `codex --dangerously-bypass-approvals-and-sandbox -c check_for_update_on_startup=false --no-alt-screen -C ` + shellquote.Word(workspace)
}

// folderSpellings is dir and, when it differs, its real path.
func folderSpellings(t *testing.T, dir string) []string {
	t.Helper()
	dirs := []string{filepath.Clean(dir)}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if real != dirs[0] {
		dirs = append(dirs, real)
	}
	return dirs
}

func splitLaunch(t *testing.T, command string) (server, tui string) {
	t.Helper()
	server, tui, ok := strings.Cut(command, "; exec ")
	if !ok {
		t.Fatalf("launch has no exec split: %s", command)
	}
	return server, tui
}

func TestHiddenLaunchAnswersAnUndecidedFolderUntrustedOnTheAppServerOnly(t *testing.T) {
	workspace := t.TempDir()
	config := writeCodexConfig(t, t.TempDir(), "model = \"m\"\n")
	before, _ := os.ReadFile(config)
	a := Adapter{ControlDir: t.TempDir(), ConfigPath: config, Mewla: "/bin/mewla"}
	// Every spelling the launch names, no more: the folder and, when a
	// symlink is on its way (a TMPDIR that is one, macOS's /var), its real path.
	answer := codextrust.UntrustedFlag(folderSpellings(t, workspace)...)

	for name, command := range map[string]string{
		"fresh":        hostCommand(workspace),
		"env-prefixed": `env PATH='/opt/m bin':$PATH ` + hostCommand(workspace),
		"resumed":      `codex --dangerously-bypass-approvals-and-sandbox -c check_for_update_on_startup=false resume 019a-thread --no-alt-screen -C ` + shellquote.Word(workspace),
	} {
		launch, err := a.HiddenLaunch(command)
		if err != nil || launch.Control == "" {
			t.Fatalf("%s: %+v %v", name, launch, err)
		}
		server, tui := splitLaunch(t, launch.Command)
		if !strings.Contains(server, " app-server ") || !strings.Contains(server, answer) || strings.Count(server, "projects=") != 1 {
			t.Errorf("%s: app-server not told exactly %s:\n%s", name, answer, server)
		}
		if strings.Contains(tui, "projects=") || strings.Contains(tui, "trust_level") {
			t.Errorf("%s: the TUI got a folder answer: %s", name, tui)
		}
		if strings.Contains(launch.Command, `trust_level=\"trusted\"`) || strings.Contains(launch.Command, `trust_level="trusted"`) {
			t.Errorf("%s: a hidden launch trusted a folder: %s", name, launch.Command)
		}
	}
	after, _ := os.ReadFile(config)
	if string(after) != string(before) {
		t.Fatalf("the person's Codex config changed:\n%s", after)
	}
}

func TestHiddenLaunchLeavesARecordedDecisionToCodex(t *testing.T) {
	workspace := t.TempDir()
	for _, level := range []string{"untrusted", "trusted"} {
		config := writeCodexConfig(t, t.TempDir(), "[projects."+shellquote.Word(workspace)+"]\ntrust_level = \""+level+"\"\n")
		a := Adapter{ControlDir: t.TempDir(), ConfigPath: config}
		launch, err := a.HiddenLaunch(hostCommand(workspace))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(launch.Command, "projects=") {
			t.Errorf("recorded %s: a folder answer was added: %s", level, launch.Command)
		}
	}
}

func TestHiddenLaunchReadsTheDecisionUnderEitherSpellingAndCodexHome(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "ws")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	resolved, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	// Undecided: both spellings are answered.
	a := Adapter{ControlDir: t.TempDir(), ConfigPath: writeCodexConfig(t, t.TempDir(), "")}
	launch, err := a.HiddenLaunch(hostCommand(link))
	if err != nil {
		t.Fatal(err)
	}
	if server, _ := splitLaunch(t, launch.Command); !strings.Contains(server, codextrust.UntrustedFlag(link, resolved)) {
		t.Fatalf("symlinked folder not answered under both spellings:\n%s", server)
	}
	// Decided under the real path, in the CODEX_HOME the launch names.
	home := t.TempDir()
	writeCodexConfig(t, home, "[projects."+shellquote.Word(resolved)+"]\ntrust_level = \"trusted\"\n")
	launch, err = a.HiddenLaunch(`env CODEX_HOME=` + shellquote.Word(home) + ` ` + hostCommand(link))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(launch.Command, "projects=") {
		t.Fatalf("decision in the launch's CODEX_HOME ignored: %s", launch.Command)
	}
}

func TestHiddenLaunchAddsNothingItCannotGround(t *testing.T) {
	workspace := t.TempDir()
	undecided := writeCodexConfig(t, t.TempDir(), "")
	broken := writeCodexConfig(t, t.TempDir(), "[projects\n")
	for name, tc := range map[string]struct{ config, command string }{
		"no config path":        {"", hostCommand(workspace)},
		"unparsable config":     {broken, hostCommand(workspace)},
		"no folder named":       {undecided, `codex --dangerously-bypass-approvals-and-sandbox --no-alt-screen`},
		"relative folder":       {undecided, `codex --dangerously-bypass-approvals-and-sandbox -C ws`},
		"carries its own trust": {undecided, hostCommand(workspace) + " " + codextrust.Flag(workspace)},
	} {
		a := Adapter{ControlDir: t.TempDir(), ConfigPath: tc.config}
		launch, err := a.HiddenLaunch(tc.command)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(launch.Command, "untrusted") {
			t.Errorf("%s: answered anyway: %s", name, launch.Command)
		}
	}
	// A hidden launch that falls back to a plain TUI is not changed at all.
	plain := Adapter{ConfigPath: undecided}
	if launch, _ := plain.HiddenLaunch(hostCommand(workspace)); launch.Command != hostCommand(workspace) {
		t.Fatalf("plain fallback changed: %s", launch.Command)
	}
}

// A Session the person starts keeps Codex's question: only the hidden launch
// answers it.
func TestPersonSessionsStillAskAboutTheFolder(t *testing.T) {
	workspace := t.TempDir()
	a := Adapter{ControlDir: t.TempDir(), ConfigPath: writeCodexConfig(t, t.TempDir(), "")}
	launch, err := a.PrepareLaunch(hostCommand(workspace))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(launch.Command, "projects=") {
		t.Fatalf("a person's Session got a folder answer: %s", launch.Command)
	}
	relaunch, err := a.PrepareRelaunch(`codex resume 019a-thread --dangerously-bypass-approvals-and-sandbox -C `+shellquote.Word(workspace), "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(relaunch.Command, "projects=") {
		t.Fatalf("a person's relaunch got a folder answer: %s", relaunch.Command)
	}
}

//go:build !windows

package agentupkeep

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

// selfUpdating is a program whose own update command does what words say, and
// notes its arguments beside it.
func selfUpdating(name, version, words string) string {
	return "#!/bin/sh\ncase \"$1\" in up*) echo \"$*\" >> \"" + "$HOME" + "/asked\"; " + words + " ;; esac\necho '" + name + version + "'\n"
}

// becomes replaces the program, as an updater does.
func becomes(name, version string) string {
	return "printf '#!/bin/sh\\necho \"" + name + version + "\"\\n' > \"$0.new\"; chmod +x \"$0.new\"; mv \"$0.new\" \"$0\"; exit 0"
}

func asked(home string) string {
	raw, _ := os.ReadFile(filepath.Join(home, "asked"))
	return strings.TrimSpace(string(raw))
}

func TestTheAgentsOwnUpdateCommandGoesFirst(t *testing.T) {
	k, program, fetched := opencodeHome(t)
	put(t, program, selfUpdating("", "2.0.32", becomes("", "2.6.7")), 0o755)
	k.align = nil
	before, _ := os.Stat(program)
	k.Pass(context.Background())
	after, _ := os.Stat(program)
	if got := k.status(); got != (Status{ID: "opencode", Version: "2.6.7"}) || asked(homeDir()) != "upgrade 2.6.7" || *fetched != 1 {
		t.Fatalf("the page shows %+v, asked %q, %d downloads of Mewla's", got, asked(homeDir()), *fetched)
	}
	// The one that was tried was not put over it.
	if os.SameFile(before, after) || saysNow(program) != "2.6.7" {
		t.Fatalf("now %s", saysNow(program))
	}
	if raw, _ := os.ReadFile(program); !strings.Contains(string(raw), `echo "2.6.7"`) {
		t.Fatalf("the program is not its own update's: %s", raw)
	}
}

func TestMewlaPutsItInWhenTheAgentsOwnCommandDoesNot(t *testing.T) {
	for name, words := range map[string]string{
		"it fails":               "echo 'HTTP 500' >&2; exit 1",
		"it does nothing":        "exit 0",
		"it does not know how":   "echo 'Could not detect the installation method. Update with your package manager.' >&2; exit 1",
		"it leaves it in pieces": ": > \"$0\"; exit 1",
	} {
		t.Run(name, func(t *testing.T) {
			k, program, _ := opencodeHome(t)
			put(t, program, selfUpdating("", "2.0.32", words), 0o755)
			k.align = nil
			k.Pass(context.Background())
			if got := k.status(); got != (Status{ID: "opencode", Version: "2.6.7"}) || saysNow(program) != "2.6.7" || asked(homeDir()) == "" {
				t.Fatalf("the page shows %+v, now %s", got, saysNow(program))
			}
		})
	}
}

// vitePlus is a home with OpenCode from Vite+: a command of it, and the
// package with its record.
func vitePlus(t *testing.T, words string) (*keeper, string) {
	k, own, _ := opencodeHome(t)
	home := homeDir()
	if err := os.RemoveAll(filepath.Dir(own)); err != nil {
		t.Fatal(err)
	}
	vp := filepath.Join(home, ".vite-plus")
	put(t, filepath.Join(vp, "packages", opencodePackage+".json"), `{"name":"@opencode/cli","installId":"a1"}`, 0o600)
	program := filepath.Join(vp, "bin", "opencode")
	put(t, program, selfUpdating("", "2.0.32", words), 0o755)
	next := ownKeeper(t, "opencode", home, filepath.Dir(program))
	next.align, next.check = nil, k.check
	return next, program
}

func TestAnInstallMewlaDoesNotKnowIsTheAgentsOwnCommands(t *testing.T) {
	k, program := vitePlus(t, becomes("", "2.6.7"))
	if copy, err := k.resolve("opencode"); err != nil || copy.Manager != agentcopy.Unknown {
		t.Fatalf("%+v %v", copy, err)
	}
	k.Pass(context.Background())
	if got := k.status(); got != (Status{ID: "opencode", Version: "2.6.7"}) || saysNow(program) != "2.6.7" {
		t.Fatalf("the page shows %+v", got)
	}

	// Its own command does not know it either: left, and said.
	k, program = vitePlus(t, "echo 'Could not detect the installation method. Update with your package manager.' >&2; exit 1")
	k.Pass(context.Background())
	if got := k.status(); got.Reason != ReasonOtherTool || got.Latest != "2.6.7" || got.Version != "2.0.32" || saysNow(program) != "2.0.32" {
		t.Fatalf("the page shows %+v", got)
	}

	// A new one that does not start gives way to the one that did.
	k, program = vitePlus(t, "printf '#!/bin/sh\\nexit 1\\n' > \"$0.new\"; chmod +x \"$0.new\"; mv \"$0.new\" \"$0\"; exit 0")
	k.Pass(context.Background())
	if got := k.status(); got.Reason != ReasonFailed || got.Version != "2.0.32" || saysNow(program) != "2.0.32" {
		t.Fatalf("the page shows %+v, now %q", got, saysNow(program))
	}
}

func TestASystemPackageIsNobodysToUpdateHere(t *testing.T) {
	personHome(t)
	for _, real := range []string{"/usr/lib/node_modules_x/opencode", "/home/u/project/node_modules/.bin/opencode", "/opt/opencode/opencode"} {
		if _, leave := opencodeInstall(agentcopy.Copy{Launcher: real, Program: real, Real: real, Manager: agentcopy.Unknown}, ""); leave == nil || leave.Code != ReasonOtherTool {
			t.Errorf("%s: %+v", real, leave)
		}
	}
}

// Codex's own update command restarts its background service.
func TestTheCommandWaitsForATurnInCodexsService(t *testing.T) {
	c := &computer{t: t, installed: "0.177.4", latest: "0.180.0", service: "0.180.0", serviceBusy: true}
	k := c.keeper(t.TempDir())
	k.Pass(context.Background())
	if got := k.status(); !got.Waiting || len(c.installs)+len(c.staged) != 0 {
		t.Fatalf("under a turn of the service: %+v", got)
	}
	c.serviceBusy = false
	k.Pass(context.Background())
	if c.installed != "0.180.0" {
		t.Fatalf("still %s", c.installed)
	}
}

// A plain `npm install -g`, as the agents' own commands run it, must not go to
// another Node's copy.
func TestTheAgentsOwnCommandIsHeldToTheCopyThatRuns(t *testing.T) {
	h := newNPMHome(t, "0.177.4", "0.180.0")
	other := t.TempDir()
	t.Setenv("npm_config_prefix", other)
	noted := filepath.Join(h.state, "prefix")
	script := filepath.Join(h.packages, "codex", "bin", "codex.js")
	put(t, script, "#!/bin/sh\n[ \"$1\" = update ] && { echo \"$npm_config_prefix\" > '"+noted+"'; exec npm install -g --prefix \"$npm_config_prefix\" @openai/codex@latest; }\necho codex-cli 0.177.4\n", 0o755)
	k := h.keeper()
	k.Pass(context.Background())
	raw, _ := os.ReadFile(noted)
	if got := strings.TrimSpace(string(raw)); got != h.root || h.says() != "0.180.0" || h.installs() != "0.180.0" {
		t.Fatalf("held to %q, want %q; now %s after installs of %q", got, h.root, h.says(), h.installs())
	}
	if left, _ := os.ReadDir(other); len(left) != 0 {
		t.Fatalf("the other copy was changed: %v", left)
	}
	h.nothingLeft()
}

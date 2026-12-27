//go:build !windows

package agentupkeep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/diag"
	"github.com/daoleno/mewla/daemon/hostdeps"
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

// The file that was tried is what goes in, so that a release is fetched once.
func TestTheFileThatWasTriedGoesInAndIsFetchedOnce(t *testing.T) {
	k, program, fetched := opencodeHome(t)
	put(t, program, selfUpdating("", "2.0.32", becomes("", "2.6.7")), 0o755)
	k.align = nil
	k.Pass(context.Background())
	if got := k.status(); got != (Status{ID: "opencode", Version: "2.6.7"}) || asked(homeDir()) != "" || *fetched != 1 {
		t.Fatalf("the page shows %+v, its own command was asked %q, %d downloads", got, asked(homeDir()), *fetched)
	}

	// It cannot be put there: its own command may know how, and is told which.
	k, program, _ = opencodeHome(t)
	put(t, program, selfUpdating("", "2.0.32", becomes("", "2.6.7")), 0o755)
	put(t, filepath.Join(program+".mewla-new", "in", "the way"), "", 0o600)
	k.align = nil
	k.Pass(context.Background())
	if got := k.status(); got != (Status{ID: "opencode", Version: "2.6.7"}) || asked(homeDir()) != "upgrade 2.6.7" {
		t.Fatalf("the page shows %+v, asked %q", got, asked(homeDir()))
	}
}

// codexThatUpdates is an npm Codex whose own update command does what words say.
func codexThatUpdates(t *testing.T, words string) (*npmHome, *keeper, string) {
	h := newNPMHome(t, "0.177.4", "0.180.0")
	program := filepath.Join(h.packages, "codex", "bin", "codex.js")
	put(t, program, "#!/bin/sh\n[ \"$1\" = update ] && { echo x >> '"+filepath.Join(h.state, "asked")+"'; "+strings.ReplaceAll(words, "$0", program)+"; }\necho codex-cli 0.177.4\n", 0o755)
	return h, h.keeper(), program
}

func TestMewlaPutsItInWhenTheAgentsOwnCommandDoesNot(t *testing.T) {
	for name, words := range map[string]string{
		"it fails":               "echo 'HTTP 500' >&2; exit 1",
		"it does nothing":        "exit 0",
		"it does not know how":   "echo 'Could not detect the installation method. Update with your package manager.' >&2; exit 1",
		"it leaves it in pieces": ": > \"$0\"; exit 1",
	} {
		t.Run(name, func(t *testing.T) {
			h, k, _ := codexThatUpdates(t, words)
			k.Pass(context.Background())
			if got := k.status(); got.Version != "0.180.0" || got.Reason != "" || h.says() != "0.180.0" || h.installs() != "0.180.0" || !exists(filepath.Join(h.state, "asked")) {
				t.Fatalf("the page shows %+v, now %s", got, h.says())
			}
		})
	}
}

// The agent's own command is told no version: it takes the newest by then.
func TestAReleaseThatCameSinceIsTriedBeforeItStays(t *testing.T) {
	for name, test := range map[string]struct {
		err    error
		now    string
		reason string
	}{
		"it works":     {nil, "0.181.0", ""},
		"it does not":  {errors.New("Mewla does not read its screen"), "0.177.4", ReasonSkipped},
		"it is unsure": {errCheckLate, "0.177.4", ReasonFailed},
	} {
		t.Run(name, func(t *testing.T) {
			h, k, program := codexThatUpdates(t, becomes("codex-cli ", "0.181.0"))
			var tried []string
			k.check = func(_ context.Context, trial trial) (verdict, error) {
				if saysNow(trial.Program) == "codex-cli 0.181.0" {
					tried = append(tried, "0.181.0")
					return verdict{Version: "0.181.0"}, test.err
				}
				tried = append(tried, "0.180.0")
				return verdict{Version: "0.180.0"}, nil
			}
			k.Pass(context.Background())
			same(t, "tried", tried, []string{"0.180.0", "0.181.0"})
			if got := k.status(); got.Version != test.now || got.Reason != test.reason || saysNow(program) != "codex-cli "+test.now {
				t.Fatalf("the page shows %+v, now %s", got, saysNow(program))
			}
			h.nothingLeft()
			if test.reason != ReasonSkipped {
				return
			}
			// Its own command would bring that one again: Mewla's names the one that works.
			k.Pass(context.Background())
			if h.says() != "0.180.0" || len(tried) != 2 {
				t.Fatalf("now %s, tried %v", h.says(), tried)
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

// Codex's own update command restarts its background service, whatever that
// does. It is asked only where nothing else can update Codex, and not under a turn.
func TestCodexsOwnCommandIsKeptAwayFromItsService(t *testing.T) {
	h, k, _ := codexThatUpdates(t, "exit 0")
	service := &computer{service: "0.180.0", serviceBusy: true}
	k.service = func() backgroundService { return fakeService{service} }
	k.serviceSource = service
	service.latest = "0.180.0"
	k.Pass(context.Background())
	if h.says() != "0.180.0" || exists(filepath.Join(h.state, "asked")) {
		t.Fatalf("now %s; its own command was asked: %v", h.says(), exists(filepath.Join(h.state, "asked")))
	}

	// Vite+: its own command alone, once the service rests.
	c := &computer{t: t, installed: "0.177.4", latest: "0.180.0", service: "0.180.0", serviceBusy: true}
	k = c.keeper(t.TempDir())
	k.source = func(agentcopy.Copy, string) (source, *left) {
		return &ownWay{source: c, dir: c.kept, paths: []string{c.file()}}, nil
	}
	k.Pass(context.Background())
	if got := k.status(); !got.Waiting || len(c.staged) != 0 || k.due() {
		t.Fatalf("under a turn of the service: %+v, tried %v", got, c.staged)
	}
	// One that begins while the new version is tried.
	c.serviceBusy = false
	check := k.check
	k.check = func(ctx context.Context, trial trial) (verdict, error) {
		c.serviceBusy = true
		return check(ctx, trial)
	}
	k.Pass(context.Background())
	if got := k.status(); !got.Waiting || c.installed != "0.177.4" || len(c.staged) != 1 || k.due() || k.Installing() {
		t.Fatalf("under a turn that began during the trial: %+v", got)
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

type busyAtLastLook struct {
	fakeService
	looks int
}

func (s *busyAtLastLook) AtWork(context.Context) (bool, error) {
	s.looks++
	return s.looks >= 3, nil
}

func TestCodexServiceStartsATurnAfterTheCopyWasKept(t *testing.T) {
	c := &computer{t: t, installed: "0.177.4", latest: "0.180.0", service: "0.180.0"}
	k := c.keeper(t.TempDir())
	service := &busyAtLastLook{fakeService: fakeService{c}}
	k.service = func() backgroundService { return service }
	k.source = func(agentcopy.Copy, string) (source, *left) {
		return &ownWay{source: c, dir: c.kept, paths: []string{c.file()}}, nil
	}
	before := diag.Last()
	k.Pass(context.Background())
	got := k.status()
	if !got.Waiting || got.Reason != "" || got.Version != c.installed || k.rec.Installing != nil || k.Installing() || k.due() || service.looks != 3 || exists(filepath.Join(c.kept, asideName)) {
		t.Fatalf("after %d looks: %+v, record %+v", service.looks, got, k.rec)
	}
	if events, _ := diag.After(before); len(events) != 0 {
		t.Fatalf("Watch heard %+v", events)
	}
}

func TestCodexNeverRestartsServiceAsFallbackAfterNPMFails(t *testing.T) {
	h, k, _ := codexThatUpdates(t, "exit 0")
	h.set("mode", "full")
	s := &computer{service: "0.180.0", latest: "0.180.0"}
	k.service = func() backgroundService { return fakeService{s} }
	k.serviceSource = s
	k.Pass(context.Background())
	if exists(filepath.Join(h.state, "asked")) || h.says() != "0.177.4" || h.installs() != "0.180.0" || k.status().Reason != ReasonFailed {
		t.Fatalf("its own command was asked: %t, installed %s, %+v", exists(filepath.Join(h.state, "asked")), h.installs(), k.status())
	}
}

func TestUnreadableLoginShellBlocksRetryAndServiceUpdate(t *testing.T) {
	restore := hostdeps.SetLoginShellProbe(func(string, string) ([]string, error) { return nil, context.DeadlineExceeded })
	defer restore()
	c := &computer{t: t, installed: "0.177.4", latest: "0.180.0", service: "0.177.4"}
	k := c.keeper(t.TempDir())
	k.Retry()
	k.Pass(context.Background())
	if got := k.status(); got.Reason != ReasonSettings || got.Version != "0.177.4" || len(c.staged)+len(c.installs)+len(c.serviceUpdates) != 0 || k.rec.RetryAt.IsZero() {
		t.Fatalf("could not read the shell: %+v after %+v", got, c)
	}
}

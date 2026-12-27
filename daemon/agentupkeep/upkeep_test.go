//go:build !windows

package agentupkeep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/diag"
)

// computer is a computer with one Codex and its background service.
type computer struct {
	t         *testing.T
	installed string // "" when it does not start
	latest    string
	atWork    bool
	// broken versions fail the check; stuck means Install changes nothing;
	// breaks means the installed version does not start.
	broken map[string]error
	stuck  bool
	breaks string
	// installErr is what the updater ends with, whatever it did.
	installErr error

	service      string
	serviceLeft  *left
	serviceBusy  bool
	serviceStuck bool

	staged, installs, serviceUpdates []string

	// kept is a folder with the one file that holds the installed version.
	kept string
}

func (c *computer) file() string { return filepath.Join(c.kept, "codex") }

func (c *computer) Keeps() (string, []string) { return c.kept, []string{c.file()} }

// put is what an updater does: it replaces the file.
func (c *computer) put(version string) {
	c.installed = version
	_ = os.Remove(c.file())
	if err := os.WriteFile(c.file(), []byte(version), 0o600); err != nil {
		c.t.Fatal(err)
	}
}

func (c *computer) Latest(context.Context) (string, error) {
	if c.latest == "" {
		return "", errors.New("offline")
	}
	return c.latest, nil
}
func (c *computer) Stage(_ context.Context, dir, _ string) (string, error) {
	c.staged = append(c.staged, c.latest)
	file := filepath.Join(dir, "codex")
	return file, os.WriteFile(file, []byte(c.latest), 0700)
}
func (c *computer) Install(_ context.Context, _, version string) error {
	c.installs = append(c.installs, version)
	switch {
	case c.stuck:
	case version == c.breaks:
		c.put("")
	default:
		c.put(version)
	}
	return c.installErr
}
func (c *computer) Command() string { return "npm install -g @openai/codex@latest" }

type fakeService struct{ c *computer }

func (s fakeService) Version() string                      { return s.c.service }
func (s fakeService) Left() *left                          { return s.c.serviceLeft }
func (s fakeService) AtWork(context.Context) (bool, error) { return s.c.serviceBusy, nil }
func (s fakeService) Update(context.Context, string, []string) error {
	s.c.serviceUpdates = append(s.c.serviceUpdates, s.c.latest)
	if !s.c.serviceStuck {
		s.c.service = s.c.latest
	}
	return nil
}

func (c *computer) keeper(state string) *keeper {
	if c.kept == "" {
		c.kept = c.t.TempDir()
		c.put(c.installed)
	}
	k := New(Options{StateDir: state, AtWork: func(string) bool { return c.atWork }}).agent("codex")
	k.resolve = func(string) (agentcopy.Copy, error) { return agentcopy.Copy{Program: "/x/codex"}, nil }
	k.identify = func(program string) (string, error) {
		if program == "/x/codex" {
			program = c.file()
		}
		return binaryDigest(program)
	}
	k.version = func(context.Context, string, []string) (string, error) {
		raw, _ := os.ReadFile(c.file())
		if c.installed != "" && c.installed != string(raw) { // a test may set it by hand
			c.put(c.installed)
			raw = []byte(c.installed)
		}
		if len(raw) == 0 {
			return "", errors.New("it does not start")
		}
		c.installed = string(raw)
		return c.installed, nil
	}
	k.source = func(agentcopy.Copy, string) (source, *left) { return c, nil }
	k.serviceSource, k.newest = c, c.Latest
	k.service = func() backgroundService { return fakeService{c} }
	k.check = func(context.Context, trial) (verdict, error) { return verdict{Version: c.latest}, c.broken[c.latest] }
	k.path = func() string { return "/usr/bin" }
	k.outside = func(agentcopy.Copy, bool, string) hold { return free }
	k.trials = filepath.Join(state, "trials")
	return k
}

func same(t *testing.T, what string, got, want []string) {
	t.Helper()
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("%s: %v, want %v", what, got, want)
	}
}

func TestANewCodexIsTriedOnceThenInstalled(t *testing.T) {
	c := &computer{t: t, installed: "0.177.4", latest: "0.180.0", service: "0.174.0", installErr: errors.New("exit status 127")}
	k := c.keeper(t.TempDir())
	told := 0
	k.opts.Updated = func() { told++ }
	k.Pass(context.Background())
	if told != 1 {
		t.Fatalf("told of the update %d times", told)
	}
	if c.installed != "0.180.0" || c.service != "0.180.0" {
		t.Fatalf("command %s, service %s", c.installed, c.service)
	}
	same(t, "tried", c.staged, []string{"0.180.0"})
	if got := k.status(); got != (Status{ID: "codex", Version: "0.180.0"}) {
		t.Fatalf("the page shows %+v, want the version alone", got)
	}
	k.Pass(context.Background())
	same(t, "installed", c.installs, []string{"0.180.0"})
}

func TestAVersionThatDoesNotWorkIsSkippedAndTheNextTried(t *testing.T) {
	c := &computer{t: t, installed: "0.177.4", latest: "0.178.0", service: "0.174.0", broken: map[string]error{"0.178.0": errors.New("Mewla does not read its screen")}}
	state := t.TempDir()
	seen := diag.Last()
	c.keeper(state).Pass(context.Background())
	same(t, "installed", c.installs, nil)
	same(t, "service updates", c.serviceUpdates, nil)
	events, _ := diag.After(seen)
	if len(events) != 1 || events[0].Kind != "agent_update" || !strings.Contains(events[0].Detail, "screen") {
		t.Fatalf("Watch heard %+v, want the one skipped version", events)
	}
	// Remembered across a restart, and on the page.
	k := c.keeper(state)
	k.Pass(context.Background())
	same(t, "tried", c.staged, []string{"0.178.0"})
	if got := k.status(); got.Reason != ReasonSkipped || got.Latest != "0.178.0" || got.Version != "0.177.4" {
		t.Fatalf("the page shows %+v", got)
	}
	// Try again gives it another try.
	k.Retry()
	k.Pass(context.Background())
	same(t, "tried", c.staged, []string{"0.178.0", "0.178.0"})
	c.latest = "0.179.0"
	k.Pass(context.Background())
	if c.installed != "0.179.0" || c.service != "0.179.0" {
		t.Fatalf("command %s, service %s after a version that works", c.installed, c.service)
	}
}

func TestACheckThatDidNotFinishCondemnsNothing(t *testing.T) {
	c := &computer{t: t, installed: "0.177.4", latest: "0.180.0", broken: map[string]error{"0.180.0": errCheckLate}}
	k := c.keeper(t.TempDir())
	k.Pass(context.Background())
	same(t, "installed", c.installs, nil)
	if got := k.status(); got.Reason != ReasonFailed || got.Cause == "" {
		t.Fatalf("the page shows %+v", got)
	}
	c.broken = nil
	k.Pass(context.Background())
	same(t, "installed", c.installs, []string{"0.180.0"})
}

func TestNothingChangesUnderARunningTurn(t *testing.T) {
	c := &computer{t: t, installed: "0.177.4", latest: "0.180.0", service: "0.174.0", atWork: true}
	k := c.keeper(t.TempDir())
	now := time.Unix(1_800_000_000, 0)
	k.now = func() time.Time { return now }
	k.Pass(context.Background())
	if len(c.staged)+len(c.installs)+len(c.serviceUpdates) != 0 {
		t.Fatalf("under a turn: tried %v, installed %v, service %v", c.staged, c.installs, c.serviceUpdates)
	}
	now = now.Add(12 * time.Hour) // a persistent turn that sleeps
	if k.due() {
		t.Fatal("due while the turn goes on")
	}
	c.atWork = false
	if !k.due() {
		t.Fatal("not due once the turn has ended")
	}
	k.Pass(context.Background())
	if c.installed != "0.180.0" || c.service != "0.180.0" {
		t.Fatalf("command %s, service %s once the turn has ended", c.installed, c.service)
	}

	// The service has turns of its own, from terminals outside Mewla.
	c.service, c.serviceBusy = "0.174.0", true
	c.serviceUpdates = nil
	k.Pass(context.Background())
	same(t, "service updates under its turn", c.serviceUpdates, nil)
	if k.due() {
		t.Fatal("asks again at once")
	}
	now, c.serviceBusy = now.Add(serviceEvery), false
	if !k.due() {
		t.Fatal("never looks at the service again")
	}
	k.Pass(context.Background())
	same(t, "service updates", c.serviceUpdates, []string{"0.180.0"})
}

func TestABrokenInstallGoesBack(t *testing.T) {
	c := &computer{t: t, installed: "0.177.4", latest: "0.180.0", breaks: "0.180.0"}
	k := c.keeper(t.TempDir())
	k.Pass(context.Background())
	same(t, "installed", c.installs, []string{"0.180.0"}) // back without the updater
	want := Status{Cause: "it does not start", ID: "codex", Version: "0.177.4", Latest: "0.180.0", Reason: ReasonFailed, Command: c.Command()}
	if got := k.status(); got != want {
		t.Fatalf("the page shows %+v, want %+v", got, want)
	}
}

func TestWhatIsLeftAloneIsSaidOnlyWhenItIsBehind(t *testing.T) {
	c := &computer{t: t, installed: "0.177.4", latest: "0.177.4", service: "0.177.4", serviceLeft: &left{Code: ReasonPinned}}
	k := c.keeper(t.TempDir())
	k.source = func(agentcopy.Copy, string) (source, *left) { return nil, &left{Code: ReasonInApp, App: "ChatGPT"} }
	k.Pass(context.Background())
	if got := k.status(); got != (Status{ID: "codex", Version: "0.177.4"}) {
		t.Fatalf("current, yet the page shows %+v", got)
	}
	c.latest = "0.180.0"
	k.Pass(context.Background())
	if got := k.status(); got != (Status{ID: "codex", Version: "0.177.4", Latest: "0.180.0", Reason: ReasonInApp, App: "ChatGPT"}) {
		t.Fatalf("behind: %+v", got)
	}
	same(t, "installed", c.installs, nil)
	same(t, "service updates", c.serviceUpdates, nil)
	// The command is current, its service was put on one release.
	c.installed = "0.180.0"
	k.Pass(context.Background())
	if got := k.status(); got.Reason != ReasonPinned || !got.Service || got.Version != "0.180.0" {
		t.Fatalf("the service is behind: %+v", got)
	}
}

func TestAnUnknownModelAsksForANewerCodex(t *testing.T) {
	c := &computer{t: t, installed: "0.177.4", latest: "0.177.4"}
	k := c.keeper(t.TempDir())
	k.Pass(context.Background())
	k.SetModels(func() []string { return []string{"gpt-6.2-sol"} })
	for _, model := range []string{"", "gpt-6.2-sol", "GPT-6.2-Sol", "deepseek-v5"} {
		if k.Wanted(model); k.due() {
			t.Fatalf("%q asks for a newer Codex", model)
		}
	}
	if k.Wanted("gpt-6.3-astra"); !k.due() {
		t.Fatal("a model it does not list asks for nothing")
	}
	k.Pass(context.Background())
	if k.Wanted("gpt-6.3-astra"); k.due() {
		t.Fatal("asks again at once")
	}
}

func TestPinnedRelease(t *testing.T) {
	const release = "0.180.0-x86_64-unknown-linux-musl"
	for name, test := range map[string]struct {
		current, marker string
		history, want   bool
	}{
		"the newest":                {release, release, true, false},
		"one release by name":       {release, "", true, true},
		"another than the noted":    {release, "0.179.0-x86_64-unknown-linux-musl", true, true},
		"older than the note":       {release, "", false, false},
		"a copy of the command":     {"local-524baeb2-aarch64-apple-darwin", "", true, true},
		"nothing installed at root": {"", "", false, false},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			write := func(name, text string) {
				if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if test.current != "" {
				if err := os.Symlink(filepath.Join(root, "releases", test.current), filepath.Join(root, "current")); err != nil {
					t.Fatal(err)
				}
			}
			if test.marker != "" {
				write("auto-update-version", test.marker)
			}
			if test.history {
				write("selection-history", release)
			}
			if got := pinnedRelease(root); got != test.want {
				t.Fatalf("pinned = %v, want %v", got, test.want)
			}
		})
	}
}

func TestNewer(t *testing.T) {
	for _, test := range []struct {
		a, b string
		want bool
	}{
		{"0.180.0", "0.177.4", true}, {"0.177.4", "0.180.0", false}, {"0.180.0", "0.180.0", false}, {"1.0.0", "0.999.0", true},
		{"0.181.0-alpha.1", "0.180.0", false}, {"0.181.0", "0.0.0-dev", false}, {"", "0.1.0", false},
	} {
		if got := newer(test.a, test.b); got != test.want {
			t.Errorf("newer(%q, %q) = %v", test.a, test.b, got)
		}
	}
}

// A failing executable can still have a running process in a turn.
func TestTryAgainWaitsForATurnEvenWhenCodexDoesNotStart(t *testing.T) {
	for name, test := range map[string]struct {
		err    error
		atWork bool
		want   bool
	}{
		"slow under a turn": {errCheckLate, true, false},
		"slow":              {errCheckLate, false, true},
		"dead under a turn": {errors.New("it does not say its version: exit status 1"), true, false},
		"dead":              {errors.New("exit status 1"), false, true},
	} {
		t.Run(name, func(t *testing.T) {
			c := &computer{t: t, installed: "0.180.0", latest: "0.180.0", atWork: test.atWork}
			state := t.TempDir()
			k := c.keeper(state)
			answers := k.version
			trouble := test.err
			ask := func(ctx context.Context, program string, env []string) (string, error) {
				if trouble != nil && len(c.installs) == 0 {
					return "", trouble
				}
				return answers(ctx, program, env)
			}
			k.version = ask
			k.Retry()
			k.Pass(context.Background())
			if got := len(c.installs) > 0; got != test.want {
				t.Fatalf("installed %v, the page shows %+v", c.installs, k.status())
			}
			if test.want {
				return
			}
			if got := k.status(); !got.Waiting || k.due() {
				t.Fatalf("does not wait: %+v", got)
			}
			// The wish outlives the daemon, and is granted when the turn ends.
			c.atWork = false
			k = c.keeper(state)
			k.version = ask
			if !k.due() {
				t.Fatal("not due once the turn has ended")
			}
			k.Pass(context.Background())
			same(t, "installed", c.installs, []string{"0.180.0"})
		})
	}
}

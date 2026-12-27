//go:build !windows

package agentupkeep

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

// personHome is a throwaway home with nothing of the person's in its way.
func personHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	for _, name := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "GROK_HOME", "GROK_DISABLE_AUTOUPDATER", "OPENCODE_DISABLE_AUTOUPDATE", "PI_SELF_UPDATE_COMMAND", "PI_CODING_AGENT_DIR"} {
		t.Setenv(name, "")
	}
	return home
}

func put(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), mode)); err != nil {
		t.Fatal(err)
	}
}

func swap[T any](t *testing.T, at *T, to T) {
	t.Helper()
	was := *at
	*at = to
	t.Cleanup(func() { *at = was })
}

func says(name, version string) string {
	return fmt.Sprintf("#!/bin/sh\necho '%s%s'\n", name, version)
}

// releases is a site with an agent's newest version and its installer.
func releases(t *testing.T, latest, installer string) (string, *int) {
	fetched := 0
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/install") {
			fetched++
			fmt.Fprint(w, installer)
			return
		}
		fmt.Fprint(w, latest)
	}))
	t.Cleanup(site.Close)
	return site.URL, &fetched
}

// ownKeeper keeps one agent in the home of the test.
func ownKeeper(t *testing.T, id, home string, dirs ...string) *keeper {
	path := joinPath(append(dirs, "/usr/bin", "/bin")...)
	k := New(Options{StateDir: t.TempDir()}).agent(id)
	k.path = func() string { return path }
	k.resolve = func(name string) (agentcopy.Copy, error) {
		return agentcopy.Resolver{Home: home, PATH: path, Look: func(name string) (string, error) { return lookIn(path, name) }}.Resolve(name)
	}
	k.trials = filepath.Join(t.TempDir(), "trials")
	k.check = func(ctx context.Context, tried trial) (verdict, error) {
		version, err := k.version(ctx, tried.Program, []string{"PATH=" + tried.PATH})
		if tried.Old == "" {
			if c, e := k.resolve(k.command()); e != nil || c.Program != tried.Program {
				t.Error("staged without the version before")
			}
		}
		return verdict{Version: version, Resumes: true}, err
	}
	return k
}

func saysNow(program string) string {
	out, _ := exec.Command(program, "--version").Output()
	return strings.TrimSpace(string(out))
}

func TestGrokIsUpdatedAsItsUpdaterLeavesIt(t *testing.T) {
	home := personHome(t)
	grok := filepath.Join(home, ".grok")
	swap(t, &grokSystemDir, filepath.Join(home, "etc"))
	for _, version := range []string{"1.0.70", "1.0.77", "1.0.92"} {
		put(t, filepath.Join(grok, "downloads", "grok-"+version+"-linux-x86_64"), says("grok ", version), 0o755)
	}
	if err := os.MkdirAll(filepath.Join(grok, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"grok", "agent"} {
		if err := os.Symlink("../downloads/grok-1.0.92-linux-x86_64", filepath.Join(grok, "bin", name)); err != nil {
			t.Fatal(err)
		}
	}
	const config = "[cli]\nauto_update = true\n[models]\ndefault = \"grok-5\"\n"
	put(t, filepath.Join(grok, "config.toml"), config, 0o600)
	site, fetched := releases(t, "1.0.116\n", `#!/bin/bash
[ -n "$GROK_API_KEY$XAI_API_KEY" ] && exit 9
mkdir -p "$HOME/.grok/bin" "$HOME/.grok/downloads"
printf '#!/bin/sh\necho "grok '$1' (abc) [stable]"\n' > "$HOME/.grok/downloads/grok-$1-linux-x86_64"
chmod +x "$HOME/.grok/downloads/grok-$1-linux-x86_64"
ln -s "../downloads/grok-$1-linux-x86_64" "$HOME/.grok/bin/grok"
`)
	t.Setenv("XAI_API_KEY", "secret")
	swap(t, &grokInstallerURL, site+"/install")
	swap(t, &grokChannelURLs, []string{"http://127.0.0.1:1/%s", site + "/%s"})
	swap(t, &processes, func(func([]string) bool) ([]process, bool) { return nil, true })
	bin := filepath.Join(grok, "bin")
	k := ownKeeper(t, "grok", home, bin)
	k.Pass(context.Background())
	if got := k.status(); got != (Status{ID: "grok", Version: "1.0.116"}) {
		t.Fatalf("the page shows %+v", got)
	}
	for _, name := range []string{"grok", "agent"} {
		if link, _ := os.Readlink(filepath.Join(bin, name)); link != "../downloads/grok-1.0.116-linux-x86_64" || saysNow(filepath.Join(bin, name)) != "grok 1.0.116 (abc) [stable]" {
			t.Fatalf("%s is %s", name, link)
		}
	}
	files, _ := filepath.Glob(filepath.Join(grok, "downloads", "*"))
	if len(files) != 2 || *fetched != 1 {
		t.Fatalf("%d downloads, left %v; want the new one and the one before", *fetched, files)
	}
	if raw, _ := os.ReadFile(filepath.Join(grok, "config.toml")); string(raw) != config {
		t.Fatalf("the person's config is now %s", raw)
	}

	copy, err := k.resolve("grok")
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{
		"[cli]\nauto_update = false\n":            ReasonTurnedOff,
		"[cli]\nmaximum_version = \"1.0.92\"\n":   ReasonPinned,
		"[cli]\nchannel = \"alpha\"\n":            ReasonOtherTool,
		"[cli]\nchannel = \"stable\"\n":           "",
		"[models]\ndefault = \"x\"\n":             "",
		"[cli]\nrequired_maximum_version=\"1\"\n": ReasonPinned,
	} {
		put(t, filepath.Join(grok, "config.toml"), text, 0o600)
		got := ""
		if _, leave := grokSource(copy, k.path()); leave != nil {
			got = leave.Code
		}
		if got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	put(t, filepath.Join(home, "etc", "requirements.toml"), "", 0o600)
	if _, leave := grokSource(copy, k.path()); leave == nil || leave.Code != ReasonTurnedOff {
		t.Error("one that an organisation sets up is updated")
	}
}

// opencodeHome is a home with OpenCode's own install and a newer release.
func opencodeHome(t *testing.T) (*keeper, string, *int) {
	home := personHome(t)
	program := filepath.Join(home, ".opencode", "bin", "opencode")
	put(t, program, says("", "2.0.32"), 0o755)
	site, fetched := releases(t, `{"version":"2.6.7"}`, `#!/bin/bash
[ "$1 $3" = "--version --no-modify-path" ] || exit 9
mkdir -p "$HOME/.opencode/bin"; printf '#!/bin/sh\necho '$2'\n' > "$HOME/.opencode/bin/opencode"; chmod +x "$HOME/.opencode/bin/opencode"
`)
	swap(t, &opencodeInstallerURL, site+"/install")
	swap(t, &opencodeLatestURL, site+"/latest")
	swap(t, &processes, func(func([]string) bool) ([]process, bool) { return nil, true })
	return ownKeeper(t, "opencode", home, filepath.Dir(program)), program, fetched
}

func TestOpenCodeIsUpdatedUnderTheOneThatRuns(t *testing.T) {
	k, program, fetched := opencodeHome(t)
	open, err := os.Open(program) // what runs keeps the file it has
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	was, _ := open.Stat()
	aligned := ""
	k.stale = func(version string) bool { return aligned == "" }
	k.align = func(_ context.Context, _ agentcopy.Copy, version string, _ []string) error {
		aligned = version
		return nil
	}
	k.Pass(context.Background())
	now, _ := os.Stat(program)
	if got := k.status(); got != (Status{ID: "opencode", Version: "2.6.7"}) || saysNow(program) != "2.6.7" || *fetched != 1 || os.SameFile(was, now) || aligned != "2.6.7" {
		t.Fatalf("the page shows %+v, %d downloads, its service is on %q", got, *fetched, aligned)
	}
}

func TestOpenCodeWhosePersonDecidesItselfIsLeft(t *testing.T) {
	k, program, fetched := opencodeHome(t)
	k.align = nil
	config := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(program))), ".config", "opencode", "opencode.jsonc")
	for text, want := range map[string]string{
		"{\n  // no updates\n  \"update\": \"disable\", /* really */\n}": ReasonTurnedOff,
		`{"autoupdate": false}`:                   ReasonTurnedOff,
		`{"autoupdate": "notify"}`:                ReasonNotify,
		`{"update": "notify"}`:                    ReasonNotify,
		`{"update": "auto", "autoupdate": false}`: "",
		`{"theme": "x"}`:                          "",
		"{\"provider\": {\"url\": \"http://x//y\", \"a\": [1, 2, ],}, \"update\": \"disable\",}": ReasonTurnedOff,
	} {
		put(t, config, text, 0o600)
		if got := opencodeUpdates(); got != want {
			t.Errorf("%s: left alone for %q, want %q", text, got, want)
		}
	}
	// Asked to be told: told, and nothing is fetched or installed.
	put(t, config, `{"update": "notify"}`, 0o600)
	k.Pass(context.Background())
	if got := k.status(); got != (Status{ID: "opencode", Version: "2.0.32", Latest: "2.6.7", Reason: ReasonNotify, Command: "opencode upgrade"}) || saysNow(program) != "2.0.32" || *fetched != 0 {
		t.Fatalf("the page shows %+v after %d downloads", got, *fetched)
	}
	// Nothing written: updated.
	put(t, config, `{}`, 0o600)
	k.Pass(context.Background())
	if got := k.status(); got != (Status{ID: "opencode", Version: "2.6.7"}) {
		t.Fatalf("the page shows %+v", got)
	}
}

func TestOpenCodeOneIsLeftWithTheWayToTwo(t *testing.T) {
	k, program, fetched := opencodeHome(t)
	put(t, program, says("", "1.4.3"), 0o755)
	k.Pass(context.Background())
	if got := k.status(); got.Reason != ReasonOtherTool || got.Command == "" || *fetched != 0 {
		t.Fatalf("the page shows %+v after %d downloads", got, *fetched)
	}
}

// A version that open ones of before do not go on beside waits for them.
func TestAVersionThatOpenOnesDoNotSurviveWaitsUntilTheyAreClosed(t *testing.T) {
	k, program, fetched := opencodeHome(t)
	check := k.check
	k.check = func(ctx context.Context, tried trial) (verdict, error) {
		passed, err := check(ctx, tried)
		passed.Closed = true
		return passed, err
	}
	screens := []process{{args: []string{"opencode", "--session", "ses_x"}}}
	processes = func(match func([]string) bool) (found []process, known bool) {
		for _, p := range screens {
			if match(p.args) {
				found = append(found, p)
			}
		}
		return found, true
	}
	k.Pass(context.Background())
	if got := k.status(); !got.Waiting || !got.Open || got.Version != "2.0.32" || k.due() {
		t.Fatalf("under an open one: %+v", got)
	}
	screens = nil
	if !k.due() {
		t.Fatal("not due once it is closed")
	}
	k.Pass(context.Background())
	if saysNow(program) != "2.6.7" || *fetched != 2 {
		t.Fatalf("now %s after %d downloads", saysNow(program), *fetched)
	}
}

func TestWhatOutsideMewlaKeepsAnAgent(t *testing.T) {
	personHome(t)
	copy := agentcopy.Copy{Launcher: "/h/bin/x", Root: "/h/x", Manager: agentcopy.NPM}
	for _, test := range []struct {
		outside func(agentcopy.Copy, bool, string) hold
		copy    agentcopy.Copy
		args    string
		session string
		want    hold
	}{
		{codexOutside, copy, "codex exec hello", "", turn},
		{codexOutside, copy, "codex", "", free},
		{codexOutside, copy, "/other/codex exec hello", "", free},
		{grokOutside, copy, "grok -p hello", "", turn},
		{grokOutside, copy, "/h/x/downloads/grok --single=hello", "", turn},
		{grokOutside, copy, "/other/grok --single=hello", "", free},
		{grokOutside, copy, "grok", "", free},
		{piOutside, copy, "pi", "", open},
		{piOutside, copy, "pi", "brain", free},
		{piOutside, copy, "node /h/bin/pi --session x", "", open},
		{piOutside, agentcopy.Copy{Manager: agentcopy.Installer}, "pi", "", free},
		{piOutside, copy, "node /h/bin/pip", "", free},
	} {
		p := process{args: strings.Fields(test.args), session: test.session}
		processes = func(match func([]string) bool) ([]process, bool) {
			if match(p.args) {
				return []process{p}, true
			}
			return nil, true
		}
		if got := test.outside(test.copy, false, "brain"); got != test.want {
			t.Errorf("%s: %v, want %v", test.args, got, test.want)
		}
	}
	// Not to know what runs is no reason to go ahead.
	processes = func(func([]string) bool) ([]process, bool) { return nil, false }
	for name, got := range map[string]hold{
		"codex": codexOutside(copy, false, "brain"), "grok": grokOutside(copy, false, "brain"),
		"pi": piOutside(copy, false, "brain"), "opencode": opencodeOutside(copy, true, "brain"),
	} {
		if got == free {
			t.Errorf("%s is replaced though its processes cannot be listed", name)
		}
	}
	processes = running
}

// What a person runs themselves is seen, on macOS too, and an unreadable list
// would hold every update back.
func TestTheProcessesOfThisComputerAreListed(t *testing.T) {
	sleep := exec.Command("sleep", "30")
	if err := sleep.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sleep.Process.Kill(); _ = sleep.Wait() }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		found, known := running(func(args []string) bool { return len(args) == 2 && runs(args, "sleep") && args[1] == "30" })
		if !known {
			t.Fatal("not known what runs")
		}
		if len(found) > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a process of this user is not found")
		}
	}
}

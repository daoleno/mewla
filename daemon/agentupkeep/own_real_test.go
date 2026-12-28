//go:build ghosttyvt && cgo && (linux || darwin)

package agentupkeep

import (
	"context"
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
	"github.com/daoleno/mewla/daemon/opencodeapi"
)

// realHome is a bench whose home this process takes for the person's.
func realHome(t *testing.T, path string) *bench {
	t.Helper()
	dir, err := os.MkdirTemp("", "o-")
	if err != nil {
		t.Fatal(err)
	}
	b, err := newBench(dir, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		b.Close()
		_ = os.RemoveAll(dir)
	})
	for _, name := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "OPENCODE_DISABLE_AUTOUPDATE", "PI_SELF_UPDATE_COMMAND"} {
		t.Setenv(name, "")
		_ = os.Unsetenv(name)
	}
	t.Setenv("HOME", b.home)
	t.Setenv("PATH", path)
	return b
}

func realKeeper(t *testing.T, id string, k *Keeper, path string) *keeper {
	agent := k.agent(id)
	agent.path = func() string { return path }
	agent.resolve = func(name string) (agentcopy.Copy, error) {
		return agentcopy.Resolver{Home: homeDir(), PATH: path, Look: func(name string) (string, error) { return lookIn(path, name) }}.Resolve(name)
	}
	agent.trials = filepath.Join(t.TempDir(), "trials")
	return agent
}

// TestRealOpenCodeIsUpdatedWithItsService updates a real OpenCode, with a
// screen open and a turn at work, to another real one that a site of this test
// gives out. No account, no tokens, no network:
//
//	MEWLA_TEST_OPENCODE=/newer/opencode MEWLA_TEST_OPENCODE_OLD=/older/opencode go test -tags ghosttyvt ./agentupkeep -run TestRealOpenCode
func TestRealOpenCodeIsUpdatedWithItsService(t *testing.T) {
	next, old := os.Getenv("MEWLA_TEST_OPENCODE"), os.Getenv("MEWLA_TEST_OPENCODE_OLD")
	if next == "" || old == "" {
		t.Skip("set MEWLA_TEST_OPENCODE and MEWLA_TEST_OPENCODE_OLD")
	}
	ctx := context.Background()
	path := "/usr/bin:/bin"
	b := realHome(t, path)
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9") // no way out, also for `opencode upgrade`
	program := filepath.Join(b.home, ".opencode", "bin", "opencode")
	path = filepath.Dir(program) + ":" + path
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(old, program, 0o755); err != nil {
		t.Fatal(err)
	}
	now := func(program string) string {
		version, _ := versionIn(ctx, opencodeSays, program, b.env)
		return version
	}
	was := now(program)
	version, err := versionIn(ctx, opencodeSays, next, b.env)
	if err != nil {
		t.Fatal(err)
	}
	fetched := 0
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest" {
			fmt.Fprintf(w, `{"version":%q}`, version)
			return
		}
		fetched++
		fmt.Fprintf(w, "mkdir -p \"$HOME/.opencode/bin\" && cp '%s' \"$HOME/.opencode/bin/opencode\"\n", next)
	}))
	defer site.Close()
	swap(t, &opencodeLatestURL, site.URL+"/latest")
	swap(t, &opencodeInstallerURL, site.URL+"/install")
	if err := opencodeTryout.setup(ctx, b, program); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(b.home, ".config", "opencode", "opencode.json")
	raw, _ := os.ReadFile(settings)
	settingsWere := strings.Replace(string(raw), `"disable"`, `"auto"`, 1)
	if err := os.WriteFile(settings, []byte(settingsWere), 0o600); err != nil {
		t.Fatal(err)
	}

	id, screen, err := opencodeTryout.turn(ctx, b, program, "")
	if err != nil {
		t.Fatal(err)
	}
	defer screen.Close()
	service, running := opencodeService()
	if !running || service.Version != was {
		t.Fatalf("the service is %+v", service)
	}

	swap(t, &opencodeapi.Runner, func(ctx context.Context, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, program, args...).Output()
	})

	// A turn at work, and Mewla does not know of it.
	k := realKeeper(t, "opencode", New(Options{StateDir: t.TempDir()}), path)
	b.model.command = "sleep 4; " + checkCommand
	word := b.model.begin()
	if err := opencodeSends(opencodeapi.WithBinary(ctx, program, b.env), id); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	k.Pass(ctx)
	if got := k.status(); !got.Waiting || got.Open || fetched != 0 || now(program) != was {
		t.Fatalf("under a turn: %+v after %d downloads", got, fetched)
	}
	if done, err := screen.waitFor(ctx, 15*time.Second, func(text string) bool { return strings.Contains(text, word) }); !done {
		t.Fatalf("the turn did not end: %v\n%s", err, screen.text())
	}
	if _, ran := b.model.state(); !ran {
		t.Fatal("the turn's command was cancelled")
	}

	rested := func() {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !k.due() && time.Now().Before(deadline); {
			time.Sleep(100 * time.Millisecond)
		}
	}
	rested()

	// A turn that begins in the open screen just as the new file is in place:
	// it runs to its end, once.
	runs := filepath.Join(b.home, "runs")
	b.model.command = "echo x >> '" + runs + "'; sleep 4; " + checkCommand
	asks, began := k.version, false
	k.version = func(ctx context.Context, path string, env []string) (string, error) {
		says, err := asks(ctx, path, env)
		if path == program && says == version && !began {
			began, word = true, b.model.begin()
			if err := opencodeSends(opencodeapi.WithBinary(ctx, old, b.env), id); err != nil {
				t.Error(err)
			}
			for deadline := time.Now().Add(5 * time.Second); !exists(runs) && time.Now().Before(deadline); {
				time.Sleep(50 * time.Millisecond)
			}
		}
		return says, err
	}
	k.Pass(ctx)
	if got := k.status(); !began || !got.Waiting || got.Version != was || now(program) != was {
		t.Fatalf("a turn began (%t) during the install: %+v", began, got)
	}
	if done, err := screen.waitFor(ctx, 15*time.Second, func(text string) bool { return strings.Contains(text, word) }); !done {
		t.Fatalf("the turn did not end: %v\n%s", err, screen.text())
	}
	raw, _ = os.ReadFile(runs)
	if _, ran := b.model.state(); !ran || string(raw) != "x\n" {
		t.Fatalf("the turn's command ended: %t; it ran %d times", ran, strings.Count(string(raw), "x"))
	}
	if after, running := opencodeService(); !running || after != service {
		t.Fatalf("the service is %+v, was %+v", after, service)
	}
	rested()

	started := time.Now()
	k.Pass(ctx)
	took := time.Since(started)
	if got := k.status(); got != (Status{ID: "opencode", Version: version}) || now(program) != version || fetched != 2 {
		t.Fatalf("%+v after %d downloads", got, fetched)
	}
	if after, running := opencodeService(); !running || after.Version != version || after.PID == service.PID {
		t.Fatalf("the service is %+v, was %+v", after, service)
	}
	if raw, _ := os.ReadFile(settings); string(raw) != settingsWere {
		t.Fatalf("the person's settings are now %s", raw)
	}
	// The screen that was open all along goes on.
	b.model.command = checkCommand
	word = b.model.begin()
	if err := opencodeSends(opencodeapi.WithBinary(ctx, program, b.env), id); err != nil {
		t.Fatal(err)
	}
	if shown, err := screen.waitFor(ctx, 15*time.Second, func(text string) bool { return strings.Contains(text, word) }); !shown {
		t.Fatalf("the open screen does not go on: %v\n%s", err, screen.text())
	}
	t.Logf("%s to %s with its service, in %s", was, version, took.Round(100*time.Millisecond))
}

// TestRealPiIsUpdatedOnceNoneIsOpen updates a real pi from npm, from the
// version MEWLA_TEST_PI_FROM names. It asks npm's registry, and downloads what
// npm's cache does not have:
//
//	MEWLA_TEST_PI_FROM=1.8.0 go test -tags ghosttyvt ./agentupkeep -run TestRealPiIsUpdated
func TestRealPiIsUpdatedOnceNoneIsOpen(t *testing.T) {
	from := os.Getenv("MEWLA_TEST_PI_FROM")
	if from == "" {
		t.Skip("set MEWLA_TEST_PI_FROM")
	}
	ctx := context.Background()
	npm, err := exec.LookPath("npm")
	if err != nil {
		t.Fatal(err)
	}
	cache, err := exec.Command(npm, "config", "get", "cache").Output()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("npm_config_cache", strings.TrimSpace(string(cache)))
	path := filepath.Dir(npm) + ":/usr/bin:/bin"
	b := realHome(t, path)
	prefix := filepath.Join(b.home, "node")
	_, _ = exec.Command(npm, "install", "-g", "--prefix", prefix, "--prefer-offline", "--ignore-scripts", "--no-audit", "--no-fund", piPackage+"@"+from).CombinedOutput()
	program := filepath.Join(prefix, "bin", "pi")
	path = filepath.Dir(program) + ":" + path
	if got, err := versionIn(ctx, piSays, program, append(b.env, "PATH="+path)); got != from {
		t.Fatalf("installed %q: %v", got, err)
	}
	if err := piTryout.setup(ctx, b, program); err != nil {
		t.Fatal(err)
	}
	b.env = append(b.env, "PATH="+path)
	_, screen, err := piTryout.turn(ctx, b, program, "")
	if err != nil {
		t.Fatal(err)
	}
	// Other pi of this computer are not this test's.
	swap(t, &processes, func(match func([]string) bool) (mine []process, known bool) {
		select {
		case <-screen.done:
		default:
			mine = append(mine, process{args: []string{"pi"}})
		}
		return mine, true
	})
	k := realKeeper(t, "pi", New(Options{StateDir: t.TempDir()}), path)
	k.Pass(ctx)
	if got := k.status(); !got.Waiting || !got.Open || got.Version != from {
		t.Fatalf("under an open one: %+v", got)
	}
	screen.Close()
	if !k.due() {
		t.Fatal("not due once it is closed")
	}
	started := time.Now()
	k.Pass(ctx)
	if got := k.status(); !newer(got.Version, from) || got != (Status{ID: "pi", Version: got.Version}) || k.rec.Proof == nil || !k.rec.Proof.Resumes || k.rec.Proof.Version != got.Version {
		t.Fatalf("%+v, noted %+v", got, k.rec)
	}
	t.Logf("%s to %s in %s", from, k.status().Version, time.Since(started).Round(100*time.Millisecond))
}

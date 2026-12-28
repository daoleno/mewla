//go:build !windows

package agentupkeep

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/workerproc"
)

// npmHome is a computer with a Codex from npm, and an npm that does to the
// files what the real one does: the old package goes aside under a fixed name,
// the new one is unpacked, the launcher is made again. MODE changes how it ends.
type npmHome struct {
	t                     *testing.T
	root, state, packages string
}

const fakeNPM = `#!/bin/sh
here=$(dirname "$0"); root=$(dirname "$here"); mode=$(cat "$here/mode")
last=""; prefix="$root"; global=no
while [ $# -gt 0 ]; do
  case "$1" in
    view) [ "$mode" = offline ] && { echo "npm error code ENOTFOUND" >&2; echo "npm error network request to https://registry.npmjs.org failed, reason: getaddrinfo ENOTFOUND registry.npmjs.org" >&2; exit 1; }
      cat "$here/latest"; exit 0 ;;
    --prefix) prefix="$2"; shift ;;
    -g) global=yes ;;
    *@*) last="$1" ;;
  esac; shift
done
version=${last##*@}; [ "$version" = latest ] && version=$(cat "$here/latest")
put() { mkdir -p "$1/bin"; printf '#!/bin/sh\ncase %s in broken) echo "cannot find its program" >&2; exit 1;; crash) kill -SEGV $$;; killed) kill -KILL $$;; esac\necho codex-cli %s\n' "$3" "$2" > "$1/bin/codex.js"; chmod +x "$1/bin/codex.js"; }
if [ $global = no ]; then
  put "$prefix/node_modules/@openai/codex" "$version" ok; mkdir -p "$prefix/node_modules/.bin"
  ln -s ../@openai/codex/bin/codex.js "$prefix/node_modules/.bin/codex"; exit 0
fi
echo "$version" >> "$here/installs"
[ "$mode" = full ] && { echo "npm error code ENOSPC" >&2; echo "npm error nospc no space left on device, write" >&2; exit 1; }
dir="$root/lib/node_modules/@openai"
if [ -e "$dir/.codex-aBcDeFgH" ]; then echo "npm error code ENOTEMPTY" >&2; exit 1; fi
[ -e "$dir/codex" ] && mv "$dir/codex" "$dir/.codex-aBcDeFgH"; rm -f "$here/codex"
if [ "$mode" = cut ]; then
  # npm starts unpacking as soon as it has moved the old package away.
  mkdir -p "$dir/codex/bin"
  echo "$version" > "$dir/codex/partial"
  : > "$here/cutting"; sleep 60
fi
[ "$mode" = slow ] && { : > "$here/cutting"; sleep 2; }
echo "some words nobody reads"
put "$dir/codex" "$version" "$mode"; ln -s ../lib/node_modules/@openai/codex/bin/codex.js "$here/codex"; rm -rf "$dir/.codex-aBcDeFgH"
exit 127
`

func newNPMHome(t *testing.T, installed, latest string) *npmHome {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir()) // macOS reaches its temporary folder through one
	if err != nil {
		t.Fatal(err)
	}
	h := &npmHome{t: t, root: filepath.Join(home, "node"), state: t.TempDir()}
	h.packages = filepath.Join(h.root, "lib", "node_modules", "@openai")
	for _, dir := range []string{filepath.Join(h.root, "bin"), h.packages} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	h.write("npm", fakeNPM, 0o755)
	h.set("mode", "ok")
	h.set("latest", installed)
	h.npm("install", "-g", "@openai/codex@"+installed)
	h.set("latest", latest)
	_ = os.Remove(h.bin("installs"))
	return h
}

func (h *npmHome) bin(name string) string { return filepath.Join(h.root, "bin", name) }
func (h *npmHome) write(name, text string, mode os.FileMode) {
	h.t.Helper()
	if err := os.WriteFile(h.bin(name), []byte(text), mode); err != nil {
		h.t.Fatal(err)
	}
}
func (h *npmHome) set(name, value string) { h.write(name, value+"\n", 0o644) }
func (h *npmHome) npm(args ...string)     { _ = exec.Command(h.bin("npm"), args...).Run() }
func (h *npmHome) installs() string {
	raw, _ := os.ReadFile(h.bin("installs"))
	return strings.Join(strings.Fields(string(raw)), " ")
}

// says is the version Codex runs as, "" when there is none.
func (h *npmHome) says() string {
	out, _ := exec.Command(h.bin("codex"), "--version").Output()
	return strings.TrimPrefix(strings.TrimSpace(string(out)), "codex-cli ")
}

// keeper is a daemon's, started now.
func (h *npmHome) keeper() *keeper {
	path := joinPath(filepath.Join(h.root, "bin"), "/usr/bin", "/bin")
	k := New(Options{StateDir: h.state}).agent("codex")
	k.path = func() string { return path }
	k.resolve = func(name string) (agentcopy.Copy, error) {
		return agentcopy.Resolver{Home: h.state, PATH: path, Look: func(name string) (string, error) { return lookIn(path, name) }}.Resolve(name)
	}
	k.source = codexInstall
	k.service = func() backgroundService { return fakeService{&computer{}} }
	k.outside = func(agentcopy.Copy, bool, string) hold { return free }
	// A copy pinned by hand checks the release channel directly, outside npm.
	k.newest = func(context.Context) (string, error) {
		raw, err := os.ReadFile(h.bin("latest"))
		return strings.TrimSpace(string(raw)), err
	}
	k.check = func(ctx context.Context, _ trial) (verdict, error) {
		version, err := k.newest(ctx)
		return verdict{Version: version}, err
	}
	k.trials = filepath.Join(h.state, "trials")
	return k
}

func (h *npmHome) nothingLeft() {
	h.t.Helper()
	left, _ := filepath.Glob(filepath.Join(h.packages, ".*"))
	trials, _ := filepath.Glob(filepath.Join(h.state, "trials", "*"))
	if len(left)+len(trials) != 0 {
		h.t.Fatalf("left behind: %v %v", left, trials)
	}
}

func (h *npmHome) until(what string, done func() bool) {
	h.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			h.t.Fatalf("not in time: %s", what)
		}
	}
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

// TestDaemonThatIsCutOff is no test of its own: it is the daemon that
// TestAnInstallCutOff… ends under its install.
func TestDaemonThatIsCutOff(t *testing.T) {
	root := os.Getenv("MEWLA_TEST_CUT_ROOT")
	if root == "" {
		t.Skip("run by another test")
	}
	h := &npmHome{t: t, root: root, state: os.Getenv("MEWLA_TEST_CUT_STATE"), packages: filepath.Join(root, "lib", "node_modules", "@openai")}
	h.keeper().Pass(context.Background())
}

func TestAnInstallCutOffWithTheComputerIsMendedAtTheNextStart(t *testing.T) {
	h := newNPMHome(t, "0.177.4", "0.180.0")
	h.set("mode", "cut")
	daemon := exec.Command(os.Args[0], "-test.run", "^TestDaemonThatIsCutOff$")
	daemon.Env = append(os.Environ(), "MEWLA_TEST_CUT_ROOT="+h.root, "MEWLA_TEST_CUT_STATE="+h.state)
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	h.until("npm has taken the old package away", func() bool { return exists(h.bin("cutting")) })
	// Everything ends at once, as with the power: the daemon first, or it
	// would go on.
	_ = daemon.Process.Kill()
	_ = daemon.Wait()
	records, err := workerproc.Processes(true)
	if err != nil {
		t.Fatal(err)
	}
	cut := 0
	for pid := range records {
		if args := workerproc.Args(pid); len(args) > 2 && args[1] == h.bin("npm") {
			if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
			cut++
		}
	}
	if cut != 1 || exists(h.bin("codex")) || !exists(filepath.Join(h.packages, ".codex-aBcDeFgH")) || !exists(filepath.Join(h.packages, "codex", "partial")) {
		t.Fatal("the test did not cut the install off")
	}

	// The next daemon, before anything has run: the page says it.
	k := h.keeper()
	page := k.shown(context.Background())
	if page == nil || page.Reason != ReasonRecovery || page.Version != "" || page.Updating {
		t.Fatalf("the page shows %+v", page)
	}
	// Without network too, and at once, not after the first ten minutes.
	h.set("mode", "offline")
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go k.Run(ctx)
	h.until("Codex is back", func() bool { return h.says() == "0.177.4" && !k.status().Updating })
	if got := k.status(); got.Reason != "" || got.Version != "0.177.4" {
		t.Fatalf("the page shows %+v", got)
	}
	// With it, the update is made again, over what npm left.
	h.set("mode", "ok")
	k.Pass(context.Background())
	if got := h.says(); got != "0.180.0" {
		t.Fatalf("now %q", got)
	}
	h.nothingLeft()
}

func TestAnInstallOutlivesTheDaemonAndTheNextOneWaitsForIt(t *testing.T) {
	h := newNPMHome(t, "0.177.4", "0.180.0")
	h.set("mode", "slow")
	ctx, stop := context.WithCancel(context.Background())
	go h.keeper().Pass(ctx)
	h.until("npm has taken the old package away", func() bool { return exists(h.bin("cutting")) })
	stop() // mewla restart, or Mewla's own update
	k := h.keeper()
	k.Pass(context.Background())
	if got := h.says(); got != "0.180.0" || h.installs() != "0.180.0" {
		t.Fatalf("now %q after installs of %q", got, h.installs())
	}
	if got := k.status(); got.Version != "0.180.0" || got.Reason != "" {
		t.Fatalf("the page shows %+v", got)
	}
	h.nothingLeft()
}

func TestAReleaseThatDoesNotStartGivesWayToTheOneThatDidWithoutNetwork(t *testing.T) {
	h := newNPMHome(t, "0.177.4", "0.180.0")
	h.set("mode", "broken")
	k := h.keeper()
	k.Pass(context.Background())
	if got := h.says(); got != "0.177.4" || h.installs() != "0.180.0" {
		t.Fatalf("now %q after installs of %q, want the old one back without npm", got, h.installs())
	}
	if got := k.status(); got.Reason != ReasonFailed || got.Version != "0.177.4" || got.Cause == "" {
		t.Fatalf("the page shows %+v", got)
	}
	h.nothingLeft()
}

// A program cut in half ends by a signal, not by a word.
func TestAReleaseThatCrashesGivesWayToTheOneThatWorked(t *testing.T) {
	for mode, want := range map[string]string{"crash": "It crashes", "killed": "It is stopped each time it starts"} {
		t.Run(mode, func(t *testing.T) {
			// Create and run the executable in one fixture at a time.
			// A concurrent fork can inherit an open writer to the script.
			h := newNPMHome(t, "0.177.4", "0.180.0")
			if got := h.says(); got != "0.177.4" {
				t.Fatalf("initial Codex: %q", got)
			}
			h.set("mode", mode)
			k := h.keeper()
			k.Pass(context.Background())
			if got := h.says(); got != "0.177.4" {
				t.Fatalf("now %q", got)
			}
			if got := *k.shown(context.Background()); got.Reason != ReasonFailed || got.Version != "0.177.4" || got.Cause != want {
				t.Fatalf("the page shows %+v", got)
			}
			h.nothingLeft()
		})
	}
}

func TestACodexThatCrashesIsSaidAtOnceAndInstalledOver(t *testing.T) {
	h := newNPMHome(t, "0.180.0", "0.180.0")
	k := h.keeper()
	k.Pass(context.Background())
	crash := func() {
		if err := os.WriteFile(filepath.Join(h.packages, "codex", "bin", "codex.js"), []byte("#!/bin/sh\nkill -SEGV $$\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	crash()
	want := Status{ID: "codex", Reason: ReasonBroken, Cause: "It crashes"}
	if got := *k.shown(context.Background()); got != want {
		t.Fatalf("before any pass the page shows %+v", got)
	}
	k.Pass(context.Background())
	if got := *k.shown(context.Background()); got.Reason != ReasonBroken || got.Version != "" {
		t.Fatalf("the page shows %+v", got)
	}
	k.Pass(context.Background())
	if got := h.says(); got != "0.180.0" {
		t.Fatalf("now %q", got)
	}
	// The person presses Try again: no second pass.
	crash()
	k.Retry()
	k.Pass(context.Background())
	if got := *k.shown(context.Background()); got != (Status{ID: "codex", Version: "0.180.0"}) {
		t.Fatalf("the page shows %+v", got)
	}
}

func TestANewCodexThatNeverAnswersGivesWayAfterAFewTries(t *testing.T) {
	h := newNPMHome(t, "0.177.4", "0.180.0")
	k := h.keeper()
	k.version = func(ctx context.Context, program string, env []string) (string, error) {
		version, err := versionIn(ctx, codexSays, program, env)
		if version == "0.180.0" {
			return "", errCheckLate
		}
		return version, err
	}
	for range unaskedTries - 1 {
		k.Pass(context.Background())
		if got := *k.shown(context.Background()); got.Reason != ReasonBroken || got.Version != "" || got.Cause != "It took too long" {
			t.Fatalf("the page shows %+v", got)
		}
	}
	k.Pass(context.Background())
	if got := *k.shown(context.Background()); h.says() != "0.177.4" || got.Reason != ReasonFailed || got.Version != "0.177.4" || h.installs() != "0.180.0" {
		t.Fatalf("now %q after installs of %q, the page shows %+v", h.says(), h.installs(), got)
	}
	h.nothingLeft()
}

func TestStoppedOnceIsNoVerdict(t *testing.T) {
	program := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(program, []byte("#!/bin/sh\n[ -e \"$0.once\" ] || { : > \"$0.once\"; kill -KILL $$; }\necho codex-cli 0.180.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if version, err := versionIn(context.Background(), codexSays, program, os.Environ()); version != "0.180.0" {
		t.Fatalf("%q %v", version, err)
	}
}

func TestACodexThatDoesNotStartIsSaidAndThenInstalledOver(t *testing.T) {
	h := newNPMHome(t, "0.180.0", "0.180.0")
	k := h.keeper()
	k.Pass(context.Background())
	if err := os.WriteFile(filepath.Join(h.packages, "codex", "bin", "codex.js"), []byte("#!/bin/sh\necho gone >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	k.Pass(context.Background())
	if got := k.status(); got.Reason != ReasonBroken || got.Version != "" || h.installs() != "" {
		t.Fatalf("the page shows %+v after installs of %q", got, h.installs())
	}
	k.Pass(context.Background())
	if got := h.says(); got != "0.180.0" {
		t.Fatalf("now %q", got)
	}
	if got := k.status(); got != (Status{ID: "codex", Version: "0.180.0"}) {
		t.Fatalf("the page shows %+v", got)
	}
}

func TestADaemonThatStartsMendsAtOnceWhateverWasPlanned(t *testing.T) {
	h := newNPMHome(t, "0.177.4", "0.180.0")
	first := h.keeper()
	copy, err := first.resolve("codex")
	if err != nil {
		t.Fatal(err)
	}
	src, _ := codexInstall(copy, first.path())
	kept, err := keep(src.Keeps())
	if err != nil {
		t.Fatal(err)
	}
	// An earlier daemon could not mend it, and meant to try within the hour.
	cut := &installing{From: "0.177.4", To: "0.180.0", Copy: copy, Kept: kept}
	mustSucceed(t, os.RemoveAll(filepath.Join(h.packages, "codex")))
	mustSucceed(t, os.Remove(h.bin("codex")))
	mustSucceed(t, cut.capture())
	if err := first.keepRecord(record{
		CheckedAt: time.Now(), RetryAt: time.Now().Add(soon), Version: "0.177.4", Latest: "0.180.0", Reason: ReasonBroken,
		Installing: cut,
	}); err != nil {
		t.Fatal(err)
	}
	h.set("mode", "offline")
	k := h.keeper()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go k.Run(ctx)
	h.until("Codex is back", func() bool { return h.says() == "0.177.4" })
}

func TestAnOlderCodexPutBackByHandIsLeftThere(t *testing.T) {
	h := newNPMHome(t, "0.177.4", "0.180.0")
	k := h.keeper()
	k.Pass(context.Background())
	h.npm("install", "-g", "@openai/codex@0.177.4")
	for range 2 {
		k = h.keeper()
		k.Pass(context.Background())
		if got := h.says(); got != "0.177.4" {
			t.Fatalf("overruled: now %q", got)
		}
	}
	if got := k.status(); got.Reason != ReasonPinned || got.Latest != "0.180.0" || got.Command == "" {
		t.Fatalf("the page shows %+v", got)
	}
	// Until they take a newer one themselves.
	h.npm("install", "-g", "@openai/codex@0.179.0")
	k.Pass(context.Background())
	if got := h.says(); got != "0.180.0" {
		t.Fatalf("still %q", got)
	}
}

func TestTryAgainWithoutNetworkSaysSoAndLooksAgainSoon(t *testing.T) {
	h := newNPMHome(t, "0.177.4", "0.180.0")
	h.set("mode", "full")
	k := h.keeper()
	now := time.Now()
	k.now = func() time.Time { return now }
	k.Pass(context.Background())
	if got := k.status(); got.Reason != ReasonFailed || got.Cause != "The disk is full" || got.Latest != "0.180.0" || got.Version != "0.177.4" {
		t.Fatalf("the page shows %+v", got)
	}
	h.set("mode", "offline")
	k.Retry()
	k.Pass(context.Background())
	if got := k.status(); got.Reason != ReasonFailed || got.Cause != "No network" || got.Latest != "0.180.0" {
		t.Fatalf("the page shows %+v", got)
	}
	if now = now.Add(soon); !k.due() {
		t.Fatal("not looked at again within the hour")
	}
}

func TestASessionThatStartsWaitsForTheInstall(t *testing.T) {
	h := newNPMHome(t, "0.177.4", "0.180.0")
	h.set("mode", "slow")
	k := h.keeper()
	done := make(chan struct{})
	go func() { defer close(done); k.Pass(context.Background()) }()
	h.until("npm has taken the old package away", func() bool { return exists(h.bin("cutting")) })
	if !k.Installing() || h.says() != "" {
		t.Fatal("the test met no install")
	}
	k.Launching()
	if got := h.says(); got != "0.180.0" {
		t.Fatalf("the Session would start %q", got)
	}
	<-done
	// One that has just started, and is no Session yet, holds the next one.
	h.set("latest", "0.181.0")
	k.Launching()
	k.Pass(context.Background())
	if got := k.status(); h.says() != "0.180.0" || !got.Waiting {
		t.Fatalf("replaced under a Session that starts: %q %+v", h.says(), got)
	}
}

func TestTheInstallersReleaseIsPutBackAndIsNotAPin(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "packages", "standalone")
	release := func(version string) string {
		dir := filepath.Join(root, "releases", version+"-x")
		if err := errors.Join(os.MkdirAll(filepath.Join(dir, "bin"), 0o755), os.WriteFile(filepath.Join(dir, "bin", "codex"), []byte(version), 0o755)); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	use := func(dir string) {
		_ = os.Remove(filepath.Join(root, "current"))
		if err := errors.Join(os.Symlink(dir, filepath.Join(root, "current")), os.WriteFile(filepath.Join(root, "auto-update-version"), []byte(filepath.Base(dir)), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	old := release("0.177.4")
	use(old)
	launcher := filepath.Join(home, "codex")
	if err := os.Symlink(filepath.Join(root, "current", "bin", "codex"), launcher); err != nil {
		t.Fatal(err)
	}
	src := &codexInstaller{home: home, launcher: launcher}
	kept, err := keep(src.Keeps())
	if err != nil {
		t.Fatal(err)
	}
	use(release("0.180.0"))
	if err := errors.Join(os.RemoveAll(old), os.WriteFile(filepath.Join(root, "selection-history"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := kept.restore(nil, nil); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(launcher); string(raw) != "0.177.4" || pinnedRelease(root) || exists(filepath.Join(root, "selection-history")) {
		t.Fatalf("back on %q, pinned %v", raw, pinnedRelease(root))
	}
}

func TestCause(t *testing.T) {
	npm := func(words string) error {
		return &toolError{command: "npm", err: errors.New("exit status 1"), words: words}
	}
	for _, test := range []struct {
		err  error
		want string
	}{
		{npm("npm error code ENOTFOUND\nnpm error network request failed"), "No network"},
		{npm("npm error code EACCES\nnpm error syscall rename"), "No permission to write there"},
		{npm("npm error code ETARGET\nnpm error notarget No matching version found\nnpm error A complete log of this run"), "notarget No matching version found"},
		{npm("npm error code E401\nnpm error Unable to reach https://me:secret@npm.example/x"), "Unable to reach https://npm.example/x"},
		{errors.Join(npm("x"), syscall.ENOSPC), "The disk is full"},
		{context.DeadlineExceeded, "It took too long"},
		{nil, ""},
	} {
		if got := cause(test.err); got != test.want {
			t.Errorf("cause(%v) = %q, want %q", test.err, got, test.want)
		}
	}
}

func TestStartupCheckOff(t *testing.T) {
	for text, want := range map[string]bool{"check_for_update_on_startup = false\n": true, "check_for_update_on_startup = true\n": false, "model = \"x\"\n[tui]\ncheck_for_update_on_startup = false\n": false, "": false} {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := startupCheckOff(home); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
}

func TestAHomebrewFormulaIsLeftWithATrueReason(t *testing.T) {
	src, leave := codexInstall(agentcopy.Copy{Manager: agentcopy.Homebrew, Package: "codex", Root: t.TempDir(), Formula: true}, "")
	if src != nil || leave == nil || leave.Code != ReasonOtherTool || leave.Command != "brew upgrade codex" {
		t.Fatalf("%v %+v", src, leave)
	}
}

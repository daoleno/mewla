package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/selfupdate"
	"github.com/daoleno/mewla/daemon/server"
)

func versionScript(version string) []byte {
	return []byte("#!/bin/sh\nif [ \"$1\" = version ]; then echo '{\"version\":\"" + version + "\"}'; exit 0; fi\nexit 0\n")
}

// releaseServer serves one signed stable release the way GitHub does: a
// /latest redirect, a signed manifest and a platform archive.
func releaseServer(t *testing.T, version string, binary []byte) (*selfupdate.Client, *int32) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "mewla", Mode: 0o755, Size: int64(len(binary)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(binary)
	_ = tw.Close()
	_ = gz.Close()
	name, err := selfupdate.PlatformArtifactName("linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(archive.Bytes())
	manifest, _ := json.Marshal(selfupdate.Manifest{
		SchemaVersion: 2, Product: "mewla", Version: version,
		Artifacts: []selfupdate.Artifact{{Path: name, Role: "daemon_archive", SHA256: hex.EncodeToString(digest[:]), Size: int64(archive.Len()), GOOS: "linux", GOARCH: "amd64"}},
	})
	var downloads int32
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/releases/tag/v"+version, http.StatusFound)
	})
	base := "/releases/download/v" + version + "/"
	mux.HandleFunc(base+selfupdate.ManifestAsset, func(w http.ResponseWriter, r *http.Request) { w.Write(manifest) })
	mux.HandleFunc(base+selfupdate.ManifestSignature, func(w http.ResponseWriter, r *http.Request) {
		w.Write(ed25519.Sign(private, manifest))
	})
	mux.HandleFunc(base+name, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&downloads, 1)
		w.Write(archive.Bytes())
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &selfupdate.Client{
		HTTPClient: srv.Client(), ReleasesURL: srv.URL + "/releases", PublicKey: public, GOOS: "linux", GOARCH: "amd64",
	}, &downloads
}

type updaterFixture struct {
	updater    *daemonUpdater
	installed  string
	handovers  chan *updateHandover
	downloads  *int32
	busy       *atomic.Value // what the computer is busy with (a quietReason); zero when quiet
	stateDir   string
	currentVer string
}

func newUpdaterFixture(t *testing.T, current, release string, releaseBinary []byte) updaterFixture {
	t.Helper()
	dir := t.TempDir()
	installed := filepath.Join(dir, "mewla")
	if err := os.WriteFile(installed, versionScript(current), 0o755); err != nil {
		t.Fatal(err)
	}
	client, downloads := releaseServer(t, release, releaseBinary)
	busy := &atomic.Value{}
	busy.Store(quietReason{})
	handovers := make(chan *updateHandover, 4)
	updater := newDaemonUpdater(current, filepath.Join(dir, "state"), "127.0.0.1:0", "daemon-1",
		func() quietReason { return busy.Load().(quietReason) }, func(h *updateHandover) { handovers <- h })
	updater.supported = true
	updater.installed = installed
	updater.newClient = func() (*selfupdate.Client, error) { return client, nil }
	updater.first, updater.interval, updater.quietPoll, updater.cap = 10*time.Millisecond, time.Hour, 20*time.Millisecond, time.Hour
	if err := os.MkdirAll(updater.stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return updaterFixture{updater: updater, installed: installed, handovers: handovers, downloads: downloads, busy: busy, stateDir: updater.stateDir, currentVer: current}
}

func TestSelfUpdateOnlyForStampedStableReleaseBuilds(t *testing.T) {
	defer func(previous string) { releaseBuild = previous }(releaseBuild)
	releaseBuild = ""
	if selfUpdateSupported("0.2.87", false) || selfUpdateSupported("0.2.87", true) {
		t.Fatal("an unstamped (dev or local) build must never update itself")
	}
	releaseBuild = "1"
	// Linux and Windows replace the daemon; a Mac only as the whole app: its daemon runs inside the signed
	// Mewla.app, and swapping the binary alone would break the signature and the screen grants with it.
	switch runtime.GOOS {
	case "linux", "windows":
		if !selfUpdateSupported("0.2.87", false) {
			t.Fatal("a stamped stable release build should update itself")
		}
	default:
		if selfUpdateSupported("0.2.87", false) {
			t.Fatalf("a stamped stable release build on %s outside the app must not update itself", runtime.GOOS)
		}
	}
	if !selfUpdateSupported("0.2.87", true) {
		t.Fatal("Mewla for Mac's daemon should update its app")
	}
	if selfUpdateSupported("0.2.88-beta.1", false) || selfUpdateSupported("0.2.88-beta.1", true) {
		t.Fatal("a beta must never update itself")
	}
	t.Setenv("MEWLA_NO_AUTOUPDATE", "1")
	if selfUpdateSupported("0.2.87", false) {
		t.Fatal("MEWLA_NO_AUTOUPDATE must switch updates off")
	}
	// Mewla for Mac 0.4.39's LaunchAgent sets it for the app's own daemon.
	if !selfUpdateSupported("0.2.87", true) {
		t.Fatal("Mewla for Mac's daemon must update its app under the LaunchAgent of 0.4.39 and earlier")
	}
	t.Setenv("MEWLA_NO_AUTOUPDATE", "")
	t.Setenv(selfupdate.ChildEnv, "1")
	if selfUpdateSupported("0.2.87", false) {
		t.Fatal("the trial child must not update")
	}
}

func TestDevBuildNeverChecksOrInstalls(t *testing.T) {
	f := newUpdaterFixture(t, "0.2.87", "0.2.88", versionScript("0.2.88"))
	f.updater.supported = false
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	f.updater.Run(ctx) // returns at once; nothing to check
	if err := f.updater.Install(); err != server.ErrUpdateUnavailable {
		t.Fatalf("Install on an unsupported build = %v", err)
	}
	select {
	case <-f.handovers:
		t.Fatal("handover requested by a build that does not update")
	default:
	}
	if atomic.LoadInt32(f.downloads) != 0 {
		t.Fatal("an unsupported build downloaded a release")
	}
	if status := f.updater.Status(); status.Supported || status.Version != "0.2.87" {
		t.Fatalf("status = %+v", status)
	}
}

// A staged update waits only for a quiet point (here a permission decision
// held open), stages once, says what it waits for, and installs the moment it
// is quiet, without touching the installed binary before the handover.
func TestAnUpdateWaitsForAQuietPointThenStagesOnceAndHandsOver(t *testing.T) {
	f := newUpdaterFixture(t, "0.2.87", "0.2.88", versionScript("0.2.88"))
	f.busy.Store(quietReason{What: "a model reply"})
	before, _ := os.ReadFile(f.installed)
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { f.updater.Run(ctx); close(done) }()

	select {
	case <-f.handovers:
		t.Fatal("restarted while a permission decision was held open")
	case <-time.After(300 * time.Millisecond):
	}
	status := f.updater.Status()
	if status.Latest != "0.2.88" || status.Updating || status.WaitingFor != "a model reply" || status.InstallBy == nil {
		t.Fatalf("while waiting, status = %+v, want the release offered, what it waits for and when it installs anyway", status)
	}
	if left := time.Until(*status.InstallBy); left < 50*time.Minute || left > time.Hour {
		t.Fatalf("install_by is %s away, want the cap", left)
	}
	f.busy.Store(quietReason{})
	select {
	case h := <-f.handovers:
		if h.Version != "0.2.88" || h.Staged != f.installed+selfupdate.StagedSuffix || h.DaemonID != "daemon-1" {
			t.Fatalf("handover = %+v", h)
		}
		if _, err := os.Stat(h.Staged); err != nil {
			t.Fatalf("staged binary missing: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no handover once quiet")
	}
	after, _ := os.ReadFile(f.installed)
	if !bytes.Equal(before, after) {
		t.Fatal("staging must not change the installed binary")
	}
	<-done
	if status := f.updater.Status(); !status.Updating || status.WaitingFor != "" {
		t.Fatalf("status after handover = %+v", status)
	}
	if n := atomic.LoadInt32(f.downloads); n != 1 {
		t.Fatalf("downloads = %d, want the release staged once while it waited", n)
	}
}

// The 11-17 starvation: a computer that is never idle never updated. Now a
// computer that never reaches a quiet point still installs once the cap has
// passed after staging.
func TestABusyComputerStillUpdatesWithinTheCap(t *testing.T) {
	f := newUpdaterFixture(t, "0.2.87", "0.2.88", versionScript("0.2.88"))
	f.busy.Store(quietReason{What: "a model reply"})
	f.updater.cap = 200 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := time.Now()
	go f.updater.Run(ctx)
	select {
	case h := <-f.handovers:
		if h.Version != "0.2.88" {
			t.Fatalf("handover = %+v", h)
		}
		if waited := time.Since(started); waited < 200*time.Millisecond {
			t.Fatalf("installed after %s, before the cap, while busy", waited)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a busy computer never updated: starvation")
	}
}

// What a person does or waits on is never cut, however long it lasts: a
// permission answer held open, a Screen view, an agent on the screen. The
// update says what it waits for and gives no install-by time, and installs
// the moment it ends.
func TestWhatAPersonWaitsOnHoldsTheUpdatePastTheCap(t *testing.T) {
	for _, reason := range []string{"a permission answer", "a message to Brain", "a Screen view", "an agent using the screen"} {
		f := newUpdaterFixture(t, "0.2.87", "0.2.88", versionScript("0.2.88"))
		f.busy.Store(quietReason{What: reason, Always: true})
		f.updater.cap = 50 * time.Millisecond
		ctx, cancel := context.WithCancel(context.Background())
		go f.updater.Run(ctx)
		select {
		case <-f.handovers:
			cancel()
			t.Fatalf("installed past the cap while waiting for %s", reason)
		case <-time.After(400 * time.Millisecond):
		}
		if status := f.updater.Status(); status.WaitingFor != reason || status.InstallBy != nil {
			cancel()
			t.Fatalf("waiting for %s: status = %+v, want it named and no install-by time", reason, status)
		}
		f.busy.Store(quietReason{})
		select {
		case <-f.handovers:
		case <-time.After(5 * time.Second):
			t.Fatalf("no install once %s ended", reason)
		}
		cancel()
	}
}

func TestUpdateQuietPoint(t *testing.T) {
	n := func(v int) func() int { return func() int { return v } }
	for _, tc := range []struct {
		approvals, inputs, viewers, agents, models int
		want                                       quietReason
	}{
		{0, 0, 0, 0, 0, quietReason{}},
		{1, 1, 1, 1, 3, quietReason{"a permission answer", true}},
		{0, 1, 1, 1, 2, quietReason{"a message to Brain", true}},
		{0, 0, 2, 1, 2, quietReason{"a Screen view", true}},
		{0, 0, 0, 1, 2, quietReason{"an agent using the screen", true}},
		{0, 0, 0, 0, 2, quietReason{"a model reply", false}},
	} {
		got := updateQuietPoint(quietCounts{HeldApprovals: n(tc.approvals), BrainInputs: n(tc.inputs), Viewers: n(tc.viewers), ScreenAgents: n(tc.agents), ModelRequests: n(tc.models)})
		if got != tc.want {
			t.Fatalf("quiet point %+v = %+v, want %+v", tc, got, tc.want)
		}
	}
	if got := updateQuietPoint(quietCounts{}); got != (quietReason{}) {
		t.Fatalf("no counts = %+v, want quiet", got)
	}
}

func TestUpdateButtonInstallsNow(t *testing.T) {
	f := newUpdaterFixture(t, "0.2.87", "0.2.88", versionScript("0.2.88"))
	f.busy.Store(quietReason{What: "a permission answer", Always: true}) // the button does not wait for a quiet point
	if err := f.updater.Install(); err != nil {
		t.Fatal(err)
	}
	select {
	case h := <-f.handovers:
		if h.Version != "0.2.88" {
			t.Fatalf("handover = %+v", h)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("button did not start the update")
	}
}

func TestNothingToInstallWhenCurrent(t *testing.T) {
	f := newUpdaterFixture(t, "0.2.88", "0.2.88", versionScript("0.2.88"))
	if _, err := f.updater.stage(context.Background()); err != server.ErrUpdateUnavailable {
		t.Fatalf("stage when current = %v", err)
	}
	if status := f.updater.Status(); status.Latest != "" {
		t.Fatalf("status = %+v", status)
	}
}

func TestRolledBackVersionIsNotOfferedAgain(t *testing.T) {
	f := newUpdaterFixture(t, "0.2.87", "0.2.88", versionScript("0.2.88"))
	if err := selfupdate.RecordFailure(f.stateDir, selfupdate.Failure{Version: "0.2.88", Reason: "exited", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.updater.stage(context.Background()); err != server.ErrUpdateUnavailable {
		t.Fatalf("stage of a rolled-back version = %v", err)
	}
	status := f.updater.Status()
	if status.Latest != "" || !strings.Contains(status.Error, "0.2.88") {
		t.Fatalf("status = %+v, want the failure reported and nothing offered", status)
	}
	if atomic.LoadInt32(f.downloads) != 0 {
		t.Fatal("downloaded a version that already failed")
	}
}

func TestBrokenDownloadChangesNothing(t *testing.T) {
	f := newUpdaterFixture(t, "0.2.87", "0.2.88", []byte("#!/bin/sh\nexit 1\n")) // does not run
	err := f.updater.installNow(context.Background())
	if err == nil || !strings.Contains(err.Error(), "stage update") {
		t.Fatalf("install = %v", err)
	}
	select {
	case <-f.handovers:
		t.Fatal("handed over to a binary that does not run")
	default:
	}
	if _, err := os.Stat(f.installed + selfupdate.StagedSuffix); !os.IsNotExist(err) {
		t.Fatal("staged file left behind")
	}
	if f.updater.Status().Updating {
		t.Fatal("a failed install must not stay 'updating'")
	}
}

func TestProbeUpdatedDaemonNeedsTheSameInstallationOnTheNewVersion(t *testing.T) {
	answer := func(id, version string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"status":"ok","daemon_id":%q,"version":%q}`, id, version)
		}))
		t.Cleanup(srv.Close)
		return strings.TrimPrefix(srv.URL, "http://")
	}
	if err := probeUpdatedDaemon(answer("d1", "0.2.88"), "d1", "0.2.88"); err != nil {
		t.Fatal(err)
	}
	if probeUpdatedDaemon(answer("d1", "0.2.87"), "d1", "0.2.88") == nil {
		t.Fatal("the old version answering must not pass the gate")
	}
	if probeUpdatedDaemon(answer("other", "0.2.88"), "d1", "0.2.88") == nil {
		t.Fatal("another installation answering must not pass the gate")
	}
	if probeUpdatedDaemon("127.0.0.1:1", "d1", "0.2.88") == nil {
		t.Fatal("nothing listening must not pass the gate")
	}
}

func TestOnlyOneInstallRunsAtATime(t *testing.T) {
	f := newUpdaterFixture(t, "0.2.87", "0.2.88", versionScript("0.2.88"))
	if err := f.updater.installNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	staged := f.installed + selfupdate.StagedSuffix
	if _, err := f.updater.stage(context.Background()); err != errInProgress {
		t.Fatalf("staging after the handover = %v, want errInProgress", err)
	}
	if err := f.updater.installNow(context.Background()); err != errInProgress {
		t.Fatalf("button during an install = %v, want errInProgress", err)
	}
	if _, err := os.Stat(staged); err != nil {
		t.Fatalf("a second install must not disturb the staged binary: %v", err)
	}
	if len(f.handovers) != 1 || atomic.LoadInt32(f.downloads) != 1 {
		t.Fatalf("handovers %d, downloads %d; want one of each", len(f.handovers), atomic.LoadInt32(f.downloads))
	}
}

func TestAFailureThatIsNotTheVersionsFaultCoolsDownTheAutomaticPathOnly(t *testing.T) {
	f := newUpdaterFixture(t, "0.2.87", "0.2.88", versionScript("0.2.88"))
	failure := selfupdate.Failure{Version: "0.2.88", Reason: "back up databases: no space left", At: time.Now(), RetryAfter: time.Now().Add(time.Hour)}
	if err := selfupdate.RecordFailure(f.stateDir, failure); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go f.updater.Run(ctx)
	select {
	case <-f.handovers:
		t.Fatal("the automatic path retried inside the cooldown")
	case <-time.After(300 * time.Millisecond):
	}
	cancel()
	if status := f.updater.Status(); status.Latest != "0.2.88" || !strings.Contains(status.Error, "could not be installed") {
		t.Fatalf("status = %+v, want the release still offered with the reason", status)
	}
	// The button is the person asking again.
	if err := f.updater.Install(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-f.handovers:
	case <-time.After(5 * time.Second):
		t.Fatal("the button must retry a cooled-down version")
	}
}

func TestACooldownThatHasPassedIsRetriedAutomatically(t *testing.T) {
	f := newUpdaterFixture(t, "0.2.87", "0.2.88", versionScript("0.2.88"))
	failure := selfupdate.Failure{Version: "0.2.88", Reason: "disk full", At: time.Now().Add(-48 * time.Hour), RetryAfter: time.Now().Add(-24 * time.Hour)}
	if err := selfupdate.RecordFailure(f.stateDir, failure); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go f.updater.Run(ctx)
	select {
	case <-f.handovers:
	case <-time.After(5 * time.Second):
		t.Fatal("a version past its cooldown should be tried again")
	}
}

func TestAReadOnlyInstallDirectoryDoesNotOfferToUpdate(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	if !installDirWritable(filepath.Join(dir, "mewla")) {
		t.Fatal("a writable directory was refused")
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if installDirWritable(filepath.Join(dir, "mewla")) {
		t.Fatal("a read-only install directory must not offer to update")
	}
}

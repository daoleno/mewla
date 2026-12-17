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
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/macupdate"
	"github.com/daoleno/mewla/daemon/selfupdate"
	"github.com/daoleno/mewla/daemon/server"
	"github.com/daoleno/mewla/daemon/usage"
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
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(archive.Bytes()))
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
	// Linux and Windows replace the daemon; so does a Mac's CLI daemon outside any app bundle (this test
	// binary). Inside Mewla.app only the whole app is replaced: swapping the binary alone would break the
	// signature and the screen grants with it.
	switch runtime.GOOS {
	case "linux", "windows", "darwin":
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

// A Mac put 0.4.74 back (its guard: no answer) and took 0.4.75 an hour
// later: the 0.4.74 record stays, as the rollback's protection, but the
// computer is past it and must not say "0.4.74 did not start; still on 0.4.75".
func TestAFailureTheComputerHasMovedPastIsNotReported(t *testing.T) {
	f := newUpdaterFixture(t, "0.4.75", "0.4.75", versionScript("0.4.75"))
	if err := selfupdate.RecordFailure(f.stateDir, selfupdate.Failure{Version: "0.4.74", From: "0.4.72", Code: "no_answer", Reason: "Mewla 0.4.74 did not answer within 3m0s", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if status := f.updater.Status(); status.Error != "" || status.FailedVersion != "" || status.FailedToStart {
		t.Fatalf("status = %+v, want no failure: this computer runs a newer version than the one that failed", status)
	}
	if _, ok := selfupdate.LastFailure(f.stateDir); !ok {
		t.Fatal("the failure record is the rollback's protection and stays")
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

type flakyArchive struct {
	next    http.RoundTripper
	refuse  int32 // archive requests still to refuse
	refused int32
}

func (f *flakyArchive) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasSuffix(r.URL.Path, ".tar.gz") && atomic.AddInt32(&f.refuse, -1) >= 0 {
		atomic.AddInt32(&f.refused, 1)
		return &http.Response{StatusCode: http.StatusNotFound, Status: "404 Not Found", Body: http.NoBody, Header: http.Header{}, Request: r}, nil
	}
	return f.next.RoundTrip(r)
}

// A download that failed (the link dropped, GitHub did not answer) is tried
// again within minutes, not at the next hour: one slow evening must not cost
// the day. The wait grows with each failure and starts again once it works.
func TestAFailedDownloadIsTriedAgainInMinutesNotHours(t *testing.T) {
	old := updateRetryDelays
	updateRetryDelays = []time.Duration{20 * time.Millisecond, 40 * time.Millisecond, 80 * time.Millisecond}
	t.Cleanup(func() { updateRetryDelays = old })
	f := newUpdaterFixture(t, "0.2.87", "0.2.88", versionScript("0.2.88"))
	client, _ := f.updater.newClient()
	flaky := &flakyArchive{next: client.HTTPClient.Transport, refuse: 3}
	if flaky.next == nil {
		flaky.next = http.DefaultTransport
	}
	client.HTTPClient.Transport = flaky
	// The interval is an hour: only the retry delay can bring the second try.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go f.updater.Run(ctx)
	select {
	case h := <-f.handovers:
		if h.Version != "0.2.88" {
			t.Fatalf("handover = %+v", h)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("not retried within the retry delays (refused %d times)", atomic.LoadInt32(&flaky.refused))
	}
	if n := atomic.LoadInt32(&flaky.refused); n != 3 {
		t.Fatalf("refused %d, want 3 failures before the download that worked", n)
	}
}

func TestRetryDelayGrowsToTheHourAndNoFurther(t *testing.T) {
	var got []time.Duration
	for i := 0; i < 9; i++ {
		got = append(got, retryDelay(i))
	}
	want := []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 40 * time.Minute, time.Hour, time.Hour, time.Hour}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("delays = %v, want %v", got, want)
		}
	}
}

// The daemon's archive is kept as a partial file in the state directory when
// the download is cut, and the next staging asks for the rest.
func TestAStagingContinuesAnArchiveACutLeft(t *testing.T) {
	f := newUpdaterFixture(t, "0.2.87", "0.2.88", versionScript("0.2.88"))
	client, _ := f.updater.newClient()
	var ranges []string
	next := client.HTTPClient.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	client.HTTPClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, ".tar.gz") {
			ranges = append(ranges, r.Header.Get("Range"))
		}
		return next.RoundTrip(r)
	})
	candidate, _, err := f.updater.latestRelease(context.Background())
	if err != nil || candidate == nil {
		t.Fatalf("latest = %v, %v", candidate, err)
	}
	// What an earlier run left: the first bytes of the archive.
	full, err := (&http.Client{}).Get(candidate.ArtifactURL)
	if err != nil {
		t.Fatal(err)
	}
	archive := make([]byte, candidate.Artifact.Size)
	n, _ := io.ReadFull(full.Body, archive)
	full.Body.Close()
	if int64(n) != candidate.Artifact.Size {
		t.Fatalf("read %d of %d", n, candidate.Artifact.Size)
	}
	spec := selfupdate.FetchSpec{SHA256: candidate.Artifact.SHA256, Path: filepath.Join(f.updater.stateDir, "updates", filepath.Base(candidate.Artifact.Path))}
	if err := os.MkdirAll(filepath.Dir(spec.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spec.PartialPath(), archive[:20], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.updater.stage(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(ranges) != 1 || ranges[0] != "bytes=20-" {
		t.Fatalf("archive requests %q, want one for the rest from byte 20", ranges)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The daily count says where a computer's own updates are, so an install that
// stays behind says why (12-12: three Macs on 0.4.34/0.4.41/0.4.44 sent no
// update event at all for 10-15 days).
func TestUsageStateSaysWhereUpdatesAre(t *testing.T) {
	f := newUpdaterFixture(t, "0.2.87", "0.2.88", versionScript("0.2.88"))
	u := f.updater
	if got := u.UsageState(); got != "unchecked" {
		t.Fatalf("before a check = %q", got)
	}
	if err := u.check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := u.UsageState(); got != "downloading" {
		t.Fatalf("a newer release known = %q", got)
	}
	u.noteStage(fmt.Errorf("download update: %w", context.DeadlineExceeded))
	if got := u.UsageState(); got != "download_failed" {
		t.Fatalf("after a failed download = %q", got)
	}
	u.noteStage(fmt.Errorf("stage update: %w", &macupdate.Refusal{Code: "signature", Err: errors.New("not signed as the installed app")}))
	if got := u.UsageState(); got != "refused" {
		t.Fatalf("after a refusal = %q", got)
	}
	u.noteStage(fmt.Errorf("%w: %w", errCheck, errors.New("no route to host")))
	if got := u.UsageState(); got != "check_failed" {
		t.Fatalf("after a failed check = %q", got)
	}
	u.noteStage(errInProgress)
	if got := u.UsageState(); got != "check_failed" {
		t.Fatalf("a staging under way changed the state to %q", got)
	}
	staged, err := u.stage(context.Background())
	u.noteStage(err)
	if err != nil {
		t.Fatal(err)
	}
	f.busy.Store(quietReason{What: "a Screen view", Always: true})
	if u.installWhenQuiet(staged) {
		t.Fatal("installed while busy")
	}
	if got := u.UsageState(); got != "waiting" {
		t.Fatalf("staged and waiting = %q", got)
	}

	current := newUpdaterFixture(t, "0.2.88", "0.2.88", versionScript("0.2.88")).updater
	if err := current.check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := current.UsageState(); got != "current" {
		t.Fatalf("up to date = %q", got)
	}
	off := &daemonUpdater{supported: false, off: "off_not_job"}
	if got := off.UsageState(); got != "off_not_job" {
		t.Fatalf("off = %q", got)
	}
	if got := (*daemonUpdater)(nil).UsageState(); got != "" {
		t.Fatalf("no updater = %q", got)
	}
	for _, state := range []string{"unchecked", "downloading", "download_failed", "refused", "check_failed", "waiting", "current", "off_not_job"} {
		if err := usage.Validate(usage.Event{Name: "daily", Props: map[string]string{"update": state}}); err != nil {
			t.Fatalf("%s: %v", state, err)
		}
	}
}

// A Mac mini's `mewla boot install` daemon, 12-16: the update took, then the
// process ran the new binary in its own place and stayed in Go's exec for five
// hours, answering nothing and catching SIGTERM. Run by its launchd job on
// macOS it ends instead and launchd starts the installed binary; anywhere
// else the installed binary still runs in this process's place.
func TestAnUpdateUnderLaunchdOnMacEndsInsteadOfRunningTheBinaryInPlace(t *testing.T) {
	stateDir := t.TempDir()
	h := &updateHandover{Installed: filepath.Join(stateDir, "Mewla.app", "Contents", "MacOS", "mewla"), StateDir: stateDir, Version: "0.4.86"}
	for _, tc := range []struct {
		goos       string
		launchdJob bool
		ends       bool
	}{
		{goos: "darwin", launchdJob: true, ends: true},
		{goos: "darwin"},                  // started in a terminal: nothing would start it again
		{goos: "linux", launchdJob: true}, // Go's exec waits for no signal there
		{goos: "linux"},
	} {
		ran := ""
		exec := func(path string, _, _ []string) error {
			ran = path
			return nil
		}
		err := runInstalledAfterUpdate(h, []string{"-state-dir", stateDir}, tc.goos, tc.launchdJob, exec)
		if tc.ends {
			if !errors.Is(err, errLaunchdRestart) || ran != "" {
				t.Fatalf("%s under launchd: err %v, ran %q; want it to end without running a binary", tc.goos, err, ran)
			}
			continue
		}
		if err != nil || ran != h.Installed {
			t.Fatalf("%s, launchd job %v: err %v, ran %q; want %s run in place", tc.goos, tc.launchdJob, err, ran, h.Installed)
		}
	}
}

// The window finds a release before this daemon's hour comes round (owner's MacBook, 12-17: 0.4.87 was out for nine
// minutes and neither had looked): its CheckNow makes Run check at once and stage what it finds.
func TestCheckNowChecksAtOnceInsteadOfAtTheHour(t *testing.T) {
	f := newUpdaterFixture(t, "0.2.87", "0.2.88", versionScript("0.2.88"))
	f.busy.Store(quietReason{What: "a Screen view", Always: true})
	f.updater.first, f.updater.interval = time.Hour, time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go f.updater.Run(ctx)
	time.Sleep(50 * time.Millisecond)
	if status := f.updater.Status(); status.Latest != "" {
		t.Fatalf("checked before its hour: %+v", status)
	}
	if err := f.updater.CheckNow(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for f.updater.Status().Staged != "0.2.88" {
		if time.Now().After(deadline) {
			t.Fatalf("CheckNow did not check and stage: %+v", f.updater.Status())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status := f.updater.Status(); status.Latest != "0.2.88" || status.WaitingFor != "a Screen view" {
		t.Fatalf("after CheckNow: %+v", status)
	}
	off := &daemonUpdater{}
	if err := off.CheckNow(); !errors.Is(err, server.ErrUpdateUnavailable) {
		t.Fatalf("CheckNow on a daemon that does not update itself = %v", err)
	}
}

// The 12-17 clicks: seven presses of Update reached a daemon already on the new version, each answered 200 and failed
// only in daemon.log. Install's failure is in the status, for the app to show; the next Install clears it.
func TestAFailedInstallIsInTheStatus(t *testing.T) {
	f := newUpdaterFixture(t, "0.2.88", "0.2.88", versionScript("0.2.88"))
	if err := f.updater.Install(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for f.updater.Status().InstallError == "" {
		if time.Now().After(deadline) {
			t.Fatalf("the failed install is not in the status: %+v", f.updater.Status())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status := f.updater.Status(); status.Updating || !strings.Contains(status.InstallError, "no update to install") {
		t.Fatalf("after a failed install: %+v", status)
	}
	f.updater.mu.Lock()
	f.updater.updating = false
	f.updater.mu.Unlock()
	if err := f.updater.Install(); err != nil {
		t.Fatal(err)
	}
	if status := f.updater.Status(); status.InstallError != "" && status.Updating {
		t.Fatalf("a new install still shows the last one's failure: %+v", status)
	}
}

// The download shows as it goes, only while it goes.
func TestStatusCarriesTheDownloadUnderWay(t *testing.T) {
	u := &daemonUpdater{supported: true}
	u.noteProgress(10, 100)
	if status := u.Status(); status.Progress != nil {
		t.Fatalf("progress with no staging under way: %+v", status.Progress)
	}
	u.staging = true
	u.noteProgress(40, 100)
	if status := u.Status(); status.Progress == nil || status.Progress.Received != 40 || status.Progress.Total != 100 {
		t.Fatalf("progress = %+v, want 40 of 100", status.Progress)
	}
}

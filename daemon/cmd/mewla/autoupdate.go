package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/listenhandoff"
	"github.com/daoleno/mewla/daemon/macupdate"
	"github.com/daoleno/mewla/daemon/platform"
	"github.com/daoleno/mewla/daemon/selfupdate"
	"github.com/daoleno/mewla/daemon/server"
)

// releaseBuild is "1" only in binaries built by the release script
// (-X main.releaseBuild=1). Every other build, including `go run`, the dev
// runner and a local `go build`, never updates itself and ignores update state
// it finds in a shared state directory.
var releaseBuild = ""

// An update does not wait for Workers: Sessions live in the session host and
// keep running while the daemon restarts, and a Worker's next model request
// made while it restarts is retried by Claude Code and Codex until it answers
// again (a 25 s and a 60 s gap, 11-30). It waits only for a quiet point, a
// moment when a restart cuts nothing the daemon itself carries: a held
// permission decision, a message being typed into Brain, a person's Screen
// view, an agent using the screen, a model reply passing through Mewla. Only
// the last is not waited for past the cap: replies come one after another
// on a busy computer, and one cut short is asked again by its agent.
const (
	autoUpdateInterval = time.Hour
	autoUpdateFirst    = 2 * time.Minute
	// autoUpdateQuietPoll is how often a staged update looks for a quiet
	// point: the counters are cheap, and a busy computer's quiet moments are
	// short.
	autoUpdateQuietPoll = 2 * time.Second
	// autoUpdateCap bounds the wait for a quiet point after staging, for the
	// reasons that may be cut at all (quietReason.Always false).
	autoUpdateCap = time.Hour
	updateGate    = 60 * time.Second
	// A failure that is not the new version's fault (a full disk) is not
	// tried again automatically for a day.
	transientRetryAfter = 24 * time.Hour
	// downloadCeiling bounds one staging however slowly the bytes come: the
	// download itself stops only when no byte arrives for a while
	// (selfupdate.Fetch), so a slow link takes the time it takes.
	downloadCeiling = 12 * time.Hour
)

// updateRetryDelays is how long staging waits after its first, second, ...
// failure (a link that dropped, a server that did not answer): minutes, then
// the hour, never a day. The partial download is kept, so a retry continues.
var updateRetryDelays = []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 40 * time.Minute, time.Hour}

// Linux and Windows replace the daemon's binary. On macOS the daemon runs
// from inside the signed Mewla.app, so swapping its binary alone would break
// the bundle's signature and with it the Screen Recording and Accessibility
// grants: there the whole app is replaced (macApp, mac_app_update.go). A
// daemon a Mac runs from outside any app bundle (the CLI install, a launchd
// job for a headless user such as a Mac mini's agent) has no bundle to break
// and replaces its binary as Linux does; one left inside the app bundle but
// not run by the app's job still does not update itself.
func selfUpdateSupported(version string, macApp bool) bool {
	// MEWLA_NO_AUTOUPDATE turns a CLI daemon's updates off. Mewla for Mac's
	// LaunchAgent of 0.4.39 and earlier set it for the app's own daemon (which
	// then updated with the app), and launchd keeps the job it loaded until
	// the next login: the app's daemon does not read it.
	optedOut := os.Getenv("MEWLA_NO_AUTOUPDATE") != "" && !macApp
	return releaseBuild == "1" &&
		os.Getenv(selfupdate.ChildEnv) == "" &&
		!optedOut &&
		!strings.Contains(version, "-") &&
		(runtime.GOOS == "linux" || runtime.GOOS == "windows" || macApp || (runtime.GOOS == "darwin" && !inMacApp()))
}

// updateHandover ends the daemon so the same process can run the staged
// binary as a trial child (see selfupdate.Handover).
type updateHandover struct {
	Installed string
	Staged    string
	Version   string
	Addr      string
	DaemonID  string
	StateDir  string
	// MacApp: Staged is a whole Mewla.app to swap in (runMacAppHandover).
	MacApp *macAppUpdate
}

func (h *updateHandover) Error() string { return "updating Mewla to " + h.Version }

// ServiceRestart: the phones are told the daemon restarts (server.ServiceRestart).
func (h *updateHandover) ServiceRestart() {}

// daemonUpdater checks for a newer stable release, stages it, and installs it
// at the first quiet point, at the cap, or at once when the person asks.
type daemonUpdater struct {
	version   string
	supported bool
	// off: why this daemon does not update itself (usage.UpdateStates).
	off       string
	stateDir  string
	addr      string
	daemonID  string
	installed string

	newClient func() (*selfupdate.Client, error)
	// mac is the Mac app updated as a whole, nil elsewhere.
	mac *macAppUpdate
	// host is the session host's version and whether it waits for a restart
	// (hostUpgrader); nil in tests.
	host interface {
		Status() hostStatus
		RestartNow() error
	}
	// quiet names what a restart now would cut ("a permission answer"), and
	// whether the update waits for it however long it lasts.
	quiet     func() quietReason
	handover  func(*updateHandover)
	now       func() time.Time
	interval  time.Duration
	first     time.Duration
	quietPoll time.Duration
	cap       time.Duration

	mu       sync.Mutex
	latest   string
	checked  time.Time
	checkErr error
	staging  bool
	// stageFailed: the last staging failed, and how ("check_failed",
	// "download_failed", "refused"); "" once one succeeds.
	stageFailed string
	staged      *stagedUpdate
	waitingFor  string
	// waitsAlways: what it waits for is never cut, so there is no install-by.
	waitsAlways bool
	// updating: the person asked to update, or the handover has begun.
	updating   bool
	handedOver bool
	// progress is the download under way (Status), nil when none is.
	progress *server.UpdateProgress
	// installErr is why the person's last Install did not take.
	installErr string
	// wake makes Run check now (CheckNow); nil in tests that build the
	// updater by hand.
	wake chan struct{}
}

// checkNowGap: a check asked for (CheckNow) within this long of the last
// one is not made again, so a window focused over and over asks once.
const checkNowGap = 30 * time.Second

// stagedUpdate is a downloaded, verified release beside the installed binary.
type stagedUpdate struct {
	Version string
	Path    string
	At      time.Time
}

func newDaemonUpdater(version, stateDir, addr, daemonID string, quiet func() quietReason, handover func(*updateHandover)) *daemonUpdater {
	installed, _ := os.Executable()
	if resolved, err := filepath.EvalSymlinks(installed); err == nil {
		installed = resolved
	}
	// A Windows update moves the running executable aside; remove the
	// copies nothing runs any more.
	platform.SweepReplaced(installed)
	mac, macOff := detectMacAppUpdate(installed)
	supported := selfUpdateSupported(version, mac != nil) && (mac != nil || installDirWritable(installed))
	// One line on what this daemon updates, or why nothing: the first thing
	// to read when a computer stays behind. off is the same, counted once a
	// day (usage.UpdateStates).
	off := ""
	switch {
	case supported && mac != nil:
		updateLogger.Info("updates Mewla for Mac by itself", slog.String("bundle", mac.bundle), slog.String("job", mac.label), slog.String("manifest", mac.config.ManifestURL()))
	case supported:
		updateLogger.Info("updates this binary by itself", slog.String("path", installed))
	case macOff.Text != "":
		off = macOff.Code
		updateLogger.Info("updates are off", slog.String("reason", macOff.Text))
	case releaseBuild != "1" || strings.Contains(version, "-"):
		off = "off_not_release"
		updateLogger.Info("updates are off: not a stable release build", slog.String("version", version))
	case os.Getenv("MEWLA_NO_AUTOUPDATE") != "":
		off = "off_env"
		updateLogger.Info("updates are off: MEWLA_NO_AUTOUPDATE is set")
	case os.Getenv(selfupdate.ChildEnv) != "":
	case selfUpdateSupported(version, false):
		off = "off_not_writable"
		updateLogger.Info("updates are off: this user may not replace the binary, an administrator updates it", slog.String("path", installed))
	default:
		off = "off_other"
		updateLogger.Info("updates are off: this binary updates by other means", slog.String("path", installed))
	}
	if mac != nil && supported {
		// What an earlier update left beside the app, but the previous app
		// a guard still watches.
		marker, _ := macupdate.ReadMarker(stateDir)
		macupdate.RemoveLeftovers(mac.bundle, marker.Rollback)
	}
	u := &daemonUpdater{
		version: version, supported: supported, off: off, stateDir: stateDir, addr: addr, daemonID: daemonID,
		installed: installed, newClient: selfupdate.NewClient, mac: mac, quiet: quiet, handover: handover, now: time.Now,
		interval: autoUpdateInterval, first: autoUpdateFirst, quietPoll: autoUpdateQuietPoll, cap: autoUpdateCap,
		wake: make(chan struct{}, 1),
	}
	return u
}

// noteProgress hears the download of the release being staged.
func (u *daemonUpdater) noteProgress(received, total int64) {
	u.mu.Lock()
	u.progress = &server.UpdateProgress{Received: received, Total: total}
	u.mu.Unlock()
}

// installDirWritable: staging and swapping happen beside the installed binary,
// so a root-owned install cannot update itself and must not offer to.
func installDirWritable(installed string) bool {
	return accessPath(filepath.Dir(installed), accW) == nil
}

func (u *daemonUpdater) Status() server.DaemonUpdateStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	status := server.DaemonUpdateStatus{Version: u.version, Supported: u.supported, Latest: u.latest, Updating: u.updating}
	if u.staged != nil {
		status.Staged = u.staged.Version
	}
	if u.progress != nil && u.staging {
		progress := *u.progress
		status.Progress = &progress
	}
	if !u.updating {
		status.InstallError = u.installErr
	}
	if u.staged != nil && u.waitingFor != "" && !u.updating {
		status.WaitingFor = u.waitingFor
		if !u.waitsAlways {
			by := u.staged.At.Add(u.cap).UTC()
			status.InstallBy = &by
		}
	}
	if u.host != nil {
		host := u.host.Status()
		status.HostVersion, status.TerminalsRestart = host.Version, host.Restart
		if host.Restart {
			status.LiveTerminals = host.Terminals
		}
	}
	// Only a failure of a newer version than this one: once a later update
	// took, the record stays (it keeps that version from being tried again)
	// but says nothing about this computer.
	if failure, ok := selfupdate.LastFailure(u.stateDir); ok && u.supported && selfupdate.Older(u.version, failure.Version) {
		status.FailedVersion, status.FailedToStart = failure.Version, failure.Permanent()
		if failure.Permanent() {
			status.Error = fmt.Sprintf("Mewla %s did not start; still on %s", failure.Version, u.version)
		} else {
			status.Error = fmt.Sprintf("Mewla %s could not be installed; still on %s", failure.Version, u.version)
		}
	}
	return status
}

// Run checks every hour, stages a newer release, and installs it at the first
// quiet point or once the cap has passed, Workers running or not. It returns
// when ctx ends or the daemon hands over.
func (u *daemonUpdater) Run(ctx context.Context) {
	if !u.supported {
		return
	}
	wait := u.first
	failures := 0
	for {
		asked := false
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		case <-u.wake:
			asked = true
		}
		u.mu.Lock()
		due := u.now().Sub(u.checked) >= u.interval || (asked && u.now().Sub(u.checked) >= checkNowGap)
		u.mu.Unlock()
		if due {
			if err := u.check(ctx); err != nil {
				updateLogger.Warn("update check failed", applog.Err(err))
			}
		}
		u.mu.Lock()
		pending := u.latest != "" && !u.heldBack()
		u.mu.Unlock()
		if !pending {
			u.dropStaged()
			wait = u.interval
			continue
		}
		staged, err := u.stage(ctx)
		u.noteStage(err)
		switch {
		case errors.Is(err, errInProgress):
			wait = u.quietPoll
			continue
		case errors.Is(err, server.ErrUpdateUnavailable):
			failures = 0
			wait = u.interval
			continue
		case errors.Is(err, selfupdate.ErrChecksum):
			// A refusal, not a bad link: asking again soon gets the same file.
			updateLogger.Error("update failed", applog.Err(err))
			wait = u.interval
			continue
		case err != nil:
			wait = retryDelay(failures)
			failures++
			updateLogger.Error("update failed", applog.Err(err), slog.Duration("retry_in", wait))
			continue
		}
		failures = 0
		if u.installWhenQuiet(staged) {
			return
		}
		wait = u.quietPoll
	}
}

// noteStage remembers how the last staging ended, for UsageState.
func (u *daemonUpdater) noteStage(err error) {
	failed := ""
	var refusal *macupdate.Refusal
	switch {
	case errors.Is(err, errInProgress):
		return
	case err == nil, errors.Is(err, server.ErrUpdateUnavailable):
	case errors.Is(err, errCheck):
		failed = "check_failed"
	case errors.As(err, &refusal), errors.Is(err, selfupdate.ErrChecksum):
		failed = "refused"
	default:
		failed = "download_failed"
	}
	u.mu.Lock()
	u.stageFailed = failed
	u.mu.Unlock()
}

// UsageState is where this daemon's own updates are, for the daily count
// (usage.UpdateStates): why they are off, or whether it is current, on its
// way to the newest release, waiting to install it, or failing, and where.
func (u *daemonUpdater) UsageState() string {
	if u == nil {
		return ""
	}
	if !u.supported {
		return u.off
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	switch {
	case u.checked.IsZero():
		return "unchecked"
	case u.checkErr != nil:
		return "check_failed"
	case u.latest == "":
		if failure, ok := selfupdate.LastFailure(u.stateDir); ok && failure.Permanent() && selfupdate.Older(u.version, failure.Version) {
			return "refused"
		}
		return "current"
	case u.stageFailed != "":
		return u.stageFailed
	case u.staged != nil && u.waitingFor != "":
		return "waiting"
	}
	if failure, ok := selfupdate.LastFailure(u.stateDir); ok && failure.Version == u.latest && failure.HoldsAutomatic(u.now()) {
		return "refused"
	}
	return "downloading"
}

func retryDelay(failures int) time.Duration {
	if failures >= len(updateRetryDelays) {
		failures = len(updateRetryDelays) - 1
	}
	return updateRetryDelays[failures]
}

// installWhenQuiet hands over to a staged update when nothing would be cut,
// or, when all it waits for is a model reply, once the cap has passed;
// otherwise it records (and logs, once per change) what the update waits for.
func (u *daemonUpdater) installWhenQuiet(staged *stagedUpdate) bool {
	quiet := u.quiet()
	reason := quiet.What
	by := staged.At.Add(u.cap)
	if reason != "" && (quiet.Always || u.now().Before(by)) {
		u.mu.Lock()
		changed := u.waitingFor != reason
		u.waitingFor, u.waitsAlways = reason, quiet.Always
		u.mu.Unlock()
		if changed {
			if quiet.Always {
				updateLogger.Info("update is ready and waits for work to end", slog.String("version", staged.Version), slog.String("reason", reason))
			} else {
				updateLogger.Info("update is ready and waits for work to end, it installs by the deadline at the latest", slog.String("version", staged.Version), slog.String("reason", reason), slog.String("deadline", by.Local().Format("15:04")))
			}
		}
		return false
	}
	if reason != "" {
		updateLogger.Info("update installs now: the wait for work to end is over", slog.String("version", staged.Version), slog.String("reason", reason), slog.Duration("waited", u.cap))
	} else {
		updateLogger.Info("update installs now: nothing in flight", slog.String("version", staged.Version))
	}
	return u.handOver(staged) == nil
}

// quietWhat names what a restart now would cut, "" when nothing would.
func (u *daemonUpdater) quietWhat() string { return u.quiet().What }

// heldBack: the newest release failed to install earlier for a reason that
// is not its fault and its retry time has not come. Called with u.mu held.
func (u *daemonUpdater) heldBack() bool {
	failure, ok := selfupdate.LastFailure(u.stateDir)
	return ok && failure.Version == u.latest && failure.HoldsAutomatic(time.Now())
}

var errInProgress = errors.New("an update is already in progress")

// errCheck: asking the release server what is newest failed.
var errCheck = errors.New("check for update")

func (u *daemonUpdater) check(ctx context.Context) error {
	_, _, err := u.latestRelease(ctx)
	return err
}

// latestRelease asks the release server and remembers the answer: the
// daemon's release (Linux, Windows) or the Mac app's. A version that was
// rolled back is not offered again.
func (u *daemonUpdater) latestRelease(ctx context.Context) (*selfupdate.Candidate, *macupdate.Release, error) {
	checkCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var candidate *selfupdate.Candidate
	var release *macupdate.Release
	var err error
	if u.mac != nil {
		release, err = u.mac.client.Latest(checkCtx, u.version)
	} else {
		var client *selfupdate.Client
		if client, err = u.newClient(); err != nil {
			return nil, nil, err
		}
		candidate, err = client.Latest(checkCtx, u.version)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.checked, u.checkErr = u.now(), err
	if err != nil {
		return nil, nil, err
	}
	latest := ""
	switch {
	case candidate != nil:
		latest = candidate.Version
	case release != nil:
		latest = release.Version
	}
	if failure, ok := selfupdate.LastFailure(u.stateDir); ok && latest != "" && failure.Version == latest && failure.Permanent() {
		candidate, release, latest = nil, nil, ""
	}
	u.latest = latest
	return candidate, release, nil
}

// Updating: an update of the daemon's own is being installed.
func (u *daemonUpdater) Updating() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.updating
}

// Install is the App's Update button: it installs now, without waiting for a
// quiet point.
func (u *daemonUpdater) Install() error {
	if !u.supported {
		return server.ErrUpdateUnavailable
	}
	u.mu.Lock()
	if u.updating {
		u.mu.Unlock()
		return nil
	}
	u.updating, u.installErr = true, ""
	u.mu.Unlock()
	go func() {
		if err := u.installNow(context.Background()); err != nil {
			u.mu.Lock()
			if !u.handedOver {
				u.updating = false
			}
			// The app that asked reads it (Status.InstallError) and shows it.
			u.installErr = err.Error()
			u.mu.Unlock()
			updateLogger.Error("update failed", applog.Err(err))
		}
	}()
	return nil
}

// CheckNow is the app finding a release this daemon may not have seen yet:
// Run checks now instead of at its hour, and stages what it finds.
func (u *daemonUpdater) CheckNow() error {
	if !u.supported {
		return server.ErrUpdateUnavailable
	}
	select {
	case u.wake <- struct{}{}:
	default:
	}
	return nil
}

// RestartTerminals is the app's "Restart terminals" tap.
func (u *daemonUpdater) RestartTerminals() error {
	if u.host == nil {
		return server.ErrUpdateUnavailable
	}
	return u.host.RestartNow()
}

// installNow stages (or reuses what is staged) and hands over at once. A
// download the periodic path has under way is waited for, not repeated.
func (u *daemonUpdater) installNow(ctx context.Context) error {
	// A download the periodic path has under way is waited for as long as it
	// goes on: it stops by itself when the link does.
	deadline := u.now().Add(downloadCeiling)
	for {
		staged, err := u.stage(ctx)
		u.mu.Lock()
		handedOver := u.handedOver
		u.mu.Unlock()
		if errors.Is(err, errInProgress) && !handedOver && u.now().Before(deadline) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
			continue
		}
		if err != nil {
			return err
		}
		return u.handOver(staged)
	}
}

// stage downloads, verifies and stages the newest release beside the
// installed binary, once per version: a staged update is reused until it
// installs or a newer release replaces it. Nothing installed changes.
func (u *daemonUpdater) stage(ctx context.Context) (*stagedUpdate, error) {
	u.mu.Lock()
	if u.staging || u.handedOver {
		u.mu.Unlock()
		return nil, errInProgress
	}
	if st := u.staged; st != nil && st.Version == u.latest && fileExists(st.Path) {
		u.mu.Unlock()
		return st, nil
	}
	u.staging, u.progress = true, nil
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.staging, u.progress = false, nil
		u.mu.Unlock()
	}()
	if u.mac != nil {
		staged, err := u.stageMacApp(ctx)
		if err != nil {
			return nil, err
		}
		u.mu.Lock()
		u.staged, u.waitingFor = staged, ""
		u.mu.Unlock()
		return staged, nil
	}
	candidate, _, err := u.latestRelease(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errCheck, err)
	}
	if candidate == nil {
		return nil, server.ErrUpdateUnavailable
	}
	client, err := u.newClient()
	if err != nil {
		return nil, err
	}
	client.PartialDir = filepath.Join(u.stateDir, "updates")
	// The app shows the download as it goes (Status.Progress), as it does the Mac app's.
	client.Progress = u.noteProgress
	downloadCtx, cancel := context.WithTimeout(ctx, downloadCeiling)
	defer cancel()
	binary, err := client.DownloadBinary(downloadCtx, *candidate)
	if err != nil {
		return nil, fmt.Errorf("download update: %w", err)
	}
	path, err := selfupdate.Stage(u.installed, binary, candidate.Version)
	if err != nil {
		return nil, fmt.Errorf("stage update: %w", err)
	}
	staged := &stagedUpdate{Version: candidate.Version, Path: path, At: u.now()}
	u.mu.Lock()
	u.staged, u.waitingFor = staged, ""
	u.mu.Unlock()
	return staged, nil
}

// dropStaged removes a staged update nothing offers any more (it was rolled
// back, or the release was withdrawn).
func (u *daemonUpdater) dropStaged() {
	u.mu.Lock()
	staged := u.staged
	if u.handedOver || u.staging {
		staged = nil
	} else {
		u.staged, u.waitingFor = nil, ""
	}
	u.mu.Unlock()
	switch {
	case staged == nil:
	case u.mac != nil:
		_ = os.RemoveAll(filepath.Dir(staged.Path))
	default:
		_ = os.Remove(staged.Path)
	}
}

// handOver ends the daemon so main can hand over to the staged binary. Only
// one runs.
func (u *daemonUpdater) handOver(staged *stagedUpdate) error {
	u.mu.Lock()
	if u.handedOver {
		u.mu.Unlock()
		return errInProgress
	}
	u.handedOver, u.updating, u.waitingFor = true, true, ""
	u.mu.Unlock()
	u.handover(&updateHandover{
		Installed: u.installed, Staged: staged.Path, Version: staged.Version,
		Addr: u.addr, DaemonID: u.daemonID, StateDir: u.stateDir, MacApp: u.mac,
	})
	return nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// quietReason is what a daemon restart now would cut ("" when nothing would)
// and whether the update waits for it however long it lasts.
type quietReason struct {
	What   string
	Always bool
}

// quietCounts is what the daemon carries that a restart would cut; nil
// counts nothing.
type quietCounts struct {
	// HeldApprovals: permission decisions a hook holds open (Brain's or the
	// person's answer would find no question).
	HeldApprovals func() int
	// BrainInputs: messages being typed into Brain (their delivery would
	// become uncertain).
	BrainInputs func() int
	// Viewers: Screen and display views open on a device (the person
	// watching would see it go).
	Viewers func() int
	// ScreenAgents: agents using this computer's screen (an action would be
	// cut halfway).
	ScreenAgents func() int
	// ModelRequests: model replies streaming through Mewla's gateway or a
	// Session route (cut mid-reply; the agent asks again).
	ModelRequests func() int
}

// updateQuietPoint names what a daemon restart now would cut. Running Workers
// are not on the list: their Sessions live in the session host and keep
// running. Everything but a model reply is waited for as long as it lasts.
func updateQuietPoint(c quietCounts) quietReason {
	busy := func(count func() int) bool { return count != nil && count() > 0 }
	switch {
	case busy(c.HeldApprovals):
		return quietReason{What: "a permission answer", Always: true}
	case busy(c.BrainInputs):
		return quietReason{What: "a message to Brain", Always: true}
	case busy(c.Viewers):
		return quietReason{What: "a Screen view", Always: true}
	case busy(c.ScreenAgents):
		return quietReason{What: "an agent using the screen", Always: true}
	case busy(c.ModelRequests):
		return quietReason{What: "a model reply"}
	}
	return quietReason{}
}

// probeUpdatedDaemon is the health gate: the daemon at addr is the same
// installation (daemon_id) and runs the new version.
func probeUpdatedDaemon(addr, daemonID, version string) error {
	response, err := bootHTTPClient.Get("http://" + bootProbeAddr(addr) + "/health")
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("health returned http %d", response.StatusCode)
	}
	var payload struct {
		DaemonID string `json:"daemon_id"`
		Version  string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<16)).Decode(&payload); err != nil {
		return err
	}
	if payload.DaemonID != daemonID || payload.Version != version {
		return fmt.Errorf("health answers daemon %q version %q", payload.DaemonID, payload.Version)
	}
	return nil
}

// runDaemonUpdating runs the daemon and, when it ended to update, hands over.
func runDaemonUpdating(args []string, stderr io.Writer) error {
	err := runDaemon(args, stderr)
	var handover *updateHandover
	if errors.As(err, &handover) {
		if handover.MacApp != nil {
			return runMacAppHandover(handover)
		}
		return runUpdateHandover(handover, os.Args[1:])
	}
	var reexec *daemonReexec
	if errors.As(err, &reexec) {
		return runInPlaceRestart(reexec)
	}
	return err
}

// runUpdateHandover runs after the daemon has shut down. It never returns
// into a daemon in this process: it execs the installed binary, which is the
// new version when the handover succeeded and the old one when it did not, or,
// on macOS under the launchd job, ends so launchd starts it.
func runUpdateHandover(h *updateHandover, args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	brainRoot, _ := brain.DefaultRoot()
	// The relay's sockets stay open in this process throughout: the trial
	// child serves them, then the exec below takes them on.
	childEnv, childFiles := listenhandoff.ForChild(os.Environ())
	outcome := selfupdate.Handover{
		Installed: h.Installed, Staged: h.Staged, Version: h.Version,
		Args: args, Env: childEnv, ExtraFiles: childFiles, StateDir: h.StateDir, BrainRoot: brainRoot,
		Gate:   updateGate,
		Stdout: os.Stdout, Stderr: os.Stderr,
		Healthy: func() error { return probeUpdatedDaemon(h.Addr, h.DaemonID, h.Version) },
	}.Run(ctx)
	if outcome.Adopted {
		updateLogger.Info("updated", slog.String("version", h.Version))
	} else {
		updateLogger.Warn("update did not take, staying on the current version", slog.String("version", h.Version), slog.String("reason", outcome.Reason))
		if ctx.Err() != nil {
			return nil // the service is being stopped: nothing to blame, no cooldown
		}
		failure := selfupdate.Failure{Version: h.Version, From: Version, Code: outcome.Code, Reason: outcome.Reason, At: time.Now()}
		if !outcome.Bad {
			// Not the new version's fault (a full disk, a filesystem that
			// refuses): leave it alone for a day instead of restarting the
			// daemon every few minutes.
			failure.RetryAfter = failure.At.Add(transientRetryAfter)
		}
		if err := selfupdate.RecordFailure(h.StateDir, failure); err != nil {
			updateLogger.Warn("could not remember the failed update", applog.Err(err))
		}
	}
	return runInstalledAfterUpdate(h, args, bootGOOS, mewlaLaunchdJob(), platform.ExecReplace)
}

// errLaunchdRestart ends a daemon run by its launchd job once an update has
// decided, so launchd's KeepAlive starts the installed binary.
var errLaunchdRestart = errors.New("restarting Mewla: launchd starts the installed binary again")

// runInstalledAfterUpdate runs the installed binary, the new version or the
// one put back, in this process's place. On macOS a daemon its launchd job
// runs ends instead: Go's exec there first waits for every preemption signal
// the runtime sent to be received, and one that never is leaves the process
// spinning before its new image runs, its state let go, catching SIGTERM (a
// Mac mini under `mewla boot install`: 19 minutes on 12-14, 5 hours on 12-16,
// both ended only by `launchctl kickstart -k`). launchd starts the job again
// from the installed binary, as restartsThroughAppHost does for Mewla for Mac.
func runInstalledAfterUpdate(h *updateHandover, args []string, goos string, launchdJob bool, exec func(path string, argv, env []string) error) error {
	if goos == "darwin" && launchdJob {
		updateLogger.Info("ending so launchd starts the installed binary", slog.String("path", h.Installed))
		return errLaunchdRestart
	}
	markRestarting(h.StateDir)
	return exec(h.Installed, append([]string{os.Args[0]}, args...), listenhandoff.ForExec(os.Environ()))
}

// markRestarting tells commands that this process is about to answer again
// (control.MarkRestarting): the trial child cleared the mark when it listened.
func markRestarting(stateDir string) {
	socket, err := control.DefaultSocketPath(stateDir)
	if err != nil {
		return
	}
	if err := control.MarkRestarting(socket, os.Getpid(), time.Now().Add(restartStartAllowance)); err != nil {
		logger.Warn("could not mark the restart for waiting commands", applog.Err(err))
	}
}

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/macupdate"
	"github.com/daoleno/mewla/daemon/platform"
	"github.com/daoleno/mewla/daemon/selfupdate"
	"github.com/daoleno/mewla/daemon/server"
)

// Mewla for Mac updates as a whole from its daemon: the daemon runs whether or
// not anyone opens the app's window, so the app, the daemon in it and its CLI
// reach the newest release within the hour without anyone quitting or
// clicking. It reads the release the app's own updater reads (macupdate),
// stages the new app beside the installed one and, at a quiet point, swaps the
// bundles once it has stopped (the databases backed up first) and ends:
// launchd starts its job again from the new app, a new host that macOS
// charges the permissions to, and the session host and its Sessions run on.
// The previous app stays beside it, watched by a guard run from it, until the
// new daemon answers; one that does not within macAppGate is put back by the
// guard, the version is remembered as failed and Mewla says so.

// macAppGate is how long a new Mac app's daemon has to answer once the one
// that installed it has ended (launchd's 5 s throttle, the host, a migration).
const macAppGate = 3 * time.Minute

// macUpdateOff is why a daemon inside Mewla.app does not update the app:
// Code for the daily count (usage.UpdateStates), Text for the log.
type macUpdateOff struct{ Code, Text string }

// macAppUpdate is the Mac app this daemon updates.
type macAppUpdate struct {
	bundle string
	config macupdate.Config
	// label is the app's launchd job, which the guard asks to start again.
	label  string
	client *macupdate.Client
	// run runs ditto, codesign and PlistBuddy; tests replace it.
	run macupdate.Run
}

// detectMacAppUpdate is the Mac app the daemon at executable runs in, when it
// is one this daemon updates: run by the app's launchd job under the app's
// host, with a signed update source in its bundle, in a folder this user may
// write. Mewla Dev (no source), a daemon run from a terminal and a copy only
// an administrator may replace do not; off says why (for the log), empty
// outside Mewla.app.
func detectMacAppUpdate(executable string) (app *macAppUpdate, off macUpdateOff) {
	if runtime.GOOS != "darwin" {
		return nil, macUpdateOff{}
	}
	helpers := appCLIDir(executable)
	if helpers == "" {
		return nil, macUpdateOff{}
	}
	if host := int(appHostPID.Load()); host <= 1 || os.Getppid() != host {
		return nil, macUpdateOff{"off_not_job", "not run by the app's launchd job"}
	}
	bundle := filepath.Dir(filepath.Dir(helpers))
	config, err := macupdate.ReadConfig(bundle)
	if errors.Is(err, macupdate.ErrNoSource) {
		return nil, macUpdateOff{"off_no_source", "the app has no update source"}
	}
	if err != nil {
		return nil, macUpdateOff{"off_other", "the app's update source: " + err.Error()}
	}
	if accessPath(filepath.Dir(bundle), accW) != nil {
		return nil, macUpdateOff{"off_not_writable", filepath.Dir(bundle) + " is not writable by this user; the app's own Update installs"}
	}
	label := os.Getenv("XPC_SERVICE_NAME")
	if label == "" || label == "0" {
		label = installedAppLaunchdLabel
	}
	return &macAppUpdate{bundle: bundle, config: config, label: label, client: macupdate.NewClient(config), run: macupdate.System}, macUpdateOff{}
}

// stageMacApp downloads the newest release's app, checks it and stages it
// beside the installed one. Nothing installed changes.
func (u *daemonUpdater) stageMacApp(ctx context.Context) (*stagedUpdate, error) {
	_, release, err := u.latestRelease(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errCheck, err)
	}
	if release == nil {
		return nil, server.ErrUpdateUnavailable
	}
	dir := filepath.Join(u.stateDir, "updates")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	archive := filepath.Join(dir, "Mewla-"+release.Version+"-macos-aarch64.zip")
	defer os.Remove(archive)
	// What an older release left half-downloaded is of no use; this release's
	// own partial file is what the download continues from.
	selfupdate.SweepPartials(dir, "Mewla-", selfupdate.FetchSpec{SHA256: release.SHA256, Path: archive}.PartialPath())
	downloadCtx, cancel := context.WithTimeout(ctx, downloadCeiling)
	defer cancel()
	// The app shows the download as it goes (its Settings, its Update button: Status.Progress).
	u.mac.client.Progress = u.noteProgress
	if err := u.mac.client.Download(downloadCtx, *release, archive); err != nil {
		return nil, fmt.Errorf("download update: %w", err)
	}
	app, err := macupdate.Stage(u.mac.bundle, archive, release.Version, u.mac.run)
	if err != nil {
		// What was downloaded cannot replace the app here: said on the
		// computer page, tried again in a day, and the app's own updater may
		// take it meanwhile (failed_version without failed_to_start).
		failure := selfupdate.Failure{Version: release.Version, From: u.version, Code: macupdate.RefusalCode(err), Reason: err.Error(), At: time.Now()}
		failure.RetryAfter = failure.At.Add(transientRetryAfter)
		if recordErr := selfupdate.RecordFailure(u.stateDir, failure); recordErr != nil {
			updateLogger.Warn("could not remember the refused update", applog.Err(recordErr))
		}
		return nil, fmt.Errorf("stage update: %w", err)
	}
	return &stagedUpdate{Version: release.Version, Path: app, At: u.now()}, nil
}

// runMacAppHandover runs once the daemon has stopped for an update of the
// Mac app: databases backed up, bundles swapped, the guard started from the
// previous app. It always ends the daemon so launchd starts the job again:
// from the new app, or, when anything before the swap failed, from the same
// one, the update remembered as not tried for a day.
func runMacAppHandover(h *updateHandover) error {
	fail := func(code, reason string) error {
		updateLogger.Warn("Mewla.app stays on its version, the update was not applied", slog.String("version", Version), slog.String("reason", reason))
		_ = os.RemoveAll(filepath.Dir(h.Staged))
		failure := selfupdate.Failure{Version: h.Version, From: Version, Code: code, Reason: reason, At: time.Now()}
		failure.RetryAfter = failure.At.Add(transientRetryAfter)
		if err := selfupdate.RecordFailure(h.StateDir, failure); err != nil {
			updateLogger.Warn("could not remember the failed update", applog.Err(err))
		}
		return errAppHostRestart
	}
	brainRoot, _ := brain.DefaultRoot()
	if err := selfupdate.BackupDatabases(h.StateDir, brainRoot); err != nil {
		return fail("backup", "back up databases: "+err.Error())
	}
	// Read before the swap: the move to the app's successor (macupdate/move.go)
	// hands launchd's job over through the guard.
	moves := macupdate.Moves(h.MacApp.bundle, h.Staged, h.MacApp.run)
	rollback, err := macupdate.Swap(h.MacApp.bundle, h.Staged, Version)
	if err != nil {
		_ = selfupdate.RestoreDatabases(h.StateDir)
		return fail("swap", "put the new app in place: "+err.Error())
	}
	marker := macupdate.Marker{From: Version, To: h.Version, Bundle: h.MacApp.bundle, Rollback: rollback, At: time.Now(), Move: moves}
	guard, err := startMacAppGuard(rollback, h, marker)
	if err != nil {
		// No guard, no way back: the update is undone now.
		macupdate.RemoveMarker(h.StateDir)
		if restoreErr := macupdate.Restore(h.MacApp.bundle, rollback, h.Version); restoreErr != nil {
			updateLogger.Error("could not put Mewla.app back", applog.Err(restoreErr), slog.String("version", Version))
		}
		_ = selfupdate.RestoreDatabases(h.StateDir)
		return fail("guard_start", "start the update's guard: "+err.Error())
	}
	// `mewla` commands (a release script's, a Worker's progress) wait out the
	// restart instead of saying Mewla is not running: the mark lives while
	// the guard does, and the new daemon clears it as it listens.
	if socket, err := control.DefaultSocketPath(h.StateDir); err == nil {
		if err := control.MarkRestarting(socket, guard, time.Now().Add(macAppGate)); err != nil {
			logger.Warn("could not mark the restart for waiting commands", applog.Err(err))
		}
	}
	updateLogger.Info("Mewla.app updated, ending so launchd starts it, the previous app stays beside it until it answers", slog.String("version", h.Version), slog.String("previous", Version), slog.Int("guard_pid", guard))
	return errAppHostRestart
}

// startMacAppGuard writes the marker and starts the guard from the previous
// app (rollback), outside launchd's job, which restarts.
func startMacAppGuard(rollback string, h *updateHandover, marker macupdate.Marker) (int, error) {
	if err := macupdate.WriteMarker(h.StateDir, marker); err != nil {
		return 0, err
	}
	logs := filepath.Join(h.StateDir, "logs")
	_ = os.MkdirAll(logs, 0o700)
	out, err := os.OpenFile(filepath.Join(logs, "app-update-guard.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	defer out.Close()
	cmd := exec.Command(filepath.Join(rollback, "Contents", "Helpers", "mewla"), "app-update-guard",
		"-state-dir", h.StateDir, "-addr", h.Addr, "-daemon-id", h.DaemonID, "-label", h.MacApp.label,
		"-installer", strconv.Itoa(os.Getpid()))
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Dir = "/"
	if err := platform.StartDetached(cmd); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	marker.Guard = pid
	if err := macupdate.WriteMarker(h.StateDir, marker); err != nil {
		updateLogger.Warn("could not note the update's guard", applog.Err(err))
	}
	return pid, nil
}

// runAppUpdateGuard is the hidden `mewla app-update-guard`: macupdate.Guard
// for the update the state directory's marker names.
func runAppUpdateGuard(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla app-update-guard", flag.ContinueOnError)
	fs.SetOutput(stderr)
	stateDir := fs.String("state-dir", "", "")
	addr := fs.String("addr", "", "")
	daemonID := fs.String("daemon-id", "", "")
	label := fs.String("label", installedAppLaunchdLabel, "")
	installer := fs.Int("installer", 0, "")
	gate := fs.Duration("gate", macAppGate, "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	applog.SetConsole(stderr)
	marker, ok := macupdate.ReadMarker(*stateDir)
	if !ok {
		return errors.New("no update in flight")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	updateLogger.Info("update guard is watching the new version", slog.String("version", marker.To), slog.String("from", marker.From), slog.Duration("gate", *gate))
	kickstart := func() error {
		out, err := exec.Command("/bin/launchctl", "kickstart", "-k", fmt.Sprintf("gui/%d/%s", os.Getuid(), *label)).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
		return nil
	}
	restart := kickstart
	if marker.Move {
		// The old job was booted out: the app put back registers it again as
		// its window starts, as after any install.
		restart = func() error {
			if err := openMacApp(marker.Bundle); err != nil {
				return err
			}
			_ = kickstart()
			return nil
		}
	}
	outcome := macupdate.Guard{
		StateDir: *stateDir, Marker: marker, Installer: *installer, Gate: *gate,
		Healthy:  func() error { return probeUpdatedDaemon(*addr, *daemonID, marker.To) },
		Restart:  restart,
		HandOver: func() error { return handMacJobOver(*label, marker.Bundle) },
		TakeBack: func() error { return takeMacJobBack(marker.Bundle) },
	}.Run(ctx)
	if !outcome.Adopted {
		updateLogger.Warn("update guard rolled the update back", slog.String("reason", outcome.Reason))
	}
	return nil
}

// handMacJobOver, once the daemon that installed the move has ended: launchd
// keeps restarting the old job, whose launch constraint names the old app,
// so it goes, and the new app is opened in the background: its window
// registers its own job, which starts the new daemon.
func handMacJobOver(label, bundle string) error {
	bootoutMacJob(label)
	return openMacApp(bundle)
}

// takeMacJobBack, before a move is put back: the new app's jobs and every
// process run from the bundle path go, so the app put back finds launchd as
// it left it.
func takeMacJobBack(bundle string) error {
	for _, label := range macupdate.SuccessorLabels {
		bootoutMacJob(label)
	}
	out, err := exec.Command("/usr/bin/pkill", "-f", filepath.Join(bundle, "Contents", "MacOS")+"/").CombinedOutput()
	// pkill exits 1 when nothing matched.
	if err != nil && !isExit(err, 1) {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}

func bootoutMacJob(label string) {
	out, err := exec.Command("/bin/launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), label)).CombinedOutput()
	if err != nil {
		updateLogger.Info("launchd job not booted out", slog.String("label", label), slog.String("launchctl", string(out)))
	}
}

// openMacApp opens the app at bundle in the background, as the app's own
// relaunch does (`open -g`), hidden.
func openMacApp(bundle string) error {
	out, err := exec.Command("/usr/bin/open", "-g", "-j", bundle).CombinedOutput()
	if err != nil {
		return fmt.Errorf("open %s: %w: %s", bundle, err, out)
	}
	return nil
}

func isExit(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}

// macAppUpdateAtStart settles an update of the Mac app this start belongs
// to, before the databases are opened. skipRecover: this daemon is the
// version being tried and its guard keeps the databases' backup until it has
// decided. A daemon whose guard is gone (the Mac restarted meanwhile) and that
// runs adopts its update; an older one put back restores the databases (the
// caller's RecoverInterrupted).
func macAppUpdateAtStart(stateDir string) (skipRecover bool) {
	marker, ok := macupdate.ReadMarker(stateDir)
	if !ok {
		return false
	}
	if marker.To != Version {
		macupdate.RemoveMarker(stateDir)
		return false
	}
	if marker.Guard > 1 && platform.ProcessAlive(marker.Guard) && time.Since(marker.At) < time.Hour {
		updateLogger.Info("started as the updated version, its guard decides the update", slog.String("version", Version), slog.Int("guard_pid", marker.Guard))
		return true
	}
	updateLogger.Info("started as the updated version with no guard watching, keeping the update", slog.String("version", Version))
	macupdate.Adopt(stateDir, marker)
	return true
}

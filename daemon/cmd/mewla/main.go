package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/daoleno/mewla/daemon/answered"
	"github.com/daoleno/mewla/daemon/deviceaudit"

	"github.com/daoleno/mewla/daemon/actor"
	"github.com/daoleno/mewla/daemon/addressbook"
	"github.com/daoleno/mewla/daemon/agentevents"
	antigravityadapter "github.com/daoleno/mewla/daemon/agentevents/antigravity"
	claudeadapter "github.com/daoleno/mewla/daemon/agentevents/claude"
	codexadapter "github.com/daoleno/mewla/daemon/agentevents/codex"
	opencodeadapter "github.com/daoleno/mewla/daemon/agentevents/opencode"
	piadapter "github.com/daoleno/mewla/daemon/agentevents/pi"
	"github.com/daoleno/mewla/daemon/agentmail"
	"github.com/daoleno/mewla/daemon/agentuse"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/browser"
	"github.com/daoleno/mewla/daemon/calendar"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/connections"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/doctor"
	"github.com/daoleno/mewla/daemon/enrollment"
	"github.com/daoleno/mewla/daemon/friends"
	"github.com/daoleno/mewla/daemon/gc"
	"github.com/daoleno/mewla/daemon/genui"
	"github.com/daoleno/mewla/daemon/grants"
	"github.com/daoleno/mewla/daemon/iphone"
	"github.com/daoleno/mewla/daemon/keeper"
	"github.com/daoleno/mewla/daemon/launchsh"
	"github.com/daoleno/mewla/daemon/link"
	"github.com/daoleno/mewla/daemon/listenhandoff"
	"github.com/daoleno/mewla/daemon/livetext"
	"github.com/daoleno/mewla/daemon/logfile"
	"github.com/daoleno/mewla/daemon/modelfacts"
	"github.com/daoleno/mewla/daemon/modelprofiles"
	"github.com/daoleno/mewla/daemon/outsideagents"
	"github.com/daoleno/mewla/daemon/phone"
	"github.com/daoleno/mewla/daemon/phonedata"
	"github.com/daoleno/mewla/daemon/platform"
	"github.com/daoleno/mewla/daemon/push"
	"github.com/daoleno/mewla/daemon/remote"
	"github.com/daoleno/mewla/daemon/screen"
	"github.com/daoleno/mewla/daemon/selfupdate"
	"github.com/daoleno/mewla/daemon/server"
	"github.com/daoleno/mewla/daemon/sessionhost"
	"github.com/daoleno/mewla/daemon/setup"
	"github.com/daoleno/mewla/daemon/statedir"
	"github.com/daoleno/mewla/daemon/stats"
	"github.com/daoleno/mewla/daemon/stills"
	"github.com/daoleno/mewla/daemon/usage"
	"github.com/daoleno/mewla/daemon/vdisplay"
	"github.com/daoleno/mewla/daemon/watch"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/whatsnew"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/google/uuid"
	"golang.org/x/term"
)

type daemonConfig struct {
	addr           string
	stateDir       string
	linkConfigPath string
	lan            bool
	// loopbackOnly keeps a loopback daemon off this computer's private
	// addresses: no TLS listeners on Wi-Fi/LAN or Tailscale (a test daemon).
	loopbackOnly bool
}

type pairConfig struct {
	endpoint       string
	stateDir       string
	linkConfigPath string
	details        bool
	// showLink also prints the paste link under the QR, for a terminal whose
	// QR cannot be scanned (setup over SSH).
	showLink bool
	// json prints the pairing as one JSON object on stdout (pairingJSON):
	// what a desktop app around this daemon draws and pairs itself with.
	json   bool
	stdout io.Writer
}

type cliConfig struct {
	stateDir string
	json     bool
}

func directClaudePID(sessionID string) (int, bool) {
	const prefix = "cli:claude:"
	if !strings.HasPrefix(sessionID, prefix) {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimPrefix(sessionID, prefix))
	return pid, err == nil && pid > 0
}

func main() {
	mainAt = time.Now()
	// The helper that keeps a Mac's agent display while Mewla restarts (screen.agentDisplayHelperEnv): nothing else
	// of mewla runs in it.
	if screen.RunAgentDisplayHelperIfAsked() {
		return
	}
	// A phone layout helper the daemon started on a Mac (screen.phoneLayoutEnv): nothing else of mewla runs in it.
	if screen.RunPhoneLayoutIfAsked() {
		return
	}
	// A Session's program held by the session host until it is in its
	// Session's slice (sessionhost.ScopeExecArg): it becomes that program.
	sessionhost.RunScopeExec()
	if os.Getenv(keeper.SpecEnv) != "" {
		// A keeper the daemon started for the agent screen or the agent
		// browser (package keeper): nothing else of mewla runs in it.
		if err := keeper.Main(); err != nil {
			os.Exit(1)
		}
		return
	}
	// MEWLA_STATE_ROOT relocates all state for a throwaway daemon; see statedir.
	statedir.InitFromEnv()
	// Only release binaries send usage counts (see usage.Release).
	usage.Release = releaseBuild == "1"
	args := os.Args[1:]
	if stateDir := os.Getenv(agentuse.OpenShimEnv); stateDir != "" {
		// The browser tools started Mewla in place of Chrome (Windows; see
		// agentuse's openShim). Chrome, if it is started, must not inherit it.
		_ = os.Unsetenv(agentuse.OpenShimEnv)
		args = append([]string{"agent-use", "open", "--state-dir", stateDir, "--"}, args...)
	}
	if err := runCLI(args, os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		var notRunning mewlaNotRunningError
		if errors.As(err, &notRunning) {
			fmt.Fprintln(os.Stderr, notRunning.Error())
			os.Exit(1)
		}
		if errors.Is(err, doctor.ErrNotReady) || errors.Is(err, errDepsMissing) || errors.Is(err, errMewlaNotRunning) {
			os.Exit(1)
		}
		if isSetupUserError(err) || errors.Is(err, errSetupRemoteStopped) || errors.Is(err, errSetupRemoteIncomplete) {
			os.Exit(1)
		}
		applog.Fatal("mewla", "command failed", err)
	}
}

func run(args []string, stderr io.Writer) error {
	if len(args) == 0 || daemonCommands[args[0]] || onlyStateDirArgs(args) {
		ensureCurrentDaemon(defaultDaemonRuntime(), commandStateDirResolved(args), stdioIsTerminal(), stderr)
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "dsh-session":
			return runDSHSessionCLI(args[1:])
		case "agy-session":
			return runAntigravitySessionCLI(args[1:])
		case "sh":
			// Hidden: runs a Session's launch script where there is no
			// /bin/sh (Windows); see package launchsh.
			if code := launchsh.Main(args[1:], stderr); code != 0 {
				os.Exit(code)
			}
			return nil
		case "codex-server-wait":
			// Hidden: a Codex launch waits for its app-server before the
			// TUI connects; see codexadapter.WaitMain.
			if code := codexadapter.WaitMain(args[1:], stderr); code != 0 {
				os.Exit(code)
			}
			return nil
		case "app-update-guard":
			// Hidden: watches an update of Mewla for Mac from the app it
			// replaced; see mac_app_update.go.
			return runAppUpdateGuard(args[1:], stderr)
		case "serve":
			return runDaemonUpdating(args[1:], stderr)
		case "pair":
			return runPairCommand(args[1:], stderr)
		case "mac-app-owner":
			if len(args) == 2 && isHelpArg(args[1]) {
				fmt.Fprintln(stderr, "Usage: mewla mac-app-owner")
				return flag.ErrHelp
			}
			if len(args) != 1 {
				return errors.New("usage: mewla mac-app-owner")
			}
			return printMacAppOwner(os.Stdout)
		case "mac-lan":
			return runMacLAN(args[1:], stderr)
		case "web":
			return runWebCommand(args[1:], stderr)
		case "doctor":
			return runDoctorCommand(args[1:], stderr)
		case "deps":
			return runDepsCommand(args[1:], stderr)
		case "setup":
			return runSetupCommand(args[1:], stderr)
		case "update":
			return runUpdateCommand(args[1:], stderr)
		case "restart":
			return runRestartCommand(args[1:], stderr)
		case "version":
			return runVersionCommand(args[1:], stderr)
		case "resources":
			return runResources(args[1:], stderr)
		case "gc":
			return runGCCommand(args[1:], stderr)
		case "telemetry":
			return runTelemetryCommand(args[1:], os.Stdout, stderr)
		case "worker":
			return runWorkerCommand(args[1:], stderr)
		case "agent-event":
			return runAgentEvent(args[1:], stderr)
		case "service":
			return runServiceCommand(args[1:], stderr)
		case "brain":
			return runBrainCommand(args[1:], stderr)
		case "dev":
			return runDevCommand(args[1:], stderr)
		case "memory":
			return runMemoryCommand(args[1:], stderr)
		case "calendar":
			return runCalendarCommand(args[1:], stderr)
		case "trigger":
			return runTriggerCommand(args[1:], stderr)
		case "gcloud":
			return runCloudCommand("gcp", args[1:], stderr)
		case "aws":
			return runCloudCommand("aws", args[1:], stderr)
		case "gws":
			return runCloudCommand("gws", args[1:], stderr)
		case "connections":
			return runConnectionsCommand(args[1:], stderr)
		case "watch":
			return runWatchCommand(args[1:], stderr)
		case "friends":
			return runFriendsCommand(args[1:], stderr)
		case "mail":
			return runMailCommand(args[1:], stderr)
		case "ui":
			return runUICommand(args[1:], stderr)
		case "feed":
			return runFeedCommand(args[1:], stderr)
		case "comic":
			return runComicCommand(args[1:], stderr)
		case "providers":
			return runProvidersCommand(args[1:], stderr)
		case "devices":
			return runDevicesCommand(args[1:], stderr)
		case "agents":
			return runAgentsCommand(args[1:], stderr)
		case "computers":
			return runComputersCommand(args[1:], stderr)
		case "heavy":
			return runHeavyCommand(args[1:], stderr)
		case "agent-use":
			return runAgentUseCommand(args[1:], stderr)
		case "screen":
			return runScreenCommand(args[1:], stderr)
		case "display-driver":
			return runDisplayDriverCommand(args[1:], stderr)
		case "address":
			return runAddressCommand(args[1:], stderr)
		case "login":
			return runLoginCommand(args[1:], stderr)
		case "logout":
			return runLogoutCommand(args[1:], stderr)
		case "account":
			return runAccountCommand(args[1:], stderr)
		case "boot":
			return runBootCommand(args[1:], stderr)
		case "host":
			return runHostCommand(args[1:], stderr)
		case "attach":
			return runAttachCommand(args[1:], os.Stdout, stderr)
		case "help":
			return runDaemon([]string{"-help"}, stderr)
		default:
			return fmt.Errorf("unknown command %q; see mewla --help", args[0])
		}
	}
	if len(args) > 0 && (args[0] == "--version" || args[0] == "-v") {
		return runVersionCommand(args[1:], stderr)
	}
	if executable, err := os.Executable(); err == nil {
		if handed, err := bootLaunchdHandOff(args, executable, execBootRunner{}); handed || err != nil {
			return err
		}
	}
	return runDaemonUpdating(args, stderr)
}

func isSetupUserError(err error) bool {
	return errors.Is(err, setup.ErrBlocked) ||
		errors.Is(err, setup.ErrNoExecutor) ||
		errors.Is(err, setup.ErrInvalidArgs) ||
		errors.Is(err, setup.ErrIncomplete)
}

// agentTmuxDir is the private TMUX_TMPDIR of agent Sessions, namespaced by
// the daemon's identity: a plain tmux an agent runs keeps its server there,
// away from the person's own tmux (see watcher.SetPrivateTmuxDir).
func agentTmuxDir(home, daemonID string) (string, error) {
	daemonID = strings.TrimSpace(daemonID)
	if daemonID == "" {
		return "", fmt.Errorf("empty daemon identity")
	}
	if len(daemonID) > 24 {
		daemonID = daemonID[:24]
	}
	return filepath.Join(statedir.Default(home), "run", "tmux-scratch", daemonID), nil
}

// errDaemonOwned: another daemon holds this state directory's lifecycle lock.
var errDaemonOwned = errors.New("another Mewla daemon owns this state directory")

func runDaemon(args []string, stderr io.Writer) error {
	startup := newStartupStages(daemonStartup.Started)
	if !mainAt.IsZero() {
		startup.markAt("init", mainAt)
	}
	startup.mark("main")
	cfg, err := parseDaemonConfig(args, stderr)
	if err != nil {
		return err
	}
	if err := applyStartupChoice(&cfg, args, stderr); err != nil {
		return err
	}
	startup.mark("config")
	lifecycleLock, authManager, err := acquireDaemonAuthOwner(cfg.stateDir)
	if err != nil {
		// A person at a terminal gets status or a pairing code; a supervisor
		// launch with flags still fails as before.
		interactive := stdioIsTerminal() && !daemonSupervised()
		if (len(args) == 0 || interactive && onlyStateDirArgs(args)) && errors.Is(err, errDaemonOwned) {
			// Then, at a terminal, what Brain's agent is missing is said
			// here until it answers: the daemon is the system's, whose
			// output no one sees (the first run's boot unit).
			// A status check (a phone already paired) is told once.
			follow := func(budget time.Duration) {
				if interactive {
					followBrainHost(stderr, cfg.stateDir, askBrainHost(cfg.stateDir), time.Sleep, budget, time.Now)
				}
			}
			devices, listErr := listDevices(cfg.stateDir)
			if listErr == nil && len(devices) == 0 {
				if err := runPairCommand(stateDirArgs(cfg.stateDir), stderr); err != nil {
					return err
				}
				follow(hostFollowBudget)
				return nil
			}
			if listErr == nil {
				printRunningStatus(stderr, cfg.stateDir, len(devices))
				follow(0)
				return nil
			}
		}
		return err
	}
	defer lifecycleLock.Close()
	startup.mark("lock_auth")
	restrictLogOutputs()
	captureDiscardedStderr(authManager.StorageDir())
	if releaseBuild == "1" {
		// A handover cut short by a power loss or reboot left the databases
		// as the new version migrated them; put them back before opening any.
		// A Mac app update's guard keeps the backup while it decides.
		if installed, err := os.Executable(); err == nil && !macAppUpdateAtStart(authManager.StorageDir()) {
			if err := selfupdate.RecoverInterrupted(authManager.StorageDir(), installed); err != nil {
				return fmt.Errorf("recover from an interrupted update: %w", err)
			}
		}
	}

	stopRequested, stopSignals := signal.NotifyContext(
		context.Background(),
		syscall.SIGINT,
		syscall.SIGTERM,
	)
	defer stopSignals()
	logStopSignal(stopRequested)
	stopRequested, restartDaemon := context.WithCancelCause(stopRequested)
	defer restartDaemon(nil)
	// An app that runs its own daemon (Mewla Dev for Mac) takes it with it.
	stopWithParent(stopRequested, restartDaemon)
	stopWithHost(stopRequested, restartDaemon)
	// The daemon's runtime ends only after the model relay has drained, so a
	// stop or restart never cuts a Worker's reply (relay_stop.go).
	ctx, endRuntime := context.WithCancelCause(context.Background())
	defer endRuntime(nil)
	relay := &relayStop{}
	go relay.run(stopRequested, endRuntime)
	// Windows starts the daemon once at login: keep its environment the
	// person's, so an agent installed or a variable set later is seen. A
	// service-started daemon elsewhere gets the login shell's PATH before
	// Brain looks for its agent.
	startup.mark("signals")
	pinAppCLIOnPath()
	platform.RefreshEnvironment()
	go platform.KeepEnvironmentCurrent(ctx, 15*time.Second)
	startup.mark("env")

	brainRoot, err := brain.DefaultRoot()
	if err != nil {
		return fmt.Errorf("resolve brain root: %w", err)
	}
	// The Brain root is shared across --state-dir values. Lock that root too:
	// a test/secondary daemon on another state dir must not replace its host.
	brainOwner, acquired, err := control.TryAcquireLifecycleLock(brainRoot)
	if err != nil {
		return fmt.Errorf("lock Brain root: %w", err)
	}
	if !acquired {
		return fmt.Errorf("Brain root %q is already owned by another daemon", brainRoot)
	}
	defer brainOwner.Close()

	stateDir := authManager.StorageDir()
	// The cat game was removed; its state goes with it, and only here.
	if err := os.RemoveAll(filepath.Join(stateDir, "catpark")); err != nil {
		applog.Component("mewla").Warn("removing the old cat state failed", applog.Err(err))
	}
	// Problem lines also go to a size-rotated file so they outlive the
	// terminal; Watch reads it as the runtime source.
	if logWriter, logErr := logfile.Open(logfile.Path(stateDir), logfile.DefaultMaxBytes); logErr != nil {
		applog.Component("mewla").Warn("daemon log file unavailable", applog.Err(logErr))
	} else {
		// A daemon whose stderr is the capture file keeps the log out of it.
		applog.AttachFile(logWriter, !stderrCaptured)
		defer func() {
			applog.Flush()
			applog.DetachFile()
			_ = logWriter.Close()
		}()
	}
	// The unit first: once it carries OOMPolicy=continue, the guard below
	// finds nothing to move.
	startup.mark("brain_lock_logfile")
	refreshOwnBootUnit(stateDir)
	startup.mark("boot_unit")
	keepThroughOOM()
	startup.mark("oom_guard")
	// The mark of this daemon being alive; the one before it left its own.
	outageKeeper, outages := startOutageMark(stateDir)
	startup.mark("alive_mark")
	defer outageKeeper.Stop()
	eventHub := agentevents.NewHub()
	registerDebugHandler("/debug/agent-events", jsonDebugHandler(func() any { return eventHub.Snapshot() }))
	startup.mark("hub")
	applyHeapTarget()
	if err := startPprof(ctx); err != nil {
		return err
	}
	startUpdateNotice(stderr, stateDir)
	{
		file, isFile := stderr.(*os.File)
		interactive := isFile && startupNoticeAllowed(term.IsTerminal(int(file.Fd())), os.Getenv("TERM"), os.Getenv("CI"), false)
		startUsage(ctx, authManager, interactive, stderr)
	}

	w := watcher.New(500 * time.Millisecond)
	if err := w.PersistProviderOutages(filepath.Join(authManager.StorageDir(), "provider-outages.json")); err != nil {
		logger.Warn("could not restore provider outages", applog.Err(err))
	}
	// A stop or restart never ends a running Session (watcher/stopping.go).
	relay.onStop(func() { w.SetStopping(true) })
	w.ConfigureDelegatedResources(authManager.DaemonID())
	w.SetManagedServicesPath(watcher.ManagedServicesPathForStateDir(authManager.StorageDir()))
	w.KeepSessionRows(filepath.Join(authManager.StorageDir(), "session-rows.json"))
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("resolve home: %w", err)
	}
	if statedir.Canonical(authManager.StorageDir()) == statedir.Canonical(statedir.Default(home)) {
		w.CollectRounds()
	}
	agentTmux, err := agentTmuxDir(home, authManager.DaemonID())
	if err != nil {
		return fmt.Errorf("agent scratch: %w", err)
	}
	if err := os.MkdirAll(agentTmux, 0o700); err != nil {
		return fmt.Errorf("create agent scratch directory: %w", err)
	}
	w.SetPrivateTmuxDir(agentTmux)
	configureSessionHost(w, stateDir)
	w.SetActivityProbe(classifier.DefaultActivityProbe())
	adapters := agentevents.NewRegistry()
	agentEvents := newAgentEventService(eventHub, w.Workers)
	agentEvents.stop = ctx.Done()
	agentEvents.stateDir = stateDir
	agentEvents.home, agentEvents.stateRoot = home, statedir.Default(home)
	agentEvents.scratchRoot = filepath.Join(statedir.Default(home), "t")
	agentEvents.keepWorktrees(filepath.Join(stateDir, "agent-events", "owned-worktrees.json"))
	if root, err := work.DefaultWorktreeRoot(); err == nil {
		agentEvents.worktreeRoot = root
	}
	workProbe := newWorkProviderActivityProbe()
	workProbe.SetProgressSource(w.SessionProgressStatus)
	w.SetProviderActivityProbe(newEventActivityProbe(eventHub, workProbe))
	// A Codex that Mewla started announces its thread and rollout; its
	// conversation is read from there instead of being searched for.
	work.CodexBoundRollout = hubBoundTranscript(eventHub)
	// A Claude that Mewla started reports its transcript with its hooks.
	work.ClaudeBoundTranscript = hubBoundTranscript(eventHub)
	sc := stats.NewCollector()

	workRoot, err := work.DefaultRoot()
	if err != nil {
		return fmt.Errorf("resolve work root: %w", err)
	}
	workStore, err := work.NewStore(workRoot)
	if err != nil {
		return fmt.Errorf("initialize work store: %w", err)
	}
	if err := workStore.StartWatcher(); err != nil {
		return fmt.Errorf("start work watcher: %w", err)
	}
	defer workStore.Close()
	worktreeRoot, err := work.DefaultWorktreeRoot()
	if err != nil {
		return fmt.Errorf("resolve worktree root: %w", err)
	}
	if err := work.EnsureDir(worktreeRoot); err != nil {
		return fmt.Errorf("initialize worktree root: %w", err)
	}

	executorsPath, err := work.DefaultExecutorsPath()
	if err != nil {
		return fmt.Errorf("resolve executors path: %w", err)
	}
	execs, err := work.LoadExecutors(executorsPath)
	if err != nil {
		return fmt.Errorf("load executors: %w", err)
	}

	routesPath, err := work.DefaultRouteBindingsPath()
	if err != nil {
		return fmt.Errorf("resolve route bindings path: %w", err)
	}
	startup.mark("work")
	brainStore, err := brain.NewStore(brainRoot)
	startup.mark("brain_store")
	if err != nil {
		return fmt.Errorf("initialize brain store: %w", err)
	}
	brainStore.OnHostReply(usageHostReply)
	brainStore.OnPersonAsk(usagePersonAsk)
	brainStore.OnHostActivated(usageHostActivated)
	// Brain hears of the Friends playbook only while Friends is on.
	brainStore.GateSeed("playbooks/friends.md", func() bool {
		_, on := (&friends.Local{StateDir: authManager.StorageDir()}).Enabled()
		return on
	})
	installHostVersionProbe()
	// A Brain override that names nothing configured stops here, loudly: it
	// must never fall back to some other agent running as Brain.
	if err := brain.CheckHostExecutorOverride(execs); err != nil {
		return err
	}
	brainService := brain.NewService(brainStore, w, execs)
	// No agent here: an app offers the installs, each this daemon's own mewla
	// deps -agent on this state, in a terminal Session (never another mewla on
	// PATH, which may be another Mewla's).
	if exe, err := os.Executable(); err == nil {
		stateDir := authManager.StorageDir()
		brainService.SetAgentInstallCommand(func(id string) string {
			return shellWord(exe) + " deps -agent " + shellWord(id) + " -state-dir " + shellWord(stateDir)
		})
	}
	// Started by hand at a terminal: what Brain's agent is missing is said
	// there too, one next step, as the phone says it.
	if stderrIsPersonsTerminal() {
		teller := &hostProblemTeller{w: stderr, stateDir: cfg.stateDir, install: func(id string) string { return "mewla deps -agent " + id + stateDirFlag(cfg.stateDir) }}
		brainService.OnHostProblem(teller.tell)
	}
	brainService.SetWorkJudge(brain.NewHeadlessJudge(brainService.HostExecutor, filepath.Join(brainRoot, "judge")))
	// With no Brain host (MEWLA_BRAIN_HOST_EXECUTOR=none) no Work is judged:
	// without an asker the progress judge runs nothing, and Watch is off below.
	if !brain.HostOff() {
		// A Work's progress is judged by the model routing.md's "Work progress"
		// row names, asked the way Watch asks its own.
		progressAsker := watch.NewAsker(watch.AskerOptions{
			Task: "Work progress", RoutingPath: brainStore.RoutingGuidePath(), Workdir: filepath.Join(brainRoot, "judge-progress"),
			Preferred: func() string { return work.InferWorkerProvider(brainService.HostExecutor().Command) },
			BudgetUSD: "0.5", Effort: "low",
		})
		brainService.SetProgressAsker(func(ctx context.Context, system, prompt, schema string) (json.RawMessage, float64, error) {
			answer, usage, err := progressAsker.Ask(ctx, system, prompt, schema)
			return answer, usage.CostUSD, err
		})
		// What a claim about a Work's result rests on is read on routing.md's
		// "Work acceptance" row (acceptance.go).
		acceptanceAsker := watch.NewAsker(watch.AskerOptions{
			Task: "Work acceptance", RoutingPath: brainStore.RoutingGuidePath(), Workdir: filepath.Join(brainRoot, "judge-acceptance"),
			Preferred: func() string { return work.InferWorkerProvider(brainService.HostExecutor().Command) },
			BudgetUSD: "0.5", Effort: "low",
		})
		brainService.SetAcceptanceAsker(func(ctx context.Context, system, prompt, schema string) (json.RawMessage, float64, error) {
			answer, usage, err := acceptanceAsker.Ask(ctx, system, prompt, schema)
			if err == nil {
				logger.Info("acceptance read", "model", usage.Models, "executor", usage.Executor, "input_tokens", usage.InputTokens,
					"cache_read_tokens", usage.CacheReadTokens, "output_tokens", usage.OutputTokens, "cost_usd", usage.CostUSD, "ms", usage.DurationMS)
			}
			return answer, usage.CostUSD, err
		})
	}
	// A Worker whose agent ended is started again with the environment it
	// was spawned with (agent relaunch).
	brainService.SetWorkerLaunchEnv(func() map[string]string { return progressEnvForStateDir(authManager.StorageDir()) })
	brainService.SetAnnouncedConversation(func(sessionID string) string {
		if state, ok := eventHub.State(sessionID); ok && state.Bound && state.Binding.ConversationID != "" {
			return state.Binding.ConversationID
		}
		return w.KeptConversation(sessionID)
	})
	w.SetTurnLedger(brainService)
	// A Worker whose agent announces its conversation is re-proved when it
	// announces another, not every 30 seconds; one the Hub has no binding for
	// keeps the timed recheck.
	agentEvents.brainNote = func(until time.Time) string {
		return strings.TrimSpace(brainService.AskNote() + "\n" + brainService.ReactionNote(until))
	}
	var keeping sync.Mutex
	eventHub.OnBound(func(workerID string) {
		brainService.NoteConversationRebound(workerID)
		// Read and kept as one step, so the last announced is the one kept.
		keeping.Lock()
		defer keeping.Unlock()
		if state, ok := eventHub.State(workerID); ok && state.Bound {
			w.KeepConversation(workerID, state.Binding.ConversationID)
		}
	})
	brainService.SetConversationCoverage(func(workerID string) bool {
		state, ok := eventHub.State(workerID)
		return ok && state.Bound && !state.Exited
	})
	calendarRoot, err := calendar.DefaultRoot()
	if err != nil {
		return fmt.Errorf("resolve calendar root: %w", err)
	}
	calendarStore, err := calendar.NewStore(calendarRoot)
	if err != nil {
		return fmt.Errorf("initialize calendar store: %w", err)
	}
	controlPath, err := control.DefaultSocketPath(authManager.StorageDir())
	if err != nil {
		return fmt.Errorf("resolve control socket path: %w", err)
	}
	resourceSampler := watcher.NewResourceSampler()
	resourceSampler.ConfigureResourceFiles(authManager.StorageDir())
	if executable, exeErr := os.Executable(); exeErr != nil {
		eventsLogger.Warn("cannot find this executable, Claude Sessions are followed from their transcript", applog.Err(exeErr))
	} else if err := claudeadapter.WriteHookSettings(claudeSettingsPath(authManager.StorageDir()), claudeHook(runtime.GOOS, executable, authManager.StorageDir(), claudeadapter.Provider)); err != nil {
		eventsLogger.Warn("cannot write the Claude hook file, Claude Sessions are followed from their transcript", applog.Err(err))
	} else {
		adapters.Register(claudeadapter.Provider, claudeadapter.Adapter{
			SettingsPath: claudeSettingsPath(authManager.StorageDir()),
			Hook:         claudeHook(runtime.GOOS, executable, authManager.StorageDir(), claudeadapter.Provider),
		})
	}
	hostHook := claudeHook(runtime.GOOS, watcher.ExecutablePath(), authManager.StorageDir(), brainPromptSource)
	codexControlDir := filepath.Join(authManager.StorageDir(), "codex-ctl")
	var codexFollow *codexEvents
	var codexAdapter *codexadapter.Adapter
	if err := platform.MkdirPrivate(codexControlDir); err != nil {
		eventsLogger.Warn("cannot create the Codex control directory, Codex Sessions are followed from their transcript", applog.Err(err), slog.String("path", codexControlDir))
	} else {
		adapter := codexadapter.Adapter{ControlDir: codexControlDir, Inline: true, ConfigPath: modelprofiles.DefaultCodexConfigPath(), Mewla: watcher.ExecutablePath(),
			// UI cards (Labs): a Worker's Codex is told on every turn while the switch is on.
			Note: func() string {
				if genui.Enabled(stateDir) {
					return genui.ProtocolLine
				}
				return ""
			}}
		codexAdapter = &adapter
		adapters.Register(codexadapter.Provider, adapter)
		codexFollow = newCodexEvents(ctx, eventHub)
		codexFollow.notes = func(sessionID, message string) map[string]string {
			if sessionID != brainService.CurrentHostSessionID() {
				return nil
			}
			near := ""
			if key := personsMessage(message); key != "" && agentEvents.passing != nil {
				near = agentEvents.passing(key)
			}
			return codexTurnContext(authManager.StorageDir(), agentEvents.brainNote(time.Time{}), near)
		}
		codexFollow.doneAt = delegatedDoneAt(brainStore.Turn)
		codexFollow.stated = func(sessionID string) bool { return sessionID == brainService.CurrentHostSessionID() }
		w.ObserveSessions(codexFollow.Observe)
	}
	adapters.Register(opencodeadapter.Provider, opencodeadapter.Adapter{})
	opencodeFollow := newOpencodeEvents(ctx, eventHub, func(worker *classifier.Worker) string {
		return providerOf(execs, worker.ExecutorID, worker.Command)
	})
	opencodeFollow.unasked = agentEvents.unaskedRequest
	w.ObserveSessions(opencodeFollow.Observe)
	senders, stops := []watcher.StructuredSender{opencodeFollow.send}, []func(string) (bool, error){opencodeFollow.interrupt}
	piFollow := newPiEvents(ctx, eventHub, w.Workers)
	piSocket, piExtension := platform.SocketPath(filepath.Join(authManager.StorageDir(), "pi-events.sock")), filepath.Join(authManager.StorageDir(), "pi-extension.js")
	piLiveExtension := filepath.Join(authManager.StorageDir(), "pi-extension-live.js")
	if err := piadapter.WriteLiveExtension(piLiveExtension, piSocket); err != nil {
		piLiveExtension = ""
		eventsLogger.Warn("cannot write the live-only Pi extension, a Pi Brain host's replies show once Pi writes them", applog.Err(err))
	}
	var piAdapter *piadapter.Adapter
	if err := piadapter.WriteExtension(piExtension, piSocket); err != nil {
		eventsLogger.Warn("cannot write the Pi extension, Pi Sessions are followed from their transcript", applog.Err(err))
	} else if err := piFollow.Listen(piSocket); err != nil {
		logPiListen(err)
	} else {
		adapter := piadapter.Adapter{ExtensionPath: piExtension, LiveExtensionPath: piLiveExtension}
		piAdapter = &adapter
		adapters.Register(piadapter.Provider, adapter)
		w.ObserveSessions(piFollow.Observe)
		senders, stops = append(senders, piFollow.send), append(stops, piFollow.interrupt)
	}
	agentKeeper := newAgentKeeper(authManager.StorageDir(), besideInstalledMewla(), w, brainService)
	w.SetAgentLaunchGate(func(command string) error { return launchingAgent(ctx, agentKeeper, command) })
	w.SetHiddenLaunchAdapter(func(executorID, command string) (agentevents.Launch, error) {
		switch providerOf(execs, executorID, command) {
		case claudeadapter.Provider:
			return agentevents.Launch{Command: claudeadapter.WithTurnHooks(command, hostHook)}, nil
		case codexadapter.Provider:
			if codexAdapter != nil {
				return codexAdapter.HiddenLaunch(command)
			}
		case piadapter.Provider:
			if piAdapter != nil {
				return agentevents.Launch{Command: piAdapter.HiddenLaunch(command)}, nil
			}
		}
		return agentevents.Launch{Command: command}, nil
	})
	go removeRetiredFiles(authManager.StorageDir())
	work.SetAntigravityStateDir(authManager.StorageDir())
	agyFollow := newAgyEvents(ctx, eventHub, agentEvents, w.Workers)
	agyFollow.provider = func(worker *classifier.Worker) string {
		return providerOf(execs, worker.ExecutorID, worker.Command)
	}
	agyFollow.providerOutcome = func(observation watcher.ProviderActivityObservation) {
		w.ObserveProviderOutcome("agy", observation)
	}
	if err := agyFollow.Listen(work.AntigravityEventsSocket(authManager.StorageDir())); err != nil {
		logAgyListen(err)
	} else {
		w.ObserveSessions(agyFollow.Observe)
		senders, stops = append(senders, agyFollow.send), append(stops, agyFollow.interrupt)
	}
	// An agy launch runs as Mewla's Session program, which holds agy over ACP.
	// It is registered even without the socket: the program then still writes
	// its log and takes typed input in its terminal.
	adapters.Register(antigravityadapter.Provider, antigravityadapter.Adapter{Mewla: watcher.ExecutablePath(), StateDir: authManager.StorageDir()})
	// Each agent's follower takes the sends and stops of the Workers it
	// follows; any other Worker is typed into.
	if codexFollow != nil {
		senders, stops = append([]watcher.StructuredSender{codexFollow.send}, senders...), append([]func(string) (bool, error){codexFollow.interrupt}, stops...)
	}
	w.SetStructuredInput(firstHandled(senders...))
	w.SetStructuredInterrupt(firstHandledStop(stops...))
	w.SetTurnCommandStop(turnCommandScope(w, execs, adapters, eventHub))
	w.SetPromptEnricher(choicePromptEnricher(w, execs))
	w.SetUnaskedPrompts(agentEvents.unaskedPrompts(recordedPermissionMode(execs)))
	controlHandler := &controlApp{
		cardsEveryTurn:  everyTurnTellerFor(execs, adapters),
		executorOffers:  fillExecutorOffers,
		agentEvents:     agentEvents,
		resourceSampler: resourceSampler,
		auth:            authManager,
		watcher:         w,
		execs:           execs,
		brainStore:      brainStore,
		brainService:    brainService,
		calendarStore:   calendarStore,
		stateDir:        authManager.StorageDir(),
	}
	// A sub-Worker's result also goes to the Worker that started it.
	controlHandler.spawned = openSpawnerResults(filepath.Join(brainStore.Root, "state", "spawned-by.json"), brainStore,
		func(workerID, workID, text string) error {
			resp := controlHandler.handleWorkerSend(control.Request{Type: "worker_send", WorkerID: workerID, WorkID: workID, Text: text, Submit: true})
			if !resp.OK {
				if resp.Error != nil {
					return fmt.Errorf("%s: %s", resp.Error.Code, resp.Error.Message)
				}
				return errors.New("worker send failed")
			}
			return nil
		})
	spawnedSub, spawnedChanges := brainStore.SubscribeWork()
	go func() { <-ctx.Done(); brainStore.UnsubscribeWork(spawnedSub) }()
	go controlHandler.spawned.run(spawnedChanges, ctx.Done())
	if runtime.GOOS == "darwin" && len(args) == 0 && mewlaLaunchdJob() && inMacApp() {
		controlHandler.macLAN = &macLANControl{stateDir: authManager.StorageDir(), enabled: cfg.lan, restart: func() { restartDaemon(errDaemonRestart) }}
	}
	triggerEngine, triggerErr := openTriggers(authManager.StorageDir(), brainStore, brainService)
	if triggerErr != nil {
		workLogger.Warn("Triggers unavailable", applog.Err(triggerErr))
	} else {
		controlHandler.triggers = triggerEngine
		// A Trigger's Work waits on its firings: Brain's own wait, never a bare park.
		triggers := triggerEngine.Store()
		// Asked for every Work on each no-owner pass: HasWork reads under the
		// Store's lock, where List copies every Trigger and its firings.
		brainService.SetTriggerWork(triggers.HasWork)
	}

	profilesPath, err := work.DefaultModelProfilesPath()
	if err != nil {
		return fmt.Errorf("resolve model profiles path: %w", err)
	}
	listenerPath, err := work.DefaultRouteListenerPath()
	if err != nil {
		return fmt.Errorf("resolve route listener path: %w", err)
	}
	discoveryPath, err := work.DefaultProviderDiscoveryPath()
	if err != nil {
		return fmt.Errorf("resolve provider discovery path: %w", err)
	}
	credentialsPath, err := work.DefaultProviderCredentialsPath()
	if err != nil {
		return fmt.Errorf("resolve provider credentials path: %w", err)
	}
	credentialStore, err := modelprofiles.NewFileCredentialStore(credentialsPath)
	if err != nil {
		return fmt.Errorf("initialize provider credentials: %w", err)
	}
	codexConfigPath, claudeSettingsPath := machineConfigPaths()
	// Brain Chat's live text: the replies the gateway streams to the Brain
	// host, read while Claude writes them (off unless its flag file exists).
	liveText := livetext.NewHub(authManager.StorageDir())
	liveText.SetHost(brainService.CurrentHostSessionID)
	// While cards are on, a Worker's answer is drawn as it is written: its
	// replies are read as the host's are.
	liveText.SetWorkers(func(string) bool { return genui.Enabled(stateDir) })
	piFollow.SetLiveText(liveText)
	if codexFollow != nil {
		codexFollow.SetLiveText(liveText)
	}
	startup.mark("brain_calendar_events")
	profileOwner, err := modelprofiles.StartOwner(modelprofiles.OwnerConfig{
		DetectUpstreamAPI:  true,
		ReplyTap:           liveText,
		ProviderChanged:    w.ProviderChanged,
		ProfilesPath:       profilesPath,
		RoutesPath:         routesPath,
		ListenerPath:       listenerPath,
		DiscoveryPath:      discoveryPath,
		ModelsDevURL:       modelprofiles.ModelsDevURL,
		CodexCatalog:       modelprofiles.InstalledCodexCatalog(),
		ModelsObserved:     sc.ObserveModels,
		Credentials:        credentialStore,
		LiveRouteEndpoints: modelprofiles.LiveClaudeRouteEndpoints,
		SessionProbe: func(id string) (modelprofiles.SessionLiveness, error) {
			if pid, ok := directClaudePID(id); ok {
				process, findErr := os.FindProcess(pid)
				if findErr == nil && process.Signal(syscall.Signal(0)) == nil {
					return modelprofiles.SessionLivenessPresent, nil
				}
				return modelprofiles.SessionLivenessAbsent, nil
			}
			presence, err := w.ProbeSession(id)
			if err != nil {
				return modelprofiles.SessionLivenessUnknown, err
			}
			switch presence {
			case watcher.SessionPresencePresent:
				return modelprofiles.SessionLivenessPresent, nil
			case watcher.SessionPresenceAbsent:
				return modelprofiles.SessionLivenessAbsent, nil
			default:
				return modelprofiles.SessionLivenessUnknown, nil
			}
		},
		// Per-session Codex app-server control sockets (live native
		// thread/settings/update for managed Codex sessions).
		CodexControlDir: filepath.Join(authManager.StorageDir(), "codex-ctl"),
		// ...whose TUI attaches once its app-server listens.
		CodexServerWait: watcher.ExecutablePath(),
		// ...whose app-server is told of UI cards as the adapter's would be.
		CodexDeveloperNote: func(command string) string {
			if codexAdapter == nil {
				return ""
			}
			return codexAdapter.DeveloperNote(command)
		},
		// Machine-level Codex gateway + config takeover: a stable loopback
		// endpoint baked into the CLI's native config; Provider switching
		// retargets the gateway without touching running Codex processes.
		GatewayAddr:     modelprofiles.DefaultGatewayListenAddr,
		GatewayStateDir: filepath.Join(authManager.StorageDir(), "codex-gateway"),
		CodexConfigPath: codexConfigPath,
		// Every Claude on the machine (plain shells, IDEs) reaches the selected
		// Claude Provider through the same gateway via the env block of the
		// user's Claude Code settings; Mewla-launched Sessions keep their routes.
		ClaudeSettingsPath: claudeSettingsPath,
	})
	if err != nil {
		return fmt.Errorf("start model profiles owner: %w", err)
	}
	if codexFollow != nil {
		// A Codex Worker launched on a model Provider's route has its own
		// app-server; the route table knows its socket.
		codexFollow.SetSocketSource(profileOwner.CodexControlSocket)
		codexFollow.SetGatewayModels(profileOwner.GatewayServesCodexModel)
	}
	// Every relay listener the previous daemon handed on is taken back by
	// now; one no listener took back is closed, so it refuses rather than hangs.
	listenhandoff.Release()
	relay.set(profileOwner.Drain, controlPath)
	for _, n := range profileOwner.RestoreContractNotices() {
		logger.Warn("model settings changed, the Session keeps its running configuration until an explicit model switch", applog.Session(n.SessionID), slog.String("reason", n.Reason))
	}
	defer func() { _ = profileOwner.Close() }()
	if takeover := profileOwner.Takeover(); takeover != nil {
		// New managed Codex launches use the canonical machine-level gateway
		// route while takeover is enabled (the native config projection is the
		// routing truth; Session ownership stays a terminal-control concern).
		profileOwner.SetGatewayBypass(func() bool {
			state, stateErr := takeover.LoadState()
			return stateErr == nil && state.Enabled
		})
	}
	controlHandler.profiles = profileOwner
	brainService.SetSessionRouteLifecycle(profileOwner)

	pusher := push.New()
	// What each phone registered survives a restart: a phone whose app the system stopped would otherwise hear
	// nothing (no notification, a frozen live notification and widgets) until its app is opened again.
	if err := pusher.Persist(filepath.Join(authManager.StorageDir(), "push-registrations.json"), authManager.IsDeviceTrusted); err != nil {
		logger.Warn("push registrations not kept, phones register again when they connect", applog.Err(err))
	}
	launcher := work.NewLauncher(work.WatcherRunner{
		Watcher:          w,
		Env:              progressEnvForStateDir(authManager.StorageDir()),
		Profiles:         profileOwner,
		InputReadyBudget: work.DefaultScheduledInputReadyBudget,
	}, execs)
	startup.mark("model_relay")
	srv := server.New(authManager, w, pusher, sc, workStore, execs, brainService)
	controlHandler.settleModels = srv.SettleSessionModels
	w.SetEndedSessionCloser(srv.CloseEndedSession)
	// A provider outage holds Brain's lane and shows one line in Chat; its end
	// delivers what was held and clears the line.
	w.SetProviderAvailabilityListener(srv.ProviderAvailabilityChanged)
	srv.SetResourceSampler(resourceSampler)
	srv.GuardChildrenFromOOM()
	// What is news to this person since an update (the app's What's New); an existing install is
	// one someone already paired with.
	if whatsNewStore, whatsNewErr := whatsnew.Open(stateDir, Version, len(authManager.ListDevices()) > 0, time.Now()); whatsNewErr != nil {
		logger.Warn("What's New record unavailable", applog.Err(whatsNewErr))
	} else {
		srv.SetWhatsNew(whatsNewStore)
		controlHandler.whatsNew = whatsNewStore
	}
	w.SetExecutorResolver(execs.IDForCommand)
	w.SetLaunchAdapter(countSessionStarts(authManager.StorageDir(), launchAdapterFor(execs, adapters)))
	w.SetRelaunchAdapter(relaunchAdapterFor(execs, adapters))
	srv.SetLiveText(liveText)
	srv.SetAgentLevels(agentLevelsFor(execs, adapters, eventHub))
	srv.SetAgentActivity(hubActivity(eventHub))
	srv.SetAgentApprovals(appApprovals{service: agentEvents})
	srv.SetAntigravitySessions(agyFollow)
	// Each agent's own model menu for its Sessions (server.SessionModels).
	if codexFollow != nil {
		srv.SetSessionModels(work.WorkerProviderCodex, codexFollow)
		codexFollow.SetAvailabilityListener(srv.SessionModelsAvailabilityChanged)
	}
	srv.SetSessionModels(work.WorkerProviderOpenCode, opencodeFollow)
	srv.SetSessionModels(work.WorkerProviderPi, piFollow)
	claudeMenu := newClaudeModels(w, eventHub)
	// A switch made in Brain's own Session is kept for Brain's next host.
	claudeMenu.onApplied = func(worker *classifier.Worker, model, effort string) {
		if err := brainService.RecordHostModelChoice(worker.ID, model, effort); err != nil {
			brainLogger.Warn("brain host model choice not kept", applog.Err(err))
		}
	}
	srv.SetSessionModels(work.WorkerProviderClaude, claudeMenu)
	srv.SetSessionModels(work.WorkerProviderGrok, newTypedModels(work.WorkerProviderGrok, w, eventHub))
	answeredRequests, err := answered.Open(stateDir)
	if err != nil {
		return fmt.Errorf("open answered requests: %w", err)
	}
	srv.SetAnsweredRequests(answeredRequests)
	sc.SetAttribution(statsAttribution(brainStore, answeredRequests))
	agentEvents.answered = answeredRequests
	agentEvents.askedAt = srv.PromptAskedAt
	eventHub.OnApprovalResolved(func(workerID string, approval agentevents.Approval, e agentevents.Event) {
		recordAgentResolution(answeredRequests, workerID, approval, e, srv.SettleTerminalAnswer)
	})
	eventHub.OnApprovalsChanged(srv.WorkerApprovalsChanged)
	eventHub.OnMewlaLine(func(e agentevents.Event) { srv.RecordStoppedCommands(stoppedCommandsRecord(e)) })
	agentEvents.gate = permissionGateHooks(w, brainStore, brainService, srv.WorkerApprovalsChanged)
	agentEvents.gate.noteAsk, agentEvents.gate.brainAnswering, agentEvents.gate.handOver = srv.NotePromptAsk, srv.BrainAnswering, srv.HandOverPrompt
	w.SetApprovalHold(agentEvents.holdsApproval)
	book, err := addressbook.New(authManager.StorageDir())
	if err != nil {
		return fmt.Errorf("initialize address book: %w", err)
	}
	if err := book.ReplaceDiscovered(startupAddresses(cfg.addr, detectPrivateNetworkAddresses())); err != nil {
		logger.Warn("could not record this start's addresses", applog.Err(err))
	}
	// Record the remote address before the first-device pairing prints, so
	// its QR can use it; the remote runtime keeps it current afterwards.
	if remoteConfig, signedIn, _ := remote.LoadRemote(authManager.StorageDir()); signedIn {
		if _, err := book.Add(remoteConfig.URL(), addressbook.SourceRemote); err != nil {
			logger.Warn("could not record the remote access address", applog.Err(err))
		}
	}
	srv.SetAddressBook(book)
	// The Mewla Relay route a paired app may take its pairing as (remote access,
	// else a self-hosted relay.json): read on each connect, so a login or a
	// relay change since the start is what it says.
	srv.SetLinkRoute(func() (server.LinkRoute, bool) {
		return currentLinkRoute(authManager, cfg.linkConfigPath)
	})
	srv.SetDirectEndpoints(func() []server.DirectEndpoint {
		return directEndpoints(cfg.addr, detectPrivateNetworkAddresses())
	})
	if portNumber, ok := privateListenerPort(cfg); ok {
		// A loopback daemon also listens, over TLS only, on this computer's
		// private addresses, so a paired phone on the same network or tailnet
		// can skip the relay without any flag.
		srv.EnablePrivateListeners(portNumber, func() []net.IP {
			var ips []net.IP
			for _, address := range detectPrivateNetworkAddresses() {
				ips = append(ips, address.ip)
			}
			return ips
		})
		srv.SetDirectEndpoints(srv.PrivateEndpoints)
	}
	enrollmentManager, err := enrollment.New(authManager.StorageDir())
	if err != nil {
		return fmt.Errorf("initialize enrollment manager: %w", err)
	}
	srv.SetEnrollmentManager(enrollmentManager)
	srv.SetDeviceAudit(true)
	srv.SetEnrollmentObserver(func(request enrollment.Request) {
		printEnrollmentRequest(stderr, cfg.stateDir, request)
	})
	controlHandler.enrollments = enrollmentManager
	controlHandler.deviceAdded = srv.DeviceAdded
	removeTelegramState(authManager.StorageDir())
	// Agents on this computer use the user's own Chrome when it is ready;
	// nothing to configure, one switch in the app.
	agentUse, err := agentuse.New(authManager.StorageDir(), true)
	if err != nil {
		return fmt.Errorf("initialize agent use: %w", err)
	}
	besideInstalled := besideInstalledMewla()
	if besideInstalled {
		agentUse.LeaveChromeAlone()
		logger.Info("running beside the installed Mewla, Chrome's native host and the cloud CLIs are left to it")
	}
	go agentUse.Refresh()
	go agentUse.Run(ctx)
	// The person's phone holds one connection to this computer; Workers use it when the
	// person has turned Phone use on.
	phoneManager := phone.NewManager(phone.Options{})
	agentUse.SetPhone(phoneManager.Status)
	w.SetAgentTools(func(command string, worker bool) string {
		// The screen and the phone act for a named Worker, so only sessions that
		// carry their Worker identity get them.
		computer := worker && agentUse.ComputerReady()
		// On Linux the computer tool drives the agent's own display, which
		// the display tool did with coordinates alone: one tool, not both.
		tools := work.AgentTools{Chrome: agentUse.BrowserReady(), Computer: computer, Display: worker && !computer && controlHandler.displayOn(), Phone: worker && agentUse.PhoneReady(), IPhone: worker && agentUse.IPhoneReady(), NoCodexComputerUse: agentUse.CodexComputerUseOff()}
		if worker && (!tools.Computer || !tools.Chrome) {
			// A tool withheld only for want of a grant is never silent: its card (off this path).
			noteMissingGrants(agentUse)
		}
		return work.WithAgentTools(command, watcher.ExecutablePath(), authManager.StorageDir(), tools)
	})
	srv.SetAgentUse(agentUse)
	srv.SetVersion(Version)
	if dir := strings.TrimSpace(os.Getenv(devWebUIDirEnv)); dir != "" && releaseBuild != "1" {
		// mewla-dev rebuilds the web UI there on a client/ edit and does not
		// restart this daemon for it.
		srv.SetWebUIFiles(os.DirFS(dir))
	}
	// The Screen service comes later; until then no agent uses the screen.
	var quietScreen atomic.Pointer[screen.Service]
	quietNow := func() quietReason {
		return updateQuietPoint(quietCounts{
			HeldApprovals: func() int { return len(agentEvents.approvals("", false)) },
			BrainInputs:   func() int { pending, _ := brainStore.PendingBrainInputAdmissions(); return len(pending) },
			Viewers:       srv.Viewers,
			ScreenAgents: func() int {
				if service := quietScreen.Load(); service != nil {
					return len(service.Agents())
				}
				return 0
			},
			ModelRequests: profileOwner.ModelRequestsInFlight,
			AgentInstall:  agentKeeper.Installing,
		})
	}
	updater := newDaemonUpdater(Version, authManager.StorageDir(), cfg.addr, authManager.DaemonID(),
		quietNow, func(h *updateHandover) { restartDaemon(h) })
	usageUpdater.Store(updater)
	hosts := &hostUpgrader{
		supported: hostUpgradeSupported(appCLIDir(updater.installed) != ""),
		state:     w.SessionHostState,
		restart:   w.RestartSessionHost,
		brainHost: func() string { id, _ := brainStore.HostSessionID(); return id },
		workers:   w.Workers,
		quiet:     updater.quietWhat,
		poll:      hostUpgradePoll,
	}
	updater.host = hosts
	go hosts.Run(ctx)
	// Under an app's host left from before an update: onto the installed app's.
	watchAppHost(ctx, authManager.StorageDir(), updater.quietWhat, func() { restartDaemon(errDaemonRestart) })
	srv.SetDaemonUpdater(updater)
	controlHandler.addr = cfg.addr
	controlHandler.restarter = newInPlaceRestarter(authManager.StorageDir(), updater.Updating, agentKeeper.Installing,
		func(r *daemonReexec) { restartDaemon(r) })
	go updater.Run(ctx)
	srv.SetAgentKeeper(agentKeeper)
	go agentKeeper.Run(ctx)
	srv.SetPhone(phoneManager)
	go srv.RunFriendsNotifier(ctx)
	go reportOutage(ctx, stateDir, outages, brainService)
	srv.SetComputerName(computers.FriendlyName())
	hostName, _ := os.Hostname()
	startup.mark("server_book_agents")
	computerManager, err := computers.NewManager(computers.Options{
		Load:    func() (computers.Load, bool) { return computerLoad(resourceSampler.Snapshot()) },
		Direct:  srv.LANEndpoint,
		Auth:    authManager,
		Version: Version,
		Name:    computers.ShortHostname(hostName),
		Addresses: func() []string {
			entries, err := book.List()
			if err != nil {
				return nil
			}
			urls := make([]string, 0, len(entries))
			for _, entry := range entries {
				urls = append(urls, entry.URL)
			}
			return urls
		},
		Caps: func() computers.Caps {
			caps := computers.DetectCaps()
			caps.BrowserUse = agentUse.BrowserReady()
			caps.ComputerUse = agentUse.ComputerReady()
			caps.Executors = controlHandler.executorCaps()
			return caps
		},
		// What waits for the person here, for the other computers' pages;
		// their channels and this computer's count reach the app at once.
		OpenRequests: srv.OpenRequestCount,
		OnChange:     srv.NotifyComputers,
		Notify: func(title, body string) {
			if err := pusher.Send(push.Message{Title: title, Body: body}); err != nil && !errors.Is(err, push.ErrNoRegistration) {
				logger.Warn("phone notice not sent", "title", title, applog.Err(err))
			}
		},
	})
	if err != nil {
		return fmt.Errorf("initialize computers: %w", err)
	}
	srv.SetComputers(computerManager)
	controlHandler.computers = computerManager
	// Workers run on every paired computer for this computer's Brain, and
	// this computer runs Workers for theirs; each Worker's ledger stays with
	// the Brain that started it.
	computerManager.Bind(w, brainService, controlHandler.spawnForComputer)
	w.SetTurnLedger(computerManager.LedgerRouter(brainService))
	// A held approval of a Worker another computer started here is that
	// computer's Brain's to decide; this computer's Brain is never told.
	tellHere := agentEvents.gate.tellBrain
	if tellHere != nil {
		agentEvents.gate.tellBrain = func(workerID, summary string, details map[string]any) error {
			if lent, err := computerManager.TellOwner(workerID, summary, details); lent {
				return err
			}
			return tellHere(workerID, summary, details)
		}
	}
	computerManager.SetApprovalHooks(computers.ApprovalHooks{
		Tell: tellHere,
		Decide: func(session, approvalID, optionID, basis string) error {
			resp := agentEvents.decide(session, approvalID, optionID, answeredByOperator, basis)
			return controlResponseError(resp)
		},
		List: func(session string) any { return agentEvents.approvals(session, false) },
	})
	outsideAgents, err := outsideagents.New(authManager.StorageDir())
	if err != nil {
		return fmt.Errorf("initialize outside agents: %w", err)
	}
	srv.SetOutsideAgents(outsideAgents, outsideagents.NewDoor(outsideAgents, outsideAgentsBackend{store: controlHandler.brainStore, service: brainService}))
	controlHandler.outsideAgents = outsideAgents
	connectionManager, err := connections.New(authManager.StorageDir())
	if err != nil {
		return fmt.Errorf("initialize Plugins: %w", err)
	}
	if !besideInstalled {
		connectionManager.EnableLocalCloudCLI()
	}
	connectionManager.SetAccountService(accountService{stateDir: authManager.StorageDir(), auth: authManager})
	// Connecting Tailscale creates its OAuth client in the person's own Chrome,
	// through the browser tools agents use.
	connectionManager.SetTailscaleBrowser(connections.NewTailscaleBrowser(agentUse.BrowserReady, func() *exec.Cmd {
		exe, _ := os.Executable()
		return exec.Command(exe, "agent-use", "chrome-mcp", "--state-dir", authManager.StorageDir())
	}))
	defer connectionManager.Close()
	if err := connectionManager.EnsureDefaults(); err != nil {
		return fmt.Errorf("initialize Plugins: %w", err)
	}
	// Mail: agents' own addresses. The fetch loop asks the mail service only
	// while a mailbox is open, and opens nothing before the first one.
	// A Session's addresses go when it ends, as its scratch does, unless an
	// agent kept them (GC's ledger knows which Sessions ended).
	gcRoot, _ := gcStateRoot("")
	mailRuntime := &agentmail.Runtime{
		Dir:       filepath.Join(authManager.StorageDir(), "mail"),
		NewClient: agentmail.ClientFactory(authManager.StorageDir(), authManager),
		SessionEnded: func(owner string) bool {
			ended, err := gc.SessionEnded(gcRoot, owner)
			return err == nil && ended
		},
		Off: func() bool {
			on, err := connections.MailOn(authManager.StorageDir())
			return err == nil && !on
		},
		OnSessionRelease: func(address, owner string) {
			gc.Record(gcRoot, gc.Event{At: time.Now(), Action: gc.ActionReleased, Kind: "mailbox", Subject: address, Detail: "its Session " + owner + " ended"})
		},
	}
	mailBackend := agentmail.Backend{Runtime: mailRuntime, StateDir: authManager.StorageDir()}
	mailRuntime.SignedIn = mailBackend.SignedIn
	connectionManager.SetMail(mailBackend)
	// Phone: what the person's own phone knows (their health data first), asked for when an agent needs it.
	phoneData, err := phonedata.Open(phonedata.Options{Dir: authManager.StorageDir(), Wake: srv.AskPhone, Phones: func() []phonedata.Phone {
		var phones []phonedata.Phone
		for _, d := range authManager.ListDevices() {
			if d.AppPlatform == "android" {
				phones = append(phones, phonedata.Phone{SeenAt: d.LastSeenAt, Play: d.AppChannel == "play", Has: d.AppPhoneData})
			}
		}
		return phones
	}})
	if err != nil {
		return fmt.Errorf("initialize phone data: %w", err)
	}
	// A kind that is off is offered in Brain's reply, and Brain goes on once it is connected.
	brainStore.SetPhoneOffers(phoneData)
	connectionManager.SetPhone(phoneData)
	connectionManager.OnPhoneConnected(func(connected []phonedata.Connected) {
		names := map[string]string{}
		for _, c := range connected {
			if len(c.Allowed) > 0 {
				names[c.Kind] = phonedata.KindName(c.Kind)
			}
		}
		brainService.PhoneConnected(names)
	})
	// Brain is up: it hears now what it could not be told before.
	brainStore.OnHostActivated(func(executorID string) {
		usageHostActivated(executorID)
		go connectionManager.TellPhoneConnected()
	})
	srv.SetPhoneData(phoneData)
	go phoneData.Run(ctx)
	srv.SetReleaseMail(func(ctx context.Context) error {
		_, err := mailRuntime.ReleaseAll(ctx)
		return err
	})
	go func() { _ = mailRuntime.Run(ctx) }()
	// An open Agent Mail page follows its addresses and mail as they change,
	// whichever process changed them (an agent's own `mewla mail` too).
	go func() {
		changed := func() {
			srv.NotifyMailChanged()
			// The Extensions row and the page's status line say Mail's health too.
			connectionManager.MailChanged()
		}
		if err := mailRuntime.Watch(ctx, changed); err != nil && ctx.Err() == nil {
			applog.Component("mail").Warn("not watching for changes", applog.Err(err))
		}
	}()
	// The agent screen: one display for the computer with a monitor for each
	// agent (Linux, wherever Xvnc is installed). Desktop apps open on an agent's monitor, and so
	// does its browser window.
	// The screen and the agent browser run in keepers that outlive this daemon:
	// it lets go of them when it stops and the next one takes them back, so a
	// restart or an update keeps what agents left open for the person.
	displayRoot, err := vdisplay.StableRoot(authManager.StorageDir())
	if err != nil {
		displayLogger.Warn("no lasting directory for the agent screen", applog.Err(err))
		displayRoot = ""
	}
	displayService := vdisplay.NewService(displayRoot)
	defer displayService.Detach()
	displayService.Adopt()
	srv.SetDisplays(displayService)
	srv.SetScreenLoopbackOnly(cfg.loopbackOnly)
	controlHandler.displays = displayService
	startup.mark("computers_mail_display")
	browserManager, err := browser.New(filepath.Join(authManager.StorageDir(), "browsers"), browser.NewBackend(agentUse.PrepareAgentBrowser, displayService), displayService)
	if err != nil {
		return fmt.Errorf("initialize Browser: %w", err)
	}
	defer browserManager.Detach()
	go browserManager.AdoptHost(ctx)
	// Where the computer has the virtual screen, agents' windows are always in
	// the agent browser on it, with the same extension and the same tools as
	// the person's Chrome.
	agentUse.SetVirtualScreen(func() (bool, string) {
		if !browserManager.VirtualScreen() {
			return false, ""
		}
		if c := browserManager.Capability(ctx); !c.Available {
			return true, c.Reason
		}
		return true, ""
	})
	agentUse.Bridge().Agent = &agentuse.AgentBrowser{
		On:     browserManager.VirtualScreen,
		Ensure: browserManager.EnsureHost,
		Monitor: func(ctx context.Context, name string) (agentuse.WindowBounds, error) {
			r, err := displayService.Monitor(ctx, name)
			if err != nil {
				return agentuse.WindowBounds{}, err
			}
			return agentuse.WindowBounds{Left: r.Min.X, Top: r.Min.Y, Width: r.Dx(), Height: r.Dy()}, nil
		},
		Opened: browserManager.Opened,
		Closed: browserManager.Closed,
	}
	browserManager.SetWindowCloser(agentUse.Bridge().CloseWindow)
	// A page an agent left for the person, or one the person holds, stays open
	// when the agent's tools let go of it and when its Worker ends (vdisplay's
	// HandOff): the extension keeps the window.
	browserManager.SetWindowKeeper(agentUse.Bridge().KeepWindow)
	displayService.SetKeep(browserManager.Keep)
	// The person used a page a live Worker left for them and left it alone: the Worker looks and carries on.
	displayService.SetPersonDone(controlHandler.personDoneWithPage)
	// A person's view of an agent's display lays it out in the view's shape:
	// the extension makes the window fill the monitor.
	displayService.SetReflower(windowReflower{bridge: agentUse.Bridge(), browser: browserManager})
	var pageHost atomic.Pointer[func(key, host string)]
	agentUse.Bridge().PageHost = func(key, host string) {
		if worker := browserManager.WorkerOf(key); worker != "" {
			displayService.PageHost(worker, host)
		}
		if also := pageHost.Load(); also != nil {
			(*also)(key, host)
		}
	}
	agentUse.Bridge().Pointed = func(key, act string, x, y float64) {
		if worker := browserManager.WorkerOf(key); worker != "" {
			srv.AgentPointed(worker, act, x, y)
		}
	}
	agentUse.Bridge().Field = func(key string, on bool) {
		if worker := browserManager.WorkerOf(key); worker != "" {
			srv.AgentField(worker, on)
		}
	}
	srv.SetBrowser(browserManager)
	// What the screen, the displays, Chrome and the phone call a Worker
	// when another one is refused: a Worker another computer's Brain started
	// here says whose it is.
	workerName := func(id string) string {
		if id != "" && id == brainService.CurrentHostSessionID() {
			return "Brain"
		}
		worker := w.GetWorker(id)
		if worker == nil {
			return ""
		}
		if worker.LentTo != "" {
			return worker.Name + ", for " + worker.LentTo + "'s Brain"
		}
		return worker.Name
	}
	displayService.SetNames(workerName)
	// A display (and the browser window on it) Mewla closes because another
	// agent needed it is told to the person; one nobody used for an hour goes
	// into the Work's record only.
	screenClosed := windowClosed{forget: browserManager.Forget, record: brainService.RecordWindowClosed, notify: pusher.NotifyWorkerNote, logger: displayLogger}.tell
	displayService.SetIdleClose(displayIdleClose(), screenClosed)
	// When every display is taken, one whose Worker's turn ended may be given to another agent.
	displayService.SetResting(controlHandler.turnOver)
	displayService.SetEvictable(func(id string) bool { return controlHandler.workerOpen(id) && !controlHandler.liveWorker(id) })
	screenService := screen.NewPlatformService(authManager.StorageDir(), displayService)
	quietScreen.Store(screenService)
	// On a Mac, agents' browser windows open on the agent display, in the
	// person's Chrome; they are Screen's agent displays there: listed under
	// their Workers as soon as they open, viewed, held and stopped as Linux's
	// monitors are, through the same /display contract.
	agentWindows := screenService.AgentWindows()
	// An agent pinned its page's size: its window takes it, and the person's views show that page whole (on the
	// Linux agent screen, vdisplay's Pin; on a Mac's agent display, AgentWindows.Pin while a view is open).
	var pinMac atomic.Pointer[func(key string, width, height int) error]
	agentUse.Bridge().Pin = func(key string, width, height int) error {
		if worker := browserManager.WorkerOf(key); worker != "" {
			return displayService.Pin(worker, width, height)
		}
		if pin := pinMac.Load(); pin != nil {
			return (*pin)(key, width, height)
		}
		return nil
	}
	// A Worker's window goes with its session, not with its last answer.
	if agentWindows != nil {
		bindAgentScreenLifetime(controlHandler, browserManager, displayService, agentWindows)
		agentWindows.SetNames(workerName)
		agentWindows.SetCloser(agentUse.Bridge().CloseWindow)
		// The person's clicks and keys reach the window's page through the
		// extension's debugger: Chrome does not take the window server's
		// events into a window behind others.
		agentWindows.SetPageInput(func(key string, in screen.PageInput) error {
			return agentUse.Bridge().PageInput(key, agentuse.PageInput{Method: in.Method, Params: in.Params})
		})
		// What the extension cannot deliver is said in Screen, not dropped.
		agentUse.Bridge().SetInputProblem(agentWindows.InputProblem)
		// Taking over an agent's window from a phone lays it out for the
		// phone, as on Linux: the extension makes it the phone's shape and zoom.
		agentWindows.SetReflow(func(key string, content image.Rectangle, zoom float64) (image.Rectangle, string, error) {
			return reflowPage(agentUse.Bridge(), key, content, zoom)
		})
		// A page left for the person (browser_leave_for_person) outlives its agent's tools and its Worker, as on
		// Linux; the person may bring it onto the Mac's own screen, and their use of it (or putting it back) wakes the Worker.
		agentWindows.SetKeep(agentUse.Bridge().KeepWindow)
		agentWindows.SetPersonDone(controlHandler.personDoneWithPage)
		agentWindows.SetFront(func(key string, content image.Rectangle) (image.Rectangle, string, error) {
			got, err := agentUse.Bridge().Front(key, agentuse.WindowBounds{Left: content.Min.X, Top: content.Min.Y, Width: content.Dx(), Height: content.Dy()})
			if err != nil {
				return image.Rectangle{}, "", err
			}
			c := got.Content
			return image.Rect(c.Left, c.Top, c.Left+c.Width, c.Top+c.Height), got.Host, nil
		})
		agentWindows.SetPinAside(agentUse.Bridge().PinAside)
		agentWindows.SetResting(controlHandler.turnOver)
		browserManager.SetHandOff(agentWindows.HandOff)
		pin := agentWindows.Pin
		pinMac.Store(&pin)
		hear := agentWindows.PageHost
		pageHost.Store(&hear)
		agentWindows.SetIdleClose(vdisplay.IdleClose, screenClosed)
		defer agentWindows.Close()
		srv.SetDisplays(agentWindows)
		// The agent display puts back on the person's screen what lands on it and is not an agent's; the agents'
		// browser windows it leaves where they are.
		screenService.GuardAgentWindows(agentWindows)
		controlHandler.agentWindows = agentWindows
	} else {
		bindAgentScreenLifetime(controlHandler, browserManager, displayService)
	}
	// The small pictures of agents' screens a chat shows, from the displays just installed.
	var agentScreens stills.Screens = displayService
	if agentWindows != nil {
		agentScreens = agentWindows
	}
	agentStills := stills.New(filepath.Join(authManager.StorageDir(), "screen-pictures"), agentScreens)
	agentStills.SetWorks(func(worker string) string {
		if works := brainService.SessionWorks([]string{worker}); len(works) > 0 {
			return works[0].WorkID
		}
		return ""
	})
	// A page its agent is done with has its last picture taken for the phone, and is the open view's to lay out.
	rested := displayService.Rested
	if agentWindows != nil {
		rested = agentWindows.Rested
	}
	agentStills.SetEnded(controlHandler.turnOver, rested)
	defer agentStills.Close()
	srv.SetStills(agentStills)
	controlHandler.stills = agentStills
	// A Work whose Worker left a page or app open on its display is not closed by the judge (and its Session with it).
	brainService.SetOpenScreens(func(id string) bool {
		return displayService.InUse(id) || (agentWindows != nil && agentWindows.InUse(id))
	})
	go screenService.Run(ctx)
	if daemonSupervised() {
		// Exiting with an error makes launchd or systemd start Mewla again,
		// the only way some operating-system permissions take effect.
		screenService.SetRestart(func() { restartDaemon(errDaemonRestart) })
	}
	srv.SetScreen(screenService)
	controlHandler.screen = screenService
	// The permission card: a grant of this computer Brain or a Worker needs and the person has not given.
	grantManager := grants.New(
		grantBackend{screen: screenService, agentUse: agentUse},
		grantCards{Store: brainStore, Service: brainService},
		grantRestarter{
			quiet:    func() bool { return quietNow().What == "" },
			inPlace:  func() error { return inPlaceRestart(controlHandler.restarter) },
			screen:   screenService,
			supervis: daemonSupervised,
		})
	if runtime.GOOS == "darwin" {
		grantManager.Where = "this Mac"
	}
	grantsManager.Store(grantManager)
	srv.SetGrantRequests(grantManager)
	go grantManager.Run(ctx)
	// Agents use the screen through the daemon, which holds the permissions;
	// a person viewing it always comes first.
	screenService.SetAgentGate(agentUse.Enabled)
	screenService.SetWorkerNames(workerName)
	agentUse.SetWorkerNames(workerName)
	agentUse.SetComputer(agentuse.ComputerHooks{
		Status: func() agentuse.ComputerStatus { return computerStatus(ctx, screenService) },
		OpenSettings: func(permission string) error {
			return screenService.OpenAgentSettings(ctx, permission)
		},
		Stop:    screenService.StopAgent,
		Follow:  grantManager.Follow,
		Restart: grantManager.RestartNow,
	})
	if runtime.GOOS == "darwin" {
		// Add extension: Mewla adds it on this screen itself, where it may.
		agentUse.SetExtensionAdder(func(ctx context.Context, dir string, connected func() bool) error {
			return screenService.LoadUnpackedInChrome(ctx, dir, connected)
		}, func() bool { return agentUse.Enabled() && accessibilityGranted(computerStatus(ctx, screenService)) })
	}
	if hold, release, ok := screenService.AgentDisplay(); ok {
		// The browser's agent windows open on the agent display too, off the
		// person's screen; a Worker's is listed in Screen while it is open.
		hooks := agentuse.AgentDisplayHooks{
			Hold: func(key string) (agentuse.WindowBounds, error) {
				bounds, err := hold(key)
				return agentuse.WindowBounds{Left: bounds.Min.X, Top: bounds.Min.Y, Width: bounds.Dx(), Height: bounds.Dy()}, err
			},
			Release: release,
			// A Mac's agent display is kept by a helper while Mewla restarts: the windows on it stay for the next
			// daemon. This one leaves it to the helper on its way out.
			Survives: screenService.AgentDisplaySurvives,
		}
		defer screenService.DetachAgentDisplay()
		if agentWindows != nil {
			hooks.Opened = func(key, worker string, cell agentuse.WindowBounds) {
				agentWindows.Opened(key, worker, image.Rect(cell.Left, cell.Top, cell.Left+cell.Width, cell.Top+cell.Height))
			}
			hooks.Closed = agentWindows.Closed
		}
		agentUse.SetAgentDisplay(hooks)
	}
	// The bridge served before its hooks were set: a person's Chrome that kept windows for this daemon is answered now.
	agentUse.Bridge().Wired()
	controlHandler.agentUse = agentUse
	controlHandler.phone = phone.NewAgent(phoneManager, phone.NewAudit(authManager.StorageDir()))
	// The person's iPhone, through iPhone Mirroring on this Mac: it rides the
	// screen's own gates, claim and agent display.
	iphoneDriver := newMirrorDriver(screenService)
	iphoneDevice := iphone.New(iphoneDriver, iphone.Options{Notify: func(worker, name, reason string) {
		screen.Notify("Mewla", handoffText(reason))
		_ = pusher.NotifyWorker(push.KindWorkerBlocked, push.WorkerNotice{WorkerID: worker, Window: name, Summary: handoffText(reason)})
	}})
	controlHandler.iphone = phone.NewDeviceAgent(iphoneDevice, phone.NewAuditFile(authManager.StorageDir(), iphone.AuditFile), iphone.Profile)
	agentUse.SetIPhone(agentuse.IPhoneHooks{
		Status: func() agentuse.IPhoneStatus {
			return iphoneStatus(ctx, iphoneDriver, iphoneDevice, func() agentuse.ComputerStatus { return computerStatus(ctx, screenService) })
		},
		Stop:        iphoneDevice.Stop,
		Release:     iphoneDevice.Release,
		HandoffDone: iphoneDevice.HandoffDone,
		Picture:     iphoneDevice.Picture,
	})
	// The person's Stop for a Worker in Screen stops it on the iPhone too.
	screenService.SetStopHook(iphoneDevice.StopWorker)
	// A Worker that finishes or is closed gives the phone's screen back at once.
	phoneManager.SetAlive(controlHandler.liveWorker)
	// The same for the screen: a Worker that ends gives back its control and
	// the apps it left on the agent display.
	screenService.SetWorkerAlive(controlHandler.liveWorker)
	screenService.SetWorkerTurnActive(w.WorkerTurnActive)
	// What a Worker's model takes in live picks its computer use: the screenshot loop, or the screen's live
	// feed for a model that takes the screen as a stream. Read off the model it was launched with; no setting.
	screenService.SetWorkerLiveInput(func(worker string) modelfacts.LiveInput {
		info := w.GetWorker(worker)
		if info == nil {
			return modelfacts.LiveInput{Screen: modelfacts.ScreenFrames}
		}
		return modelfacts.LiveInputOf(work.InferWorkerProvider(info.Command), work.LaunchModelFlag(info.Command))
	})
	// Screen in Quick Chat (a Mac, Settings → Labs): Quick Chat reads the window the person opened it over, and
	// Brain's Host gets the person's screen, where it acts in the apps they see (never moved to the agent display).
	if runtime.GOOS == "darwin" {
		quick := newQuickScreen(authManager.StorageDir(), screenService, brainService.CurrentHostSessionID)
		screenService.SetOnScreen(quick.onScreen)
		// Brain's Host is no delegated Worker: it stays alive on the screen while it is the Host.
		screenService.SetWorkerAlive(func(worker string) bool { return quick.onScreen(worker) || controlHandler.liveWorker(worker) })
		controlHandler.quickScreen = quick
		// The Host has the screen when the switch is on and this Mac's grants are there, as of its launch. Either
		// may change later (the switch first, the grants after the person gives them): the Host then starts again
		// in its conversation at a quiet moment.
		var hostHasScreen atomic.Bool
		// The grants as this process holds them (no child process, and steady while the display sleeps or the
		// Mac locks, unlike the screen's state): a grant given later counts once macOS applies it here.
		hostScreen := func() bool {
			grants := screen.ProcessPermissions()
			return quick.Enabled() && agentUse.Enabled() && grants["screen_recording"] && grants["accessibility"]
		}
		brainService.SetHostTools(func(command string) string {
			has := hostScreen()
			hostHasScreen.Store(has)
			if !has {
				return command
			}
			return work.WithAgentTools(command, watcher.ExecutablePath(), authManager.StorageDir(), work.AgentTools{Computer: true})
		})
		follow := func() {
			if want := hostScreen(); want != hostHasScreen.Load() {
				brainService.RelaunchHostWhenQuiet(fmt.Sprintf("Screen in Quick Chat: the Host's screen goes %s", map[bool]string{true: "on", false: "off"}[want]))
			}
		}
		quick.changed = func(bool) { follow() }
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-time.After(15 * time.Second):
					follow()
				}
			}
		}()
		srv.SetQuickScreen(quick)
		// A run of Brain's on the screen ends with its turn; the apps hear of each change at once.
		quick.turn = func() bool {
			turn, err := brainService.CurrentHostForegroundTurn()
			return err == nil && turn != nil
		}
		quick.notify = srv.QuickScreenChanged
		go quick.run()
	}
	controlHandler.browsers = browserManager
	srv.SetConnections(connectionManager)
	controlHandler.connections = connectionManager
	if maker, err := startComics(ctx, authManager, brainService, brainStore, brainRoot, connectionManager); err != nil {
		logger.Error("comics did not start", applog.Err(err))
	} else {
		maker.switched = func(on bool) {
			if on && hostLacksHook(w.GetWorker(brainService.CurrentHostSessionID())) {
				brainService.RelaunchHostWhenQuiet("Comics went on, and this Claude started before it could be told")
			}
		}
		srv.SetComics(maker)
		controlHandler.comics = maker
	}
	// With no Brain host (MEWLA_BRAIN_HOST_EXECUTOR=none) nothing decides posts.
	if !brain.HostOff() {
		go runFriendsAuto(ctx, authManager, brainService, brainStore, brainRoot, pusher, connectionManager)
	}
	// A plugin whose service refuses to renew its sign-in says so in Chat.
	connectionManager.SetSignInLost(func(n connections.SignInLost) {
		brainService.NotePluginSignInLost(n.AccountID, n.At, n.Title, n.Body)
	})
	// The agents' browser losing the person's sign-ins says so in Chat too.
	browserManager.SetSignInsLost(brainService.NoteAgentBrowserSignInsLost)
	srv.SetModelProfiles(profileOwner)
	// Native-settings reads and writes follow the thread Codex announced for the
	// Session, not one chosen by folder among the app-server's loaded threads.
	hubThread := hubConversation(eventHub)
	profileOwner.SetNativeThreadSource(hubThread)
	srv.SetCodexThreadSource(hubThread)
	controlHandler.threadRuntimeSet = func(sessionID string, choice modelprofiles.ThreadRuntimeChoice) (modelprofiles.WireSessionSnapshot, modelprofiles.PersistResult, error) {
		snapshot, persist, err := srv.SetThreadRuntime(sessionID, choice)
		return snapshot, persist, err
	}
	calendarRunner := &calendar.WorkRunner{Store: workStore, Launcher: launcher, Watcher: w, Brain: brainService, RoutingPath: brainStore.RoutingGuidePath()}
	calendarStore.RefuseActionChoice(calendarRunner.CheckActionChoice)
	calendarScheduler := calendar.NewScheduler(calendarStore, calendarRunner)
	controlHandler.calendarScheduler = calendarScheduler
	calendarScheduler.Alert(func(item calendar.Item, alertAt time.Time) error {
		err := pusher.NotifyCalendarAlert(push.CalendarAlert{
			ID: item.ID, Kind: string(item.Kind), Title: item.Title, Notes: item.Notes,
			At: item.NextAt, AlertAt: alertAt, Now: time.Now(),
		})
		if errors.Is(err, push.ErrNoRegistration) {
			return calendar.ErrNoAlertTarget
		}
		return err
	})
	brainStore.OnHostReply(func(reply brain.HostReply) {
		usageHostReply(reply)
		brainService.ReactionsAnswered(reply.Failure != nil)
		if reply.Person && reply.Failure != nil {
			calendarStore.PassingFailed(reply.Message)
		}
	})
	srv.SetCalendar(calendarStore, calendarScheduler)
	if triggerEngine != nil {
		srv.SetTriggers(triggerEngine)
		srv.SetTriggerDelete(func(id string) error {
			_, _, err := controlHandler.deleteTrigger(id)
			return err
		})
	}
	controlServer := &control.Server{
		Path:    controlPath,
		Handler: controlHandler,
	}
	var watchCollector *watch.Collector
	if brain.HostOff() {
		// Watch asks an agent for each brief; a copy with no Brain host has none to ask.
		logger.Info("Watch is off: MEWLA_BRAIN_HOST_EXECUTOR is none")
	} else if watchStore, watchErr := watch.OpenStore(filepath.Join(stateDir, "watch")); watchErr != nil {
		logger.Warn("Watch unavailable", applog.Err(watchErr))
	} else {
		watchCollector = watch.NewCollector(watch.Options{
			Store:      watchStore,
			Home:       home,
			Works:      brainStore,
			Admissions: brainStore.FSM(),
			Sessions:   w,
			External:   connectionManager,
			Brain:      brainService,
			Push:       pusher.BrainNotifier(push.KindWatchUrgent),
			Thread: func() string {
				thread, _ := brainService.ChatThreadID()
				return thread
			},
			Executor:    brainService.HostExecutorID,
			RoutingPath: brainStore.RoutingGuidePath(),
			Calendar:    calendarStore,
		})
		calendarScheduler.Own(calendar.OwnerWatchBrief, calendar.OwnerDuty{Window: watch.BriefCatchUp, Fire: watchCollector.BriefDue})
		controlHandler.watch = watchCollector
		srv.SetWatch(watchCollector)
		brainService.SetWatchJudgeDay(watchCollector.JudgeDay)
		watchCollector.SetPresence(func(workerID string) watch.Presence {
			presence := srv.NotificationPresence(workerID)
			return watch.Presence{Foreground: presence.Foreground, ForegroundKnown: presence.ForegroundKnown, Connected: presence.Connected, Viewing: presence.Viewing}
		})
		pusher.SetObserver(watchCollector)
		agentEvents.passing = func(message string) string { return calendarStore.Passing(watchCollector.Zone(), message) }
		srv.SetNotificationRecorder(watchCollector)
		srv.SetDeviceHook(func(timeZone, locale string) {
			watchCollector.SetDevice(watch.Device{TimeZone: timeZone, Locale: locale})
		})
	}
	names := &friends.Local{StateDir: stateDir, Auth: authManager}
	theFeed := startFeed(ctx, stateDir, func() *friends.Scrubber { return names.Scrubber("") }, brainService, brainStore, brainRoot, calendarStore, watchCollector.Zone, srv.FeedChanged)
	srv.SetFeed(theFeed)
	controlHandler.feed = &theFeed
	calendarScheduler.FeedWaits(theFeed.Waits)
	srv.SetPersonHook(theFeed.Here)
	runtimeOwners := []runtimeOwner{
		{
			name: "Brain lifecycle scheduler",
			run: func(ctx context.Context) error {
				// Restored leases may already be overdue. Complete discovery and
				// provider projection before evaluating their first expiry sweep.
				if err := w.WaitForSnapshot(ctx); err != nil {
					return err
				}
				brainService.RunLifecycleScheduler(ctx)
				return nil
			},
		},
		{
			name: "Brain undecided results",
			run: func(ctx context.Context) error {
				if err := w.WaitForSnapshot(ctx); err != nil {
					return err
				}
				brainService.RunUndecidedNudge(ctx)
				return nil
			},
		},
		{
			name: "Brain host self-heal",
			run: func(ctx context.Context) error {
				if err := w.WaitForSnapshot(ctx); err != nil {
					return err
				}
				// A Claude started by a Mewla of before is told and checked once it
				// has started again.
				if hostLacksHook(w.GetWorker(brainService.CurrentHostSessionID())) {
					brainService.RelaunchHostWhenQuiet("this Claude started before Mewla could check what it asks")
				}
				brainService.RunHostSelfHeal(ctx)
				return nil
			},
		},
		{
			name: "Brain transcript capture",
			run: func(ctx context.Context) error {
				brainService.RunHostTranscriptCapture(ctx)
				return nil
			},
		},
		{
			name: "Work progress judge",
			run: func(ctx context.Context) error {
				brainService.RunProgressJudge(ctx)
				return nil
			},
		},
		{
			name: "Work kind judge",
			run: func(ctx context.Context) error {
				brainService.RunKindJudge(ctx)
				return nil
			},
		},
		{
			name: "Work wait ends",
			run: func(ctx context.Context) error {
				if err := w.WaitForSnapshot(ctx); err != nil {
					return err
				}
				brainService.RunWaitEnds(ctx)
				return nil
			},
		},
		{
			name: "Computers",
			run: func(ctx context.Context) error {
				computerManager.Run(ctx)
				return nil
			},
		},
		{
			name: "watcher",
			run:  w.Run,
		},
		{
			name: "stats collector",
			run: func(ctx context.Context) error {
				sc.Start(ctx)
				return nil
			},
		},
		{
			name: "provider notifications",
			run: func(ctx context.Context) error {
				return w.RunProviderNotices(ctx, pusher.NotifyProvider)
			},
		},
		{
			name: "calendar scheduler",
			run: func(ctx context.Context) error {
				calendarScheduler.Run(ctx)
				return nil
			},
		},
		{
			name: "control server",
			run:  controlServer.Run,
		},
	}
	if watchCollector != nil {
		runtimeOwners = append(runtimeOwners, runtimeOwner{name: "Watch", run: watchCollector.Run})
	}
	if triggerEngine != nil {
		runtimeOwners = append(runtimeOwners, runtimeOwner{name: "triggers", run: func(ctx context.Context) error {
			triggerEngine.Run(ctx)
			return nil
		}})
	}

	linkConfig, linkConfigPath, linkEnabled, err := loadOptionalLinkConfig(
		authManager.StorageDir(),
		cfg.linkConfigPath,
	)
	if err != nil {
		return err
	}
	var relayDomains []string
	if linkEnabled {
		relayDomains = link.RelayDomains(linkConfig)
	}
	transportIdentity, identityErr := link.LoadOrCreateTransportIdentity(
		authManager.StorageDir(),
		relayDomains,
	)
	if identityErr != nil {
		return fmt.Errorf("initialize transport identity: %w", identityErr)
	}
	srv.SetTLSConfig(transportIdentity.ServerTLSConfig())
	srv.SetTransportPin(transportIdentity.SPKISHA256)
	if linkEnabled {
		linkConfig.StateObserver = func(state link.ConnectorState) {
			switch {
			case state.Phase == "connected":
				relayLogger.Info("Mewla Relay connected",
					slog.String("relay", state.Relay),
					slog.Duration("rtt", state.MeasuredRTT.Round(time.Millisecond)),
				)
			case state.Phase == "offline" && state.LastError != "":
				relayLogger.Warn("Mewla Relay offline, check relay reachability, connector credentials and route ownership",
					applog.Err(errors.New(state.LastError)),
				)
			}
		}
		connector, connectorErr := link.NewConnector(
			linkConfig,
			authManager,
			transportIdentity,
			srv.Handler(),
		)
		if connectorErr != nil {
			return fmt.Errorf("initialize Mewla Relay connector: %w", connectorErr)
		}
		runtimeOwners = append(runtimeOwners, runtimeOwner{
			name: "Mewla Relay connector",
			run:  connector.Run,
		})
		fmt.Fprintf(
			stderr,
			"Mewla Relay configured from %s; connecting outbound.\n",
			linkConfigPath,
		)
	}

	runtimeOwners = append(runtimeOwners, runtimeOwner{
		name: "remote access",
		run: (&remote.Runtime{
			StateDir:    authManager.StorageDir(),
			Auth:        authManager,
			Identity:    transportIdentity,
			Handler:     srv.Handler(),
			AddressBook: book,
			OnStatus:    func(remote.Status) { srv.NotifyComputers() },
		}).Run,
	})

	startup.mark("rest")
	runtimeOwners = append(runtimeOwners,
		runtimeOwner{
			name: "HTTP server",
			run: func(ctx context.Context) error {
				return srv.RunWithReady(ctx, cfg.addr, func() {
					startup.mark("runtime")
					// How long phones waited for this process: on every restart they are without it from the old one's
					// end until here.
					logger.Info("listening", slog.Duration("after", time.Since(daemonStartup.Started).Round(10*time.Millisecond)), slog.String("stages", startup.String()))
					paired, err := printFirstDevicePairing(stderr, authManager, book, cfg.stateDir, stderrIsPersonsTerminal())
					if err != nil {
						logger.Error("could not create the first-device pairing link", applog.Err(err))
					}
					entries, listErr := book.List()
					if listErr != nil {
						logger.Warn("could not read this computer's addresses", applog.Err(listErr))
					}
					printStartupInfo(stderr, cfg.addr, cfg.stateDir, authManager.StorageDir(), linkEnabled, entries, paired)
					if remoteFirstPairingWanted(authManager, stderrIsPersonsTerminal()) {
						go showRemoteFirstPairing(stderr, cfg.stateDir, func() error {
							return runPair(pairConfig{stateDir: cfg.stateDir}, stderr)
						})
					}
				})
			},
		},
	)
	runErr := runJoinedRuntime(ctx, runtimeOwners)
	// An app's own daemon (MEWLA_EXIT_WITH_PARENT) leaves no session host behind.
	stopSessionHostWithParent(stateDir)
	if runErr != nil {
		return runErr
	}
	if errors.Is(context.Cause(ctx), errDaemonRestart) {
		return errDaemonRestart
	}
	var handover *updateHandover
	if errors.As(context.Cause(ctx), &handover) {
		return handover
	}
	var reexec *daemonReexec
	if errors.As(context.Cause(ctx), &reexec) {
		return reexec
	}
	return nil
}

// devWebUIDirEnv is set by mewla-dev (cmd/mewla-dev webUIDirEnv): serve the
// web UI from that directory. Release builds ignore it.
const devWebUIDirEnv = "MEWLA_DEV_WEB_UI_DIR"

// errDaemonRestart ends the daemon with a failure so its service manager
// starts it again.
var errDaemonRestart = errors.New("restarting Mewla to apply settings")

// daemonSupervised reports whether launchd (mewla boot) or a systemd unit
// restarts this daemon after it exits with an error.
// logStopSignal records which signal stops the daemon, so an unexpected
// stop can be traced from the log.
func logStopSignal(ctx context.Context) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		defer signal.Stop(signals)
		select {
		case received := <-signals:
			logger.Info("stopping", slog.String("signal", fmt.Sprint(received)))
		case <-ctx.Done():
		}
	}()
}

// stderrIsPersonsTerminal reports whether daemon output reaches a person
// rather than a service log file, where a pairing code would persist.
func stderrIsPersonsTerminal() bool {
	return !daemonSupervised() && term.IsTerminal(int(os.Stderr.Fd()))
}

// restrictLogOutputs makes a regular file behind stdout or stderr private.
// launchd creates its StandardErrorPath 0644; daemon logs name devices,
// addresses and sessions, so other local users must not read them.
func restrictLogOutputs() {
	for _, file := range []*os.File{os.Stdout, os.Stderr} {
		if info, err := file.Stat(); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o077 != 0 {
			_ = file.Chmod(0o600)
		}
	}
}

func daemonSupervised() bool {
	return mewlaLaunchdJob() || os.Getenv("INVOCATION_ID") != ""
}

// lifecycleLockRetry is how long a daemon under Mewla for Mac's host tries for
// the lifecycle lock before it says another daemon owns the state. The CLI
// that waits for a restart probes that lock by taking it for a moment
// (restartInPlace), so the new image of a daemon restarting in place can meet
// the probe; under launchd that would cost a restart's throttle. Anywhere
// else a daemon answers at once.
func lifecycleLockRetry() time.Duration {
	if os.Getenv(stopWithHostEnv) != "" {
		return time.Second
	}
	return 0
}

// tryLifecycleLock takes stateDir's lifecycle lock, trying again for up to
// retry while another process holds it.
func tryLifecycleLock(stateDir string, retry time.Duration, sleep func(time.Duration)) (*control.LifecycleLock, bool, error) {
	const every = 100 * time.Millisecond
	for waited := time.Duration(0); ; waited += every {
		lock, acquired, err := control.TryAcquireLifecycleLock(stateDir)
		if err != nil || acquired || waited >= retry {
			return lock, acquired, err
		}
		sleep(every)
	}
}

func acquireDaemonAuthOwner(
	stateDir string,
) (*control.LifecycleLock, *auth.Manager, error) {
	resolvedStateDir, err := auth.ResolveStorageDir(stateDir)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve auth storage directory: %w", err)
	}
	lifecycleLock, acquired, err := tryLifecycleLock(resolvedStateDir, lifecycleLockRetry(), time.Sleep)
	if err != nil {
		return nil, nil, fmt.Errorf("acquire daemon lifecycle owner: %w", err)
	}
	if !acquired {
		return nil, nil, errDaemonOwned
	}
	authManager, err := auth.NewManager(resolvedStateDir)
	if err != nil {
		_ = lifecycleLock.Close()
		return nil, nil, fmt.Errorf("initialize auth manager: %w", err)
	}
	return lifecycleLock, authManager, nil
}

type runtimeOwner struct {
	name string
	run  func(context.Context) error
}

type runtimeResult struct {
	name string
	err  error
	at   time.Time
}

func runJoinedRuntime(parent context.Context, owners []runtimeOwner) error {
	if len(owners) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	results := make(chan runtimeResult, len(owners))
	var running sync.WaitGroup
	for _, owner := range owners {
		owner := owner
		running.Add(1)
		go func() {
			defer running.Done()
			err := owner.run(ctx)
			results <- runtimeResult{name: owner.name, err: err, at: time.Now()}
		}()
	}

	first := <-results
	cancel()
	cancelled := time.Now()
	running.Wait()
	close(results)

	all := make([]runtimeResult, 0, len(owners))
	all = append(all, first)
	for result := range results {
		all = append(all, result)
	}
	logRuntimeStop(cancelled, all)
	for _, result := range all {
		if result.err == nil ||
			errors.Is(result.err, context.Canceled) ||
			errors.Is(result.err, http.ErrServerClosed) {
			continue
		}
		return fmt.Errorf("%s error: %w", result.name, result.err)
	}
	return nil
}

// logRuntimeStop says how long each runtime owner took to stop once the
// runtime ended, slowest first: phones are without the daemon from then until
// the next process listens, so a slow stop is time they wait.
func logRuntimeStop(cancelled time.Time, results []runtimeResult) {
	sorted := append([]runtimeResult(nil), results...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].at.After(sorted[j].at) })
	parts := make([]string, 0, len(sorted))
	for _, result := range sorted {
		took := result.at.Sub(cancelled)
		if took < 0 {
			took = 0
		}
		parts = append(parts, strings.ReplaceAll(result.name, " ", "_")+"="+took.Round(10*time.Millisecond).String())
	}
	logger.Info("runtime stopped", slog.Duration("took", time.Since(cancelled).Round(10*time.Millisecond)), slog.String("owners", strings.Join(parts, " ")))
}

func runUpdateCommand(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	checkOnly := false
	fs.BoolVar(&checkOnly, "check", false, "check for an update without installing it")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mewla update [--check]")
		fmt.Fprintln(stderr, "")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if err := refuseInMacApp("updates this computer's Mewla with the app"); err != nil {
		return err
	}
	client, err := selfupdate.NewClient()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	checkCtx, cancelCheck := context.WithTimeout(ctx, time.Minute)
	candidate, err := client.Latest(checkCtx, Version)
	cancelCheck()
	if err != nil {
		return fmt.Errorf("check for update: %w", err)
	}
	if candidate == nil {
		fmt.Fprintf(os.Stdout, "Mewla %s is up to date.\n", Version)
		return nil
	}
	if checkOnly {
		fmt.Fprintf(os.Stdout, "Mewla %s is available; run: mewla update\n", candidate.Version)
		return nil
	}
	// No total time limit: a slow link takes the time it takes, and what was
	// downloaded stays, so running `mewla update` again continues it.
	if dir, err := auth.ResolveStorageDir(""); err == nil {
		// Its own folder: the running daemon may be downloading the same
		// archive into updates/ this moment.
		client.PartialDir = filepath.Join(dir, "updates", "cli")
	}
	client.Progress = downloadProgressLine(stderr)
	binary, err := client.DownloadBinary(ctx, *candidate)
	if err != nil {
		return fmt.Errorf("download update: %w", err)
	}
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate mewla executable: %w", err)
	}
	if err := selfupdate.ReplaceExecutable(executable, binary); err != nil {
		return err
	}
	if bootGOOS == "darwin" {
		// The boot daemon runs its own copy inside Mewla.app.
		if _, ok := bootLaunchdReinstallArgs(); ok {
			fmt.Fprintf(os.Stdout, "Updated Mewla %s → %s. Restarting Mewla now to apply it: Mewla.app is replaced and its background service restarts; Sessions keep running.\n", Version, candidate.Version)
			_, err := bootLaunchdApplyUpdate(executable, os.Stdout, stderr)
			return err
		}
	}
	stateDir, err := auth.ResolveStorageDir("")
	if err != nil {
		return err
	}
	return restartAfterUpdate(defaultDaemonRuntime(), stateDir, Version, candidate.Version, os.Stdout)
}

// downloadProgressLine prints how far an update download is, at most every
// ten seconds, so a long one on a slow link shows it is alive.
func downloadProgressLine(w io.Writer) func(received, total int64) {
	var last time.Time
	return func(received, total int64) {
		if received < total && time.Since(last) < 10*time.Second {
			return
		}
		last = time.Now()
		fmt.Fprintf(w, "Downloading Mewla: %d of %d MB\n", received>>20, total>>20)
	}
}

func startUpdateNotice(stderr io.Writer, stateDir string) {
	file, ok := stderr.(*os.File)
	if !ok || !startupNoticeAllowed(term.IsTerminal(int(file.Fd())), os.Getenv("TERM"), os.Getenv("CI"), false) {
		return
	}
	cachePath := filepath.Join(stateDir, "update-check.json")
	go func() {
		now := time.Now()
		if cache, fresh := selfupdate.ReadCache(cachePath, now); fresh {
			if line := selfupdate.NoticeLine(Version, cache.LatestVersion); line != "" {
				fmt.Fprintln(stderr, line)
			}
			return
		}
		client, err := selfupdate.NewClient()
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		candidate, err := client.Latest(ctx, Version)
		if err != nil {
			return
		}
		latest := ""
		if candidate != nil {
			latest = candidate.Version
		}
		if selfupdate.WriteCache(cachePath, selfupdate.Cache{CheckedAt: now, LatestVersion: latest}) != nil {
			return
		}
		if line := selfupdate.NoticeLine(Version, latest); line != "" {
			fmt.Fprintln(stderr, line)
		}
	}()
}

func startupNoticeAllowed(interactive bool, termValue, ciValue string, jsonContext bool) bool {
	return interactive && !jsonContext && !strings.EqualFold(strings.TrimSpace(termValue), "dumb") && strings.TrimSpace(ciValue) == ""
}

func runWorkerCommand(args []string, stderr io.Writer) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		printWorkerUsage(stderr)
		return flag.ErrHelp
	}
	switch args[0] {
	case "list":
		return runWorkerList(args[1:], stderr)
	case "spawn":
		return runWorkerSpawn(args[1:], stderr)
	case "send":
		return runWorkerSend(args[1:], stderr)
	case "capture":
		return runWorkerCapture(args[1:], stderr)
	case "status":
		return runWorkerStatus(args[1:], stderr)
	case "receipt":
		return runWorkerReceipt(args[1:], stderr)
	case "progress":
		return runWorkerProgress(args[1:], stderr)
	case "approvals":
		return runWorkerApprovals(args[1:], stderr)
	case "approve":
		return runWorkerApprove(args[1:], stderr)
	case "answer":
		return runWorkerAnswer(args[1:], stderr)
	case "release":
		return runWorkerRelease(args[1:], stderr)
	case "close":
		return runWorkerClose(args[1:], stderr)
	default:
		return fmt.Errorf("unknown worker command: %s", args[0])
	}
}

func runBrainCommand(args []string, stderr io.Writer) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		printBrainUsage(stderr)
		return flag.ErrHelp
	}
	switch args[0] {
	case "workspace":
		return runBrainWorkspace(args[1:], stderr)
	case "context":
		return runBrainContext(args[1:], stderr)
	case "playbooks":
		return runBrainPlaybooks(args[1:], stderr)
	case "gc":
		return runBrainGC(args[1:], stderr)
	case "claim-echo":
		return runBrainClaimEcho(args[1:], stderr)
	case "backfill-head":
		return runBrainBackfillHead(args[1:], os.Stdout, stderr)
	case "work":
		return runBrainWork(args[1:], stderr)
	case "executors":
		return runBrainExecutors(args[1:], stderr)
	case "use":
		return runBrainUse(args[1:], stderr)
	case "thing":
		return runBrainThing(args[1:], stderr)
	case "live-text":
		return runBrainLiveText(args[1:], stderr)
	default:
		return fmt.Errorf("unknown brain command: %s", args[0])
	}
}

func runCalendarCommand(args []string, stderr io.Writer) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		fmt.Fprintln(stderr, "Usage: mewla calendar <list|get|create|update|cancel|run|snooze|done> [flags]")
		return flag.ErrHelp
	}
	switch args[0] {
	case "list":
		return runCalendarSimple("calendar_list", args[1:], stderr)
	case "get":
		return runCalendarID("calendar_get", args[1:], stderr, false)
	case "cancel":
		return runCalendarID("calendar_cancel", args[1:], stderr, true)
	case "run":
		return runCalendarID("calendar_run", args[1:], stderr, false)
	case "done":
		return runCalendarID("calendar_done", args[1:], stderr, false)
	case "snooze":
		return runCalendarSnooze(args[1:], stderr)
	case "create":
		return runCalendarWrite(false, args[1:], stderr)
	case "update":
		return runCalendarWrite(true, args[1:], stderr)
	default:
		return fmt.Errorf("unknown calendar command: %s", args[0])
	}
}

func runCalendarSimple(requestType string, args []string, stderr io.Writer) error {
	cfg, err := parseCLIConfig("mewla calendar list", args, stderr)
	if err != nil {
		return err
	}
	resp, err := callControl(cfg, control.Request{Type: requestType})
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runCalendarID(requestType string, args []string, stderr io.Writer, withRevision bool) error {
	fs := flag.NewFlagSet("mewla calendar", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	req := control.Request{Type: requestType}
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&req.ID, "id", "", "calendar item id")
	if withRevision {
		fs.Int64Var(&req.Revision, "revision", 0, "expected revision (0 disables conflict check)")
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || strings.TrimSpace(req.ID) == "" {
		return fmt.Errorf("calendar item -id is required")
	}
	resp, err := callControl(cfg, req)
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runCalendarSnooze(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla calendar snooze", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	req := control.Request{Type: "calendar_snooze"}
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&req.ID, "id", "", "calendar item id")
	fs.IntVar(&req.Minutes, "minutes", 5, "minutes until the next alert")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || strings.TrimSpace(req.ID) == "" {
		return fmt.Errorf("calendar item -id is required")
	}
	resp, err := callControl(cfg, req)
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runCalendarWrite(update bool, args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla calendar create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	var itemJSON, title, kind, date, clock, endDate, endClock, timezone, occurrence, endOccurrence, recurrence, notes, summary, instruction, cwd, sourceThread, executor, model, reasoning string
	var revision int64
	var lead int
	var quiet bool
	var results string
	fs.StringVar(&results, "results", "", "scheduled action: feed when its results are only to be read and made of pages anybody can open, as cards in the person's feed while that is on; chat (the default) for all else, always for mail, bookings and accounts")
	fs.IntVar(&lead, "lead", -1, "minutes before an event starts or a deadline falls due that the phone alerts (default: event 10, deadline 30; a reminder alerts at its time); with -quiet, from when it is worth a word (45)")
	fs.BoolVar(&quiet, "quiet", false, "never ring: you hear of it with a message the person writes near its time, and say it in passing")
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&itemJSON, "item-json", "", "complete calendar item JSON (required for update)")
	fs.StringVar(&title, "title", "", "title")
	fs.StringVar(&kind, "kind", "", "event, reminder, deadline, or scheduled_action (requires -source-thread)")
	fs.StringVar(&date, "date", "", "local date in YYYY-MM-DD")
	fs.StringVar(&clock, "time", "", "local wall time in HH:MM")
	fs.StringVar(&endDate, "end-date", "", "event end local date in YYYY-MM-DD")
	fs.StringVar(&endClock, "end-time", "", "event end local wall time in HH:MM")
	fs.StringVar(&timezone, "timezone", "", "IANA timezone, for example Asia/Shanghai")
	fs.StringVar(&occurrence, "occurrence", "", "first or second when the local time occurs twice at DST fall-back")
	fs.StringVar(&endOccurrence, "end-occurrence", "", "first or second when the event end occurs twice at DST fall-back")
	fs.StringVar(&recurrence, "recurrence", "none", "none, daily, weekly, or weekdays")
	fs.StringVar(&notes, "notes", "", "notes")
	fs.StringVar(&summary, "summary", "", "scheduled action: one line, in the user's language, saying what it does (shown in Calendar)")
	fs.StringVar(&instruction, "instruction", "", "scheduled action instruction")
	fs.StringVar(&cwd, "cwd", "", "scheduled action working directory")
	fs.StringVar(&executor, "executor", "", "scheduled action: configured executor name (default: the Brain host executor). With none of -executor, -model and -reasoning the action runs on the \"Scheduled action\" row of routing.md, else on the Brain host executor")
	fs.StringVar(&model, "model", "", "scheduled action: model for each run (codex, claude, pi, grok, agent, agy); empty keeps the client default")
	fs.StringVar(&reasoning, "reasoning", "", "scheduled action: reasoning level for each run, one that `mewla brain executors` lists for the agent; empty keeps the client default")
	fs.StringVar(&sourceThread, "source-thread", "", "required for scheduled_action: source_thread_id for canonical Calendar result projection")
	fs.Int64Var(&revision, "revision", 0, "expected revision")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	var item calendar.Item
	if strings.TrimSpace(itemJSON) != "" {
		if err := json.Unmarshal([]byte(itemJSON), &item); err != nil {
			return fmt.Errorf("decode item-json: %w", err)
		}
	} else {
		if update {
			return fmt.Errorf("calendar update requires -item-json from calendar get and -revision")
		}
		at, err := calendar.ResolveLocalDateTime(date, clock, timezone, occurrence)
		if err != nil {
			return fmt.Errorf("resolve calendar time: %w", err)
		}
		item = calendar.Item{Title: title, Kind: calendar.Kind(kind), Timezone: timezone, Recurrence: calendar.Recurrence(recurrence), Notes: notes, Summary: summary, ActionInstruction: instruction, ActionCwd: cwd, SourceThreadID: sourceThread}
		switch item.Kind {
		case calendar.KindEvent:
			item.StartAt = &at
			end, err := calendar.ResolveLocalDateTime(endDate, endClock, timezone, endOccurrence)
			if err != nil {
				return fmt.Errorf("resolve event end: %w", err)
			}
			item.EndAt = &end
		case calendar.KindReminder:
			item.NotifyAt = &at
		default:
			item.DueAt = &at
		}
	}
	if lead >= 0 {
		item.AlertLeadMinutes = &lead
	}
	// A flag that was typed wins over the same field of -item-json, which is
	// how an update changes the choice.
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "quiet":
			item.Quiet = quiet
		case "executor":
			item.ActionExecutor = executor
		case "model":
			item.ActionModel = model
		case "reasoning":
			item.ActionReasoning = reasoning
		case "results":
			item.Results = results
		}
	})
	if item.Kind == calendar.KindScheduledAction && strings.TrimSpace(item.SourceThreadID) == "" {
		return fmt.Errorf("scheduled_action requires -source-thread (source_thread_id)")
	}
	typeName := "calendar_create"
	if update {
		typeName = "calendar_update"
	}
	resp, err := callControl(cfg, control.Request{Type: typeName, CalendarItem: &item, Revision: revision})
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

// isHelpArg is a request for a command group's usage: what the flag package
// takes as one (-h, -help, --help), or the word help.
func isHelpArg(value string) bool {
	return value == "-h" || value == "-help" || value == "--help" || value == "help"
}

func printWorkerUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: mewla worker <list|spawn|send|answer|approvals|approve|capture|status|receipt|progress|release|close> [flags]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Subcommands:")
	fmt.Fprintln(w, "  list       List visible Mewla Workers")
	fmt.Fprintln(w, "  spawn      Create a visible delegated Mewla Worker")
	fmt.Fprintln(w, "  send       Send text to a Mewla Worker")
	fmt.Fprintln(w, "  answer     Answer a Worker's blocking prompt: a permission, plan, startup menu or question (Brain's one command)")
	fmt.Fprintln(w, "  approvals  List the Codex or Claude decisions agents wait on (approve answers a Codex app-server request without keys)")
	fmt.Fprintln(w, "  approve    Allow or deny one listed decision; a Brain-held Claude permission is answered with `worker answer`")
	fmt.Fprintln(w, "  capture    Capture a Mewla Worker transcript")
	fmt.Fprintln(w, "  status     Print compact status for one Mewla Worker")
	fmt.Fprintln(w, "  receipt    Read exact durable input acceptance without resubmitting")
	fmt.Fprintln(w, "  progress   Report lifecycle progress for the current or selected Mewla Worker")
	fmt.Fprintln(w, "  release    Stop one owned tool process tree; preserve the Worker")
	fmt.Fprintln(w, "  close      Close a Mewla Worker")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Examples:")
	fmt.Fprintln(w, "  mewla worker list --json")
	fmt.Fprintln(w, "  mewla worker spawn -new-thing \"Docs ready for v2\" -name \"Review docs\" -executor codex -reasoning high -cwd /repo -prompt \"Inspect docs\"")
	fmt.Fprintln(w, "  mewla worker capture -id mewla-worker-review-docs:@1 --json")
	fmt.Fprintln(w, "  mewla worker status -id mewla-worker-review-docs:@1 --json")
	fmt.Fprintln(w, "  mewla worker progress --status running --phase working --attention none --summary \"Reading files\" --task-class lasting_design --event-kind invariant --lease 300")
	fmt.Fprintln(w, "  mewla worker send -id mewla-worker-review-docs:@1 -text \"continue\" --submit=true")
	fmt.Fprintln(w, "  mewla worker answer -id mewla-worker-review-docs:@1 -prompt 3fa9c1d2e4b6 -choice 1")
	fmt.Fprintln(w, "  mewla worker close -id mewla-worker-review-docs:@1 --force")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Retained services:")
	fmt.Fprintln(w, "  A service kept running outside a Session (for example a user systemd unit)")
	fmt.Fprintln(w, "  stays invisible until adopted: mewla service register -unit NAME.service")
	fmt.Fprintln(w, "  -name \"Display name\" -port PORT. See mewla service --help and docs/sessions.md#services.")
}

func printBrainUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: mewla brain <workspace|context|playbooks|gc|work|thing|executors|use|live-text> [flags]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Subcommands:")
	fmt.Fprintln(w, "  workspace      Print the Brain workspace path")
	fmt.Fprintln(w, "  context        Print structured Brain context")
	fmt.Fprintln(w, "  playbooks      Print the Brain playbook catalog")
	fmt.Fprintln(w, "  gc             Reconcile product-owned Brain workspace blocks while preserving user content")
	fmt.Fprintln(w, "  claim-echo     Repair: an admission claims a named stored echo row (dry run unless -apply)")
	fmt.Fprintln(w, "  backfill-head  Repair: the current chat's replies a late-bound transcript read missed (plan unless -apply -plan)")
	fmt.Fprintln(w, "  work           List, create, update, or append an event to durable Active work")
	fmt.Fprintln(w, "  objective      Show, set, or clear the current chat's objective (the App's goal line)")
	fmt.Fprintln(w, "  executors      List configured executors and the Brain host")
	fmt.Fprintln(w, "  use            Switch the Brain host executor")
	fmt.Fprintln(w, "  live-text      Show a reply in Chat while it is written (Brain, Codex and Pi Sessions): on, off or status")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Examples:")
	fmt.Fprintln(w, "  mewla brain workspace --json")
	fmt.Fprintln(w, "  mewla brain context --json")
	fmt.Fprintln(w, "  mewla brain playbooks --json")
	fmt.Fprintln(w, "  mewla brain gc --json")
	fmt.Fprintln(w, "  mewla brain work list --json [-all] [-full] [-id <work>]")
	fmt.Fprintln(w, "  mewla brain thing list")
	fmt.Fprintln(w, "  mewla brain executors --json")
	fmt.Fprintln(w, "  mewla brain use codex")
}

func runWorkerList(args []string, stderr io.Writer) error {
	cfg, err := parseCLIConfig("mewla worker list", args, stderr)
	if err != nil {
		return err
	}
	resp, err := callControl(cfg, control.Request{Type: "worker_list"})
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runWorkerSpawn(args []string, stderr io.Writer) error {
	cfg, req, err := parseWorkerSpawnArgs(args, stderr)
	if err != nil {
		return err
	}
	req.WorkerID = currentWorkerID()
	socketPath, err := control.DefaultSocketPath(cfg.stateDir)
	if err != nil {
		return err
	}
	resp, err := control.CallWithTimeout(socketPath, req, workerSpawnControlTimeoutFor(req.Computer))
	if err != nil {
		return controlError(cfg.stateDir, err)
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

// workerSpawnControlTimeout only contains the server's existing bounded
// startup-readiness and provider-admission work. It is a transport deadline,
// not another lifecycle timer or a license to retry non-replayable input.
const workerSpawnControlTimeout = 2 * time.Minute

// remoteSpawnControlTimeout covers a spawn on another computer: the server
// gives starting it there 5 minutes, then hands it its brief.
const remoteSpawnControlTimeout = 5*time.Minute + remoteControlMargin

func workerSpawnControlTimeoutFor(computer string) time.Duration {
	if strings.TrimSpace(computer) != "" {
		return remoteSpawnControlTimeout
	}
	return workerSpawnControlTimeout
}

// workerReadControlTimeout is how long worker capture and status wait. For a
// Worker on another computer the daemon asks that computer twice (whose the
// Worker is, then its screen), each bounded at 20s.
func workerReadControlTimeout(workerID string) time.Duration {
	if computers.IsRemoteWorkerID(workerID) {
		return 2*20*time.Second + remoteControlMargin
	}
	return 30 * time.Second
}

// workerSendControlTimeout is how long worker send waits for the daemon.
// Handing an input to a Worker on another computer is bounded at 3 minutes
// by the server; giving up sooner says it failed while it may still arrive.
func workerSendControlTimeout(workerID string) time.Duration {
	if computers.IsRemoteWorkerID(workerID) {
		return 3*time.Minute + remoteControlMargin
	}
	return 30 * time.Second
}

// workerCloseControlTimeout is how long worker close waits. Closing a Worker
// on another computer may look at it there twice (whether it is there, whether
// it is idle), each bounded at 20s, then waits up to 3 minutes for the kill:
// giving up at 30s lost the answer while the close went on (12-12, F48).
func workerCloseControlTimeout(workerID string) time.Duration {
	if computers.IsRemoteWorkerID(workerID) {
		return 2*20*time.Second + 3*time.Minute + remoteControlMargin
	}
	return 30 * time.Second
}

// parseWorkerSpawnArgs binds mewla worker spawn flags. -profile is the Work
// lifecycle profile; -model-profile is the optional Model Profile override
// (omit to resolve the selected executor default server-side).
func parseWorkerSpawnArgs(args []string, stderr io.Writer) (cliConfig, control.Request, error) {
	fs := flag.NewFlagSet("mewla worker spawn", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	req := control.Request{Type: "worker_spawn"}
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&req.Name, "name", "", "visible Worker name")
	fs.StringVar(&req.Executor, "executor", "", "configured executor name (default: the Brain host executor)")
	fs.StringVar(&req.Command, "command", "", "explicit command override (delegated client policy still applies)")
	fs.StringVar(&req.ModelID, "model", "", "model for this launch (codex, claude, pi, grok, agent, agy); empty keeps the client default")
	fs.StringVar(&req.ReasoningEffort, "reasoning", "", "reasoning level for this launch, one that `mewla brain executors` lists for the agent; empty keeps the client default")
	fs.StringVar(&req.Cwd, "cwd", "", "Worker working directory")
	fs.StringVar(&req.Prompt, "prompt", "", "initial prompt text")
	fs.StringVar(&req.PromptFile, "prompt-file", "", "file containing the initial prompt")
	fs.StringVar(&req.Profile, "profile", "implementation", "Worker lifecycle profile: quick, research, implementation, or long_running")
	fs.StringVar(&req.ProfileID, "model-profile", "", "optional Model Profile id override; omit to use the selected executor default")
	fs.StringVar(&req.WorkID, "work", "", "existing Brain Work id to own this delegated Session; it keeps its thing, so without -thing or -new-thing")
	thingFlags(fs, &req.Thing, "thing", "new-thing")
	fs.StringVar(&req.Computer, "computer", "", "run the Worker on another of your computers (see mewla computers list); its Work stays here")
	var completionPolicy string
	var doneCriteriaRef string
	var contextRef string
	fs.StringVar(&completionPolicy, "completion", string(brain.CompletionBounded), "Work completion policy: bounded or until_done")
	fs.StringVar(&doneCriteriaRef, "done-criteria", "", "required done-criteria reference for until_done Work")
	fs.StringVar(&contextRef, "context", "", "optional Brain Worklog/context reference (relative to the configured Brain workspace)")
	fs.BoolVar(&req.Hidden, "hidden", false, "create a hidden session")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mewla worker spawn -thing <id>|-new-thing <name>|-work <id> -name Franklin -executor codex -cwd /repo -prompt-file task.md [flags]")
		fmt.Fprintln(stderr, "")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return cliConfig{}, control.Request{}, err
	}
	if fs.NArg() > 0 {
		return cliConfig{}, control.Request{}, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	// The daemon reads the file, so resolve it against the caller's cwd.
	if promptFile := strings.TrimSpace(req.PromptFile); promptFile != "" && !filepath.IsAbs(promptFile) {
		abs, err := filepath.Abs(promptFile)
		if err != nil {
			return cliConfig{}, control.Request{}, fmt.Errorf("resolve prompt file: %w", err)
		}
		req.PromptFile = abs
	}
	req.BrainWork = &brain.Work{
		CompletionPolicy: brain.CompletionPolicy(strings.TrimSpace(completionPolicy)),
		DoneCriteriaRef:  strings.TrimSpace(doneCriteriaRef),
		ContextRef:       strings.TrimSpace(contextRef),
	}
	return cfg, req, nil
}

func currentWorkerID() string {
	if workerID := strings.TrimSpace(os.Getenv("MEWLA_WORKER_ID")); workerID != "" {
		return workerID
	}
	// The session host names every Session it runs.
	return strings.TrimSpace(os.Getenv("MEWLA_SESSION_ID"))
}

func runWorkerSend(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla worker send", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	req := control.Request{Type: "worker_send", Submit: true}
	stdin := false
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&req.WorkerID, "id", "", "Worker session id")
	fs.StringVar(&req.Text, "text", "", "text to send")
	fs.StringVar(&req.WorkID, "work-id", "", "Work receiving this follow-up")
	fs.StringVar(&req.ProviderCommand, "command", "", "the agent's own command to type outside any Turn: /compact [instructions] (Claude, Codex, pi)")
	fs.BoolVar(&stdin, "stdin", false, "read text from stdin")
	fs.BoolVar(&req.Submit, "submit", true, "submit after sending text")
	fs.BoolVar(&req.Force, "force", false, "force send to a non-delegated external session")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mewla worker send -id main:@42 -text 'continue' [flags]")
		fmt.Fprintln(stderr, "")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if stdin {
		raw, err := io.ReadAll(os.Stdin)
		if err != nil {
			return fmt.Errorf("read stdin: %w", err)
		}
		req.Text = string(raw)
	}
	resp, err := callControlWithin(cfg, req, workerSendControlTimeout(req.WorkerID))
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runWorkerCapture(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla worker capture", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	req := control.Request{Type: "worker_capture"}
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&req.WorkerID, "id", "", "Worker session id")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mewla worker capture -id main:@42 [flags]")
		fmt.Fprintln(stderr, "")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	resp, err := callControlWithin(cfg, req, workerReadControlTimeout(req.WorkerID))
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runWorkerStatus(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla worker status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	req := control.Request{Type: "worker_status"}
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&req.WorkerID, "id", "", "Worker session id")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mewla worker status -id main:@42 [flags]")
		fmt.Fprintln(stderr, "")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	resp, err := callControlWithin(cfg, req, workerReadControlTimeout(req.WorkerID))
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runWorkerProgress(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla worker progress", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{
		stateDir: strings.TrimSpace(os.Getenv("MEWLA_STATE_DIR")),
		json:     true,
	}
	req := control.Request{
		Type:     "worker_progress",
		WorkerID: strings.TrimSpace(os.Getenv("MEWLA_WORKER_ID")),
	}
	fs.StringVar(&cfg.stateDir, "state-dir", cfg.stateDir, "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&req.WorkerID, "id", req.WorkerID, "Worker session id; defaults to MEWLA_WORKER_ID")
	fs.StringVar(&req.TurnID, "turn-id", "", "exact delegated prompt turn identity")
	fs.StringVar(&req.Status, "status", "", "progress status: running, done, failed, or blocked")
	fs.StringVar(&req.Phase, "phase", "", "progress phase: starting, reading, planning, working, verifying, or reporting")
	fs.StringVar(&req.Attention, "attention", "", "attention state: none, done, blocked, failed, user_input, or stale")
	fs.StringVar(&req.Summary, "summary", "", "short progress summary")
	fs.StringVar(&req.TaskClass, "task-class", "", "semantic task class: exploration, mechanical_change, or lasting_design")
	fs.StringVar(&req.EventKind, "event-kind", "", "semantic progress event: progress, invariant, artifact, risk, needs_judgment, verification, or done")
	fs.StringVar(&req.DetailsJSON, "details-json", "", "optional JSON details for the semantic event")
	fs.IntVar(&req.LeaseSeconds, "lease", 0, "seconds until the next expected progress update; the latest report's value applies, at most 86400 (longer is cut to it and the answer says lease_capped)")
	fs.StringVar(&req.ProgressEventID, "progress-event-id", "", "logical progress submission id, minted once per submission and reused on retry; generated per call when empty")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mewla worker progress --status running --phase working --attention none --summary 'Reading files' --lease 300 [flags]")
		fmt.Fprintln(stderr, "")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if strings.TrimSpace(req.WorkerID) == "" {
		return fmt.Errorf("Worker id is required; pass -id or set MEWLA_WORKER_ID")
	}
	resp, err := callControl(cfg, req)
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runWorkerClose(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla worker close", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	req := control.Request{Type: "worker_close"}
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&req.WorkerID, "id", "", "Worker session id")
	fs.BoolVar(&req.Force, "force", false, "force close even if a delegated Mewla Worker is still running")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mewla worker close -id main:@42 [flags]")
		fmt.Fprintln(stderr, "")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	resp, err := callControlWithin(cfg, req, workerCloseControlTimeout(req.WorkerID))
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runBrainWorkspace(args []string, stderr io.Writer) error {
	cfg, err := parseCLIConfig("mewla brain workspace", args, stderr)
	if err != nil {
		return err
	}
	resp, err := callControl(cfg, control.Request{Type: "brain_workspace"})
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runBrainContext(args []string, stderr io.Writer) error {
	cfg, err := parseCLIConfig("mewla brain context", args, stderr)
	if err != nil {
		return err
	}
	resp, err := callControl(cfg, control.Request{Type: "brain_context"})
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runBrainPlaybooks(args []string, stderr io.Writer) error {
	cfg, err := parseCLIConfig("mewla brain playbooks", args, stderr)
	if err != nil {
		return err
	}
	resp, err := callControl(cfg, control.Request{Type: "brain_playbooks"})
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runBrainGC(args []string, stderr io.Writer) error {
	cfg, err := parseCLIConfig("mewla brain gc", args, stderr)
	if err != nil {
		return err
	}
	resp, err := callControl(cfg, control.Request{Type: "brain_gc"})
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

// runBrainClaimEcho is an operator repair: an accepted Brain admission claims
// one named stored echo row the automatic claim missed. The daemon checks the
// pair (same thread, adjacent, the admitted bytes under a known transform)
// and only reports unless -apply.
func runBrainClaimEcho(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla brain claim-echo", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	req := control.Request{Type: "brain_claim_echo"}
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&req.ID, "admission", "", "the admission row id (its request id)")
	fs.StringVar(&req.EchoID, "echo", "", "the stored echo row id")
	fs.BoolVar(&req.Apply, "apply", false, "write the claim (without it, a dry run)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || strings.TrimSpace(req.ID) == "" || strings.TrimSpace(req.EchoID) == "" {
		return fmt.Errorf("mewla brain claim-echo needs -admission and -echo")
	}
	resp, err := callControl(cfg, req)
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

// runBrainBackfillHead is an operator repair for the current chat: the
// replies at the start of its Codex Host transcript that a late binding left
// unread. Without -apply it prints the plan (counts, times, plan id); -apply
// writes that plan, named by -plan, only if the daemon reads it again
// unchanged.
func runBrainBackfillHead(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla brain backfill-head", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	req := control.Request{Type: "brain_backfill_head"}
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&req.ID, "thread", "", "the current chat thread id")
	fs.StringVar(&req.Plan, "plan", "", "the plan id a dry run printed (with -apply)")
	fs.BoolVar(&req.Apply, "apply", false, "write the named plan (without it, a dry run)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || strings.TrimSpace(req.ID) == "" {
		return fmt.Errorf("mewla brain backfill-head needs -thread")
	}
	if req.Apply && strings.TrimSpace(req.Plan) == "" {
		return fmt.Errorf("mewla brain backfill-head -apply needs the -plan a dry run printed")
	}
	resp, err := callControl(cfg, req)
	if err != nil {
		return err
	}
	return writeControlResponse(stdout, resp, cfg.json)
}

func runBrainWork(args []string, stderr io.Writer) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		fmt.Fprintln(stderr, "Usage: mewla brain work <list|get|create|update|close|event|resolve|show-set> [flags]")
		return flag.ErrHelp
	}
	switch args[0] {
	case "list", "get":
		return runBrainWorkList(args[1:], stderr)
	case "create":
		return runBrainWorkCreate(args[1:], stderr)
	case "update":
		return runBrainWorkUpdate(args[1:], stderr)
	case "close":
		return runBrainWorkClose(args[1:], stderr)
	case "event":
		return runBrainWorkEvent(args[1:], stderr)
	case "event-resolve":
		return runBrainWorkEventResolve(args[1:], stderr)
	case "resolve":
		return runBrainWorkResolve(args[1:], stderr)
	case "show-set":
		return runBrainWorkShowSet(args[1:], stderr)
	default:
		return fmt.Errorf("unknown brain work command: %s", args[0])
	}
}

// runBrainWorkShowSet sets how a Work reads in the person's list, as the
// person asked: a title or project the judge then keeps, or the Work it is
// shown under. One field per call; an empty value hands it back.
func runBrainWorkShowSet(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla brain work show-set", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	var workID string
	values := map[string]*string{}
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&workID, "id", "", "Work id")
	for _, field := range []struct{ name, usage string }{
		{"title", "the person's title for the row (empty: back to the judge)"},
		{"project", "the person's project for the row (empty: back to the judge)"},
		{"with", "show this Work in the same row as that Work id (empty: on its own)"},
	} {
		values[field.name] = fs.String(field.name, "", field.usage)
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	var set []string
	fs.Visit(func(f *flag.Flag) {
		if _, ok := values[f.Name]; ok {
			set = append(set, f.Name)
		}
	})
	if strings.TrimSpace(workID) == "" || len(set) != 1 {
		return fmt.Errorf("a Work id and exactly one of -title, -project or -with are required")
	}
	field := map[string]brain.ShownField{"title": brain.ShownTitle, "project": brain.ShownProject, "with": brain.ShownWith}[set[0]]
	resp, err := callControl(cfg, control.Request{Type: "brain_work_shown_set", WorkID: workID, Name: string(field), Text: *values[set[0]]})
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runBrainWorkClose(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla brain work close", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	var workID string
	var revision int64
	var status string
	var actor string
	var reason string
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&workID, "id", "", "Work id")
	fs.Int64Var(&revision, "revision", 0, "exact current Work revision (default: the current one)")
	fs.StringVar(&status, "status", "", "terminal status: done or cancelled")
	fs.StringVar(&actor, "actor", "brain", "actor recording the terminal decision")
	fs.StringVar(&reason, "reason", "", "what you checked and on what (the Worker's report, your own check, the live system): read by the acceptance read and the progress judge")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if strings.TrimSpace(workID) == "" || strings.TrimSpace(actor) == "" || strings.TrimSpace(reason) == "" {
		return fmt.Errorf("Work id, status and reason (what was checked) are required")
	}
	status = strings.TrimSpace(status)
	if status != string(brain.WorkDone) && status != string(brain.WorkCancelled) {
		return fmt.Errorf("status must be done or cancelled")
	}
	resp, err := callControl(cfg, control.Request{
		Type: "brain_work_close", WorkID: workID, Revision: revision,
		Status: status, Actor: actor, Reason: reason,
	})
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runBrainWorkResolve(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla brain work resolve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	request := brain.WorkReviewDispositionRequest{}
	var disposition string
	var wakeKind string
	var wakeRef string
	var nextAttemptAt string
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&request.WorkID, "work-id", "", "delivered Work id")
	fs.StringVar(&request.HandlingID, "handling-id", "", "exact random Host handling identity")
	fs.StringVar(&request.ProviderTurnID, "provider-turn-id", "", "exact admitted provider Turn identity")
	fs.Uint64Var(&request.ExpectedWorkRevision, "revision", 0, "expected Work revision from the delivered input")
	fs.StringVar(&disposition, "disposition", "", "continue, wait, complete, or cancel")
	fs.StringVar(&wakeKind, "wake-kind", "", "session_terminal, calendar_result, user_input, due_retry, or named for wait")
	fs.StringVar(&wakeRef, "wake-ref", "", "exact producer reference for wait")
	fs.StringVar(&nextAttemptAt, "next-attempt-at", "", "RFC3339 due time for a due_retry wait")
	fs.StringVar(&request.NextAction, "next-action", "", "descriptive next action")
	fs.StringVar(&request.Summary, "summary", "", "audited disposition summary")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	request.Disposition = brain.WorkDisposition(strings.TrimSpace(disposition))
	if strings.TrimSpace(wakeKind) != "" || strings.TrimSpace(wakeRef) != "" || strings.TrimSpace(nextAttemptAt) != "" {
		request.Wake = &brain.WorkWake{Kind: brain.WorkWakeKind(strings.TrimSpace(wakeKind)), Ref: strings.TrimSpace(wakeRef)}
		if strings.TrimSpace(nextAttemptAt) != "" {
			parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(nextAttemptAt))
			if err != nil {
				return fmt.Errorf("invalid next-attempt-at: %w", err)
			}
			request.Wake.NextAttemptAt = &parsed
		}
	}
	resp, err := callControl(cfg, control.Request{Type: "brain_work_resolve", BrainWorkDisposition: &request})
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runBrainWorkList(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla brain work list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	var workID string
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	var all, full bool
	fs.StringVar(&workID, "id", "", "optional Work id (includes its event history and objective)")
	fs.BoolVar(&all, "all", false, "include done and cancelled Work")
	fs.BoolVar(&full, "full", false, "include each Work objective")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	req := control.Request{Type: "brain_work_list", WorkID: workID}
	if workID == "" {
		req.BrainWorkList = &control.BrainWorkListOptions{All: all, Full: full}
	}
	resp, err := callControl(cfg, req)
	if err != nil {
		return err
	}
	if workID == "" {
		resp.BrainWorks = compactBrainWorkList(resp.BrainWorks, all, full)
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

// compactBrainWorkList keeps the default listing small enough to read in a
// Brain turn: terminal Work and objective bodies dominate a long history, and
// -id returns the full record when one is needed.
func compactBrainWorkList(items []brain.Work, all, full bool) []brain.Work {
	out := make([]brain.Work, 0, len(items))
	for _, item := range items {
		if !all && (item.Status == brain.WorkDone || item.Status == brain.WorkCancelled) {
			continue
		}
		if !full {
			item.Objective = ""
		}
		out = append(out, item)
	}
	return out
}

func runBrainWorkCreate(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla brain work create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	item := brain.Work{Status: brain.WorkOpen, CompletionPolicy: brain.CompletionBounded}
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&item.ID, "id", "", "optional stable Work id")
	fs.StringVar(&item.Title, "title", "", "short Active work title")
	fs.StringVar(&item.Objective, "objective", "", "durable requested outcome")
	fs.Var(workStatusFlag{value: &item.Status}, "status", "Work status")
	fs.Var(completionPolicyFlag{value: &item.CompletionPolicy}, "completion", "bounded or until_done")
	fs.StringVar(&item.DoneCriteriaRef, "done-criteria", "", "done-criteria reference required for until_done")
	fs.StringVar(&item.NextAction, "next-action", "", "next useful action")
	fs.StringVar(&item.WaitFor, "wait-for", "", "current wait condition")
	fs.StringVar(&item.ContextRef, "context", "", "Brain Worklog/context reference (relative to the configured Brain workspace)")
	var thing brain.ThingRef
	thingFlags(fs, &thing, "thing", "new-thing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	resp, err := callControl(cfg, control.Request{Type: "brain_work_create", BrainWork: &item, Thing: thing})
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runBrainWorkUpdate(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla brain work update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	item := brain.Work{}
	var workID string
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&workID, "id", "", "Work id")
	fs.StringVar(&item.Title, "title", "", "short Active work title")
	fs.StringVar(&item.Objective, "objective", "", "durable requested outcome")
	fs.Var(workStatusFlag{value: &item.Status}, "status", "Work status")
	fs.StringVar(&item.AttemptSessionID, "attempt-session-id", "", "active Attempt Session id")
	fs.Var(completionPolicyFlag{value: &item.CompletionPolicy}, "completion", "bounded or until_done")
	fs.StringVar(&item.DoneCriteriaRef, "done-criteria", "", "done-criteria reference")
	fs.StringVar(&item.NextAction, "next-action", "", "next useful action")
	fs.StringVar(&item.WaitFor, "wait-for", "", "current wait condition (with -status waiting); empty ends the wait")
	var until string
	fs.StringVar(&until, "until", "", "when the wait ends: a duration (90m, 36h, 3d) or a local time (15:04, 2006-01-02, 2006-01-02 15:04, RFC3339); default 24h. Past it Brain is asked about the Work in the day's one list of waits past their end")
	fs.StringVar(&item.ContextRef, "context", "", "Brain Worklog/context reference (relative to the configured Brain workspace)")
	fs.StringVar(&item.Question, "question", "", "what you ask the user about this Work; shown on its slip (empty clears it)")
	fs.Var((*stringListFlag)(&item.Choices), "choice", "a one-tap answer to -question, repeatable (up to 4)")
	fs.StringVar(&item.Recommended, "recommend", "", "the -choice you recommend, word for word; the phone tags it \"Brain's pick\"")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if strings.TrimSpace(workID) == "" {
		return fmt.Errorf("Work id is required")
	}
	if len(item.Choices) > 0 && strings.TrimSpace(item.Question) == "" {
		return fmt.Errorf("-choice needs -question")
	}
	if pick := strings.Join(strings.Fields(item.Recommended), " "); pick != "" {
		named := false
		for _, choice := range item.Choices {
			named = named || strings.Join(strings.Fields(choice), " ") == pick
		}
		if !named {
			return fmt.Errorf("-recommend must be one of the -choice values")
		}
	}
	var waitUntil *time.Time
	if strings.TrimSpace(until) != "" {
		at, err := parseWaitUntil(until, time.Now())
		if err != nil {
			return fmt.Errorf("-until: %w", err)
		}
		waitUntil = &at
	}
	fields := []string{}
	fieldNames := map[string]string{
		"until": "wait_until",
		"title": "title", "objective": "objective", "status": "status", "attempt-session-id": "attempt_session_id",
		"completion": "completion_policy", "done-criteria": "done_criteria_ref",
		"next-action": "next_action", "wait-for": "wait_for", "context": "context_ref",
		"question": "question", "choice": "choices", "recommend": "recommended",
	}
	fs.Visit(func(value *flag.Flag) {
		if field := fieldNames[value.Name]; field != "" {
			fields = append(fields, field)
		}
	})
	resp, err := callControl(cfg, control.Request{
		Type: "brain_work_update", WorkID: workID, BrainWork: &item, WorkFields: fields, WorkWaitUntil: waitUntil,
	})
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runBrainWorkEvent(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla brain work event", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	event := brain.WorkEvent{}
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&event.ID, "event-id", "", "optional event id")
	fs.StringVar(&event.WorkID, "id", "", "Work id")
	fs.StringVar(&event.Kind, "kind", "", "event kind")
	fs.StringVar(&event.DedupeKey, "dedupe", "", "stable dedupe key")
	fs.StringVar(&event.PayloadRef, "payload", "", "optional payload/evidence reference")
	fs.StringVar(&event.Summary, "summary", "", "what the event says, in one line (acceptance.kept: why what was checked is enough; ask.kept: why the person is not asked)")
	fs.BoolVar(&event.Actionable, "actionable", false, "deliver this event to Brain now: it opens the Work's Review and wakes Brain once, or the command fails and says why")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if strings.TrimSpace(event.DedupeKey) == "" {
		event.DedupeKey = "cli:" + uuid.NewString() // one record per call
	}
	resp, err := callControl(cfg, control.Request{Type: "brain_work_event", BrainWorkEvent: &event})
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

type workStatusFlag struct {
	value *brain.WorkStatus
}

func (f workStatusFlag) String() string {
	if f.value == nil {
		return ""
	}
	return string(*f.value)
}

func (f workStatusFlag) Set(value string) error {
	*f.value = brain.WorkStatus(strings.TrimSpace(value))
	return nil
}

type completionPolicyFlag struct {
	value *brain.CompletionPolicy
}

func (f completionPolicyFlag) String() string {
	if f.value == nil {
		return ""
	}
	return string(*f.value)
}

func (f completionPolicyFlag) Set(value string) error {
	*f.value = brain.CompletionPolicy(strings.TrimSpace(value))
	return nil
}

// runBrainWorkEventResolve closes held delivery claims explicitly and
// actor-recorded (C.2.6): mark_delivered, discard, or user-authorized replay.
func runBrainWorkEventResolve(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla brain work event-resolve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	var workID, action, actor, reason string
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.StringVar(&workID, "id", "", "held review Work id")
	fs.StringVar(&action, "action", "", "resolution: mark_delivered, discard, or replay")
	fs.StringVar(&actor, "actor", "", "resolving actor (user or Brain on explicit user approval)")
	fs.StringVar(&reason, "reason", "", "audited resolution reason")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mewla brain work event-resolve -id <work_id> -action <mark_delivered|discard|replay> -actor <actor> -reason <reason>")
		fmt.Fprintln(stderr, "")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	resp, err := callControl(cfg, control.Request{
		Type:      "brain_work_event_resolve",
		WorkID:    workID,
		Operation: action,
		Actor:     actor,
		Reason:    reason,
	})
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runBrainExecutors(args []string, stderr io.Writer) error {
	if handled, err := runBrainExecutorAccounts(args, stderr); handled {
		return err
	}
	cfg, err := parseCLIConfig("mewla brain executors", args, stderr)
	if err != nil {
		return err
	}
	resp, err := callControl(cfg, control.Request{Type: "brain_executors"})
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

// thingFlags binds which thing a new or moved Work belongs to.
func thingFlags(fs *flag.FlagSet, ref *brain.ThingRef, id, name string) {
	fs.StringVar(&ref.ID, id, "", "the thing the Work belongs to, one of `mewla brain thing list`")
	fs.StringVar(&ref.Name, name, "", "a new thing for it, named in the person's language by the outcome they want")
}

func runBrainThing(args []string, stderr io.Writer) error {
	usage := "Usage: mewla brain thing [list | move -work <id> -to <thing>|-new <name> | rename -id <thing> -name <name> | close -id <thing>]"
	fs := flag.NewFlagSet("mewla brain thing", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.Usage = func() {
		fmt.Fprintln(stderr, usage)
		fmt.Fprintln(stderr, "")
		fmt.Fprintln(stderr, "A thing is what the person would call done on its own: one row on their Work page,")
		fmt.Fprintln(stderr, "with every Work of it. What the person set themselves is refused.")
		fmt.Fprintln(stderr, "")
		fs.PrintDefaults()
	}
	action := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	req := control.Request{Type: "brain_thing_" + action}
	switch action {
	case "list":
	case "move":
		fs.StringVar(&req.WorkID, "work", "", "Work id")
		thingFlags(fs, &req.Thing, "to", "new")
	case "rename":
		fs.StringVar(&req.Thing.ID, "id", "", "thing id")
		fs.StringVar(&req.Thing.Name, "name", "", "its name, in the person's language")
	case "close":
		fs.StringVar(&req.Thing.ID, "id", "", "thing id; every Work of it is closed")
	default:
		fs.Usage()
		return fmt.Errorf("unknown thing action: %s", action)
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	resp, err := callControl(cfg, req)
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func runBrainUse(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla brain use", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mewla brain use <executor> [flags]")
		fmt.Fprintln(stderr, "")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: mewla brain use <executor> [flags]")
	}
	resp, err := callControl(cfg, control.Request{
		Type:       "brain_set_executor",
		ExecutorID: fs.Arg(0),
	})
	if err != nil {
		return err
	}
	return writeControlResponse(os.Stdout, resp, cfg.json)
}

func parseCLIConfig(name string, args []string, stderr io.Writer) (cliConfig, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.BoolVar(&cfg.json, "json", true, "print JSON output")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: %s [flags]\n", name)
		fmt.Fprintln(stderr, "")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	if fs.NArg() > 0 {
		return cfg, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	return cfg, nil
}

// mewlaNotRunningError is what a command that needs the running daemon says
// when there is none: one plain line on how to start it.
type mewlaNotRunningError struct{ stateDir string }

func (e mewlaNotRunningError) Error() string {
	dir := e.stateDir
	if dir == resolveCLIStateDir("") {
		dir = ""
	}
	return "Mewla isn't running here. Start it with: " + startCommand(dir)
}

func (e mewlaNotRunningError) Is(target error) bool { return target == errMewlaNotRunning }

// controlError turns "nothing answers on the control socket" into that line.
func controlError(stateDir string, err error) error {
	if errors.Is(err, control.ErrNotRunning) {
		return mewlaNotRunningError{stateDir: stateDir}
	}
	return err
}

func callControl(cfg cliConfig, req control.Request) (control.Response, error) {
	return callControlWithin(cfg, req, 30*time.Second)
}

// remoteControlMargin is what a call whose work runs on another computer
// waits beyond that work's own bound: the channel there and back.
const remoteControlMargin = 30 * time.Second

// callControlWithin is callControl for a request the daemon may take longer
// than the usual 30s to answer, because what it waits for has its own longer
// bound (a command run on another computer, an input handed to a Worker
// there). Giving up first would report a failure for work still going on.
func callControlWithin(cfg cliConfig, req control.Request, timeout time.Duration) (control.Response, error) {
	if req.CallerSession == "" {
		req.CallerSession = strings.TrimSpace(os.Getenv("MEWLA_WORKER_ID"))
	}
	// The caller's mark (MEWLA_CALLER) is put on by the control client itself.
	socketPath, err := control.DefaultSocketPath(cfg.stateDir)
	if err != nil {
		return control.Response{}, err
	}
	resp, err := control.CallWithTimeout(socketPath, req, timeout)
	if err != nil {
		return control.Response{}, controlError(cfg.stateDir, err)
	}
	return resp, nil
}

func writeControlResponse(w io.Writer, resp control.Response, asJSON bool) error {
	if asJSON {
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(resp); err != nil {
			return err
		}
		return controlResponseError(resp)
	}
	if !resp.OK {
		if resp.Error != nil {
			fmt.Fprintf(w, "%s: %s\n", resp.Error.Code, resp.Error.Message)
		}
		return controlResponseError(resp)
	}
	if resp.Workspace != "" {
		fmt.Fprintln(w, resp.Workspace)
		return nil
	}
	if resp.Text != "" {
		fmt.Fprint(w, resp.Text)
		return nil
	}
	if resp.Worker != nil {
		fmt.Fprintf(w, "%s\t%s\t%s\n", resp.Worker.ID, resp.Worker.Status, resp.Worker.Name)
		return nil
	}
	if resp.WorkerReceipt != nil {
		receipt := resp.WorkerReceipt
		fmt.Fprintf(w, "%s\t%s\t%s\towns_attempt=%t\n", receipt.WorkID, receipt.Admission.TurnToken, receipt.Admission.Status, receipt.OwnsAttempt)
		return nil
	}
	if resp.Trigger != nil {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", resp.Trigger.ID, resp.Trigger.State, resp.Trigger.Title, resp.Trigger.Line)
		if resp.Confirmation != "" {
			fmt.Fprintln(w, resp.Confirmation)
		}
		return nil
	}
	if len(resp.Triggers) > 0 {
		for _, item := range resp.Triggers {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", item.ID, item.State, item.Title, item.Line)
		}
		return nil
	}
	if resp.BrainWork != nil {
		fmt.Fprintf(w, "%s\t%s\t%s\n", resp.BrainWork.ID, resp.BrainWork.Status, resp.BrainWork.Title)
		return nil
	}
	if len(resp.BrainWorks) > 0 {
		for _, item := range resp.BrainWorks {
			fmt.Fprintf(w, "%s\t%s\t%s\n", item.ID, item.Status, item.Title)
		}
		return nil
	}
	if len(resp.Executors) > 0 {
		for _, executor := range resp.Executors {
			marker := "  "
			if executor.Host || (resp.Executor != nil && resp.Executor.ID == executor.ID) {
				marker = "H "
			}
			fmt.Fprintf(w, "%s%s\t%s\t%s\n", marker, executor.ID, executor.Provider, executor.Command)
			for _, model := range executor.Models {
				fmt.Fprintf(w, "    %s\t%s\n", model.ID, strings.Join(model.ReasoningLevels, ", "))
			}
			if len(executor.ReasoningLevels) > 0 {
				fmt.Fprintf(w, "    levels: %s\n", strings.Join(executor.ReasoningLevels, ", "))
			}
			if executor.OffersError != "" {
				fmt.Fprintf(w, "    not known: %s\n", executor.OffersError)
			}
		}
		return nil
	}
	if resp.Executor != nil {
		fmt.Fprintf(w, "%s\t%s\t%s\n", resp.Executor.ID, resp.Executor.Provider, resp.Executor.Command)
		return nil
	}
	for _, worker := range resp.Workers {
		fmt.Fprintf(w, "%s\t%s\t%s\n", worker.ID, worker.Status, worker.Name)
	}
	if resp.ServiceSnapshot != nil {
		for _, service := range resp.ServiceSnapshot.Services {
			fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\n",
				serviceDisplayState(service),
				serviceDisplaySource(service),
				service.Port,
				strings.Join(service.Binds, ","),
				serviceDisplayName(service),
			)
		}
		if resp.Confirmation != "" {
			fmt.Fprintln(w, resp.Confirmation)
		}
		return nil
	}
	if resp.Service != nil {
		fmt.Fprintf(w, "%s\t%s\t%s\n", resp.Service.Unit, resp.Service.Name, resp.Service.Project)
	}
	return nil
}

func controlResponseError(resp control.Response) error {
	if resp.OK {
		return nil
	}
	if resp.Error != nil {
		return fmt.Errorf("%s: %s", resp.Error.Code, resp.Error.Message)
	}
	return fmt.Errorf("control request failed")
}

// offlineActor names the Session a command runs in when no daemon is running
// to name it from the marks of its own environment.
func offlineActor(request control.Request) actor.Actor {
	if session := callerSession(control.WithCallerMarks(request)); session != "" {
		return actor.Actor{Session: session}
	}
	return actor.Actor{}
}

// requestPairingToken asks the daemon's runtime owner for a one-time
// enrollment token, the same authority `mewla pair` uses.
func requestPairingToken(stateDir string) (*control.PairingInfo, error) {
	retry := time.NewTicker(25 * time.Millisecond)
	defer retry.Stop()
	deadline := time.NewTimer(authOwnerWait())
	defer deadline.Stop()
	ownerResult, err := withAuthRuntimeOwnerWait(
		stateDir,
		control.Request{Type: "pair"},
		retry.C,
		deadline.C,
		"pairing token outcome is unknown",
		func(manager *auth.Manager) (control.Response, error) {
			return issuePairingControlResponse(manager, offlineActor(control.Request{})), nil
		},
	)
	if err != nil {
		return nil, err
	}
	response := ownerResult.Response
	if err := controlResponseError(response); err != nil {
		return nil, err
	}
	if response.Pairing == nil ||
		strings.TrimSpace(response.Pairing.Token) == "" ||
		strings.TrimSpace(response.Pairing.DaemonID) == "" ||
		strings.TrimSpace(response.Pairing.DaemonPublicKey) == "" {
		return nil, errors.New("runtime owner returned incomplete pairing information")
	}
	return response.Pairing, nil
}

func runPairCommand(args []string, stderr io.Writer) error {
	cfg, err := parsePairConfig(args, stderr)
	if err != nil {
		return err
	}
	cfg.stdout = os.Stdout
	return runPair(cfg, stderr)
}

func runPair(cfg pairConfig, stderr io.Writer) error {
	pairingInfo, err := requestPairingToken(cfg.stateDir)
	if err != nil {
		return err
	}
	pairing := auth.PairingToken{
		Value:     pairingInfo.Token,
		ExpiresAt: pairingInfo.ExpiresAt,
	}
	// The live runtime owner issued the token; read its state without
	// constructing a second auth manager unless Mewla Relay needs one.
	stateDir, err := auth.ResolveStorageDir(cfg.stateDir)
	if err != nil {
		return fmt.Errorf("resolve auth storage directory: %w", err)
	}
	book, err := addressbook.New(stateDir)
	if err != nil {
		return err
	}
	entries, err := book.List()
	if err != nil {
		return err
	}
	phoneAddress := strings.TrimSpace(cfg.endpoint)
	links, err := buildPairingLinks(entries, phoneAddress, pairingInfo.DaemonPublicKey, transportPinFor(stateDir), pairing)
	if err != nil {
		return fmt.Errorf("build pairing links: %w", err)
	}
	if phoneAddress == "" {
		connectLink, address, err := requestRemotePairingLink(
			func() (string, string, error) {
				return buildRemotePairingLink(stateDir, pairingInfo.DaemonID, pairingInfo.DaemonPublicKey, pairing)
			},
			remotePairingBudget, time.Now, time.Sleep, stderr,
		)
		remoteURL := ""
		if config, ok, _ := remote.LoadRemote(stateDir); ok {
			remoteURL = config.URL()
		}
		var applyErr error
		if links, applyErr = applyRemotePairing(links, remoteURL, connectLink, address, err, stderr); applyErr != nil {
			return applyErr
		}
		if err == nil && connectLink != "" {
			phoneAddress = address
		}
	}
	if phoneAddress == "" {
		linkConfig, linkConfigPath, linkEnabled, err := loadOptionalLinkConfig(stateDir, cfg.linkConfigPath)
		if err != nil {
			return err
		}
		if linkEnabled {
			authManager, err := auth.NewManager(stateDir)
			if err != nil {
				return fmt.Errorf("initialize auth manager: %w", err)
			}
			if authManager.DaemonID() != pairingInfo.DaemonID ||
				authManager.PublicKeyHex() != pairingInfo.DaemonPublicKey {
				return errors.New("runtime owner pairing identity changed")
			}
			connectLink, err := buildLinkPairingLink(authManager, linkConfig, linkConfigPath, pairing)
			if err != nil {
				return err
			}
			links.phoneAddress, links.phoneLink, links.relay = relayLabel, connectLink, true
		}
	}
	if links.phoneLink == "" && links.localBrowser == "" && len(links.httpsBrowser) == 0 {
		return errors.New("this computer has no address yet; start Mewla (mewla, or mewla --lan for phones) and run mewla pair again")
	}
	if !pairingInfo.ShortLinks {
		links.localShort = ""
	}
	if !cfg.json {
		transport := "lan"
		if links.phoneAddress == relayLabel || phoneAddress != "" {
			transport = "relay"
		}
		recordUsage(stateDir, "pair_shown", map[string]string{"transport": transport})
	}
	if cfg.json {
		return writePairingJSON(cfg.stdout, pairingInfo, links)
	}
	if cfg.details {
		printPairingDetails(stderr, "Pair a new phone or browser.", links)
		return nil
	}
	devices, _ := listDevices(cfg.stateDir)
	printPairing(stderr, pairingStatusFor(stateDir, len(devices)), links, cfg.stateDir)
	if cfg.showLink && links.phoneLink != "" {
		fmt.Fprintln(stderr, "Or paste this link into the app (tap the cat, then Pair a computer):")
		fmt.Fprintln(stderr, links.phoneLink)
		fmt.Fprintln(stderr)
	}
	return nil
}

// applyRemotePairing puts the remote access Link pairing in the phone QR. When
// remote access is on but its admission failed, the phone QR the address book
// would give is that same hosted address as a direct pairing: a phone that
// scans it is saved without the pinned Mewla Relay route, then dials the
// computer's own TLS server, which not every phone stack can (an iPhone's
// WebSocket fails against TLS 1.3 only). Showing it as if nothing happened
// leaves a person stuck on a connection that never opens, so it is an error
// that says why instead. Another address ranked first (Wi-Fi, Tailscale) stays.
func applyRemotePairing(links pairingLinks, remoteURL, connectLink, address string, admissionErr error, stderr io.Writer) (pairingLinks, error) {
	if admissionErr == nil {
		if connectLink != "" {
			links.phoneAddress, links.phoneLink, links.relay = address, connectLink, true
		}
		return links, nil
	}
	if remoteURL != "" && strings.TrimRight(links.phoneAddress, "/") == strings.TrimRight(remoteURL, "/") {
		return links, fmt.Errorf("could not set up phone pairing through remote access: %v\nMake sure mewla is running and remote access is connected (mewla address list), then run mewla pair again", admissionErr)
	}
	fmt.Fprintf(stderr, "Remote access pairing unavailable: %v\n", admissionErr)
	return links, nil
}

// buildLinkPairingLink admits one phone through the configured Mewla Relay
// relay and returns its connect link.
func buildLinkPairingLink(
	authManager *auth.Manager,
	linkConfig link.ConnectorConfig,
	linkConfigPath string,
	pairing auth.PairingToken,
) (string, error) {
	identity, err := link.LoadOrCreateTransportIdentity(
		authManager.StorageDir(),
		link.RelayDomains(linkConfig),
	)
	if err != nil {
		return "", fmt.Errorf("initialize Mewla Relay transport identity: %w", err)
	}
	pairContext, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	admissions, err := link.IssueAdmissions(
		pairContext,
		linkConfig,
		authManager,
		identity,
		auth.DefaultPairingTTL,
	)
	if err != nil {
		return "", fmt.Errorf(
			"request Mewla Relay pairing admission from %s: %w (make sure mewla is running and Mewla Relay is connected)",
			linkConfigPath,
			err,
		)
	}
	connectLink, _, err := link.BuildPairingLink(
		authManager,
		identity,
		linkConfig,
		pairing,
		admissions,
	)
	if err != nil {
		return "", fmt.Errorf("build Mewla Relay pairing payload: %w", err)
	}
	return connectLink, nil
}

func parseDaemonConfig(args []string, stderr io.Writer) (daemonConfig, error) {
	fs := flag.NewFlagSet("mewla", flag.ContinueOnError)
	fs.SetOutput(stderr)

	cfg := daemonConfig{}
	fs.StringVar(&cfg.addr, "addr", "127.0.0.1:9876", "listen on host:port")
	fs.BoolVar(&cfg.lan, "lan", false, "listen on all networks (the app encrypts; trusted networks only)")
	fs.BoolVar(&cfg.loopbackOnly, "loopback-only", false, "reachable from this computer only: no TLS listeners on Wi-Fi/LAN or Tailscale addresses (test daemons)")
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and trusted devices")
	bindRelayConfigFlags(fs, &cfg.linkConfigPath, "Mewla Relay config (default: <state-dir>/relay.json when present)")
	fs.Usage = func() { printTopLevelUsage(stderr) }

	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	addrExplicit := false
	fs.Visit(func(value *flag.Flag) {
		if value.Name == "addr" {
			addrExplicit = true
		}
	})
	if cfg.lan && addrExplicit {
		return cfg, fmt.Errorf("--lan and -addr cannot be used together")
	}
	if cfg.lan && cfg.loopbackOnly {
		return cfg, fmt.Errorf("--lan and -loopback-only cannot be used together")
	}
	if cfg.lan {
		cfg.addr = "0.0.0.0:9876"
	}
	if host, _, err := net.SplitHostPort(cfg.addr); cfg.loopbackOnly && (err != nil || !isLoopbackHost(host)) {
		return cfg, fmt.Errorf("-loopback-only needs a loopback -addr, not %q", cfg.addr)
	}
	if fs.NArg() > 0 {
		return cfg, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	return cfg, nil
}

// privateListenerPort is the port a daemon also listens on, over TLS, at this
// computer's private addresses: a loopback daemon does, unless it is
// -loopback-only.
func privateListenerPort(cfg daemonConfig) (int, bool) {
	host, port, err := net.SplitHostPort(cfg.addr)
	if err != nil || !isLoopbackHost(host) || cfg.loopbackOnly {
		return 0, false
	}
	number, err := strconv.Atoi(port)
	return number, err == nil
}

func printTopLevelUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: mewla [command] [flags]

Mewla runs on this computer. Phones and browsers reach it at an address
and get access by pairing once.

Start
  mewla                 Start Mewla for this computer only
  mewla --lan           Start Mewla for this computer, your Wi-Fi/LAN and Tailscale

Connect a phone or browser
  login     Sign in so your phone and any browser reach this computer from anywhere
  logout    Turn remote access off for this computer
  account   Show how your Mewla account signs in; add or remove Google, Apple, GitHub or email
  web       Open the web UI in this computer's browser and print its addresses
  pair      Show a one-time QR code and links to pair a new phone or browser
  address   List, add or remove the addresses phones and browsers use
  devices   List paired phones and browsers; approve, deny or revoke them

Set up and maintain
  doctor    Check this computer is ready for Mewla
  deps      Offer to install an agent CLI with this system's official commands
  setup     Guided first-run setup (uses doctor)
  boot      Start Mewla when you log in
  host      Run or inspect the session host that keeps agent terminals running
  attach    Pick a live Session, or name one, and show it here; --all tiles them all (Ctrl-\ detaches)
  update    Verify and install the latest Mewla release
  telemetry Anonymous usage counts: status, on, off, show what waits
  restart   Restart the running Mewla onto the installed version; Sessions keep running
  version   Print the Mewla version, commit and platform

Agents and tools
  brain        Inspect Brain workspace and host executor configuration
  memory       Search Brain chat for what the user said or decided
  worker       List, spawn, inspect, message, progress, and close Mewla Workers
  providers    Set the image model behind Codex image_gen
  aws          Run AWS CLI commands through the connected profile
  gcloud       Run Google Cloud CLI commands through the connected configuration
  gws          Run Google Workspace CLI commands (Gmail, Calendar, Drive) through the connected account
  connections  Plugins shared by Brain and Workers
  calendar     List, create, update, cancel or run scheduled Brain work
  watch        Inspect what Watch collects about your projects
  service      List or register services Workers can see
  agents       Let Claude Code, Codex or another MCP agent hand work to Brain
  resources    Print this computer's resource pressure
  gc           What a Session holds and what Mewla collected; why, keep, release, restore

Flags
  -lan                  listen on all networks (the app encrypts; trusted networks only)
  -addr host:port       listen on host:port instead of 127.0.0.1:9876
  -loopback-only        reachable from this computer only: no TLS listeners on Wi-Fi/LAN or Tailscale (test daemons)
  -state-dir dir        state directory (default ~/.mewla)
  -relay-config path    Mewla Relay config, for a self-hosted relay (default <state-dir>/relay.json)
  -v, --version         print the Mewla version and exit
`)
}

// legacyRelayConfigFlag is -relay-config's earlier name. `mewla update` restarts
// the daemon with its original arguments, so a daemon started with it must
// keep starting. It means the same as -relay-config and is not documented.
const legacyRelayConfigFlag = "link-config"

func bindRelayConfigFlags(fs *flag.FlagSet, target *string, usage string) {
	fs.StringVar(target, "relay-config", "", usage)
	fs.StringVar(target, legacyRelayConfigFlag, "", usage)
}

// printDefaultsWithout prints fs's flag defaults, leaving out the named flags.
func printDefaultsWithout(fs *flag.FlagSet, w io.Writer, hidden ...string) {
	visible := flag.NewFlagSet(fs.Name(), flag.ContinueOnError)
	visible.SetOutput(w)
	fs.VisitAll(func(f *flag.Flag) {
		for _, name := range hidden {
			if f.Name == name {
				return
			}
		}
		visible.Var(f.Value, f.Name, f.Usage)
		visible.Lookup(f.Name).DefValue = f.DefValue
	})
	visible.PrintDefaults()
}

func parsePairConfig(args []string, stderr io.Writer) (pairConfig, error) {
	fs := flag.NewFlagSet("mewla pair", flag.ContinueOnError)
	fs.SetOutput(stderr)

	cfg := pairConfig{}
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and trusted devices")
	bindRelayConfigFlags(fs, &cfg.linkConfigPath, "Mewla Relay config (default: <state-dir>/relay.json)")
	fs.BoolVar(&cfg.details, "details", false, "also show the paste link, every browser link and how to revoke a device")
	fs.BoolVar(&cfg.json, "json", false, "print the pairing as JSON on stdout: links, the phone QR's modules, expiry")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mewla pair [flags] [address]")
		fmt.Fprintln(stderr, "")
		fmt.Fprintln(stderr, "Show a one-time QR code and links that pair a new phone or browser.")
		fmt.Fprintln(stderr, "The phone QR uses Mewla Relay when configured, otherwise this computer's best")
		fmt.Fprintln(stderr, "address (HTTPS, then Tailscale, then Wi-Fi/LAN). Give an address to use that")
		fmt.Fprintln(stderr, "one instead, such as a tunnel: mewla pair https://mewla.example.com")
		fmt.Fprintln(stderr, "")
		printDefaultsWithout(fs, stderr, legacyRelayConfigFlag)
	}

	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	if fs.NArg() > 1 {
		return cfg, fmt.Errorf("pair accepts at most one address")
	}
	if fs.NArg() == 1 {
		cfg.endpoint = fs.Arg(0)
	}
	return cfg, nil
}

func loadOptionalLinkConfig(
	stateDir string,
	explicitPath string,
) (link.ConnectorConfig, string, bool, error) {
	path := strings.TrimSpace(explicitPath)
	explicit := path != ""
	if path == "" {
		// Only the default location: an explicit path is the operator's own.
		moved, err := link.MoveLegacyConfig(stateDir)
		if err != nil {
			return link.ConnectorConfig{}, path, false, err
		}
		switch moved {
		case link.LegacyConfigMoved:
			logger.Info("moved the legacy relay config to its new name", slog.String("from", link.LegacyConfigFilename), slog.String("to", link.DefaultConfigFilename))
		case link.LegacyConfigIgnored:
			logger.Info("using the relay config, the legacy one next to it is no longer read and can be removed", slog.String("config", link.DefaultConfigFilename), slog.String("legacy", link.LegacyConfigFilename))
		}
		path = link.DefaultConfigPath(stateDir)
	}
	config, err := link.LoadConnectorConfig(path)
	if err == nil {
		return config, path, true, nil
	}
	if !explicit && errors.Is(err, os.ErrNotExist) {
		return link.ConnectorConfig{}, path, false, nil
	}
	return link.ConnectorConfig{}, path, false, fmt.Errorf(
		"load Mewla Relay config %s: %w",
		path,
		err,
	)
}

func runDevicesCommand(args []string, stderr io.Writer) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		fmt.Fprintln(stderr, "Usage: mewla devices <list|add|pending|approve|cancel|revoke> [-state-dir DIR] [flags]")
		fmt.Fprintln(stderr, "")
		fmt.Fprintln(stderr, "  list                    Paired phones and browsers")
		fmt.Fprintln(stderr, "  add                     Open Add a browser for 5 minutes")
		fmt.Fprintln(stderr, "  pending                 Browsers waiting to be let in")
		fmt.Fprintln(stderr, "  approve CODE            Let in the browser that shows CODE")
		fmt.Fprintln(stderr, "  cancel                  Close Add a browser; who waits is refused")
		fmt.Fprintln(stderr, "  revoke -id DEVICE_ID    Remove a device's access")
		fmt.Fprintln(stderr, "  log [-id DEVICE_ID]     Who asked to pair, who got in, what each device did")
		return flag.ErrHelp
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("mewla devices list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		var stateDir string
		var outputJSON bool
		fs.StringVar(&stateDir, "state-dir", "", "state directory for daemon identity and trusted devices")
		fs.BoolVar(&outputJSON, "json", false, "print JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
		}
		devices, removed, err := listDevicesAndRemoved(stateDir)
		if err != nil {
			return err
		}
		if outputJSON {
			return json.NewEncoder(os.Stdout).Encode(map[string]any{"devices": devices, "removed": removed})
		}
		for _, device := range devices {
			name := device.Name
			if device.Kind == auth.DeviceKindComputer {
				name += " (computer)"
			}
			pairedBy := ""
			if !device.PairedBy.IsZero() {
				pairedBy = "\tpaired by Session " + device.PairedBy.Label()
			}
			if from := device.PairedFrom; from != nil {
				pairedBy += "\tpaired from " + strings.Join(nonEmptyWords(from.IP, from.Via), " via ")
			}
			fmt.Fprintf(
				os.Stdout,
				"%s\t%s\t%s\t%s%s\n",
				device.ID,
				name,
				device.LastSeenAt.Format(time.RFC3339),
				deviceAppLabel(device),
				pairedBy,
			)
		}
		for _, gone := range removed {
			fmt.Fprintf(os.Stdout, "%s\t%s\tremoved by Session %s\t%s\n", gone.ID, gone.Name, gone.RemovedBy.Label(), gone.RemovedAt.Format(time.RFC3339))
		}
		return nil
	case "revoke":
		fs := flag.NewFlagSet("mewla devices revoke", flag.ContinueOnError)
		fs.SetOutput(stderr)
		var stateDir string
		var deviceID string
		fs.StringVar(&stateDir, "state-dir", "", "state directory for daemon identity and trusted devices")
		fs.StringVar(&deviceID, "id", "", "paired device id")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 || strings.TrimSpace(deviceID) == "" {
			return errors.New("device -id is required")
		}
		result, err := revokeDevice(stateDir, deviceID)
		if err != nil {
			return err
		}
		return writeDeviceRevokeResult(
			os.Stdout,
			strings.TrimSpace(deviceID),
			result,
		)
	case "add", "pending", "approve", "cancel":
		return runEnrollmentCommand(args, stderr)
	case "log":
		fs := flag.NewFlagSet("mewla devices log", flag.ContinueOnError)
		fs.SetOutput(stderr)
		var stateDir, deviceID string
		var outputJSON bool
		fs.StringVar(&stateDir, "state-dir", "", "state directory for daemon identity and trusted devices")
		fs.StringVar(&deviceID, "id", "", "one device's lines only")
		fs.BoolVar(&outputJSON, "json", false, "print JSON lines")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		dir, err := auth.ResolveStorageDir(stateDir)
		if err != nil {
			return err
		}
		entries, err := deviceaudit.Read(dir, strings.TrimSpace(deviceID))
		if err != nil {
			return err
		}
		return writeDeviceAudit(os.Stdout, entries, outputJSON)
	default:
		return fmt.Errorf("unknown devices command: %s", args[0])
	}
}

// runEnrollmentCommand is "Add a browser" from this computer: add opens the
// window, the browser's person presses Pair this browser, and approve takes
// the code that browser shows.
func runEnrollmentCommand(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla devices "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	var stateDir string
	fs.StringVar(&stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	req := control.Request{Type: "enrollment_list"}
	switch args[0] {
	case "approve":
		if fs.NArg() != 1 || len(enrollment.NormalizeCode(fs.Arg(0))) != enrollment.CodeDigits {
			return fmt.Errorf("usage: mewla devices approve CODE (the %d digits the browser shows)", enrollment.CodeDigits)
		}
		req = control.Request{Type: "enrollment_approve", EnrollmentCode: fs.Arg(0)}
	case "add", "cancel":
		open := args[0] == "add"
		req = control.Request{Type: "enrollment_window", EnrollmentOpen: &open}
	}
	if args[0] != "approve" && fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	resp, err := callControl(cliConfig{stateDir: stateDir}, req)
	if err != nil {
		return err
	}
	if err := controlResponseError(resp); err != nil {
		return err
	}
	switch args[0] {
	case "approve":
		for _, item := range resp.Enrollments {
			fmt.Fprintf(os.Stdout, "approved %s\n", printableText(item.DeviceName))
		}
		return nil
	case "cancel":
		fmt.Fprintln(os.Stdout, "Add a browser is closed")
		return nil
	case "add":
		command := "mewla devices approve"
		if strings.TrimSpace(stateDir) != "" {
			command += " -state-dir " + stateDir
		}
		fmt.Fprintf(os.Stdout, "Add a browser is open until %s.\n", resp.EnrollmentWindow.ExpiresAt.Local().Format("15:04"))
		fmt.Fprintln(os.Stdout, "In the new browser, open this computer's address and press Pair this browser.")
		fmt.Fprintf(os.Stdout, "Then type the code it shows: %s CODE\n", command)
		return nil
	}
	if resp.EnrollmentWindow == nil {
		fmt.Fprintln(os.Stdout, "Add a browser is closed (mewla devices add opens it)")
		return nil
	}
	fmt.Fprintf(os.Stdout, "Add a browser is open until %s\n", resp.EnrollmentWindow.ExpiresAt.Local().Format("15:04"))
	for _, item := range resp.Enrollments {
		fmt.Fprintf(os.Stdout, "%s\t%s\tasked %s\n", printableText(item.DeviceName), printableText(item.Origin), item.CreatedAt.Local().Format("15:04:05"))
	}
	return nil
}

func writeDeviceRevokeResult(
	output io.Writer,
	deviceID string,
	result deviceRevokeResult,
) error {
	switch result.Outcome {
	case control.PersistenceApplied:
		if result.Durable {
			fmt.Fprintf(
				output,
				"Revoked device %s.\n",
				deviceID,
			)
		} else {
			fmt.Fprintf(
				output,
				"Revoked device %s; persistence was applied but directory durability is uncertain.\n",
				deviceID,
			)
		}
	case control.PersistenceVerifiedAbsent:
		if result.EarlierRequestMayHaveArrived {
			if result.Durable {
				fmt.Fprintf(
					output,
					"Device %s is not trusted; an earlier request may have applied the revocation and durable persisted absence was verified.\n",
					deviceID,
				)
			} else {
				fmt.Fprintf(
					output,
					"Device %s is not trusted; an earlier request may have applied the revocation, current absence was verified, and crash durability is uncertain.\n",
					deviceID,
				)
			}
		} else {
			if result.Durable {
				fmt.Fprintf(
					output,
					"Device %s is not trusted; durable persisted absence was verified.\n",
					deviceID,
				)
			} else {
				fmt.Fprintf(
					output,
					"Device %s is not trusted; current absence was verified and crash durability is uncertain.\n",
					deviceID,
				)
			}
		}
	default:
		return errors.New("revocation outcome is unknown")
	}
	return nil
}

// deviceControlRequestTimeout is how long one auth request to the running
// daemon gets. Pairing and revoking write a file durably (fsync, rename),
// which on Windows can take well over a second while an antivirus scans a
// freshly written file.
var deviceControlRequestTimeout = 5 * time.Second

// authOwnerWait is how long an auth CLI command waits for the daemon in all:
// one full request, and two seconds for a daemon still starting.
func authOwnerWait() time.Duration { return deviceControlRequestTimeout + 2*time.Second }

// appChannelNames is where a build came from, as people call it.
var appChannelNames = map[string]string{"github": "GitHub APK", "play": "Google Play", "app-store": "App Store", "testflight": "TestFlight"}

// deviceAppLabel is the app a device last connected with, as `mewla devices
// list` shows it: "0.4.6 android", "0.5.34 android · Google Play", or unknown for an app that did not say
// (pre-0.4 when it signed in the Expo app's way). A computer runs no app.
func deviceAppLabel(device auth.DeviceInfo) string {
	switch {
	case device.Kind == auth.DeviceKindComputer:
		return "-"
	case device.AppVersion != "":
		label := strings.TrimSpace(device.AppVersion + " " + device.AppPlatform)
		if channel := appChannelNames[device.AppChannel]; channel != "" {
			label += " · " + channel
		}
		return label
	case device.AppLegacy:
		return "unknown (pre-0.4)"
	default:
		return "unknown"
	}
}

func listDevices(stateDir string) ([]auth.DeviceInfo, error) {
	devices, _, err := listDevicesAndRemoved(stateDir)
	return devices, err
}

// listDevicesAndRemoved also gives the devices Sessions removed, with who and when.
func listDevicesAndRemoved(stateDir string) ([]auth.DeviceInfo, []auth.RemovedDevice, error) {
	retry := time.NewTicker(25 * time.Millisecond)
	defer retry.Stop()
	deadline := time.NewTimer(authOwnerWait())
	defer deadline.Stop()
	ownerResult, err := withAuthRuntimeOwnerWait(
		stateDir,
		control.Request{Type: "device_list"},
		retry.C,
		deadline.C,
		"device list was not read",
		func(manager *auth.Manager) (control.Response, error) {
			return control.Response{
				OK:             true,
				Devices:        manager.ListDevices(),
				RemovedDevices: manager.RemovedDevices(),
			}, nil
		},
	)
	if err != nil {
		return nil, nil, err
	}
	response := ownerResult.Response
	if err := controlResponseError(response); err != nil {
		return nil, nil, err
	}
	return response.Devices, response.RemovedDevices, nil
}

type deviceRevokeResult struct {
	Outcome                      control.PersistenceOutcome
	Durable                      bool
	EarlierRequestMayHaveArrived bool
}

func revokeDevice(
	stateDir string,
	deviceID string,
) (deviceRevokeResult, error) {
	retry := time.NewTicker(25 * time.Millisecond)
	defer retry.Stop()
	deadline := time.NewTimer(authOwnerWait())
	defer deadline.Stop()
	return revokeDeviceWithRuntimeOwnerWait(
		stateDir,
		deviceID,
		retry.C,
		deadline.C,
	)
}

func revokeDeviceWithRuntimeOwnerWait(
	stateDir string,
	deviceID string,
	retry <-chan time.Time,
	deadline <-chan time.Time,
) (deviceRevokeResult, error) {
	normalizedID := strings.TrimSpace(deviceID)
	ownerResult, err := withAuthRuntimeOwnerWait(
		stateDir,
		control.Request{
			Type: "device_revoke",
			ID:   normalizedID,
		},
		retry,
		deadline,
		"revocation outcome is unknown",
		func(manager *auth.Manager) (control.Response, error) {
			return revokeDeviceControlResponse(manager, normalizedID, offlineActor(control.Request{})), nil
		},
	)
	if err != nil {
		return deviceRevokeResult{Outcome: control.PersistenceUnknown}, err
	}
	response := ownerResult.Response
	if response.OK {
		if response.PersistenceOutcome != control.PersistenceApplied ||
			response.PersistenceDurable == nil {
			return deviceRevokeResult{
				Outcome: control.PersistenceUnknown,
			}, errors.New(
				"runtime owner returned success without a complete persistence result",
			)
		}
		return deviceRevokeResult{
			Outcome:                      response.PersistenceOutcome,
			Durable:                      *response.PersistenceDurable,
			EarlierRequestMayHaveArrived: ownerResult.EarlierRequestMayHaveArrived,
		}, nil
	}
	if response.Error != nil &&
		response.Error.Code == "device_not_found" {
		if response.PersistenceOutcome !=
			control.PersistenceVerifiedAbsent ||
			response.PersistenceDurable == nil {
			return deviceRevokeResult{
				Outcome: control.PersistenceUnknown,
			}, errors.New(
				"runtime owner returned device_not_found without a complete durability result",
			)
		}
		return deviceRevokeResult{
			Outcome:                      control.PersistenceVerifiedAbsent,
			Durable:                      *response.PersistenceDurable,
			EarlierRequestMayHaveArrived: ownerResult.EarlierRequestMayHaveArrived,
		}, nil
	}
	return deviceRevokeResult{
		Outcome: control.PersistenceUnknown,
	}, controlResponseError(response)
}

type authRuntimeOwnerResult struct {
	Response                     control.Response
	EarlierRequestMayHaveArrived bool
}

func withAuthRuntimeOwnerWait(
	stateDir string,
	request control.Request,
	retry <-chan time.Time,
	deadline <-chan time.Time,
	unknownOutcome string,
	offline func(manager *auth.Manager) (control.Response, error),
) (authRuntimeOwnerResult, error) {
	resolvedStateDir, err := auth.ResolveStorageDir(stateDir)
	if err != nil {
		return authRuntimeOwnerResult{}, err
	}
	socketPath, err := control.DefaultSocketPath(resolvedStateDir)
	if err != nil {
		return authRuntimeOwnerResult{}, err
	}
	var lastCallErr error
	var earlierRequestMayHaveArrived bool
	for {
		callResult, callErr := control.CallWithTimeoutResult(
			socketPath,
			request,
			deviceControlRequestTimeout,
		)
		if callErr == nil {
			return authRuntimeOwnerResult{
				Response:                     callResult.Response,
				EarlierRequestMayHaveArrived: earlierRequestMayHaveArrived,
			}, nil
		}
		earlierRequestMayHaveArrived =
			earlierRequestMayHaveArrived ||
				callResult.RequestMayHaveArrived
		lastCallErr = callErr

		lifecycleLock, acquired, lockErr :=
			control.TryAcquireLifecycleLock(resolvedStateDir)
		if lockErr != nil {
			return authRuntimeOwnerResult{
				EarlierRequestMayHaveArrived: earlierRequestMayHaveArrived,
			}, lockErr
		}
		if acquired {
			defer lifecycleLock.Close()
			socketInfo, statErr := os.Lstat(socketPath)
			if statErr == nil &&
				socketInfo.Mode()&os.ModeSocket == 0 {
				return authRuntimeOwnerResult{
					EarlierRequestMayHaveArrived: earlierRequestMayHaveArrived,
				}, fmt.Errorf(
					"daemon control path is not a socket: %s",
					socketPath,
				)
			}
			if statErr != nil &&
				!errors.Is(statErr, os.ErrNotExist) {
				return authRuntimeOwnerResult{
					EarlierRequestMayHaveArrived: earlierRequestMayHaveArrived,
				}, fmt.Errorf(
					"inspect daemon control socket: %w",
					statErr,
				)
			}
			manager, managerErr := auth.NewManager(resolvedStateDir)
			if managerErr != nil {
				return authRuntimeOwnerResult{
					EarlierRequestMayHaveArrived: earlierRequestMayHaveArrived,
				}, managerErr
			}
			response, offlineErr := offline(manager)
			return authRuntimeOwnerResult{
				Response:                     response,
				EarlierRequestMayHaveArrived: earlierRequestMayHaveArrived,
			}, offlineErr
		}

		select {
		case <-retry:
			continue
		case <-deadline:
			result := authRuntimeOwnerResult{
				EarlierRequestMayHaveArrived: earlierRequestMayHaveArrived,
			}
			if errors.Is(lastCallErr, os.ErrDeadlineExceeded) {
				return result, fmt.Errorf(
					"%s did not answer within %s; %s. Restart it with: mewla restart (%w)",
					runningMewlaName(resolvedStateDir),
					deviceControlRequestTimeout,
					unknownOutcome,
					lastCallErr,
				)
			}
			return result, fmt.Errorf(
				"daemon runtime owner is active but its control socket is unavailable; %s: %w",
				unknownOutcome,
				lastCallErr,
			)
		}
	}
}

// stringListFlag collects a repeatable string flag in order.
type stringListFlag []string

func (values *stringListFlag) String() string { return strings.Join(*values, ", ") }

func (values *stringListFlag) Set(value string) error {
	*values = append(*values, value)
	return nil
}

// besideInstalledMewla says this daemon runs beside the Mewla installed on this
// computer (MEWLA_BESIDE_INSTALLED=1: Mewla Dev sets it for the daemon it
// starts on its own state). The computer-wide setup is that Mewla's: this one
// never registers Chrome's native host (Chrome has one manifest, pointing at
// one Mewla), never installs cloud CLIs, reads the computer's cloud
// profiles or checks them with their clouds, and leaves the person's Codex and
// Claude Code settings alone (machineConfigPaths).
func besideInstalledMewla() bool {
	return os.Getenv("MEWLA_BESIDE_INSTALLED") == "1"
}

// shellWord quotes s as one word for /bin/sh.
func shellWord(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// currentLinkRoute is this computer's Mewla Relay route as a pairing link names
// it: remote access's when it is on, else the self-hosted relay.json's.
func currentLinkRoute(authManager *auth.Manager, linkConfigPath string) (server.LinkRoute, bool) {
	stateDir := authManager.StorageDir()
	var config link.ConnectorConfig
	if remoteConfig, ok, err := remote.LoadRemote(stateDir); err == nil && ok {
		connector, err := remote.ConnectorConfig(stateDir, remoteConfig, authManager)
		if err != nil {
			return server.LinkRoute{}, false
		}
		config = connector
	} else if selfHosted, _, enabled, err := loadOptionalLinkConfig(stateDir, linkConfigPath); err == nil && enabled {
		config = selfHosted
	} else {
		return server.LinkRoute{}, false
	}
	identity, err := link.LoadOrCreateTransportIdentity(stateDir, link.RelayDomains(config))
	if err != nil {
		return server.LinkRoute{}, false
	}
	return server.LinkRoute{RouteID: identity.RouteID, TransportPin: identity.SPKISHA256, Candidates: link.RouteCandidates(config, identity)}, true
}

// machineConfigPaths are the Codex config and Claude Code settings the
// machine-level gateway is projected into. A daemon run for a test beside the
// person's own (MEWLA_NO_CONFIG_TAKEOVER=1, or Mewla Dev's) leaves the person's
// alone: they belong to the person's daemon, whose entry in Codex's config a
// second one takes for a leftover and removes. A CODEX_HOME of its own is still projected,
// so its Codex Sessions start the way the person's do.
func machineConfigPaths() (codexConfig, claudeSettings string) {
	codexConfig, claudeSettings = modelprofiles.DefaultCodexConfigPath(), modelprofiles.DefaultClaudeSettingsPath()
	if strings.TrimSpace(os.Getenv("MEWLA_NO_CONFIG_TAKEOVER")) == "" && !besideInstalledMewla() {
		return codexConfig, claudeSettings
	}
	home, _ := os.UserHomeDir()
	own := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	if own == "" || home == "" || filepath.Clean(own) == filepath.Join(home, ".codex") {
		codexConfig = ""
	}
	return codexConfig, ""
}

// startupStages times the daemon's start, from its process's start (an in-place
// restart's exec included) to listening: phones cannot connect meanwhile, and
// the owner's dev daemon restarts on every Go save (18 s down measured 12-11).
type startupStages struct {
	last  time.Time
	parts []string
}

func newStartupStages(start time.Time) *startupStages { return &startupStages{last: start} }

// mainAt is when main began: the process's start until then is its init.
var mainAt time.Time

// mark ends the stage since the last mark and names it.
func (s *startupStages) mark(name string) { s.markAt(name, time.Now()) }

// markAt ends the stage at the given time and names it.
func (s *startupStages) markAt(name string, at time.Time) {
	s.parts = append(s.parts, name+"="+at.Sub(s.last).Round(10*time.Millisecond).String())
	s.last = at
}

func (s *startupStages) String() string { return strings.Join(s.parts, " ") }

// writeDeviceAudit prints the device audit, one line an entry: time, what,
// which device, from where, and the rest. What a browser sent is printed
// without control characters.
func writeDeviceAudit(w io.Writer, entries []deviceaudit.Entry, outputJSON bool) error {
	for _, entry := range entries {
		if outputJSON {
			if err := json.NewEncoder(w).Encode(entry); err != nil {
				return err
			}
			continue
		}
		who := strings.Join(nonEmptyWords(printableText(entry.Name), entry.DeviceID), " ")
		where := strings.Join(nonEmptyWords(entry.IP, entry.Via), " via ")
		by := ""
		if entry.By != "" {
			by = "by " + printableText(entry.By)
		}
		fields := nonEmptyWords(entry.At.Local().Format("2006-01-02 15:04:05"), entry.Event, who, where, by, printableText(entry.Detail), printableText(entry.UserAgent))
		if _, err := fmt.Fprintln(w, strings.Join(fields, "\t")); err != nil {
			return err
		}
	}
	return nil
}

func nonEmptyWords(values ...string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			out = append(out, value)
		}
	}
	return out
}

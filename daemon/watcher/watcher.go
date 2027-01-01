package watcher

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/agysession"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/lazyre"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/gc"
	"github.com/daoleno/mewla/daemon/ghosttyvt"
	"github.com/daoleno/mewla/daemon/hostdeps"
	"github.com/daoleno/mewla/daemon/platform"
	"github.com/daoleno/mewla/daemon/sessionhost"
	"github.com/daoleno/mewla/daemon/shellquote"
	"github.com/google/uuid"
)

const sendInputChunkBytes = 1024

const initialInputReadyTimeout = 8 * time.Second
const codexInputStartupStallTimeout = 30 * time.Second

// Claude Code can spend several seconds rendering its first TUI (especially
// after a cold install/update). Keep this bounded, but long enough that the
// ready pane is not mistaken for a failed spawn.
const claudeInputReadyTimeout = 20 * time.Second
const grokInputReadyTimeout = 15 * time.Second
const piInputReadyTimeout = 15 * time.Second
const openCodeInputReadyTimeout = 15 * time.Second

// Recent Codex panes keep the current composer and model/context footer
// visible after the one-time banner has scrolled away. The pair is current UI
// evidence; either shape alone is too easy to confuse with pane history.
var codexComposerReadyRe = lazyre.New(`(?m)^[\t \x{00A0}]*›(?:[\t \x{00A0}]|$)`)
var codexFooterReadyRe = lazyre.New(`(?im)^[\t \x{00A0}]*(?:model:\s*)?gpt-[a-z0-9_.-]+(?:\s+[a-z0-9_.-]+)?\s*[·•][^\n]*(?:\d+%\s*(?:context\s*)?left|context\s+left)\b`)

// Claude Code TUI ready (observed on 2.1.214 / probe @224): numeric version
// header, empty composer line (❯), plus one permission/mode footer.
// Distinguishes ready state from startup/loading/safety screens. Version
// matcher is intentionally not pinned to major version 2.
//
// Empty composers are often "❯" + U+00A0. Recent Claude versions also render
// a built-in suggestion such as `❯ Try "fix lint errors"` in the empty
// composer, and after a provider error it shows `❯ Resend your message to try
// again` there (captured live 2026-11-23 after 429s; `Once fixed, resend your
// message` after a 403). Go regexp \s does not match NBSP, so claudeComposerRe lists it
// explicitly while accepting only this fixed placeholder shape, not arbitrary
// nonempty drafts.
var claudeHeaderRe = lazyre.New(`Claude Code v?\d+\.\d+\.\d+`)
var claudeComposerRe = lazyre.New(`(?m)^[\t \x{00A0}]*❯(?:[\t \x{00A0}]*(?:Try[\t ]+(?:"[^"\n]+"|“[^”\n]+”|'[^'\n]+')|Resend your message to try again|Once fixed, resend your message))?[\t \x{00A0}]*$`)

// The footer wraps at narrow worker panes, so the two footer tokens may land
// on adjacent lines. Keep the span bounded to the current footer and require
// a mode token plus its keyboard affordance; arbitrary pane text cannot pass.
// Auto mode is still a mode a person can choose, so its footer must count too.
var claudeModeFooterRe = lazyre.New(`(?is)(bypass permissions|manual mode|auto mode)[\s\S]{0,160}(shift\+tab|shortcuts|\?)`)
var claudeBlockedOverlayRe = lazyre.New(`(?is)(select a model|choose a model|loading|starting claude|trust (?:this|the contents)|press enter to continue|sign[ -]?in|api key|permission required|connection refused|reconnect(?:ing|ed)?|retrying|esc to interrupt|(?:^|\n)\s*(?:working|thinking)\.{0,3})`)

// Grok TUI ready: model/footer chrome plus the empty/ready composer prompt glyph.
var grokChromeReadyRe = lazyre.New(`(?im)(\bgrok\s+[0-9]|always-approve|enter\s*:\s*send|shift\+tab:mode)`)
var grokPromptReadyRe = lazyre.New(`(?m)[│┃]\s*❯|^\s*❯`)

// Pi TUI ready (captured 0.73.1): version header, paired empty editor rules, and
// a footer with cwd/usage/model. Overlays and changelog floods are not ready.
var piVersionRe = lazyre.New(`(?im)\bpi\s+v\d+\.\d+\.\d+\b`)
var piEditorBorderRe = lazyre.New(`(?m)^─{16,}$`)
var piChromeRe = lazyre.New(`(?im)(escape interrupt|/ commands|! bash)`)

// Once pi has done a turn, what it used comes first ("↑2 ↓2 0.0%/128k (auto)").
var piFooterRe = lazyre.New(`(?im)^\s*(?:[^\s─]\S*[^\S\n]+)*\d+(?:\.\d+)?%/\S+\s+\([^\n)]*\)[^\n]*[·•]\s*\S+\s*$`)
var piProjectTrustTitleRe = lazyre.New(`(?im)^\s*Trust project folder\?\s*$`)
var piBlockedOverlayRe = lazyre.New(`(?im)(select a model|choose a model|model picker|sign[ -]?in|log[ -]?in|authentication required|api key|oauth|permission required|press enter to confirm|working\.\.\.|thinking\.\.\.)`)

// OpenCode TUI ready: empty composer placeholder, agent/model line, and idle
// footer chrome. Two footer shapes are accepted, both anchored to a filesystem
// path at line start so arbitrary pane text cannot pass:
//
//   - 1.18.13 legacy: cwd/path left and semver right.
//   - 1.18.15 current (captured live 2026-08-08): cwd/path left and
//     "ctrl+p commands" right; the semver was dropped from the idle footer.
//     The busy footer ("esc interrupt ... ctrl+p commands") does not start
//     with a path, so it is never accepted as ready.
//
// openCodeFooterPathPrefix admits the home-directory abbreviation "~" as well
// as ~/, absolute, relative, and drive paths: the real Calendar cwd
// /home/daoleno renders as a bare "~" in the 1.18.15 idle footer
// (captured live 2026-08-08 occurrence d9ff47a4), e.g.
//
//	~                                                                    1.18.15
//
// Model overlays are not ready. Do not treat arbitrary pane semver (tool
// output, deps) as OpenCode's version footer.
var openCodeComposerPlaceholderRe = lazyre.New(`(?im)Ask anything(?:\.\.\.|\x{2026})`)
var openCodeAgentLineRe = lazyre.New(`(?im)\b(Build|Plan|Ask)\b[^\n]*[·•]`)
var openCodeFooterPathPrefix = `(?:~|/|\.{1,2}/|[A-Za-z]:\\)`
var openCodeVersionFooterRe = lazyre.New(`(?m)^\s*` + openCodeFooterPathPrefix + `\S*(?:\s+\S+)*?\s{2,}\d+\.\d+\.\d+\s*$`)
var openCodeIdleFooterRe = lazyre.New(`(?m)^\s*` + openCodeFooterPathPrefix + `\S*(?:\s+\S+)*?\s{2,}ctrl\+p\s+commands\s*$`)
var openCodeBlockedOverlayRe = lazyre.New(`(?im)(connect provider|sign in|permission required|select a model|choose a model|trust this)`)

type targetProcessIdentity struct {
	Command         string
	PanePID         int
	PaneStart       int64
	ForegroundID    int
	ForegroundStart int64
	ProcessID       int
	ProcessStart    int64
}

// OwnedGeneration is the exact durable-marker, pane, and provider-process
// generation for a Mewla-owned target. Read-only control uses the target proof;
// mutation paths additionally compare it with the canonical Turn generation.
type OwnedGeneration struct {
	SessionID       string
	Generation      string
	ProcessIdentity string
	PaneGeneration  string
}

// InputReceiptForGeneration derives a stable receipt from the exact owned
// provider generation selected for a readiness-bounded startup admission.
type InputReceiptForGeneration func(OwnedGeneration) string

func (identity targetProcessIdentity) valid() bool {
	return strings.TrimSpace(identity.Command) != "" &&
		identity.PanePID > 0 &&
		identity.PaneStart > 0 &&
		identity.ForegroundID > 0 &&
		identity.ForegroundStart > 0 &&
		identity.ProcessID > 0 &&
		identity.ProcessStart > 0
}

func (identity targetProcessIdentity) equal(other targetProcessIdentity) bool {
	return identity.valid() && other.valid() && identity == other
}

// Poll observation seams are kept on each Watcher so deterministic tests and
// embedded instances cannot change another watcher's target view.
func guardTargetIdentity(
	resolver func(string) (targetProcessIdentity, bool),
	target string,
	expected targetProcessIdentity,
) error {
	current, ok := resolver(target)
	if !ok || !current.equal(expected) {
		// What moved, so a refused input can be explained from the log.
		logger.Warn("provider identity changed before input", "target", target, "resolved", ok, "expected", fmt.Sprintf("%+v", expected), "now", fmt.Sprintf("%+v", current))
		return fmt.Errorf("target provider process identity changed; terminal mutation was not sent")
	}
	return nil
}

func resolveTargetIdentityWhenReady(
	resolver func(string) (targetProcessIdentity, bool),
	target string,
	commandHint string,
) (targetProcessIdentity, bool) {
	return resolveTargetIdentityWhenReadyTimeout(
		resolver,
		target,
		commandHint,
		inputReadyTimeout(strings.TrimSpace(commandHint)),
	)
}

func resolveTargetIdentityWhenReadyTimeout(
	resolver func(string) (targetProcessIdentity, bool),
	target string,
	commandHint string,
	timeout time.Duration,
) (targetProcessIdentity, bool) {
	identity, known, _ := resolveTargetIdentityLaunching(resolver, target, commandHint, timeout, nil, nil)
	return identity, known
}

// launchShellPromptInterval bounds how often a pane still in its launch shell
// is inspected for a prompt that would hold the launch.
const launchShellPromptInterval = 250 * time.Millisecond

// resolveTargetIdentityLaunching is resolveTargetIdentityWhenReadyTimeout that
// also reports whether the wait ended with the pane still in its transient
// launch shell. That shell has not reached the provider yet, which makes the
// outcome a not-ready one rather than an unprovable identity. onLaunchShell,
// when set, sees each launch-shell observation at most every
// launchShellPromptInterval so the caller can clear a prompt holding the shell.
func resolveTargetIdentityLaunching(
	resolver func(string) (targetProcessIdentity, bool),
	target string,
	commandHint string,
	timeout time.Duration,
	onLaunchShell func(targetProcessIdentity),
	ended func() bool,
) (identity targetProcessIdentity, known bool, stillLaunching bool) {
	deadline := time.Now().Add(timeout)
	expectedExecutable := commandExecutableBase(strings.TrimSpace(commandHint))
	var previous targetProcessIdentity
	var lastLaunchShellCheck time.Time
	stable := 0
	for {
		if identity, ok := resolver(target); ok {
			resolvedExecutable := commandExecutableBase(identity.Command)
			if expectedExecutable != "" &&
				resolvedExecutable != expectedExecutable &&
				IsTransientLaunchShell(resolvedExecutable) {
				previous = targetProcessIdentity{}
				stable = 0
				stillLaunching = true
				if onLaunchShell != nil && time.Since(lastLaunchShellCheck) >= launchShellPromptInterval {
					lastLaunchShellCheck = time.Now()
					onLaunchShell(identity)
				}
				if !time.Now().Before(deadline) {
					return targetProcessIdentity{}, false, true
				}
				time.Sleep(25 * time.Millisecond)
				continue
			}
			stillLaunching = false
			if identity.equal(previous) {
				stable++
			} else {
				previous = identity
				stable = 1
			}
			if stable >= 2 {
				return identity, true, false
			}
		} else {
			// A momentary gap (the shell exec'ing the provider) leaves the
			// pane's launch state as last observed.
			previous = targetProcessIdentity{}
			stable = 0
			if ended != nil && ended() {
				return targetProcessIdentity{}, false, false
			}
		}
		if !time.Now().Before(deadline) {
			return targetProcessIdentity{}, false, stillLaunching
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// resolveLaunchIdentity waits for a newly launched provider's identity. A pane
// held by a launch-shell prompt (a login shell asking its new-user questions,
// say) is cleared so the launch can proceed. When the budget ends with the
// pane still in its launch shell the returned error is the retryable
// not-ready outcome; the provider never ran, so nothing may be typed into it.
func (w *Watcher) resolveLaunchIdentity(
	sessionID, command, receipt string,
	timeout time.Duration,
) (targetProcessIdentity, error) {
	// A program that already ended has no identity to wait for: say so at
	// once rather than when the wait runs out.
	var lastEndedCheck time.Time
	ended := false
	resolver := func(target string) (targetProcessIdentity, bool) {
		identity, ok := w.targetForSession(target)
		if !ok && time.Since(lastEndedCheck) >= launchShellPromptInterval {
			lastEndedCheck = time.Now()
			ended = w.SessionExited(target)
		}
		return identity, ok
	}
	answered := map[string]bool{}
	identity, known, stillLaunching := resolveTargetIdentityLaunching(
		resolver, sessionID, command, timeout,
		func(shell targetProcessIdentity) {
			w.answerLaunchShellPrompt(sessionID, shell, resolver, answered)
		},
		func() bool { return ended },
	)
	if known {
		return identity, nil
	}
	if ended {
		return targetProcessIdentity{}, definitelyNotSubmitted(receipt, ErrSessionEnded)
	}
	if stillLaunching {
		return targetProcessIdentity{}, definitelyNotSubmitted(receipt, w.launchShellHolds(sessionID, command))
	}
	return targetProcessIdentity{}, definitelyNotSubmitted(receipt, fmt.Errorf("target provider could not be proven"))
}

// answerLaunchShellPrompt answers a question the launch shell's startup files
// ask before the program runs (zsh's new-user wizard, Oh My Zsh's update
// question) with the key that changes nothing, once per question: answered
// keeps which were. A question it does not know is left for
// launchShellHolds to name.
func (w *Watcher) answerLaunchShellPrompt(
	sessionID string,
	shell targetProcessIdentity,
	resolver func(string) (targetProcessIdentity, bool),
	answered map[string]bool,
) {
	_, capturePane, _ := w.pollReaders()
	content, alive, _ := capturePane(sessionID)
	if !alive {
		return
	}
	name, key := launchShellPrompt(content)
	if name == "" || answered[name] {
		return
	}
	if guardTargetIdentity(resolver, sessionID, shell) != nil {
		return
	}
	if w.sessions().sendKeys(sessionID, key) == nil {
		answered[name] = true
		logger.Info("answered a launch shell's startup question", applog.Session(sessionID), "question", name, "answer", key)
	}
}

// launchShellHoldsLineMax bounds the screen line a not-ready error quotes.
const launchShellHoldsLineMax = 200

// launchShellHolds is the not-ready error of a launch whose shell never
// started the program: it quotes the last line the shell drew, which is what
// it waits on when its startup files ask something (12-12: an Oh My Zsh update
// question read only as "agent input not ready").
func (w *Watcher) launchShellHolds(sessionID, command string) error {
	base := fmt.Errorf("%w for %q", ErrWorkerInputNotReady, command)
	_, capturePane, _ := w.pollReaders()
	content, _, _ := capturePane(sessionID)
	tail := lastNonEmptyLines(content, 1)
	if len(tail) == 0 {
		return fmt.Errorf("%w: its login shell had not started %s and drew nothing", base, commandExecutableBase(command))
	}
	line := tail[0]
	if runes := []rune(line); len(runes) > launchShellHoldsLineMax {
		line = string(runes[:launchShellHoldsLineMax]) + "…"
	}
	return fmt.Errorf("%w: its login shell had not started %s; the shell's screen ends with %q", base, commandExecutableBase(command), line)
}

// IsTransientLaunchShell reports a command that is a shell and nothing more,
// as a Session's is while it starts the program it was made for.
func IsTransientLaunchShell(command string) bool {
	switch normalizeCommand(command) {
	case "sh", "bash", "dash", "fish", "zsh":
		return true
	default:
		return false
	}
}

// SessionEvent represents a state change or output update for an agent.
type SessionEvent struct {
	Type     string               `json:"type"`
	WorkerID string               `json:"worker_id"`
	Worker   *classifier.Worker   `json:"worker,omitempty"`
	Workers  []*classifier.Worker `json:"workers,omitempty"`
	Lines    []string             `json:"lines,omitempty"`
	OldState string               `json:"old,omitempty"`
	NewState string               `json:"new,omitempty"`
	TurnID   string               `json:"-"`
}

type providerActivitySignal struct {
	ID        string
	Status    string
	StartedAt int64
	SettledAt int64
	Probe     ProviderProbeState
}

func providerActivitySignalFor(observation ProviderActivityObservation) providerActivitySignal {
	return providerActivitySignal{
		ID:        strings.TrimSpace(observation.ID),
		Status:    strings.TrimSpace(observation.Status),
		StartedAt: observation.StartedAt.UTC().UnixNano(),
		SettledAt: observation.SettledAt.UTC().UnixNano(),
		Probe:     observation.ProbeState,
	}
}

// Watcher monitors Mewla's Sessions and classifies agent states.
type Watcher struct {
	idle              idleTracker
	promptEnrich      promptEnrichment
	unasked           unaskedDialogs
	showings          promptShowings
	quickTunnels      *serviceTunnels
	tunnelResolveHost func(context.Context, string) ([]net.IPAddr, error)
	pollInterval      time.Duration
	workers           map[string]*classifier.Worker
	workerOrder       []string
	prevContent       map[string]string
	hidden            map[string]bool
	startPins         map[string]startPin
	delegated         map[string]bool
	// stopping: the daemon is stopping or restarting (stopping.go).
	stopping         atomic.Bool
	activityProbe    classifier.ActivityProbe
	executorResolver func(command string) string
	// turnCommandScope names the turn a keystroke Stop interrupts, for
	// ending the commands it started (turn_commands.go).
	turnCommandScope      func(sessionID string) (TurnCommandScope, bool)
	launchAdapter         func(executorID, command string) (agentevents.Launch, error)
	hiddenLaunchAdapter   func(executorID, command string) (agentevents.Launch, error)
	relaunchAdapter       func(executorID, command, control string) (agentevents.Launch, error)
	sessionObservers      []func(SessionEvent)
	providerActivityProbe ProviderActivityProbe
	agentTools            func(command string, worker bool) string
	agentLaunchGate       func(command string) error
	nextEpoch             int64
	snapshotReady         bool
	snapshotReadyCh       chan struct{}
	eventMu               sync.Mutex       // serialize projection publication without holding mu under backpressure
	inventoryMu           sync.Mutex       // register resource ownership after in-flight inventory/reconciliation
	workerEpoch           map[string]int64 // per-agent generation for lock-free probe apply
	turnLedger            TurnLedger
	pollSources           *PollSources            // test-only seam (SetPollSources); production is nil
	ledgerTurns           map[string]TurnSnapshot // projection cache of the canonical ledger, never a truth owner
	appliedFactIDs        map[string]string       // session -> last applied provider FactID (skip identical applies)
	// handed is the newest message handed to a delegated Session, and
	// handedOver the finished turn it is shown instead of (handed_prompt.go).
	handed           map[string]*handedPrompt
	handedOver       map[string]string
	ledgerTurnReadAt map[string]time.Time        // TTL for authoritative ledger re-reads
	probeLossSince   map[string]probeLossState   // session -> current turn loss streak
	gates            map[string]promptGate       // session -> the pane prompt filed to the ledger as a blocked turn
	latePrompts      map[string]latePrompt       // session -> the dialog seen on it while it had no live turn
	approvalHolds    func(sessionID string) bool // whether a permission hook holds the Session's dialog
	recovery         *turnRecoverySupervisor
	recoveryOnce     sync.Once
	relaunch         *agentRelaunchSupervisor
	relaunchOnce     sync.Once
	// providerAvailability is each agent family's provider outage state
	// (provider_availability.go), fed by every provider observation.
	providerAvailability *providerAvailability
	availabilityOnce     sync.Once
	providerSignals      map[string]providerActivitySignal
	// tmuxScratchDir is the private TMUX_TMPDIR of agent Sessions: a plain
	// tmux an agent runs keeps its server there, never on the person's own
	// tmux server.
	tmuxScratchDir string
	// privateTmuxDirFailed logs a missing private TMUX_TMPDIR once, not every
	// poll.
	privateTmuxDirFailed atomic.Bool
	// managedServicesPath is the persisted explicit registry for
	// Agent-retained persistent services (user systemd units). Empty means
	// persistent discovery is disabled; Session discovery is unaffected.
	managedServicesPath string
	// managedMu serializes registry read-modify-write cycles. The local
	// control server handles requests concurrently; without it two
	// registrations can read the same file and one update silently wins.
	// It never covers systemctl/proc IO, only the file RMW.
	managedMu sync.Mutex
	// Test-only seams for persistent service discovery; production leaves
	// them nil and queries live user systemd, /proc cgroups and ss.
	systemctlShowFn systemctlShowFunc
	procCgroupFn    procCgroupFunc
	procUIDFn       procUIDFunc
	listSocketsFn   func() ([]listeningSocket, error)
	servicePanesFn  func() ([]servicePane, error)
	// managedDiscoveryFn replaces persistent resolution wholesale in tests
	// (see SetManagedDiscoveryFunc). Production leaves it nil.
	managedDiscoveryFn func(claimed map[string]bool, interfaces []SessionServiceInterface) []SessionService
	mu                 sync.RWMutex
	events             chan SessionEvent
	// pending holds events that found events full, in order. A pump drains
	// it, so publishing never waits on the consumer.
	pendingMu      sync.Mutex
	pending        []SessionEvent
	pendingPumping bool
	resources      delegatedResourceManager
	backend        sessionBackend // runs the Sessions; see sessionBackend
	// remote runs this computer's Sessions on other computers; remoteWorkers
	// is their projection, as the other computer last reported it (remote.go).
	remote        RemoteSessions
	remoteWorkers map[string]*classifier.Worker
	// lentTo names the computer whose Brain owns a Session this computer
	// runs for it ("" for this computer's own); see SetLentOwner.
	lentTo func(sessionID string) (owner, sharedID string)
	// lentPasses reads each other computer's Sessions beside the poll, by owner
	// (lent_poll.go).
	lentPasses map[string]*lentPass
	// rows keeps the Sessions' rows across restarts (session_rows.go).
	rows *sessionRows
	// endedCloser closes a person's Session whose program ended (ended_sessions.go);
	// endedClosing holds the ones being closed.
	endedCloser           func(sessionID string) error
	endedClosing          map[string]bool
	sessionInput          *sessionInputOwner
	screens               *paneScreens
	targetProcessResolver func(string) (targetProcessIdentity, bool)
	targetCommandResolver func(string) (string, bool)
	// Poll and input readers are owned by the watcher instance. Keeping these
	// seams local prevents one test or embedded watcher from changing another
	// watcher's Session view while a poll or mutation is in flight.
	listPanes         func() ([]sessionPane, error)
	capturePane       func(string) (string, bool, int)
	snapshotProcesses func() map[int]processInfo
	submitSleep       func(time.Duration)
	// targetOwnershipResolver is a test-only seam for host-free input tests.
	// Production leaves it nil and proves the pane-local durable marker.
	targetOwnershipResolver func(string) (bool, error)
	admissionNow            func() time.Time
	admissionSleep          func(time.Duration)
	admissionTimeout        func(string) time.Duration
	pollNow                 func() time.Time
}

// New creates a Watcher that polls Mewla's Sessions at the given interval. It
// runs none until SetSessionHost gives it a session host.
func New(pollInterval time.Duration) *Watcher {
	w := &Watcher{
		pollInterval:     pollInterval,
		workers:          make(map[string]*classifier.Worker),
		prevContent:      make(map[string]string),
		hidden:           make(map[string]bool),
		delegated:        make(map[string]bool),
		workerEpoch:      make(map[string]int64),
		ledgerTurns:      make(map[string]TurnSnapshot),
		appliedFactIDs:   make(map[string]string),
		ledgerTurnReadAt: make(map[string]time.Time),
		probeLossSince:   make(map[string]probeLossState),
		gates:            make(map[string]promptGate),
		providerSignals:  make(map[string]providerActivitySignal),
		events:           make(chan SessionEvent, 100),
		snapshotReadyCh:  make(chan struct{}),
		resources:        noopDelegatedResourceManager{},
		submitSleep:      time.Sleep,
	}
	// The production session input IO and poll sources are the backend's,
	// bound to this watcher.
	w.backend = &hostBackend{w: w}
	w.sessionInput = newSessionInputOwner(w.sessions().inputIO())
	w.screens = newPaneScreens()
	w.listPanes = w.sessions().listOwned
	w.capturePane = w.capturePaneContent
	w.snapshotProcesses = func() map[int]processInfo {
		return w.screens.processes(func() map[int]processInfo { return snapshotProcessesNear(w.screens.paneRoots()) })
	}
	return w
}

func (w *Watcher) pollReaders() (func() ([]sessionPane, error), func(string) (string, bool, int), func() map[int]processInfo) {
	w.mu.RLock()
	list, capture, snapshot := w.listPanes, w.capturePane, w.snapshotProcesses
	w.mu.RUnlock()
	return list, capture, snapshot
}

type probeLossState struct {
	turnID string
	since  time.Time
}

// paneObservation is the immutable result of one Session inventory/capture pass.
// Keeping capture data separate from ledger mutation makes the polling boundary
// explicit and allows tests to exercise observation without a live reducer.
type paneObservation struct {
	win        sessionPane
	content    string
	alive      bool
	deadStatus int
	lines      []string
}

type preparedPollWorker struct {
	id                string
	epoch             int64
	workerSnap        classifier.Worker
	content           string
	lines             []string
	alive             bool
	deadStatus        int
	exitSignal        string    // the signal that ended the program itself, if any
	exitedAt          time.Time // when the program ended
	panePID           int
	classified        classifier.WorkerState
	classifiedSummary string
	oldState          classifier.WorkerState
	contentChanged    bool
	existed           bool
	exists            bool
	prev              string
	previousMetadata  workerMetadataSnapshot
	now               time.Time
}

type probedPollWorker struct {
	preparedPollWorker
	activity   classifier.ActivitySignal
	provider   ProviderActivityObservation
	turn       TurnSnapshot
	hasTurn    bool
	turnErr    error
	overTurnID string
	pending    []InputAdmission
	// asleepUntil is set while the agent's running turn sleeps by its choice.
	asleepUntil time.Time
}

func observePanes(
	windows []sessionPane,
	capture func(string) (string, bool, int),
) []paneObservation {
	observations := make([]paneObservation, 0, len(windows))
	for _, win := range windows {
		content, alive, deadStatus := capture(win.target)
		observations = append(observations, paneObservation{
			win:        win,
			content:    content,
			alive:      alive,
			deadStatus: deadStatus,
			lines:      strings.Split(content, "\n"),
		})
	}
	return observations
}

// targetIsDurablyOwned requires an existing target that Mewla's session host
// runs.
func (w *Watcher) targetIsDurablyOwned(target string) (bool, error) {
	if w == nil {
		return false, nil
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return false, nil
	}
	w.mu.RLock()
	resolver := w.targetOwnershipResolver
	w.mu.RUnlock()
	if resolver != nil {
		return resolver(target)
	}
	present, owned, err := w.sessions().probeOwnership(target)
	return present && owned, err
}

// SetTurnLedger installs the canonical per-turn ledger. The watcher applies
// provider/control/liveness facts through it and projects Session state from
// its snapshots; it holds no competing lifecycle state machine.
func (w *Watcher) SetTurnLedger(ledger TurnLedger) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.turnLedger = ledger
	if w.sessionInput != nil {
		w.sessionInput.ledger = ledger
	}
}

// sessions is the Session backend. A Watcher built without New gets the one
// New would give it: a session host it has no address for, which runs
// nothing.
func (w *Watcher) sessions() sessionBackend {
	if w.backend != nil {
		return w.backend
	}
	return &hostBackend{w: w}
}

func (w *Watcher) sessionInputOwner() *sessionInputOwner {
	w.mu.RLock()
	owner := w.sessionInput
	w.mu.RUnlock()
	return owner
}

func targetIdentityResolverFromCommandResolver(
	resolver func(string) (string, bool),
) func(string) (targetProcessIdentity, bool) {
	return func(target string) (targetProcessIdentity, bool) {
		command, ok := resolver(target)
		command = strings.TrimSpace(command)
		if !ok || command == "" {
			return targetProcessIdentity{}, false
		}
		// Tests and embedders can replace the authoritative resolver without
		// requiring a live process table. Production leaves it nil and receives
		// the real pane/process identity from resolveTargetProcessIdentity.
		return targetProcessIdentity{
			Command:         command,
			PanePID:         1,
			PaneStart:       1,
			ForegroundID:    1,
			ForegroundStart: 1,
			ProcessID:       1,
			ProcessStart:    1,
		}, true
	}
}

func (w *Watcher) targetForSession(sessionID string) (targetProcessIdentity, bool) {
	identity, known, _ := w.targetForSessionProbe(sessionID)
	return identity, known
}

func (w *Watcher) targetForSessionProbe(sessionID string) (targetProcessIdentity, bool, error) {
	if w == nil {
		return targetProcessIdentity{}, false, ErrOwnershipProbeUnavailable
	}
	sessionID = strings.TrimSpace(sessionID)
	w.mu.RLock()
	_, listed := w.workers[sessionID]
	identityResolver := w.targetProcessResolver
	resolver := w.targetCommandResolver
	w.mu.RUnlock()
	durablyOwned, err := w.targetIsDurablyOwned(sessionID)
	if err != nil {
		return targetProcessIdentity{}, false, errors.Join(ErrOwnershipProbeUnavailable, err)
	}
	if !durablyOwned {
		return targetProcessIdentity{}, false, fmt.Errorf("%w: %s", ErrUnownedSession, sessionID)
	}
	if !listed {
		// The session host runs it as Mewla's, but the Session inventory has
		// not listed it yet (the first poll after a daemon start): undecided,
		// never a loss.
		return targetProcessIdentity{}, false, fmt.Errorf("%w: %s is not in the Session inventory yet", ErrOwnershipProbeUnavailable, sessionID)
	}
	if identityResolver != nil {
		identity, known := identityResolver(sessionID)
		if !known {
			return targetProcessIdentity{}, false, ErrOwnershipProbeUnavailable
		}
		return identity, true, nil
	}
	if resolver == nil {
		identity, err := w.resolveTargetProcessIdentity(sessionID)
		if err != nil {
			return targetProcessIdentity{}, false, fmt.Errorf("%w: %v", ErrOwnershipProbeUnavailable, err)
		}
		return identity, true, nil
	}
	identity, known := targetIdentityResolverFromCommandResolver(resolver)(sessionID)
	if !known {
		return targetProcessIdentity{}, false, ErrOwnershipProbeUnavailable
	}
	return identity, true, nil
}

// ResolveOwnedGeneration proves one current Mewla-owned target generation and
// checks it against the canonical Turn or pending submission. This is the
// mutation/foreground boundary: a proven different lifecycle invalidates the
// current Turn because sending input to it would be unsafe. A Turn whose own
// process is proven to still be the Session's keeps (or gets back) control.
func (w *Watcher) ResolveOwnedGeneration(sessionID string) (OwnedGeneration, error) {
	if remote, ok := w.remoteFor(sessionID); ok {
		return w.remoteGeneration(remote, sessionID, RemoteOwnedGeneration)
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return OwnedGeneration{}, fmt.Errorf("missing session id")
	}
	owned, identity, err := w.resolveOwnedTargetIdentity(sessionID)
	lossReason, observed := "", ""
	if err == nil {
		observed = owned.ProcessIdentity
		turn, hasTurn, turnErr := w.ledgerTurnAuthoritative(sessionID, time.Now().UTC())
		if turnErr != nil {
			err = turnErr
		}
		if err == nil && hasTurn && turn.ControlState == TurnControlOwnershipLost {
			if turn.PaneGeneration == owned.PaneGeneration && sameRecordedProcess(turn.ProcessIdentity, identity) {
				turn, hasTurn, err = w.reproveOwnership(sessionID, turn, owned.ProcessIdentity)
			} else {
				err = fmt.Errorf("delegated Session control ownership was lost: %s",
					generationLossReason(identity, owned.PaneGeneration, turn.PaneGeneration))
			}
		}
		var pendingList []InputAdmission
		if err == nil {
			var pendingErr error
			pendingList, pendingErr = w.pendingInputAdmissions(sessionID)
			if pendingErr != nil {
				err = pendingErr
			}
		}
		expectedProcess, expectedPane := "", ""
		if err == nil && len(pendingList) > 0 {
			// Several distinct pending transactions may coexist; the newest
			// one is the current mutation attempt and owns the expected
			// generation. Older pending rows never gate the owned generation.
			latest := pendingList[len(pendingList)-1]
			expectedProcess, expectedPane = latest.ProcessIdentity, latest.PaneGeneration
		} else if err == nil && hasTurn && !TurnTerminal(turn.Status) {
			expectedProcess, expectedPane = turn.ProcessIdentity, turn.PaneGeneration
		}
		if err == nil && expectedProcess != "" &&
			(owned.PaneGeneration != expectedPane || !sameRecordedProcess(expectedProcess, identity)) {
			lossReason = generationLossReason(identity, owned.PaneGeneration, expectedPane)
			err = fmt.Errorf(
				"%w: owned Session generation no longer matches its canonical turn: %s",
				ErrOwnedGenerationMismatch, lossReason,
			)
		}
	}
	if err == nil {
		return owned, nil
	}
	if errors.Is(err, ErrUnownedSession) {
		if turn, found, turnErr := w.ledgerTurn(sessionID); turnErr == nil && found && turn.Reclaimed {
			// Mewla itself closed this Session when its Work was completed;
			// that is not a loss of control and records none.
			return OwnedGeneration{}, fmt.Errorf("%w: %s", ErrSessionReclaimed, sessionID)
		}
		lossReason = "Mewla's session host no longer runs this Session as Mewla's"
	}
	if errors.Is(err, ErrUnownedSession) || errors.Is(err, ErrOwnedGenerationMismatch) {
		if deprojectionErr := w.deprojectOwnershipLoss(sessionID, lossReason, observed); deprojectionErr != nil {
			err = errors.Join(err, fmt.Errorf("persist ownership-loss deprojection: %w", deprojectionErr))
		}
	}
	return OwnedGeneration{}, err
}

// ownershipLostSourceID names one observed loss: the Turn's recorded process
// and, when one was observed, the process found in its place, so a loss after
// a re-proof is recorded again rather than deduplicated.
func ownershipLostSourceID(recorded, observed string) string {
	id := "liveness\x00" + recorded + "\x00ownership-lost"
	if observed = strings.TrimSpace(observed); observed != "" {
		id += "\x00" + observed
	}
	return id
}

// generationLossReason says what differs between the Session now and the
// Turn's recorded generation, for the owner and Brain.
func generationLossReason(current targetProcessIdentity, currentPane, recordedPane string) string {
	if strings.TrimSpace(recordedPane) != "" && currentPane != recordedPane {
		return "the Session's terminal was replaced after this turn began"
	}
	return fmt.Sprintf(
		"the agent process now in the Session (%s, pid %d, started %s) is not the process this turn was given to",
		bareProcessCommand(current.Command), current.ProcessID,
		time.Unix(0, current.ProcessStart).UTC().Format(time.RFC3339),
	)
}

// reproveOwnership lifts the ownership-loss gate of a Turn whose own process
// was just proven to still be the Session's, and returns the Turn as it is now.
func (w *Watcher) reproveOwnership(sessionID string, turn TurnSnapshot, observed string) (TurnSnapshot, bool, error) {
	if w.turnLedger == nil {
		return turn, true, fmt.Errorf("canonical turn ledger is unavailable")
	}
	at := time.Now().UTC()
	if _, _, err := w.turnLedger.ApplyTurnFact(TurnFact{
		SessionID: sessionID, TurnID: turn.TurnID,
		Class: EvidenceLiveness, Kind: TurnFactOwnershipReproved,
		SourceID: "liveness\x00" + turn.ProcessIdentity + "\x00ownership-reproved\x00" + observed,
		At:       at, Summary: "Delegated Session control proven again: the turn's own process is still the Session's",
	}); err != nil {
		return turn, true, err
	}
	logger.Info("delegated turn control proven again, its own process is still the Session's", applog.Session(sessionID), "turn", turn.TurnID)
	if _, err := w.RebindDelegatedTurnProjection(sessionID); err != nil {
		logger.Warn("cannot rebind the delegated projection after the control proof", applog.Err(err), applog.Session(sessionID))
	}
	return w.ledgerTurnAuthoritative(sessionID, at)
}

// SessionReclaimed says whether Mewla closed sessionID after its Work was
// completed. It only reads the ledger.
func (w *Watcher) SessionReclaimed(sessionID string) bool {
	if remote, ok := w.remoteFor(sessionID); ok {
		return w.remoteBool(remote, sessionID, RemoteReclaimed, RemoteArgs{}, false)
	}
	turn, found, err := w.ledgerTurn(strings.TrimSpace(sessionID))
	return err == nil && found && turn.Reclaimed
}

func (w *Watcher) ledgerTurn(sessionID string) (TurnSnapshot, bool, error) {
	if w == nil || w.turnLedger == nil {
		return TurnSnapshot{}, false, nil
	}
	return w.turnLedger.Turn(sessionID)
}

// ResolveDelegatedControl proves that a read/control target is still a
// currently reachable Mewla-created pane. It is intentionally read-only: status,
// list, and capture must not reconcile provider Activity or mutate the canonical
// Turn/Work projection. Provider Activity and Turn admission are write-path
// concerns owned by sessionInputOwner.submitDelegated, which has the exact
// receipt and mutation-boundary ledger needed for that decision.
func (w *Watcher) ResolveDelegatedControl(sessionID string) (OwnedGeneration, error) {
	if remote, ok := w.remoteFor(sessionID); ok {
		return w.remoteGeneration(remote, sessionID, RemoteDelegatedControl)
	}
	return w.resolveOwnedTarget(sessionID)
}

// ResolveBrainHostGeneration proves the current Mewla-owned Host pane/process
// generation without treating a historical Turn capability as Session-wide
// authority. Provider activity and Host-lane serialization are proved at the
// subsequent Host admission boundary.
func (w *Watcher) ResolveBrainHostGeneration(sessionID string) (OwnedGeneration, error) {
	if remote, ok := w.remoteFor(sessionID); ok {
		_ = remote
		return OwnedGeneration{}, ErrNotOwnedDelegatedWorker
	}
	return w.resolveOwnedTarget(sessionID)
}

// resolveOwnedTarget proves only the current Session/process target. It does
// not compare the observation with a canonical Turn, so read-only control
// calls remain observational and cannot deproject a live Work owner.
func (w *Watcher) resolveOwnedTarget(sessionID string) (OwnedGeneration, error) {
	owned, _, err := w.resolveOwnedTargetIdentity(sessionID)
	return owned, err
}

func (w *Watcher) resolveOwnedTargetIdentity(sessionID string) (OwnedGeneration, targetProcessIdentity, error) {
	identity, known, probeErr := w.targetForSessionProbe(sessionID)
	if !known {
		if probeErr != nil {
			return OwnedGeneration{}, targetProcessIdentity{}, probeErr
		}
		return OwnedGeneration{}, targetProcessIdentity{}, ErrOwnershipProbeUnavailable
	}
	paneGeneration := strings.TrimSpace(w.currentPaneGeneration(sessionID))
	if paneGeneration == "" {
		return OwnedGeneration{}, targetProcessIdentity{}, fmt.Errorf("%w: Session generation is temporarily unavailable for %s", ErrOwnershipProbeUnavailable, sessionID)
	}
	return ownedGenerationForTarget(sessionID, identity, paneGeneration), identity, nil
}

func ownedGenerationForTarget(sessionID string, identity targetProcessIdentity, paneGeneration string) OwnedGeneration {
	processIdentity := delegatedTurnIdentity(identity)
	sum := sha256.Sum256([]byte(processIdentity + "\x00" + paneGeneration))
	return OwnedGeneration{
		SessionID: sessionID, Generation: fmt.Sprintf("%x", sum[:]),
		ProcessIdentity: processIdentity, PaneGeneration: paneGeneration,
	}
}

func (w *Watcher) deprojectOwnershipLoss(sessionID, reason, observed string) error {
	if w == nil || w.turnLedger == nil {
		return fmt.Errorf("canonical turn ledger is unavailable")
	}
	turn, found, err := w.ledgerTurnAuthoritative(sessionID, time.Now().UTC())
	if err != nil {
		return err
	}
	if !found || turn.ControlState == TurnControlOwnershipLost || TurnImmutable(turn.Status) {
		// A finished turn has no control left to lose; the next turn proves
		// its own.
		return nil
	}
	summary := OwnershipLostSummary
	if reason = strings.TrimSpace(reason); reason != "" {
		summary += ": " + reason
	}
	_, _, err = w.turnLedger.ApplyTurnFact(TurnFact{
		SessionID: sessionID, TurnID: turn.TurnID,
		Class: EvidenceLiveness, Kind: "ownership_lost", SessionReplaced: true,
		SourceID: ownershipLostSourceID(turn.ProcessIdentity, observed),
		At:       time.Now().UTC(), Summary: summary,
	})
	if err != nil {
		return err
	}
	logger.Info("delegated turn ownership changed", applog.Session(sessionID), "turn", turn.TurnID, "summary", strings.ToLower(summary[:1])+summary[1:])
	if w.GetWorker(sessionID) == nil {
		// Nothing listed to re-project.
		return nil
	}
	_, err = w.RebindDelegatedTurnProjection(sessionID)
	return err
}

// resolveTargetProcessIdentity resolves the exact pane/process identity on
// the one selected host server. The owned agent projection gates calls into
// this resolver, so ambient panes never become mutation candidates.
func (w *Watcher) resolveTargetProcessIdentity(target string) (targetProcessIdentity, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return targetProcessIdentity{}, fmt.Errorf("empty Session id")
	}
	panePID, err := w.sessions().processRoot(target)
	if err != nil {
		return targetProcessIdentity{}, err
	}
	// Only this pane's tree is read afresh: the other panes' trees are the
	// poll loop's to refresh, and rereading them made every Worker CLI call
	// from inside a Session cost a walk of every Session's processes.
	processes, err := snapshotProcessesNearErr(nil, panePID)
	if err != nil {
		return targetProcessIdentity{}, err
	}
	paneProcess, ok := processes[panePID]
	if !ok || paneProcess.startedAt.IsZero() {
		return targetProcessIdentity{}, fmt.Errorf("Session %s pid %d has no process start in the process table", target, panePID)
	}
	authority, ok := resolveForegroundTargetProcess(panePID, processes)
	authority.command = strings.TrimSpace(authority.command)
	if !ok || authority.command == "" {
		return targetProcessIdentity{}, fmt.Errorf("Session %s foreground process is indeterminate: %s", target, describeForegroundGroup(panePID, processes))
	}
	identity := targetProcessIdentity{
		Command:         authority.command,
		PanePID:         panePID,
		PaneStart:       paneProcess.startedAt.UnixNano(),
		ForegroundID:    authority.foreground.pid,
		ForegroundStart: authority.foreground.startedAt.UnixNano(),
		ProcessID:       authority.provider.pid,
		ProcessStart:    authority.provider.startedAt.UnixNano(),
	}
	if !identity.valid() {
		return targetProcessIdentity{}, fmt.Errorf("Session %s process identity is incomplete: %s", target, describeForegroundGroup(panePID, processes))
	}
	return identity, nil
}

// ConfigureDelegatedResources enables the platform resource backend for
// Brain-owned delegated sessions. owner must be the durable daemon identity;
// it namespaces every resource unit so one daemon can never stop another
// daemon's sessions. Call this before Run or CreateSession.
func (w *Watcher) ConfigureDelegatedResources(owner string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.resources = newDelegatedResourceManager(owner)
	w.mu.Unlock()
}

func (w *Watcher) resourceManager() delegatedResourceManager {
	if w == nil {
		return noopDelegatedResourceManager{}
	}
	w.mu.RLock()
	manager := w.resources
	w.mu.RUnlock()
	if manager == nil {
		return noopDelegatedResourceManager{}
	}
	return manager
}

// delegatedSessionCount is an inventory count, not an admission budget.
func (w *Watcher) delegatedSessionCount() int {
	if w == nil {
		return 0
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	count := 0
	for _, delegated := range w.delegated {
		if delegated {
			count++
		}
	}
	return count
}

// SetActivityProbe injects the provider-neutral activity probe used after
// progress/classification merge. Wire classifier.DefaultActivityProbe() (or a
// custom MultiActivityProbe) from daemon main — no package init registration.
func (w *Watcher) SetActivityProbe(probe classifier.ActivityProbe) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.activityProbe = probe
}

// SetProviderActivityProbe injects daemon/work's native Activity reader.
// Watcher correlates those facts to accepted Session input receipts; it does
// not parse provider lifecycle sources or maintain a second lifecycle truth.
func (w *Watcher) SetProviderActivityProbe(probe ProviderActivityProbe) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.providerActivityProbe = probe
}

// SetExecutorResolver names the executor a session started without one is
// launched from, so every Worker carries its executor id from birth.
func (w *Watcher) SetExecutorResolver(resolve func(command string) string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.executorResolver = resolve
}

// SetStructuredInterrupt installs how a running turn is stopped through the
// agent's own interface. stop reports handled=false for a Session without one,
// which then gets Ctrl-C.
func (w *Watcher) SetStructuredInterrupt(stop func(sessionID string) (handled bool, err error)) {
	if w == nil {
		return
	}
	w.mu.RLock()
	owner := w.sessionInput
	w.mu.RUnlock()
	if owner != nil {
		owner.mu.Lock()
		owner.interrupt = stop
		owner.mu.Unlock()
	}
}

// SetStructuredInput installs how a message reaches a Session through its
// agent's own interface. send reports handled=false for a Session without one,
// which is then typed into its pane.
func (w *Watcher) SetStructuredInput(send StructuredSender) {
	if w == nil {
		return
	}
	w.mu.RLock()
	owner := w.sessionInput
	w.mu.RUnlock()
	if owner != nil {
		owner.mu.Lock()
		owner.structured = send
		owner.mu.Unlock()
	}
}

// ObserveSessions registers a function called with every session event as it
// is published, before it is queued for the event consumer. It must return
// quickly and never call back into the Watcher.
func (w *Watcher) ObserveSessions(observe func(SessionEvent)) {
	if w == nil || observe == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sessionObservers = append(w.sessionObservers, observe)
}

// SetLaunchAdapter installs what every visible session's command gains from the
// agent's adapter, so Mewla follows the agent from its first moment however the
// session was created.
func (w *Watcher) SetLaunchAdapter(adapt func(executorID, command string) (agentevents.Launch, error)) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.launchAdapter = adapt
}

// SetHiddenLaunchAdapter installs what a hidden session's command gains: e.g.
// Pi's live-only reply extension or Codex's app-server control socket so Brain
// Chat can list and switch models, follow turns, and interrupt cleanly.
func (w *Watcher) SetHiddenLaunchAdapter(adapt func(executorID, command string) (agentevents.Launch, error)) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.hiddenLaunchAdapter = adapt
}

// SetRelaunchAdapter installs how an ended agent is started again
// (agent_relaunch.go): an agent whose adapter is a Relauncher (Codex) comes
// back attached to its control server, or with a new one; any other gets its
// fresh launch adapter.
func (w *Watcher) SetRelaunchAdapter(adapt func(executorID, command, control string) (agentevents.Launch, error)) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.relaunchAdapter = adapt
}

// SetAgentLaunchGate lets an install hold or refuse the start of an
// unverified agent, including a relaunch or the hidden Brain host.
func (w *Watcher) SetAgentLaunchGate(gate func(command string) error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.agentLaunchGate = gate
}

// SetAgentTools installs what every visible agent launch gains on this
// computer. worker says the session will carry its Mewla Worker identity
// (MEWLA_WORKER_ID), which tools acting for a Worker need. Hidden sessions,
// the Brain host among them, keep their command as is.
func (w *Watcher) SetAgentTools(tools func(command string, worker bool) string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.agentTools = tools
}

// Events returns the channel on which state changes and output updates are sent.
func (w *Watcher) Events() <-chan SessionEvent {
	return w.events
}

// pendingEventsWarnAt logs a consumer that has fallen this far behind.
const pendingEventsWarnAt = 1000

// publish delivers events in order without ever blocking. Callers hold eventMu
// so order matches projection order; a slow consumer must not stall polls,
// progress writes or session creation queued behind that lock.
func (w *Watcher) publish(events ...SessionEvent) {
	w.mu.RLock()
	observers := w.sessionObservers
	lentTo := w.lentTo
	w.mu.RUnlock()
	if lentTo != nil {
		for i := range events {
			if worker := events[i].Worker; worker != nil && worker.Computer == "" {
				if owner, shared := lentTo(worker.ID); owner != "" && (worker.LentTo != owner || worker.LentID != shared) {
					labelled := cloneWorker(worker)
					labelled.LentTo, labelled.LentID = owner, shared
					events[i].Worker = labelled
				}
			}
		}
	}
	for _, event := range events {
		for _, observe := range observers {
			observe(event)
		}
	}
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	for _, event := range events {
		if len(w.pending) == 0 {
			select {
			case w.events <- event:
				continue
			default:
			}
		}
		w.pending = append(w.pending, event)
		if len(w.pending) == pendingEventsWarnAt && changes.Changed("slow consumer", "behind") {
			logger.Warn("events are waiting for a slow consumer", "count", len(w.pending))
		}
	}
	if len(w.pending) > 0 && !w.pendingPumping {
		w.pendingPumping = true
		go w.pumpPendingEvents()
	}
}

// pumpPendingEvents removes an event only after it is sent, so publish keeps
// queueing behind it and order holds.
func (w *Watcher) pumpPendingEvents() {
	for {
		w.pendingMu.Lock()
		if len(w.pending) == 0 {
			w.pendingPumping = false
			w.pendingMu.Unlock()
			if changes.Cleared("slow consumer") {
				logger.Info("the slow event consumer caught up")
			}
			return
		}
		event := w.pending[0]
		w.pendingMu.Unlock()

		w.events <- event

		w.pendingMu.Lock()
		w.pending[0] = SessionEvent{}
		w.pending = w.pending[1:]
		w.pendingMu.Unlock()
	}
}

// Workers returns snapshots of the current execution units.
func (w *Watcher) Workers() []*classifier.Worker {
	w.mu.RLock()
	defer w.mu.RUnlock()
	result := make([]*classifier.Worker, 0, len(w.workers))
	for _, id := range w.workerOrder {
		a, ok := w.workers[id]
		if !ok {
			continue
		}
		result = append(result, w.lentLabel(cloneWorker(a)))
	}
	for _, a := range w.remoteWorkers {
		result = append(result, cloneWorker(a))
	}
	return result
}

// WaitForSnapshot waits for the first complete discovery/projection pass.
// Startup lifecycle timers use this barrier; listener readiness is independent.
// Cancellation also releases callers when discovery is unavailable.
func (w *Watcher) WaitForSnapshot(ctx context.Context) error {
	w.mu.RLock()
	ready, done := w.snapshotReady, w.snapshotReadyCh
	w.mu.RUnlock()
	if ready {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		return nil
	}
}

// SnapshotReady reports whether Watcher has completed at least one full poll.
// It gates the Brain startup reconciliation that needs a fresh inventory.
func (w *Watcher) SnapshotReady() bool {
	if w == nil {
		return false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.snapshotReady
}

// GetWorker returns a snapshot of one execution unit, or nil if not found.
func (w *Watcher) GetWorker(id string) *classifier.Worker {
	w.mu.RLock()
	defer w.mu.RUnlock()
	a, ok := w.workers[id]
	if !ok {
		if remote, found := w.remoteWorkerLocked(id); found {
			return cloneWorker(remote)
		}
		return nil
	}
	return w.lentLabel(cloneWorker(a))
}

// UpdateWorkerProgress applies a control-plane lifecycle progress update to a
// known agent and emits the same state/metadata events used by watcher polling.
//
// For delegated signal sessions the prompt-carried TurnID is matched by the
// ledger before any Session projection changes. The first matching signal may
// atomically admit its pending submission; matching running/attention and
// terminal states then share the one canonical reducer. Markerless and
// pre-contract Sessions retain their existing projection behavior.
func (w *Watcher) UpdateWorkerProgress(id string, progress classifier.WorkerProgress) (*classifier.Worker, error) {
	if remote, ok := w.remoteFor(id); ok {
		reply, err := w.invokeRemote(remote, id, RemoteReportProgress, RemoteArgs{Progress: &progress})
		return w.remoteProjection(id, reply.Worker), err
	}
	worker, _, err := w.ReportWorkerProgress(id, progress)
	return worker, err
}

// ReportWorkerProgress is UpdateWorkerProgress plus the notice the Worker must
// be told about an accepted report (for example that it was recorded on the
// Session's current turn rather than the superseded one it named).
func (w *Watcher) ReportWorkerProgress(id string, progress classifier.WorkerProgress) (*classifier.Worker, string, error) {
	if remote, ok := w.remoteFor(id); ok {
		reply, err := w.invokeRemote(remote, id, RemoteReportProgress, RemoteArgs{Progress: &progress})
		return w.remoteProjection(id, reply.Worker), reply.Text, err
	}
	notice := ""
	worker, err := w.updateWorkerProgress(id, progress, &notice)
	if err != nil {
		w.noteProgressRefused(id, progress, err)
	}
	return worker, notice, err
}

// noteProgressRefused makes a refused progress report visible: a daemon log
// line with what the Worker reported, and the reason on the Worker so its card
// shows it. Before this a refused report reached only the Worker's own shell,
// and a Worker asking for the owner went unseen for minutes.
func (w *Watcher) noteProgressRefused(id string, progress classifier.WorkerProgress, cause error) {
	id = strings.TrimSpace(id)
	logger.Warn("worker progress refused", applog.Err(cause), "worker", id, "turn", progress.TurnID, "status", progress.Status, "attention", progress.Attention, "summary", progress.Summary)
	now := time.Now().UTC()
	w.eventMu.Lock()
	defer w.eventMu.Unlock()
	w.mu.Lock()
	worker, ok := w.workers[id]
	if !ok {
		w.mu.Unlock()
		return
	}
	worker.ProgressRefused = cause.Error()
	worker.ProgressRefusedSummary = strings.TrimSpace(progress.Summary)
	worker.ProgressRefusedAt = &now
	w.nextEpoch++
	w.workerEpoch[id] = w.nextEpoch
	snapshot := cloneWorker(worker)
	w.mu.Unlock()
	w.publish(SessionEvent{Type: "worker_metadata_change", WorkerID: id, Worker: snapshot})
}

func (w *Watcher) updateWorkerProgress(id string, progress classifier.WorkerProgress, notice *string) (*classifier.Worker, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("missing agent id")
	}
	progress, err := classifier.ValidateProgress(progress)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	var turn TurnSnapshot
	hasCurrentTurn := false
	hasPendingSubmission := false
	var pendingList []InputAdmission
	signalOwned := false
	appliedFact := false
	if w.turnLedger != nil {
		if fact := controlFactFromProgress(id, progress.TurnID, progress, now); fact != nil {
			result, applyErr := w.turnLedger.ApplyDelegatedTurnProgress(*fact)
			if applyErr != nil {
				return nil, applyErr
			}
			if result.Owned {
				signalOwned = true
				if !result.Matched {
					if result.Rejection != "" {
						return nil, errors.New(result.Rejection)
					}
					if strings.TrimSpace(progress.TurnID) == "" {
						return nil, fmt.Errorf("turn identity is required for delegated progress: pass --turn-id from your latest delegated turn contract")
					}
					return nil, fmt.Errorf("turn identity %s does not match the current delegated prompt", progress.TurnID)
				}
				if notice != nil {
					*notice = result.Notice
				}
				turn = result.Turn
				hasCurrentTurn = true
				appliedFact = result.Changed
			}
		}
	}
	if !signalOwned {
		if strings.TrimSpace(progress.TurnID) != "" {
			return nil, fmt.Errorf("turn identity does not match a delegated signal contract")
		}
		// Pre-contract/provider-native behavior reads the authoritative current
		// Turn and pending transactions exactly as before. This path can never
		// consume a prompt-carried identity.
		var turnErr error
		turn, hasCurrentTurn, turnErr = w.ledgerTurnAuthoritative(id, now)
		if turnErr != nil {
			return nil, turnErr
		}
		var pendingErr error
		pendingList, pendingErr = w.pendingInputAdmissions(id)
		if pendingErr != nil {
			return nil, pendingErr
		}
		hasPendingSubmission = len(pendingList) > 0
		if hasCurrentTurn && !hasPendingSubmission && w.turnLedger != nil {
			if fact := controlFactFromProgress(id, turn.TurnID, progress, now); fact != nil {
				snapshot, changed, applyErr := w.turnLedger.ApplyTurnFact(*fact)
				if applyErr != nil {
					return nil, applyErr
				}
				appliedFact = changed
				if changed {
					turn = snapshot
				}
			}
		}
	}
	var event SessionEvent
	var snapshot *classifier.Worker

	w.eventMu.Lock()
	defer w.eventMu.Unlock()
	w.mu.Lock()
	worker, ok := w.workers[id]
	if !ok {
		w.mu.Unlock()
		return nil, fmt.Errorf("Worker session not found")
	}
	oldState := worker.State
	w.nextEpoch++
	w.workerEpoch[id] = w.nextEpoch
	worker.ProgressRefused, worker.ProgressRefusedSummary, worker.ProgressRefusedAt = "", "", nil
	classifier.ApplyProgress(worker, progress, now)
	worker.Handed = ""
	view, handed := w.handedViewLocked(id, turn, hasCurrentTurn, pendingList)
	if handed && (hasCurrentTurn || hasPendingSubmission) {
		// Pending is canonical transaction state, not a Turn. It suppresses raw
		// Control terminal projection until provider admission resolves it, but
		// cannot mutate or replace the previous terminal Turn. A message a
		// person handed it holds the line the same way.
		if TurnTerminal(turn.Status) {
			w.noteHandedOverLocked(id, oldState, turn.TurnID)
		}
		view.apply(worker)
	} else if hasCurrentTurn {
		// The canonical turn owns the Session projection: status, attention,
		// and summary come from the ledger, and stale terminal-attempt
		// metadata (attention/phase/lease) never survives.
		w.ledgerTurns[id] = turn
		w.ledgerTurnReadAt[id] = now
		clearStaleAttemptMetadata(worker)
		newState, summary := projectDelegatedTurn(worker, turn)
		worker.State = newState
		worker.SetSummary(summary, lastWords(newState, turn))
		_ = appliedFact
	}
	snapshot = cloneWorker(worker)
	event = SessionEvent{
		Type:     "worker_metadata_change",
		WorkerID: id,
		Worker:   snapshot,
		TurnID: func() string {
			if handed {
				return ""
			}
			return turn.TurnID
		}(),
	}
	if oldState != worker.State {
		event.Type = "worker_state_change"
		event.OldState = string(oldState)
		event.NewState = string(worker.State)
	}
	w.mu.Unlock()

	w.publish(event)
	w.keepRows()
	return snapshot, nil
}

// controlFactFromProgress derives the Control-class fact for one progress
// submission. The caller-minted progress_event_id is the stable logical event
// identity (C.3.1): identical later heartbeats with distinct IDs are distinct
// facts that each renew the lease, while a transport retry reusing the same ID
// dedupes. The payload hash is audit metadata only, never identity.
func controlFactFromProgress(id, turnID string, progress classifier.WorkerProgress, now time.Time) *TurnFact {
	progressEventID := strings.TrimSpace(progress.ProgressEventID)
	if progressEventID == "" {
		progressEventID = uuid.NewString()
	}
	base := TurnFact{
		SessionID:    id,
		TurnID:       turnID,
		Class:        EvidenceControl,
		At:           now,
		Summary:      strings.TrimSpace(progress.Summary),
		Phase:        strings.TrimSpace(progress.Phase),
		Attention:    strings.TrimSpace(progress.Attention),
		EventKind:    strings.TrimSpace(progress.EventKind),
		Result:       progress.Result,
		DetailsJSON:  strings.TrimSpace(progress.DetailsJSON),
		LeaseSeconds: progress.LeaseSeconds,
	}
	progressState := classifier.ProgressState(progress)
	if progress.Attention == "user_input" || progress.Attention == "blocked" {
		progressState = classifier.StateBlocked
	}
	switch progressState {
	case classifier.StateRunning:
		base.Kind = "running"
		base.SourceID = "control\x00" + progressEventID
		return &base
	case classifier.StateBlocked:
		base.Kind = "attention"
		base.SourceID = "control\x00" + progressEventID
		return &base
	case classifier.StateDone:
		base.Kind = "done"
		base.SourceID = "control\x00" + progressEventID
		base.CriteriaMet = progressCriteriaMet(progress.DetailsJSON)
		return &base
	case classifier.StateFailed:
		base.Kind = "failed"
		base.SourceID = "control\x00" + progressEventID
		return &base
	default:
		return nil
	}
}

func progressCriteriaMet(detailsJSON string) bool {
	if strings.TrimSpace(detailsJSON) == "" {
		return false
	}
	var details struct {
		CriteriaMet bool `json:"criteria_met"`
	}
	return json.Unmarshal([]byte(detailsJSON), &details) == nil && details.CriteriaMet
}

// RebindDelegatedTurnProjection re-reads the canonical ledger turn and rebinds
// the Session projection (list/capture) to it, clearing stale terminal
// metadata from a previous turn. The control app calls it immediately after a
// delegated dispatch returns — accepted or ambiguous — so a reused Session
// never inherits the previous turn's done projection while its new provider
// turn is live or admitted.
func (w *Watcher) RebindDelegatedTurnProjection(id string) (*classifier.Worker, error) {
	if remote, ok := w.remoteFor(id); ok {
		reply, err := w.invokeRemote(remote, id, RemoteRebindProjection, RemoteArgs{})
		return w.remoteProjection(id, reply.Worker), err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("missing agent id")
	}
	now := time.Now().UTC()
	// Rebind is the synchronous post-input boundary. It must observe the Turn
	// written by that transaction immediately, not the two-second poll cache.
	turn, hasTurn, err := w.ledgerTurnAuthoritative(id, now)
	if err != nil {
		return nil, err
	}
	pendingList, pendingErr := w.pendingInputAdmissions(id)
	if pendingErr != nil {
		return nil, pendingErr
	}
	hasPendingSubmission := len(pendingList) > 0
	if !hasTurn && !hasPendingSubmission {
		return nil, fmt.Errorf("delegated Session %s has no canonical turn", id)
	}
	var event SessionEvent
	var snapshot *classifier.Worker
	w.eventMu.Lock()
	defer w.eventMu.Unlock()
	w.mu.Lock()
	worker, ok := w.workers[id]
	if !ok {
		w.mu.Unlock()
		return nil, fmt.Errorf("Worker session not found")
	}
	oldState := worker.State
	w.nextEpoch++
	w.workerEpoch[id] = w.nextEpoch
	if hasTurn {
		w.ledgerTurns[id] = turn
		w.ledgerTurnReadAt[id] = now
	}
	clearStaleAttemptMetadata(worker)
	worker.Handed = ""
	view, handed := w.handedViewLocked(id, turn, hasTurn, pendingList)
	if handed {
		if TurnTerminal(turn.Status) {
			w.noteHandedOverLocked(id, oldState, turn.TurnID)
		}
		view.apply(worker)
	} else {
		newState, summary := projectDelegatedTurn(worker, turn)
		worker.State = newState
		worker.SetSummary(summary, lastWords(newState, turn))
	}
	worker.UpdatedAt = now
	snapshot = cloneWorker(worker)
	event = SessionEvent{
		Type:     "worker_metadata_change",
		WorkerID: id,
		Worker:   snapshot,
		TurnID: func() string {
			if handed {
				return ""
			}
			return turn.TurnID
		}(),
	}
	if oldState != worker.State {
		event.Type = "worker_state_change"
		event.OldState = string(oldState)
		event.NewState = string(worker.State)
	}
	w.mu.Unlock()

	w.publish(event)
	return snapshot, nil
}

// SessionPresence is the tri-state result of ProbeSession.
type SessionPresence int

const (
	// SessionPresenceUnknown means the probe failed; callers must not treat this
	// as proof of absence.
	SessionPresenceUnknown SessionPresence = iota
	SessionPresencePresent
	SessionPresenceAbsent
)

// ErrDelegatedResourceRelease means the Session is gone (or was already
// missing) but delegated resource cleanup failed and remains retryable.
var ErrDelegatedResourceRelease = errors.New("delegated resource release failed")

// ErrOwnershipProbeUnavailable means the current Session/process snapshot was
// inconclusive. It must not be reduced to ownership_lost: the target may still
// be alive and a later probe can prove the same generation.
var ErrOwnershipProbeUnavailable = errors.New("delegated Session ownership probe is temporarily unavailable")

// ErrUnownedSession means a target exists on the shared host server but
// lacks Mewla's durable ownership marker. Mutating it would cross the lifecycle
// boundary into an ambient user session.
var ErrUnownedSession = errors.New("Session is not owned by Mewla")

// ErrSessionReclaimed is input refused because Mewla closed the Session once
// nothing was owed by it (brain.CompletedOwnedTurns). Reopening the Work does
// not bring the Session back; a new Worker carries the Work on.
var ErrSessionReclaimed = errors.New("Mewla closed this Session once nothing was owed by it (its turn had ended and its Work closed, a newer Worker took the Work over, or the Work's wait ended); reopening the Work does not reopen it: start a new Worker with mewla worker spawn -work <work id> and give it the previous Worker's report")

// ErrSessionEnded is input refused because the Session's program has ended.
var ErrSessionEnded = errors.New("the program in this Session has ended")

// ErrNotOwnedDelegatedWorker means a completed Session's pane is present but
// is no longer a delegated Worker (for example the agent exited and a shell is
// left). Mewla refuses to touch it, and the refusal does not heal by retrying.
var ErrNotOwnedDelegatedWorker = errors.New("not an owned delegated Worker")

// ErrOwnedGenerationMismatch means the current Mewla-owned target is reachable,
// but its pane/process generation no longer matches the canonical mutation
// target. Unlike a transient probe or ledger read failure, this is proof that
// sending the pending input would address a different lifecycle.
var ErrOwnedGenerationMismatch = errors.New("owned Session generation mismatch")

// HasSession reports whether the session host still has a Session matching the target.
// Probe failures collapse to false for backward-compatible callers; prefer
// ProbeSession when absence must be proven.
func (w *Watcher) HasSession(target string) bool {
	if remote, ok := w.remoteFor(target); ok {
		// Unknown is not absent.
		reply, err := w.invokeRemote(remote, target, RemoteProbe, RemoteArgs{})
		return err != nil || reply.Presence != SessionPresenceAbsent
	}
	presence, err := w.ProbeSession(target)
	return err == nil && presence == SessionPresencePresent
}

// ProbeSession reports whether the selected host server still has an explicitly
// Mewla-owned target. An ambient target with the same name is absent from Mewla's
// lifecycle, not present. Transport/probe failures return Unknown with an error.
func (w *Watcher) ProbeSession(target string) (SessionPresence, error) {
	if remote, ok := w.remoteFor(target); ok {
		reply, err := w.invokeRemote(remote, target, RemoteProbe, RemoteArgs{})
		if err != nil {
			return SessionPresenceUnknown, err
		}
		return reply.Presence, nil
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return SessionPresenceAbsent, nil
	}
	present, owned, err := w.sessions().probeOwnership(target)
	if err != nil {
		return SessionPresenceUnknown, err
	}
	if present && owned {
		return SessionPresencePresent, nil
	}
	return SessionPresenceAbsent, nil
}

// SessionExited reports a Session whose program has ended: the host keeps
// it, with its last screen, until it is closed.
func (w *Watcher) SessionExited(id string) bool {
	if remote, ok := w.remoteFor(id); ok {
		return w.remoteBool(remote, id, RemoteExited, RemoteArgs{}, false)
	}
	host := w.host()
	if host == nil || !host.validID(strings.TrimSpace(id)) {
		return false
	}
	info, present, err := host.info(strings.TrimSpace(id))
	return err == nil && present && !info.Alive
}

// SessionProgressStatus is the newest status the Session's program reported
// about itself (OSC 7501: working, blocked, idle, done, error) and when. agy
// reports it; a program that does not has none.
func (w *Watcher) SessionProgressStatus(id string) (state string, at time.Time, ok bool) {
	if remote, ok := w.remoteFor(id); ok {
		reply, err := w.invokeRemote(remote, id, RemoteProgressStatus, RemoteArgs{})
		if err != nil {
			return "", time.Time{}, false
		}
		return reply.Text, reply.At, reply.OK
	}
	host := w.host()
	if host == nil || !host.validID(strings.TrimSpace(id)) {
		return "", time.Time{}, false
	}
	info, present, err := host.info(strings.TrimSpace(id))
	if err != nil || !present || !info.Alive {
		return "", time.Time{}, false
	}
	var latest *sessionhost.ProgramStatus
	for index := range info.Status {
		if latest == nil || info.Status[index].UpdatedAt.After(latest.UpdatedAt) {
			latest = &info.Status[index]
		}
	}
	if latest == nil {
		return "", time.Time{}, false
	}
	return latest.State, latest.UpdatedAt, true
}

// host is the session host backend, nil when this watcher runs another
// (tests).
func (w *Watcher) host() *hostBackend {
	host, _ := w.sessions().(*hostBackend)
	return host
}

// SessionExit is how a session host Session's program ended: its exit code
// (or the signal), how long it ran and the last lines it printed.
type SessionExit struct {
	Code   *int
	Signal string
	Ran    time.Duration
	Tail   string
	// EndedAt is when the program ended; it names this one end.
	EndedAt time.Time
}

// Describe says, for a person, how program ended: how soon, its exit code
// or signal, and the last lines it printed.
func (e SessionExit) Describe(program string) string {
	name := strings.TrimSpace(program)
	if fields := strings.Fields(name); len(fields) > 0 {
		name = fields[0]
	}
	if name == "" {
		name = "The agent"
	}
	ran := "less than a second"
	if e.Ran >= time.Second {
		ran = e.Ran.Round(time.Second).String()
	}
	text := fmt.Sprintf("%s exited %s after it started (%s)", name, ran, e.Status())
	if tail := e.TailLine(6, 600); tail != "" {
		text += ". It printed: " + tail
	} else {
		text += " without printing anything"
	}
	return text + "."
}

// Status is the exit code or signal, in words.
func (e SessionExit) Status() string {
	switch {
	case e.Signal != "":
		return "signal " + e.Signal
	case e.Code != nil:
		return fmt.Sprintf("exit code %d", *e.Code)
	}
	return "exit status unknown"
}

// TailLine is the last lines the program printed, Mewla's launch marker left
// out, on one line and clipped to max bytes.
func (e SessionExit) TailLine(lines, max int) string {
	var kept []string
	for _, line := range strings.Split(e.Tail, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, "mewla-origin ") {
			continue
		}
		kept = append(kept, line)
	}
	if len(kept) > lines {
		kept = kept[len(kept)-lines:]
	}
	text := strings.Join(kept, " / ")
	if len(text) > max {
		cut := len(text) - max
		for cut < len(text) && !utf8.RuneStart(text[cut]) {
			cut++
		}
		text = "…" + text[cut:]
	}
	return text
}

// SessionExitReport describes a Session whose program has ended, while the
// host still keeps it. ok is false for a live Session or a Session the host
// no longer has.
func (w *Watcher) SessionExitReport(id string) (SessionExit, bool) {
	if remote, ok := w.remoteFor(id); ok {
		reply, err := w.invokeRemote(remote, id, RemoteExitReport, RemoteArgs{})
		if err != nil || reply.Exit == nil {
			return SessionExit{}, false
		}
		return *reply.Exit, reply.OK
	}
	id = strings.TrimSpace(id)
	host := w.host()
	if host == nil || !host.validID(id) {
		return SessionExit{}, false
	}
	info, present, err := host.info(id)
	if err != nil || !present || info.Alive {
		return SessionExit{}, false
	}
	exit := SessionExit{Code: info.ExitCode, Signal: info.ExitSignal, EndedAt: info.ExitedAt}
	if !info.CreatedAt.IsZero() && !info.ExitedAt.IsZero() {
		exit.Ran = info.ExitedAt.Sub(info.CreatedAt)
	}
	if text, err := host.captureRecent(id); err == nil {
		exit.Tail = text
	}
	return exit, true
}

// ResolveDelegatedAbsence proves that a previously-owned delegated target is
// definitively gone on the selected server: the target is absent, or present
// but no longer Mewla-owned (a foreign replacement). It is the restart/reconcile
// decision boundary, so it is based on one authoritative exact inventory that
// itself distinguishes transport-unavailable from proven missing. An
// unreachable or unreadable server returns ErrOwnershipProbeUnavailable;
// callers must treat that as Unknown and retain the canonical Turn. ProbeSession
// keeps its long-standing absent-on-no-server semantics for cleanup callers.
func (w *Watcher) ResolveDelegatedAbsence(target string) (bool, error) {
	if remote, ok := w.remoteFor(target); ok {
		reply, err := w.invokeRemote(remote, target, RemoteAbsence, RemoteArgs{})
		if err != nil {
			return false, err
		}
		return reply.OK, nil
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return false, fmt.Errorf("missing session id")
	}
	if w.agentRelaunch().swapping(target) {
		// Its ended program is being replaced in place this moment.
		return false, nil
	}
	return w.sessions().resolveAbsence(target)
}

// ProbeProviderEvidence returns the current provider-native observation for a
// session. The brain service uses it for the Host foreground gate and the
// delegated provider admission window.
func (w *Watcher) ProbeProviderEvidence(sessionID string) (ProviderActivityObservation, bool, error) {
	if remote, ok := w.remoteFor(sessionID); ok {
		reply, err := w.invokeRemote(remote, sessionID, RemoteProviderEvidence, RemoteArgs{})
		if reply.Observation == nil {
			return ProviderActivityObservation{}, false, err
		}
		return *reply.Observation, reply.OK, err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ProviderActivityObservation{}, false, fmt.Errorf("missing session id")
	}
	worker := w.GetWorker(sessionID)
	if worker == nil {
		return ProviderActivityObservation{}, false, nil
	}
	w.mu.RLock()
	probe := w.providerActivityProbe
	w.mu.RUnlock()
	if probe == nil {
		return ProviderActivityObservation{}, false, nil
	}
	observation := probe.ObserveProviderActivity(*worker, time.Now().UTC())
	w.noteProviderObservation(worker.Command, observation)
	// The agent's words travel only with a transcript read: this one is asked
	// often, also across computers.
	observation.LastMessage = AgentMessage{}
	return observation, providerFactRelevant(observation), nil
}

// ProbeProviderTranscript returns what a Session's agent recorded in its own
// transcript (ProviderTranscriptProbe); a probe that reads nothing else
// answers as ProbeProviderEvidence does.
func (w *Watcher) ProbeProviderTranscript(sessionID string) (ProviderActivityObservation, bool) {
	if remote, ok := w.remoteFor(sessionID); ok {
		reply, err := w.invokeRemote(remote, sessionID, RemoteProviderTranscript, RemoteArgs{})
		if err != nil || reply.Observation == nil {
			return ProviderActivityObservation{}, false
		}
		return *reply.Observation, reply.OK
	}
	worker := w.GetWorker(strings.TrimSpace(sessionID))
	if worker == nil {
		return ProviderActivityObservation{}, false
	}
	w.mu.RLock()
	probe := w.providerActivityProbe
	w.mu.RUnlock()
	if probe == nil {
		return ProviderActivityObservation{}, false
	}
	var observation ProviderActivityObservation
	if transcript, ok := probe.(ProviderTranscriptProbe); ok {
		observation = transcript.ObserveProviderTranscript(*worker, time.Now().UTC())
	} else {
		observation = probe.ObserveProviderActivity(*worker, time.Now().UTC())
	}
	return observation, observation.ProbeState == ProbeStateOK
}

// Run starts the polling loop. Blocks until context is cancelled.
func (w *Watcher) Run(ctx context.Context) error {
	defer w.StopServiceTunnels()
	timer := time.NewTimer(w.pollInterval)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			w.keepPrivateTmuxDir()
			w.poll()
			timer.Reset(w.screens.nextPollDelay(w.pollInterval))
		}
	}
}

// firstInventoryWithoutServer reports whether err only says no session host
// is running, before any inventory has completed and with no Session known. Later,
// a missing server stays Unknown: it may be a crash that must not read as the
// loss of every Session.
func (w *Watcher) firstInventoryWithoutServer(err error) bool {
	if !errors.Is(err, ErrSessionHostGone) {
		return false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	return !w.snapshotReady && len(w.workers) == 0
}

func (w *Watcher) poll() {
	listPanes, capturePane, snapshotProcesses := w.pollReaders()
	w.inventoryMu.Lock()
	w.mu.RLock()
	inventoryEpoch := w.nextEpoch
	w.mu.RUnlock()
	windows, err := listPanes()
	if err != nil {
		if !w.firstInventoryWithoutServer(err) {
			// An unavailable inventory proves neither Session loss nor released
			// resources. Retain both until a successful authoritative observation.
			w.inventoryMu.Unlock()
			return
		}
		// No session host runs and nothing was ever observed: the first
		// inventory is empty. Without this a computer with no host running
		// (after a reboot, or never used) never becomes ready,
		// and Brain's host, which starts after the first inventory, never starts.
		windows = nil
	} else {
		manager := w.resourceManager()
		manager.Reconcile(windows)
		if releaser, ok := manager.(goneReleaser); ok {
			if host, ok := w.sessions().(hostIdentifier); ok {
				releaser.releaseGone(windows, host.hostIdentity())
			}
		}
	}
	w.inventoryMu.Unlock()
	processes := snapshotProcesses()
	processSnapshotAt := time.Now()
	w.agentRelaunch().oom.sample(processSnapshotAt)

	observations := observePanes(windows, capturePane)
	prepared, missing, probe, providerProbe := w.preparePollObservations(observations, processes, processSnapshotAt, inventoryEpoch)
	w.noteProviderAnswers(prepared)
	prepared, missing, lent := w.splitLentPoll(prepared, missing)
	supervise := w.SnapshotReady()
	for owner, poll := range lent {
		go w.pollLent(owner, poll, processes, supervise)
	}
	results := w.collectPollEvidence(prepared, processes, probe, providerProbe)
	missing = w.collectMissingPollEvidence(missing, providerProbe)
	w.eventMu.Lock()
	defer w.eventMu.Unlock()
	w.mu.Lock()
	events := w.projectPollResultsLocked(results)
	events = append(events, w.projectMissingWorkersLocked(missing)...)
	w.compactWorkerOrderLocked()
	// err is the inventory's: a first one taken without a session host lists
	// nothing and proves no Session gone.
	if err == nil && w.rows != nil {
		w.rows.listed = true
	}
	// Recovery acts only on a poll that follows a complete published
	// inventory (supervise), never on the first observation after startup.
	if !w.snapshotReady {
		w.snapshotReady = true
		if w.snapshotReadyCh != nil {
			close(w.snapshotReadyCh)
		}
	}
	w.mu.Unlock()
	w.publish(events...)
	w.keepRows()
	if supervise {
		w.superviseDelegatedTurns(results)
		w.closeEndedSessions(results)
	}
}

type missingPollWorker struct {
	id         string
	epoch      int64
	owner      *classifier.Worker
	workerSnap classifier.Worker
	turn       TurnSnapshot
}

// preparePollObservations assigns an epoch before unlocked provider reads.
// Projection must reject results superseded by a newer observation or input.
func (w *Watcher) preparePollObservations(observations []paneObservation, processes map[int]processInfo, processSnapshotAt time.Time, inventoryEpoch int64) ([]preparedPollWorker, []missingPollWorker, classifier.ActivityProbe, ProviderActivityProbe) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.nextEpoch++
	generation := w.nextEpoch
	probe := w.activityProbe
	providerProbe := w.providerActivityProbe
	prepared := make([]preparedPollWorker, 0, len(observations))
	seen := make(map[string]bool, len(observations))

	for _, obs := range observations {
		win := obs.win
		seen[win.target] = true
		if w.workerEpoch[win.target] > inventoryEpoch {
			continue // A newer registration or control projection outranks this inventory.
		}
		if w.lentBusyLocked(win.target) {
			continue // Its owner's last pass still runs (lent_poll.go).
		}

		prev, existed := w.prevContent[win.target]
		contentChanged := obs.content != prev
		w.prevContent[win.target] = obs.content

		worker, exists := w.workers[win.target]
		if !exists {
			worker = &classifier.Worker{
				ID:     win.target,
				Name:   formatWorkerName(win.name, win.target),
				Window: strings.TrimSpace(win.name),
			}
			w.workers[win.target] = worker
			w.workerOrder = append(w.workerOrder, win.target)
			// Rediscovered Session: restore the durable Pi ownership binding
			// (the pi-session label) recorded at session create. After a
			// daemon restart the provider process may rewrite its argv
			// (node-based Pi), so the Session label is the only recoverable
			// record of an owned --session path; mergeAgentCommandOwnership
			// then preserves it exactly as it would for a never-restarted
			// daemon, and a provider switch still clears it.
			if flag, path, ok := DecodePiSessionBinding(win.piSessionBinding); ok {
				worker.Command = "pi " + flag + " " + shellquote.Word(path)
			}
			w.restoreRowLocked(worker)
		}
		previousMetadata := workerMetadataSnapshotFor(worker)
		if nextName := formatWorkerName(win.name, win.target); nextName != "" {
			worker.Name = nextName
			worker.Window = strings.TrimSpace(win.name)
		}
		// The pane's option is the record of whether a Worker is hidden, so a
		// flip in either direction shows on the next poll. (Registration writes
		// the option before the Worker exists.)
		if win.hidden {
			w.hidden[win.target] = true
		} else {
			delete(w.hidden, win.target)
		}
		worker.Hidden = win.hidden
		worker.Cwd = win.cwd
		worker.Project = projectNameFromPath(win.cwd)
		// A failed ps leaves processes nil: the process table is unknown, so
		// the Worker keeps the identity it had instead of being rewritten from
		// the Session's command alone.
		if processes != nil {
			detectedCommand, detectedStartedAt, detectedPID, startFromSnapshot := detectWorkerProcessStart(win.command, win.panePID, processes, processSnapshotAt)
			if w.startPins == nil {
				w.startPins = make(map[string]startPin)
			}
			detectedStartedAt = pinFallbackStart(w.startPins, win.target, startFromSnapshot, detectedCommand, detectedPID, processes[win.panePID].tpgid, detectedStartedAt)
			// Sub-second provider start evidence: ps lstart is whole-second
			// precision, so instance-ownership arms would compare against a
			// rounded start. The platform's precise derivation (Linux
			// /proc/<pid>/stat starttime, boot-relative clock ticks) refines the
			// detected provider start when it is consistent with the observation;
			// the guarded fallback keeps the observed value everywhere else.
			detectedStartedAt = refineProcessStartedAt(detectedStartedAt, detectedPID)
			worker.Command = mergeWorkerCommandOwnership(worker.Command, detectedCommand)
			worker.StartedAt = detectedStartedAt
			worker.ProcessID = detectedPID
		}
		if win.delegated {
			w.delegated[win.target] = true
		}
		worker.Delegated = (w.delegated[win.target] || win.delegated) && !worker.Hidden
		if win.executorID != "" {
			worker.ExecutorID = win.executorID
		}
		if win.agentControl != "" {
			worker.AgentControl = win.agentControl
		}

		worker.PaneAlive = obs.alive
		worker.LastLines = lastN(obs.lines, 120)
		now := w.pollNowValue()
		worker.LastSeenAt = now

		oldState := worker.State
		classified, classifiedSummary := classifyPaneAndApplyProgressInvalidation(worker, obs.alive, obs.lines, now)

		w.workerEpoch[win.target] = generation
		prepared = append(prepared, preparedPollWorker{
			id:                win.target,
			epoch:             generation,
			workerSnap:        *worker,
			content:           obs.content,
			lines:             obs.lines,
			alive:             obs.alive,
			deadStatus:        obs.deadStatus,
			exitSignal:        win.exitSignal,
			exitedAt:          win.exitedAt,
			panePID:           win.panePID,
			classified:        classified,
			classifiedSummary: classifiedSummary,
			oldState:          oldState,
			contentChanged:    contentChanged,
			existed:           existed,
			exists:            exists,
			prev:              prev,
			previousMetadata:  previousMetadata,
			now:               now,
		})
	}
	missing := make([]missingPollWorker, 0)
	for _, id := range w.workerOrder {
		worker := w.workers[id]
		if worker != nil && !seen[id] && w.workerEpoch[id] <= inventoryEpoch && !w.lentBusyLocked(id) {
			missing = append(missing, missingPollWorker{id: id, epoch: w.workerEpoch[id], owner: worker, workerSnap: *worker, turn: w.ledgerTurns[id]})
		}
	}
	return prepared, missing, probe, providerProbe
}

// projectPollResultsLocked publishes one ordered projection from accepted
// evidence. Discovery precedes output, state, metadata, and provider events.
func (w *Watcher) projectPollResultsLocked(results []probedPollWorker) []SessionEvent {
	events := make([]SessionEvent, 0)
	for _, r := range results {
		worker := w.workers[r.id]
		if worker == nil {
			continue
		}
		if w.workerEpoch[r.id] != r.epoch {
			continue
		}
		activity := r.activity
		if worker.Cwd != r.workerSnap.Cwd || worker.Command != r.workerSnap.Command {
			// Identity drifted while unlocked; drop provider signal rather than
			// applying pane/process evidence to the wrong session.
			activity = classifier.ActivitySignal{}
		}

		newState, summary := classifier.ResolveSessionStatus(worker, r.classified, r.classifiedSummary, r.now, activity)
		previousTurn, hadPreviousTurn := w.ledgerTurns[r.id]
		if r.hasTurn && r.turnErr == nil {
			// Ledger-recorded transcript binding is the truth for provider
			// evidence recovery; the Session label is only an advisory cache.
			w.restoreTurnTranscriptBindingLocked(worker, r.turn)
		}
		// Ledger read failure is transient; keep the last projection instead of
		// fabricating one from a terminal that says nothing.
		held := r.turnErr != nil && newState == classifier.StateUnknown && worker.State != ""
		if held {
			newState = worker.State
		} else if r.turnErr != nil {
		} else if r.hasTurn {
			if !pendingStandsIn(r.turn, r.pending) {
				w.ledgerTurns[r.id] = r.turn
			}
			clearStaleAttemptMetadata(worker)
			newState, summary = projectDelegatedActivity(worker, r.turn, activity)
		}
		// A message handed over after the turn that is over speaks for the
		// Session (handed_prompt.go); a prompt open on its screen comes first.
		handed, isHanded := handedView{}, false
		if r.turnErr == nil && worker.Delegated && !worker.Hidden && newState != classifier.StateBlocked {
			handed, isHanded = w.handedViewLocked(r.id, r.turn, r.hasTurn, r.pending)
		}
		said := lastWords(newState, r.turn)
		if isHanded {
			newState, summary, said = handed.state, handed.note, ""
		}
		// An agent Mewla is starting again, started again, or would not start
		// again says so on its Session's line (agent_relaunch.go).
		worker.Relaunch = nil
		if state, relaunch, ok := w.agentRelaunch().line(r.id, r.alive, newState, r.now); ok {
			newState, summary = state, relaunch.Line
			worker.Relaunch = &relaunch
		} else if line, unexpected := w.unexpectedEndLine(r, newState == classifier.StateFailed, summary); unexpected {
			// A person's Session that ended unexpectedly stays listed and says so.
			newState, summary = classifier.StateFailed, line
		}
		if isHanded && handed.handed == classifier.HandedNotSent && worker.Relaunch != nil && worker.Relaunch.State == "restarted" {
			// Working again, but without the message it was last handed.
			newState, summary, worker.Relaunch = handed.state, handed.note, nil
		}
		wasBlocked := worker.State == classifier.StateBlocked
		worker.State = newState
		if !held {
			worker.SetSummary(summary, said)
		}
		if r.turnErr == nil {
			worker.Handed = ""
			if isHanded && newState == handed.state && worker.Relaunch == nil {
				worker.Handed = handed.handed
			}
		}
		// A handed message is no news of the finished turn it stands over, nor
		// is that turn coming back once the message is done with: it was told
		// when it finished. One that finished under the message was not.
		turnID := r.turn.TurnID
		if isHanded {
			turnID = ""
			w.noteHandedOverLocked(r.id, r.oldState, r.overTurnID)
		} else if over, shown := w.handedOver[r.id]; r.turnErr == nil && shown {
			delete(w.handedOver, r.id)
			if over == turnID {
				turnID = ""
			}
		}
		// A working Session carries when that run began: for one the person
		// started, the poll that first saw its terminal say it works; for a
		// delegated Worker, its turn's acceptance. A prompt ends the run, so the
		// time it waits on the person is not the agent's: the answer starts a
		// new one.
		switch {
		case isHanded && newState == classifier.StateRunning && !handed.since.IsZero():
			since := handed.since
			worker.RunningSince = &since
		case newState == classifier.StateRunning && r.hasTurn && r.turnErr == nil:
			if worker.RunningSince == nil {
				since := r.now
				if !wasBlocked && !r.turn.AcceptedAt.IsZero() {
					since = r.turn.AcceptedAt
				}
				worker.RunningSince = &since
			}
		case newState == classifier.StateRunning && activity.State == classifier.StateRunning && !r.hasTurn:
			if worker.RunningSince == nil {
				since := r.now
				worker.RunningSince = &since
			}
		case r.turnErr != nil:
			// A failed ledger read keeps the last projection.
		default:
			worker.RunningSince = nil
		}
		if newState == classifier.StateRunning && !r.asleepUntil.IsZero() {
			until := r.asleepUntil
			worker.AsleepUntil = &until
		} else if worker.AsleepUntil != nil {
			awake := r.now
			worker.AsleepUntil, worker.AwakeSince = nil, &awake
		}
		worker.Prompt, worker.PromptUnidentified = nil, ""
		if newState == classifier.StateBlocked && activity.State == classifier.StateBlocked {
			worker.Prompt = activity.Prompt
			if activity.Prompt == nil {
				worker.PromptUnidentified = activity.Unidentified
			}
		}
		worker.Prompt = w.showings.stamp(r.id, worker.Prompt, r.now)
		providerChanged := false
		if worker.Hidden {
			nextProvider := providerActivitySignalFor(r.provider)
			previousProvider, observedProvider := w.providerSignals[r.id]
			w.providerSignals[r.id] = nextProvider
			providerChanged = r.existed && observedProvider && previousProvider != nextProvider
		} else {
			delete(w.providerSignals, r.id)
		}
		if !r.exists {
			// First observation (fresh watcher, daemon restart, or a brand-new
			// pane): seed the activity time from provable evidence, never the
			// observation clock. Pre-existing Sessions rediscovered by one poll
			// must keep their real activity times, or they would all display
			// the same discovery instant.
			if seeded := sessionDiscoveryActivityTime(worker, r.turn, r.hasTurn, r.provider); !seeded.IsZero() {
				worker.UpdatedAt = seeded
			}
		} else if sessionActivityAdvanced(
			r.contentChanged && r.existed,
			r.oldState,
			newState,
			previousTurn,
			hadPreviousTurn,
			r.turn,
			r.hasTurn,
		) {
			worker.UpdatedAt = r.now
		}

		if !r.exists {
			events = append(events, SessionEvent{
				Type:     "worker_discovered",
				WorkerID: r.id,
				Worker:   cloneWorker(worker),
			})
		}

		if r.contentChanged && r.existed {
			events = append(events, SessionEvent{
				Type:     "worker_output",
				WorkerID: r.id,
				Worker:   cloneWorker(worker),
				Lines:    changedPaneLines(r.prev, r.content),
			})
		}

		if r.oldState != newState && r.existed {
			events = append(events, SessionEvent{
				Type:     "worker_state_change",
				WorkerID: r.id,
				Worker:   cloneWorker(worker),
				OldState: string(r.oldState),
				NewState: string(newState),
				TurnID:   turnID,
			})
		}

		if r.exists && r.oldState == newState && workerMetadataChanged(r.previousMetadata, worker) {
			events = append(events, SessionEvent{
				Type:     "worker_metadata_change",
				WorkerID: r.id,
				Worker:   cloneWorker(worker),
			})
		}

		if providerChanged {
			events = append(events, SessionEvent{
				Type:     "provider_activity_change",
				WorkerID: r.id,
				Worker:   cloneWorker(worker),
			})
		}
	}
	return events
}

// projectMissingWorkersLocked applies disappearance evidence and emits the
// removal projection. The successful inventory is the evidence boundary: a
// missing target is removed, while mutable ledger turns are resolved through
// the canonical fact path before their projection is discarded.
func (w *Watcher) projectMissingWorkersLocked(missing []missingPollWorker) []SessionEvent {
	events := make([]SessionEvent, 0, len(missing))
	for _, item := range missing {
		id := item.id
		if w.workers[id] != item.owner || w.workerEpoch[id] != item.epoch {
			continue
		}
		old := w.workers[id]
		delete(w.workers, id)
		delete(w.startPins, id)
		delete(w.prevContent, id)
		delete(w.hidden, id)
		delete(w.delegated, id)
		delete(w.workerEpoch, id)
		delete(w.ledgerTurns, id)
		delete(w.appliedFactIDs, id)
		delete(w.ledgerTurnReadAt, id)
		delete(w.handed, id)
		delete(w.handedOver, id)
		delete(w.probeLossSince, id)
		delete(w.providerSignals, id)
		archived := cloneWorker(old)
		if archived != nil {
			archived.State = classifier.StateRemoved
		}
		events = append(events, SessionEvent{Type: "worker_removed", WorkerID: id, Worker: archived, OldState: string(old.State), NewState: string(classifier.StateRemoved), TurnID: item.turn.TurnID})
	}
	return events
}

func (w *Watcher) collectMissingPollEvidence(missing []missingPollWorker, probe ProviderActivityProbe) []missingPollWorker {
	resolved := make([]missingPollWorker, 0, len(missing))
	for _, item := range missing {
		w.mu.RLock()
		current := w.workers[item.id] == item.owner && w.workerEpoch[item.id] == item.epoch
		w.mu.RUnlock()
		if !current {
			continue
		}
		// A newly-created target can be absent from one successful inventory
		// while the host is still publishing the Session. Keep the in-memory owner
		// when an exact target probe still proves Mewla's durable marker; the next
		// poll will observe the pane normally. Removing it here makes the
		// readiness handoff report a false foreign-target ownership failure.
		owned, ownershipErr := w.targetIsDurablyOwned(item.id)
		if ownershipErr != nil {
			// A successful inventory can race a daemon reload or a temporary
			// control-socket outage. The marker probe is then Unknown, not proof
			// that the live Worker disappeared. Retain the canonical owner and
			// let the next authoritative inventory retry the observation.
			if errors.Is(ownershipErr, ErrOwnershipProbeUnavailable) {
				continue
			}
		} else if owned {
			continue
		}
		if item.turn.TurnID != "" && !TurnImmutable(item.turn.Status) {
			if err := w.resolveRemovedTurnFacts(item.id, item.workerSnap, item.turn, probe); err != nil {
				continue // Retain the projection so the next inventory retries persistence, never input.
			}
		}
		w.releaseUnreadPrompt(item, probe)
		if probe != nil {
			probe.ForgetProviderActivity(item.id)
		}
		resolved = append(resolved, item)
	}
	return resolved
}

// collectPollEvidence reads activity and the canonical turn ledger without
// holding the watcher mutex. It is the evidence boundary between Session
// observation and the locked Session projection.
func (w *Watcher) collectPollEvidence(prepared []preparedPollWorker, processes map[int]processInfo, probe classifier.ActivityProbe, providerProbe ProviderActivityProbe) []probedPollWorker {
	results := make([]probedPollWorker, 0, len(prepared))
	for _, item := range prepared {
		activity := classifier.ActivitySignal{}
		if probe != nil {
			activity = probe.Infer(classifier.ActivityInput{Worker: item.workerSnap, PaneContent: item.content})
			activity = w.withDialogCapture(item.id, item.workerSnap, activity)
			activity = w.enrichPrompt(item.id, withChoicePrompt(activity, item.content))
			activity = w.standDownUnasked(item.id, activity, item.now)
		}
		turn, hasTurn, turnErr := w.ledgerTurnFor(item.id, item.now)
		overTurnID := ""
		if hasTurn && turnErr == nil && TurnTerminal(turn.Status) {
			overTurnID = turn.TurnID
		}
		pendingList, pendingErr := w.pendingInputAdmissions(item.id)
		if turnErr == nil && pendingErr == nil {
			turn, hasTurn = w.syncPromptGate(item.id, item.workerSnap, item.alive, activity, turn, hasTurn, pendingList)
			if hasTurn {
				// Filing may have promoted a pending admission to this turn.
				pendingList, pendingErr = w.pendingInputAdmissions(item.id)
			}
		}
		hasPending := len(pendingList) > 0
		if pendingErr != nil {
			turnErr = pendingErr
		}
		provider := ProviderActivityObservation{}
		if providerProbe != nil && pendingErr == nil && (item.workerSnap.Hidden || hasPending || (hasTurn && turnErr == nil && !TurnImmutable(turn.Status))) {
			provider = providerProbe.ObserveProviderActivity(item.workerSnap, item.now)
			w.noteProviderObservation(item.workerSnap.Command, provider)
		} else if providerProbe != nil && w.providerFamilyDown(item.workerSnap.Command) {
			// While its family's provider refuses requests every Session of
			// the family is read, for availability only: a Worker that reported
			// done before its request finished has a settled Turn, and that
			// request completing is the provider answering again.
			w.noteProviderObservation(item.workerSnap.Command, providerProbe.ObserveProviderActivity(item.workerSnap, item.now))
		}
		if hasPending && providerFactRelevant(provider) {
			for _, pending := range pendingList {
				if _, resolved := w.resolvePendingProviderAdmission(pending, provider, item.now); resolved {
					turn, hasTurn, turnErr = w.ledgerTurnAuthoritative(item.id, item.now)
				}
			}
		}
		// An ended agent Mewla relaunches is not a lost Turn; one it does not
		// relaunch is, with words of how it ended (agent_relaunch.go).
		held, ended := w.observeAgentEnd(item, turn, hasTurn && turnErr == nil, pendingList, provider)
		held = held || w.endIsStale(item)
		if !held && hasTurn && turnErr == nil && !TurnImmutable(turn.Status) {
			turn = w.applyPollFacts(item.id, item.alive, item.deadStatus, item.now, turn, provider, ended)
		}
		waits := false
		if turnErr == nil && item.workerSnap.Delegated && !item.workerSnap.Hidden {
			waits = w.observeHanded(item, held, activity, turn, hasTurn, pendingList, provider, providerProbe)
		}
		if providerProbe != nil && !item.workerSnap.Hidden && !hasPending && !waits && (!hasTurn || turnErr != nil || TurnImmutable(turn.Status)) {
			providerProbe.ForgetProviderActivity(item.id)
		}
		asleepUntil := time.Time{}
		if asleep, ok := providerProbe.(ProviderSleepProbe); ok {
			asleepUntil = asleep.AsleepUntil(item.id)
		}
		results = append(results, probedPollWorker{preparedPollWorker: item, activity: activity, provider: provider, turn: turn, hasTurn: hasTurn, turnErr: turnErr, overTurnID: overTurnID, pending: pendingList, asleepUntil: asleepUntil})
	}
	return results
}

func (w *Watcher) compactWorkerOrderLocked() {
	next := w.workerOrder[:0]
	for _, id := range w.workerOrder {
		if _, ok := w.workers[id]; ok {
			next = append(next, id)
		}
	}
	w.workerOrder = next
}

// restoreTurnTranscriptBindingLocked restores the ledger-recorded provider
// transcript binding onto the Session command (Pi owned --session/--session-dir
// path). The ledger is the durable truth recorded at admission; the Session
// label is only an advisory cache.
func (w *Watcher) restoreTurnTranscriptBindingLocked(worker *classifier.Worker, turn TurnSnapshot) {
	if worker == nil || strings.TrimSpace(worker.ID) == "" {
		return
	}
	binding := turn.TranscriptBinding
	if binding.Empty() {
		// The ledger always records the provider-native binding at admission;
		// there is no backfill path for rows that predate it.
		return
	}
	if strings.TrimSpace(binding.Provider) != "pi" ||
		commandExecutableBase(worker.Command) != "pi" {
		return
	}
	owned := commandExecutableBase(worker.Command) + " " + binding.PiFlag + " " + shellquote.Word(binding.PiPath)
	if strings.TrimSpace(worker.Command) != owned {
		worker.Command = owned
	}
}

// projectDelegatedTurn projects the canonical ledger turn onto the Session
// (list/capture/close/Work all read this same canonical owner). Hints are
// attached notes only: they never change the status text.
// Approval is a current interaction gate, not provider completion. Do not let
// a historical accepted/running ledger fact conceal a visible approval prompt.
// The ledger remains authoritative for settlement; this gate clears on the
// next poll when the live adapter no longer observes it.
//
// The hidden Brain host is the one exception to "settlement wins": its ledger
// only records review hand-offs, while the person chats with Brain without
// opening a turn. A settled host turn therefore says nothing about whether
// Brain is waiting on a choice, plan approval, or permission prompt right now,
// so a visible gate still projects blocked. Worker turns stay final once settled.
func projectDelegatedActivity(worker *classifier.Worker, turn TurnSnapshot, activity classifier.ActivitySignal) (classifier.WorkerState, string) {
	state, summary := projectDelegatedTurn(worker, turn)
	hostGate := worker != nil && worker.Hidden
	if (hostGate || !TurnImmutable(turn.Status)) && activity.State == classifier.StateBlocked {
		worker.Attention = "user_input"
		worker.NeedsAttention = true
		worker.LastProgressAt = nil
		worker.ExpectedNextCheckAt = nil
		worker.LeaseSeconds = 0
		return classifier.StateBlocked, activity.Summary
	}
	return state, summary
}

// lastWords is what the Worker last said, for a line that has nothing newer:
// while its turn goes on or its end is unknown. Under a question or a failure
// the old words would read as that question or that failure.
func lastWords(state classifier.WorkerState, turn TurnSnapshot) string {
	if state == classifier.StateRunning || state == classifier.StateUnknown {
		return turn.Said
	}
	return ""
}

func projectDelegatedTurn(worker *classifier.Worker, turn TurnSnapshot) (classifier.WorkerState, string) {
	var state classifier.WorkerState
	summary := strings.TrimSpace(turn.Summary)
	if turn.ControlState == TurnControlOwnershipLost {
		if worker != nil {
			worker.Attention = "ownership_lost"
			worker.NeedsAttention = true
		}
		summary := strings.TrimSpace(turn.Summary)
		if !strings.HasPrefix(summary, OwnershipLostSummary) {
			summary = OwnershipLostSummary + "; outcome is unknown"
		}
		return classifier.StateUnknown, strings.TrimSuffix(summary, "; outcome is unknown") + "; inspect and recover"
	}
	switch turn.Status {
	case TurnAdmitted:
		state = classifier.StateUnknown
		summary = "Delegated input outcome pending; observing provider activity"
	case TurnAccepted:
		state = classifier.StateRunning
		if summary == "" {
			summary = "Delegated turn started"
		}
	case TurnRunning:
		state = classifier.StateRunning
		if summary == "" {
			summary = "Delegated turn running"
		}
	case TurnBlocked:
		state = classifier.StateBlocked
		if summary == "" {
			summary = "Delegated Session needs input"
		}
	case TurnDone:
		state = classifier.StateDone
		if summary == "" {
			summary = "Delegated turn completed"
		}
	case TurnFailed:
		state = classifier.StateFailed
		if summary == "" {
			summary = "Delegated turn failed"
		}
	case TurnUnknown:
		state = classifier.StateUnknown
		if summary == "" {
			summary = "Delegated Session outcome is unknown; inspect and reconcile"
		}
	default:
		state = classifier.StateUnknown
	}
	if worker != nil && turn.Status == TurnBlocked {
		worker.Attention = "user_input"
		worker.NeedsAttention = true
	} else if worker != nil {
		worker.Attention = "none"
		worker.NeedsAttention = false
	}
	return state, summary
}

// clearStaleAttemptMetadata removes terminal-attempt projection residue (a
// sticky done/failed attention, phase, event kind, or lease from a
// non-canonical Control report) while a canonical turn owns the Session.
// Control terminal reports are hints only for pre-contract/provider-native
// Turns, while exact matching SignalProtocol terminal facts are canonical.
// Leaving hint metadata attached to an Admitted/Accepted/Running turn would
// expose the impossible combination event_kind=done with canonical
// status=running. A live running/blocked lease is never cleared: it drives
// session.stale.
func clearStaleAttemptMetadata(worker *classifier.Worker) {
	if worker == nil {
		return
	}
	terminalAttempt := worker.Attention == "done" || worker.Attention == "failed" ||
		worker.State == classifier.StateDone || worker.State == classifier.StateFailed ||
		worker.EventKind == "done"
	if !terminalAttempt {
		return
	}
	worker.Attention = "none"
	worker.NeedsAttention = false
	worker.Phase = ""
	worker.TaskClass = ""
	worker.EventKind = ""
	worker.DetailsJSON = ""
	worker.LastProgressAt = nil
	worker.ExpectedNextCheckAt = nil
	worker.LeaseSeconds = 0
}

// ledgerTurnFor returns the canonical ledger snapshot for the session, re-
// reading the durable ledger at most every two seconds. The cache is a pure
// projection: every ApplyTurnFact result refreshes it, and every re-read
// refreshes from the authoritative record.
func (w *Watcher) ledgerTurnFor(sessionID string, now time.Time) (TurnSnapshot, bool, error) {
	if w == nil || w.turnLedger == nil {
		return TurnSnapshot{}, false, nil
	}
	w.mu.RLock()
	cached, hasCached := w.ledgerTurns[sessionID]
	readAt := w.ledgerTurnReadAt[sessionID]
	w.mu.RUnlock()
	if hasCached && now.Sub(readAt) < 2*time.Second {
		return cached, true, nil
	}
	turn, hasTurn, err := w.turnLedger.Turn(sessionID)
	if err != nil {
		return turn, hasTurn, err
	}
	if hasTurn {
		w.mu.Lock()
		w.ledgerTurns[sessionID] = turn
		w.ledgerTurnReadAt[sessionID] = now
		w.mu.Unlock()
	}
	return turn, hasTurn, nil
}

// ledgerTurnAuthoritative bypasses and refreshes the short poll projection
// cache. Transaction boundaries such as post-input rebind use this path so a
// freshly admitted/reused Turn is visible immediately.
func (w *Watcher) ledgerTurnAuthoritative(
	sessionID string,
	now time.Time,
) (TurnSnapshot, bool, error) {
	if w == nil || w.turnLedger == nil {
		return TurnSnapshot{}, false, nil
	}
	turn, hasTurn, err := w.turnLedger.Turn(sessionID)
	if err != nil {
		return turn, hasTurn, err
	}
	w.mu.Lock()
	if hasTurn {
		w.ledgerTurns[sessionID] = turn
		w.ledgerTurnReadAt[sessionID] = now
	} else {
		delete(w.ledgerTurns, sessionID)
		delete(w.ledgerTurnReadAt, sessionID)
	}
	w.mu.Unlock()
	return turn, hasTurn, nil
}

func (w *Watcher) pendingInputAdmissions(sessionID string) ([]InputAdmission, error) {
	if w == nil || w.turnLedger == nil {
		return nil, nil
	}
	ledger, ok := w.turnLedger.(InputAdmissionLedger)
	if !ok {
		return nil, nil
	}
	return ledger.PendingInputAdmissions(sessionID)
}

// resolvePendingProviderAdmission is the restart/crash recovery path for the
// same canonical submission transaction. It consumes only an exact provider
// admission tuple whose digest equals the pending payload; the Session's receipt state
// is irrelevant to canonical ownership and input is never replayed here.
func (w *Watcher) resolvePendingProviderAdmission(
	submission InputAdmission,
	provider ProviderActivityObservation,
	now time.Time,
) (InputAdmission, bool) {
	if w == nil || w.turnLedger == nil {
		return InputAdmission{}, false
	}
	ledger, ok := w.turnLedger.(InputAdmissionLedger)
	if !ok {
		return InputAdmission{}, false
	}
	// The provider's own facts are free to compare; proving the pane's
	// process identity costs session host calls and a process snapshot. Poll runs
	// this for every pending admission, so the identity is proven only for the
	// one admission the provider actually reported.
	switch strings.TrimSpace(provider.Status) {
	case "running", "completed", "failed", "interrupted", "cancelled":
	default:
		return InputAdmission{}, false
	}
	admission := AdmissionFromObservation(provider)
	// A provider that wrapped the submitted bytes in a transport envelope (a
	// Claude paste behind Mewla's typed prefix) reports the wrapped digest
	// first; its unwrapped digest is the payload's. The admission records the
	// exact submitted digest, as the confirm path and admissionForTurn do.
	payload := strings.TrimSpace(submission.PayloadSHA256)
	if payload != "" && strings.TrimSpace(provider.InputUnwrappedSHA256) == payload {
		admission.SHA256 = payload
	}
	if strings.TrimSpace(provider.ID) == "" || admission.Empty() ||
		strings.TrimSpace(admission.SHA256) != payload {
		return InputAdmission{}, false
	}
	identity, known := w.targetForSession(submission.SessionID)
	if !known || delegatedTurnIdentity(identity) != submission.ProcessIdentity ||
		w.currentPaneGeneration(submission.SessionID) != submission.PaneGeneration {
		return InputAdmission{}, false
	}
	resolved, err := ledger.ResolveInputAdmission(InputAdmissionResolution{
		SessionID: submission.SessionID, ProposedTurnID: submission.ProposedTurnID,
		Receipt: submission.Receipt, PayloadSHA256: submission.PayloadSHA256,
		ActivityID: strings.TrimSpace(provider.ID), Admission: admission,
		ResolvedAt: now.UTC(),
	})
	return resolved, err == nil
}

// providerEvidenceLossWindow bounds a consecutive provider-evidence loss
// (transcript unlocatable/unreadable) before the watcher emits exactly one
// canonical session.uncertain for the current turn. It is deliberately
// generous so a healthy provider's pre-first-flush window (Pi session files
// appear at first write; OpenCode session rows commit with the first message)
// never fabricates uncertainty, while a genuinely lost source stays bounded.
const providerEvidenceLossWindow = 90 * time.Second

// applyPollFacts applies one poll's provider + liveness observations through
// the single canonical reducer and returns the latest snapshot. It runs for
// every mutable ledger-tracked turn regardless of whether a Provider probe
// is installed: only the Provider observation is gated, so liveness facts
// always reach the reducer.
//
// Liveness-derived terminal attribution is deliberately absent (Round 4):
// production Session primitives cannot prove that a dead pane's exit status
// belongs to the exact recorded process lifetime — wrapper/shell panes can
// propagate a replaced child's status, nil/empty/unreadable process
// snapshots prove nothing, and dead-pane identity reads fail closed. A dead
// pane therefore always resolves end-of-identity Unknown + session.uncertain
// exactly once, never Failed; only a bound Provider terminal fact may decide
// Failed.
func (w *Watcher) applyPollFacts(
	id string,
	alive bool,
	deadStatus int,
	now time.Time,
	turn TurnSnapshot,
	provider ProviderActivityObservation,
	ended string,
) TurnSnapshot {
	ledger := w.turnLedger
	if ledger == nil || TurnImmutable(turn.Status) {
		return turn
	}
	provider = providerObservationForTurn(provider, turn)
	facts := []TurnFact{}
	if providerFactRelevant(provider) {
		if fact := admissionFactFromObservation(id, turn, provider); fact != nil {
			facts = append(facts, *fact)
		}
		if fact := activityFactFromObservation(id, turn, provider); fact != nil {
			facts = append(facts, *fact)
		}
	}
	// Bounded provider-evidence loss (transcript unlocatable/unreadable): a
	// successful read with no new fact is never a loss; only a provably lost
	// source drives the canonical session.uncertain, exactly once per turn
	// (deterministic FactID). A healthy recovery before the window resets the
	// streak. The reducer ignores the fact for non-current turns and upgrades
	// Unknown monotonically when a bound terminal becomes readable (C.2.4).
	w.mu.Lock()
	if provider.ProbeState.Loss() {
		state, ok := w.probeLossSince[id]
		if !ok || state.turnID != turn.TurnID || state.since.IsZero() {
			// A new current turn starts a new evidence-loss streak; the
			// predecessor's loss can never make this turn immediately uncertain.
			state = probeLossState{turnID: turn.TurnID, since: now}
			w.probeLossSince[id] = state
		} else if now.Sub(state.since) >= providerEvidenceLossWindow {
			facts = append(facts, TurnFact{
				SessionID: id,
				TurnID:    turn.TurnID,
				Class:     EvidenceProvider,
				Kind:      "uncertain",
				SourceID:  "provider-loss\x00" + turn.TurnID,
				At:        now,
				Summary:   "Delegated Session provider evidence is unreadable; outcome is unknown",
			})
		}
	} else {
		delete(w.probeLossSince, id)
	}
	w.mu.Unlock()
	if !alive {
		if deadStatus >= 0 {
			// A dead pane with a readable exit status still cannot attribute
			// that status to the exact recorded process lifetime: the pane
			// root may be a wrapper that propagated a replaced child's exit,
			// the process snapshot may be nil/empty/unreadable (a missing PID
			// proves nothing), and dead-pane identity reads fail closed in
			// production. The liveness-derived Failed path is removed
			// entirely: end-of-identity resolves Unknown + session.uncertain,
			// exactly once; only a bound Provider terminal may decide Failed.
			facts = append(facts, TurnFact{
				SessionID:   id,
				TurnID:      turn.TurnID,
				Class:       EvidenceLiveness,
				Kind:        "uncertain",
				ProcessDead: true,
				SourceID:    "liveness\x00" + turn.ProcessIdentity + "\x00process-dead",
				At:          now,
				Summary:     "Delegated provider process exited; outcome is unknown",
				Ended:       ended,
				DetailsJSON: w.lossDetails(id, turn, false, now),
			})
		}
		// PaneAbsent (no dead status readable): transient absence never
		// terminalizes (CR.3).
	} else if generation := w.observedPaneGeneration(id); generation != "" &&
		strings.TrimSpace(turn.PaneGeneration) != "" && generation != turn.PaneGeneration {
		// A different live pane identity owns the target: the recorded
		// process is provably gone (CR.3 SessionReplaced).
		facts = append(facts, TurnFact{
			SessionID:       id,
			TurnID:          turn.TurnID,
			Class:           EvidenceLiveness,
			Kind:            "uncertain",
			SessionReplaced: true,
			SourceID:        "liveness\x00" + turn.ProcessIdentity + "\x00session-replaced",
			At:              now,
			Summary:         "Delegated Session was replaced; outcome is unknown",
		})
	}
	for _, fact := range facts {
		factID := fact.TurnFactIDFor()
		w.mu.RLock()
		applied := w.appliedFactIDs[id] == factID
		w.mu.RUnlock()
		if applied {
			continue
		}
		snapshot, changed, err := ledger.ApplyTurnFact(fact)
		if err != nil {
			continue
		}
		w.mu.Lock()
		w.appliedFactIDs[id] = factID
		if changed {
			w.ledgerTurns[id] = snapshot
			w.ledgerTurnReadAt[id] = now
			turn = snapshot
		}
		w.mu.Unlock()
	}
	return turn
}

// resolveRemovedTurnFacts applies a removed session's provider facts (a bound
// terminal readable at death decides first) and then the end-of-identity
// liveness fact, per the same canonical reducer. The recorded identity is
// considered gone because the target is absent from a successful inventory.
// Unknown turns are still probed so a readable bound terminal upgrades them.
func (w *Watcher) resolveRemovedTurnFacts(
	id string,
	worker classifier.Worker,
	turn TurnSnapshot,
	probe ProviderActivityProbe,
) error {
	if TurnImmutable(turn.Status) {
		return nil
	}
	w.mu.RLock()
	ledger := w.turnLedger
	w.mu.RUnlock()
	if ledger == nil {
		return fmt.Errorf("removed Session has no turn ledger")
	}
	now := time.Now().UTC()
	provider := ProviderActivityObservation{}
	if probe != nil {
		provider = probe.ObserveProviderActivity(worker, now)
	}
	provider = providerObservationForTurn(provider, turn)
	if providerFactRelevant(provider) {
		if fact := admissionFactFromObservation(id, turn, provider); fact != nil {
			if _, _, err := ledger.ApplyTurnFact(*fact); err != nil {
				return err
			}
		}
		if fact := activityFactFromObservation(id, turn, provider); fact != nil {
			if _, _, err := ledger.ApplyTurnFact(*fact); err != nil {
				return err
			}
		}
	}
	// ProcessDead, no bound terminal readable: Unknown + session.uncertain.
	_, _, err := ledger.ApplyTurnFact(TurnFact{
		SessionID:   id,
		TurnID:      turn.TurnID,
		Class:       EvidenceLiveness,
		Kind:        "uncertain",
		ProcessDead: true,
		SourceID:    "liveness\x00" + turn.ProcessIdentity + "\x00process-dead",
		At:          now,
		Summary:     "Delegated Session disappeared; outcome is unknown",
		DetailsJSON: w.lossDetails(id, turn, true, now),
	})
	return err
}

// lossDetails is what a Session being settled as lost left behind, taken
// once: only while its turn is not Unknown yet (a dead pane is seen again on
// every poll, and the reducer acts on the first fact only).
func (w *Watcher) lossDetails(id string, turn TurnSnapshot, gone bool, now time.Time) string {
	if turn.Status == TurnUnknown {
		return ""
	}
	return leftBehindDetails(w.leftBehind(id, gone, now))
}

func providerFactRelevant(provider ProviderActivityObservation) bool {
	return strings.TrimSpace(provider.ID) != "" ||
		strings.TrimSpace(provider.AdmissionID) != "" ||
		!provider.StartedAt.IsZero()
}

// providerObservationForTurn selects the exact activity identity already
// recorded by the canonical turn. Reusable provider sessions expose only
// their latest Activity as the ordinary projection, but the bounded terminal
// metadata from the same authoritative source can safely settle an older
// stuck turn when — and only when — its full ActivityID matches. Admission
// fields are cleared for a historical selection because they describe the
// source's latest input, not the selected older activity.
func providerObservationForTurn(
	provider ProviderActivityObservation,
	turn TurnSnapshot,
) ProviderActivityObservation {
	activityID := strings.TrimSpace(turn.ActivityID)
	if activityID == "" && strings.TrimSpace(turn.QueuedBehindActivityID) != "" &&
		strings.TrimSpace(provider.ID) == strings.TrimSpace(turn.QueuedBehindActivityID) {
		// The provider has accepted this Turn's admission but is still running the
		// Activity that preceded it. Preserve the admission tuple for audit while
		// withholding Activity lifecycle facts until native promotion occurs.
		provider.ID = ""
		provider.Status = ""
		provider.StartedAt = time.Time{}
		provider.SettledAt = time.Time{}
		return provider
	}
	if activityID == "" || strings.TrimSpace(provider.ID) == activityID {
		return provider
	}
	for index := len(provider.TerminalActivities) - 1; index >= 0; index-- {
		terminal := provider.TerminalActivities[index]
		if strings.TrimSpace(terminal.ID) != activityID {
			continue
		}
		provider.ID = strings.TrimSpace(terminal.ID)
		provider.Status = strings.TrimSpace(terminal.Status)
		provider.StartedAt = terminal.StartedAt.UTC()
		provider.SettledAt = terminal.SettledAt.UTC()
		provider.AdmissionStream = ""
		provider.AdmissionID = ""
		provider.AdmissionCursor = 0
		provider.AdmissionAt = time.Time{}
		provider.InputSHA256 = ""
		provider.InputUnwrappedSHA256 = ""
		return provider
	}
	return provider
}

// admissionFactFromObservation derives the admission-correlated fact for an
// Admitted/Accepted turn with no recorded provider identity. The admission
// tuple must start inside the turn's admission window (C.6).
func admissionFactFromObservation(sessionID string, turn TurnSnapshot, provider ProviderActivityObservation) *TurnFact {
	if turn.Status != TurnAdmitted && turn.Status != TurnAccepted {
		return nil
	}
	if turn.HasAdmission || strings.TrimSpace(provider.AdmissionID) == "" {
		return nil
	}
	if !provider.StartedAt.IsZero() && provider.StartedAt.Before(turn.AcceptedAt) {
		return nil
	}
	return &TurnFact{
		SessionID:  sessionID,
		TurnID:     turn.TurnID,
		Class:      EvidenceProvider,
		Kind:       "admission",
		SourceID:   fmt.Sprintf("provider\x00%s\x00%s\x00%s\x00%d", sessionID, strings.TrimSpace(provider.AdmissionStream), strings.TrimSpace(provider.AdmissionID), provider.AdmissionCursor),
		Cursor:     provider.AdmissionCursor,
		Admission:  admissionForTurn(turn, provider),
		ActivityID: strings.TrimSpace(provider.ID),
		StartedAt:  provider.StartedAt,
		At:         time.Now().UTC(),
		Summary:    "Provider admitted the delegated input",
	}
}

// admissionForTurn is the provider admission tuple as the turn's ledger
// records it. A provider that wrapped the submitted bytes in a transport
// envelope (a Claude paste) reports the wrapped digest first; when the unwrapped
// one is the turn's own payload, the tuple carries that exact submitted digest,
// as the admission transaction records it, so later facts keep binding.
func admissionForTurn(turn TurnSnapshot, provider ProviderActivityObservation) TurnAdmission {
	admission := AdmissionFromObservation(provider)
	payload := strings.TrimSpace(turn.PayloadSHA256)
	if payload != "" && (strings.TrimSpace(provider.InputSHA256) == payload ||
		strings.TrimSpace(provider.InputUnwrappedSHA256) == payload) {
		admission.SHA256 = payload
	}
	return admission
}

// activityFactFromObservation derives the provider activity fact (running /
// done / failed). The source identity is the adapter's native durable
// activity identity plus its monotone cursor, so the deterministic FactID
// dedupes across restart and reorder.
func activityFactFromObservation(sessionID string, turn TurnSnapshot, provider ProviderActivityObservation) *TurnFact {
	kind := ""
	switch strings.TrimSpace(provider.Status) {
	case "running":
		kind = "running"
	case "completed":
		kind = "done"
	case "failed", "interrupted", "cancelled":
		kind = "failed"
	default:
		return nil
	}
	return &TurnFact{
		SessionID:  sessionID,
		TurnID:     turn.TurnID,
		Class:      EvidenceProvider,
		Kind:       kind,
		SourceID:   ProviderFactSourceID(sessionID, provider),
		Cursor:     provider.AdmissionCursor,
		Admission:  admissionForTurn(turn, provider),
		ActivityID: strings.TrimSpace(provider.ID),
		StartedAt:  provider.StartedAt,
		SettledAt:  provider.SettledAt,
		At:         time.Now().UTC(),
		Summary:    "Delegated provider activity " + strings.TrimSpace(provider.Status),
	}
}

// observedPaneGeneration is the generation of a Session this poll has just
// seen alive. The backend answers it from the id alone, so the poll's own
// observation already answers it; asking the backend again would start a
// process per Worker per poll to learn the id it was given. An id the backend
// could not have issued has none.
func (w *Watcher) observedPaneGeneration(sessionID string) string {
	w.mu.RLock()
	sources := w.pollSources
	w.mu.RUnlock()
	if sources != nil && sources.PaneGeneration != nil {
		return sources.PaneGeneration(sessionID)
	}
	return w.sessions().observedGeneration(sessionID)
}

func (w *Watcher) currentPaneGeneration(sessionID string) string {
	// The test-only poll source seam can supply the pane generation directly
	// so end-to-end tests exercise the identity gate without a session host.
	w.mu.RLock()
	sources := w.pollSources
	w.mu.RUnlock()
	if sources != nil && sources.PaneGeneration != nil {
		return sources.PaneGeneration(sessionID)
	}
	owner := w.sessionInputOwner()
	if owner == nil {
		return ""
	}
	return owner.io.pane(sessionID).generation
}

// sessionActivityAdvanced reports whether a poll apply advanced meaningful
// Session activity: pane content change, status transition, or a delegated
// turn appearing / changing identity / settling. Repeated no-op observations
// (same content, same state, same turn) never advance it. First observations
// are handled by sessionDiscoveryActivityTime instead.
func sessionActivityAdvanced(
	contentChanged bool,
	oldState, newState classifier.WorkerState,
	previousTurn TurnSnapshot,
	hadPreviousTurn bool,
	turn TurnSnapshot,
	hasTurn bool,
) bool {
	if contentChanged || oldState != newState {
		return true
	}
	return hasTurn && (!hadPreviousTurn ||
		previousTurn.TurnID != turn.TurnID ||
		previousTurn.Status != turn.Status)
}

// sessionDiscoveryActivityTime returns the most trustworthy real activity
// time available when a Session is first observed (fresh watcher, daemon
// restart, or a brand-new pane). It never returns observation/poll time.
// Sources, latest wins: delegated turn settlement, turn acceptance, last
// structured progress, authoritative provider activity, process start time.
func sessionDiscoveryActivityTime(
	worker *classifier.Worker,
	turn TurnSnapshot,
	hasTurn bool,
	provider ProviderActivityObservation,
) time.Time {
	var latest time.Time
	if worker != nil {
		if worker.LastProgressAt != nil && worker.LastProgressAt.After(latest) {
			latest = *worker.LastProgressAt
		}
		if worker.StartedAt.After(latest) {
			latest = worker.StartedAt
		}
	}
	if hasTurn {
		if turn.SettledAt != nil && turn.SettledAt.After(latest) {
			latest = *turn.SettledAt
		}
		if turn.AcceptedAt.After(latest) {
			latest = turn.AcceptedAt
		}
	}
	if provider.StartedAt.After(latest) {
		latest = provider.StartedAt
	}
	if provider.SettledAt.After(latest) {
		latest = provider.SettledAt
	}
	if latest.IsZero() {
		return time.Time{}
	}
	return latest.UTC()
}

func (w *Watcher) pollNowValue() time.Time {
	if w != nil && w.pollNow != nil {
		return w.pollNow().UTC()
	}
	return time.Now().UTC()
}

func changedPaneLines(previous, next string) []string {
	previousLines := strings.Split(previous, "\n")
	nextLines := strings.Split(next, "\n")
	if len(nextLines) > len(previousLines) && linesEqual(previousLines, nextLines[:len(previousLines)]) {
		return nextLines[len(previousLines):]
	}
	return lastN(nextLines, 12)
}

func linesEqual(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func cloneWorker(worker *classifier.Worker) *classifier.Worker {
	if worker == nil {
		return nil
	}
	cp := *worker
	if worker.LastLines != nil {
		cp.LastLines = append([]string(nil), worker.LastLines...)
	}
	if worker.LastProgressAt != nil {
		at := *worker.LastProgressAt
		cp.LastProgressAt = &at
	}
	if worker.ExpectedNextCheckAt != nil {
		at := *worker.ExpectedNextCheckAt
		cp.ExpectedNextCheckAt = &at
	}
	if worker.RunningSince != nil {
		at := *worker.RunningSince
		cp.RunningSince = &at
	}
	if worker.AsleepUntil != nil {
		at := *worker.AsleepUntil
		cp.AsleepUntil = &at
	}
	if worker.ProgressRefusedAt != nil {
		at := *worker.ProgressRefusedAt
		cp.ProgressRefusedAt = &at
	}
	if worker.Relaunch != nil {
		relaunch := *worker.Relaunch
		cp.Relaunch = &relaunch
	}
	return &cp
}

type workerMetadataSnapshot struct {
	name                string
	project             string
	cwd                 string
	command             string
	processID           int
	hidden              bool
	phase               string
	attention           string
	taskClass           string
	eventKind           string
	detailsJSON         string
	needsAttention      bool
	lastProgressAt      int64
	expectedNextCheckAt int64
	leaseSeconds        int
	asleepUntil         int64
	handed              string
	delegated           bool
	// prompt is the prompt's Shape: its ID, its showing, and what the
	// transcript completed it with since.
	prompt string
}

func workerMetadataSnapshotFor(worker *classifier.Worker) workerMetadataSnapshot {
	if worker == nil {
		return workerMetadataSnapshot{}
	}
	return workerMetadataSnapshot{
		prompt:              worker.Prompt.Shape(),
		name:                worker.Name,
		project:             worker.Project,
		cwd:                 worker.Cwd,
		command:             worker.Command,
		processID:           worker.ProcessID,
		hidden:              worker.Hidden,
		phase:               worker.Phase,
		attention:           worker.Attention,
		taskClass:           worker.TaskClass,
		eventKind:           worker.EventKind,
		detailsJSON:         worker.DetailsJSON,
		needsAttention:      worker.NeedsAttention,
		leaseSeconds:        worker.LeaseSeconds,
		delegated:           worker.Delegated,
		asleepUntil:         unixNanoOrZero(worker.AsleepUntil),
		handed:              worker.Handed,
		lastProgressAt:      unixNanoOrZero(worker.LastProgressAt),
		expectedNextCheckAt: unixNanoOrZero(worker.ExpectedNextCheckAt),
	}
}

func workerMetadataChanged(previous workerMetadataSnapshot, worker *classifier.Worker) bool {
	return previous != workerMetadataSnapshotFor(worker)
}

func unixNanoOrZero(value *time.Time) int64 {
	if value == nil {
		return 0
	}
	return value.UnixNano()
}

// classifyPaneAndApplyProgressInvalidation is the poll classify step: classify
// pane text, then clear progress metadata only for authoritative terminal
// outcomes (blocked always; failed unless explicit progress protects).
func classifyPaneAndApplyProgressInvalidation(worker *classifier.Worker, alive bool, lines []string, now time.Time) (classifier.WorkerState, string) {
	worker.PaneAlive = alive
	classified, summary := classifier.Classify(alive, lines, worker.Command)
	if classified == classifier.StateBlocked ||
		(classified == classifier.StateFailed && !classifier.ExplicitProgressProtectsAgainstPaneFailed(worker, now)) {
		worker.LastProgressAt = nil
		worker.ExpectedNextCheckAt = nil
		worker.LeaseSeconds = 0
	}
	return classified, summary
}

// sessionPane is one owned Session as the backend's inventory reports it,
// labels included.
type sessionPane struct {
	target           string // the backend's Session id; opaque outside the backend
	name             string // window name (e.g. "claude", "node")
	cwd              string // owned Session cwd
	command          string // owned Session command
	piSessionBinding string // durable Pi ownership binding (label piSession)
	panePID          int
	hidden           bool
	delegated        bool
	resourceUnit     string
	executorID       string    // executors.toml entry the Session was launched from
	agentControl     string    // the agent's control socket
	activity         int64     // the second the Session last printed
	dead             bool      // the Session's process has exited
	exitSignal       string    // the signal that ended it, if any
	exitedAt         time.Time // when it exited
}

// capturePaneContent captures the content of an owned Session. The second
// result reports liveness; the third is the recorded exit status when the
// Session's process has exited, or -1 when unknown. Exit status is
// authoritative abnormal-exit evidence only for the recorded Session identity;
// absence of the Session is never death by itself.
func (w *Watcher) capturePaneContent(target string) (string, bool, int) {
	if w == nil {
		return "", false, -1
	}
	if content, alive, deadStatus, ok := w.screens.reuse(target); ok {
		return content, alive, deadStatus
	}
	startedAt, startedUnix := w.screens.readStarted()
	content, alive, deadStatus := w.sessions().captureState(target)
	w.screens.remember(target, content, alive, deadStatus, startedAt, startedUnix)
	return content, alive, deadStatus
}

// CapturePaneContent returns a plain-text snapshot of an owned Session.
func (w *Watcher) CapturePaneContent(sessionID string) (string, error) {
	if remote, ok := w.remoteFor(sessionID); ok {
		reply, err := w.invokeRemote(remote, sessionID, RemoteCapture, RemoteArgs{})
		return reply.Text, err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return "", fmt.Errorf("missing session id")
	}
	if _, ownershipErr := w.ResolveDelegatedControl(sessionID); ownershipErr != nil {
		return "", ownershipErr
	}
	text, err := w.sessions().captureRecent(sessionID)
	if err != nil {
		return "", err
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text, nil
}

// SendKey sends a single named key to the owned Session.
func (w *Watcher) SendKey(sessionID, key string) error {
	if remote, ok := w.remoteFor(sessionID); ok {
		_, err := w.invokeRemote(remote, sessionID, RemoteSendKey, RemoteArgs{Key: key})
		return err
	}
	sessionID = strings.TrimSpace(sessionID)
	key = strings.TrimSpace(key)
	if sessionID == "" {
		return fmt.Errorf("missing session id")
	}
	if key == "" {
		return fmt.Errorf("missing key")
	}
	if !allowedSessionKey(key) {
		return fmt.Errorf("unsupported key %q", key)
	}
	identity, known := w.targetForSession(sessionID)
	if !known {
		return fmt.Errorf("target provider could not be proven; key was not sent")
	}
	resolver := w.targetForSession
	action := func() error {
		if err := guardTargetIdentity(resolver, sessionID, identity); err != nil {
			return err
		}
		return w.sessions().sendKeys(sessionID, key)
	}
	return w.sessionInputOwner().serialized(sessionID, action)
}

func allowedSessionKey(key string) bool {
	if len(key) == 1 && allowedLiteralKeyByte(key[0]) {
		return true
	}
	switch key {
	case "Enter", "Escape", "Up", "Down", "Left", "Right", "Tab", "BTab", "Space":
		return true
	default:
		return false
	}
}

// WaitForPaneProcessExit waits until the pane's provider process (processID)
// is gone or the timeout elapses. Returns true only when the process exited.
func (w *Watcher) WaitForPaneProcessExit(sessionID string, processID int, timeout time.Duration) bool {
	if w == nil || processID <= 0 {
		return false
	}
	sessionID = strings.TrimSpace(sessionID)
	_, _, snapshot := w.pollReaders()
	deadline := time.Now().Add(timeout)
	for {
		// A failed ps is not evidence that the process exited.
		if processes := snapshot(); processes != nil {
			if _, alive := processes[processID]; !alive {
				return true
			}
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// WaitForPaneCommand waits until the pane's provider process executable base
// matches commandBase (e.g. "codex") or the timeout elapses.
func (w *Watcher) WaitForPaneCommand(sessionID, commandBase string, timeout time.Duration) bool {
	_, ok := w.WaitForPaneCommandProcessID(sessionID, commandBase, timeout)
	return ok
}

// WaitForPaneCommandProcessID proves the requested provider command and
// returns the exact live process identity that satisfied the proof.
func (w *Watcher) WaitForPaneCommandProcessID(sessionID, commandBase string, timeout time.Duration) (int, bool) {
	if w == nil || w.targetProcessResolver == nil {
		return 0, false
	}
	sessionID = strings.TrimSpace(sessionID)
	commandBase = strings.TrimSpace(commandBase)
	deadline := time.Now().Add(timeout)
	for {
		if identity, ok := w.targetProcessResolver(sessionID); ok {
			if commandExecutableBase(identity.Command) == commandBase {
				return identity.ProcessID, identity.ProcessID > 0
			}
		}
		if !time.Now().Before(deadline) {
			return 0, false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func allowedLiteralKeyByte(key byte) bool {
	return (key >= '1' && key <= '9') ||
		(key >= 'a' && key <= 'z') ||
		(key >= 'A' && key <= 'Z')
}

// SendInput sends text to an owned Session and treats trailing newlines as submit.
func (w *Watcher) SendInput(sessionID, text string) error {
	if remote, ok := w.remoteFor(sessionID); ok {
		_, err := w.invokeRemote(remote, sessionID, RemoteSendInput, RemoteArgs{Text: text})
		return err
	}
	identity, known := w.targetForSession(sessionID)
	if !known {
		return definitelyNotSubmitted("", fmt.Errorf("target provider could not be proven"))
	}
	resolver := w.targetForSession
	body, submit := splitSubmitInput(text)
	if submit && body != "" {
		_, err := w.handOverMessage(sessionID, body, func() (InputResult, error) {
			return w.sessionInputOwner().submit(
				sessionID,
				identity,
				resolver,
				identity.Command,
				body,
				"",
			)
		})
		return err
	}
	return w.sessionInputOwner().serialized(sessionID, func() error {
		if err := guardTargetIdentity(resolver, sessionID, identity); err != nil {
			return definitelyNotSubmitted("", err)
		}
		return w.sendDraftInputLocked(sessionID, text, submitDelay(identity.Command), nil)
	})
}

// SendInputWithReceipt submits through the shared Session Input owner and
// records the stable receiver receipt after the provider submit key.
func (w *Watcher) SendInputWithReceipt(sessionID, text, receipt string) error {
	_, err := w.SendInputWithReceiptResult(sessionID, text, receipt)
	return err
}

func (w *Watcher) SendInputWithReceiptResult(sessionID, text, receipt string) (InputResult, error) {
	if remote, ok := w.remoteFor(sessionID); ok {
		return w.remoteInput(remote, sessionID, RemoteSendInputReceipt, receipt, RemoteArgs{Text: text, Receipt: receipt})
	}
	receipt = strings.TrimSpace(receipt)
	if receipt == "" {
		return InputResult{Outcome: InputNotSubmitted}, definitelyNotSubmitted("", fmt.Errorf("input receipt is required"))
	}
	identity, known := w.targetForSession(sessionID)
	if !known {
		err := definitelyNotSubmitted(receipt, fmt.Errorf("target provider could not be proven"))
		return InputResult{Outcome: InputNotSubmitted, Receipt: receipt}, err
	}
	if text == "" {
		err := definitelyNotSubmitted(receipt, fmt.Errorf("receipt input payload is empty"))
		return InputResult{Outcome: InputNotSubmitted, Receipt: receipt}, err
	}
	pane := &sessionClaudeChoicePane{watcher: w, sessionID: sessionID, identity: identity}
	if err := w.refuseInputUnderPrompt(pane, sessionID, receipt); err != nil {
		return InputResult{Outcome: InputNotSubmitted, Receipt: receipt}, err
	}
	return w.handOverMessage(sessionID, text, func() (InputResult, error) {
		return w.sessionInputOwner().submit(
			sessionID,
			identity,
			w.targetForSession,
			identity.Command,
			text,
			receipt,
		)
	})
}

// SendInputWithReceiptWhenReadyResult is the initial-provider counterpart to
// SendInputWithReceiptResult. It waits only until a newly launched Harness can
// safely accept input, then crosses the same identity-bound receipt queue.
// Established live Sessions must use SendInputWithReceiptResult directly.
func (w *Watcher) SendInputWithReceiptWhenReadyResult(
	sessionID, command, payload string,
	receiptFor InputReceiptForGeneration,
) (InputResult, OwnedGeneration, error) {
	if remote, ok := w.remoteFor(sessionID); ok {
		return w.remoteSendInputReceiptReady(remote, sessionID, command, payload, receiptFor)
	}
	if receiptFor == nil {
		err := definitelyNotSubmitted("", fmt.Errorf("input receipt authority is required"))
		return InputResult{Outcome: InputNotSubmitted}, OwnedGeneration{}, err
	}
	if payload == "" {
		err := definitelyNotSubmitted("", fmt.Errorf("receipt input payload is empty"))
		return InputResult{Outcome: InputNotSubmitted}, OwnedGeneration{}, err
	}
	resolver := w.targetForSession
	identity, err := w.resolveLaunchIdentity(sessionID, command, "", inputReadyTimeout(strings.TrimSpace(command)))
	if err != nil {
		return InputResult{Outcome: InputNotSubmitted}, OwnedGeneration{}, err
	}
	if !w.waitForInputReadyGuarded(
		sessionID,
		identity.Command,
		inputReadyTimeout(identity.Command),
		func() error { return guardTargetIdentity(resolver, sessionID, identity) },
	) && needsInputReadinessWait(identity.Command, "") {
		err := workerInputNotReady(identity.Command)
		return InputResult{Outcome: InputNotSubmitted}, OwnedGeneration{}, err
	}
	paneGeneration := strings.TrimSpace(w.currentPaneGeneration(sessionID))
	if paneGeneration == "" {
		err := definitelyNotSubmitted("", fmt.Errorf("Session generation is temporarily unavailable for %s", sessionID))
		return InputResult{Outcome: InputNotSubmitted}, OwnedGeneration{}, err
	}
	owned := ownedGenerationForTarget(sessionID, identity, paneGeneration)
	receipt := strings.TrimSpace(receiptFor(owned))
	if receipt == "" {
		err := definitelyNotSubmitted("", fmt.Errorf("input receipt authority returned an empty receipt"))
		return InputResult{Outcome: InputNotSubmitted}, OwnedGeneration{}, err
	}
	result, err := w.sessionInputOwner().submit(
		sessionID,
		identity,
		resolver,
		identity.Command,
		payload,
		receipt,
	)
	return result, owned, err
}

// InputReceiptResult reads the existing Session Input receipt ledger without
// submitting or reconstructing the original payload. For a canonical pending
// submission, a missing receipt proves non-submission only when its frozen
// process and pane generation still match the current target; replacement is
// returned as an error so callers hold without replay.
func (w *Watcher) InputReceiptResult(sessionID, receipt string) (InputResult, bool, error) {
	if remote, ok := w.remoteFor(sessionID); ok {
		reply, err := w.invokeRemote(remote, sessionID, RemoteInputReceipt, RemoteArgs{Receipt: receipt})
		if reply.Input == nil {
			return InputResult{Receipt: receipt}, false, err
		}
		return *reply.Input, reply.OK, err
	}
	receipt = strings.TrimSpace(receipt)
	if receipt == "" {
		return InputResult{Outcome: InputNotSubmitted}, false, fmt.Errorf("input receipt is required")
	}
	identity, known := w.targetForSession(sessionID)
	if !known {
		return InputResult{Outcome: InputNotSubmitted, Receipt: receipt}, false, fmt.Errorf("target provider could not be proven")
	}
	return w.sessionInputOwner().receiptOutcome(
		sessionID,
		identity,
		w.targetForSession,
		receipt,
	)
}

// SendInputWhenReady waits for a newly started agent UI to be ready, then sends
// text. Unknown executors are treated as ready immediately. Known Codex,
// Claude, Grok, Pi, and OpenCode UIs must reach an input prompt so Mewla does not
// paste a task into a startup screen before the composer can accept Enter-to-send.
func (w *Watcher) SendInputWhenReady(sessionID, command, text string) error {
	if remote, ok := w.remoteFor(sessionID); ok {
		_, err := w.invokeRemote(remote, sessionID, RemoteSendInputReady, RemoteArgs{Command: command, Text: text})
		return err
	}
	return w.sendInputWhenReadyAttempt(sessionID, command, text, inputReadyTimeout(command))
}

// inputReadyRetryInterval is the pause between bounded readiness attempts. The
// attempts themselves poll the pane far more often; the pause only spaces out
// full per-attempt timeouts.
const inputReadyRetryInterval = 250 * time.Millisecond

// SendInputWhenReadyBudgeted bounds the initial delegated handoff for one
// scheduled occurrence. The exact spawned provider input surface must become
// attributable and ready within budget; a definitely-not-submitted attempt
// (ErrAgentInputNotReady) may retry within the same budget while the spawned
// identity stays attributable. Ambiguous admission or loss of the spawned
// identity (the session ended without notification) fails closed immediately
// and is never replayed blindly. A non-positive budget keeps the legacy
// single-attempt behavior.
func (w *Watcher) SendInputWhenReadyBudgeted(sessionID, command, text string, budget time.Duration) error {
	if remote, ok := w.remoteFor(sessionID); ok {
		_, err := w.invokeRemote(remote, sessionID, RemoteSendInputReady, RemoteArgs{Command: command, Text: text, Budget: budget})
		return err
	}
	if budget <= 0 {
		return w.SendInputWhenReady(sessionID, command, text)
	}
	deadline := w.admissionNowValue().Add(budget)
	for {
		timeout := inputReadyTimeout(command)
		if remaining := deadline.Sub(w.admissionNowValue()); remaining < timeout {
			timeout = remaining
		}
		err := w.sendInputWhenReadyAttempt(sessionID, command, text, timeout)
		if err == nil || !errors.Is(err, ErrWorkerInputNotReady) {
			return err
		}
		if !w.admissionNowValue().Before(deadline) {
			return err
		}
		w.admissionSleepValue(inputReadyRetryInterval)
	}
}

// sendInputWhenReadyAttempt is one bounded ready-and-submit attempt against the
// exact spawned target identity. Identity attribution is capped at the
// adapter's per-attempt window so a session that ended without notification
// fails fast instead of consuming the whole occurrence budget; the readiness
// wait then uses the remainder. Only a readiness timeout returns
// ErrAgentInputNotReady (retryable); an unprovable or replaced identity and any
// ambiguous submission are terminal for the occurrence.
func (w *Watcher) sendInputWhenReadyAttempt(
	sessionID, command, text string,
	timeout time.Duration,
) error {
	resolver := w.targetForSession
	identityTimeout := timeout
	if perAttempt := inputReadyTimeout(command); perAttempt < identityTimeout {
		identityTimeout = perAttempt
	}
	identity, err := w.resolveLaunchIdentity(sessionID, command, "", identityTimeout)
	if err != nil {
		return err
	}
	command = identity.Command
	guard := func() error {
		return guardTargetIdentity(resolver, sessionID, identity)
	}
	if !w.waitForInputReadyGuarded(sessionID, command, timeout, guard) &&
		needsInputReadinessWait(command, "") {
		return workerInputNotReady(command)
	}
	body, submit := splitSubmitInput(text)
	if submit && body != "" {
		_, err := w.sessionInputOwner().submit(sessionID, identity, resolver, command, body, "")
		return err
	}
	return w.sessionInputOwner().serialized(sessionID, func() error {
		if err := guard(); err != nil {
			return definitelyNotSubmitted("", err)
		}
		// The non-submit draft send is a server-local mutation: route it
		// through the target's own Session exactly like the submit path.
		return w.sendDraftInputLocked(sessionID, text, submitDelay(command), nil)
	})
}

// SubmitDelegatedInputWhenReady submits an initial delegated turn and durably
// binds its identity to the same Session input boundary.
func (w *Watcher) SubmitDelegatedInputWhenReady(
	sessionID, command, payload, workID, turnID string,
	acceptedAt time.Time,
) (InputResult, error) {
	if remote, ok := w.remoteFor(sessionID); ok {
		return w.remoteInput(remote, sessionID, RemoteSubmitDelegatedReady, turnID, RemoteArgs{Command: command, Text: payload, WorkID: workID, TurnID: turnID, At: acceptedAt})
	}
	return w.submitDelegatedInputWhenReadyAttempt(
		sessionID, command, payload, workID, turnID, acceptedAt, inputReadyTimeout(command),
	)
}

// SubmitDelegatedInputWhenReadyBudgeted retries only the pre-mutation
// ErrAgentInputNotReady outcome while the exact spawned identity remains
// attributable. The turn id is stable across attempts; once any submission
// may have started, the result returns immediately and is never replayed.
func (w *Watcher) SubmitDelegatedInputWhenReadyBudgeted(
	sessionID, command, payload, workID, turnID string,
	acceptedAt time.Time,
	budget time.Duration,
) (InputResult, error) {
	if remote, ok := w.remoteFor(sessionID); ok {
		return w.remoteInput(remote, sessionID, RemoteSubmitDelegatedReady, turnID, RemoteArgs{Command: command, Text: payload, WorkID: workID, TurnID: turnID, At: acceptedAt, Budget: budget})
	}
	if budget <= 0 {
		return w.SubmitDelegatedInputWhenReady(sessionID, command, payload, workID, turnID, acceptedAt)
	}
	deadline := w.admissionNowValue().Add(budget)
	for {
		timeout := inputReadyTimeout(command)
		if remaining := deadline.Sub(w.admissionNowValue()); remaining < timeout {
			timeout = remaining
		}
		result, err := w.submitDelegatedInputWhenReadyAttempt(
			sessionID, command, payload, workID, turnID, acceptedAt, timeout,
		)
		if err == nil || !errors.Is(err, ErrWorkerInputNotReady) {
			return result, err
		}
		if !w.admissionNowValue().Before(deadline) {
			return result, err
		}
		w.admissionSleepValue(inputReadyRetryInterval)
	}
}

func (w *Watcher) submitDelegatedInputWhenReadyAttempt(
	sessionID, command, payload, workID, turnID string,
	acceptedAt time.Time,
	timeout time.Duration,
) (InputResult, error) {
	resolver := w.targetForSession
	identityTimeout := timeout
	if perAttempt := inputReadyTimeout(command); perAttempt < identityTimeout {
		identityTimeout = perAttempt
	}
	identity, err := w.resolveLaunchIdentity(sessionID, command, turnID, identityTimeout)
	if err != nil {
		return InputResult{Outcome: InputNotSubmitted, Receipt: turnID}, err
	}
	if !w.waitForInputReadyGuarded(sessionID, identity.Command, timeout, func() error {
		return guardTargetIdentity(resolver, sessionID, identity)
	}) && needsInputReadinessWait(identity.Command, "") {
		return InputResult{Outcome: InputNotSubmitted, Receipt: turnID},
			workerInputNotReady(identity.Command)
	}
	draft := delegatedTurnDraft{
		WorkID:            strings.TrimSpace(workID),
		ID:                strings.TrimSpace(turnID),
		AcceptedAt:        acceptedAt.UTC(),
		ProcessIdentity:   delegatedTurnIdentity(identity),
		TranscriptBinding: transcriptBindingForCommand(identity.Command),
		SignalProtocol:    true,
	}
	// Kept before it is sent: an agent that dies before it checks in on this
	// prompt gets it again if its conversation never held it.
	w.keepDelegatedPrompt(sessionID, payload, draft)
	result, err := w.handOver(sessionID, draft.ID, func() (InputResult, error) {
		return w.sessionInputOwner().submitDelegated(
			sessionID, identity, resolver, identity.Command, payload, draft,
			w.delegatedInputConfirmer(sessionID, identity.Command),
		)
	})
	_, _, _ = w.ledgerTurnAuthoritative(sessionID, time.Now().UTC())
	return result, err
}

// SubmitDelegatedInput submits a follow-up delegated turn through the same
// durable input owner used for the initial handoff.
func (w *Watcher) SubmitDelegatedInput(
	sessionID, payload, turnID string,
	acceptedAt time.Time,
) (InputResult, error) {
	if remote, ok := w.remoteFor(sessionID); ok {
		return w.remoteInput(remote, sessionID, RemoteSubmitDelegated, turnID, RemoteArgs{Text: payload, TurnID: turnID, At: acceptedAt})
	}
	if _, ownershipErr := w.ResolveOwnedGeneration(sessionID); ownershipErr != nil {
		return InputResult{Outcome: InputNotSubmitted, Receipt: turnID},
			definitelyNotSubmitted(turnID, ownershipErr)
	}
	identity, known := w.targetForSession(sessionID)
	if !known {
		return InputResult{Outcome: InputNotSubmitted, Receipt: turnID},
			definitelyNotSubmitted(turnID, fmt.Errorf("target provider could not be proven"))
	}
	draft := delegatedTurnDraft{
		ID:                strings.TrimSpace(turnID),
		AcceptedAt:        acceptedAt.UTC(),
		ProcessIdentity:   delegatedTurnIdentity(identity),
		TranscriptBinding: transcriptBindingForCommand(identity.Command),
		SignalProtocol:    true,
	}
	w.keepDelegatedPrompt(sessionID, payload, draft)
	result, err := w.handOver(sessionID, draft.ID, func() (InputResult, error) {
		return w.sessionInputOwner().submitDelegated(
			sessionID, identity, w.targetForSession, identity.Command, payload, draft,
			w.delegatedInputConfirmer(sessionID, identity.Command),
		)
	})
	if err != nil {
		if errors.Is(err, errDelegatedProviderOwnershipMismatch) {
			// Provider Activity is admission evidence, not Session control
			// authority. A live unrelated Activity blocks this input, but the
			// target may still be perfectly safe to inspect or retry later.
		} else {
			_, _ = w.ResolveOwnedGeneration(sessionID)
		}
	}
	_, _, _ = w.ledgerTurnAuthoritative(sessionID, time.Now().UTC())
	return result, err
}

// SubmitDelegatedWorkInput submits an automatic Work continuation with its
// exact lifecycle purpose attached before provider mutation.
func (w *Watcher) SubmitDelegatedWorkInput(
	sessionID, payload, workID, turnID, purpose, purposeID string,
	acceptedAt time.Time,
) (InputResult, error) {
	if remote, ok := w.remoteFor(sessionID); ok {
		return w.remoteInput(remote, sessionID, RemoteSubmitDelegatedWork, turnID, RemoteArgs{Text: payload, WorkID: workID, TurnID: turnID, Purpose: purpose, PurposeID: purposeID, At: acceptedAt})
	}
	if _, ownershipErr := w.ResolveOwnedGeneration(sessionID); ownershipErr != nil {
		return InputResult{Outcome: InputNotSubmitted, Receipt: turnID},
			definitelyNotSubmitted(turnID, ownershipErr)
	}
	identity, known := w.targetForSession(sessionID)
	if !known {
		return InputResult{Outcome: InputNotSubmitted, Receipt: turnID},
			definitelyNotSubmitted(turnID, fmt.Errorf("target provider could not be proven"))
	}
	draft := delegatedTurnDraft{
		WorkID: strings.TrimSpace(workID), ID: strings.TrimSpace(turnID), AcceptedAt: acceptedAt.UTC(),
		ProcessIdentity: delegatedTurnIdentity(identity), TranscriptBinding: transcriptBindingForCommand(identity.Command),
		SignalProtocol: true, Purpose: strings.TrimSpace(purpose), PurposeID: strings.TrimSpace(purposeID),
	}
	w.keepDelegatedPrompt(sessionID, payload, draft)
	result, err := w.handOver(sessionID, draft.ID, func() (InputResult, error) {
		return w.sessionInputOwner().submitDelegated(
			sessionID, identity, w.targetForSession, identity.Command, payload, draft,
			w.delegatedInputConfirmer(sessionID, identity.Command),
		)
	})
	_, _, _ = w.ledgerTurnAuthoritative(sessionID, time.Now().UTC())
	return result, err
}

// SubmitBrainHostInput admits a direct Brain Event as a real canonical
// provider Turn. The provider Turn ID is also the unique transport receipt;
// the canonical Event identity remains in Work state and the random handling
// token proves this exact claim. It reuses the sole Session Input owner and
// provider-neutral admission confirmer; there is no second scheduler.
func (w *Watcher) SubmitBrainHostInput(
	sessionID, payload, claimToken, workID, providerTurnID string,
	acceptedAt time.Time,
) (InputResult, error) {
	if remote, ok := w.remoteFor(sessionID); ok {
		_ = remote
		return InputResult{Outcome: InputNotSubmitted, Receipt: providerTurnID, TurnID: providerTurnID},
			definitelyNotSubmitted(providerTurnID, fmt.Errorf("Brain's own Session never runs on another computer"))
	}
	if _, ownershipErr := w.ResolveBrainHostGeneration(sessionID); ownershipErr != nil {
		return InputResult{Outcome: InputNotSubmitted, Receipt: providerTurnID, TurnID: providerTurnID},
			definitelyNotSubmitted(providerTurnID, ownershipErr)
	}
	identity, known := w.targetForSession(sessionID)
	if !known {
		return InputResult{Outcome: InputNotSubmitted, Receipt: providerTurnID, TurnID: providerTurnID},
			definitelyNotSubmitted(providerTurnID, fmt.Errorf("target provider could not be proven"))
	}
	result, err := w.sessionInputOwner().submitHost(
		sessionID,
		identity,
		w.targetForSession,
		identity.Command,
		payload,
		delegatedTurnDraft{
			WorkID:            strings.TrimSpace(workID),
			ID:                strings.TrimSpace(providerTurnID),
			Receipt:           strings.TrimSpace(providerTurnID),
			ClaimToken:        strings.TrimSpace(claimToken),
			AcceptedAt:        acceptedAt.UTC(),
			ProcessIdentity:   delegatedTurnIdentity(identity),
			TranscriptBinding: transcriptBindingForCommand(identity.Command),
		},
		w.delegatedInputConfirmer(sessionID, identity.Command),
	)
	_, _, _ = w.ledgerTurnAuthoritative(sessionID, time.Now().UTC())
	return result, err
}

// transcriptBindingForCommand records the provider-native transcript identity
// known at admission. Only a Mewla-owned Pi launch carries an admission-time
// binding (the owned --session/--session-dir path); other providers discover
// their transcript identity from live evidence and bind via provider facts.
func transcriptBindingForCommand(command string) TranscriptBinding {
	flag, path := piOwnedLaunchFlag(command)
	if flag == "" || path == "" {
		return TranscriptBinding{}
	}
	return TranscriptBinding{Provider: "pi", PiFlag: flag, PiPath: path}
}

func (w *Watcher) delegatedInputConfirmer(
	sessionID string,
	command string,
) delegatedInputConfirmer {
	observe := func() (ProviderActivityObservation, error) {
		worker := w.GetWorker(sessionID)
		if worker == nil {
			return ProviderActivityObservation{}, fmt.Errorf("provider Session disappeared")
		}
		w.mu.RLock()
		providerProbe := w.providerActivityProbe
		w.mu.RUnlock()
		if providerProbe == nil {
			return ProviderActivityObservation{}, fmt.Errorf("provider admission probe is unavailable")
		}
		return providerProbe.ObserveProviderActivity(*worker, w.admissionNowValue()), nil
	}
	return delegatedInputConfirmer{
		baseline: func() (delegatedInputBaseline, error) {
			observation, err := observe()
			if err != nil {
				return delegatedInputBaseline{}, err
			}
			return delegatedInputBaseline{
				Admission: delegatedAdmissionEvidenceFromObservation(observation),
				Provider:  observation,
			}, nil
		},
		confirm: func(
			baseline delegatedAdmissionEvidence,
			mutationBoundary time.Time,
			payloadSHA256 string,
		) (delegatedInputConfirmation, error) {
			deadline := w.admissionNowValue().Add(w.admissionTimeoutValue(command))
			for {
				observation, err := observe()
				if err != nil {
					return delegatedInputConfirmation{Outcome: InputAmbiguous}, err
				}
				evidence := delegatedAdmissionEvidenceFromObservation(observation)
				switch correlateDelegatedAdmission(
					baseline,
					evidence,
					mutationBoundary,
					payloadSHA256,
				) {
				case delegatedAdmissionAccepted:
					// Persist the exact submitted digest, including when the provider
					// added a strictly recognized paste envelope.
					evidence.InputSHA256 = strings.TrimSpace(payloadSHA256)
					return delegatedInputConfirmation{
						Outcome:          InputAccepted,
						ProviderActivity: strings.TrimSpace(observation.ID),
						Admission:        evidence,
					}, nil
				case delegatedAdmissionMismatched:
					return delegatedInputConfirmation{Outcome: InputAmbiguous},
						fmt.Errorf("provider admitted input bytes that did not match the submitted UTF-8 payload")
				}
				if !w.admissionNowValue().Before(deadline) {
					return delegatedInputConfirmation{Outcome: InputAmbiguous},
						fmt.Errorf("provider submit may have mutated the composer, but no correlated provider admission was observed")
				}
				w.admissionSleepValue(50 * time.Millisecond)
			}
		},
	}
}

type delegatedAdmissionCorrelation uint8

const (
	delegatedAdmissionMissing delegatedAdmissionCorrelation = iota
	delegatedAdmissionMismatched
	delegatedAdmissionAccepted
)

func delegatedAdmissionEvidenceFromObservation(
	observation ProviderActivityObservation,
) delegatedAdmissionEvidence {
	return delegatedAdmissionEvidence{
		Stream:               strings.TrimSpace(observation.AdmissionStream),
		ID:                   strings.TrimSpace(observation.AdmissionID),
		Cursor:               observation.AdmissionCursor,
		StartedAt:            observation.AdmissionAt.UTC(),
		InputSHA256:          strings.TrimSpace(observation.InputSHA256),
		InputUnwrappedSHA256: strings.TrimSpace(observation.InputUnwrappedSHA256),
	}
}

func correlateDelegatedAdmission(
	baseline delegatedAdmissionEvidence,
	current delegatedAdmissionEvidence,
	mutationBoundary time.Time,
	payloadSHA256 string,
) delegatedAdmissionCorrelation {
	// A provider admission identity is meaningful only as a complete tuple.
	// In particular, an event ID or cursor cannot be compared across streams.
	if current.Stream == "" || current.ID == "" ||
		current.Cursor == 0 || current.InputSHA256 == "" {
		return delegatedAdmissionMissing
	}
	if baseline.Stream != "" {
		if current.Stream != baseline.Stream ||
			current.Cursor <= baseline.Cursor ||
			(baseline.ID != "" && current.ID == baseline.ID) {
			return delegatedAdmissionMissing
		}
	}
	if !current.StartedAt.IsZero() &&
		current.StartedAt.Before(mutationBoundary.UTC()) {
		return delegatedAdmissionMissing
	}
	if !current.matchesPayload(strings.TrimSpace(payloadSHA256)) {
		return delegatedAdmissionMismatched
	}
	return delegatedAdmissionAccepted
}

func (w *Watcher) admissionNowValue() time.Time {
	if w != nil && w.admissionNow != nil {
		return w.admissionNow().UTC()
	}
	return time.Now().UTC()
}

func (w *Watcher) admissionSleepValue(duration time.Duration) {
	if w != nil && w.admissionSleep != nil {
		w.admissionSleep(duration)
		return
	}
	time.Sleep(duration)
}

func (w *Watcher) submitSleepValue(duration time.Duration) {
	if w != nil && w.submitSleep != nil {
		w.submitSleep(duration)
		return
	}
	time.Sleep(duration)
}

func (w *Watcher) admissionTimeoutValue(command string) time.Duration {
	if w != nil && w.admissionTimeout != nil {
		return w.admissionTimeout(command)
	}
	return inputReadyTimeout(command)
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func (w *Watcher) sendDraftInputLocked(
	sessionID string,
	text string,
	submitDelay time.Duration,
	guard func() error,
) error {
	body, submit := splitDraftInput(text)
	if body != "" {
		if err := w.sendLiteralInputGuarded(sessionID, body, guard); err != nil {
			return err
		}
	}
	if submit {
		if body != "" {
			w.submitSleepValue(submitDelay)
		}
		if guard != nil {
			if err := guard(); err != nil {
				return err
			}
		}
		return w.sessions().sendKeys(sessionID, "Enter")
	}
	return nil
}

func (w *Watcher) waitForInputReadyGuarded(
	sessionID string,
	command string,
	timeout time.Duration,
	guard func() error,
) bool {
	if !needsInputReadinessWait(command, "") {
		return guard == nil || guard() == nil
	}
	deadline := time.Now().Add(timeout)
	advancedWorkspaceTrustPrompt := false
	firstRun := claudeFirstRun{}
	for {
		if guard != nil && guard() != nil {
			return false
		}
		_, capturePane, _ := w.pollReaders()
		content, alive, _ := capturePane(sessionID)
		if !alive {
			return false
		}
		if screen := claudeFirstRunScreen(command, content); screen != "" {
			if firstRun.due(screen, time.Now()) {
				if guard != nil && guard() != nil {
					return false
				}
				if w.sessions().sendKeys(sessionID, "Enter") != nil {
					return false
				}
				firstRun[screen] = time.Now()
			}
			if time.Now().After(deadline) {
				return false
			}
			time.Sleep(300 * time.Millisecond)
			continue
		}
		var advanced, ok bool
		advancedWorkspaceTrustPrompt, advanced, ok = advanceStartupTrustPromptOnce(
			advancedWorkspaceTrustPrompt,
			command,
			content,
			guard,
			func(key string) error {
				keys := []string{key}
				if key == piProjectTrustSessionKey {
					// Pi's trust picker defaults to the persistent "Trust" entry.
					// Choose the explicitly session-only entry so admission never
					// mutates Pi's project trust configuration.
					keys = []string{"Down", "Down", "Enter"}
				}
				return w.sessions().sendKeys(sessionID, keys...)
			},
		)
		if !ok {
			return false
		}
		if advanced {
			time.Sleep(500 * time.Millisecond)
			continue
		}
		if isWorkerInputReady(command, content) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func isCodexCommand(command string) bool {
	return commandExecutableBase(command) == "codex"
}

func isGrokCommand(command string) bool {
	base := commandExecutableBase(command)
	return base == "grok" || strings.HasPrefix(base, "grok-")
}

func isClaudeCommand(command string) bool {
	base := commandExecutableBase(command)
	return base == "claude" || base == "cc"
}

func isPiCommand(command string) bool {
	return commandExecutableBase(command) == "pi"
}

// isAntigravityCommand is Google's Antigravity CLI, the program "agy". The
// program "antigravity" is the desktop app launcher and is not an agent here.
func isAntigravityCommand(command string) bool {
	return commandExecutableBase(command) == "agy"
}

func isOpenCodeCommand(command string) bool {
	return commandExecutableBase(command) == "opencode"
}

// commandExecutableBase returns filepath.Base of the launch executable.
// Direct commands use field 0. Mewla Host PATH wrapping uses the shape:
//
//	env [NAME=value...] [--] executable [args...]
//
// Only that optional env prefix is recognized. Assignment values may be
// shell-quoted (as withCLIOnPath/shellquote.Quote produce) and can contain
// spaces. Later arguments are never scanned for provider names, and env
// without an executable yields "".
func commandExecutableBase(command string) string {
	fields := splitLaunchFields(command)
	if len(fields) == 0 {
		return ""
	}
	index := 0
	if fields[0] == "env" {
		index = 1
		for index < len(fields) {
			if fields[index] == "--" {
				index++
				break
			}
			if !looksLikeEnvAssignment(fields[index]) {
				break
			}
			index++
		}
	}
	if index >= len(fields) {
		return ""
	}
	return filepath.Base(fields[index])
}

// splitLaunchFields splits a Mewla launch command on whitespace while keeping
// single-quoted spans intact so shellquote.Quote PATH values with spaces stay one
// assignment token. It is not a general shell parser.
func splitLaunchFields(command string) []string {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil
	}
	fields := make([]string, 0, 8)
	var token strings.Builder
	inSingle := false
	flush := func() {
		if token.Len() == 0 {
			return
		}
		fields = append(fields, token.String())
		token.Reset()
	}
	for i := 0; i < len(command); i++ {
		ch := command[i]
		if inSingle {
			token.WriteByte(ch)
			if ch == '\'' {
				inSingle = false
			}
			continue
		}
		switch ch {
		case '\'':
			token.WriteByte(ch)
			inSingle = true
		case ' ', '\t', '\n', '\r':
			flush()
		default:
			token.WriteByte(ch)
		}
	}
	flush()
	return fields
}

func looksLikeEnvAssignment(token string) bool {
	eq := strings.IndexByte(token, '=')
	if eq <= 0 {
		return false
	}
	for _, r := range token[:eq] {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
		default:
			return false
		}
	}
	return true
}

// activitySignalCaptured infers activity from a capture that says what it proves.
func (w *Watcher) activitySignalCaptured(worker classifier.Worker, paneContent string, capture *classifier.CaptureInfo) classifier.ActivitySignal {
	w.mu.RLock()
	probe := w.activityProbe
	w.mu.RUnlock()
	if probe == nil {
		return classifier.ActivitySignal{}
	}
	return probe.Infer(classifier.ActivityInput{Worker: worker, PaneContent: paneContent, Capture: capture})
}

func (w *Watcher) activitySignal(worker classifier.Worker, paneContent string) classifier.ActivitySignal {
	w.mu.RLock()
	probe := w.activityProbe
	w.mu.RUnlock()
	if probe == nil {
		return classifier.ActivitySignal{}
	}
	return probe.Infer(classifier.ActivityInput{Worker: worker, PaneContent: paneContent})
}

func (w *Watcher) sendLiteralInputGuarded(sessionID, body string, guard func() error) error {
	for _, chunk := range splitStringByMaxBytes(body, sendInputChunkBytes) {
		if chunk == "" {
			continue
		}
		if guard != nil {
			if err := guard(); err != nil {
				return err
			}
		}
		if err := w.sessions().sendLiteral(sessionID, chunk); err != nil {
			return err
		}
	}
	return nil
}

func splitDraftInput(text string) (body string, submit bool) {
	submit = strings.HasSuffix(text, "\n") || strings.HasSuffix(text, "\r")
	if submit {
		text = strings.TrimRight(text, "\r\n")
	}
	return text, submit
}

// splitSubmitInput treats exactly one final line ending as the transport
// submit delimiter. Any earlier trailing line endings remain payload bytes.
func splitSubmitInput(text string) (body string, submit bool) {
	switch {
	case strings.HasSuffix(text, "\r\n"):
		return strings.TrimSuffix(text, "\r\n"), true
	case strings.HasSuffix(text, "\n"):
		return strings.TrimSuffix(text, "\n"), true
	case strings.HasSuffix(text, "\r"):
		return strings.TrimSuffix(text, "\r"), true
	default:
		return text, false
	}
}

func splitStringByMaxBytes(value string, maxBytes int) []string {
	if value == "" {
		return nil
	}
	if maxBytes <= 0 || len(value) <= maxBytes {
		return []string{value}
	}
	chunks := make([]string, 0, (len(value)/maxBytes)+1)
	start := 0
	size := 0
	for index, r := range value {
		runeBytes := len(string(r))
		if size > 0 && size+runeBytes > maxBytes {
			chunks = append(chunks, value[start:index])
			start = index
			size = 0
		}
		size += runeBytes
	}
	if start < len(value) {
		chunks = append(chunks, value[start:])
	}
	return chunks
}

// SendAction executes a predefined action on an owned pane. The only
// production action is "pause", sent by the app's stop control: an agent with a
// typed way to stop its turn is stopped there, any other gets Ctrl-C.
func (w *Watcher) SendAction(sessionID, action string) error {
	if remote, ok := w.remoteFor(sessionID); ok {
		_, err := w.invokeRemote(remote, sessionID, RemoteSendAction, RemoteArgs{Action: action})
		return err
	}
	var keys []string
	switch action {
	case "pause":
		keys = []string{"C-c"}
	default:
		return fmt.Errorf("unknown action: %s", action)
	}
	w.mu.RLock()
	owner := w.sessionInput
	w.mu.RUnlock()
	identity, known := w.targetForSession(sessionID)
	if !known {
		return fmt.Errorf("target provider could not be proven; action was not sent")
	}
	resolver := w.targetForSession
	send := func() error {
		if err := guardTargetIdentity(resolver, sessionID, identity); err != nil {
			return err
		}
		if owner != nil && owner.interrupt != nil {
			if handled, err := owner.interrupt(sessionID); handled {
				return err
			}
		}
		// Read before Ctrl-C ends the turn: the turn it interrupts.
		scope, endCommands := w.turnCommandScopeFor(sessionID)
		if err := w.sessions().sendKeys(sessionID, keys...); err != nil {
			return err
		}
		if endCommands {
			w.stopTurnCommands(identity.ProcessID, scope)
		}
		return nil
	}
	return w.sessionInputOwner().serialized(sessionID, send)
}

type CreateSessionOptions struct {
	PrepareLaunch func(string) (string, error)
	Cwd           string
	Command       string
	Name          string
	Detached      bool
	Hidden        bool
	Env           map[string]string
	// PromptSuggestion turns Claude Code's next-prompt suggestion on: only for
	// a Session the person talks to in Chat (Brain's Host, one they open), never
	// a delegated one, whatever this says.
	PromptSuggestion bool
	ProgressEnv      bool
	// PrepareWorkspace applies the provider adapter before starting a delegated process.
	PrepareWorkspace func(command, cwd string, env map[string]string) (string, error)
	Delegated        bool
	// ExecutorID is the executors.toml entry the session is launched from.
	ExecutorID string
	// AgentControl is the agent's control socket, set by the launch adapter.
	AgentControl string
	resource     *delegatedResourceSpec
	// relaunch starts an ended agent again (agent_relaunch.go) through the
	// relaunch adapter, with the ended Worker's control socket.
	relaunch        bool
	relaunchControl string
}

// CreateSession starts a Session in the session host and returns its id.
// preferredTarget, when set, must be a Session Mewla owns; the new Session
// starts in its working directory unless opts names one.
func (w *Watcher) CreateSession(preferredTarget string, opts CreateSessionOptions) (string, error) {
	createdAt := time.Now().UTC()
	prepared, err := w.prepareSessionCreate(preferredTarget, opts)
	if err != nil {
		return "", err
	}
	target, err := w.creator().create(prepared.spec)
	if err != nil {
		prepared.release()
		return "", err
	}
	w.registerCreatedSession(target, prepared.cwd, prepared.opts, createdAt)
	return target, nil
}

// preparedSessionCreate is a Session ready to start: the backend's spec, the
// working directory and the options as the adapters left them. release frees
// a resource unit prepared for it when the Session is not started.
type preparedSessionCreate struct {
	spec    backendCreateSpec
	cwd     string
	opts    CreateSessionOptions
	release func()
}

// prepareSessionCreate does everything a create does before the backend
// starts the Session: the working directory, the delegated resource unit (a
// new one, or opts.resource when a relaunch keeps the Session's own), the
// workspace and launch adapters and the agent tools.
func (w *Watcher) prepareSessionCreate(preferredTarget string, opts CreateSessionOptions) (preparedSessionCreate, error) {
	none := preparedSessionCreate{release: func() {}}
	if strings.TrimSpace(opts.ExecutorID) == "" {
		w.mu.RLock()
		resolve := w.executorResolver
		w.mu.RUnlock()
		if resolve != nil {
			opts.ExecutorID = resolve(opts.Command)
		}
	}
	// Decided on the command as asked for, before tools and adapters wrap it.
	agent := sessionRunsAnAgent(opts)
	backend := w.creator()
	if err := backend.checkNear(preferredTarget); err != nil {
		return none, err
	}

	// An app may still offer a folder an older daemon read from a raw OSC 7
	// report (file://host/path): it starts in that path.
	cwd := ghosttyvt.StoredDir(strings.TrimSpace(opts.Cwd))
	if cwd == "" && preferredTarget != "" {
		currentPath, err := backend.currentPath(preferredTarget)
		if err == nil {
			cwd = currentPath
		}
	}
	if cwd == "" {
		if workingDir, err := os.Getwd(); err == nil {
			cwd = platform.DefaultWorkDir(workingDir)
		}
	}
	if err := platform.CheckWorkDir(cwd); err != nil {
		return none, err
	}
	manager := w.resourceManager()
	release := func() {}
	committed := false
	defer func() {
		if !committed {
			release()
		}
	}()
	if opts.Delegated && !opts.Hidden {
		if err := validateDelegatedWorkspace(cwd); err != nil {
			return none, err
		}
		if opts.PrepareWorkspace != nil {
			command, err := opts.PrepareWorkspace(opts.Command, cwd, opts.Env)
			if err != nil {
				return none, fmt.Errorf("prepare delegated workspace: %w", err)
			}
			opts.Command = command
		}
		opts.Env = cloneEnvironment(opts.Env)
		opts.Env[delegatedMarkerEnv] = "1"
		spec := opts.resource
		if spec == nil {
			fresh, err := manager.Prepare(w.delegatedSessionCount())
			if err != nil {
				return none, err
			}
			spec = fresh
			if spec != nil {
				release = func() { _ = manager.Release("", fresh.Unit) }
			}
		}
		if spec != nil {
			opts.resource = spec
			opts.Env[delegatedResourceUnitEnv] = spec.Unit
			opts.Env[delegatedResourceOwnerEnv] = spec.Owner
			if strings.TrimSpace(spec.TempDir) != "" {
				opts.Env["TMPDIR"] = spec.TempDir
				opts.Env["TMP"] = spec.TempDir
				opts.Env["TEMP"] = spec.TempDir
				opts.Env["MEWLA_BUILD_TMPDIR"] = spec.TempDir
				// What must outlive the Session and can be rebuilt (package gc).
				cache := gc.CacheDir(filepath.Dir(filepath.Dir(spec.TempDir)))
				if err := os.MkdirAll(cache, 0o700); err == nil {
					opts.Env["MEWLA_CACHE_DIR"] = cache
				}
			}
		}
	}
	if opts.PrepareLaunch != nil {
		command, err := opts.PrepareLaunch(opts.Command)
		if err != nil {
			return none, err
		}
		opts.Command = command
	}
	w.mu.RLock()
	gate := w.agentLaunchGate
	w.mu.RUnlock()
	if gate != nil {
		if err := gate(opts.Command); err != nil {
			return none, err
		}
	}
	// Every Session reaches here (Brain's host, Workers, a person's new
	// Session, a relaunch), with the command still readable.
	opts.Env = withClaudePromptCache(opts.Command, cwd, opts.Env)
	// A Shell the person opens stays theirs, a claude typed there included.
	if agent {
		opts.Env = withClaudePromptSuggestion(opts.Env, opts.PromptSuggestion && !opts.Delegated)
	}
	// The tools go on the command first: the adapter may wrap it in shell
	// (Codex's own app-server), which tool injection cannot parse.
	if !opts.Hidden {
		w.mu.RLock()
		tools := w.agentTools
		w.mu.RUnlock()
		if tools != nil {
			opts.Command = tools(opts.Command, opts.ProgressEnv)
		}
	}
	if !opts.Hidden {
		w.mu.RLock()
		adapt, relaunch := w.launchAdapter, w.relaunchAdapter
		w.mu.RUnlock()
		var launch agentevents.Launch
		var err error
		switch {
		case opts.relaunch && relaunch != nil:
			launch, err = relaunch(opts.ExecutorID, opts.Command, opts.relaunchControl)
		case adapt != nil:
			launch, err = adapt(opts.ExecutorID, opts.Command)
		default:
			launch = agentevents.Launch{Command: opts.Command}
		}
		if err != nil {
			return none, err
		}
		opts.Command, opts.AgentControl = launch.Command, launch.Control
	} else {
		w.mu.RLock()
		adapt := w.hiddenLaunchAdapter
		w.mu.RUnlock()
		if adapt != nil {
			launch, err := adapt(opts.ExecutorID, opts.Command)
			if err != nil {
				return none, err
			}
			opts.Command, opts.AgentControl = launch.Command, launch.Control
		}
	}
	shellCommand, err := buildWindowCommand(opts)
	if err != nil {
		return none, err
	}
	committed = true
	return preparedSessionCreate{
		spec: backendCreateSpec{
			name:    strings.TrimSpace(opts.Name),
			cwd:     cwd,
			command: shellCommand,
			env:     workerLaunchEnvironment(opts),
			labels:  createdSessionLabels(opts),
			agent:   agent,
		},
		cwd: cwd, opts: opts, release: release,
	}, nil
}

func (w *Watcher) registerCreatedSession(target, cwd string, opts CreateSessionOptions, createdAt time.Time) {
	target = strings.TrimSpace(target)
	if target == "" {
		return
	}
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	w.inventoryMu.Lock()
	defer w.inventoryMu.Unlock()
	if opts.resource != nil {
		w.resourceManager().Bind(target, opts.resource.Unit)
	}
	worker := &classifier.Worker{
		ID:           target,
		Name:         formatWorkerName(createdSessionName(opts), target),
		Window:       strings.TrimSpace(createdSessionName(opts)),
		Project:      projectNameFromPath(cwd),
		Cwd:          strings.TrimSpace(cwd),
		Command:      strings.TrimSpace(opts.Command),
		State:        classifier.StateUnknown,
		Summary:      "Session starting",
		LastLines:    []string{},
		StartedAt:    createdAt,
		UpdatedAt:    createdAt,
		PaneAlive:    true,
		Hidden:       opts.Hidden,
		Delegated:    opts.Delegated && !opts.Hidden,
		ExecutorID:   strings.TrimSpace(opts.ExecutorID),
		AgentControl: strings.TrimSpace(opts.AgentControl),
	}

	w.eventMu.Lock()
	defer w.eventMu.Unlock()
	w.mu.Lock()
	if opts.Hidden {
		w.hidden[target] = true
	}
	if worker.Delegated {
		w.delegated[target] = true
	} else {
		delete(w.delegated, target)
	}
	if _, exists := w.workers[target]; !exists {
		w.workerOrder = append(w.workerOrder, target)
	}
	w.workers[target] = worker
	w.nextEpoch++
	w.workerEpoch[target] = w.nextEpoch
	if _, exists := w.prevContent[target]; !exists {
		w.prevContent[target] = ""
	}
	snapshot := cloneWorker(worker)
	w.mu.Unlock()

	w.publish(SessionEvent{
		Type:     "worker_discovered",
		WorkerID: target,
		Worker:   snapshot,
	})
}

func createdSessionName(opts CreateSessionOptions) string {
	if name := strings.TrimSpace(opts.Name); name != "" {
		return name
	}
	fields := strings.Fields(strings.TrimSpace(opts.Command))
	if len(fields) == 0 {
		return ""
	}
	return filepath.Base(fields[0])
}

// createdSessionLabels is what a created Session records about itself; the
// backend keeps it for as long as the Session lives.
// sessionRunsAnAgent: Brain, a Worker, or an agent a person launched, rather
// than a person's own shell.
func sessionRunsAnAgent(opts CreateSessionOptions) bool {
	return opts.ProgressEnv || opts.Hidden || opts.Delegated ||
		strings.TrimSpace(opts.ExecutorID) != "" || workerProviderFamily(opts.Command) != ""
}

func createdSessionLabels(opts CreateSessionOptions) sessionLabels {
	labels := sessionLabels{
		hidden:       opts.Hidden,
		delegated:    opts.Delegated && !opts.Hidden,
		executorID:   strings.TrimSpace(opts.ExecutorID),
		agentControl: strings.TrimSpace(opts.AgentControl),
	}
	// Durable Pi ownership binding only: the raw launch command is never
	// recorded (it may contain secrets or delimiter-breaking characters). Only a
	// validated Pi launch with an absolute owned --session/--session-dir records
	// a binding, encoded delimiter-safe; non-Pi commands and Pi commands without
	// an owned binding record nothing. The binding outlives the daemon, because
	// node-based Pi rewrites its own argv and Session re-discovery after a
	// daemon restart cannot recover the owned path from the process table.
	if commandExecutableBase(opts.Command) == "pi" {
		if flag, path := piOwnedLaunchFlag(opts.Command); flag != "" {
			labels.piSession = EncodePiSessionBinding(flag, path)
		}
	}
	if labels.delegated && opts.resource != nil {
		labels.resourceUnit = opts.resource.Unit
		labels.resourceOwner = opts.resource.Owner
	}
	return labels
}

func buildWindowCommand(opts CreateSessionOptions) (string, error) {
	shellPath, err := currentLoginShell()
	if err != nil {
		return "", err
	}

	return buildWindowCommandForShellWithOptions(shellPath, strings.TrimSpace(opts.Command), opts.ProgressEnv), nil
}

func workerLaunchEnvironment(opts CreateSessionOptions) []string {
	// On Windows a Session starts with the person's environment as it is now,
	// as a new terminal does, not as it was when the daemon started at login.
	platform.RefreshEnvironment()
	baseEnv := make([]string, 0, len(os.Environ()))
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		// The caller's mark marks only what another computer starts here,
		// given in opts.Env (computers.PeerCallerEnv), never every Session of a
		// daemon that inherited one: dropped from the daemon's own environment
		// only, before opts.Env is merged (re-check N5).
		if !strings.HasPrefix(key, "MEWLA_WORKER_") && key != "MEWLA_CALLER" {
			baseEnv = append(baseEnv, entry)
		}
	}
	if len(opts.Env) > 0 {
		keys := make([]string, 0, len(opts.Env))
		for key := range opts.Env {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			baseEnv = append(baseEnv, key+"="+opts.Env[key])
		}
	}
	return withLaunchShellQuiet(sessionEnvironment(baseEnv), strings.TrimSpace(opts.Command) != "")
}

// launchShellQuietEnv keeps a login shell's startup files from asking a
// question before a Session's program runs: nobody is at a launch shell to
// answer it, so the program never starts. DISABLE_AUTO_UPDATE turns Oh My
// Zsh's update check off (its "Would you like to update? [Y/n]" held a Claude
// Worker on a Mac, 12-12); the person's own shells still check. A value the
// person set is kept. A question that still comes (a startup file that sets
// the update mode itself, one Mewla does not know) is answered or named by
// the launch wait: see launchShellPrompt and resolveLaunchIdentity.
var launchShellQuietEnv = []string{"DISABLE_AUTO_UPDATE=true"}

// withLaunchShellQuiet adds launchShellQuietEnv to a Session that runs a
// program; a Session that is only a shell is the person's and stays as it is.
func withLaunchShellQuiet(env []string, runsProgram bool) []string {
	if !runsProgram {
		return env
	}
	for _, quiet := range launchShellQuietEnv {
		key, _, _ := strings.Cut(quiet, "=")
		if !slices.ContainsFunc(env, func(entry string) bool { return strings.HasPrefix(entry, key+"=") }) {
			env = append(env, quiet)
		}
	}
	sort.Strings(env)
	return env
}

func buildWindowCommandForShell(shellPath, command string) string {
	return buildWindowCommandForShellWithOptions(shellPath, command, false)
}

func buildWindowCommandForShellWithOptions(shellPath, command string, progressEnv bool) string {
	quotedShell := shellquote.Quote(shellPath)
	command = strings.TrimSpace(command)
	if progressEnv {
		prefix := workerProgressEnvScript()
		if command == "" {
			return "exec " + quotedShell + " -i -l -c " + shellquote.Quote(prefix+"; exec "+quotedShell+" -i -l")
		}
		command = prefix + "; " + command
	}
	if command == "" {
		return "exec " + quotedShell + " -i -l"
	}
	return "exec " + quotedShell + " -i -l -c " + shellquote.Quote(command)
}

func workerProgressEnvScript() string {
	// The session host sets MEWLA_SESSION_ID to the Session's own id.
	return `MEWLA_WORKER_ID="${MEWLA_SESSION_ID:-}"; if [ -z "${MEWLA_WORKER_PROGRESS_CMD:-}" ]; then MEWLA_WORKER_PROGRESS_CMD=` + shellquote.Quote(ExecutablePath()) + `; fi; export MEWLA_WORKER_ID MEWLA_WORKER_PROGRESS_CMD`
}

// ExecutablePath returns the absolute path of the currently running mewla
// daemon executable so delegated Mewla Workers invoke the exact same binary (and
// therefore the same control socket / state dir) without relying on shell
// word splitting or PATH lookups. It trusts os.Executable() regardless of the
// binary's base name, so dev daemons launched as "mewla-dev" (which rebuilds
// cmd/mewla into tmp/mewla-dev) resolve to that dev binary instead of a stale
// "mewla" found elsewhere on PATH. It only falls back to "mewla" when the current
// executable cannot be resolved or is empty (for example, in exotic test
// runners); the protocol always invokes the value as a quoted single token
// followed by the "worker progress" subcommand, which is safe under zsh/bash.
func ExecutablePath() string {
	exe, err := os.Executable()
	if err != nil {
		return "mewla"
	}
	exe = strings.TrimSpace(exe)
	if exe == "" {
		return "mewla"
	}
	return exe
}

func formatWorkerName(windowName, target string) string {
	trimmedName := strings.TrimSpace(windowName)
	trimmedTarget := strings.TrimSpace(target)
	switch {
	case trimmedName != "" && trimmedTarget != "":
		return trimmedName + " (" + trimmedTarget + ")"
	case trimmedName != "":
		return trimmedName
	default:
		return trimmedTarget
	}
}

func sessionEnvironment(base []string) []string {
	skipKeys := map[string]bool{
		"":                     true,
		"_":                    true,
		"OLDPWD":               true,
		"PWD":                  true,
		"SHLVL":                true,
		"TERM":                 true,
		"TERM_PROGRAM":         true,
		"TERM_PROGRAM_VERSION": true,
		// The person's own tmux, when the daemon runs inside it: an agent
		// must never reach that server.
		"TMUX":            true,
		"TMUX_PANE":       true,
		"MEWLA_WORKER_ID": true,
		// The session host sets it to the Session's own id; one inherited
		// from where the daemon runs would name another Session.
		"MEWLA_SESSION_ID": true,
		// They describe the login the daemon was started from, not the
		// Session. A shell startup file that attaches tmux for SSH logins
		// would otherwise take the Session over before its program starts.
		// SSH_AUTH_SOCK stays: git over ssh uses it.
		"SSH_CONNECTION": true,
		"SSH_CLIENT":     true,
		"SSH_TTY":        true,
	}

	values := make(map[string]string, len(base))
	keys := make([]string, 0, len(base))
	for _, entry := range base {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if skipKeys[key] {
			continue
		}
		if _, exists := values[key]; !exists {
			keys = append(keys, key)
		}
		values[key] = value
	}

	sort.Strings(keys)

	env := make([]string, 0, len(keys))
	for _, key := range keys {
		env = append(env, key+"="+values[key])
	}
	return env
}

func currentLoginShell() (string, error) {
	return hostdeps.SessionShell(), nil
}

// killedRemotely: asked to kill a Session on another computer, "it has ended"
// (that computer no longer has it, or its pane is a different one) is the state
// the kill is after, not a failure. Reporting it as one kept the cleanup of a
// finished Session failing and being retried on every pass for good.
func killedRemotely(err error) error {
	if errors.Is(err, ErrSessionEnded) {
		return nil
	}
	return err
}

// RemoteForgetter is a RemoteSessions that also keeps its own record of the
// Sessions it reaches; Forget marks one ended.
type RemoteForgetter interface {
	Forget(sessionID string)
}

// remoteKilled settles a kill on another computer. One that computer says is
// done takes the Session off this computer's list at once: the removal event
// it sends next may be lost in a link drop, and the Session would then stay
// listed for good (12-11: 16 closed Workers still listed hours later).
func (w *Watcher) remoteKilled(remote RemoteSessions, sessionID string, err error) error {
	if err = killedRemotely(err); err != nil {
		return err
	}
	if forgetter, ok := remote.(RemoteForgetter); ok {
		forgetter.Forget(sessionID)
	}
	w.ForgetRemote(sessionID)
	return nil
}

// KillCompletedSession shares the input lock with sends, so acceptance cleanup
// cannot kill a newer turn admitted between its eligibility read and teardown.
func (w *Watcher) KillCompletedSession(sessionID, turnID string) error {
	if remote, ok := w.remoteFor(sessionID); ok {
		_, err := w.invokeRemote(remote, sessionID, RemoteKillCompleted, RemoteArgs{TurnID: turnID})
		return w.remoteKilled(remote, sessionID, err)
	}
	return w.killOwnedSession(sessionID, turnID, false)
}

// KillRestingSession is KillCompletedSession for a Session whose Work may
// still be open (a newer Worker took it over, or its wait ran out): even a turn
// that reported its end is torn down only once the Session has rested, so a
// Worker that went on after its report is never cut off.
func (w *Watcher) KillRestingSession(sessionID, turnID string) error {
	if remote, ok := w.remoteFor(sessionID); ok {
		_, err := w.invokeRemote(remote, sessionID, RemoteKillResting, RemoteArgs{TurnID: turnID})
		return w.remoteKilled(remote, sessionID, err)
	}
	return w.killOwnedSession(sessionID, turnID, true)
}

func (w *Watcher) killOwnedSession(sessionID, turnID string, alwaysRest bool) error {
	return w.sessionInputOwner().serialized(sessionID, func() error {
		if w.turnLedger == nil {
			return fmt.Errorf("completed Session cleanup requires canonical ledger")
		}
		turn, found, err := w.turnLedger.Turn(sessionID)
		if err != nil {
			return err
		}
		if !found || turn.TurnID != turnID || !turn.SignalProtocol {
			return fmt.Errorf("completed Session %s ownership changed", sessionID)
		}
		// A turn whose Worker never reported its end (it stopped silently, was
		// released as lost, ended on a provider error, or its Work was closed
		// under it) is removed only once the Session has rested (sessionRest).
		reported := turn.Status == TurnDone || turn.Status == TurnFailed
		pending, err := w.pendingInputAdmissions(sessionID)
		if err != nil {
			return err
		}
		if len(pending) != 0 {
			return fmt.Errorf("completed Session %s has pending input", sessionID)
		}
		present, owned, err := w.sessions().probeOwnership(sessionID)
		if err != nil {
			return err
		}
		if !present {
			return w.KillSession(sessionID)
		}
		if !owned {
			return fmt.Errorf("%w: %s", ErrUnownedSession, sessionID)
		}
		if worker := w.GetWorker(sessionID); worker != nil && (worker.Hidden || !worker.Delegated) {
			return fmt.Errorf("Session %s is %w", sessionID, ErrNotOwnedDelegatedWorker)
		}
		restarted := false
		if turn.ProcessIdentity != "" {
			restarted, err = w.guardCompletedOwnedIdentity(sessionID, turn)
			if err != nil {
				return err
			}
		}
		// What an agent did since it was started again is not the turn's.
		if !reported || alwaysRest || restarted {
			if err := w.sessionSettled(sessionID, time.Now().UTC()); err != nil {
				return err
			}
		}
		return w.KillSession(sessionID)
	})
}

// guardCompletedOwnedIdentity refuses to mutate a still-present owned pane
// unless the current pane/process generation is proven. An unknown probe must
// not skip the check: the process in that pane may have been respawned. A dead pane may still
// be the same lifecycle when the recorded pane generation is present and matches.
// A process Mewla itself started in that Session after the turn (an agent that
// ended and was started again) is the Worker's own: restarted is true for it.
func (w *Watcher) guardCompletedOwnedIdentity(sessionID string, turn TurnSnapshot) (restarted bool, err error) {
	identity, known, identityErr := w.completedTargetIdentity(sessionID)
	if identityErr != nil {
		return false, identityErr
	}
	paneGeneration := strings.TrimSpace(w.currentPaneGeneration(sessionID))
	if known {
		if !sameRecordedProcess(turn.ProcessIdentity, identity) {
			if !w.startedAgainByMewla(sessionID, identity.PanePID) {
				return false, completedGenerationChanged(sessionID)
			}
			restarted = true
		}
		if turn.PaneGeneration == "" {
			return restarted, nil
		}
		if paneGeneration == "" {
			return false, fmt.Errorf("%w: completed Session %s pane generation is unproven", ErrOwnershipProbeUnavailable, sessionID)
		}
		if paneGeneration != turn.PaneGeneration {
			return false, completedGenerationChanged(sessionID)
		}
		return restarted, nil
	}
	if turn.PaneGeneration != "" && paneGeneration != "" && paneGeneration == turn.PaneGeneration {
		return false, nil
	}
	// Its program has exited (the session host recorded how) and nothing is
	// starting it again: no process can have taken its place, so there is
	// nothing to protect and the Session settles. Refusing it kept every
	// restart's startup reconciliation failing on a Worker that died with
	// the machine (12-01) until someone closed it by hand.
	if _, alive, status := w.sessions().captureState(sessionID); !alive && status >= 0 && !w.agentRelaunch().holds(sessionID, "") {
		return false, nil
	}
	return false, fmt.Errorf("%w: completed Session %s identity is unproven", ErrOwnershipProbeUnavailable, sessionID)
}

// completedTargetIdentity reads the current pane/process identity for a
// durably owned completed target. It must not use the live worker projection:
// already-reclaimed Sessions can still have a leftover owned pane, and the
// projection's Unowned gate would mis-classify them.
func (w *Watcher) completedTargetIdentity(sessionID string) (targetProcessIdentity, bool, error) {
	if w == nil {
		return targetProcessIdentity{}, false, ErrOwnershipProbeUnavailable
	}
	w.mu.RLock()
	identityResolver := w.targetProcessResolver
	resolver := w.targetCommandResolver
	w.mu.RUnlock()
	if identityResolver != nil {
		identity, known := identityResolver(sessionID)
		if !known {
			return targetProcessIdentity{}, false, nil
		}
		return identity, true, nil
	}
	if resolver != nil {
		identity, known := targetIdentityResolverFromCommandResolver(resolver)(sessionID)
		return identity, known, nil
	}
	identity, err := w.resolveTargetProcessIdentity(sessionID)
	return identity, err == nil, nil
}

// WorkerTurnActive says whether the Worker has a turn in progress: its
// ledger turn is not settled, or, without one, it is running or blocked on an
// answer. A long quiet tool call (a build, a wait) is still a turn running.
func (w *Watcher) WorkerTurnActive(id string) bool {
	if remote, ok := w.remoteFor(id); ok {
		return w.remoteBool(remote, id, RemoteTurnActive, RemoteArgs{}, true)
	}
	if w == nil {
		return false
	}
	worker := w.GetWorker(id)
	if worker == nil || !w.HasSession(id) {
		return false
	}
	if turn, ok, err := w.ledgerTurnFor(id, time.Now()); err == nil && ok {
		switch turn.Status {
		case TurnDone, TurnFailed:
			return false
		}
		return turn.SettledAt == nil
	}
	return worker.State == classifier.StateRunning || worker.State == classifier.StateBlocked
}

// KillSession terminates only the owned pane and releases its delegated
// resources. Missing panes are idempotent; resource release errors remain
// retryable as ErrDelegatedResourceRelease.
func (w *Watcher) KillSession(sessionID string) error {
	if remote, ok := w.remoteFor(sessionID); ok {
		_, err := w.invokeRemote(remote, sessionID, RemoteKill, RemoteArgs{})
		return w.remoteKilled(remote, sessionID, err)
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	// A close that comes while the Session's ended agent is being replaced
	// waits for the replacement and then closes the new one: the close wins.
	swap := w.agentRelaunch().swapLock(sessionID)
	swap.Lock()
	defer swap.Unlock()
	manager := w.resourceManager()
	unit := manager.UnitForTarget(sessionID)
	delegated := unit != ""
	present, owned, ownershipErr := w.sessions().probeOwnership(sessionID)
	if ownershipErr != nil {
		return ownershipErr
	}
	if present && !owned {
		return fmt.Errorf("%w: %s", ErrUnownedSession, sessionID)
	}
	caller := sessionCloseCaller()
	running := false
	if present {
		if err := w.keepRunningSessionWhileStopping(sessionID, caller); err != nil {
			return err
		}
		_, rootErr := w.sessions().processRoot(sessionID)
		running = rootErr == nil
	}
	if present && !delegated {
		delegated, unit = w.sessions().delegatedResource(sessionID)
	}
	if delegated && unit != "" {
		if capture, ok := manager.(interface{ CaptureOwnership(string) error }); ok {
			if err := capture.CaptureOwnership(unit); err != nil {
				return fmt.Errorf("capture owned descendants: %w", err)
			}
		}
	}

	if present {
		if err := w.sessions().kill(sessionID); err != nil {
			// The Session may still be live. Do not release delegated
			// resources; surface the kill error for retry.
			return err
		}
		// Every close says who asked for it (stopping.go).
		logger.Info("closed a Session", "session", sessionID, "running", running, "delegated", delegated, "asked_by", caller)
	}
	if delegated {
		if releaseErr := manager.Release(sessionID, unit); releaseErr != nil {
			return fmt.Errorf("%w: %v", ErrDelegatedResourceRelease, releaseErr)
		}
	}
	return nil
}

func workerProviderFamily(command string) string {
	if strings.Contains(command, "dsh-session") {
		return "dsh"
	}
	if agysession.IsCommand(command) {
		return "antigravity"
	}
	switch workerCommandName(command) {
	case "agy":
		return "antigravity"
	case "claude", "claude-code", "cc":
		return "claude"
	case "codex":
		return "codex"
	case "grok":
		return "grok"
	case "dsh":
		return "dsh"
	case "pi":
		return "pi"
	case "opencode":
		return "opencode"
	default:
		return ""
	}
}

// mergeAgentCommandOwnership preserves Mewla-owned Pi launch metadata across
// polls. detectAgentProcess reports the provider identity observed in the
// process table, but node-based Pi rewrites its own argv, so the injected
// absolute --session path cannot be recovered from the process. The launch
// command bound at session create is the only authoritative structured source;
// the merge reconstructs the canonical `pi --session <path>` command while the
// observed process is the same provider family. A provider switch clears stale
// ownership, and commands without ownership keep the detected identity exactly
// as before. The canonical form keeps every downstream consumer (App provider
// classification, InferAgentProvider, input readiness) on the plain pi command
// shape.
func mergeWorkerCommandOwnership(previous, detected string) string {
	previous = strings.TrimSpace(previous)
	detected = strings.TrimSpace(detected)
	if detected == "" {
		return detected
	}
	if strings.Contains(previous, "--dsh-session") && workerProviderFamily(detected) == "dsh" {
		return previous
	}
	if agysession.IsCommand(previous) && agysession.ID(previous) == agysession.ID(detected) {
		return previous
	}
	if commandExecutableBase(previous) != "pi" || commandExecutableBase(detected) != "pi" {
		return detected
	}
	flag, path := piOwnedLaunchFlag(previous)
	if flag == "" {
		return detected
	}
	return commandExecutableBase(detected) + " " + flag + " " + shellquote.Word(path)
}

// piOwnedLaunchPath returns the absolute --session or --session-dir value
// declared by a Pi launch command, or "" when the command carries no
// Mewla-owned Pi session path. The env-assignment launch shape Mewla emits is
// understood; quoting is preserved by splitLaunchFields.
func piOwnedLaunchPath(command string) string {
	flag, path := piOwnedLaunchFlag(command)
	if flag == "" {
		return ""
	}
	return path
}

// piOwnedLaunchFlag returns the owned Pi session flag ("--session" or
// "--session-dir") and its absolute value, or ("", "") when the command
// carries no Mewla-owned Pi session path.
func piOwnedLaunchFlag(command string) (string, string) {
	fields := splitLaunchFields(command)
	if len(fields) == 0 {
		return "", ""
	}
	index := 0
	if fields[0] == "env" {
		index = 1
		for index < len(fields) {
			if fields[index] == "--" {
				index++
				break
			}
			if !looksLikeEnvAssignment(fields[index]) {
				break
			}
			index++
		}
	}
	for i := index; i < len(fields); i++ {
		flag := ""
		value := ""
		switch {
		case fields[i] == "--session" || fields[i] == "--session-dir":
			if i+1 >= len(fields) || strings.HasPrefix(fields[i+1], "-") {
				return "", ""
			}
			flag = fields[i]
			value = fields[i+1]
		case strings.HasPrefix(fields[i], "--session-dir="):
			flag = "--session-dir"
			value = strings.TrimPrefix(fields[i], "--session-dir=")
		case strings.HasPrefix(fields[i], "--session="):
			flag = "--session"
			value = strings.TrimPrefix(fields[i], "--session=")
		default:
			continue
		}
		value = strings.TrimSpace(value)
		value = unquoteLaunchValue(value)
		if value != "" && filepath.IsAbs(value) {
			return flag, value
		}
		return "", ""
	}
	return "", ""
}

// unquoteLaunchValue removes one layer of Mewla launcher quoting from a launch
// token so the watcher and the work reader agree on the owned session path
// value. Mewla wraps values containing shell metacharacters in single quotes
// with backslash-escaped apostrophes (shellquote.Word); a token whose
// first and last characters are both the wrapping quote is returned without
// them. Values with an embedded literal apostrophe cannot form one wrapped
// token in splitLaunchFields (the escape's first quote closes the span), so
// they fail closed exactly like the work parser, which decodes them
// differently but never binds a wrong transcript.

// piSessionBindingWire is the versioned durable shape stored under the
// pi-session Session label. Only a validated Pi ownership
// binding (flag + absolute path) is ever written; the raw launch command is
// never persisted.
type piSessionBindingWire struct {
	Version int    `json:"v"`
	Flag    string `json:"flag"`
	Path    string `json:"path"`
}

// EncodePiSessionBinding encodes a validated Pi ownership binding into the
// value of the pi-session Session label, as one base64url token. Invalid
// flags or non-absolute paths return "".
func EncodePiSessionBinding(flag, path string) string {
	flag = strings.TrimSpace(flag)
	if flag != "--session" && flag != "--session-dir" {
		return ""
	}
	if path == "" || !filepath.IsAbs(path) {
		return ""
	}
	data, err := json.Marshal(piSessionBindingWire{Version: 1, Flag: flag, Path: path})
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(data)
}

// DecodePiSessionBinding decodes and validates a pi-session label
// value. Any malformed, wrong-version, or non-absolute value fails closed
// (ok=false), so a corrupted option can never bind a transcript.
func DecodePiSessionBinding(value string) (flag, path string, ok bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "", false
	}
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return "", "", false
	}
	var wire piSessionBindingWire
	if json.Unmarshal(data, &wire) != nil {
		return "", "", false
	}
	if wire.Version != 1 {
		return "", "", false
	}
	flag = strings.TrimSpace(wire.Flag)
	if flag != "--session" && flag != "--session-dir" {
		return "", "", false
	}
	if wire.Path == "" || !filepath.IsAbs(wire.Path) {
		return "", "", false
	}
	return flag, wire.Path, true
}

func unquoteLaunchValue(value string) string {
	if len(value) >= 2 && value[0] == '\'' && value[len(value)-1] == '\'' {
		return value[1 : len(value)-1]
	}
	return value
}

func isCodexResumeCommandLine(command string) bool {
	resume, _ := commandResumeArg(command)
	return workerCommandName(command) == "codex" && resume
}

func isGrokResumeCommandLine(command string) bool {
	resume, _ := commandResumeArg(command)
	return workerCommandName(command) == "grok" && resume
}

func isWorkerCommand(command string) bool {
	name := workerCommandName(command)
	return name == "claude" || name == "claude-code" || name == "codex" || name == "grok" || name == "cc" || name == "pi" || name == "opencode" || name == "dsh" || name == "agy" || name == "agy-session"
}

func workerCommandName(command string) string {
	if strings.Contains(command, " dsh-session --dsh-session ") {
		return "dsh"
	}
	if agysession.IsCommand(command) {
		return "agy-session"
	}
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) == 0 {
		return normalizeCommand(command)
	}
	return normalizeCommand(fields[0])
}

func firstNonZeroTime(values ...time.Time) time.Time {
	for _, value := range values {
		if !value.IsZero() {
			return value
		}
	}
	return time.Time{}
}

func normalizeCommand(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	value = strings.TrimPrefix(value, "./")
	if idx := strings.LastIndex(value, "/"); idx >= 0 {
		value = value[idx+1:]
	}
	return value
}

func commandResumeArg(command string) (bool, string) {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(command)))
	for index, field := range fields {
		field = strings.Trim(field, `"'`)
		switch {
		case field == "resume" || field == "--resume":
			if index+1 < len(fields) {
				sessionID := strings.Trim(fields[index+1], `"'`)
				if sessionID != "" && !strings.HasPrefix(sessionID, "-") {
					return true, sessionID
				}
			}
			return true, ""
		case strings.HasPrefix(field, "--resume="):
			return true, strings.Trim(strings.TrimPrefix(field, "--resume="), `"'`)
		}
	}
	return false, ""
}

func projectNameFromPath(cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return ""
	}

	base := filepath.Base(cwd)
	if base == "." || base == string(filepath.Separator) {
		return cwd
	}
	return base
}

func lastN(s []string, n int) []string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

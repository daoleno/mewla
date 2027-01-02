package brain

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/calendar"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/gc"
	"github.com/daoleno/mewla/daemon/hostdeps"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/modelprofiles"
	"github.com/daoleno/mewla/daemon/shellquote"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

var (
	ErrExecutorNotConfigured   = errors.New("brain host executor is not configured")
	ErrExecutorLockedByEnv     = errors.New("brain host executor is locked by environment override")
	ErrHostActivationAmbiguous = errors.New("brain Host activation delivery is ambiguous")
	// ErrRouteTransferNotDurable means TransferSession applied in memory but
	// route-bindings.json durability was not proven. Host bind/success audit
	// must not proceed.
	ErrRouteTransferNotDurable = errors.New("brain host route transfer applied but not durable")
	ErrWorkCleanupPending      = errors.New("Work decision persisted; Session cleanup pending")
)

const codexFullAuthorizationFlag = work.CodexFullAuthorizationFlag

// codexUpdateCheckKey is Codex's config key for its update check at startup.
const codexUpdateCheckKey = "check_for_update_on_startup"

type Watcher interface {
	Workers() []*classifier.Worker
	GetWorker(id string) *classifier.Worker
	HasSession(target string) bool
	ProbeSession(target string) (watcher.SessionPresence, error)
	// ResolveDelegatedAbsence proves that a previously-owned delegated target
	// is definitively gone on a reachable server. An unreachable or unreadable
	// server returns an error so an observation gap can never end a live Turn.
	ResolveDelegatedAbsence(target string) (bool, error)
	CreateSession(preferredTarget string, opts watcher.CreateSessionOptions) (string, error)
	SendInput(sessionID, text string) error
	SendInputWhenReady(sessionID, command, text string) error
	SendInputWithReceiptResult(sessionID, text, receipt string) (watcher.InputResult, error)
	SendInputWithReceiptWhenReadyResult(sessionID, command, payload string, receiptFor watcher.InputReceiptForGeneration) (watcher.InputResult, watcher.OwnedGeneration, error)
	SubmitBrainHostInput(sessionID, payload, claimToken, workID, providerTurnID string, acceptedAt time.Time) (watcher.InputResult, error)
	InputReceiptResult(sessionID, receipt string) (watcher.InputResult, bool, error)
	KillSession(sessionID string) error
	KillCompletedSession(sessionID, turnID string) error
	// ProbeProviderEvidence returns the current provider-native observation
	// for a session; the Host foreground gate and delegated admission window
	// consume it.
	ProbeProviderEvidence(sessionID string) (watcher.ProviderActivityObservation, bool, error)
	// ProbeProviderTranscript returns what the agent's own transcript
	// records, with its last message; the progress judge reads that.
	ProbeProviderTranscript(sessionID string) (watcher.ProviderActivityObservation, bool)
	ResolveOwnedGeneration(sessionID string) (watcher.OwnedGeneration, error)
	ResolveBrainHostGeneration(sessionID string) (watcher.OwnedGeneration, error)
}

type Service struct {
	// startedAt overrides processStartedAt in tests that simulate a restart.
	startedAt time.Time
	store     *Store
	// afterGrace runs an emoji's delivery after reactionGrace; tests run it by hand.
	afterGrace func(func())
	// connecting are the asks whose phone data is connected and that Brain is being told of (connect.go).
	connecting sync.Map
	// pressureHeard is the machine pressure Brain has been told of
	// (resource_pressure.go): only news about it wakes Brain.
	pressureHeard resourceHeard
	// hostTools adds what the Host's launch gains on this computer now
	// (SetHostTools); nil adds nothing.
	hostToolsMu sync.Mutex
	hostTools   func(command string) string
	// hostRelaunching: a RelaunchHostWhenQuiet waits for its quiet moment.
	hostRelaunching atomic.Bool
	// noteCheckedAt is when the note budgets were last looked at
	// (note_budget.go).
	noteCheckMu   sync.Mutex
	noteCheckedAt time.Time
	// grantAnswersMu serializes the permission answers' list (grant_answers.go);
	// grantWake tells its runner an answer was written.
	grantAnswersMu sync.Mutex
	grantWake      chan struct{}
	watcher        Watcher
	execs          *work.ExecutorConfig
	now            func() time.Time
	// resultGit probes Worker projects for a result's git_review action.
	resultGit resultGitProbes
	// workRepos and workPRs complete and read a Work's pull requests.
	workRepos gitHubRepos
	workPRs   prStates
	// triggerWatches lists the Triggers and their held firings (SetTriggerWatches).
	triggerWatches atomic.Value
	// triggerWork says whether a Trigger owns a Work (SetTriggerWork).
	triggerWork atomic.Value
	// agentInstallCommand builds the command that installs an agent for Brain
	// (SetAgentInstallCommand); nil offers no install.
	agentInstallCommand atomic.Pointer[func(id string) string]
	// hostProblemNotify hears each change of what Brain's agent is missing
	// (OnHostProblem); hostProblemTold is the last one it heard, by
	// hostProblemMu.
	hostProblemNotify atomic.Pointer[func(*HostProblem)]
	hostProblemTold   string
	// workerLaunchEnv is a Worker's launch environment, for a relaunch.
	workerLaunchEnv       atomic.Pointer[func() map[string]string]
	announcedConversation atomic.Pointer[func(sessionID string) string]
	// defaultHostLogged logs once which agent Brain picked by default when
	// more than one is installed and none was chosen.
	defaultHostLogged sync.Once
	// hostProblemKey is the host problem last logged, so a failing host is
	// named once when it starts failing and once when it recovers.
	hostProblemMu    sync.Mutex
	hostProblemKey   string
	hostProblemSince time.Time
	// hostNotReadySince is when the host pane first stayed unready for input.
	hostNotReadySince time.Time
	// hostAskedOwn: the host, not yet activated, showed its own question on
	// its pane (a sign-in method, a first-run choice) since it last was ready.
	hostAskedOwn bool
	// hostChangedAt is when the person last chose another Host executor. The
	// "did not start" grace counts from it, not only from daemon start: a
	// long-running daemon that is switching Hosts must not call the new one
	// failed while it is still coming up. hostStartFailure is why the last
	// attempt to start the current Host failed for a reason that will not fix
	// itself. Both are guarded by hostProblemMu.
	hostChangedAt    time.Time
	hostStartFailure *hostStartFailure
	lastHostHeal     time.Time
	// laneHold runs the Host lane again when an unavailable provider's next
	// probe is due (provider_outage.go).
	laneHold hostLaneHold

	// sessionConversationHook overrides the provider conversation reader for
	// the Session projection surface. Tests inject sanitized fixtures; nil
	// keeps the real reader. It carries no routing or input authority.
	sessionConversationHook func(worker *classifier.Worker, provider string, now time.Time) (work.CodexConversation, error)

	conversationMu             sync.Mutex
	hostConversationReader     *work.ProviderConversationReader
	hostSuppressed             hostSuppressMemo
	hostIdentityProof          hostIdentityProof
	rebinds                    conversationRebinds
	sessionConversationReaders map[string]*work.ProviderConversationReader

	dispatchMu sync.Mutex
	// submissionAbsentTo is, per provider turn of a held review lease, the Seq
	// up to which the Host's transcript was read without the submission in it.
	// Under dispatchMu.
	submissionAbsentTo map[string]int
	// laneRedrive is set while a lane pass an abort asked for is waiting to
	// run (redriveHostLaneLater), so a burst of aborts queues one pass.
	laneRedrive atomic.Bool

	// judge decides undisposed Work (settle.go); nil leaves such Work as is.
	judge WorkJudge
	// openScreen says whether a Worker Session still has something open on its
	// display (a page it left for the person); see settleCandidates.
	openScreen func(sessionID string) bool
	// standing says a Work is a standing event sink (a Trigger's), which
	// the closure judge never settles.
	standing func(workID string) bool
	// personHold says why a person holds a Session (they have it open, or
	// its composer holds their unsent text): the cleanup waits. "" holds
	// nothing (person_message.go).
	personHold func(sessionID string) string
	settle     settler
	kinds      kindRetry
	progress   progressJudge
	// watchJudgeDay reports Watch's last 24 hours for the context; nil
	// without Watch.
	watchJudgeDay func() WatchJudgeDay
	// inFlightHostInputs protects only the live Prepare -> provider mutation ->
	// Admit/Abort critical section. It is deliberately process-local: durable
	// BrainInputAdmission + watcher receipt state remain the restart authority.
	inFlightHostInputs map[string]struct{}
	// afterHostInputPrepared runs just after PrepareHostWorkInput lets go of
	// dispatchMu, where a lane pass waiting on it gets in first. Tests only.
	afterHostInputPrepared func()

	// resolveWorkerTranscript overrides live provider conversation proof for
	// Work transcript links; nil uses the real resolvers. workTranscriptWatch
	// is guarded by workTranscriptMu.
	resolveWorkerTranscript func(*classifier.Worker) (string, work.HostTranscriptIdentity, bool, error)
	recordTranscriptSync    bool // tests: run the turn-end link inline
	// background joins the writers a fact or a lane pass leaves running (progress
	// evidence, the turn-end transcript link, the settle judge); a test waits for
	// them before its store's directory goes.
	background          sync.WaitGroup
	workTranscriptMu    sync.Mutex
	workTranscriptWatch map[string]workTranscriptWatch

	reconcileMu sync.Mutex
	// reclaimRefused holds the completed Sessions this process was refused
	// tearing down (session + turn), so the periodic pass reports each once.
	reclaimMu      sync.Mutex
	reclaimRefused map[string]bool
	// reclaimWaits are the reclaimable Sessions still kept by work of their
	// own, for logging a lasting wait once. Guarded by reclaimMu.
	reclaimWaits map[string]*reclaimWait
	// offlineWaiting holds the computers a completed Session's cleanup is
	// waiting for (they could not be asked), so the wait is said once and its
	// end once. Guarded by reclaimMu.
	offlineWaiting   map[string]int
	hostActivationMu sync.Mutex
	// hostLaunching holds the Sessions this daemon launched whose first
	// activation has not been accepted. Guarded by hostActivationMu.
	hostLaunching map[string]bool
	// hostBlank holds the launched Sessions that start without a native
	// conversation to resume; their first activation carries the visible chat
	// tail. The value is the prompt once built: a retried activation sends the
	// same text (a receipt is bound to its payload, and the chat may have moved
	// on). It lives and dies with hostLaunching. Guarded by hostActivationMu.
	hostBlank map[string]string
	hostMu    sync.Mutex

	routeMu sync.Mutex
	routes  SessionRouteLifecycle
}

// SessionRouteLifecycle remaps, resumes, prepares, or releases Model Profile
// routes across host Session identity changes. New Brain-host launches use
// Prepare/Commit; missing-Session resume reuses an immutable existing binding via
// ResumeLaunch+Transfer and must not re-resolve the executor default.
type SessionRouteLifecycle interface {
	TransferSession(fromID, toID string) (modelprofiles.PersistResult, error)
	ResumeLaunch(sessionID, baseCommand string) (command string, env map[string]string, found bool, err error)
	ReleaseSession(sessionID string) (modelprofiles.PersistResult, error)
	PrepareLaunch(executorID, profileID, baseCommand string) (modelprofiles.SessionLaunchPlan, error)
	CommitLaunch(provisionalID, sessionID string) (modelprofiles.SessionRouteState, modelprofiles.WireSessionSnapshot, modelprofiles.PersistResult, error)
	AbortLaunch(provisionalID string) (modelprofiles.PersistResult, error)
	// CodexControlSocket returns the Session's live-control app-server socket
	// (empty when the Session has none).
	CodexControlSocket(sessionID string) string
}

// SetSessionRouteLifecycle installs optional Model Profiles resume support.
func (s *Service) SetSessionRouteLifecycle(routes SessionRouteLifecycle) {
	if s == nil {
		return
	}
	s.routeMu.Lock()
	defer s.routeMu.Unlock()
	s.routes = routes
}

func (s *Service) sessionRoutes() SessionRouteLifecycle {
	if s == nil {
		return nil
	}
	s.routeMu.Lock()
	defer s.routeMu.Unlock()
	return s.routes
}

// teardownHostSession kills a Brain host window and releases its Model Profile
// route only when the window is confirmed gone. Surfaces joined kill/release
// errors; preserves the route when kill fails and the Session is still live.
func (s *Service) teardownHostSession(sessionID string) error {
	return s.teardownOwnedSession(sessionID)
}

func (s *Service) teardownOwnedSession(sessionID string) error {
	if s == nil || s.watcher == nil {
		return nil
	}
	return s.teardownSessionWith(sessionID, s.watcher.KillSession)
}

func (s *Service) teardownSessionWith(sessionID string, kill func(string) error) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || s == nil || s.watcher == nil {
		return nil
	}
	var release func(string) (modelprofiles.PersistResult, error)
	controlSocket := ""
	if routes := s.sessionRoutes(); routes != nil {
		release = routes.ReleaseSession
		controlSocket = routes.CodexControlSocket(sessionID)
	}
	result := modelprofiles.TeardownSession(sessionID, kill, s.sessionLivenessProbe, release)
	if result.Err == nil && controlSocket != "" {
		// Session confirmed dead: kill any orphaned Codex app-server and
		// remove daemon-owned socket/pid/log artifacts.
		if cleanupErr := modelprofiles.CleanupCodexControlArtifacts(controlSocket); cleanupErr != nil {
			logger.Warn("cleanup of codex control artifacts failed", applog.Session(sessionID), applog.Err(cleanupErr))
		}
	}
	return result.Err
}

// ResolveWorkReview commits Brain's decision before reclaiming its completed
// owned Sessions. A crash between those effects is recovered from the decision.
func (s *Service) ResolveWorkReview(request WorkReviewDispositionRequest) (WorkEvent, Work, error) {
	if s == nil || s.store == nil {
		return WorkEvent{}, Work{}, fmt.Errorf("brain store is not configured")
	}
	event, item, err := s.store.ResolveWorkReview(request)
	if err != nil {
		return event, item, err
	}
	return event, item, s.cleanupAfterWorkDecision(item.ID)
}

// UpdateWork is the ordinary model decision path, with the same cleanup as a
// typed disposition. Repeating a saved decision also retries teardown.
func (s *Service) UpdateWork(id string, update WorkUpdate) (Work, error) {
	if s == nil || s.store == nil {
		return Work{}, fmt.Errorf("brain store is not configured")
	}
	item, err := s.store.UpdateWork(id, update)
	if err != nil {
		return item, err
	}
	return item, s.cleanupAfterWorkDecision(item.ID)
}

// BrainUpdateWork is Brain's `work update`. While a handling of the Work is
// live, the update is also Brain's disposition of the event it is reading, so
// Brain never passes handling ids: waiting or needs_input waits on the user
// (the Work's Brain thread), done or cancelled accepts or cancels (the update
// itself closes the review), and anything else (running, a question, prose)
// continues. Without a live handling it is an ordinary update.
func (s *Service) BrainUpdateWork(id string, update WorkUpdate) (Work, error) {
	if s == nil || s.store == nil {
		return Work{}, fmt.Errorf("brain store is not configured")
	}
	id = strings.TrimSpace(id)
	if update != (WorkUpdate{}) {
		// Brain acting on a Work the runtime settled undoes the settlement.
		if _, err := s.store.ReopenSettledWork(id, "Brain updated the Work."); err != nil {
			return Work{}, err
		}
	}
	handling, live, err := s.store.LiveReviewHandling(id)
	if err != nil {
		return Work{}, err
	}
	if live && (update.Status == nil || (*update.Status != WorkDone && *update.Status != WorkCancelled)) {
		request := WorkReviewDispositionRequest{
			WorkID: id, HandlingID: handling.HandlingID, ProviderTurnID: handling.ProviderTurnID,
			ExpectedWorkRevision: handling.DeliveryWorkRevision, Disposition: WorkDispositionContinue,
			Summary: "Recorded by Brain's work update.",
		}
		statusIsDisposition := update.Status != nil &&
			(*update.Status == WorkRunning || *update.Status == WorkWaiting || *update.Status == WorkNeedsInput)
		if update.Status != nil && (*update.Status == WorkWaiting || *update.Status == WorkNeedsInput) {
			request.Disposition = WorkDispositionWait
			request.Wake, err = s.reviewWaitWake(id, handling.SourceThreadID, update)
			if err != nil {
				return Work{}, err
			}
		}
		if update.Status == nil || statusIsDisposition {
			_, _, resolveErr := s.store.ResolveWorkReview(request)
			switch {
			case resolveErr == nil:
				// The disposition carried the wait (and its end); the update keeps only its prose.
				if statusIsDisposition {
					update.Status = nil
					if request.Disposition == WorkDispositionWait {
						update.WaitUntil = nil
					}
				}
			case request.Disposition == WorkDispositionWait &&
				(errors.Is(resolveErr, ErrWorkAttemptConflict) || strings.TrimSpace(handling.SourceThreadID) == ""):
				// A wait the Work cannot take stays the ordinary update's error.
			case errors.Is(resolveErr, ErrEventHandled), errors.Is(resolveErr, ErrEventClaim):
				// The handling ended or was resolved while Brain acted.
			default:
				return Work{}, resolveErr
			}
		}
	}
	if update == (WorkUpdate{}) {
		return s.store.Work(id)
	}
	return s.UpdateWork(id, update)
}

// reviewWaitWake is the wait a review's -status waiting resolves to. Asking
// the person (a question, this update's or the standing one) parks on Brain's
// thread, where their answer arrives. Anything else is Brain's own wait on what
// -wait-for names (or nothing named): a named wake no message ends.
func (s *Service) reviewWaitWake(id, threadID string, update WorkUpdate) (*WorkWake, error) {
	item, err := s.store.Work(id)
	if err != nil {
		return nil, err
	}
	if waitWakeKind(item, update.Question) == WorkWakeUserInput {
		return &WorkWake{Kind: WorkWakeUserInput, Ref: "brain-thread:" + strings.TrimSpace(threadID)}, nil
	}
	ref := "operator:" + item.ID
	if update.WaitFor != nil && strings.TrimSpace(*update.WaitFor) != "" {
		ref = *update.WaitFor
	}
	return withWaitEnd(&WorkWake{Kind: WorkWakeNamed, Ref: ref}, update.WaitUntil, s.nowUTC())
}

func (s *Service) cleanupAfterWorkDecision(workID string) error {
	if err := s.reconcileCompletedSessions(workID); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrWorkCleanupPending, workID, err)
	}
	return nil
}

// ReconcileCompletedSessions derives cleanup from durable Work acceptance and
// exact completed delegated turns. A Turn whose teardown finished is marked
// reclaimed (one commit per pass) and is not processed again; refused and
// failed teardowns are not marked and stay in the set. Removed Sessions are
// idempotent and newer executions are fenced.
func (s *Service) ReconcileCompletedSessions() error {
	return s.reconcileCompletedSessions("")
}

func (s *Service) reconcileCompletedSessions(workID string) error {
	return s.reconcileCompletedSessionsWith(workID, false)
}

// reconcileCompletedSessionsPeriodic is the cleanup of the supervision pass and
// of a Work's change. A Session it was refused once (not Mewla's, or another
// process now) is not asked again by this process, so the refusal is reported
// once, not every pass; its own Work's close and startup still try it and
// report it.
func (s *Service) reconcileCompletedSessionsPeriodic() error {
	return s.reconcileCompletedSessionsWith("", true)
}

func (s *Service) reconcileCompletedSessionsWith(workID string, periodic bool) error {
	if s == nil || s.store == nil || s.watcher == nil {
		return nil
	}
	entries, err := s.store.CompletedOwnedTurns(workID)
	if err != nil {
		return err
	}
	resting, _ := s.watcher.(restingSessionKiller)
	var result error
	var reclaimed []watcher.TurnSnapshot
	waiting := map[string]bool{}
	offline := map[string]int{}
	for _, entry := range entries {
		turn := entry.TurnSnapshot
		key := turn.SessionID + "\x00" + turn.TurnID
		s.reclaimMu.Lock()
		refused := s.reclaimRefused[key]
		s.reclaimMu.Unlock()
		if periodic && refused {
			continue
		}
		// An open Work's Session, and one the person wrote to after its turn
		// (the Worker may be answering them), go only once they rest.
		waitRest := entry.Open || entry.PersonSpoke
		if waitRest && resting == nil {
			continue // only a watcher that can wait for rest may close such a Session
		}
		if s.personHold != nil {
			if why := s.personHold(turn.SessionID); why != "" {
				// The person is reading it or has typed in it: never torn
				// down under them. A later pass looks again.
				waiting[turn.SessionID] = true
				s.noteReclaimWait(turn.SessionID, entry.Why, fmt.Errorf("%w: %s", watcher.ErrSessionNotIdle, why))
				continue
			}
		}
		listed := s.watcher.GetWorker(turn.SessionID) != nil
		err := s.teardownSessionWith(turn.SessionID, func(id string) error {
			if waitRest {
				return resting.KillRestingSession(id, turn.TurnID)
			}
			return s.watcher.KillCompletedSession(id, turn.TurnID)
		})
		if name, ok := offlineComputer(err); ok {
			// That computer cannot be asked now. Its Sessions wait for it, as
			// reported once below; this is not a failure of the pass, which goes
			// on with every other Session, and the next pass asks again.
			offline[name]++
			continue
		}
		if errors.Is(err, watcher.ErrUnownedSession) || errors.Is(err, watcher.ErrNotOwnedDelegatedWorker) ||
			errors.Is(err, watcher.ErrCompletedSessionGenerationChanged) {
			err = &cleanupRefusal{sessionID: turn.SessionID, err: err}
			s.reclaimMu.Lock()
			if s.reclaimRefused == nil {
				s.reclaimRefused = map[string]bool{}
			}
			s.reclaimRefused[key] = true
			s.reclaimMu.Unlock()
		}
		if errors.Is(err, watcher.ErrSessionNotIdle) {
			// The Worker still has something of its own running; a later pass
			// looks again. A wait that lasts is said once, never silently.
			waiting[turn.SessionID] = true
			s.noteReclaimWait(turn.SessionID, entry.Why, err)
			continue
		}
		if err == nil {
			reclaimed = append(reclaimed, turn)
			if listed {
				logger.Info("reclaimed a completed Session with nothing of its own running", applog.Session(turn.SessionID), "why", entry.Why)
			}
		}
		result = errors.Join(result, err)
	}
	if workID == "" {
		s.forgetReclaimWaits(waiting)
	}
	s.noteOfflineWaits(offline, workID == "")
	if err := s.store.MarkTurnsReclaimed(reclaimed); err != nil {
		result = errors.Join(result, err)
	}
	return result
}

// offlineComputerError is what a call to a computer that is not connected
// returns (computers.OfflineError).
type offlineComputerError interface {
	error
	OfflineComputer() string
}

// offlineComputer: err says a computer could not be asked, and which.
func offlineComputer(err error) (string, bool) {
	var offline offlineComputerError
	if errors.As(err, &offline) {
		return offline.OfflineComputer(), true
	}
	return "", false
}

// noteOfflineWaits says, once per computer, that completed Sessions wait for
// it, and once more when none do (full: the pass looked at every Session).
func (s *Service) noteOfflineWaits(offline map[string]int, full bool) {
	s.reclaimMu.Lock()
	before := s.offlineWaiting
	if full {
		s.offlineWaiting = offline
	} else {
		if s.offlineWaiting == nil {
			s.offlineWaiting = map[string]int{}
		}
		for name, n := range offline {
			s.offlineWaiting[name] = n
		}
	}
	s.reclaimMu.Unlock()
	for name, n := range offline {
		if _, was := before[name]; !was {
			logger.Warn("completed Sessions wait for a computer that is not connected", applog.Computer(name), slog.Int("sessions", n))
		}
	}
	if full {
		for name := range before {
			if _, still := offline[name]; !still {
				logger.Info("completed Session cleanup no longer waits for a computer", applog.Computer(name))
			}
		}
	}
}

// restingSessionKiller is the watcher's teardown that always waits until the
// Session rests (watcher.KillRestingSession), for a Session of an open Work.
type restingSessionKiller interface {
	KillRestingSession(sessionID, turnID string) error
}

// reclaimWaitReported is how long a reclaimable Session may wait on its own
// running work before the wait is written to the log, once.
const reclaimWaitReported = 10 * time.Minute

type reclaimWait struct {
	since  time.Time
	reason string
	logged bool
}

// noteReclaimWait records that a reclaimable Session is still kept by work of
// its own, and logs it once it has been kept for reclaimWaitReported by the
// same reason, so a Session that never rests is visible instead of silent.
//
// The same moment it is written to the collector's ledger as the Session's
// held_because, which mewla gc status shows; it is cleared when the wait ends.
func (s *Service) noteReclaimWait(sessionID, why string, err error) {
	reason := strings.TrimPrefix(err.Error(), watcher.ErrSessionNotIdle.Error()+": ")
	now := s.nowUTC()
	id := strings.TrimPrefix(sessionID, runWaitKey)
	s.reclaimMu.Lock()
	if s.reclaimWaits == nil {
		s.reclaimWaits = map[string]*reclaimWait{}
	}
	wait := s.reclaimWaits[sessionID]
	if wait == nil || wait.reason != reason {
		s.reclaimWaits[sessionID] = &reclaimWait{since: now, reason: reason}
		s.reclaimMu.Unlock()
		if wait != nil && wait.logged {
			s.recordHold(id, "", now)
		}
		return
	}
	report := !wait.logged && now.Sub(wait.since) >= reclaimWaitReported
	if report {
		wait.logged = true
	}
	since := wait.since
	s.reclaimMu.Unlock()
	if report {
		logger.Info("Session kept although it could be reclaimed", applog.Session(id), "why", why, "reason", reason, "since", since)
		s.recordHold(id, why+": "+reason, since)
	}
}

// forgetReclaimWaits drops the waits of Sessions that no longer wait.
func (s *Service) forgetReclaimWaits(waiting map[string]bool) {
	var cleared []string
	s.reclaimMu.Lock()
	for id, wait := range s.reclaimWaits {
		if !waiting[id] && !strings.HasPrefix(id, runWaitKey) {
			if wait.logged {
				cleared = append(cleared, id)
			}
			delete(s.reclaimWaits, id)
		}
	}
	s.reclaimMu.Unlock()
	for _, id := range cleared {
		s.recordHold(id, "", s.nowUTC())
	}
}

// recordHold writes why a Session is held (or, empty, that it no longer is)
// to the collector's ledger under this Brain's state root.
func (s *Service) recordHold(sessionID, because string, since time.Time) {
	if s == nil || s.store == nil || s.store.Root == "" {
		return
	}
	gc.HoldSession(filepath.Dir(s.store.Root), sessionID, because, since)
}

// cleanupRefusal is a completed Session Mewla declined to remove because it
// does not own it as a delegated Worker. The refusal is still returned, so
// callers see it, but a caller that retries on error can tell that retrying
// will not change it.
type cleanupRefusal struct {
	sessionID string
	err       error
}

func (r *cleanupRefusal) Error() string { return r.err.Error() }
func (r *cleanupRefusal) Unwrap() error { return r.err }

// OnlyCleanupRefusals reports whether err is made up entirely of refused
// completed-Session cleanups and Brain inputs whose timeline identity another
// input holds: there is nothing left to retry, only to report.
// Any other failure in the same pass, a transient one, makes it false.
func OnlyCleanupRefusals(err error) bool {
	switch e := err.(type) {
	case nil:
		return true
	case *cleanupRefusal, *admissionIdentityConflict:
		return true
	case interface{ Unwrap() []error }:
		for _, child := range e.Unwrap() {
			if !OnlyCleanupRefusals(child) {
				return false
			}
		}
		return true
	case interface{ Unwrap() error }:
		return OnlyCleanupRefusals(e.Unwrap())
	}
	return false
}

// ReconcileWorkChange is the producer-driven wake after durable persistence.
// Cleanup failure belongs to its Work and must not block independent delivery.
// Any Work's change runs it, so a refusal is reported once, as by the
// supervision pass: one Session was asked 80 times in a day (12-29).
func (s *Service) ReconcileWorkChange() error {
	cleanupErr := s.reconcileCompletedSessionsPeriodic()
	_, deliveryErr := s.ReconcileHostLane()
	return errors.Join(cleanupErr, deliveryErr)
}

// CloseWork applies the explicit actor/revision-gated terminal transition,
// then drives the same exact Session finalization path used by a Host
// disposition. The Store refuses this path while any Host or provider
// submission authority is still in flight.
func (s *Service) CloseWork(request WorkCloseRequest) (Work, error) {
	if s == nil || s.store == nil {
		return Work{}, fmt.Errorf("brain store is not configured")
	}
	// Brain closing the Work it is handling right now ends that handling.
	if _, live, err := s.store.LiveReviewHandling(request.WorkID); err != nil {
		return Work{}, err
	} else if live {
		request.FromHostHandling = true
	}
	item, err := s.store.CloseWork(request)
	if err != nil {
		return item, err
	}
	return item, s.cleanupAfterWorkDecision(item.ID)
}

// ReconcileSignalSystemStartup is the one bounded LISTEN-then-snapshot pass:
// watchers are already wired, every persisted live Host handling is reconciled
// by its original Session and exact provider Turn (not the current binding),
// and only newly pending terminal finalizations are attempted.
func (s *Service) ReconcileSignalSystemStartup(workers []*classifier.Worker, limit int) (bool, error) {
	if s == nil || s.store == nil {
		return true, nil
	}
	admissions, admissionMore, conflicts, err := s.store.unprojectedBrainInputAdmissions(limit)
	if err != nil {
		return false, err
	}
	// One admission that cannot be projected must not keep the rest of the
	// pass (live handlings, cleanup, lane) from running.
	pending := slices.Clone(conflicts)
	for _, admission := range admissions {
		if err := s.store.ProjectBrainInputAdmission(admission); err != nil {
			pending = append(pending, fmt.Errorf("project Brain input %q: %w", admission.RequestID, err))
		}
	}
	byID := make(map[string]*classifier.Worker, len(workers))
	for _, worker := range workers {
		if worker != nil {
			byID[worker.ID] = worker
		}
	}
	handlings, handlingMore, err := s.store.LiveReviewHandlings(limit)
	if err != nil {
		return false, err
	}
	for _, handling := range handlings {
		worker := byID[handling.DeliveryHostSessionID]
		turn, hasTurn, turnErr := s.store.TurnByID(handling.DeliveryHostSessionID, handling.ProviderTurnID)
		if turnErr != nil {
			return false, turnErr
		}
		currentTurn, hasCurrentTurn, currentTurnErr := s.store.Turn(handling.DeliveryHostSessionID)
		if currentTurnErr != nil {
			return false, currentTurnErr
		}
		// The exact ledger Turn decides, not the projected pane state: a
		// restart sees "unknown" for a Host whose Turn is still running.
		live := worker != nil && hasTurn && !watcher.TurnTerminal(turn.Status) &&
			turn.ControlState != watcher.TurnControlOwnershipLost &&
			hasCurrentTurn && !hostTurnSuperseded(turn, currentTurn)
		if !live {
			// The delivered lease ends without a disposition; the same
			// unresolved action remains visible for explicit recovery (row 16).
			if _, err := s.endHostHandling(
				handling.WorkID, handling.HandlingID, handling.ProviderTurnID, handling.DeliveryHostSessionID,
			); err != nil {
				return false, err
			}
		}
	}
	cleanupErr := s.ReconcileCompletedSessions()
	_, dispatchErr := s.ReconcileHostLane()
	return !admissionMore && !handlingMore, errors.Join(append(pending, cleanupErr, dispatchErr)...)
}

func (s *Service) sessionLivenessProbe(sessionID string) (modelprofiles.SessionLiveness, error) {
	if s == nil || s.watcher == nil {
		return modelprofiles.SessionLivenessUnknown, fmt.Errorf("watcher unavailable")
	}
	presence, err := s.watcher.ProbeSession(sessionID)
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
}

// bootedAt is when this daemon process started: a Worker send prepared
// before it belongs to a process that has ended.
func (s *Service) bootedAt() time.Time {
	if !s.startedAt.IsZero() {
		return s.startedAt
	}
	return processStartedAt
}

func NewService(store *Store, watcher Watcher, execs *work.ExecutorConfig) *Service {
	service := &Service{
		store:              store,
		watcher:            watcher,
		execs:              execs,
		now:                time.Now,
		inFlightHostInputs: map[string]struct{}{},
		grantWake:          make(chan struct{}, 1),
		afterGrace:         func(run func()) { time.AfterFunc(reactionGrace, run) },
	}
	if store != nil {
		service.settle.restore(store.loadJudgeRetry(closureJudge))
		service.kinds.retry = store.loadJudgeRetry(kindsJudge)
		service.progress.failed = store.loadJudgeRetry(progressOfWorks)
		service.progress.acceptanceFailed = store.loadJudgeRetry(acceptanceReads)
	}
	return service
}

// RunLifecycleScheduler owns durable retry and claim-expiry timing for the
// daemon. It waits on the exact next_attempt_at/deadline or a lifecycle commit;
// no Brain turn is kept alive and no Session is polled while waiting.
func (s *Service) RunLifecycleScheduler(ctx context.Context) {
	if s == nil || s.store == nil || s.store.FSM() == nil {
		return
	}
	engine := s.store.FSM()
	runWakeLoop(ctx, wakeLoop{
		next:    engine.NextWakeAt,
		wakeups: engine.Wakeups(),
		now:     time.Now,
		pass:    s.lifecyclePass,
		base:    schedulerBackoffBase,
		max:     schedulerBackoffMax,
		logf:    logger.Warn,
	})
}

// lifecyclePass is one scheduler pass over the whole Work inventory.
func (s *Service) lifecyclePass() {
	if s.watcher != nil {
		// Reconcile due producers before admitting clock-only exceptions.
		s.ReconcileDelegatedSessions(s.watcher.Workers())
		return
	}
	s.reconcileMu.Lock()
	err := s.store.SweepLifecycle()
	s.reconcileMu.Unlock()
	if err != nil {
		logger.Warn("lifecycle timer failed", applog.Err(err))
	}
	if _, err := s.ReconcileHostLane(); err != nil {
		logger.Warn("lifecycle event delivery failed", applog.Err(err))
	}
}

const (
	schedulerBackoffBase = time.Second
	schedulerBackoffMax  = 30 * time.Second
)

// wakeLoop is the scheduler's timing: sleep until the earliest durable wake
// time or a lifecycle commit, then run one pass.
type wakeLoop struct {
	next    func() (time.Time, bool)
	wakeups <-chan struct{}
	now     func() time.Time
	pass    func()
	base    time.Duration // first retry delay of a wake time a pass could not settle
	max     time.Duration // cap of the doubling retry delay
	logf    func(msg string, attrs ...any)
}

// runWakeLoop re-arms from next() after every pass. A wake time is a promise
// that a pass will settle something at that time; a held claim (an ambiguous
// review whose Host never answers) or a failing reconcile leaves it in the
// past, and re-arming on it would run passes back to back forever. A pass
// that leaves the wake time due is retried with a doubling delay (base..max,
// one log line per step). The item stays due and is retried, never dropped;
// a lifecycle commit made by someone else restarts the delay, a commit made
// by the pass itself does not.
func runWakeLoop(ctx context.Context, l wakeLoop) {
	var (
		stuckAt   time.Time // the wake time the last pass failed to settle
		notBefore time.Time // earliest start of the next pass while stuck
		delay     time.Duration
	)
	for {
		var timer *time.Timer
		var timerC <-chan time.Time
		if next, ok := l.next(); ok {
			wait := next.Sub(l.now())
			if next.Equal(stuckAt) {
				wait = max(wait, notBefore.Sub(l.now()))
			}
			timer = time.NewTimer(max(wait, 0))
			timerC = timer.C
		}
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case <-l.wakeups:
			if timer != nil {
				timer.Stop()
			}
			stuckAt, notBefore, delay = time.Time{}, time.Time{}, 0
			continue
		case <-timerC:
		}

		l.pass()

		next, ok := l.next()
		if !ok || next.After(l.now()) {
			stuckAt, notBefore, delay = time.Time{}, time.Time{}, 0
			continue
		}
		// Still due: back off. Commits the pass made itself are not news.
		select {
		case <-l.wakeups:
		default:
		}
		if !next.Equal(stuckAt) {
			stuckAt, delay = next, 0
		}
		switch {
		case delay == 0:
			delay = l.base
		case delay < l.max:
			delay = min(delay*2, l.max)
		default:
			notBefore = l.now().Add(delay)
			continue
		}
		notBefore = l.now().Add(delay)
		l.logf("lifecycle scheduler wake is not settled by a pass; retrying",
			"due_since", next.UTC(), "retry_in", delay)
	}
}

// Turn returns the canonical ledger snapshot for the session. It implements
// watcher.TurnLedger so the watcher reads the same canonical owner.
func (s *Service) Turn(sessionID string) (watcher.TurnSnapshot, bool, error) {
	if s == nil || s.store == nil {
		return watcher.TurnSnapshot{}, false, nil
	}
	return s.store.Turn(sessionID)
}

// TurnWorkID names the Work that owns one exact Turn of a Session.
func (s *Service) TurnWorkID(sessionID, turnID string) (string, bool) {
	if s == nil || s.store == nil {
		return "", false
	}
	return s.store.TurnWorkID(sessionID, turnID)
}

// ApplyTurnFact applies one observation through the single canonical reducer.
// It implements watcher.TurnLedger; the store persists turn + derived Work +
// presentation event atomically, so this method never dispatches directly; the
// resulting Session event / reconcile loop re-drives the Host lane.
func (s *Service) ApplyTurnFact(fact watcher.TurnFact) (watcher.TurnSnapshot, bool, error) {
	if s == nil || s.store == nil {
		return watcher.TurnSnapshot{}, false, fmt.Errorf("brain store is not configured")
	}
	s.recordTurnEndTranscript(fact)
	s.noteProgressFact(fact, false)
	return s.store.ApplyTurnFact(fact)
}

func (s *Service) ApplyDelegatedTurnProgress(fact watcher.TurnFact) (watcher.TurnProgressResult, error) {
	if s == nil || s.store == nil {
		return watcher.TurnProgressResult{}, fmt.Errorf("brain store is not configured")
	}
	s.recordTurnEndTranscript(fact)
	s.noteProgressFact(fact, true)
	return s.store.ApplyDelegatedTurnProgress(fact)
}

// ActiveWorkOfSession lets the watcher, which holds the Service as its turn
// ledger, find the Work a settled Worker's request belongs to.
func (s *Service) ActiveWorkOfSession(sessionID string) (string, bool) {
	if s == nil || s.store == nil {
		return "", false
	}
	return s.store.ActiveWorkOfSession(sessionID)
}

var _ watcher.SessionWorkLedger = (*Service)(nil)

func (s *Service) PrepareInputAdmission(submission watcher.InputAdmission) (watcher.InputAdmission, bool, error) {
	if s == nil || s.store == nil {
		return watcher.InputAdmission{}, false, fmt.Errorf("brain store is not configured")
	}
	return s.store.PrepareInputAdmission(submission)
}

func (s *Service) InputAdmission(sessionID, proposedTurnID string) (watcher.InputAdmission, bool, error) {
	if s == nil || s.store == nil {
		return watcher.InputAdmission{}, false, nil
	}
	return s.store.InputAdmission(sessionID, proposedTurnID)
}

func (s *Service) PendingInputAdmissions(sessionID string) ([]watcher.InputAdmission, error) {
	if s == nil || s.store == nil {
		return nil, nil
	}
	return s.store.PendingInputAdmissions(sessionID)
}

func (s *Service) ResolveInputAdmission(resolution watcher.InputAdmissionResolution) (watcher.InputAdmission, error) {
	if s == nil || s.store == nil {
		return watcher.InputAdmission{}, fmt.Errorf("brain store is not configured")
	}
	return s.store.ResolveInputAdmission(resolution)
}

func (s *Service) AbortUnmarkedInputAdmission(candidate watcher.InputAdmission) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("brain store is not configured")
	}
	return s.store.AbortUnmarkedInputAdmission(candidate)
}

func (s *Service) MarkInputAdmissionAmbiguous(sessionID, proposedTurnID, reason string) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("brain service is not configured")
	}
	return s.store.MarkInputAdmissionAmbiguous(sessionID, proposedTurnID, reason)
}

func (s *Service) AbortInputAdmission(sessionID, proposedTurnID, receipt, payloadSHA256 string) (watcher.InputAdmission, error) {
	if s == nil || s.store == nil {
		return watcher.InputAdmission{}, fmt.Errorf("brain store is not configured")
	}
	submission, abortErr := s.store.AbortInputAdmission(sessionID, proposedTurnID, receipt, payloadSHA256)
	// The transport abort is evidence only. Re-drive the canonical lane in case
	// another aggregate already has review work ready for the Host, once the
	// caller has let go: see redriveHostLaneLater.
	s.redriveHostLaneLater()
	return submission, abortErr
}

// redriveHostLaneLater runs one lane pass after the current holders let go.
// An abort reaches the Service from inside the watcher's input serialization
// for that Session, and an aborted Host delivery from inside the lane itself
// (reconcileHostLaneLocked -> SubmitBrainHostInput -> abortBeforeMutation): a
// pass there waits on a lock its own caller holds, for good (12-13 18:49 the
// Brain lane stopped and every Chat message to Brain waited with a clock).
func (s *Service) redriveHostLaneLater() {
	if !s.laneRedrive.CompareAndSwap(false, true) {
		return
	}
	go func() {
		s.dispatchMu.Lock()
		// Cleared once the lane is ours: an abort during this pass asks again.
		s.laneRedrive.Store(false)
		_, err := s.reconcileHostLaneLocked()
		s.dispatchMu.Unlock()
		if err != nil {
			logger.Warn("Brain lane pass after an aborted input failed; the next wake retries", applog.Err(err))
		}
	}()
}

// Snapshot is the read-only client projection. Host continuity and activation
// are explicit lifecycle operations so client reads never mutate a provider.
func (s *Service) Snapshot() (Snapshot, error) {
	return s.ProjectionSnapshot()
}

// EnsureHostSnapshot reconciles Host continuity and then returns the current
// projection. Callers must be lifecycle owners, never client snapshot paths.
func (s *Service) EnsureHostSnapshot() (Snapshot, error) {
	snapshot, err := s.store.Snapshot()
	if err != nil {
		return Snapshot{}, err
	}
	chatThreadID, err := s.store.ChatThreadID()
	if err != nil {
		return Snapshot{}, err
	}
	hostExecutor := s.hostExecutor()
	host, err := s.ensureHostWorker(hostExecutor)
	if err != nil {
		return Snapshot{}, err
	}
	if host.ID != "" {
		snapshot.HostWorker = &host
	}
	hostExecutor.Host = true
	snapshot.HostExecutor = &hostExecutor
	snapshot.HostProblem = s.projectHostProblem(host, hostExecutor)
	snapshot.Executors = s.workerExecutors(hostExecutor.ID)
	snapshot.ExecutorStates = s.executorStates(snapshot.Executors)
	snapshot.AgentInstalls = s.agentInstalls(snapshot.HostProblem, snapshot.ExecutorStates)
	snapshot.ProviderOutages = s.ProviderOutages()
	snapshot.ChatThreadID = chatThreadID
	snapshot.Workers = s.workerRefs(host.ID)
	inventory, err := s.store.ProjectWorkInventory(snapshot.Workers)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot.CurrentWork = inventory.Current
	snapshot.OpenWork = inventory.Open
	snapshot.WorkBacklog = inventory.Backlog
	s.noteListFacts(&snapshot)
	snapshot.WorklogPath = s.store.WorklogPath()
	return snapshot, nil
}

// ProjectionSnapshot builds a brain_snapshot for wire projection without
// ensureHostWorker. Hidden-host discovery/removal refreshes use this so
// capability convergence never creates, resumes, rebinds, transfers routes,
// or rewrites host binding. Continuity remains owned by EnsureHostSnapshot,
// NewChat, and other intentional lifecycle entry points under tri-state and
// route-transfer rules.
func (s *Service) ProjectionSnapshot() (Snapshot, error) {
	if s == nil || s.store == nil {
		return Snapshot{}, fmt.Errorf("brain service is not configured")
	}
	snapshot, err := s.store.Snapshot()
	if err != nil {
		return Snapshot{}, err
	}
	chatThreadID, err := s.store.ChatThreadID()
	if err != nil {
		return Snapshot{}, err
	}
	hostExecutor := s.hostExecutor()
	host, err := s.projectedHostWorker(hostExecutor)
	if err != nil {
		return Snapshot{}, err
	}
	if host.ID != "" {
		snapshot.HostWorker = &host
	}
	hostExecutor.Host = true
	snapshot.HostExecutor = &hostExecutor
	snapshot.HostProblem = s.projectHostProblem(host, hostExecutor)
	snapshot.Executors = s.workerExecutors(hostExecutor.ID)
	snapshot.ExecutorStates = s.executorStates(snapshot.Executors)
	snapshot.AgentInstalls = s.agentInstalls(snapshot.HostProblem, snapshot.ExecutorStates)
	snapshot.ProviderOutages = s.ProviderOutages()
	snapshot.ChatThreadID = chatThreadID
	snapshot.Workers = s.workerRefs(host.ID)
	inventory, err := s.store.ProjectWorkInventory(snapshot.Workers)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot.CurrentWork = inventory.Current
	snapshot.OpenWork = inventory.Open
	snapshot.WorkBacklog = inventory.Backlog
	s.noteListFacts(&snapshot)
	return snapshot, nil
}

// projectedHostAgent returns the recorded host for wire projection only.
// It never probes for replacement and never mutates store/route/Session state.
func (s *Service) projectedHostWorker(executor work.WorkerExecutor) (WorkerRef, error) {
	if s == nil || s.store == nil {
		return WorkerRef{}, nil
	}
	hostSession, err := s.store.HostSession()
	if err != nil {
		return WorkerRef{}, err
	}
	id := strings.TrimSpace(hostSession.ID)
	if id == "" {
		return WorkerRef{}, nil
	}
	if s.watcher != nil {
		if worker := s.watcher.GetWorker(id); worker != nil {
			return workerRefFromClassifier(worker), nil
		}
	}
	command := ""
	if cmd, cmdErr := s.hostCommand(executor); cmdErr == nil {
		command = cmd
	}
	return WorkerRef{
		ID:      id,
		Name:    "Brain",
		Status:  string(classifier.StateUnknown),
		Summary: "Session not observed",
		Cwd:     s.brainWorkspace(),
		Command: command,
		Updated: firstNonZeroTime(hostSession.UpdatedAt, s.now().UTC()),
		Hidden:  true,
	}, nil
}

func (s *Service) Context() (BrainContext, error) {
	if s == nil || s.store == nil {
		return BrainContext{}, fmt.Errorf("brain service is not configured")
	}
	snapshot, err := s.Snapshot()
	if err != nil {
		return BrainContext{}, err
	}
	playbooks, err := s.store.PlaybookCatalog()
	if err != nil {
		return BrainContext{}, err
	}
	notes, err := s.store.WorkspaceNotes()
	if err != nil {
		return BrainContext{}, err
	}
	things, err := s.store.OpenThings()
	if err != nil {
		return BrainContext{}, err
	}
	progressDay := s.store.progressJudgeDay(s.nowUTC())
	return BrainContext{
		ThreadID:      snapshot.ChatThreadID,
		Workspace:     snapshot.Workspace,
		WorklogPath:   snapshot.WorklogPath,
		Notes:         notes,
		Personality:   snapshot.Personality,
		CurrentWork:   snapshot.CurrentWork,
		Asks:          openAsks(snapshot.Asks),
		WorkBacklog:   snapshot.WorkBacklog,
		Things:        things,
		Playbooks:     playbooks.Playbooks,
		HostWorker:    snapshot.HostWorker,
		HostExecutor:  snapshot.HostExecutor,
		Executors:     snapshot.Executors,
		Workers:       snapshot.Workers,
		Stale:         s.staleList(snapshot.Workers),
		ProgressJudge: progressDay,
		WatchJudge:    s.watchJudge(),
		GeneratedAt:   s.nowUTC(),
	}, nil
}

func (s *Service) watchJudge() *WatchJudgeDay {
	if s.watchJudgeDay == nil {
		return nil
	}
	day := s.watchJudgeDay()
	return &day
}

func (s *Service) Housekeeping() (HousekeepingReport, error) {
	if s == nil || s.store == nil {
		return HousekeepingReport{}, fmt.Errorf("brain service is not configured")
	}
	before, err := workspaceContentIdentity(s.store)
	if err != nil {
		return HousekeepingReport{}, err
	}
	if err := s.store.ensureFiles(); err != nil {
		return HousekeepingReport{}, err
	}
	after, err := workspaceContentIdentity(s.store)
	if err != nil {
		return HousekeepingReport{}, err
	}
	changedPaths := changedWorkspacePaths(before, after)
	context, err := s.Context()
	if err != nil {
		return HousekeepingReport{}, err
	}
	delegated := []WorkerRef{}
	for _, worker := range context.Workers {
		if worker.Delegated {
			delegated = append(delegated, worker)
		}
	}
	unmanaged, err := s.store.unmanagedWorkspaceEntries()
	if err != nil {
		return HousekeepingReport{}, err
	}
	steps := []string{}
	if current, err := os.ReadFile(s.store.currentPath()); err == nil && string(current) == defaultCurrentContext {
		steps = append(steps, "Record the active objective, decisions and next step in current.md.")
	}
	if len(unmanaged) > 0 {
		steps = append(steps, "Delete or relocate unmanaged workspace entries; put scratch in TMPDIR and reports in worklog/.")
	}
	if len(delegated) > 0 {
		steps = append(steps, "Inspect open delegated Mewla Workers and close only those whose larger task is complete and reported.")
	}
	return HousekeepingReport{
		Workspace:            s.store.WorkspacePath(),
		CurrentPath:          "current.md",
		Notes:                context.Notes,
		UnmanagedPaths:       unmanaged,
		PolicyPaths:          []string{"policies/delegation.md", "policies/engine.md", "policies/handoff.md"},
		PlaybookPaths:        s.store.shownPlaybookPaths(),
		WorklogPath:          s.store.WorklogPath(),
		OpenDelegatedWorkers: delegated,
		ChangedPaths:         changedPaths,
		RecommendedNextSteps: steps,
		GeneratedAt:          s.nowUTC(),
	}, nil
}

type workspaceFileIdentity struct {
	exists bool
	digest [sha256.Size]byte
}

func workspaceContentIdentity(store *Store) (map[string]workspaceFileIdentity, error) {
	identities := make(map[string]workspaceFileIdentity)
	paths := standardWorkspaceRelativePaths()
	for _, relativePath := range paths {
		if !store.seedShown(relativePath) {
			continue
		}
		path := filepath.Join(store.WorkspacePath(), filepath.FromSlash(relativePath))
		raw, exists, err := readOptionalFile(path)
		if err != nil {
			return nil, fmt.Errorf("read Brain workspace identity %s: %w", relativePath, err)
		}
		identity := workspaceFileIdentity{exists: exists}
		if exists {
			identity.digest = sha256.Sum256(raw)
		}
		identities[relativePath] = identity
	}
	return identities, nil
}

func changedWorkspacePaths(before, after map[string]workspaceFileIdentity) []string {
	changed := []string{}
	for path, afterIdentity := range after {
		if beforeIdentity, ok := before[path]; !ok || beforeIdentity != afterIdentity {
			changed = append(changed, path)
		}
	}
	for path := range before {
		if _, ok := after[path]; !ok {
			changed = append(changed, path)
		}
	}
	sort.Strings(changed)
	return changed
}

func (s *Service) WorkspaceFolder(request WorkspaceFolderRequest) (WorkspaceTree, error) {
	if s == nil || s.store == nil {
		return WorkspaceTree{}, fmt.Errorf("brain store is not configured")
	}
	return s.store.WorkspaceFolder(request)
}

func (s *Service) PlaybookCatalog() (PlaybookCatalog, error) {
	if s == nil || s.store == nil {
		return PlaybookCatalog{}, fmt.Errorf("brain store is not configured")
	}
	return s.store.PlaybookCatalog()
}

func (s *Service) ReadWorkspaceFile(path string) (WorkspaceFile, error) {
	if s == nil || s.store == nil {
		return WorkspaceFile{}, fmt.Errorf("brain store is not configured")
	}
	return s.store.ReadWorkspaceFile(path)
}

// SetHostExecutor is a person's choice of Brain's agent: it is kept, and Mewla
// never moves Brain off it by itself.
func (s *Service) SetHostExecutor(executorID string) (Snapshot, error) {
	return s.setHostExecutor(executorID, true)
}

func (s *Service) setHostExecutor(executorID string, explicit bool) (Snapshot, error) {
	if s == nil || s.store == nil {
		return Snapshot{}, fmt.Errorf("brain store is not configured")
	}
	executorID = strings.TrimSpace(executorID)
	if executorID == "" {
		return Snapshot{}, fmt.Errorf("brain host executor is required")
	}
	if locked := brainHostExecutorOverride(); locked != "" && locked != executorID {
		return Snapshot{}, ErrExecutorLockedByEnv
	}
	if s.execs == nil {
		return Snapshot{}, ErrExecutorNotConfigured
	}
	executor, ok := s.execs.WorkerExecutor(executorID)
	if !ok {
		return Snapshot{}, fmt.Errorf("%w: %s", ErrExecutorNotConfigured, executorID)
	}
	setExecutor := s.store.setImplicitHostExecutorID
	if explicit {
		setExecutor = s.store.SetHostExecutorID
	}
	if err := setExecutor(executor.ID); err != nil {
		return Snapshot{}, err
	}
	s.noteHostChosen()
	if explicit {
		s.retryJudgesNow()
	}
	// The new Host's first activation carries the conversation (see
	// hostBootstrapPrompt), so there is no second send to wait for or lose.
	return s.EnsureHostSnapshot()
}

// RouteSessionEvent records the executor fact against its owning Work before
// attempting a wake. Provider transcript state is never scheduler authority.
//
// Sessions with a canonical ledger turn are already owned by the single
// reducer: Work status and presentation events were derived at fact-apply
// time (watcher poll facts, control-plane facts, liveness facts). This route
// only re-drives delivery for those sessions. Markerless/projection sessions
// remain non-actionable without exact Turn identity.
func (s *Service) RouteSessionEvent(event watcher.SessionEvent) (bool, error) {
	if s == nil || s.store == nil || event.Worker == nil {
		return false, nil
	}
	worker := event.Worker
	if !worker.Delegated || worker.Hidden || strings.TrimSpace(worker.ID) == "" {
		return false, nil
	}
	if _, hasTurn, turnErr := s.store.Turn(worker.ID); turnErr != nil {
		return false, turnErr
	} else if hasTurn {
		// Canonical-turn path: the ledger already derived Work + Events; this
		// route only re-drives delivery of newly actionable rows. Liveness on
		// worker_removed was applied by the watcher before the removal event;
		// ownership stays attached until Brain resolves session.uncertain.
		return s.ReconcileHostLane()
	}
	// No canonical current TurnID: no delegated lifecycle event exists. The
	// legacy raw-state projection (sessionEventProjection), occurrence
	// counting, and terminal-kind string scanning are deleted; a markerless
	// accepted input is unrepresentable.
	return false, nil
}

// reviewResultNext is the next action Brain reads with a Worker's result:
// the text nearest its decision, so it carries the reply rule too (12-16).
const reviewResultNext = "Review the delegated Session result; a Worker whose turn ended goes on only when sent. A finished result the person asked for, progress they asked to hear, a failure that matters or their decision gets a reply; what only moves the Work along (check-in, passing check, retry, sending the Worker back or on) is settled in Work, ending the turn with no message."

func terminalSessionWorkUpdate(kind string) WorkUpdate {
	status := WorkWaiting
	next := reviewResultNext
	if kind == "session.failed" {
		next = "Inspect the delegated Session failure."
	}
	empty := ""
	var noWake *WorkWake
	return WorkUpdate{
		Status:     &status,
		NextAction: &next,
		WaitFor:    &empty,
		Wake:       &noWake,
	}
}

func sessionTurnEventDedupeKey(sessionID, turnID, kind string) string {
	return fmt.Sprintf(
		"session:%s:turn:%s:%s",
		strings.TrimSpace(sessionID),
		strings.TrimSpace(turnID),
		strings.TrimSpace(kind),
	)
}

func isSessionLifecycleKind(kind string) bool {
	switch strings.TrimSpace(kind) {
	case "session.running", "session.waiting", "session.needs_input",
		"session.done", "session.failed", "session.stale", "session.uncertain":
		return true
	default:
		return false
	}
}

// isTurnScopedSessionDedupeKey reports whether a delegated lifecycle dedupe
// key carries the canonical TurnID shape
// (session:<sessionID>:turn:<turnID>:<kind>). Occurrence-counting and
// bare-session keys are unrepresentable for lifecycle events. The turn scope
// marker alone is the discriminator: legacy unscoped keys never contain it,
// and the TurnID itself may embed the Session ID (turnID =
// sessionID+":turn:N"), so no further structure is validated.
func isTurnScopedSessionDedupeKey(dedupeKey string) bool {
	return strings.HasPrefix(strings.TrimSpace(dedupeKey), "session:") &&
		strings.Contains(dedupeKey, ":turn:")
}

// isCanonicalSessionWakeDedupeKey is the durable shape produced only by
// wakeWaitingWorkLocked after the exact Session Turn terminalizes in the same
// transaction. Generic Event append rejects unscoped lifecycle keys, while
// unscoped rows never have this typed wake prefix.
func isCanonicalSessionWakeDedupeKey(dedupeKey string) bool {
	dedupeKey = strings.TrimSpace(dedupeKey)
	return strings.HasPrefix(dedupeKey, "wake:session_terminal:session:") &&
		strings.Contains(dedupeKey, ":turn:")
}

func workUpdateChanges(item Work, update WorkUpdate) bool {
	return update.Title != nil && strings.TrimSpace(*update.Title) != item.Title ||
		update.Objective != nil && strings.TrimSpace(*update.Objective) != item.Objective ||
		update.Status != nil && *update.Status != item.Status ||
		update.AttemptSessionID != nil && strings.TrimSpace(*update.AttemptSessionID) != item.AttemptSessionID ||
		update.CompletionPolicy != nil && *update.CompletionPolicy != item.CompletionPolicy ||
		update.DoneCriteriaRef != nil && strings.TrimSpace(*update.DoneCriteriaRef) != item.DoneCriteriaRef ||
		update.NextAction != nil && strings.TrimSpace(*update.NextAction) != item.NextAction ||
		update.WaitFor != nil && strings.TrimSpace(*update.WaitFor) != item.WaitFor ||
		update.Wake != nil && !workWakeEqual(*update.Wake, item.Wake) ||
		update.ContextRef != nil && strings.TrimSpace(*update.ContextRef) != item.ContextRef
}

func (s *Service) providerTerminalFact(
	sessionID, turnID string,
	observation watcher.ProviderActivityObservation,
	kind string,
) watcher.TurnFact {
	return watcher.TurnFact{
		SessionID:  sessionID,
		TurnID:     turnID,
		Class:      watcher.EvidenceProvider,
		Kind:       kind,
		SourceID:   watcher.ProviderFactSourceID(sessionID, observation),
		Cursor:     observation.AdmissionCursor,
		Admission:  watcher.AdmissionFromObservation(observation),
		ActivityID: strings.TrimSpace(observation.ID),
		StartedAt:  observation.StartedAt,
		SettledAt:  observation.SettledAt,
		At:         s.nowUTC(),
		Summary:    "Delegated provider completed the turn",
	}
}

// ReconcileHostLane is the single serialized Host-lane reducer. Every
// trigger — Work Event append, Host provider state change, startup
// reconciliation, and new Brain user input — enters this same reducer under
// one mutex; trigger identity never changes semantics. It derives the next
// action entirely from persisted state and current strong evidence:
//
//  1. reconcile every existing delivery receipt (exact-once Lifecycle admission state)
//     and every prepared Brain input against its exact request receipt
//  2. reconcile a Host foreground turn from strong exact terminal evidence
//  3. current provider execution: defer internal input until its terminal edge
//  4. pending Brain user admission: stop (durable user-steering gate)
//  5. select one fair pending Work key
//  6. atomically claim its current Event head
//  7. submit once with the existing receipt ledger
//  8. mark delivered only from the accepted receipt
func (s *Service) ReconcileHostLane() (bool, error) {
	if s == nil || s.store == nil || s.watcher == nil {
		return false, nil
	}
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	return s.reconcileHostLaneLocked()
}

// reconcileHostLaneLocked is the reducer body; the caller holds dispatchMu.
// Review lease recovery is four-state with no time-based release (C.2.7):
// a provably absent receipt releases the lease immediately; an accepted
// receipt consumes it (delivered); an ambiguous receipt or an inaccessible
// host quarantines the lease in Work state and surfaces a deduped delivery
// diagnostic while unrelated events keep dispatching. A lease whose Host is
// gone is recovered from the durable Lifecycle admission state: no exact submission
// (or an Aborted one) proves the action was never sent, so the same
// unresolved action is re-claimable; a Pending/Resolved exact submission
// stays the quarantine boundary. Held leases close only via explicit
// ResolveReviewLease (mark_delivered/discard/replay), a receipt-state change,
// or that evidence-based recovery — never by elapsed time. The exact held
// lease is the quarantine boundary: it is never replayed, while unrelated
// Work continues through the ordinary serialized admission gates instead of
// inheriting a Session-wide fence.
func (s *Service) reconcileHostLaneLocked() (bool, error) {
	if s == nil || s.store == nil || s.watcher == nil {
		return false, nil
	}
	if err := s.reconcileReviewLeasesLocked(); err != nil {
		return false, err
	}
	// A settle failure retries on the next pass and never blocks delivery.
	if err := s.settleWorkLocked(); err != nil {
		logger.Warn("Work settlement failed; it retries on the next pass", applog.Err(err))
	}
	hostSession, err := s.store.HostSession()
	if err != nil {
		return false, err
	}
	hostID := strings.TrimSpace(hostSession.ID)
	if err := s.reconcileBrainInputAdmissionsLocked(hostID); err != nil {
		return false, err
	}
	active, err := s.store.CurrentHostForegroundTurn()
	if err != nil {
		return false, err
	}
	if hostID == "" {
		if active != nil {
			if err := s.retireHostForegroundLocked(*active, hostID, "", "host_binding_removed"); err != nil {
				return false, err
			}
		}
		return false, nil
	}
	hostPresence, presenceErr := s.watcher.ProbeSession(hostID)
	if presenceErr != nil || hostPresence == watcher.SessionPresenceUnknown {
		if presenceErr == nil {
			presenceErr = fmt.Errorf("Brain Host Session %s liveness is unknown", hostID)
		}
		return false, presenceErr
	}
	if hostPresence == watcher.SessionPresenceAbsent {
		if active != nil {
			if err := s.retireHostForegroundLocked(*active, hostID, "", "host_session_absent"); err != nil {
				return false, err
			}
		}
		return false, nil
	}
	if active != nil {
		switch {
		case active.HostSessionID != hostID:
			if err := s.retireHostForegroundLocked(*active, hostID, "", "host_binding_replaced"); err != nil {
				return false, err
			}
			active = nil
		default:
			currentGeneration, generationErr := s.hostOwnedGeneration(hostID)
			if generationErr != nil {
				return false, generationErr
			}
			if currentGeneration != active.HostGeneration {
				if err := s.retireHostForegroundLocked(
					*active, hostID, currentGeneration, "host_generation_replaced",
				); err != nil {
					return false, err
				}
				active = nil
			}
		}
	}
	if active != nil {
		if err := s.reconcileHostForegroundActivity(*active); err != nil {
			return false, err
		}
	}
	// Delivery is durable result history, not execution ownership. Only the
	// current provider activity serializes internal input; an old unfinished
	// handler cannot strand another Work. Pending input below covers mutation
	// before an activity becomes observable.
	if observation, found, err := s.watcher.ProbeProviderEvidence(hostID); err != nil {
		return false, err
	} else if found && providerStatusRunning(observation.Status) {
		return false, nil
	}
	// Step 4: a pending Brain user admission is the durable user-steering
	// gate. Pending is persisted before provider mutation, so while it exists
	// the lane must not admit an internal Event ahead of the user's message.
	if pending, err := s.store.PendingHostInputAdmission(hostID); err != nil {
		return false, err
	} else if pending {
		return false, nil
	}
	// While the Host's provider refuses every request, a delivery would only
	// spend a turn that fails: the lane holds until it answers, sending one
	// probe per interval (provider_outage.go).
	if s.hostLaneHeld(hostID) {
		return false, nil
	}
	// Steps 5-8: select one fair review-required Work, claim
	// its current action atomically, submit once through the receipt ledger,
	// and mark delivered only from the accepted receipt. Claims are leases:
	// Host replacement/death re-delivers the same unresolved action and never
	// creates a separate queue item.
	action, claimed, err := s.store.ClaimNextReviewAction(hostID)
	if err != nil || !claimed {
		return false, err
	}
	return s.deliverClaimedReviewLocked(action)
}

// reconcileHostForegroundActivity binds or closes only the exact foreground
// activity. Review delivery does not own this row and cannot terminalize it.
func (s *Service) reconcileHostForegroundActivity(active HostForegroundTurn) error {
	hostID := active.HostSessionID
	generation := active.HostGeneration
	activityID := ""
	bindActivity := ""
	exactTerminal := false
	var probeErr error
	var observation watcher.ProviderActivityObservation
	var found bool
	observation, found, probeErr = s.watcher.ProbeProviderEvidence(hostID)
	if probeErr == nil && found {
		observedID := strings.TrimSpace(observation.ID)
		bound := strings.TrimSpace(active.ProviderActivityID)
		if bound != "" {
			// Terminal evidence is exact only when it names the durable
			// turn's bound Activity — either as the current observation
			// or from the same source's bounded terminal history. A
			// delayed terminal observation for a replaced Activity is
			// never adopted and never closes this turn.
			activityID, exactTerminal = hostForegroundTerminalEvidence(observation, bound)
		} else {
			status := strings.TrimSpace(observation.Status)
			if providerStatusRunning(status) {
				bindActivity = observedID
			} else if providerStatusTerminal(status) &&
				!observation.StartedAt.IsZero() && !observation.StartedAt.Before(active.StartedAt) {
				// The turn's response already ended (for example while
				// the daemon was down) before any running observation
				// could bind it. The current activity ending is adopted
				// only when it began inside this turn's admission
				// window: a stale terminal that began before the durable
				// Prepare boundary is never a boundary for the new turn.
				activityID = observedID
				exactTerminal = true
			}
		}
	} else if probeErr == nil && strings.TrimSpace(active.ProviderActivityID) == "" {
		worker := s.watcher.GetWorker(hostID)
		if worker != nil && (worker.State == classifier.StateDone || worker.State == classifier.StateFailed || worker.State == classifier.StateUnknown) {
			exactTerminal = true
		}
	}
	if bindActivity != "" {
		if bindErr := s.store.BindHostForegroundActivity(hostID, generation, active.HostTurnID, bindActivity); bindErr != nil {
			return bindErr
		}
	}
	if exactTerminal {
		if closeErr := s.store.CloseHostForegroundTurn(hostID, generation, active.HostTurnID, activityID); closeErr != nil {
			return closeErr
		}
	}

	return nil
}

func (s *Service) retireHostForegroundLocked(
	active HostForegroundTurn,
	currentHostID, currentGeneration, reason string,
) error {
	retired, err := s.store.RetireHostForegroundTurn(active)
	if err != nil || !retired {
		return err
	}
	s.recordHostReplacement(HostReplacementEvent{
		Reason: reason,
		FromID: active.HostSessionID,
		ToID:   strings.TrimSpace(currentHostID),
		Detail: fmt.Sprintf(
			"retired_foreground_turn=%q old_generation=%q current_generation=%q provider_activity=%q",
			active.HostTurnID,
			active.HostGeneration,
			strings.TrimSpace(currentGeneration),
			active.ProviderActivityID,
		),
	})
	return nil
}

// reconcileBrainInputAdmissionsLocked terminalizes every prepared user input
// from exact receipt authority before the lane consults its steering gate. The
// caller holds dispatchMu; no Store mutex is held across watcher probes.
func (s *Service) reconcileBrainInputAdmissionsLocked(currentHostID string) error {
	pending, err := s.store.PendingBrainInputAdmissions()
	if err != nil {
		return err
	}
	for _, admission := range pending {
		if _, active := s.inFlightHostInputs[hostInputAttemptKey(admission.RequestID, admission.ThreadID)]; active {
			continue
		}
		state := BrainInputAdmissionUncertain
		createForeground := false
		admissionHostID := strings.TrimSpace(admission.HostSessionID)
		if admissionHostID != "" && s.watcher.HasSession(admissionHostID) {
			owned, ownershipErr := s.watcher.ResolveBrainHostGeneration(admissionHostID)
			identityPreserved := ownershipErr == nil &&
				strings.TrimSpace(owned.Generation) != "" &&
				strings.TrimSpace(owned.Generation) == strings.TrimSpace(admission.HostGeneration)
			if identityPreserved {
				result, found, receiptErr := s.watcher.InputReceiptResult(admissionHostID, admission.RequestID)
				switch {
				case receiptErr != nil:
					state = BrainInputAdmissionUncertain
				case found && result.Outcome == watcher.InputAccepted:
					state = BrainInputAdmissionAccepted
					createForeground = admissionHostID == strings.TrimSpace(currentHostID)
				case found && result.Outcome == watcher.InputNotSubmitted:
					state = BrainInputAdmissionNotSubmitted
				case found:
					state = BrainInputAdmissionUncertain
				default:
					// The request ledger is written before provider mutation.
					// Absence is proof only while the exact pane generation is
					// still preserved.
					state = BrainInputAdmissionNotSubmitted
				}
			}
		}
		settled, changed, err := s.store.SettleBrainInputAdmission(
			admission.RequestID,
			admission.ThreadID,
			state,
			createForeground,
		)
		if err != nil {
			return err
		}
		if changed && settled.State == BrainInputAdmissionAccepted {
			if err := s.store.ProjectBrainInputAdmission(settled); err != nil {
				// Projection is independently retryable and is not scheduler
				// authority. Never re-block the lane after exact settlement.
				logger.Warn("recovered input projection failed", "request", settled.RequestID, applog.Err(err))
			}
		}
	}
	return nil
}

// reconcileReviewLeasesLocked is reducer step 1: every review lease's provider
// submission receipt is reconciled against the exact lease capability. An
// ambiguous exact transaction remains a durable lease quarantine with an
// audited delivery.ambiguous note; that quarantine is replay-proof but is not
// a lane-wide stop condition for unrelated Work. A lease whose Host Session is
// gone is recovered from the durable Lifecycle admission state: absent/Aborted exact
// submission proves the action was never delivered, so the lease is dropped
// and the same unresolved action is re-claimable by the current Host (I8); a
// Pending/Resolved exact submission quarantines the lease in Work state (I7).
func (s *Service) reconcileReviewLeasesLocked() error {
	leases, err := s.store.LeasedReviewActions()
	if err != nil {
		return err
	}
	for _, claimed := range leases {
		if claimed.HandlingEndedAt != nil {
			continue
		}
		if claimed.DeliveredAt != nil {
			turn, found, err := s.store.TurnByID(claimed.DeliveryHostSessionID, claimed.ProviderTurnID)
			if err != nil {
				return err
			}
			current, currentFound, err := s.store.Turn(claimed.DeliveryHostSessionID)
			if err != nil {
				return err
			}
			// A missed terminal edge or superseding admitted turn ends only
			// this handling. Delivery remains consumed, never replayed.
			if found && watcher.TurnImmutable(turn.Status) || currentFound && hostTurnSuperseded(turn, current) {
				if _, err := s.endHostHandling(claimed.WorkID, claimed.HandlingID, claimed.ProviderTurnID, claimed.DeliveryHostSessionID); err != nil {
					return err
				}
			}
			continue
		}
		hostID := claimed.DeliveryHostSessionID
		if !s.watcher.HasSession(hostID) {
			// The claiming Host Session is gone. Recover from the durable
			// Lifecycle admission state: no exact submission (or an Aborted one)
			// proves the Event was never sent, so the lease is dropped and the
			// same unresolved action is re-claimable; Pending/Resolved exact
			// submission means mutation may have begun and the lease is
			// quarantined in Work state for explicit actor resolution.
			if _, err := s.store.RecoverReviewLease(
				claimed.WorkID, claimed.HandlingID, claimed.ProviderTurnID,
			); err != nil {
				return err
			}
			continue
		}
		// Canonical provider acceptance is the delivery proof, whatever the
		// transport receipt says now: a restart between AcceptAdmission and
		// MarkReviewDelivered can leave a receipt that was since evicted from
		// the Host's 64-entry ledger or is unreadable, and nothing else would
		// ever end this claim (LC-HOST-ACCEPTED-CLAIM). Marking delivered
		// never replays.
		if st, stateErr := s.store.fsmState(claimed.WorkID); stateErr == nil {
			if a := st.Admissions[lifecycle.TurnToken(claimed.ProviderTurnID)]; a != nil && a.Status == lifecycle.AdmissionAccepted {
				if _, _, consumeErr := s.store.ConsumeReviewDelivery(
					claimed.WorkID, claimed.HandlingID, claimed.ProviderTurnID,
				); consumeErr != nil {
					return fmt.Errorf("finalize accepted Work review %s: %w", claimed.WorkID, consumeErr)
				}
				continue
			}
		}
		result, found, receiptErr := s.watcher.InputReceiptResult(hostID, claimed.ProviderTurnID)
		if receiptErr != nil || !found {
			if receiptErr != nil {
				// Transient receipt-ledger read failure: retry on the next
				// wake; never release by elapsed time.
				continue
			}
			if _, providerMutated, turnErr := s.store.TurnByID(hostID, claimed.ProviderTurnID); turnErr != nil {
				return turnErr
			} else if providerMutated {
				// Canonical provider admission dominates an absent transport
				// receipt. Mutation began, so hold both authorities without
				// replay and let ordinary admission/receipt recovery converge.
				continue
			}
			// Receipt absent: host receipts are written before the host
			// mutates, so the mutation provably never began. Release.
			if releaseErr := s.reconcileUnsentReview(claimed); releaseErr != nil {
				return fmt.Errorf("release provably-unsent Work review %s: %w", claimed.WorkID, releaseErr)
			}
			continue
		}
		// Canonical provider admission dominates every transport receipt state,
		// including an ambiguous pre-mutation marker left by a process crash.
		// Consume through the exact lease capability; the Store independently
		// verifies the matching resolved submission.
		if _, providerMutated, turnErr := s.store.TurnByID(hostID, claimed.ProviderTurnID); turnErr != nil {
			return turnErr
		} else if providerMutated {
			if _, _, consumeErr := s.store.ConsumeReviewDelivery(
				claimed.WorkID, claimed.HandlingID, claimed.ProviderTurnID,
			); consumeErr != nil {
				return fmt.Errorf("finalize admitted Work review %s: %w", claimed.WorkID, consumeErr)
			}
			continue
		}
		switch result.Outcome {
		case watcher.InputAccepted:
			if _, found, turnErr := s.store.TurnByID(hostID, claimed.ProviderTurnID); turnErr != nil {
				return turnErr
			} else if !found {
				// The transport receipt alone is not a provider Turn. Hold the
				// lease without replay until canonical admission is recoverable.
				continue
			}
			if _, _, err := s.store.ConsumeReviewDelivery(
				claimed.WorkID, claimed.HandlingID, claimed.ProviderTurnID,
			); err != nil {
				return fmt.Errorf("finalize accepted Work review %s: %w", claimed.WorkID, err)
			}
		case watcher.InputAmbiguous:
			// Retry only the exact pending capability. The watcher recognizes its
			// canonical transaction before any provider mutation and may resolve
			// it from provider admission/transcript evidence; it never replays the
			// payload. The original ambiguous receipt remains dominant, so a
			// failed recovery never releases the lease.
			recovered, _, recoveryErr := s.recoverAmbiguousReviewLocked(claimed)
			if recoveryErr == nil && recovered {
				continue
			}
			if _, _, noteErr := s.store.AppendDeliveryNote(
				claimed.WorkID,
				claimed.EventID,
				"delivery.ambiguous",
				"delivery:"+claimed.EventID+":ambiguous",
				"Delivery of Work review "+claimed.EventID+" is quarantined because its exact provider outcome remains ambiguous. It will not be replayed automatically; wait for exact provider evidence or resolve the held lease explicitly (mark_delivered, discard, or replay).",
			); noteErr != nil {
				return fmt.Errorf("persist ambiguous delivery quarantine for Work review %s: %w", claimed.WorkID, noteErr)
			}
		default:
			// InputNotSubmitted: the receipt exists and proves non-submission.
			if releaseErr := s.reconcileUnsentReview(claimed); releaseErr != nil {
				return fmt.Errorf("release definitely unsent Work review %s: %w", claimed.WorkID, releaseErr)
			}
		}
	}
	return nil
}

// hostTurnSuperseded says the Host has moved on from turn to current. Two events
// Claude took into one Activity are both being handled until it ends.
func hostTurnSuperseded(turn, current watcher.TurnSnapshot) bool {
	if current.TurnID == turn.TurnID {
		return false
	}
	activity := strings.TrimSpace(turn.ActivityID)
	return activity == "" || strings.TrimSpace(current.ActivityID) != activity || watcher.TurnImmutable(current.Status)
}

// Missing transport evidence cannot downgrade a canonical mutation fence.
// Hold that exact capability while unrelated reviews keep making progress.
func (s *Service) reconcileUnsentReview(action WorkReviewAction) error {
	err := s.store.FailReviewDelivery(action, fmt.Errorf("Host receipt proves review input was not submitted"))
	if !errors.Is(err, lifecycle.ErrReviewLease) {
		return err
	}
	_, _, noteErr := s.store.AppendDeliveryNote(action.WorkID, action.EventID,
		"delivery.ambiguous", "delivery:"+action.EventID+":ambiguous",
		"Review delivery is unconfirmed: canonical admission may have mutated the provider despite missing transport confirmation; automatic replay is held.")
	return noteErr
}

// recoverAmbiguousReviewLocked re-enters only an already-persisted exact
// pending transaction. The Host's transcript is asked first; reconstructed
// bytes must match the durable digest before the watcher is called. The watcher
// duplicate path may resolve from authoritative provider evidence but cannot
// enqueue input again. A failed retry never releases the original ambiguous
// authority.
func (s *Service) recoverAmbiguousReviewLocked(claimed WorkReviewAction) (bool, bool, error) {
	hostID := strings.TrimSpace(claimed.DeliveryHostSessionID)
	submission, found, err := s.store.InputAdmission(hostID, claimed.ProviderTurnID)
	if err != nil || !found || submission.State != watcher.InputAdmissionPending {
		return false, false, err
	}
	if submission.Receipt != claimed.ProviderTurnID || submission.ClaimToken != claimed.HandlingID ||
		submission.WorkID != claimed.WorkID || submission.SessionID != hostID ||
		submission.ProposedTurnID != claimed.ProviderTurnID {
		return false, false, fmt.Errorf("ambiguous Work review %s lacks its exact pending submission", claimed.WorkID)
	}
	// What was sent is the submission's digest. The payload below is made again
	// from the Work as it is now, which Brain may have changed since, so it must
	// not decide whether the transcript is asked.
	if recovered, matched, err := s.recoverPendingFromBoundHostConversation(submission); err != nil {
		if matched {
			return false, true, err
		}
	} else if recovered {
		if err := s.consumeRecoveredReview(claimed); err != nil {
			return false, true, err
		}
		return true, true, nil
	}
	item, err := s.store.Work(claimed.WorkID)
	if err != nil {
		return false, true, err
	}
	payload, err := marshalDirectWorkEventInput(claimed, item)
	if err != nil {
		return false, true, err
	}
	if AdmissionDigest(payload) != submission.PayloadSHA256 {
		return false, true, fmt.Errorf("ambiguous Work review %s payload no longer matches its pending submission", claimed.WorkID)
	}
	if claimed.ClaimedAt == nil {
		return false, true, fmt.Errorf("ambiguous Work review %s has no claim timestamp", claimed.WorkID)
	}
	acceptedAt := claimed.ClaimedAt.UTC()
	result, submitErr := s.watcher.SubmitBrainHostInput(
		hostID, payload, claimed.HandlingID, claimed.WorkID, claimed.ProviderTurnID, acceptedAt,
	)
	if submitErr != nil {
		return false, true, submitErr
	}
	if result.Outcome != watcher.InputAccepted || result.TurnID != claimed.ProviderTurnID {
		return false, true, fmt.Errorf("ambiguous Work review %s recovery returned outcome=%q turn=%q", claimed.WorkID, result.Outcome, result.TurnID)
	}
	if _, found, err := s.store.TurnByID(hostID, claimed.ProviderTurnID); err != nil || !found {
		if err == nil {
			err = fmt.Errorf("canonical provider Turn is missing")
		}
		return false, true, err
	}
	if err := s.consumeRecoveredReview(claimed); err != nil {
		return false, true, err
	}
	return true, true, nil
}

func (s *Service) consumeRecoveredReview(claimed WorkReviewAction) error {
	_, _, err := s.store.ConsumeReviewDelivery(
		claimed.WorkID, claimed.HandlingID, claimed.ProviderTurnID,
	)
	return err
}

// recoverPendingFromBoundHostConversation uses the Host Session's persisted
// provider transcript identity, never cwd/latest-session guessing. A public
// provider-native user row written since the submission must carry its exact
// pending digest (native admission hash or visible body). It need not be the
// newest: Claude records what it was sent during a compaction only once that
// ends, all of it together. Grok chat_history rows may omit timestamps, in which
// case the Activity clock is the admission time. The Activity the row belongs to
// must be a valid lifecycle. Only then may the pending transaction become a
// canonical Turn. matched=true means exact evidence was found and any resolution
// error is a consistency failure rather than a reason to fall back to ambient
// probing.
func (s *Service) recoverPendingFromBoundHostConversation(
	submission watcher.InputAdmission,
) (recovered bool, matched bool, err error) {
	host, err := s.store.HostSession()
	if err != nil || strings.TrimSpace(host.ID) != strings.TrimSpace(submission.SessionID) ||
		(strings.TrimSpace(host.ProviderSessionID) == "" && strings.TrimSpace(host.TranscriptPath) == "") {
		return false, false, err
	}
	conversation, err := s.hostConversationSince(submission)
	if err != nil {
		return false, false, err
	}
	resolution, observation, matched := boundHostConversationSubmissionResolution(conversation, submission, s.now().UTC())
	if !matched {
		if submittedRow(conversation, submission) == nil {
			s.noteSubmissionAbsent(submission.ProposedTurnID, conversation)
		}
		return false, false, nil
	}
	delete(s.submissionAbsentTo, submission.ProposedTurnID)
	if _, err := s.store.ResolveInputAdmission(resolution); err != nil {
		return false, true, err
	}
	switch observation.Status {
	case "completed":
		if _, _, err := s.store.ApplyTurnFact(s.providerTerminalFact(
			submission.SessionID, submission.ProposedTurnID, observation, "done",
		)); err != nil {
			return false, true, err
		}
	case "failed", "interrupted", "cancelled":
		if _, _, err := s.store.ApplyTurnFact(s.providerTerminalFact(
			submission.SessionID, submission.ProposedTurnID, observation, "failed",
		)); err != nil {
			return false, true, err
		}
	}
	return true, true, nil
}

func boundHostConversationSubmissionResolution(
	conversation work.CodexConversation,
	submission watcher.InputAdmission,
	resolvedAt time.Time,
) (watcher.InputAdmissionResolution, watcher.ProviderActivityObservation, bool) {
	if !conversation.Available || conversation.Activity == nil ||
		strings.TrimSpace(conversation.Source) == "" || strings.TrimSpace(conversation.SessionID) == "" ||
		strings.TrimSpace(conversation.Path) == "" {
		return watcher.InputAdmissionResolution{}, watcher.ProviderActivityObservation{}, false
	}
	wantDigest := strings.TrimSpace(submission.PayloadSHA256)
	userEvent := submittedRow(conversation, submission)
	if userEvent == nil {
		return watcher.InputAdmissionResolution{}, watcher.ProviderActivityObservation{}, false
	}
	activity := activityOfRow(conversation, userEvent)
	if activity == nil {
		return watcher.InputAdmissionResolution{}, watcher.ProviderActivityObservation{}, false
	}
	activityID := strings.TrimSpace(activity.ID)
	activityStartedAt, activityOK := parseBoundHostAdmissionTime(activity.StartedAt)
	if activityID == "" || !activityOK || activityStartedAt.IsZero() {
		return watcher.InputAdmissionResolution{}, watcher.ProviderActivityObservation{}, false
	}
	userAt, userOK := parseBoundHostAdmissionTime(userEvent.Timestamp)
	if !userOK {
		// Grok chat_history user rows have no timestamps. The enclosing
		// provider Activity clock is the native admission time.
		userAt = activityStartedAt
	}
	if userAt.Before(submission.AcceptedAt.UTC()) {
		return watcher.InputAdmissionResolution{}, watcher.ProviderActivityObservation{}, false
	}
	switch activity.Status {
	case work.ProviderActivityRunning, work.ProviderActivityCompleted, work.ProviderActivityFailed,
		work.ProviderActivityInterrupted, work.ProviderActivityCancelled:
	default:
		return watcher.InputAdmissionResolution{}, watcher.ProviderActivityObservation{}, false
	}
	settledAt := time.Time{}
	if strings.TrimSpace(activity.SettledAt) != "" {
		var settledOK bool
		settledAt, settledOK = parseBoundHostAdmissionTime(activity.SettledAt)
		if !settledOK || settledAt.Before(userAt) {
			return watcher.InputAdmissionResolution{}, watcher.ProviderActivityObservation{}, false
		}
	}
	if resolvedAt.Before(userAt) {
		resolvedAt = userAt
	}
	stream := strings.Join([]string{
		strings.TrimSpace(conversation.Source),
		strings.TrimSpace(conversation.SessionID),
		strings.TrimSpace(conversation.Path),
	}, "\x00")
	observation := watcher.ProviderActivityObservation{
		ID: activityID, Status: string(activity.Status),
		StartedAt: activityStartedAt, SettledAt: settledAt,
		Structured:      true,
		AdmissionStream: stream, AdmissionID: strings.TrimSpace(userEvent.ID),
		AdmissionCursor: uint64(userEvent.Seq), AdmissionAt: userAt,
		InputSHA256: wantDigest,
	}
	return watcher.InputAdmissionResolution{
		SessionID: submission.SessionID, ProposedTurnID: submission.ProposedTurnID,
		Receipt: submission.Receipt, PayloadSHA256: submission.PayloadSHA256,
		ActivityID: activityID,
		Admission: watcher.TurnAdmission{
			Stream: stream, ID: strings.TrimSpace(userEvent.ID), Cursor: uint64(userEvent.Seq),
			SHA256: wantDigest, At: userAt,
		},
		ResolvedAt: resolvedAt.UTC(),
	}, observation, true
}

// submittedRow is the user row that carries exactly the submitted bytes, which
// name their own handling, so no other row does; nil when conversation has none
// written since the submission.
func submittedRow(conversation work.CodexConversation, submission watcher.InputAdmission) *work.CodexConversationEvent {
	for index := len(conversation.Events) - 1; index >= 0; index-- {
		event := &conversation.Events[index]
		if event.Kind != "user_message" || strings.TrimSpace(event.ID) == "" || event.Seq <= 0 || work.IsPrivateHostPrompt(event.Body) {
			continue
		}
		if at, ok := parseBoundHostAdmissionTime(event.Timestamp); ok && at.Before(submission.AcceptedAt.UTC()) {
			continue
		}
		if eventMatchesPendingPayloadDigest(*event, submission.PayloadSHA256) {
			return event
		}
	}
	return nil
}

// activityOfRow is the Activity a row belongs to: the first that had not settled
// when it was written. A provider that keeps no earlier ones answers for the
// current one only: nil when that began after the row and another message came
// between, since it may be the other's.
func activityOfRow(conversation work.CodexConversation, row *work.CodexConversationEvent) *work.ProviderActivity {
	at, dated := parseBoundHostAdmissionTime(row.Timestamp)
	if !dated {
		return conversation.Activity
	}
	turns := conversation.Turns
	if len(turns) == 0 {
		turns = conversation.ProviderActivities
	}
	for index := range turns {
		if settledAt, settled := parseBoundHostAdmissionTime(turns[index].SettledAt); !settled || !settledAt.Before(at) {
			return &turns[index]
		}
	}
	if startedAt, ok := parseBoundHostAdmissionTime(conversation.Activity.StartedAt); ok && startedAt.After(at) {
		for _, event := range conversation.Events {
			if event.Kind == "user_message" && event.Seq > row.Seq {
				return nil
			}
		}
	}
	return conversation.Activity
}

// hostConversationSince is the Host's bound conversation as far as it settles
// whether and in which turn the Host took the submission. What Chat shows does
// when it holds the row in the current turn, or no row and every event since;
// otherwise a Claude transcript is read back to the submission.
func (s *Service) hostConversationSince(submission watcher.InputAdmission) (work.CodexConversation, error) {
	conversation, err := s.HostBoundProviderConversation()
	if err != nil || !conversation.Available || len(conversation.Events) == 0 {
		return conversation, err
	}
	if row := submittedRow(conversation, submission); row != nil {
		at, dated := parseBoundHostAdmissionTime(row.Timestamp)
		if !dated || conversation.Activity == nil {
			return conversation, nil
		}
		if startedAt, ok := parseBoundHostAdmissionTime(conversation.Activity.StartedAt); !ok || !startedAt.After(at) {
			return conversation, nil
		}
	} else {
		first := conversation.Events[0]
		at, dated := parseBoundHostAdmissionTime(first.Timestamp)
		if !dated || !at.After(submission.AcceptedAt) || first.Seq <= s.submissionAbsentTo[submission.ProposedTurnID] {
			return conversation, nil
		}
	}
	identity, err := s.hostBoundProviderTranscriptIdentity()
	if err != nil || identity.Provider != work.WorkerProviderClaude {
		return conversation, err
	}
	return work.LoadClaudeHostConversationSince(identity, submission.AcceptedAt)
}

// noteSubmissionAbsent remembers how far the transcript was read without the
// submission in it, so a lease that stays held does not read it all each pass.
func (s *Service) noteSubmissionAbsent(providerTurnID string, conversation work.CodexConversation) {
	if len(conversation.Events) == 0 {
		return
	}
	if s.submissionAbsentTo == nil {
		s.submissionAbsentTo = map[string]int{}
	}
	s.submissionAbsentTo[providerTurnID] = conversation.Events[len(conversation.Events)-1].Seq
}

func eventMatchesPendingPayloadDigest(event work.CodexConversationEvent, wantDigest string) bool {
	wantDigest = strings.TrimSpace(wantDigest)
	if wantDigest == "" {
		return false
	}
	if strings.TrimSpace(event.AdmissionSHA256) == wantDigest ||
		strings.TrimSpace(event.AdmissionUnwrappedSHA256) == wantDigest {
		return true
	}
	// Claude has exact native byte evidence; display normalization cannot
	// override a mismatch (including malformed paste envelopes).
	if event.Source == "claude_code_transcript" && event.AdmissionSHA256 != "" {
		return false
	}
	body := strings.TrimSpace(event.Body)
	if body == "" {
		return false
	}
	if AdmissionDigest(body) == wantDigest {
		return true
	}
	if parsed, ok := work.ParseCanonicalDirectWorkEventInput(body); ok {
		return AdmissionDigest(work.FormatDirectWorkEventInput(parsed)) == wantDigest
	}
	return false
}

func parseBoundHostAdmissionTime(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC(), true
		}
	}
	return time.Time{}, false
}

// hostForegroundTerminalEvidence resolves strong exact terminal evidence for
// the foreground turn's bound provider activity. The current observation
// counts when it names the bound activity with a terminal status; otherwise
// the bounded terminal history from the same durable source is consulted (a
// reusable provider session may have advanced to a newer activity).
func hostForegroundTerminalEvidence(observation watcher.ProviderActivityObservation, boundActivityID string) (string, bool) {
	observedID := strings.TrimSpace(observation.ID)
	status := strings.TrimSpace(observation.Status)
	if observedID == boundActivityID && providerStatusTerminal(status) {
		return observedID, true
	}
	for index := len(observation.TerminalActivities) - 1; index >= 0; index-- {
		terminal := observation.TerminalActivities[index]
		if strings.TrimSpace(terminal.ID) == boundActivityID && providerStatusTerminal(strings.TrimSpace(terminal.Status)) {
			return boundActivityID, true
		}
	}
	return "", false
}

func providerStatusRunning(status string) bool {
	return strings.TrimSpace(status) == "running"
}

func providerStatusTerminal(status string) bool {
	switch strings.TrimSpace(status) {
	case "completed", "failed", "interrupted", "cancelled":
		return true
	default:
		return false
	}
}

func (s *Service) deliverClaimedReviewLocked(action WorkReviewAction) (bool, error) {
	hostID := strings.TrimSpace(action.DeliveryHostSessionID)
	item, err := s.store.Work(action.WorkID)
	if err != nil {
		return false, s.failReviewDelivery(action, err)
	}
	payload, err := marshalDirectWorkEventInput(action, item)
	if err != nil {
		return false, s.failReviewDelivery(action, err)
	}
	acceptedAt := s.now().UTC()
	if action.ClaimedAt != nil {
		acceptedAt = action.ClaimedAt.UTC()
	}
	result, sendErr := s.watcher.SubmitBrainHostInput(
		hostID, payload, action.HandlingID, action.WorkID, action.ProviderTurnID, acceptedAt,
	)
	if sendErr != nil {
		if result.Outcome == watcher.InputNotSubmitted {
			return false, s.failReviewDelivery(action, sendErr)
		}
		if result.Outcome == watcher.InputAmbiguous {
			if recovered, _, recoveryErr := s.recoverAmbiguousReviewLocked(action); recoveryErr == nil && recovered {
				return true, nil
			}
		}
		return false, sendErr
	}
	if result.Outcome == watcher.InputNotSubmitted {
		return false, s.failReviewDelivery(action, fmt.Errorf("Session Input did not submit the review"))
	}
	if result.Outcome != watcher.InputAccepted {
		if result.Outcome == watcher.InputAmbiguous {
			if recovered, _, recoveryErr := s.recoverAmbiguousReviewLocked(action); recoveryErr == nil && recovered {
				return true, nil
			}
		}
		return false, fmt.Errorf("Work review %s Session Input returned non-accepted outcome %q", action.WorkID, result.Outcome)
	}
	if result.TurnID != action.ProviderTurnID {
		return false, fmt.Errorf("Work review %s admitted provider Turn %q, want %q", action.WorkID, result.TurnID, action.ProviderTurnID)
	}
	if _, found, err := s.store.TurnByID(hostID, result.TurnID); err != nil {
		return false, fmt.Errorf("read accepted Host provider Turn %s: %w", result.TurnID, err)
	} else if !found {
		return false, fmt.Errorf("accepted Host provider Turn %s lacks canonical prepare/resolve evidence", result.TurnID)
	}
	if _, _, err := s.store.ConsumeReviewDelivery(
		action.WorkID, action.HandlingID, action.ProviderTurnID,
	); err != nil {
		return false, fmt.Errorf("consume accepted Work review %s: %w", action.WorkID, err)
	}
	return true, nil
}

func (s *Service) failReviewDelivery(action WorkReviewAction, cause error) error {
	if err := s.store.FailReviewDelivery(action, cause); err != nil {
		return fmt.Errorf("record Work review %s delivery failure (%v): %w", action.WorkID, cause, err)
	}
	return cause
}

// NoteUserSteering recognizes the Host agent and enters the lane for
// reconciliation. It never sets process-local scheduling state: the durable
// user-steering gate is the pending Brain input admission persisted by
// PrepareHostUserInput before provider mutation. Reconciling here first means
// an internal Event admitted at the serialized input boundary is delivered before this
// message can overtake it.
//
// A background lane error (review delivery failure, liveness probe error) is
// never authority over a foreground user send: the failed background work
// keeps its own durable quarantine while the send proceeds through the
// per-Session input owner and the admission gates below.
func (s *Service) NoteUserSteering(workerID string) (bool, error) {
	if s == nil || s.store == nil {
		return false, nil
	}
	host, err := s.store.HostSession()
	if err != nil || strings.TrimSpace(host.ID) == "" || strings.TrimSpace(host.ID) != strings.TrimSpace(workerID) {
		return false, err
	}
	s.dispatchMu.Lock()
	_, reconcileErr := s.reconcileHostLaneLocked()
	s.dispatchMu.Unlock()
	if reconcileErr != nil {
		logger.Warn("user steering lane reconciliation failed; the foreground send proceeds", applog.Err(reconcileErr))
	}
	return true, nil
}

// CancelUserSteering is an idempotent lane trigger used when a prepared user
// input was proved not submitted. Nothing process-local is cleared: the
// pending admission is removed by AbortHostUserInput, and this method merely
// re-runs reconciliation at the freed boundary.
func (s *Service) CancelUserSteering(workerID string) {
	if s == nil || s.store == nil {
		return
	}
	host, err := s.store.HostSession()
	if err != nil || strings.TrimSpace(host.ID) != strings.TrimSpace(workerID) {
		return
	}
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	_, _ = s.reconcileHostLaneLocked()
}

// Answering reports that Brain can be asked something now: it is on, its
// host Session is listed and has not failed, and nothing is known to keep it
// from answering. It reads what was last found out and changes nothing.
func (s *Service) Answering() bool {
	if s == nil || s.store == nil || HostExecutorOverride() == HostExecutorNone {
		return false
	}
	id := s.CurrentHostSessionID()
	if id == "" {
		return false
	}
	if s.watcher != nil {
		host := s.watcher.GetWorker(id)
		if host == nil || host.State == classifier.StateFailed {
			return false
		}
	}
	s.hostProblemMu.Lock()
	defer s.hostProblemMu.Unlock()
	return s.hostProblemKey == ""
}

// CurrentHostSessionID returns the recorded Brain host Session id, or empty
// when unset/unavailable. Used by the server to bound Hidden-host snapshot
// refreshes to the current Host only.
func (s *Service) CurrentHostSessionID() string {
	if s == nil || s.store == nil {
		return ""
	}
	host, err := s.store.HostSession()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(host.ID)
}

// ObserveHostSessionEvent treats every current Hidden Host watcher change as
// a lane trigger. Persistent provider Sessions do not necessarily change
// process-level Agent state between turns, but their ordinary output/metadata
// changes still provide the boundary at which the reducer can probe exact
// provider evidence. The watcher Event is never completion authority itself.
//
// Exact terminal state changes additionally close a matching in-flight review
// handling. Missing disposition never replays the delivered input: the ended
// handling remains visible for explicit recovery while the lane resumes.
func (s *Service) ObserveHostSessionEvent(event watcher.SessionEvent) (bool, error) {
	if s == nil || s.store == nil || event.Worker == nil || !event.Worker.Hidden {
		return false, nil
	}
	workerID := firstNonEmpty(strings.TrimSpace(event.Worker.ID), strings.TrimSpace(event.WorkerID))
	handlingEnded := false
	stateChanged := event.Type == "worker_state_change" && strings.TrimSpace(event.TurnID) != "" &&
		strings.TrimSpace(event.OldState) != strings.TrimSpace(event.NewState)
	if stateChanged {
		state := classifier.WorkerState(strings.TrimSpace(event.NewState))
		terminal := state == classifier.StateDone || state == classifier.StateUnknown || state == classifier.StateFailed
		if terminal {
			handlings, _, err := s.store.LiveReviewHandlings(2)
			if err != nil {
				return false, err
			}
			for _, handling := range handlings {
				if handling.DeliveryHostSessionID == workerID &&
					handling.ProviderTurnID == strings.TrimSpace(event.TurnID) {
					// The projected pane state is a trigger, not proof: it reads
					// "unknown" while the exact Turn is still running (admission
					// and poll projection race), which ended every handling a few
					// seconds after delivery. Only the ledger Turn ends it.
					ended, endedErr := s.store.HostTurnEnded(handling.DeliveryHostSessionID, handling.ProviderTurnID)
					if endedErr != nil {
						return false, endedErr
					}
					if !ended {
						break
					}
					handlingEnded, err = s.endHostHandling(
						handling.WorkID, handling.HandlingID, handling.ProviderTurnID, handling.DeliveryHostSessionID,
					)
					if err != nil {
						return false, err
					}
					break
				}
			}
		}
	}
	// Host terminal boundary: this event is a trigger only. The reducer
	// probes the exact foreground turn and closes it exclusively on strong
	// exact terminal evidence; ambient Agent state can never clear the
	// durable turn or fabricate a boundary.
	if host, hostErr := s.store.HostSession(); hostErr == nil && strings.TrimSpace(host.ID) == workerID {
		activationErr := s.ensureHostActivation(workerID, event.Worker.Command, s.hostExecutor(), false, false)
		s.dispatchMu.Lock()
		defer s.dispatchMu.Unlock()
		woke, reconcileErr := s.reconcileHostLaneLocked()
		return handlingEnded || woke, errors.Join(activationErr, reconcileErr)
	}
	if handlingEnded {
		return s.ReconcileHostLane()
	}
	return false, nil
}

// ReconcileDelegatedSessions handles first-inventory missing owners, expired
// delegated leases, and interrupted Event delivery. Healthy leases and
// unleased idle panes remain waiting; no Event means no Brain turn.
func (s *Service) ReconcileDelegatedSessions(workers []*classifier.Worker) {
	if s == nil || s.store == nil {
		return
	}
	s.reconcileMu.Lock()
	defer s.reconcileMu.Unlock()
	byID := make(map[string]*classifier.Worker, len(workers))
	for _, worker := range workers {
		if worker != nil {
			byID[worker.ID] = worker
		}
	}
	if _, err := s.store.ReleaseUnsentPreparedAdmissions(s.bootedAt()); err != nil {
		passChanges.Err(logger, slog.LevelWarn, "unsent admissions", "unsent prepared admission release failed", err)
	}
	if s.watcher != nil {
		if _, err := s.store.ReconcileAbsentPreparedAdmissions("", s.watcher.ResolveDelegatedAbsence); err != nil {
			passChanges.Err(logger, slog.LevelWarn, "prepared admissions", "prepared admission reconciliation failed", err)
		}
	}
	items, err := s.store.ListWork()
	if err != nil {
		passChanges.Err(logger, slog.LevelWarn, "work list", "Work reconciliation list failed", err)
		return
	}
	now := s.nowUTC()
	for _, item := range items {
		if item.Status == WorkDone || item.Status == WorkCancelled || strings.TrimSpace(item.AttemptSessionID) == "" {
			continue
		}
		worker := byID[item.AttemptSessionID]
		turn, hasTurn, turnErr := s.store.Turn(item.AttemptSessionID)
		if turnErr != nil {
			passChanges.Err(logger, slog.LevelWarn, "turn read "+item.AttemptSessionID, "Session canonical turn read failed", turnErr, applog.Session(item.AttemptSessionID))
			continue
		}
		if worker != nil && item.AttemptDelegated {
			s.recordWorkWorker(item.ID, worker)
			s.recordWorkTranscript(item, worker, turn.TurnID, false)
		}
		if worker == nil {
			// Inventory is a discovery snapshot, not proof of process death. A
			// restarted watcher may not have rediscovered an owned Session yet,
			// and the session host may itself be momentarily unreadable.
			// Only a reachable server that definitively no longer owns the
			// target proves end-of-identity.
			if s.watcher == nil {
				continue
			}
			gone, absenceErr := s.watcher.ResolveDelegatedAbsence(item.AttemptSessionID)
			if absenceErr != nil || !gone {
				continue
			}
			if !item.AttemptDelegated && !hasTurn {
				// A bare non-delegated relationship is not a Mewla-managed Session
				// authority. It is excluded from CurrentWork projection, but this
				// inventory pass does not mutate foreign lifecycle state.
				continue
			}
			if hasTurn && !watcher.TurnImmutable(turn.Status) {
				// Preserve outcome uncertainty as an append-only Turn fact before
				// retiring the stale Work relationship. Absence never fabricates
				// done/failed and never replays pending Session input.
				_, _, _ = s.store.ApplyTurnFact(watcher.TurnFact{
					SessionID:   item.AttemptSessionID,
					TurnID:      turn.TurnID,
					Class:       watcher.EvidenceLiveness,
					Kind:        "uncertain",
					ProcessDead: true,
					SourceID:    "liveness\x00" + turn.ProcessIdentity + "\x00process-dead",
					At:          now,
					Summary:     "Delegated Session is absent after restart; outcome is unknown",
					DetailsJSON: s.absentLeftBehind(item.AttemptSessionID, turn),
				})
			}
			_, changed, reconcileErr := s.store.ReconcileAbsentWorkAttempt(item.ID, item.AttemptSessionID)
			if reconcileErr != nil {
				passChanges.Err(logger, slog.LevelWarn, "absent owner "+item.ID, "absent Work owner reconciliation failed", reconcileErr, applog.Work(item.ID))
			} else if changed {
				// Owner absence is an actionable Work Event producer. Drive the
				// canonical lane immediately after its atomic ledger write.
				if _, dispatchErr := s.ReconcileHostLane(); dispatchErr != nil {
					passChanges.Err(logger, slog.LevelWarn, "absent dispatch "+item.ID, "absent Work owner dispatch failed", dispatchErr, applog.Work(item.ID))
				}
			}
			continue
		}
		if !hasTurn {
			// A present markerless Session still has no canonical lifecycle;
			// raw classifier state cannot fabricate a Turn fact.
			continue
		}
		// Canonical-turn path: the ledger owns Work + Events. Immutable
		// terminal turns (Done/Failed) are final; Unknown is still probed
		// for a later bound Provider terminal. Only the lease-expiry stale
		// wake and the restart-absent recovery are re-derived here, both
		// from the current ledger record.
		if watcher.TurnImmutable(turn.Status) {
			continue
		}
		// session.stale reads the current turn's OWN expected-next-check
		// time only: the agent's lease fields are a cross-turn projection
		// and cannot stale a newer turn (the false-stale incident). A dead
		// pane is owned by watcher liveness (end-of-identity Unknown),
		// never by the clock.
		if now.Before(turn.LeaseDeadline.UTC()) {
			continue
		}
		if !worker.PaneAlive && worker.ProcessID <= 0 {
			continue
		}
		// Progress lease time and live execution ownership are orthogonal. An
		// exact provider-native running Activity keeps this Turn/Work owned even
		// when the Agent missed its expected progress check; stale Attention must
		// not make a demonstrably live Session uncontrollable.
		var probed watcher.ProviderActivityObservation
		probedOK := false
		if s.watcher != nil {
			observation, found, probeErr := s.watcher.ProbeProviderEvidence(item.AttemptSessionID)
			probed, probedOK = observation, probeErr == nil && found
			if probeErr == nil && found {
				switch strings.TrimSpace(observation.Status) {
				case "running":
					snapshot, _, applyErr := s.store.ApplyTurnFact(watcher.TurnFact{
						SessionID: item.AttemptSessionID, TurnID: turn.TurnID,
						Class: watcher.EvidenceProvider, Kind: "running",
						SourceID: watcher.ProviderFactSourceID(item.AttemptSessionID, observation),
						Cursor:   observation.AdmissionCursor, Admission: watcher.AdmissionFromObservation(observation),
						ActivityID: strings.TrimSpace(observation.ID), StartedAt: observation.StartedAt,
						At: now, Summary: "Delegated turn running",
					})
					if applyErr == nil && providerObservationOwnsTurn(snapshot, observation) &&
						observation.Lively(now, lifecycle.LeaseGrace) {
						if _, _, ownerErr := s.store.ReassertLiveTurnOwnership(item.ID, item.AttemptSessionID, turn.TurnID); ownerErr != nil {
							passChanges.Err(logger, slog.LevelWarn, "live owner "+item.ID, "live Work ownership repair failed", ownerErr, applog.Work(item.ID))
						}
						continue
					}
				case "completed":
					snapshot, _, applyErr := s.store.ApplyTurnFact(s.providerTerminalFact(item.AttemptSessionID, turn.TurnID, observation, "done"))
					if applyErr == nil && watcher.TurnTerminal(snapshot.Status) {
						continue
					}
				case "failed", "interrupted", "cancelled":
					snapshot, _, applyErr := s.store.ApplyTurnFact(s.providerTerminalFact(item.AttemptSessionID, turn.TurnID, observation, "failed"))
					if applyErr == nil && watcher.TurnTerminal(snapshot.Status) {
						continue
					}
				}
			}
		}
		// A turn the provider's own error record ended (a model call refused or
		// cut off: an overloaded upstream, a dropped stream, this daemon's model
		// relay away while it was down) belongs to turn recovery
		// (watcher/turn_recovery.go), which continues it once the provider
		// answers or tells Brain itself. Its check-in running out meanwhile is
		// no loss: a daemon back after hours down finds every such lease run
		// out, and releasing them first left Works in needs_input (12-01).
		if probedOK && probed.Error != nil && item.AttemptDelegated && turn.SignalProtocol &&
			watcher.ClassifyProviderError(*probed.Error) != watcher.ProviderErrorPersistent {
			if _, _, ownerErr := s.store.reassertTurnOwnership(item.ID, item.AttemptSessionID, turn.TurnID,
				"its provider turn was cut off by a provider error; it is continued automatically"); ownerErr != nil {
				passChanges.Err(logger, slog.LevelWarn, "provider-error owner "+item.ID, "provider-error Work ownership renewal failed", ownerErr, applog.Work(item.ID))
			}
			continue
		}
		// A Worker that ended its provider turn on purpose while its own
		// background shell, agent or monitor runs will be woken by that work and
		// cannot check in meanwhile: its Work is waiting, not lost. Only a
		// delegated signal turn the Worker owns qualifies, and only its own pane
		// is evidence; when the background work is gone the lease runs out as
		// usual.
		if waiter, ok := s.watcher.(backgroundWaitWatcher); ok && item.AttemptDelegated && turn.SignalProtocol &&
			waiter.WorkerWaitingOnBackgroundWork(item.AttemptSessionID) {
			if _, _, ownerErr := s.store.reassertTurnOwnership(item.ID, item.AttemptSessionID, turn.TurnID,
				"Worker is waiting on its own background work"); ownerErr != nil {
				passChanges.Err(logger, slog.LevelWarn, "waiting owner "+item.ID, "waiting Work ownership renewal failed", ownerErr, applog.Work(item.ID))
			}
			// Kept is not silent: once its turn ended and its own check-in
			// ran out, Brain hears it (worker_idle_notice.go).
			if probedOK {
				s.noteIdleBehindBackgroundWork(item, turn, probed, now)
			}
			continue
		}
		// The Session's own screen showing its agent at work (Claude's spinner
		// with the turn's running time, the interrupt hint) keeps the turn even
		// when the provider's record cannot be tied to it: a prompt queued into
		// a running turn and a daemon that restarted mid-turn leave it so.
		if screen, ok := s.watcher.(workingScreenWatcher); ok && item.AttemptDelegated && turn.SignalProtocol &&
			!worker.Hidden && screen.WorkerShowsAgentWorking(item.AttemptSessionID) {
			if _, _, ownerErr := s.store.reassertTurnOwnership(item.ID, item.AttemptSessionID, turn.TurnID,
				"the Session's screen shows its agent working"); ownerErr != nil {
				passChanges.Err(logger, slog.LevelWarn, "working owner "+item.ID, "working Work ownership renewal failed", ownerErr, applog.Work(item.ID))
			}
			continue
		}
		// Nothing shows the Worker at work. Just before the lifecycle sweep
		// below releases the turn as lost, what was looked at goes with it.
		// (The turn's lease is its lifecycle Attempt's: see Store.Turn.)
		if !now.Before(turn.LeaseDeadline.Add(lifecycle.LostGrace)) {
			s.recordSilence(item, turn, turn.LeaseDeadline, probed, probedOK)
		}
	}
	// Lease expiry, claim expiry, and durable due retries run once for the
	// entire Work inventory. Sweeps only record lifecycle facts; they never
	// create Sessions or infer a next delegated task.
	if sweepErr := s.store.SweepLifecycle(); sweepErr != nil {
		passChanges.Err(logger, slog.LevelWarn, "supervisor sweep", "Work supervisor sweep failed", sweepErr)
	}
	// A Session can go idle long after its Work closed (its Worker kept going,
	// or stopped without a report): no Work change follows, so each pass
	// looks for closed Work whose Session is left.
	if err := s.reconcileCompletedSessionsPeriodic(); err != nil {
		passChanges.Err(logger, slog.LevelWarn, "completed session cleanup", "completed Session cleanup failed", err)
	} else if passChanges.Cleared("completed session cleanup") {
		logger.Info("completed Session cleanup recovered")
	}
	_, _ = s.ReconcileHostLane()
}

// workingScreenWatcher is the optional watcher capability the sweep uses to
// see a Worker at work on its own screen.
type workingScreenWatcher interface {
	WorkerShowsAgentWorking(sessionID string) bool
}

// recordSilence writes, once per turn, what the sweep saw when a Worker's turn
// is about to be released as lost: the provider's own record, its screen and
// its background work. The loss Brain is shown carries this summary.
func (s *Service) recordSilence(item Work, turn watcher.TurnSnapshot, deadline time.Time, provider watcher.ProviderActivityObservation, read bool) {
	record := "its provider's record could not be read"
	if read {
		status := firstNonEmpty(strings.TrimSpace(provider.Status), "no turn")
		record = "its provider's record says " + status
		if !provider.ProgressAt.IsZero() {
			record += ", last active at " + provider.ProgressAt.UTC().Format("15:04 UTC")
		}
	}
	summary := "No sign of work since its check-in ran out at " + deadline.UTC().Format("15:04 UTC") + ": " + record +
		", its screen does not show the agent working, and no background shell, agent or monitor runs. The turn is released as lost; look at the Session before replanning."
	details, err := json.Marshal(turnStallDetails{SessionID: item.AttemptSessionID, TurnID: turn.TurnID, Reason: "silent"})
	if err != nil {
		return
	}
	if _, err := s.store.appendWorkAuditEvent(WorkEvent{
		WorkID: item.ID, Kind: workEventKindStalled,
		DedupeKey:  "session:" + item.AttemptSessionID + ":turn:" + turn.TurnID + ":" + workEventKindStalled,
		PayloadRef: turn.TurnID, SourceName: item.AttemptSessionID,
		Summary: summary, DetailsJSON: string(details), CreatedAt: s.nowUTC(),
	}); err != nil {
		passChanges.Err(logger, slog.LevelWarn, "loss evidence "+item.ID, "loss evidence not recorded", err, applog.Work(item.ID))
	}
}

// backgroundWaitWatcher is the optional watcher capability the sweep uses to
// tell a Worker waiting on its own background work from a stopped one.
type backgroundWaitWatcher interface {
	WorkerWaitingOnBackgroundWork(sessionID string) bool
}

func providerObservationOwnsTurn(turn watcher.TurnSnapshot, observation watcher.ProviderActivityObservation) bool {
	activityID := strings.TrimSpace(observation.ID)
	if strings.TrimSpace(turn.ActivityID) != "" && activityID == strings.TrimSpace(turn.ActivityID) {
		return true
	}
	admission := watcher.AdmissionFromObservation(observation)
	if turn.HasAdmission && !admission.Empty() && admission.Stream == turn.Admission.Stream &&
		admission.ID != "" && admission.Cursor >= turn.Admission.Cursor &&
		(strings.TrimSpace(turn.Admission.SHA256) == "" || turn.Admission.SHA256 == admission.SHA256) {
		return true
	}
	// The provider's latest input is this turn's own prompt (its digest): it
	// was queued into a turn already running, so no activity of its own starts
	// for it, and a restart may have left the turn's records named another way.
	if digest := strings.TrimSpace(firstNonEmpty(turn.PayloadSHA256, turn.Admission.SHA256)); digest != "" &&
		(strings.TrimSpace(observation.InputUnwrappedSHA256) == digest || strings.TrimSpace(observation.InputSHA256) == digest) {
		return true
	}
	return !turn.HasAdmission && strings.TrimSpace(turn.ActivityID) == "" && activityID != "" &&
		!observation.StartedAt.IsZero() && !observation.StartedAt.Before(turn.AcceptedAt)
}

func (s *Service) SubscribeWork() (int, <-chan WorkChange) {
	if s == nil || s.store == nil {
		ch := make(chan WorkChange)
		close(ch)
		return 0, ch
	}
	return s.store.SubscribeWork()
}

func (s *Service) UnsubscribeWork(id int) {
	if s != nil && s.store != nil {
		s.store.UnsubscribeWork(id)
	}
}

// Work reads one Work.
func (s *Service) Work(workID string) (Work, error) {
	if s == nil || s.store == nil {
		return Work{}, fmt.Errorf("brain service is not configured")
	}
	return s.store.Work(workID)
}

// WorkDetail is one Work's detail, current or closed, with its Workers'
// live state from the current Session inventory.
func (s *Service) WorkDetail(workID string) (WorkDetail, error) {
	if s == nil || s.store == nil {
		return WorkDetail{}, fmt.Errorf("brain service is not configured")
	}
	hostID, err := s.store.HostSessionID()
	if err != nil {
		return WorkDetail{}, err
	}
	detail, err := s.store.WorkDetail(workID, s.workerRefs(hostID))
	if err != nil {
		return WorkDetail{}, err
	}
	item, err := s.store.Work(detail.ID)
	if err != nil {
		return WorkDetail{}, err
	}
	events, err := s.store.ListWorkEvents(detail.ID)
	if err != nil {
		return WorkDetail{}, err
	}
	for index := len(events) - 1; index >= 0; index-- {
		event := events[index]
		if !isProjectedWorkResultEvent(event.Kind) {
			continue
		}
		sessionID := strings.TrimSpace(strings.TrimPrefix(event.PayloadRef, "session:"))
		if sessionID == strings.TrimSpace(event.PayloadRef) {
			sessionID = ""
		}
		cwd, remote := s.workWorkerCwd(item.ID, sessionID)
		if actions := s.workResultActions(workResultSource{
			sessionID: sessionID, summary: event.Summary, details: event.DetailsJSON,
			contextRef: item.ContextRef, current: true, cwd: cwd, remote: remote,
		}); len(actions) > 0 {
			detail.ResultActions = actions
		}
		break
	}
	detail.Thread, detail.ThreadEarlier, detail.Deliverables = s.workThread(detail.ID)
	return detail, nil
}

// workThread is a Work's thread and deliverables. A read that fails leaves
// the page without them, never without the Work.
func (s *Service) workThread(workID string) ([]WorkThreadItem, int, []WorkDeliverable) {
	src, err := s.store.workThreadSourcesOf(workID)
	if err != nil {
		logger.Warn("could not read the Work's thread", applog.Work(workID), applog.Err(err))
		return []WorkThreadItem{}, 0, []WorkDeliverable{}
	}
	cwds := map[string]string{}
	remotes := map[string]WorkWorkerRecord{}
	repoSet := map[string]bool{}
	for _, record := range src.workers {
		if record.Computer != "" || record.ComputerID != "" {
			// A Worker on another computer: its paths are that computer's,
			// named as its files, never looked up on this one.
			remotes[record.SessionID] = record
			continue
		}
		cwds[record.SessionID] = record.Cwd
		if repo := s.workRepos.of(record.Cwd); repo != "" {
			repoSet[repo] = true
		}
	}
	var mentions []deliverableMention
	thread, earlier := buildWorkThread(src, func(itemID string, at time.Time, text, details, sessionID string, fromBrain bool) {
		texts := append([]string{text}, resultDetailStrings(details)...)
		m := deliverableMention{itemID: itemID, at: at, texts: texts, cwd: cwds[sessionID], fromBrain: fromBrain}
		if record, ok := remotes[sessionID]; ok && sessionID != "" {
			m.cwd, m.computer, m.computerName = record.Cwd, record.ComputerID, record.Computer
		}
		mentions = append(mentions, m)
	})
	if ref := strings.TrimSpace(src.work.ContextRef); ref != "" && !strings.HasPrefix(ref, "calendar:") && !strings.HasPrefix(ref, "watch:") {
		mentions = append(mentions, deliverableMention{itemID: "work:" + src.work.ID, at: src.work.CreatedAt, texts: []string{ref}})
	}
	var repos []string
	for repo := range repoSet {
		repos = append(repos, repo)
	}
	home, _ := os.UserHomeDir()
	resolver := deliverableResolver{home: home, workspace: filepath.Clean(s.store.WorkspacePath()), repoOf: s.workRepos.of, prState: s.workPRs.states}
	deliverables := resolver.resolve(mentions, repos)
	byID := map[string]int{}
	for index, item := range thread {
		byID[item.ID] = index
	}
	for _, d := range deliverables {
		if index, ok := byID[d.From]; ok {
			thread[index].Files = append(thread[index].Files, d.Key)
		}
	}
	if thread == nil {
		thread = []WorkThreadItem{}
	}
	if deliverables == nil {
		deliverables = []WorkDeliverable{}
	}
	return thread, earlier, deliverables
}

// SetWorkShown records the person's correction of how a Work reads in their
// list: its title, its project, or the Work it is shown under. It returns the
// Work as it now reads.
func (s *Service) SetWorkShown(workID string, field ShownField, value string) (Work, error) {
	if s == nil || s.store == nil {
		return Work{}, fmt.Errorf("brain service is not configured")
	}
	workID = strings.TrimSpace(workID)
	if field == ShownWith {
		if err := s.store.showWorkWith(workID, value); err != nil {
			return Work{}, err
		}
	} else if field == ShownThingName {
		things, err := s.store.Things()
		if err != nil {
			return Work{}, err
		}
		at := thingOf(things, workID)
		if at < 0 {
			return Work{}, fmt.Errorf("%w: Work %s is in none", ErrThingNotFound, workID)
		}
		if _, err := s.store.RenameThing(things[at].ID, value, true); err != nil {
			return Work{}, err
		}
	} else if _, err := s.store.SetWorkShown(workID, field, value, s.nowUTC()); err != nil {
		return Work{}, err
	}
	item, ok := s.workByID(workID)
	if !ok {
		return Work{}, ErrWorkNotFound
	}
	return item, nil
}

// MarkWorkRead records that the person read a Work's result, on any app;
// changed says whether it was unread until now. saysNews: the app says itself
// what the person saw of Brain's replies (SeenTold); for one that cannot,
// reading the result settles the Work's news.
func (s *Service) MarkWorkRead(workID string, saysNews bool) (changed bool, err error) {
	if s == nil || s.store == nil {
		return false, fmt.Errorf("brain service is not configured")
	}
	if changed, err = s.store.MarkWorkRead(workID); err != nil || saysNews {
		return changed, err
	}
	settled, err := s.store.SeenAllTold(workID)
	return changed || settled, err
}

func (s *Service) AppendWorkEvent(event WorkEvent) (WorkEvent, bool, error) {
	if s == nil || s.store == nil {
		return WorkEvent{}, false, fmt.Errorf("brain service is not configured")
	}
	recorded, created, err := s.store.AppendWorkEvent(event)
	if err != nil {
		return recorded, created, err
	}
	if created && isProjectedWorkResultEvent(recorded.Kind) {
		// One projected card per Work lineage, replaced in place from
		// canonical state: historical facts never materialize parallel cards.
		if _, _, cardErr := s.store.SyncWorkCard(recorded.WorkID, &recorded); cardErr != nil {
			logger.Warn("Work card projection failed", applog.Work(recorded.WorkID), applog.Err(cardErr))
		}
	}
	if !created || !recorded.Actionable {
		return recorded, created, nil
	}
	_, dispatchErr := s.ReconcileHostLane()
	return recorded, created, dispatchErr
}

func (s *Service) WorkspacePath() string {
	if s == nil || s.store == nil {
		return ""
	}
	return s.store.WorkspacePath()
}

func (s *Service) MaterializeProviderConversation(threadID string, conversation work.CodexConversation) error {
	if s == nil || s.store == nil {
		return nil
	}
	return s.store.MaterializeProviderConversation(threadID, conversation)
}

// AnnotateWorkResultEvents adds current lifecycle truth to immutable result
// cards. The fact label remains Status; these fields do not rewrite history.
// A message the person wrote about a Work shows as they wrote it
// (annotateWorkInputs).
func (s *Service) AnnotateWorkResultEvents(events []work.CodexConversationEvent) error {
	if s == nil || s.store == nil || len(events) == 0 {
		return nil
	}
	s.annotateWorkInputs(events)
	s.store.annotateReactions(events)
	workIDs := make([]string, 0, len(events))
	for _, event := range events {
		if event.Source == workResultConversationSource && strings.TrimSpace(event.WorkID) != "" {
			workIDs = append(workIDs, event.WorkID)
		}
	}
	lifecycles, err := s.store.WorkResultLifecycles(workIDs)
	if err != nil {
		return err
	}
	currentByWork := make(map[string]string, len(lifecycles))
	for workID, lifecycle := range lifecycles {
		currentByWork[workID] = lifecycle.CurrentEventID
	}
	s.annotateWorkResultActions(events, currentByWork)
	for index := range events {
		lifecycle, found := lifecycles[events[index].WorkID]
		if !found || events[index].Source != workResultConversationSource {
			continue
		}
		current := events[index].ID == lifecycle.CurrentEventID
		events[index].WorkResultCurrent = current
		events[index].WorkReviewState = string(WorkReviewResolved)
		events[index].WorkSessionState = string(WorkResultSessionNotRequired)
		if current {
			events[index].WorkReviewState = string(lifecycle.ReviewState)
			events[index].WorkSessionState = string(lifecycle.SessionState)
		}
	}
	return nil
}

func (s *Service) hostUserInputAdmission(workerID, receipt, displayBody, conversationScopeKey string) (BrainInputAdmission, bool, error) {
	if s == nil || s.store == nil {
		return BrainInputAdmission{}, false, nil
	}
	// Resolve native identity before freezing the no-replay intent. Transcript
	// discovery may lag Host launch; do not unnecessarily freeze a Worker ID
	// when the provider Session is already discoverable.
	if _, err := s.BindHostProviderTranscript(); err != nil {
		return BrainInputAdmission{}, false, err
	}
	host, err := s.store.HostSession()
	if err != nil {
		return BrainInputAdmission{}, false, err
	}
	if strings.TrimSpace(host.ID) == "" || strings.TrimSpace(host.ID) != strings.TrimSpace(workerID) {
		return BrainInputAdmission{}, false, nil
	}
	threadID := threadIDFromConversationScopeKey(conversationScopeKey)
	if threadID == "" {
		threadID, err = s.store.ChatThreadID()
		if err != nil {
			return BrainInputAdmission{}, false, err
		}
	}
	known, err := s.store.HasChatThread(threadID)
	if err != nil {
		return BrainInputAdmission{}, false, err
	}
	if !known {
		return BrainInputAdmission{}, false, fmt.Errorf("brain thread %q is unknown", threadID)
	}
	sessionID := strings.TrimSpace(host.ProviderSessionID)
	if sessionID == "" {
		sessionID = strings.TrimSpace(host.ID)
	}
	generation := ""
	if s.watcher != nil {
		generation, err = s.hostOwnedGeneration(strings.TrimSpace(host.ID))
		if err != nil {
			return BrainInputAdmission{}, false, err
		}
	}
	return BrainInputAdmission{
		RequestID: strings.TrimSpace(receipt), ThreadID: threadID,
		HostSessionID: strings.TrimSpace(host.ID), SessionID: sessionID,
		HostGeneration: generation,
		DisplayBody:    strings.TrimSpace(displayBody),
	}, true, nil
}

func (s *Service) hostOwnedGeneration(hostSessionID string) (string, error) {
	if s == nil || s.watcher == nil {
		return "", fmt.Errorf("Brain Host watcher is unavailable")
	}
	owned, err := s.watcher.ResolveBrainHostGeneration(hostSessionID)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(owned.Generation), nil
}

// PrepareHostUserInput persists the one exact no-replay intent before Session
// Input may mutate the provider. created=false means this request/thread was
// already pending or accepted and must not be submitted again; a durably
// NotSubmitted row (provider provably never mutated) is the same logical input
// retried and is re-armed in place by PrepareBrainInputAdmission.
func (s *Service) PrepareHostUserInput(workerID, receipt, displayBody, conversationScopeKey string) (BrainInputAdmission, bool, error) {
	return s.PrepareHostWorkInput(workerID, receipt, displayBody, conversationScopeKey, WorkInput{})
}

// WorkInput is the Work a person's message to Brain is about and the words
// they wrote: Brain receives the message framed with the Work, the person
// sees only their words (BrainInputAdmission.WorkID, PersonText).
type WorkInput struct {
	WorkID string
	// AskID is the ask the message answers from its card (AnswerAsk), instead.
	AskID string
	// AskedIn is the reply whose card it was answered on.
	AskedIn string
	// CardID and CardTitle are the feed card it is about, instead.
	CardID, CardTitle string
	Text              string
	// ReplyTo is the piece of the thread the message answers.
	ReplyTo *work.ConversationReplyTo
	// Emoji: it is an emoji on a piece of the thread (reactions.go).
	Emoji bool
}

// PrepareHostWorkInput is PrepareHostUserInput for a message about a Work.
func (s *Service) PrepareHostWorkInput(workerID, receipt, displayBody, conversationScopeKey string, about WorkInput) (BrainInputAdmission, bool, error) {
	if s == nil || s.store == nil {
		return BrainInputAdmission{}, false, nil
	}
	threadID := threadIDFromConversationScopeKey(conversationScopeKey)
	var err error
	if threadID == "" {
		threadID, err = s.store.ChatThreadID()
		if err != nil {
			return BrainInputAdmission{}, false, err
		}
	}
	retrySessionID := ""
	if existing, found, lookupErr := s.store.BrainInputAdmission(receipt, threadID); lookupErr != nil {
		return BrainInputAdmission{}, false, lookupErr
	} else if found {
		if existing.HostSessionID != strings.TrimSpace(workerID) ||
			existing.DisplayBody != strings.TrimSpace(displayBody) {
			return BrainInputAdmission{}, false, fmt.Errorf("Brain input admission identity belongs to different input")
		}
		if existing.State != BrainInputAdmissionNotSubmitted {
			// Pending/Accepted/Uncertain stay terminal for this identity.
			return existing, false, nil
		}
		// NotSubmitted is the same logical input retried after a proven
		// non-mutation: fall through so the store re-arms the exact row with
		// the caller's current host generation.
		retrySessionID = existing.SessionID
	}
	admission, hostInput, err := s.hostUserInputAdmission(workerID, receipt, displayBody, conversationScopeKey)
	if err != nil || !hostInput {
		return admission, false, err
	}
	admission.CardID, admission.CardTitle = strings.TrimSpace(about.CardID), strings.TrimSpace(about.CardTitle)
	admission.WorkID, admission.AskID, admission.PersonText = strings.TrimSpace(about.WorkID), strings.TrimSpace(about.AskID), strings.TrimSpace(about.Text)
	admission.ReplyTo, admission.Emoji = CleanReplyTo(about.ReplyTo), about.Emoji
	admission.AskedIn = about.AskedIn
	if retrySessionID != "" {
		// Native discovery can complete between a proven non-submission and
		// retry. Keep the original receipt payload identity; late echo binding
		// handles the now-known native Session without changing the intent.
		admission.SessionID = retrySessionID
	}
	// Enter the lane mutex before this message may mutate the provider:
	// reconciliation runs first (an internal Event admitted at an idle
	// boundary cannot be overtaken), then the pending admission is persisted
	// as the durable user-steering gate that blocks further lane admissions
	// while the user's input is in flight. A background lane error is logged
	// and never blocks the foreground send: the admission itself is the
	// durable gate, and the per-Session input owner serializes provider
	// mutation.
	s.dispatchMu.Lock()
	if _, reconcileErr := s.reconcileHostLaneLocked(); reconcileErr != nil {
		logger.Warn("user input lane reconciliation failed; the admission proceeds", applog.Err(reconcileErr))
	}
	prepared, created, err := s.store.PrepareBrainInputAdmission(admission)
	// In flight in the same critical section that persisted it: a lane pass
	// that takes dispatchMu next (the 10 s pass, a watcher event, the re-drive
	// after an abort) would otherwise find a pending admission with no
	// receipt yet and settle the person's message as never submitted while it
	// is on its way to the provider.
	if err == nil && created {
		s.inFlightHostInputs[hostInputAttemptKey(prepared.RequestID, prepared.ThreadID)] = struct{}{}
	}
	s.dispatchMu.Unlock()
	if s.afterHostInputPrepared != nil {
		s.afterHostInputPrepared()
	}
	return prepared, created, err
}

// AbortHostUserInput terminalizes only a pending intent after Session Input
// proves no provider mutation began, then re-drives the lane. A background
// lane error is logged, never returned: the terminalization is the authority
// the server needs to acknowledge the definite non-submission.
func (s *Service) AbortHostUserInput(requestID, threadID string) error {
	if s == nil || s.store == nil {
		return nil
	}
	s.dispatchMu.Lock()
	delete(s.inFlightHostInputs, hostInputAttemptKey(requestID, threadID))
	if err := s.store.AbortBrainInputAdmission(requestID, threadID); err != nil {
		s.dispatchMu.Unlock()
		return err
	}
	if _, err := s.reconcileHostLaneLocked(); err != nil {
		logger.Warn("post-abort lane reconciliation failed; the non-submission stands", applog.Err(err))
	}
	s.dispatchMu.Unlock()
	return nil
}

// ReleaseHostUserInputAttempt ends the live mutation critical section when the
// provider outcome is ambiguous. The reducer reads the exact durable receipt,
// records uncertain without replay, and frees unrelated lane work. A background
// lane error is logged, never returned: the ambiguous settlement is the
// authority the server needs to keep the outcome no-replay.
func (s *Service) ReleaseHostUserInputAttempt(requestID, threadID string) error {
	if s == nil || s.store == nil {
		return nil
	}
	s.dispatchMu.Lock()
	delete(s.inFlightHostInputs, hostInputAttemptKey(requestID, threadID))
	if _, _, err := s.store.SettleBrainInputAdmission(
		requestID, threadID, BrainInputAdmissionUncertain, false,
	); err != nil {
		s.dispatchMu.Unlock()
		return err
	}
	if _, err := s.reconcileHostLaneLocked(); err != nil {
		logger.Warn("post-uncertain lane reconciliation failed; the uncertain outcome stands", applog.Err(err))
	}
	s.dispatchMu.Unlock()
	return nil
}

// AdmitHostUserInput makes provider acceptance and every matching user_input
// Attention authoritative from the exact admission persisted before provider
// mutation. It never reconstructs immutable generation/Session identity from
// ambient state after acceptance. It then reserves any queued future Attention
// behind that foreground turn and attempts the independently retryable
// timeline projection.
func (s *Service) AdmitHostUserInput(prepared BrainInputAdmission) error {
	if s == nil || s.store == nil {
		return nil
	}
	s.dispatchMu.Lock()
	delete(s.inFlightHostInputs, hostInputAttemptKey(prepared.RequestID, prepared.ThreadID))
	persisted, found, err := s.store.BrainInputAdmission(prepared.RequestID, prepared.ThreadID)
	if err != nil {
		s.dispatchMu.Unlock()
		return err
	}
	if !found {
		s.dispatchMu.Unlock()
		return fmt.Errorf("Brain input admission must be prepared before provider acceptance")
	}
	if !samePreparedBrainInputAdmission(persisted, prepared) {
		s.dispatchMu.Unlock()
		return fmt.Errorf("Brain input admission identity changed after provider acceptance")
	}
	// Provider acceptance is durable before the lane runs; the accepted
	// admission creates the foreground lifecycle owner. Review admission may
	// queue behind it, while the pre-mutation pending admission remains the
	// ordering gate that prevents an internal Review from overtaking user input.
	accepted, _, _, err := s.store.AcceptBrainInputAdmission(persisted)
	if err != nil {
		s.dispatchMu.Unlock()
		return err
	}
	if personAdmission(accepted) {
		s.retryJudgesNow()
	}
	if _, dispatchErr := s.reconcileHostLaneLocked(); dispatchErr != nil {
		// Acceptance is already durable; the lane re-drive is background work
		// and must not turn a successful user send into a pending outcome.
		logger.Warn("post-accept lane reconciliation failed; the accepted input stands", applog.Err(dispatchErr))
	}
	s.dispatchMu.Unlock()
	if prepared.State != BrainInputAdmissionAccepted {
		// The same request sent again changes nothing: a newer answer may stand by now.
		s.changeAnswer(accepted)
	}
	projectionErr := s.store.ProjectBrainInputAdmission(accepted)
	return projectionErr
}

// SubmitExternalUserInput submits one channel-owned receipt through the same
// Prepare -> provider mutation -> Admit/Abort/Uncertain transaction used by
// the mobile Brain surface. The current Brain host and thread are resolved by
// their canonical owners; callers cannot select a provider transcript or
// manufacture a Session.
func (s *Service) SubmitExternalUserInput(receipt, body string) (ExternalInputDisposition, error) {
	return s.SubmitExternalUserInputInThread(receipt, body, "")
}

// SubmitWorkInput is SubmitExternalUserInput for a message about a Work: body
// is what Brain receives, about what the person's bubble shows.
func (s *Service) SubmitWorkInput(receipt, body string, about WorkInput) (ExternalInputDisposition, error) {
	return s.submitExternalUserInput(receipt, body, "", about)
}

// SubmitExternalUserInputInThread keeps staged channel attachments on the
// original canonical conversation. A changed current thread fails closed;
// explicit admission scope prevents a later switch from retargeting the input.
func (s *Service) SubmitExternalUserInputInThread(receipt, body, expectedThread string) (ExternalInputDisposition, error) {
	return s.submitExternalUserInput(receipt, body, expectedThread, WorkInput{})
}

func (s *Service) submitExternalUserInput(receipt, body, expectedThread string, about WorkInput) (ExternalInputDisposition, error) {
	receipt = strings.TrimSpace(receipt)
	body = strings.TrimSpace(body)
	if s == nil || s.store == nil || s.watcher == nil {
		return ExternalInputNotSubmitted, fmt.Errorf("brain service is not configured")
	}
	if receipt == "" || body == "" {
		return ExternalInputNotSubmitted, fmt.Errorf("external Brain input requires receipt and body")
	}
	host, err := s.store.HostSession()
	if err != nil {
		return ExternalInputNotSubmitted, err
	}
	hostID := strings.TrimSpace(host.ID)
	if hostID == "" {
		return ExternalInputNotSubmitted, fmt.Errorf("brain host is unavailable")
	}
	scope := ""
	if expectedThread != "" {
		current, err := s.store.ChatThreadID()
		if err != nil || current != expectedThread {
			return ExternalInputNotSubmitted, fmt.Errorf("original Brain conversation is no longer current")
		}
		scope = "brain-thread:" + expectedThread
	}
	steering, err := s.NoteUserSteering(hostID)
	if err != nil || !steering {
		if err != nil {
			return ExternalInputNotSubmitted, err
		}
		return ExternalInputNotSubmitted, fmt.Errorf("brain host is unavailable")
	}
	prepared, created, err := s.PrepareHostWorkInput(hostID, receipt, body, scope, about)
	if err != nil {
		s.CancelUserSteering(hostID)
		return ExternalInputNotSubmitted, err
	}
	if !created {
		s.CancelUserSteering(hostID)
		switch prepared.State {
		case BrainInputAdmissionAccepted:
			if err := s.AdmitHostUserInput(prepared); err != nil {
				return ExternalInputPending, err
			}
			return ExternalInputAccepted, nil
		case BrainInputAdmissionNotSubmitted:
			return ExternalInputNotSubmitted, nil
		case BrainInputAdmissionUncertain:
			return ExternalInputUncertain, nil
		default:
			return ExternalInputPending, nil
		}
	}

	_, sendErr := s.watcher.SendInputWithReceiptResult(hostID, body, receipt)
	if sendErr == nil {
		if err := s.AdmitHostUserInput(prepared); err != nil {
			return ExternalInputPending, err
		}
		return ExternalInputAccepted, nil
	}
	if watcher.InputOutcomeFromError(sendErr) == watcher.InputAmbiguous {
		if err := s.ReleaseHostUserInputAttempt(prepared.RequestID, prepared.ThreadID); err != nil {
			return ExternalInputPending, err
		}
		return ExternalInputUncertain, nil
	}
	if err := s.AbortHostUserInput(prepared.RequestID, prepared.ThreadID); err != nil {
		return ExternalInputPending, err
	}
	s.CancelUserSteering(hostID)
	return ExternalInputNotSubmitted, nil
}

// CurrentHostForegroundTurn exposes the canonical durable foreground identity
// to read-only presentation adapters. It grants no authority to close or alter
// the turn.
func (s *Service) CurrentHostForegroundTurn() (*HostForegroundTurn, error) {
	if s == nil || s.store == nil {
		return nil, nil
	}
	return s.store.CurrentHostForegroundTurn()
}

func hostInputAttemptKey(requestID, threadID string) string {
	return strings.TrimSpace(requestID) + "\x00" + strings.TrimSpace(threadID)
}

func threadIDFromConversationScopeKey(scopeKey string) string {
	const prefix = "brain-thread:"
	scopeKey = strings.TrimSpace(scopeKey)
	if !strings.HasPrefix(scopeKey, prefix) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(scopeKey, prefix))
}

// BindHostProviderTranscript resolves and persists the Host Executor Session's
// provider transcript identity from the live host process when needed.
func (s *Service) BindHostProviderTranscript() (work.HostTranscriptIdentity, error) {
	if s == nil || s.store == nil {
		return work.HostTranscriptIdentity{}, nil
	}
	for attempt := 0; attempt < hostTranscriptCaptureAttempts; attempt++ {
		host, err := s.store.HostSession()
		if err != nil {
			return work.HostTranscriptIdentity{}, err
		}
		provider := s.hostTranscriptProvider(host, nil)
		existing := work.HostTranscriptIdentity{
			Provider: provider, SessionID: host.ProviderSessionID,
			Path: host.TranscriptPath, DataRoot: host.ProviderDataRoot,
		}
		if work.HostTranscriptIdentityConflictsWithProvider(existing, provider) {
			// Repair only a proven cross-provider binding. A missing file or
			// incomplete write must retain the saved resume identity.
			existing = work.HostTranscriptIdentity{Provider: provider}
		}
		resolved := existing
		if host.ID != "" && s.watcher != nil {
			if worker := s.watcher.GetWorker(host.ID); worker != nil {
				// SetHostExecutor persists the desired executor before replacing
				// its process. The departing process cannot bind that new owner.
				if observed := work.InferWorkerProvider(worker.Command, worker.Name); observed != "" && observed != work.WorkerProviderCustom && observed != provider {
					return work.HostTranscriptIdentity{Provider: provider}, nil
				}
				// Read before proving: a rebind that lands while the process is
				// being asked invalidates this proof too.
				epoch, covered := s.rebinds.state(host.ID)
				// A proof stands only while it agrees with what the agent
				// announced: one made from a file the process merely had open,
				// or before the announced thread's rollout was written, is
				// re-proved now, not at the next announcement (there may be none).
				stale := provider == work.WorkerProviderCodex && work.CodexAnnouncementContradicts(*worker, existing.Codex())
				if !stale && s.hostIdentityProof.fresh(host.ID, existing, time.Now(), epoch, covered) {
					resolved = existing
				} else {
					resolved = work.ResolveHostTranscriptIdentityForWorker(*worker, existing, provider)
					if !resolved.Bound() && existing.Bound() {
						resolved = existing
					}
					if !resolved.Bound() && provider == work.WorkerProviderCodex {
						resolved = s.codexBrainTranscript(*worker)
					}
					s.hostIdentityProof.record(host.ID, resolved, time.Now(), epoch)
				}
			}
		}
		if host.ID == "" {
			return resolved, nil
		}
		applied, err := s.store.compareAndSetHostProviderTranscript(host, resolved.SessionID, resolved.Path, resolved.DataRoot)
		if err != nil {
			return work.HostTranscriptIdentity{}, err
		}
		if applied {
			return resolved, nil
		}
		// Replacement or another resolver won. Discard this result and read
		// the current Host before publishing any native identity to a stream.
	}
	return work.HostTranscriptIdentity{}, nil
}

// codexBrainTranscript names the conversation of a Codex Brain whose
// processes hold nothing that names it: a Codex TUI keeps its conversation in
// Codex's own app-server daemon. It is the conversation the Brain's command
// resumes, else the Codex thread written in the Brain workspace since the
// Brain started; the workspace is the Brain's alone.
func (s *Service) codexBrainTranscript(worker classifier.Worker) work.HostTranscriptIdentity {
	identity := work.CodexTranscriptIdentity{}
	if token, ok, err := work.ProviderResumeToken(work.WorkerProviderCodex, worker.Command); err == nil && ok {
		// The Brain runs with the daemon's HOME.
		home, _ := os.UserHomeDir()
		identity = work.ResolveCodexTranscriptIdentityForWorker(worker, work.CodexTranscriptIdentity{SessionID: token, DataRoot: home})
	} else if !worker.StartedAt.IsZero() {
		// The rollout's time has whole-second precision on some filesystems.
		identity, _ = work.CodexWorkspaceTranscript(s.brainWorkspace(), worker.StartedAt.Add(-2*time.Second))
	}
	if identity.Path == "" {
		return work.HostTranscriptIdentity{Provider: work.WorkerProviderCodex}
	}
	return work.HostTranscriptIdentity{Provider: work.WorkerProviderCodex, SessionID: identity.SessionID, Path: identity.Path, DataRoot: identity.DataRoot}
}

func (s *Service) hostTranscriptProvider(host HostSession, worker *classifier.Worker) string {
	if worker != nil {
		if provider := work.InferWorkerProvider(worker.Command, worker.Name); provider != "" {
			return provider
		}
	}
	if provider := work.InferWorkerProvider(host.ExecutorID); provider != "" && provider != work.WorkerProviderCustom {
		return provider
	}
	executor := s.hostExecutor()
	if provider := strings.TrimSpace(executor.Provider); provider != "" && provider != work.WorkerProviderCustom {
		return provider
	}
	return work.InferWorkerProvider(host.ExecutorID, executor.ID, executor.Command)
}

// HostBoundProviderConversation loads assistant/final transcript rows from the
// stable Host Executor Session identity rather than cwd matching.
func (s *Service) HostBoundProviderConversation() (work.CodexConversation, error) {
	s.conversationMu.Lock()
	defer s.conversationMu.Unlock()
	if s.hostConversationReader == nil {
		s.hostConversationReader = work.NewProviderConversationReader()
	}
	return s.hostBoundProviderConversation(s.hostConversationReader)
}

// hostBoundProviderConversation is the reader-owning form used by the daemon
// capture loop so unchanged polls reuse the parsed provider source instead of
// re-parsing the whole transcript.
func (s *Service) hostBoundProviderConversation(reader *work.ProviderConversationReader) (work.CodexConversation, error) {
	if reader == nil {
		reader = work.NewProviderConversationReader()
	}
	if s == nil || s.store == nil {
		return work.CodexConversation{Available: false, Events: []work.CodexConversationEvent{}}, nil
	}
	identity, err := s.hostBoundProviderTranscriptIdentity()
	if err != nil {
		return work.CodexConversation{}, err
	}
	if !identity.Bound() {
		return work.CodexConversation{
			Available: false,
			Reason:    "host_transcript_unbound",
			Events:    []work.CodexConversationEvent{},
		}, nil
	}
	conversation, err := reader.LoadByIdentity(identity)
	if err != nil {
		return work.CodexConversation{}, err
	}
	if identity.Provider == work.WorkerProviderAntigravity {
		// agy's own report of its turn is the Activity (see ApplyAntigravityProgress).
		if source, ok := s.watcher.(interface {
			SessionProgressStatus(id string) (string, time.Time, bool)
		}); ok {
			if host, hostErr := s.store.HostSession(); hostErr == nil && host.ID != "" {
				if state, at, reported := source.SessionProgressStatus(host.ID); reported {
					work.ApplyAntigravityProgress(&conversation, state, at)
				}
			}
		}
	}
	conversation.Events = s.suppressedHostEvents(reader, conversation)
	return conversation, nil
}

// hostSuppressMemo is the events of one parse of the bound transcript with the
// private Host turns taken out.
type hostSuppressMemo struct {
	mu     sync.Mutex
	reader *work.ProviderConversationReader
	stamp  uint64
	count  int
	out    []work.CodexConversationEvent
}

// suppressedHostEvents is hostChatEvents of the conversation's events, kept
// for as long as the reader answers with the same parse: the answer is the
// same events, and the filter is a pure function of them.
func (s *Service) suppressedHostEvents(reader *work.ProviderConversationReader, conversation work.CodexConversation) []work.CodexConversationEvent {
	stamp := reader.ConversationStamp()
	memo := &s.hostSuppressed
	memo.mu.Lock()
	defer memo.mu.Unlock()
	if stamp != 0 && memo.reader == reader && memo.stamp == stamp && memo.count == len(conversation.Events) {
		return memo.out
	}
	out := hostChatEvents(conversation.Events)
	if stamp != 0 {
		memo.reader, memo.stamp, memo.count, memo.out = reader, stamp, len(conversation.Events), out
	}
	return out
}

// hostBoundProviderTranscriptIdentity resolves the stable Host Executor
// transcript identity, persisting a newly resolved binding. It is the read
// half shared by the App overlay and the daemon capture loop; the capture loop
// pins the result as a binding and the store re-proves it under its lock.
func (s *Service) hostBoundProviderTranscriptIdentity() (work.HostTranscriptIdentity, error) {
	return s.BindHostProviderTranscript()
}

func (s *Service) ThreadTimeline(threadID string, limit int) ([]TimelineItem, error) {
	if s == nil || s.store == nil {
		return []TimelineItem{}, nil
	}
	return s.store.ThreadTimeline(threadID, limit)
}

// ThreadTimelineView is ThreadTimeline as the chat shows it, for a reader that only looks: the rows
// are shared with every other reader of the thread and must not be changed.
func (s *Service) ThreadTimelineView(threadID string, limit int) ([]TimelineItem, error) {
	if s == nil || s.store == nil {
		return []TimelineItem{}, nil
	}
	return s.store.ThreadTimelineView(threadID, limit)
}

// RouteCalendarEvent projects the existing idempotent Calendar occurrence into
// Work/Event without taking ownership of Calendar execution or result delivery.
func (s *Service) RouteCalendarEvent(event calendar.Event) (bool, error) {
	if s == nil || s.store == nil || event.Item.Kind != calendar.KindScheduledAction {
		return false, nil
	}
	run, ok := latestCalendarRun(event.Item)
	if !ok {
		return false, nil
	}
	contextRef := "calendar:" + event.Item.ID + ":" + run.ID
	sourceThreadID := strings.TrimSpace(run.SourceThreadID)
	if sourceThreadID == "" {
		sourceThreadID = strings.TrimSpace(event.Item.SourceThreadID)
	}
	candidate := Work{
		ID:               calendarWorkID(event.Item.ID, run.ID),
		Title:            firstNonEmpty(run.Title, event.Item.Title),
		Objective:        strings.TrimSpace(event.Item.ActionInstruction),
		SourceThreadID:   sourceThreadID,
		CompletionPolicy: CompletionBounded,
		NextAction:       "Wait for the scheduled action.",
		WaitFor:          "Calendar occurrence " + run.ID,
		Wake:             &WorkWake{Kind: WorkWakeCalendarResult, Ref: contextRef},
		ContextRef:       contextRef,
	}

	kind := "calendar.due"
	actionable := false
	terminal := false
	payloadRef := contextRef
	summary := ""
	update := WorkUpdate{}
	switch run.Status {
	case calendar.StatusRunning:
		// The Work waits on the occurrence's result. The launched Worker is
		// not an Attempt: Calendar owns its execution and it sends the
		// lifecycle engine no heartbeats, so admitting it would let lease
		// expiry declare a still-working Worker lost. waiting is a status a
		// producer may set; running is derived from an admitted Attempt.
		status := WorkWaiting
		wake := &WorkWake{Kind: WorkWakeCalendarResult, Ref: contextRef}
		update = WorkUpdate{Status: &status, Wake: &wake}
		if strings.TrimSpace(run.WorkerSession) != "" {
			kind = "calendar.launched"
		}
	case calendar.StatusCompleted:
		status := WorkDone
		empty := ""
		var noWake *WorkWake
		update = WorkUpdate{Status: &status, NextAction: &empty, WaitFor: &empty, Wake: &noWake}
		if run.Outcome == calendar.RunOutcomeNeedsYou {
			// The run's agent said the person has to act before it can go on.
			// Its Work stays open, asking them, until Brain or they close it:
			// the Calendar row reads Needs you only while it is (the wire's
			// calendarRunsFollowWork), and neither the closure judge nor the
			// no-owner list touches a Work with a standing question.
			status = WorkWaiting
			question := calendarNeedsYouQuestion(run, event.Item)
			wake := &WorkWake{Kind: WorkWakeUserInput, Ref: "brain-thread:" + sourceThreadID}
			update = WorkUpdate{Status: &status, NextAction: &empty, WaitFor: &empty, Wake: &wake, Question: &question}
		}
		kind = "calendar.result"
		actionable = true
		if run.Results == calendar.ResultsFeed {
			// The person reads it in their feed: nobody has to say it in the
			// chat. Given back by the feed it stands there by itself.
			actionable = false
		}
		terminal = true
		summary = calendarResultSummary(run.Result)
		if event.ScheduledResult != nil {
			payloadRef = event.ScheduledResult.ID
		}
	case calendar.StatusFailed:
		// Calendar already posts "<title> failed" with the reason to the thread,
		// so the run's Work has nothing left pending: it ends here, with the
		// failure event as its record.
		status := WorkCancelled
		empty := ""
		var noWake *WorkWake
		update = WorkUpdate{Status: &status, NextAction: &empty, WaitFor: &empty, Wake: &noWake}
		kind = "calendar.failure"
		terminal = true
		summary = calendarResultSummary(run.FailureReason)
		if event.ScheduledResult != nil {
			payloadRef = event.ScheduledResult.ID
		}
	default:
		return false, nil
	}
	producerEvent := WorkEvent{
		WorkID:     candidate.ID,
		Kind:       kind,
		DedupeKey:  fmt.Sprintf("calendar:%s:%s:%s", event.Item.ID, run.ID, kind),
		PayloadRef: payloadRef,
		SourceName: contextRef,
		Summary:    summary,
		Actionable: actionable,
	}
	var err error
	var recorded WorkEvent
	created := false
	producerWoke := false
	if terminal {
		wakes := []WorkEvent{}
		_, recorded, created, wakes, err = s.store.ApplyProducerTransition(
			&candidate,
			&update,
			producerEvent,
			&WorkWake{Kind: WorkWakeCalendarResult, Ref: contextRef},
			event.Item.ID+":"+run.ID+":"+kind,
		)
		if err != nil {
			return false, err
		}
		producerWoke = len(wakes) > 0
	} else {
		var item Work
		item, _, err = s.store.EnsureWork(candidate)
		if err != nil {
			return false, err
		}
		// A stage replayed after the result must not reopen a finished Work.
		if item.Status != WorkDone && item.Status != WorkCancelled && workUpdateChanges(item, update) {
			if _, err = s.store.UpdateWork(item.ID, update); err != nil {
				return false, err
			}
		}
		recorded, created, err = s.store.AppendWorkEvent(producerEvent)
		if err != nil {
			return false, err
		}
	}
	// One schedule never accumulates open Works: a newer occurrence supersedes
	// any earlier one still waiting.
	if err := s.supersedeCalendarWork(event.Item.ID, candidate.ID); err != nil {
		return false, err
	}
	if !created && !producerWoke {
		return false, nil
	}
	woke, dispatchErr := s.ReconcileHostLane()
	return woke || producerWoke || recorded.Actionable, dispatchErr
}

// supersedeCalendarWork cancels the open Works of earlier occurrences of one
// Calendar item. Calendar runs an item's occurrences one after another, so an
// earlier one that is still open can only be stale.
func (s *Service) supersedeCalendarWork(itemID, currentID string) error {
	items, err := s.store.ListWork()
	if err != nil {
		return err
	}
	prefix := "calendar:" + strings.TrimSpace(itemID) + ":"
	cancelled := WorkCancelled
	next := "Superseded by a newer occurrence."
	for _, item := range items {
		if item.ID == currentID || item.Status == WorkDone || item.Status == WorkCancelled ||
			!strings.HasPrefix(item.ContextRef, prefix) || item.AttemptSessionID != "" {
			continue
		}
		if _, err := s.UpdateWork(item.ID, WorkUpdate{Status: &cancelled, NextAction: &next}); err != nil {
			return err
		}
	}
	return nil
}

// calendarNeedsYouQuestion is what a run that needs the person asks: its title
// and the first line of what it wrote.
func calendarNeedsYouQuestion(run calendar.Run, item calendar.Item) string {
	title := firstNonEmpty(run.Title, item.Title)
	line := ""
	for _, candidate := range strings.Split(run.Result, "\n") {
		if line = strings.TrimSpace(strings.Trim(strings.TrimSpace(candidate), "#*>- ")); line != "" {
			break
		}
	}
	question := title + " needs you"
	if line != "" {
		question += ": " + judgeClip(strings.ReplaceAll(line, "**", ""), 200)
	}
	return question
}

// calendarResultSummaryRunes is as much of a run's result as the Work keeps:
// what the progress judge reads of a Worker's last result (progress_judge.go).
const calendarResultSummaryRunes = 2500

// calendarResultSummary is a scheduled run's result as its Work's last result,
// the way a Worker's last report is: the run's agent has no turn the Work
// follows, so this event is the only place the Work meets what the run did.
func calendarResultSummary(text string) string {
	text = strings.TrimSpace(text)
	if runes := []rune(text); len(runes) > calendarResultSummaryRunes {
		return string(runes[:calendarResultSummaryRunes-1]) + "…"
	}
	return text
}

// CalendarRunWorkClosed reports whether the Work Brain keeps for a Calendar run
// was closed (done or cancelled). A run's own finish closes it only after the
// run is over, so a closed Work under a running run was closed by Brain: no one
// is waiting on the run any more. A run with no Work yet is not closed.
func (s *Service) CalendarRunWorkClosed(itemID, runID string) (bool, error) {
	if s == nil || s.store == nil {
		return false, nil
	}
	item, err := s.store.Work(calendarWorkID(itemID, runID))
	if err != nil {
		if errors.Is(err, ErrWorkNotFound) {
			return false, nil
		}
		return false, err
	}
	return item.Status == WorkDone || item.Status == WorkCancelled, nil
}

// CalendarRunWorkOpen says whether the Work Brain keeps for a Calendar run is
// open: a run that needs the person reads that only while it is. A Work that
// cannot be read counts as open, so a failed read never turns the row Done.
func (s *Service) CalendarRunWorkOpen(itemID, runID string) bool {
	if s == nil || s.store == nil {
		return true
	}
	item, err := s.store.Work(calendarWorkID(itemID, runID))
	if err != nil {
		return !errors.Is(err, ErrWorkNotFound)
	}
	return item.Status != WorkDone && item.Status != WorkCancelled
}

// CalendarItemOfWork is the Calendar item a Calendar occurrence's Work belongs
// to, when the Work is one (a Work change then changes how its row reads).
func (s *Service) CalendarItemOfWork(workID string) (string, bool) {
	if s == nil || s.store == nil || !strings.HasPrefix(workID, calendarWorkPrefix) {
		return "", false
	}
	item, err := s.store.Work(workID)
	if err != nil {
		return "", false
	}
	ref := workCalendarRef(item)
	if ref == nil {
		return "", false
	}
	return ref.ItemID, true
}

func latestCalendarRun(item calendar.Item) (calendar.Run, bool) {
	if len(item.Runs) == 0 {
		return calendar.Run{}, false
	}
	return item.Runs[len(item.Runs)-1], true
}

func calendarWorkID(itemID, runID string) string {
	digest := sha256.Sum256([]byte(strings.TrimSpace(itemID) + "\x00" + strings.TrimSpace(runID)))
	return fmt.Sprintf("%s%x", calendarWorkPrefix, digest[:12])
}

// Host replacement reasons are durable audit tags written to host_replacements.jsonl.
// They answer: why did ensureHostWorker create a new Brain host instead of reusing one?
const (
	hostReplaceReasonSessionMissing               = "session_missing"
	hostReplaceReasonSessionMissingResumeLaunched = "session_missing_resume_launched"
	hostReplaceReasonSessionMissingUnrecoverable  = "session_missing_unrecoverable"
	hostReplaceReasonProviderMismatch             = "provider_mismatch"
	hostReplaceReasonNoRecordedHost               = "no_recorded_host"
	hostReplaceReasonRecoveredAlive               = "recovered_alive_host"
)

func (s *Service) ensureHostWorker(executor work.WorkerExecutor) (WorkerRef, error) {
	return s.ensureHostContinuity(executor, false)
}

// ReconcileHostContinuity is the daemon lifecycle owner, independent of client
// subscriptions and Work delivery. Automatic replacement requires a proven
// native resume identity; losing a terminal must never silently start over.
func (s *Service) ReconcileHostContinuity() (bool, error) {
	if s == nil || s.store == nil || s.watcher == nil {
		return false, nil
	}
	before, err := s.store.HostSession()
	if err != nil {
		return false, err
	}
	hostExecutor := s.hostExecutor()
	_, continuityErr := s.ensureHostContinuity(hostExecutor, true)
	s.noteHostActivation(continuityErr)
	s.noteHostStartResult(hostExecutor, continuityErr)
	// Capture identity even if activation failed or its receipt is ambiguous.
	// The process can already own a resumable conversation at that point.
	_, bindingErr := s.BindHostProviderTranscript()
	after, readErr := s.store.HostSession()
	return before.ID != after.ID, errors.Join(continuityErr, bindingErr, readErr)
}

func (s *Service) ensureHostContinuity(executor work.WorkerExecutor, automatic bool) (WorkerRef, error) {
	if s == nil || s.store == nil || s.watcher == nil {
		return WorkerRef{}, nil
	}
	// The override names no Brain host to run (none, or nothing configured):
	// nothing is discovered, resumed or launched, and nothing else starts in
	// its place.
	if code, detail := s.hostOverrideProblem(executor); code != "" {
		if code == "off" {
			return WorkerRef{}, nil
		}
		return WorkerRef{}, fmt.Errorf("%w: %s", ErrHostNotRunnable, detail)
	}
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	if automatic {
		// A Host whose program just ended at start is not started again at
		// once: its cause stays the problem a client shows, not a new Host
		// every few seconds.
		if err := s.hostExitWait(executor.ID); err != nil {
			return WorkerRef{}, err
		}
	}
	discovery, err := s.discoverHostWorker(executor)
	if err != nil {
		return WorkerRef{}, err
	}
	if discovery.reuse != nil {
		return workerRefFromClassifier(discovery.reuse), nil
	}
	hostSession := discovery.hostSession
	command := discovery.command
	id := discovery.id
	replaceReason := discovery.replaceReason
	replaceDetail := discovery.replaceDetail
	if discovery.bootstrap {
		return hostBootstrapRef(s, discovery), nil
	}
	if automatic {
		// Discovery may just have found the Host's program ended at start.
		if err := s.hostExitWait(executor.ID); err != nil {
			return WorkerRef{}, err
		}
	}

	discovery, err = s.resolveHostResume(executor, discovery)
	if err != nil {
		return WorkerRef{}, err
	}
	command, replaceDetail = discovery.command, discovery.replaceDetail
	resumeToken := discovery.resumeToken
	// A Host whose Session is gone and whose conversation cannot be resumed
	// starts fresh with the workspace handoff; Chat says so once.
	lostConversation := replaceReason == hostReplaceReasonSessionMissing && resumeToken == "" && !s.hostHoldsNoConversation(hostSession)
	// No Session for an agent that cannot run: a missing CLI or one verified
	// signed out leaves only a Session whose program ended.
	if err := s.hostRunnable(executor); err != nil {
		return WorkerRef{}, err
	}
	// A live Claude process may be on another socket or not yet observed.
	// Never resume its provider session solely because watcher inventory is empty.
	if executor.Provider == work.WorkerProviderClaude || work.InferWorkerProvider(executor.Command, executor.ID) == work.WorkerProviderClaude {
		claimedSession := resumeToken
		if claimedSession == "" {
			token, _, err := work.ProviderResumeToken(work.WorkerProviderClaude, command)
			if err != nil {
				return WorkerRef{}, err
			}
			claimedSession = token
		}
		owner, err := work.LiveClaudeSessionOwner(claimedSession, hostSession.ProviderDataRoot)
		if err != nil {
			return WorkerRef{}, err
		}
		if owner > 0 {
			return WorkerRef{}, fmt.Errorf("brain host refusing concurrent provider session %q: live Claude pid %d", claimedSession, owner)
		}
	}
	routes := s.sessionRoutes()
	prepared, err := s.prepareHostLaunch(executor, id, command, resumeToken)
	if err != nil {
		return WorkerRef{}, err
	}
	command = prepared.command
	sessionEnv := prepared.env
	provisionalID := prepared.provisionalID
	s.trustHostWorkspace(command, sessionEnv)

	workerID, err := s.watcher.CreateSession("", watcher.CreateSessionOptions{
		Cwd:         s.brainWorkspace(),
		Command:     command,
		ExecutorID:  executor.ID,
		Name:        "Brain",
		Detached:    true,
		Hidden:      true,
		ProgressEnv: true,
		Env:         sessionEnv,
		// Brain's Chat shows Claude's next-prompt suggestion.
		PromptSuggestion: true,
	})
	if err != nil {
		if provisionalID != "" && routes != nil {
			abortPersist, abortErr := routes.AbortLaunch(provisionalID)
			err = errors.Join(err, abortErr)
			if abortErr != nil || !abortPersist.Applied {
				err = errors.Join(err, modelprofiles.ErrLaunchCleanupIncomplete)
			}
		}
		if resumeToken != "" {
			s.recordHostReplacement(HostReplacementEvent{
				Reason:           hostReplaceReasonSessionMissingUnrecoverable,
				FromID:           id,
				FromExecutorID:   hostSession.ExecutorID,
				ResolvedExecutor: executor.ID,
				Detail: fmt.Sprintf(
					"has_session=false id=%q provider_session=%q create_failed=%v",
					id, resumeToken, err,
				),
			})
		}
		return WorkerRef{}, err
	}
	// Mark the launch before the Session is recorded as the Host, so no Host
	// state event can reach it on the queued path first.
	s.markHostLaunching(workerID, resumeToken == "")
	if provisionalID != "" && routes != nil {
		_, _, persist, commitErr := routes.CommitLaunch(provisionalID, workerID)
		if !persist.Applied {
			cleanup := modelprofiles.CleanupFailedLaunch(routes, provisionalID, workerID, s.watcher.KillSession, s.sessionLivenessProbe)
			return WorkerRef{}, errors.Join(commitErr, cleanup.Err)
		}
		if commitErr != nil || !persist.Durable {
			// Fail closed: Brain has no persistence-warning wire. Tear down the
			// committed route (kill first; preserve route if kill/resource
			// cleanup fails). Do not SetHostSession or audit successful replacement.
			durabilityErr := commitErr
			if durabilityErr == nil {
				durabilityErr = modelprofiles.ErrPersistDirSync
			}
			cleanup := modelprofiles.CleanupFailedLaunch(routes, "", workerID, s.watcher.KillSession, s.sessionLivenessProbe)
			return WorkerRef{}, fmt.Errorf(
				"brain host profile commit not durable: %w",
				errors.Join(durabilityErr, cleanup.Err),
			)
		}
		provisionalID = ""
	} else if routes != nil && strings.TrimSpace(id) != "" && resumeToken != "" && id != workerID {
		persist, transferErr := routes.TransferSession(id, workerID)
		if settleErr := s.settleHostIdentityRouteTransfer(routes, id, workerID, persist, transferErr, true); settleErr != nil {
			s.recordHostReplacement(HostReplacementEvent{
				Reason:           hostReplaceReasonSessionMissingUnrecoverable,
				FromID:           id,
				FromExecutorID:   hostSession.ExecutorID,
				ResolvedExecutor: executor.ID,
				Detail: fmt.Sprintf(
					"has_session=false id=%q provider_session=%q route_transfer=%v",
					id, resumeToken, settleErr,
				),
			})
			return WorkerRef{}, fmt.Errorf(
				"brain host refusing blank replacement: %w",
				settleErr,
			)
		}
	}
	if resumeToken != "" {
		// CreateSession only proves the Session launched. Persist binding atomically with the
		// true resume token; do not clear-then-reseal.
		if err := s.store.ReplaceHostSessionBinding(
			workerID,
			executor.ID,
			resumeToken,
			hostSession.TranscriptPath,
			hostSession.ProviderDataRoot,
		); err != nil {
			// Roll route ownership back to the old Session id so resume remains possible.
			// Kill the new Session only after a durable rollback; otherwise preserve
			// the live possible route owner and surface recoverable failure.
			if routes != nil && strings.TrimSpace(id) != "" && id != workerID {
				persist, rollbackErr := routes.TransferSession(workerID, id)
				if !(persist.Applied && persist.Durable && rollbackErr == nil) {
					return WorkerRef{}, fmt.Errorf(
						"brain host store bind failed and route rollback %q <- %q did not durably restore (live session retained): %w",
						id, workerID, errors.Join(err, rollbackErr, nondurableOrIncomplete(persist, rollbackErr)),
					)
				}
			}
			killErr := s.watcher.KillSession(workerID)
			return WorkerRef{}, errors.Join(err, killErr)
		}
	} else if err := s.store.SetHostSession(workerID, executor.ID); err != nil {
		if routes != nil {
			cleanup := modelprofiles.CleanupFailedLaunch(routes, provisionalID, workerID, s.watcher.KillSession, s.sessionLivenessProbe)
			return WorkerRef{}, errors.Join(err, cleanup.Err)
		}
		killErr := s.watcher.KillSession(workerID)
		return WorkerRef{}, errors.Join(err, killErr)
	}
	if replaceReason == hostReplaceReasonSessionMissing || replaceReason == hostReplaceReasonProviderMismatch {
		createdReason := replaceReason + "_created"
		if resumeToken != "" {
			// Honest: the Session launched a resume command; provider acceptance is later.
			createdReason = hostReplaceReasonSessionMissingResumeLaunched
		}
		s.recordHostReplacement(HostReplacementEvent{
			Reason:           createdReason,
			FromID:           id,
			ToID:             workerID,
			FromExecutorID:   hostSession.ExecutorID,
			ResolvedExecutor: executor.ID,
			Detail:           replaceDetail,
		})
	}
	if lostConversation {
		s.noteHostRestartedFresh(workerID, executor.ID)
	}
	if err := s.ensureHostActivation(workerID, command, executor, true, resumeToken == ""); err != nil {
		// A program that ended at start fails its activation with whatever
		// the input path noticed first; how it ended is the error to report.
		if exited := s.hostExitedAtStart(workerID, command, executor); exited != nil {
			return WorkerRef{}, exited
		}
		return WorkerRef{}, err
	}
	if worker := s.watcher.GetWorker(workerID); worker != nil {
		return workerRefFromClassifier(worker), nil
	}
	return WorkerRef{}, fmt.Errorf("Brain Host Session %s is not observable after activation", workerID)
}

// markHostLaunching keeps a Session this daemon just launched on the
// provider-ready activation path until its first activation is accepted.
func (s *Service) markHostLaunching(sessionID string, blank bool) {
	s.hostActivationMu.Lock()
	defer s.hostActivationMu.Unlock()
	if s.hostLaunching == nil {
		s.hostLaunching = map[string]bool{}
	}
	s.hostLaunching[sessionID] = true
	if blank {
		if s.hostBlank == nil {
			s.hostBlank = map[string]string{}
		}
		s.hostBlank[sessionID] = ""
	}
}

func (s *Service) ensureHostActivation(sessionID, command string, executor work.WorkerExecutor, startup, bootstrap bool) error {
	if s == nil || s.store == nil || s.watcher == nil {
		return nil
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}

	s.hostActivationMu.Lock()
	defer s.hostActivationMu.Unlock()
	prompt := brainHostActivationPrompt()
	built, blank := s.hostBlank[sessionID]
	if built != "" {
		prompt = built
	} else if blank || bootstrap {
		prompt = s.hostBootstrapPrompt(executor)
		if blank && prompt != "" {
			// Only a blank launch is remembered (it is cleared with
			// hostLaunching); a plain bootstrap never leaves an entry behind.
			s.hostBlank[sessionID] = prompt
		}
	}
	if strings.TrimSpace(prompt) == "" {
		return fmt.Errorf("Brain Host activation prompt is empty")
	}
	// A Session this daemon launched stays on the provider-ready path until
	// its first activation is accepted: a startup attempt that ran out of
	// budget leaves it launching, and a retry or Host state event must wait for
	// the provider's input just as the launch did. Pasting at once would land
	// in whatever still holds the pane (a login shell, a half-drawn provider
	// screen) and leave the prompt unsubmitted. An established live Host, which
	// this daemon did not launch, keeps the queued path below.
	if startup && s.hostLaunching == nil {
		s.hostLaunching = map[string]bool{}
	}
	if startup {
		s.hostLaunching[sessionID] = true
	}
	firstDelivery := s.hostLaunching[sessionID]
	if firstDelivery {
		result, owned, err := s.watcher.SendInputWithReceiptWhenReadyResult(
			sessionID,
			command,
			prompt,
			func(owned watcher.OwnedGeneration) string {
				return hostActivationReceipt(sessionID, owned.Generation, brainHostContractDigest())
			},
		)
		if err != nil {
			err = hostActivationDeliveryError(result, err)
			if errors.Is(err, ErrHostActivationAmbiguous) {
				// Never replay an ambiguous receipt: later attempts settle it
				// through the receipt ledger below.
				delete(s.hostLaunching, sessionID)
				delete(s.hostBlank, sessionID)
			}
			return err
		}
		if result.Outcome != watcher.InputAccepted {
			return fmt.Errorf("deliver Brain Host activation: receipt outcome %q", result.Outcome)
		}
		// Accepted: whatever happens to the persisted record, the receipt now
		// settles through the ledger below and is never delivered again.
		delete(s.hostLaunching, sessionID)
		delete(s.hostBlank, sessionID)
		return s.markHostActivation(sessionID, result.Receipt, owned)
	}

	owned, err := s.watcher.ResolveBrainHostGeneration(sessionID)
	if err != nil {
		return fmt.Errorf("resolve Brain Host activation generation: %w", err)
	}
	generation := strings.TrimSpace(owned.Generation)
	if generation == "" {
		return fmt.Errorf("resolve Brain Host activation generation: empty generation for %q", sessionID)
	}
	current, err := s.store.HostActivation()
	if err != nil {
		return fmt.Errorf("read Brain Host activation: %w", err)
	}
	if current.StateVersion == hostActivationStateVersion &&
		current.SessionID == sessionID &&
		current.HostGeneration == generation &&
		current.ContractDigest == brainHostContractDigest() {
		return nil
	}

	receipt := hostActivationReceipt(sessionID, generation, brainHostContractDigest())
	result, found, receiptErr := s.watcher.InputReceiptResult(sessionID, receipt)
	if receiptErr != nil {
		return fmt.Errorf("settle Brain Host activation receipt: %w", receiptErr)
	}
	if found {
		switch result.Outcome {
		case watcher.InputAccepted:
			return s.markHostActivation(sessionID, receipt, owned)
		case watcher.InputAmbiguous:
			return fmt.Errorf("%w: receipt %q; refusing replay", ErrHostActivationAmbiguous, receipt)
		}
	}
	result, err = s.watcher.SendInputWithReceiptResult(sessionID, prompt, receipt)
	if err != nil {
		return hostActivationDeliveryError(result, err)
	}
	if result.Outcome != watcher.InputAccepted {
		return fmt.Errorf("deliver Brain Host activation: receipt outcome %q", result.Outcome)
	}
	return s.markHostActivation(sessionID, receipt, owned)
}

func hostActivationDeliveryError(result watcher.InputResult, err error) error {
	if result.Outcome == watcher.InputAmbiguous {
		return fmt.Errorf("%w: receipt %q; refusing replay: %v", ErrHostActivationAmbiguous, result.Receipt, err)
	}
	return fmt.Errorf("deliver Brain Host activation: %w", err)
}

func hostActivationReceipt(sessionID, generation, contractDigest string) string {
	digest := sha256.Sum256([]byte(strings.TrimSpace(sessionID) + "\x00" + strings.TrimSpace(generation) + "\x00" + strings.TrimSpace(contractDigest)))
	return fmt.Sprintf("brain-host-activation:%x", digest[:])
}

func (s *Service) markHostActivation(sessionID, receipt string, owned watcher.OwnedGeneration) error {
	generation := strings.TrimSpace(owned.Generation)
	if err := s.store.MarkHostActivation(HostActivation{
		SessionID:       sessionID,
		HostGeneration:  generation,
		ProcessIdentity: strings.TrimSpace(owned.ProcessIdentity),
		PaneGeneration:  strings.TrimSpace(owned.PaneGeneration),
		ContractDigest:  brainHostContractDigest(),
		Receipt:         strings.TrimSpace(receipt),
		ActivatedAt:     s.now().UTC(),
	}); err != nil {
		return fmt.Errorf("persist Brain Host activation: %w", err)
	}
	s.noteHostActivationAccepted()
	return nil
}

func brainSessionEnvironment() map[string]string {
	env := map[string]string{}
	if root, err := work.DefaultWorktreeRoot(); err == nil {
		env["MEWLA_WORKTREE_ROOT"] = root
	}
	return env
}

func mergeStringMaps(base, overlay map[string]string) map[string]string {
	if len(overlay) == 0 {
		return base
	}
	out := map[string]string{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range overlay {
		out[k] = v
	}
	return out
}

// recoverMatchingHost finds a live Brain-owned host that still represents the
// recorded provider session. It must not rebind an unrelated hidden session
// (for example main:@0 "codex resume") and pretend that is continuity.
// Candidate ProbeSession Unknown fails closed — never falls through to spawn.
func (s *Service) recoverMatchingHost(executor work.WorkerExecutor, hostSession HostSession) (*classifier.Worker, error) {
	if s == nil || s.watcher == nil {
		return nil, nil
	}
	workspace := s.brainWorkspace()
	wantSession := strings.TrimSpace(hostSession.ProviderSessionID)
	wantPath := strings.TrimSpace(hostSession.TranscriptPath)
	provider := strings.TrimSpace(executor.Provider)
	if provider == "" || provider == work.WorkerProviderCustom {
		provider = work.InferWorkerProvider(executor.Command, executor.ID)
	}
	wantDerived := ""
	if provider == work.WorkerProviderCodex && wantPath != "" {
		wantDerived = work.CodexSessionIDFromRolloutPath(wantPath)
	}
	hasWant := wantSession != "" || wantPath != "" || wantDerived != ""
	var fallback *classifier.Worker
	for _, worker := range s.watcher.Workers() {
		if worker == nil || !worker.Hidden {
			continue
		}
		if !s.hostWorkerMatches(worker, executor) {
			continue
		}
		if !isBrainOwnedHostWorker(worker, workspace) {
			continue
		}
		presence, probeErr := s.watcher.ProbeSession(worker.ID)
		switch {
		case probeErr != nil || presence == watcher.SessionPresenceUnknown:
			if probeErr == nil {
				probeErr = fmt.Errorf("Session probe returned unknown for %q", worker.ID)
			}
			return nil, fmt.Errorf("brain host candidate liveness unknown: %w", probeErr)
		case presence != watcher.SessionPresencePresent:
			continue
		}
		cp := *worker
		if hasWant {
			token, present, err := work.ProviderResumeToken(provider, worker.Command)
			if err != nil {
				return nil, fmt.Errorf("brain host candidate identity unknown: %w", err)
			}
			if !present {
				identity, found, identityErr := work.ResolveLiveHostTranscriptIdentity(*worker, provider)
				if identityErr != nil {
					return nil, identityErr
				}
				if !found {
					return nil, fmt.Errorf("brain host candidate %q is live but provider identity is unproven; refusing duplicate launch", worker.ID)
				}
				token = identity.SessionID
				if wantPath != "" && identity.Path == wantPath {
					token = wantPath
				}
			}
			if (wantSession != "" && token == wantSession) ||
				(wantPath != "" && token == wantPath) ||
				(wantDerived != "" && token == wantDerived) {
				if fallback != nil {
					return nil, fmt.Errorf("multiple live Brain hosts claim provider session %q", token)
				}
				fallback = &cp
			}
			continue
		}
		if fallback == nil {
			fallback = &cp
		}
	}
	return fallback, nil
}

// rebindRecoveredHost transfers any Model Profile route oldID→recovered.ID before
// replacing the host binding. Failed/not-applied/applied-nondurable transfer
// (except no-route) preserves the old binding and live host with no
// recovered_alive audit. host_session.json is never treated as a durability
// barrier for route-bindings.json.
func (s *Service) rebindRecoveredHost(oldID string, recovered *classifier.Worker, executor work.WorkerExecutor, hostSession HostSession) error {
	if s == nil || s.store == nil || recovered == nil {
		return fmt.Errorf("brain host recover: missing service or recovered agent")
	}
	newID := strings.TrimSpace(recovered.ID)
	if newID == "" {
		return fmt.Errorf("brain host recover: empty recovered id")
	}
	oldID = strings.TrimSpace(oldID)

	routes := s.sessionRoutes()
	routeTransferred := false
	if routes != nil && oldID != "" && oldID != newID {
		persist, transferErr := routes.TransferSession(oldID, newID)
		if settleErr := s.settleHostIdentityRouteTransfer(routes, oldID, newID, persist, transferErr, false); settleErr != nil {
			return settleErr
		}
		// No-route is a successful settle with nothing transferred.
		if persist.Applied {
			routeTransferred = true
		}
	}

	providerToken := strings.TrimSpace(hostSession.ProviderSessionID)
	transcriptPath := strings.TrimSpace(hostSession.TranscriptPath)
	providerRoot := strings.TrimSpace(hostSession.ProviderDataRoot)
	if providerToken == "" && transcriptPath != "" {
		provider := strings.TrimSpace(executor.Provider)
		if provider == "" || provider == work.WorkerProviderCustom {
			provider = work.InferWorkerProvider(executor.Command, executor.ID)
		}
		if provider == work.WorkerProviderCodex {
			if derived := work.CodexSessionIDFromRolloutPath(transcriptPath); derived != "" {
				providerToken = derived
			}
		}
	}
	if err := s.store.ReplaceHostSessionBinding(
		newID,
		executor.ID,
		providerToken,
		transcriptPath,
		providerRoot,
	); err != nil {
		if routeTransferred && routes != nil {
			persist, rollbackErr := routes.TransferSession(newID, oldID)
			if !(persist.Applied && persist.Durable && rollbackErr == nil) {
				return fmt.Errorf(
					"brain host recover bind failed and route rollback %q <- %q did not durably restore (live host retained): %w",
					oldID, newID, errors.Join(err, rollbackErr, nondurableOrIncomplete(persist, rollbackErr)),
				)
			}
		}
		// Keep old binding; do not audit recovered_alive; do not kill live host.
		return err
	}
	s.recordHostReplacement(HostReplacementEvent{
		Reason:           hostReplaceReasonRecoveredAlive,
		FromID:           oldID,
		ToID:             newID,
		FromExecutorID:   hostSession.ExecutorID,
		FromCommand:      recovered.Command,
		ResolvedExecutor: executor.ID,
		Detail:           "recorded host missing; rebound matching live Brain host",
	})
	return nil
}

// settleHostIdentityRouteTransfer enforces one route/host convergence invariant:
// Applied+!Durable TransferSession must not become a successful host binding or
// recovered/resume audit. host_session.json is not a durability barrier for
// route-bindings.json. On nondurable apply, compensate toward fromID; only a
// durable compensation may authorize killing toID (resume spawn). Recovered
// live hosts never kill (killOnCompensated=false).
func (s *Service) settleHostIdentityRouteTransfer(
	routes SessionRouteLifecycle,
	fromID, toID string,
	persist modelprofiles.PersistResult,
	transferErr error,
	killOnCompensated bool,
) error {
	fromID = strings.TrimSpace(fromID)
	toID = strings.TrimSpace(toID)
	if routes == nil || fromID == "" || toID == "" || fromID == toID {
		return nil
	}
	if errors.Is(transferErr, modelprofiles.ErrBindingNotFound) && !persist.Applied {
		// No route for the recorded Session — host bind only.
		return nil
	}
	if !persist.Applied {
		var killErr error
		if killOnCompensated && s != nil && s.watcher != nil {
			killErr = s.watcher.KillSession(toID)
		}
		return errors.Join(fmt.Errorf(
			"route transfer %q -> %q failed: %w",
			fromID, toID, transferErr,
		), killErr)
	}
	if persist.Durable && transferErr == nil {
		return nil
	}
	durabilityErr := transferErr
	if durabilityErr == nil {
		durabilityErr = modelprofiles.ErrPersistDirSync
	}
	durabilityErr = errors.Join(ErrRouteTransferNotDurable, durabilityErr)

	rollbackPersist, rollbackErr := routes.TransferSession(toID, fromID)
	if rollbackPersist.Applied && rollbackPersist.Durable && rollbackErr == nil {
		var killErr error
		if killOnCompensated && s != nil && s.watcher != nil {
			killErr = s.watcher.KillSession(toID)
		}
		return errors.Join(fmt.Errorf(
			"route transfer %q -> %q applied but not durable; compensated to %q: %w",
			fromID, toID, fromID, durabilityErr,
		), killErr)
	}
	// Compensation failed or remains nondurable: preserve the live possible owner.
	return fmt.Errorf(
		"route transfer %q -> %q not durable and compensation did not durably restore %q (live owner %q retained): %w",
		fromID, toID, fromID, toID,
		errors.Join(durabilityErr, rollbackErr, nondurableOrIncomplete(rollbackPersist, rollbackErr)),
	)
}

func nondurableOrIncomplete(persist modelprofiles.PersistResult, err error) error {
	if persist.Applied && persist.Durable && err == nil {
		return nil
	}
	if !persist.Applied {
		if err != nil {
			return err
		}
		return modelprofiles.ErrLaunchCleanupIncomplete
	}
	if err != nil {
		return err
	}
	return modelprofiles.ErrPersistDirSync
}

func isBrainOwnedHostWorker(worker *classifier.Worker, workspace string) bool {
	if worker == nil || !worker.Hidden {
		return false
	}
	name := strings.ToLower(strings.TrimSpace(worker.Name))
	if !strings.HasPrefix(name, "brain") {
		return false
	}
	workspace = strings.TrimSpace(workspace)
	if workspace == "" {
		return true
	}
	return strings.TrimSpace(worker.Cwd) == workspace
}

// hostProviderResumeToken resolves the native resume source for a recorded
// Brain host binding. Known+!resumable must fail closed (never blank-launch).
func (s *Service) hostProviderResumeToken(host HostSession, executor work.WorkerExecutor) (token string, tokenKnown bool, tokenResumable bool) {
	command := strings.TrimSpace(executor.Command)
	if command == "" {
		command = strings.TrimSpace(executor.ID)
	}
	provider := strings.TrimSpace(executor.Provider)
	if provider == "" || provider == work.WorkerProviderCustom {
		provider = work.InferWorkerProvider(command, executor.ID)
	}
	id := strings.TrimSpace(host.ProviderSessionID)
	path := strings.TrimSpace(host.TranscriptPath)
	switch provider {
	case work.WorkerProviderCodex:
		if id != "" {
			return id, true, true
		}
		if path == "" {
			return "", false, false
		}
		if sid := work.CodexSessionIDFromRolloutPath(path); sid != "" {
			return sid, true, true
		}
		resolved := work.ResolveCodexTranscriptIdentityForWorker(classifier.Worker{}, work.CodexTranscriptIdentity{
			Path:     path,
			DataRoot: strings.TrimSpace(host.ProviderDataRoot),
		})
		if sid := strings.TrimSpace(resolved.SessionID); sid != "" {
			return sid, true, true
		}
		return path, true, false
	case work.WorkerProviderClaude, work.WorkerProviderGrok:
		if id != "" {
			return id, true, true
		}
		if path != "" {
			return path, true, false
		}
		return "", false, false
	case work.WorkerProviderAntigravity:
		// agy's --conversation takes only the id it chose; a path to its
		// conversation file names the same id.
		if id == "" && path != "" {
			id = strings.TrimSuffix(filepath.Base(path), ".db")
		}
		if work.IsAntigravityConversationID(id) {
			return id, true, true
		}
		if id != "" || path != "" {
			return firstNonEmpty(id, path), true, false
		}
		return "", false, false
	case work.WorkerProviderOpenCode:
		if strings.HasPrefix(id, "ses_") {
			return id, true, true
		}
		if id != "" || path != "" {
			return firstNonEmpty(id, path), true, false
		}
		return "", false, false
	case work.WorkerProviderPi:
		if filepath.IsAbs(id) {
			return id, true, true
		}
		if filepath.IsAbs(path) {
			return path, true, true
		}
		if id != "" || path != "" {
			return firstNonEmpty(id, path), true, false
		}
		return "", false, false
	default:
		if id != "" || path != "" {
			return firstNonEmpty(id, path), true, false
		}
		return "", false, false
	}
}

func (s *Service) recordHostReplacement(event HostReplacementEvent) {
	if strings.TrimSpace(event.Reason) == "" {
		return
	}
	if event.At.IsZero() {
		if s != nil && s.now != nil {
			event.At = s.now().UTC()
		} else {
			event.At = time.Now().UTC()
		}
	}
	logger.Info("host replaced",
		"reason", event.Reason,
		"from", strings.TrimSpace(event.FromID),
		"to", strings.TrimSpace(event.ToID),
		"agent", strings.TrimSpace(event.ResolvedExecutor),
		"detail", strings.TrimSpace(event.Detail),
	)
	if s != nil && s.store != nil {
		if err := s.store.AppendHostReplacement(event); err != nil {
			logger.Warn("host replacement audit write failed", applog.Err(err))
		}
	}
}

func (s *Service) hostExecutor() work.WorkerExecutor {
	preferred := brainHostExecutorOverride()
	if preferred == HostExecutorNone {
		return work.WorkerExecutor{ID: preferred, Name: preferred}
	}
	if preferred != "" && s != nil && s.execs != nil {
		// An override is the whole answer. A name that is not configured is a
		// placeholder nothing can launch, never the first installed agent
		// below, which is for a Brain nobody told.
		if executor, ok := s.execs.WorkerExecutor(preferred); ok {
			return executor
		}
		return work.WorkerExecutor{ID: preferred, Name: preferred}
	}
	var hostSession HostSession
	if preferred == "" && s != nil && s.store != nil {
		if session, err := s.store.HostSession(); err == nil {
			hostSession = session
			preferred = strings.TrimSpace(session.ExecutorID)
		}
	}
	// When host_session.executor_id is empty, prefer the live host's provider over
	// the codex default. Defaulting to codex while a grok/claude Brain host is still
	// alive causes provider_mismatch kill+replace on every Snapshot/reconnect.
	// ensureHostWorker persists executor_id once the live host is matched.
	if preferred == "" && s != nil && s.watcher != nil {
		if id := strings.TrimSpace(hostSession.ID); id != "" {
			if worker := s.watcher.GetWorker(id); worker != nil && worker.Hidden {
				if provider := work.InferWorkerProvider(worker.Command); provider != "" {
					preferred = provider
				}
			}
		}
	}
	if s != nil && s.execs != nil {
		if preferred != "" {
			if executor, ok := s.execs.WorkerExecutor(preferred); ok {
				return executor
			}
		}
		if preferred == "" {
			if executor, ok := s.installedHostExecutor(); ok {
				return executor
			}
		}
		for _, id := range hostdeps.AgentOrder() {
			if executor, ok := s.execs.WorkerExecutor(id); ok {
				return executor
			}
		}
	}
	return work.NewWorkerExecutor("codex", work.Executor{Name: "codex", Command: "codex", Kind: "codex"})
}

// hostLookPath finds executor commands; tests replace it. It is the lookup of
// a Session launch too (work.AgentLookPath), so a client's tile for an agent
// and the refusal of a launch on it agree.
var hostLookPath = work.AgentLookPath

// SetHostLookPath replaces how Brain finds an executor's command and returns
// a function that restores the previous lookup. Tests of other packages use it
// so their outcome does not depend on which agent CLIs the machine has.
func SetHostLookPath(look func(name string) (string, error)) (restore func()) {
	previous := hostLookPath
	hostLookPath = look
	return func() { hostLookPath = previous }
}

// hostActiveProbe refreshes the version check only when the executor is
// actually being selected, launched or recovered. Client projections never call it.
var hostActiveProbe = func(string) {}

func SetHostActiveProbe(probe func(executorID string)) {
	if probe == nil {
		hostActiveProbe = func(string) {}
		return
	}
	hostActiveProbe = probe
}

// installedHostExecutor picks, before any Brain host has been chosen, the
// first configured executor whose command is installed, in hostdeps'
// AgentOrder, so a computer with only Claude Code installed does not start
// Brain on a missing codex. First run asks when more than one is ready; a
// start without a terminal lands here and logs the pick once.
func (s *Service) installedHostExecutor() (work.WorkerExecutor, bool) {
	var installed []work.WorkerExecutor
	for _, id := range hostdeps.AgentOrder() {
		executor, ok := s.execs.WorkerExecutor(id)
		if !ok {
			continue
		}
		fields := strings.Fields(executorProgram(executor))
		if len(fields) == 0 {
			continue
		}
		if _, err := hostLookPath(fields[0]); err == nil {
			installed = append(installed, executor)
		}
	}
	if len(installed) == 0 {
		return work.WorkerExecutor{}, false
	}
	if len(installed) > 1 {
		s.defaultHostLogged.Do(func() {
			others := make([]string, 0, len(installed)-1)
			for _, executor := range installed[1:] {
				others = append(others, executor.ID)
			}
			logger.Info("no agent chosen yet; using the first installed one by default",
				"agent", installed[0].ID, "also_installed", strings.Join(others, ", "),
				"change_with", "mewla brain use <"+strings.Join(append([]string{installed[0].ID}, others...), "|")+">")
		})
	}
	return installed[0], true
}

// hostStartGrace is how long a daemon may run without a Brain host before a
// host that merely did not start is reported; a host being started is normal
// for a few seconds, and a client must not flash a failure for it.
const hostStartGrace = 45 * time.Second

var processStartedAt = time.Now()

// hostObserved is whether the Brain host the store recorded is a Session the
// watcher sees. A recorded host whose pane is gone still projects as a
// WorkerRef ("Session not observed"), so the id alone does not mean it runs.
func (s *Service) hostObserved(id string) bool {
	if strings.TrimSpace(id) == "" {
		return false
	}
	if s == nil || s.watcher == nil {
		return true
	}
	return s.watcher.GetWorker(id) != nil
}

// projectHostProblem is the problem to put on the snapshot, nil while the host
// runs. A change is logged once: without it a host that never starts leaves no
// line anywhere while the phone waits.
func (s *Service) projectHostProblem(host WorkerRef, executor work.WorkerExecutor) *HostProblem {
	var problem *HostProblem
	if !s.hostObserved(host.ID) {
		problem = s.hostProblem(executor)
	} else {
		problem = s.hostNotReadyProblem(executor)
		if failure := s.currentHostStartFailure(executor.ID); problem == nil && failure != nil && !failure.ExitedAt.IsZero() {
			// The Host started again after its program ended at start; until
			// it answers, how the last one ended is still the problem.
			problem = &HostProblem{Code: "start_failed", Executor: executor.ID, Detail: fmt.Sprintf("Brain could not start on %s: %s", executor.ID, failure.Detail)}
		}
	}
	key := ""
	if problem != nil {
		if problem.Code != "off" {
			// Brain that is off has no agent to switch to: nothing is offered.
			problem.InstalledExecutors = s.installedAlternativeHosts(problem.Executor)
		}
		key = problem.Code + ":" + problem.Executor
	}
	told := key
	if problem != nil && problem.SignIn {
		told += ":sign_in"
	}
	s.hostProblemMu.Lock()
	previous := s.hostProblemKey
	s.hostProblemKey = key
	if key != previous {
		s.hostProblemSince = time.Time{}
		if key != "" {
			s.hostProblemSince = time.Now()
		}
	}
	tell := told != s.hostProblemTold
	s.hostProblemTold = told
	s.hostProblemMu.Unlock()
	if notify := s.hostProblemNotify.Load(); notify != nil && tell {
		(*notify)(problem)
	}
	switch {
	case key != previous && problem != nil:
		logger.Warn("host has a problem", "code", problem.Code, "agent", problem.Executor, "detail", problem.Detail)
		if problem.Code != "off" && s.store != nil {
			// Brain has no agent to answer the person: told once per problem
			// as a failed reply (no_agent). Brain that is off was asked for.
			s.store.tellHostReplies([]HostReply{{
				ExecutorID: problem.Executor,
				Failure:    &work.ProviderActivityError{Code: HostReplyNoAgent, Message: problem.Code},
			}})
		}
	case key != previous:
		logger.Info("host problem cleared")
	}
	return problem
}

// hostProblem names why there is no Brain host. A command that is not
// installed is certain and reported at once; a host that simply has not
// appeared is reported once it is overdue. The sign-in probe is not a reason:
// an agent can run on an API key or its own provider while its login status
// says signed out, so only what the launched agent does counts.
func (s *Service) hostProblem(executor work.WorkerExecutor) *HostProblem {
	if code, detail := s.hostOverrideProblem(executor); code != "" {
		return &HostProblem{Code: code, Executor: executor.ID, Detail: detail}
	}
	command := strings.TrimSpace(executor.Command)
	if command == "" {
		command = executor.ID
	}
	name := executor.ID
	problem := &HostProblem{Executor: executor.ID}
	fields := strings.Fields(executorProgram(executor))
	if len(fields) == 0 {
		fields = strings.Fields(command)
	}
	switch {
	case len(fields) > 0 && func() bool { _, err := hostLookPath(fields[0]); return err != nil }():
		problem.Code = "not_installed"
		problem.Detail = fmt.Sprintf("Brain is set to run on %s, but %s is not installed on this computer. Run mewla deps there to install an agent; Brain starts by itself.", name, fields[0])
	case hostUnsupported(executor.ID) != "":
		problem.Code = "unsupported"
		problem.Detail = fmt.Sprintf("Brain is set to run on %s. %s Brain starts by itself afterwards.", name, hostUnsupported(executor.ID))
	case s.currentHostStartFailure(executor.ID) != nil:
		problem.Code = "start_failed"
		problem.Detail = fmt.Sprintf("Brain could not start on %s: %s", name, s.currentHostStartFailure(executor.ID).Detail)
	case time.Since(s.hostStartedSince()) > hostStartGrace:
		problem.Code = "not_started"
		problem.Detail = fmt.Sprintf("Brain's %s session did not start. Run mewla doctor on the computer to see why.", name)
	default:
		return nil
	}
	if problem.Code == "not_installed" || problem.Code == "unsupported" {
		problem.SuggestExecutor = s.alternativeHost(executor.ID)
	}
	return problem
}

// installedAlternativeHosts are the configured agents other than current whose
// command is on this computer's PATH, in AgentOrder.
func (s *Service) installedAlternativeHosts(current string) []string {
	if s == nil || s.execs == nil {
		return nil
	}
	var installed []string
	for _, id := range hostdeps.AgentOrder() {
		if id == current {
			continue
		}
		executor, ok := s.execs.WorkerExecutor(id)
		if !ok {
			continue
		}
		fields := strings.Fields(executorProgram(executor))
		if len(fields) == 0 {
			continue
		}
		if _, err := hostLookPath(fields[0]); err == nil {
			installed = append(installed, id)
		}
	}
	return installed
}

// alternativeHost is the first installed agent, in AgentOrder, that is not
// the current host.
func (s *Service) alternativeHost(current string) string {
	if installed := s.installedAlternativeHosts(current); len(installed) > 0 {
		return installed[0]
	}
	return ""
}

const (
	hostHealInterval = 30 * time.Second
	hostHealCooldown = 5 * time.Minute
)

// RunHostSelfHeal keeps onboarding from leaving a person stuck: Brain's agent
// that Mewla picked by default (never one a person chose) and that turns out
// not installed or of an unsupported version moves to an installed agent. An
// agent that starts but is not ready (its own sign-in or first-run screen, an
// error) stays, so the person sees what it shows.
func (s *Service) RunHostSelfHeal(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	ticker := time.NewTicker(hostHealInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.recheckHostProblem()
			s.healImplicitHost()
		}
	}
}

// OnHostProblem calls notify, outside the Service's locks, each time what
// Brain's agent is missing changes (none installed, its own sign-in, not
// answering), and with nil once it is ready again. RunHostSelfHeal looks again
// every tick, so a person without a phone open hears it too.
func (s *Service) OnHostProblem(notify func(*HostProblem)) {
	s.hostProblemNotify.Store(&notify)
}

// recheckHostProblem projects the host problem for OnHostProblem when no
// client asks for a snapshot.
func (s *Service) recheckHostProblem() {
	if s.hostProblemNotify.Load() == nil {
		return
	}
	executor := s.hostExecutor()
	if host, err := s.projectedHostWorker(executor); err == nil {
		s.projectHostProblem(host, executor)
	}
}

// healImplicitHost moves a default-picked host that cannot run to an installed
// agent and reports whether it moved. An agent a person chose, an environment
// override and a host with nothing installed to move to are all left alone.
func (s *Service) healImplicitHost() bool {
	if s == nil || s.store == nil || brainHostExecutorOverride() != "" {
		return false
	}
	if s.store.HostExecutorExplicit() != "" {
		return false
	}
	executor := s.hostExecutor()
	host, err := s.projectedHostWorker(executor)
	if err != nil {
		return false
	}
	problem := s.projectHostProblem(host, executor)
	if problem == nil || (problem.Code != "not_installed" && problem.Code != "unsupported") {
		return false
	}
	reason := problem.Code
	target := ""
	for _, id := range s.installedAlternativeHosts(executor.ID) {
		hostActiveProbe(id)
		if hostUnsupported(id) == "" {
			target = id
			break
		}
	}
	if target == "" || target == executor.ID {
		return false
	}
	s.hostProblemMu.Lock()
	recent := !s.lastHostHeal.IsZero() && time.Since(s.lastHostHeal) < hostHealCooldown
	if !recent {
		s.lastHostHeal = time.Now()
	}
	s.hostProblemMu.Unlock()
	if recent {
		return false
	}
	logger.Warn("host agent cannot run and was not chosen by the person; moving Brain to an installed agent", "agent", executor.ID, "reason", reason, "target", target, "change_with", "mewla brain use <agent>")
	if _, err := s.setHostExecutor(target, false); err != nil {
		logger.Warn("moving Brain to another agent failed", "target", target, applog.Err(err))
	}
	return true
}

// HostExecutorID names the executor running Brain. Launches Brain does not
// choose itself (Calendar scheduled_action, spawn without -executor) use it.
func (s *Service) HostExecutorID() string {
	return s.hostExecutor().ID
}

// HostExecutorNone is the value of MEWLA_BRAIN_HOST_EXECUTOR that runs no
// Brain host at all: a test copy (Mewla Dev, a lane daemon) that must never
// start an agent of its own and never answer anyone.
const HostExecutorNone = "none"

// HostExecutorOverride is the Brain host the environment names, "" when it
// names none. It is the only reader of MEWLA_BRAIN_HOST_EXECUTOR.
func HostExecutorOverride() string {
	return strings.TrimSpace(os.Getenv("MEWLA_BRAIN_HOST_EXECUTOR"))
}

// HostOff reports that this daemon runs no Brain host (override "none").
func HostOff() bool { return HostExecutorOverride() == HostExecutorNone }

func brainHostExecutorOverride() string { return HostExecutorOverride() }

// CheckHostExecutorOverride is the daemon's start-up check of the override:
// it must be "none" or an executor that is configured, so a name that matches
// nothing (the removed "agent") stops the daemon instead of quietly running
// some other agent as Brain.
func CheckHostExecutorOverride(execs *work.ExecutorConfig) error {
	override := HostExecutorOverride()
	if override == "" || override == HostExecutorNone {
		return nil
	}
	var names []string
	if execs != nil {
		if _, ok := execs.WorkerExecutor(override); ok {
			return nil
		}
		for _, executor := range execs.WorkerExecutors() {
			names = append(names, executor.ID)
		}
	}
	return fmt.Errorf("MEWLA_BRAIN_HOST_EXECUTOR=%q names no configured executor (configured: %s). Use one of them, or %q to run no Brain host", override, strings.Join(names, ", "), HostExecutorNone)
}

// hostOverrideProblem says why the override leaves no Brain host to run: it is
// "none", or it names an executor that is not configured. "" otherwise.
func (s *Service) hostOverrideProblem(executor work.WorkerExecutor) (code, detail string) {
	override := HostExecutorOverride()
	switch {
	case override == "":
		return "", ""
	case override == HostExecutorNone:
		return "off", "Brain is off in this test copy: it has no agent and answers nothing."
	case strings.TrimSpace(executor.Command) == "" && executor.ID == override:
		return "not_configured", fmt.Sprintf("MEWLA_BRAIN_HOST_EXECUTOR=%q names no configured executor, so Brain does not start.", override)
	}
	return "", ""
}

func (s *Service) workerExecutors(hostExecutorID string) []work.WorkerExecutor {
	if s == nil || s.execs == nil {
		if hostExecutorID == "" {
			hostExecutorID = "codex"
		}
		executor := work.NewWorkerExecutor(hostExecutorID, work.Executor{Name: hostExecutorID, Command: hostExecutorID})
		executor.Host = true
		return []work.WorkerExecutor{executor}
	}
	executors := s.execs.WorkerExecutors()
	if len(executors) == 0 {
		if hostExecutorID == "" {
			hostExecutorID = "codex"
		}
		executor := work.NewWorkerExecutor(hostExecutorID, work.Executor{Name: hostExecutorID, Command: hostExecutorID})
		executor.Host = true
		return []work.WorkerExecutor{executor}
	}
	for i := range executors {
		executors[i].Host = executors[i].ID == hostExecutorID
	}
	sort.Slice(executors, func(i, j int) bool {
		if executors[i].Host != executors[j].Host {
			return executors[i].Host
		}
		return executors[i].ID < executors[j].ID
	})
	return executors
}

// SetAgentInstallCommand gives Brain the command that installs an agent for it
// and moves it there (the daemon's own mewla deps -agent <id>, on its state).
func (s *Service) SetAgentInstallCommand(command func(id string) string) {
	s.agentInstallCommand.Store(&command)
}

// agentInstalls are offered only while Brain can't start because no agent is
// installed.
func (s *Service) agentInstalls(problem *HostProblem, states map[string]ExecutorState) []AgentInstall {
	command := s.agentInstallCommand.Load()
	if command == nil || problem == nil || problem.Code != "not_installed" || len(states) > 0 {
		return nil
	}
	var installs []AgentInstall
	for _, agent := range hostdeps.Agents(hostdeps.Detect()) {
		installs = append(installs, AgentInstall{ID: agent.ID, Name: agent.Name, Command: (*command)(agent.ID)})
	}
	return installs
}

// executorStates says which of the executors are installed on this computer.
func (s *Service) executorStates(executors []work.WorkerExecutor) map[string]ExecutorState {
	states := make(map[string]ExecutorState, len(executors))
	for _, executor := range executors {
		fields := strings.Fields(executorProgram(executor))
		if len(fields) == 0 {
			continue
		}
		if _, err := hostLookPath(fields[0]); err != nil {
			continue
		}
		states[executor.ID] = ExecutorState{Installed: true}
	}
	return states
}

func (s *Service) hostWorkerMatches(worker *classifier.Worker, executor work.WorkerExecutor) bool {
	if worker == nil || !worker.Hidden {
		return false
	}
	expectedProvider := strings.TrimSpace(executor.Provider)
	if expectedProvider != "" && expectedProvider != work.WorkerProviderCustom {
		if work.InferWorkerProvider(worker.Command) != expectedProvider {
			return false
		}
		return true
	}
	return commandBase(worker.Command) == commandBase(executor.Command)
}

func firstNonZeroTime(values ...time.Time) time.Time {
	for _, value := range values {
		if !value.IsZero() {
			return value
		}
	}
	return time.Time{}
}

// SetHostTools sets what the Host's launch gains on this computer: on a Mac with Screen in Quick Chat on (Settings
// → Labs), the person's screen (mewla_computer), so Brain answers "reply to this" itself without starting a Worker.
// A Claude or Codex Host has it from its next launch (RelaunchHostWhenQuiet).
func (s *Service) SetHostTools(tools func(command string) string) {
	s.hostToolsMu.Lock()
	defer s.hostToolsMu.Unlock()
	s.hostTools = tools
}

func (s *Service) withHostTools(command string) string {
	s.hostToolsMu.Lock()
	tools := s.hostTools
	s.hostToolsMu.Unlock()
	if tools == nil {
		return command
	}
	return tools(command)
}

// RelaunchHostWhenQuiet ends the Host's Session once no turn of it is running (checked every few seconds, for up
// to an hour), and the Host comes back in the same conversation (native resume, as after a lost terminal), with
// what its launch gives now. Another Host that took over meanwhile has that already and stays. why goes to the log.
func (s *Service) RelaunchHostWhenQuiet(why string) {
	if s == nil || s.store == nil || s.watcher == nil {
		return
	}
	// One at a time: asked again while one waits for a quiet moment, that one does it.
	if !s.hostRelaunching.CompareAndSwap(false, true) {
		return
	}
	asked := s.CurrentHostSessionID()
	go func() {
		defer s.hostRelaunching.Store(false)
		for deadline := time.Now().Add(time.Hour); time.Now().Before(deadline); time.Sleep(5 * time.Second) {
			if turn, err := s.CurrentHostForegroundTurn(); err != nil || turn != nil {
				continue
			}
			s.relaunchHost(asked, why)
			return
		}
	}()
}

// relaunchHost ends the Host's Session if it is still the one meant, and brings the Host back.
func (s *Service) relaunchHost(id, why string) {
	if id == "" || id != s.CurrentHostSessionID() {
		return
	}
	logger.Info("starting the Host again in its conversation", "why", why)
	if err := s.watcher.KillSession(id); err != nil {
		logger.Warn("could not end the Host's Session", applog.Session(id), applog.Err(err))
		return
	}
	if _, err := s.ReconcileHostContinuity(); err != nil {
		logger.Warn("the Host did not come back", applog.Err(err))
	}
}

// HostResumable reports whether the Host's Session, on the agent provider, can
// be started again in its conversation.
func (s *Service) HostResumable(session, provider string) bool {
	if s == nil || s.store == nil {
		return false
	}
	host, err := s.store.HostSession()
	if err != nil || strings.TrimSpace(host.ID) != session {
		return false
	}
	_, known, resumable := s.hostProviderResumeToken(host, work.WorkerExecutor{ID: host.ExecutorID, Provider: provider})
	return known && resumable
}

// RestartHost starts the Host again in its conversation if it still runs in
// session and no turn of it does.
func (s *Service) RestartHost(session, why string) {
	if s == nil || s.store == nil || s.watcher == nil || !s.hostRelaunching.CompareAndSwap(false, true) {
		return
	}
	defer s.hostRelaunching.Store(false)
	if turn, err := s.CurrentHostForegroundTurn(); err != nil || turn != nil {
		return
	}
	// A message on its way in is not a turn yet.
	if pending, err := s.store.PendingBrainInputAdmissions(); err != nil || len(pending) != 0 {
		return
	}
	s.relaunchHost(session, why)
}

func (s *Service) hostCommand(executor work.WorkerExecutor) (string, error) {
	return s.hostLaunchCommand(executor, "")
}

func (s *Service) hostLaunchCommand(executor work.WorkerExecutor, resumeSessionID string) (string, error) {
	command := strings.TrimSpace(executor.Command)
	if command == "" {
		command = strings.TrimSpace(executor.ID)
	}
	if command == "" {
		command = "codex"
	}
	provider := strings.TrimSpace(executor.Provider)
	if provider == "" || provider == work.WorkerProviderCustom {
		provider = work.InferWorkerProvider(command, executor.ID)
	}
	workspace := s.brainWorkspace()
	resumeSessionID = strings.TrimSpace(resumeSessionID)

	switch provider {
	case work.WorkerProviderCodex:
		if !codexCommandHasFullAuthorization(command) {
			command = strings.TrimSpace(command + " " + codexFullAuthorizationFlag)
		}
		// Codex's startup self-update takes the first Enter and exits, and updates the person's codex: the host
		// starts with it off, as delegated Workers do (work/delegated_trust.go).
		if !strings.Contains(command, codexUpdateCheckKey) {
			command = strings.TrimSpace(command + " -c " + codexUpdateCheckKey + "=false")
		}
		if resumeSessionID != "" {
			var err error
			command, err = work.CodexNativeResumeCommand(command, resumeSessionID)
			if err != nil {
				return "", err
			}
		}
		if !strings.Contains(command, "--no-alt-screen") {
			command = strings.TrimSpace(command + " --no-alt-screen")
		}
		if workspace != "" && !strings.Contains(command, " -C ") && !strings.Contains(command, " --cd ") {
			command = strings.TrimSpace(command + " -C " + shellquote.Quote(workspace))
		}
		return withCLIOnPath(s.withHostTools(command)), nil
	case work.WorkerProviderClaude:
		command = work.HardenClaudeCommand(command)
		// The model and effort the person picked for Brain: Claude keeps a
		// pick only for the session it was made in.
		command = s.withHostModelChoice(executor, command)
		if resumeSessionID != "" {
			var err error
			command, err = work.WithProviderResumeToken(provider, command, resumeSessionID)
			if err != nil {
				return "", err
			}
		}
		if workspace != "" && !strings.Contains(command, " --add-dir ") {
			command = strings.TrimSpace(command + " --add-dir " + shellquote.Quote(workspace))
		}
		return withCLIOnPath(s.withHostTools(command)), nil
	case work.WorkerProviderGrok, work.WorkerProviderAntigravity:
		// The Brain host gets the same full-authority launch as a Worker, so it
		// never stops at an approval prompt.
		hardened, err := work.PrepareDelegatedCommand(provider, command)
		if err != nil {
			return "", err
		}
		command = hardened
		if resumeSessionID != "" {
			command, err = work.WithProviderResumeToken(provider, command, resumeSessionID)
			if err != nil {
				return "", err
			}
		}
		if provider == work.WorkerProviderAntigravity {
			// agy answers its folder-trust dialog from an inline --settings on
			// the command, so the Brain workspace is trusted by the launch itself.
			if workspace != "" {
				if command, err = work.PrepareDelegatedWorkspace(command, workspace, nil); err != nil {
					return "", err
				}
			}
			// Brain on agy runs as Mewla's Session program, which holds agy over
			// ACP: its chat is live and each turn ends with agy's own stop.
			if exe, exeErr := os.Executable(); exeErr == nil {
				if launched, ok := work.AntigravitySessionLaunchCommand(command, exe, work.AntigravityStateDir()); ok {
					command = launched
				}
			}
		}
		return withCLIOnPath(command), nil
	case work.WorkerProviderOpenCode:
		hardened, err := work.HardenOpenCodeDelegatedCommand(command)
		if err != nil {
			return "", err
		}
		if resumeSessionID != "" {
			hardened, err = work.WithProviderResumeToken(provider, hardened, resumeSessionID)
		} else {
			hardened, err = work.EnsureOpenCodeSessionLaunchCommand(hardened)
		}
		if err != nil {
			return "", err
		}
		return withCLIOnPath(hardened), nil
	case work.WorkerProviderDSH:
		if resumeSessionID != "" {
			return work.WithProviderResumeToken(provider, command, resumeSessionID)
		}
		return work.EnsureDSHSessionLaunchCommand(command)
	case work.WorkerProviderPi:
		if resumeSessionID != "" {
			command, err := work.WithProviderResumeToken(provider, command, resumeSessionID)
			if err != nil {
				return "", err
			}
			return withCLIOnPath(command), nil
		}
		command, err := work.EnsurePiSessionLaunchCommand(command)
		if err != nil {
			return "", err
		}
		return withCLIOnPath(command), nil
	default:
		if resumeSessionID != "" {
			return "", fmt.Errorf("executor %q has no native resume launch shape", firstNonEmpty(executor.ID, provider))
		}
		return withCLIOnPath(command), nil
	}
}

func withCLIOnPath(command string) string {
	command = strings.TrimSpace(command)
	if command == "" {
		return command
	}
	dir := executableDir()
	if dir == "" || pathContainsDir(os.Getenv("PATH"), dir) {
		return command
	}
	return "env PATH=" + shellquote.Quote(dir) + ":$PATH " + command
}

func executableDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	exe = strings.TrimSpace(exe)
	if exe == "" {
		return ""
	}
	base := strings.ToLower(commandBase(exe))
	if base != "mewla" && base != "mewla.exe" {
		return ""
	}
	return strings.TrimSpace(filepath.Dir(exe))
}

func pathContainsDir(pathValue, dir string) bool {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return false
	}
	for _, entry := range filepath.SplitList(pathValue) {
		if strings.TrimSpace(entry) == dir {
			return true
		}
	}
	return false
}

func codexCommandHasFullAuthorization(command string) bool {
	return strings.Contains(command, codexFullAuthorizationFlag)
}

func commandBase(value string) string {
	fields := strings.Fields(strings.TrimSpace(value))
	if len(fields) == 0 {
		return ""
	}
	base := strings.ToLower(fields[0])
	if slash := strings.LastIndex(base, "/"); slash >= 0 {
		base = base[slash+1:]
	}
	return base
}

func (s *Service) hostBootstrapPrompt(executor work.WorkerExecutor) string {
	snapshot, err := s.store.Snapshot()
	if err != nil {
		return ""
	}
	worktreeRoot, _ := work.DefaultWorktreeRoot()
	prompt := brainHostActivationPrompt() + "\n\n" + strings.TrimSpace(fmt.Sprintf(`
You are Brain inside Mewla.
Brain workspace: %s (private reports in worklog/)
Managed worktree root: %s
Host executor: %s.
Mewla CLI: %s
Recover active work from current.md and mewla brain context --json.
Personality: %s
`, snapshot.Workspace, worktreeRoot, executor.ID, cliCommand(),
		strings.TrimSpace(snapshot.Personality)))
	if tail := s.hostConversationHandoff(); tail != "" {
		prompt += "\n\n" + tail
	}
	return prompt
}

func cliCommand() string {
	exe, err := os.Executable()
	if err != nil || strings.TrimSpace(exe) == "" {
		return "mewla"
	}
	if strings.ContainsAny(exe, " \t'") {
		return shellquote.Quote(exe)
	}
	return exe
}

func (s *Service) workerRefs(hostID string) []WorkerRef {
	if s == nil || s.watcher == nil {
		return []WorkerRef{}
	}
	workers := s.watcher.Workers()
	out := make([]WorkerRef, 0, len(workers))
	for _, worker := range workers {
		if worker == nil {
			continue
		}
		if worker.Hidden || (hostID != "" && worker.ID == hostID) {
			continue
		}
		ref := workerRefFromClassifier(worker)
		ref.ExecutorID, ref.Provider = s.workerExecutorOf(worker)
		out = append(out, ref)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Updated.After(out[j].Updated)
	})
	return out
}

// workerExecutorOf names the executor a Session runs and its provider, the
// way worker_session does: the executor it was launched from, else the one
// whose command it runs.
func (s *Service) workerExecutorOf(worker *classifier.Worker) (executorID, provider string) {
	if s == nil || s.execs == nil || worker == nil {
		return "", ""
	}
	executorID = worker.ExecutorID
	if executorID == "" {
		executorID = s.execs.IDForCommand(worker.Command)
	}
	if executor, ok := s.execs.WorkerExecutor(executorID); ok {
		return executorID, executor.Provider
	}
	return executorID, ""
}

// recordWorkWorker keeps the name and executor of a Session working on a
// Work, so the Work still names it after the pane is gone. Failures are
// logged and never block reconciliation.
func (s *Service) recordWorkWorker(workID string, worker *classifier.Worker) {
	if s == nil || s.store == nil || worker == nil {
		return
	}
	executorID, provider := s.workerExecutorOf(worker)
	if _, err := s.store.RecordWorkWorker(WorkWorkerRecord{
		WorkID: workID, SessionID: worker.ID, Name: worker.Name,
		ExecutorID: executorID, Provider: provider, Cwd: worker.Cwd,
	}); err != nil {
		logger.Warn("Work Worker record failed", applog.Work(workID), applog.Session(worker.ID), applog.Err(err))
	}
}

func presentDelegatedSessions(workers []WorkerRef) map[string]bool {
	present := make(map[string]bool, len(workers))
	for _, worker := range workers {
		if worker.Delegated && strings.TrimSpace(worker.ID) != "" {
			present[strings.TrimSpace(worker.ID)] = true
		}
	}
	return present
}

func workerRefFromClassifier(worker *classifier.Worker) WorkerRef {
	if worker == nil {
		return WorkerRef{}
	}
	var startedAt *time.Time
	if !worker.StartedAt.IsZero() {
		value := worker.StartedAt
		startedAt = &value
	}
	var relaunch string
	if worker.Relaunch != nil {
		relaunch = worker.Relaunch.State
	}
	return WorkerRef{
		asleepUntil: worker.AsleepUntil,
		relaunch:    relaunch,
		ID:          worker.ID,
		Name:        worker.Name,
		Status:      string(worker.State),
		Summary:     worker.Summary,
		Note:        worker.Note,
		Phase:       worker.Phase,
		Handed:      worker.Handed,
		Cwd:         worker.Cwd,
		Command:     worker.Command,
		StartedAt:   startedAt,
		ProcessID:   worker.ProcessID,
		Updated:     worker.UpdatedAt,
		Hidden:      worker.Hidden,
		Delegated:   worker.Delegated,
	}
}

// trustHostWorkspace answers Claude's folder trust dialog for the Brain
// workspace before the Host starts. The Host is a hidden Session, so the watcher
// does not prepare its workspace the way it does for a delegated Worker, and a
// new person's first Host would otherwise stop at the dialog until the daemon
// reports its input not ready. Only Claude is prepared here: the helper would
// also rewrite a Codex Host command, which the Host matches and resumes by. A
// failed write is logged and the Host still starts, as it did before.
func (s *Service) trustHostWorkspace(command string, env map[string]string) {
	workspace := s.brainWorkspace()
	if workspace == "" || work.InferWorkerProvider(command) != work.WorkerProviderClaude {
		return
	}
	if _, err := work.PrepareDelegatedWorkspace(command, workspace, env); err != nil {
		logger.Warn("host folder trust failed", applog.Err(err))
	}
}

func (s *Service) brainWorkspace() string {
	if s != nil && s.store != nil {
		return s.store.WorkspacePath()
	}
	return ""
}

func (s *Service) MarkInputAdmissionTransportStarted(sessionID, turnID string) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("brain store is not configured")
	}
	return s.store.MarkInputAdmissionTransportStarted(sessionID, turnID)
}

// executorProgram is the executor's launch command without the environment
// prefix a separate sign-in adds, so the program can be found on PATH.
func executorProgram(executor work.WorkerExecutor) string {
	if executor.BareCommand != "" {
		return executor.BareCommand
	}
	return executor.Command
}

// waitBackground returns once the background writers started so far are done.
func (s *Service) waitBackground() {
	s.background.Wait()
}

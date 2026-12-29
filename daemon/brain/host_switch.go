package brain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/memorysearch"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

// hostStartFailure is why the current Host could not be started, for a cause
// that will not fix itself (a pane that would not launch, a refused
// replacement). A Host that is merely slow to become ready is not one: that is
// reported by the not-ready grace instead.
type hostStartFailure struct {
	Executor string
	Detail   string
	// ExitedAt is set when the Host's program ended soon after it started:
	// the same launch would end the same way, so Mewla waits
	// hostExitRetryAfter before it tries again by itself.
	ExitedAt time.Time
	// Session is the Host Session that ended; Repeats counts the Host
	// Sessions in a row that ended at start the same way (exit status and
	// output). After hostExitRepeats Mewla stops starting it by itself.
	Session string
	Repeats int
	cause   string
}

// hostExitRepeats is how many Host Sessions in a row may end at start the
// same way before Mewla stops starting that agent by itself, until the person
// chooses it again: retrying a launch that keeps failing only hides it.
const hostExitRepeats = 2

// hostExitedAtStartWithin is how soon after it started a Host's program may
// end for that to count as the launch failing, not the Brain stopping later.
const hostExitedAtStartWithin = 2 * time.Minute

// hostExitRetryAfter is how long Mewla waits before starting a Host again by
// itself after its program ended at start. Choosing an agent again (mewla
// brain use, or from the app) tries at once.
var hostExitRetryAfter = 2 * time.Minute

// errHostExitedAtStart is the start failure of a Host whose program ended at
// start; its text is what the person sees.
type errHostExitedAtStart struct{ detail string }

func (e errHostExitedAtStart) Error() string { return e.detail }

// noteHostExitedAtStart records a Host Session whose program ended within
// hostExitedAtStartWithin of starting, with what it printed last, so the
// problem a client shows is the real cause and not the respawn after it.
func (s *Service) noteHostExitedAtStart(id string, executor work.WorkerExecutor, command string, exit watcher.SessionExit) bool {
	if exit.Ran <= 0 || exit.Ran > hostExitedAtStartWithin {
		return false
	}
	detail := exit.Describe(executorProgram(executor))
	cause := exit.Status() + "\x00" + exit.TailLine(12, 1200)
	s.hostProblemMu.Lock()
	defer s.hostProblemMu.Unlock()
	previous := s.hostStartFailure
	if previous != nil && previous.Executor == executor.ID && previous.Session == id {
		return true // this Session's end is already recorded
	}
	repeats := 1
	if previous != nil && previous.Executor == executor.ID && previous.cause == cause {
		repeats = previous.Repeats + 1
	}
	if repeats >= hostExitRepeats {
		detail += fmt.Sprintf(" It ended this way %d times in a row, so Mewla stopped starting it: fix it on this computer and choose %s again, or switch Brain to another agent.", repeats, executor.ID)
	}
	logger.Warn("host exited at start", applog.Session(id), "agent", executor.ID, "ran", exit.Ran.Round(time.Millisecond), "exit", exit.Status(), "repeats", repeats, "command", command, "last_output", exit.TailLine(12, 1200))
	if repeats == hostExitRepeats {
		logger.Error("host ended at start the same way every time; Mewla stopped starting it until it is chosen again", applog.Session(id), "agent", executor.ID, "repeats", repeats)
	}
	s.hostStartFailure = &hostStartFailure{Executor: executor.ID, Detail: detail, ExitedAt: time.Now(), Session: id, Repeats: repeats, cause: cause}
	return true
}

// hostExitedAtStart is the start failure of the Host Session id when its
// program has already ended at start, nil otherwise.
func (s *Service) hostExitedAtStart(id, command string, executor work.WorkerExecutor) error {
	reporter, ok := s.watcher.(interface {
		SessionExitReport(string) (watcher.SessionExit, bool)
	})
	if !ok {
		return nil
	}
	exit, ok := reporter.SessionExitReport(id)
	if !ok || !s.noteHostExitedAtStart(id, executor, command, exit) {
		return nil
	}
	return errHostExitedAtStart{detail: s.currentHostStartFailure(executor.ID).Detail}
}

// hostExitWait is the error that keeps an automatic Host start from running
// the launch that just ended again: until hostExitRetryAfter has passed, and
// for good once it ended the same way hostExitRepeats times in a row.
func (s *Service) hostExitWait(executorID string) error {
	s.hostProblemMu.Lock()
	defer s.hostProblemMu.Unlock()
	failure := s.hostStartFailure
	if failure == nil || failure.Executor != executorID || failure.ExitedAt.IsZero() {
		return nil
	}
	if failure.Repeats < hostExitRepeats && time.Since(failure.ExitedAt) >= hostExitRetryAfter {
		return nil
	}
	return errHostExitedAtStart{detail: failure.Detail}
}

// resolveHostChoice is the part of choosing a Host executor that can be
// answered at once: the executor is configured, not locked by the environment
// and installed here.
func (s *Service) resolveHostChoice(executorID string) (work.WorkerExecutor, error) {
	if s == nil || s.store == nil {
		return work.WorkerExecutor{}, fmt.Errorf("brain store is not configured")
	}
	executorID = strings.TrimSpace(executorID)
	if executorID == "" {
		return work.WorkerExecutor{}, fmt.Errorf("brain host executor is required")
	}
	if locked := brainHostExecutorOverride(); locked != "" && locked != executorID {
		return work.WorkerExecutor{}, ErrExecutorLockedByEnv
	}
	if s.execs == nil {
		return work.WorkerExecutor{}, ErrExecutorNotConfigured
	}
	executor, ok := s.execs.WorkerExecutor(executorID)
	if !ok {
		return work.WorkerExecutor{}, fmt.Errorf("%w: %s", ErrExecutorNotConfigured, executorID)
	}
	return executor, nil
}

// SelectHostExecutor is a person choosing Brain's agent from a client. It does
// what can be answered at once, then returns: an executor that is not
// configured, locked or not installed fails here with its reason, before
// anything changes; otherwise the choice is kept and the projection already
// names the new Host. Starting the new Host takes as long as the agent takes to
// open (seconds, up to a minute for a slow one), so it is left to the Host
// continuity owner (ReconcileHostContinuity), which a caller wakes; its outcome
// reaches clients as snapshots and a HostProblem, not as this call's result.
func (s *Service) SelectHostExecutor(executorID string) (Snapshot, error) {
	executor, err := s.resolveHostChoice(executorID)
	if err != nil {
		return Snapshot{}, err
	}
	if err := s.hostRunnable(executor); err != nil {
		return Snapshot{}, err
	}
	if err := s.store.SetHostExecutorID(executor.ID); err != nil {
		return Snapshot{}, err
	}
	s.noteHostChosen()
	// Another agent is another route for the closure and kind judges.
	s.retryJudgesNow()
	return s.ProjectionSnapshot()
}

// noteHostChosen starts the "Host is coming up" window for a new choice and
// forgets the failure of the previous one.
func (s *Service) noteHostChosen() {
	s.hostProblemMu.Lock()
	defer s.hostProblemMu.Unlock()
	s.hostChangedAt = time.Now()
	s.hostStartFailure = nil
	s.hostNotReadySince = time.Time{}
	s.hostAskedOwn = false
}

// noteHostStartResult records the outcome of one attempt to bring the Host up.
// Transient outcomes (a pane not ready yet, an ownership probe to repeat, an
// agent that cannot run yet) keep their own reporting and never become a start
// failure; success clears it.
func (s *Service) noteHostStartResult(executor work.WorkerExecutor, err error) {
	s.hostProblemMu.Lock()
	defer s.hostProblemMu.Unlock()
	var exited errHostExitedAtStart
	switch {
	case err == nil:
		s.hostStartFailure = nil
	case errors.Is(err, watcher.ErrWorkerInputNotReady),
		errors.Is(err, watcher.ErrOwnershipProbeUnavailable),
		errors.Is(err, ErrHostNotRunnable),
		errors.As(err, &exited):
	case s.hostStartFailure != nil && s.hostStartFailure.Executor == executor.ID && !s.hostStartFailure.ExitedAt.IsZero():
		// What failed after the program ended (its input, its process) says
		// less than how it ended: keep that.
	default:
		s.hostStartFailure = &hostStartFailure{Executor: executor.ID, Detail: err.Error()}
	}
}

// currentHostStartFailure is the recorded failure when it belongs to executor.
func (s *Service) currentHostStartFailure(executorID string) *hostStartFailure {
	s.hostProblemMu.Lock()
	defer s.hostProblemMu.Unlock()
	if s.hostStartFailure == nil || s.hostStartFailure.Executor != executorID {
		return nil
	}
	failure := *s.hostStartFailure
	return &failure
}

// hostStartedSince is the moment the "did not start" grace counts from: the
// later of the daemon starting and the person last choosing a Host.
func (s *Service) hostStartedSince() time.Time {
	s.hostProblemMu.Lock()
	defer s.hostProblemMu.Unlock()
	if s.hostChangedAt.After(processStartedAt) {
		return s.hostChangedAt
	}
	return processStartedAt
}

// The conversation a new Host is told about. The visible chat is Mewla's own
// (the timeline), so it is the same whichever agent held it. The tail is
// bounded: older history stays reachable through memory search.
const (
	hostHandoffMaxRows       = 40
	hostHandoffMaxRowRunes   = 1200
	hostHandoffMaxTotalRunes = 10000
)

// hostConversationHandoff is the private handoff section for a Host that starts
// without the conversation: the recent visible chat, newest last. It is empty
// when there is no chat yet.
func (s *Service) hostConversationHandoff() string {
	if s == nil || s.store == nil {
		return ""
	}
	threadID, err := s.store.ChatThreadID()
	if err != nil || strings.TrimSpace(threadID) == "" {
		return ""
	}
	items, err := s.store.ThreadTimeline(threadID, 200)
	if err != nil {
		return ""
	}
	return formatHostConversationHandoff(items)
}

// formatHostConversationHandoff renders the tail of items (oldest first). Only
// what the person and Brain said is carried: Work cards live in Work state,
// and a summary the provider wrote about itself is not part of the chat.
func formatHostConversationHandoff(items []TimelineItem) string {
	type turn struct{ who, text string }
	var turns []turn
	for _, item := range items {
		if item.Origin == TimelineOriginProvider {
			continue
		}
		who := ""
		switch strings.TrimSpace(item.Kind) {
		case timelineKindUserMessage:
			who = "user"
		case timelineKindAssistantMessage:
			who = "Brain"
		case "":
			switch strings.TrimSpace(item.Role) {
			case "user":
				who = "user"
			case "assistant":
				who = "Brain"
			}
		}
		text := strings.TrimSpace(memorysearch.Redact(item.Body))
		if who == "" || text == "" || work.IsPrivateHostPrompt(text) {
			continue
		}
		turns = append(turns, turn{who, text})
	}
	if len(turns) == 0 {
		return ""
	}
	// Newest first until the budget is spent, then restore the order.
	var lines []string
	total := 0
	trimmed := false
	for index := len(turns) - 1; index >= 0; index-- {
		text := turns[index].text
		if utf8.RuneCountInString(text) > hostHandoffMaxRowRunes {
			text = string([]rune(text)[:hostHandoffMaxRowRunes]) + " …[trimmed]"
		}
		line := turns[index].who + ": " + text
		cost := utf8.RuneCountInString(line)
		if len(lines) >= hostHandoffMaxRows || (len(lines) > 0 && total+cost > hostHandoffMaxTotalRunes) {
			trimmed = true
			break
		}
		lines = append(lines, line)
		total += cost
	}
	for left, right := 0, len(lines)-1; left < right; left, right = left+1, right-1 {
		lines[left], lines[right] = lines[right], lines[left]
	}
	header := "Conversation handoff (private): this Brain conversation continues in a new Host Session because the executor changed or the Session was replaced. Continue the same visible chat in the user's language and keep this handoff private. policies/handoff.md and mewla brain context --json hold Work state; preserve pending Event identities; a Host change does not authorize restarting or polling Workers."
	chat := "Recent visible chat, oldest first:"
	if trimmed {
		chat = "Recent visible chat, oldest first (earlier turns left out):"
	}
	footer := "Older history: mewla memory search \"<words>\" [--from user|brain] [--since 7d], then mewla memory show <id> --around 5. Wait for the next user message or Work Event."
	return strings.Join([]string{header, chat, strings.Join(lines, "\n"), footer}, "\n")
}

// HostExitedAtStart reports an error that says the Host's program ended at
// start; its text says how.
func HostExitedAtStart(err error) bool {
	var exited errHostExitedAtStart
	return errors.As(err, &exited)
}

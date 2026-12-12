package brain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

// ErrHostNotRunnable means Brain's agent cannot run on this computer yet: its
// command is not installed or of an unsupported version. Nothing is
// launched; the host starts once the cause is fixed (see HostRecoveryDue).
var ErrHostNotRunnable = errors.New("brain host agent cannot run yet")

// hostUnsupported says why an installed agent will not run on this computer
// (a version Mewla does not support), "" when nothing is known against it. The
// daemon installs doctor's verdict with SetHostUnsupportedProbe.
var hostUnsupported = func(string) string { return "" }

// SetHostUnsupportedProbe installs doctor's "installed but not runnable" verdict.
func SetHostUnsupportedProbe(probe func(executorID string) string) {
	if probe == nil {
		hostUnsupported = func(string) string { return "" }
		return
	}
	hostUnsupported = probe
}

// hostRunnable reports whether the executor's command is installed and of a
// version Mewla supports. Sign-in is not part of it: Mewla never checks it. A
// host that sits at its own sign-in or first-run screen is reported, with what
// it shows, once it has been open and unready for a while.
func (s *Service) hostRunnable(executor work.WorkerExecutor) error {
	if code, detail := s.hostOverrideProblem(executor); code != "" {
		return fmt.Errorf("%w: %s", ErrHostNotRunnable, detail)
	}
	command := strings.TrimSpace(executor.Command)
	if command == "" {
		command = executor.ID
	}
	fields := strings.Fields(command)
	if len(fields) > 0 {
		if _, err := hostLookPath(fields[0]); err != nil {
			return fmt.Errorf("%w: %s is not installed", ErrHostNotRunnable, fields[0])
		}
	}
	hostActiveProbe(executor.ID)
	if reason := hostUnsupported(executor.ID); reason != "" {
		return fmt.Errorf("%w: %s", ErrHostNotRunnable, reason)
	}
	return nil
}

// HostRecoveryDue reports that Brain has no observed host and its agent can run
// now: the person installed it after Mewla started, so the host should start
// without a restart. A host that is observed, or whose agent
// still cannot run, is not due.
func (s *Service) HostRecoveryDue() bool {
	if s == nil || s.store == nil {
		return false
	}
	executor := s.hostExecutor()
	host, err := s.projectedHostWorker(executor)
	if err != nil {
		return false
	}
	if s.hostObserved(host.ID) {
		if s.hostSessionExited(host.ID) {
			return true
		}
		// A pane that is open but never became ready is retried too: the person
		// may have finished its own screen (a sign-in, a question) since.
		return s.hostActivationStuck()
	}
	return s.hostRunnable(executor) == nil
}

// hostNotReadyGrace is how long a host's pane may stay open and unready before
// the computer says so: a slow agent start is normal for a while.
const hostNotReadyGrace = 60 * time.Second

// noteHostActivation records whether the last host reconcile left the agent open
// but never ready for input (a sign-in prompt, a first-run question), the state
// a person cannot see from the phone. An activation whose delivery is
// ambiguous reached the agent's composer, so the agent was ready: it ends the
// not-ready state as success does. Other failures (a probe to repeat) leave
// it as it was.
func (s *Service) noteHostActivation(err error) {
	s.hostProblemMu.Lock()
	defer s.hostProblemMu.Unlock()
	switch {
	case err == nil, errors.Is(err, ErrHostActivationAmbiguous):
		s.hostNotReadySince = time.Time{}
		s.hostAskedOwn = false
	case errors.Is(err, watcher.ErrWorkerInputNotReady) && s.hostNotReadySince.IsZero():
		s.hostNotReadySince = time.Now()
	}
}

// noteHostActivationAccepted ends the not-ready state once the Host took its
// activation, on whichever path delivered it: a client's new chat or host
// choice delivers it too, and only a reconcile used to end the state.
func (s *Service) noteHostActivationAccepted() {
	s.hostProblemMu.Lock()
	s.hostNotReadySince = time.Time{}
	s.hostAskedOwn = false
	s.hostProblemMu.Unlock()
}

// hostActivationRecorded reports that the current Host Session took its
// activation, as the store records it. Such a Host is past any sign-in or
// first-run screen and answers on its own, so it is not "open but not ready",
// whatever a later check of its screen says.
func (s *Service) hostActivationRecorded() bool {
	if s == nil || s.store == nil {
		return false
	}
	host, err := s.store.HostSession()
	if err != nil || strings.TrimSpace(host.ID) == "" {
		return false
	}
	activation, err := s.store.HostActivation()
	return err == nil && strings.TrimSpace(activation.SessionID) == strings.TrimSpace(host.ID)
}

func (s *Service) hostActivationStuck() bool {
	s.hostProblemMu.Lock()
	defer s.hostProblemMu.Unlock()
	return !s.hostNotReadySince.IsZero()
}

// hostNotReadyProblem names an agent whose pane is open but has not become
// ready for input for a while, with what the agent itself shows there (its
// sign-in screen, a first-run question, an error). Mewla does not guess why.
func (s *Service) hostNotReadyProblem(executor work.WorkerExecutor) *HostProblem {
	asking := s.hostShowsItsOwnQuestion()
	s.hostProblemMu.Lock()
	if asking {
		s.hostAskedOwn = true
	}
	since, answered := s.hostNotReadySince, s.hostAskedOwn && !asking
	s.hostProblemMu.Unlock()
	if since.IsZero() {
		return nil
	}
	if s.hostActivationRecorded() {
		return nil
	}
	// Every agent takes a moment to become ready, so nothing is said before
	// the grace; but an agent whose own question was just answered and that is
	// still not ready is in its own first run (a sign-in link and code next),
	// not starting: said at once, or Chat reads "All quiet" while it waits on
	// the person (12-12 fresh-install walk).
	if time.Since(since) < hostNotReadyGrace && !answered {
		return nil
	}
	return &HostProblem{
		Code:     "not_ready",
		Executor: executor.ID,
		Detail:   fmt.Sprintf("Brain's %s session is open but not ready; Brain continues once it is.", executor.ID) + s.hostScreenTail(),
		SignIn:   s.hostShowsSignIn(),
	}
}

// hostSignInWords are what the agents' own sign-in screens say: Claude Code's
// "Select login method" / "Not logged in · Please run /login" / its OAuth
// link and code, Codex's "Sign in with ChatGPT" / "Provide your own API key".
var hostSignInWords = regexp.MustCompile(`(?i)\b(sign[ -]?in|log[ -]?in|logged in|/login|api key|oauth|authenticat)`)

// hostShowsSignIn reports that the Host's pane shows the agent's own sign-in.
func (s *Service) hostShowsSignIn() bool {
	if s == nil || s.store == nil || s.watcher == nil {
		return false
	}
	host, err := s.store.HostSession()
	if err != nil || strings.TrimSpace(host.ID) == "" {
		return false
	}
	worker := s.watcher.GetWorker(host.ID)
	return worker != nil && hostSignInWords.MatchString(strings.Join(worker.LastLines, "\n"))
}

// hostShowsItsOwnQuestion reports that the Host's pane shows a question of
// the agent's own (a Prompt the person answers on Brain's thread).
func (s *Service) hostShowsItsOwnQuestion() bool {
	if s == nil || s.store == nil || s.watcher == nil {
		return false
	}
	host, err := s.store.HostSession()
	if err != nil || strings.TrimSpace(host.ID) == "" {
		return false
	}
	worker := s.watcher.GetWorker(host.ID)
	return worker != nil && worker.Prompt != nil
}

// hostScreenTailLines and hostScreenTailRunes bound the agent's own words a
// not-ready problem quotes.
const (
	hostScreenTailLines = 4
	hostScreenTailRunes = 320
)

// hostScreenTail is what the Host's agent itself shows last (its sign-in
// screen, an error it printed), as " It shows: …", or "" when nothing is known.
func (s *Service) hostScreenTail() string {
	if s == nil || s.store == nil || s.watcher == nil {
		return ""
	}
	host, err := s.store.HostSession()
	if err != nil || strings.TrimSpace(host.ID) == "" {
		return ""
	}
	worker := s.watcher.GetWorker(host.ID)
	if worker == nil {
		return ""
	}
	var lines []string
	for i := len(worker.LastLines) - 1; i >= 0 && len(lines) < hostScreenTailLines; i-- {
		line := strings.Join(strings.Fields(worker.LastLines[i]), " ")
		if line == "" || strings.Trim(line, "─━-=_│|>›▌ ") == "" {
			continue
		}
		lines = append([]string{line}, lines...)
	}
	if len(lines) == 0 {
		return ""
	}
	text := strings.Join(lines, " / ")
	if runes := []rune(text); len(runes) > hostScreenTailRunes {
		text = string(runes[len(runes)-hostScreenTailRunes:])
	}
	return " It shows: " + text
}

// hostHoldsNoConversation reports that the recorded host never held anything a
// blank replacement could lose: no provider conversation was ever identified and
// no turn was ever admitted to it. A computer rebooted before its first
// message restarts Brain; one with a conversation it cannot resume still refuses.
func (s *Service) hostHoldsNoConversation(host HostSession) bool {
	if strings.TrimSpace(host.ProviderSessionID) != "" || strings.TrimSpace(host.TranscriptPath) != "" {
		return false
	}
	_, hasTurn, err := s.store.Turn(host.ID)
	return err == nil && !hasTurn
}

// hostSessionExited reports a host Session whose program has ended. The
// session host keeps such a Session, with its last screen, so it is still
// observed; the Brain in it is gone all the same.
func (s *Service) hostSessionExited(id string) bool {
	exited, ok := s.watcher.(interface{ SessionExited(string) bool })
	return ok && strings.TrimSpace(id) != "" && exited.SessionExited(id)
}

// hostRestartNoticeTitle and hostRestartNoticeBody are the Chat row a person
// sees when Brain's Session was gone and its conversation could not be resumed.
const (
	hostRestartNoticeTitle = "Brain restarted"
	hostRestartNoticeBody  = "The earlier conversation couldn't be resumed. Brain continues from its workspace notes."
)

// noteHostRestartedFresh tells Chat, once per new Host, that Brain started a
// new conversation because the one it held could not be resumed.
func (s *Service) noteHostRestartedFresh(hostID, executorID string) {
	threadID, err := s.store.ChatThreadID()
	if err != nil || strings.TrimSpace(threadID) == "" {
		logger.Warn("host restarted fresh but there is no Chat thread for the notice", applog.Session(hostID), applog.Err(err))
		return
	}
	if _, err := s.store.AppendTimelineItem(TimelineItem{
		ID:         "brain-restarted:" + hostID,
		ThreadID:   threadID,
		SessionID:  hostID,
		ExecutorID: executorID,
		Role:       "assistant",
		Kind:       timelineKindHostNotice,
		Status:     "warning",
		Title:      hostRestartNoticeTitle,
		Body:       hostRestartNoticeBody,
	}); err != nil {
		logger.Warn("host restarted fresh but the Chat notice failed", applog.Session(hostID), applog.Err(err))
	}
}

// HostState is what a terminal that started Mewla follows while Brain's agent
// comes up (`mewla` on the boot-unit path, where the daemon is the system's):
// the one problem to say, as the phone and the Mac app show it, and whether
// Brain answers.
type HostState struct {
	Problem *HostProblem `json:"problem,omitempty"`
	// Ready: the current Host Session took its activation and nothing is
	// wrong, so Brain answers the person.
	Ready bool `json:"ready"`
}

// HostState reads the host's state as the next brain_snapshot would.
func (s *Service) HostState() HostState {
	if s == nil || s.store == nil {
		return HostState{}
	}
	executor := s.hostExecutor()
	host, err := s.projectedHostWorker(executor)
	if err != nil {
		return HostState{}
	}
	problem := s.projectHostProblem(host, executor)
	return HostState{Problem: problem, Ready: problem == nil && host.ID != "" && s.hostActivationRecorded()}
}

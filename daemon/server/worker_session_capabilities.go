package server

import (
	"path/filepath"
	"strings"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/work"
)

type workerSessionWireCapabilities struct {
	StructuredEvents         bool `json:"structured_events"`
	ModelProfileManaged      bool `json:"model_profile_managed"`
	ModelProfileActiveSwitch bool `json:"model_profile_active_switch"`
	// MessageRewind is set when the Session's own CLI can step the conversation
	// back to an earlier prompt, so editing a message can rewind instead of
	// sending an edited copy as a new message.
	MessageRewind bool `json:"message_rewind"`
	// RemoteChat: the Session runs on another computer and its thread is
	// served here like a local one's (remote_sessions.go).
	RemoteChat bool `json:"remote_chat,omitempty"`
	// Levels says how Mewla performs each thing for this Worker: binding,
	// events, send, approve and interrupt, each one of structured, hook, file,
	// keystroke or none. The app offers an action by its level, not by
	// guessing the agent from its command line.
	Levels map[string]string `json:"levels,omitempty"`
}

type workerSessionWire struct {
	*classifier.Worker
	// Provider is the adapter family of the Worker's executor (claude, codex,
	// grok, ...), empty for a plain terminal. The app presents the Worker by
	// it instead of reading the agent out of the command line.
	Provider string `json:"provider,omitempty"`
	// Approvals are the decisions the agent is waiting on right now.
	Approvals []ApprovalWire `json:"approvals,omitempty"`
	// Asking is one plain sentence of what the Session's permission prompt or
	// approval is for; the command itself stays on the prompt or approval.
	Asking string `json:"asking,omitempty"`
	// Activity is what the agent is doing right now, in its own words (the
	// tool call it started last: "Bash curl -sI https://example.org"), while
	// the Session runs and its agent reports it through its hooks. Absent
	// otherwise; never read off the screen.
	Activity string `json:"activity,omitempty"`
	// ActivityTool and ActivitySummary are Activity's parts: the tool ("Bash")
	// and what it works on ("curl -sI https://example.org"), so the app words
	// the call as its thread's tool row does ("Run curl …").
	ActivityTool    string                        `json:"activity_tool,omitempty"`
	ActivitySummary string                        `json:"activity_summary,omitempty"`
	Capabilities    workerSessionWireCapabilities `json:"capabilities"`
	// FileRun is the run the Session's files open through: its live run, or once that ended, its last one
	// (session_runs.go), so a Done Session's chat still opens what its agent wrote.
	FileRun *sessionFileRunWire `json:"file_run,omitempty"`
	// ComputerOutdated: the computer it runs on has a Mewla too old to give
	// its thread and terminal; updating it there brings them.
	ComputerOutdated bool `json:"computer_outdated,omitempty"`
}

func (s *Server) workerSessionWire(worker *classifier.Worker) *workerSessionWire {
	if worker == nil {
		return nil
	}
	if wire := s.remoteSessionWire(worker); wire != nil {
		return wire
	}
	managed, activeSwitch := s.modelProfileSessionCapabilities(worker.ID)
	if _, own := s.sessionModelsProvider(worker); own != nil {
		// The agent's own menu, offered while this Session can use it.
		managed = true
		activeSwitch = sessionModelsAvailable(own, worker)
	}
	executorID, provider := s.workerExecutor(worker)
	if executorID != worker.ExecutorID {
		named := *worker
		named.ExecutorID = executorID
		worker = &named
	}
	activity := s.agentActivityOf(worker)
	levels := s.agentLevels(worker)
	structured := s.workerSupportsStructuredEvents(worker)
	rewind := s.workerSupportsMessageRewind(worker)
	if shown := work.ShownCommand(worker.Command); shown != worker.Command {
		// The person sees the launch without Mewla's hooks; the Worker keeps it.
		copied := *worker
		copied.Command = shown
		worker = &copied
	}
	return &workerSessionWire{
		Worker:          worker,
		FileRun:         s.sessionFileRun(worker),
		Provider:        provider,
		Approvals:       approvalsOf(worker, s),
		Asking:          s.askingLine(worker),
		Activity:        activity.Line,
		ActivityTool:    activity.Tool,
		ActivitySummary: activity.Summary,
		Capabilities: workerSessionWireCapabilities{
			StructuredEvents:         structured,
			ModelProfileManaged:      managed,
			ModelProfileActiveSwitch: activeSwitch,
			MessageRewind:            rewind,
			Levels:                   levels,
		},
	}
}

// lookupAgent returns the live watcher Agent for sessionID. Missing watcher /
// agent fails closed (nil) so Brain Host capabilities never invent presence.
func (s *Server) lookupWorker(sessionID string) *classifier.Worker {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || s == nil {
		return nil
	}
	if s.getWorkerOverride != nil {
		return s.getWorkerOverride(sessionID)
	}
	if s.watcher == nil {
		return nil
	}
	return s.watcher.GetWorker(sessionID)
}

func (s *Server) hostWorkerWireCapabilities(sessionID string) workerSessionWireCapabilities {
	worker := s.lookupWorker(sessionID)
	if worker == nil {
		return workerSessionWireCapabilities{}
	}
	wire := s.workerSessionWire(worker)
	if wire == nil {
		return workerSessionWireCapabilities{}
	}
	return wire.Capabilities
}

// modelProfileSessionCapabilities reads the authoritative Model Profiles route
// table only. Command/name heuristics must never authorize App actions.
func (s *Server) modelProfileSessionCapabilities(sessionID string) (managed, activeSwitch bool) {
	if s == nil {
		return false, false
	}
	owner := s.modelProfiles()
	if owner == nil {
		return false, false
	}
	caps := owner.SessionRouteCapabilities(sessionID)
	return caps.Managed, caps.ActiveSwitch
}

func (s *Server) workerSessionsWire(workers []*classifier.Worker) []*workerSessionWire {
	if len(workers) == 0 {
		return nil
	}
	out := make([]*workerSessionWire, 0, len(workers))
	for _, worker := range workers {
		if wire := s.workerSessionWire(worker); wire != nil {
			out = append(out, wire)
		}
	}
	return out
}

func (s *Server) workerSupportsStructuredEvents(worker *classifier.Worker) bool {
	return s.structuredProviderForWorker(worker) != ""
}

func (s *Server) structuredProviderForWorker(worker *classifier.Worker) string {
	if worker == nil {
		return ""
	}
	// A real process command outranks the display title. Titles are user-facing
	// and may mention a provider without the shell actually running one.
	provider := work.InferWorkerProvider(worker.Command)
	if strings.TrimSpace(worker.Command) == "" {
		// An ended run keeps no command; the executor it was launched from still
		// names its agent, so its chat stays readable (and its files open from it).
		if s != nil && s.execs != nil {
			if executor, ok := s.execs.WorkerExecutor(worker.ExecutorID); ok && executor.Capabilities.StructuredEvents {
				return executor.Provider
			}
		}
		provider = work.InferWorkerProvider(worker.Name)
	}
	if provider != "" {
		portable := work.NewWorkerExecutor(provider, work.Executor{
			Name:    provider,
			Kind:    provider,
			Command: worker.Command,
		})
		if portable.Capabilities.StructuredEvents {
			return portable.Provider
		}
	}
	if s == nil || s.execs == nil {
		return ""
	}
	for name, configured := range s.execs.ByName {
		if !configuredExecutorMatchesWorker(name, configured, worker) {
			continue
		}
		portable := work.NewWorkerExecutor(name, configured)
		if portable.Capabilities.StructuredEvents {
			return portable.Provider
		}
	}
	return ""
}

func configuredExecutorMatchesWorker(name string, configured work.Executor, worker *classifier.Worker) bool {
	if worker == nil {
		return false
	}
	workerCommand := strings.TrimSpace(worker.Command)
	configuredCommand := strings.TrimSpace(configured.Command)
	if workerCommand != "" && configuredCommand != "" && workerCommand == configuredCommand {
		return true
	}
	workerExecutable := workerCommandExecutable(workerCommand)
	configuredExecutable := workerCommandExecutable(configuredCommand)
	if workerExecutable != "" && workerExecutable == configuredExecutable && !ambiguousWorkerExecutable(workerExecutable) {
		return true
	}
	if workerCommand != "" {
		configuredName := strings.TrimSpace(name)
		if configuredName == "" {
			configuredName = strings.TrimSpace(configured.Name)
		}
		return workerExecutable != "" && workerExecutable == filepath.Base(configuredName)
	}
	configuredName := strings.TrimSpace(name)
	if configuredName == "" {
		configuredName = strings.TrimSpace(configured.Name)
	}
	workerName := strings.TrimSpace(worker.Name)
	if workerName != "" && (workerName == configuredName || workerName == strings.TrimSpace(configured.Name)) {
		return true
	}
	return false
}

func workerCommandExecutable(command string) string {
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) == 0 {
		return ""
	}
	return filepath.Base(strings.Trim(fields[0], `"'`))
}

func ambiguousWorkerExecutable(executable string) bool {
	switch strings.ToLower(strings.TrimSpace(executable)) {
	case "bash", "bun", "deno", "fish", "node", "python", "python3", "sh", "zsh":
		return true
	default:
		return false
	}
}

func (s *Server) workerSupportsMessageRewind(worker *classifier.Worker) bool {
	if worker == nil || work.DSHSessionID(worker.Command) != "" {
		return false
	}
	_, ok := messageRewindProvider(s.structuredProviderForWorker(worker))
	return ok
}

// AgentActivity is what a Worker's agent reports it is doing now: its line
// ("Bash curl -sI https://example.org") and that line's tool and summary.
type AgentActivity struct {
	Line, Tool, Summary string
}

// SetAgentActivity installs the function that says, for one Worker, what its
// agent reports it is doing now.
func (s *Server) SetAgentActivity(activity func(workerID string) AgentActivity) {
	s.mu.Lock()
	s.agentActivityFn = activity
	s.mu.Unlock()
}

// agentActivityOf is what the Worker's agent says it is doing, only while the
// Session is running: a line left from the last turn is not news.
func (s *Server) agentActivityOf(worker *classifier.Worker) AgentActivity {
	if worker == nil || worker.State != classifier.StateRunning {
		return AgentActivity{}
	}
	s.mu.Lock()
	fn := s.agentActivityFn
	s.mu.Unlock()
	if fn == nil {
		return AgentActivity{}
	}
	return fn(worker.ID)
}

// SetAgentLevels installs the function that says, for one Worker, how Mewla
// performs binding, events, send, approve and interrupt.
func (s *Server) SetAgentLevels(levels func(*classifier.Worker) map[string]string) {
	s.mu.Lock()
	s.agentLevelsFn = levels
	s.mu.Unlock()
}

func (s *Server) agentLevels(worker *classifier.Worker) map[string]string {
	s.mu.Lock()
	levels := s.agentLevelsFn
	s.mu.Unlock()
	if levels == nil {
		return nil
	}
	return levels(worker)
}

// workerExecutor names the executor a Worker runs and its provider. A Worker
// started before panes recorded their executor is placed by the configured
// executor that starts the same program; no other source is consulted, so an
// unclaimed command is a plain terminal.
func (s *Server) workerExecutor(worker *classifier.Worker) (executorID, provider string) {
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

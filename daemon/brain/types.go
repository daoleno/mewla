package brain

import (
	"time"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

// ExternalInputDisposition is the result of one exact Brain
// admission attempt. A sender persists this value before acknowledging its own
// transport receipt and must never infer provider acceptance itself.
type ExternalInputDisposition string

const (
	ExternalInputAccepted     ExternalInputDisposition = "accepted"
	ExternalInputNotSubmitted ExternalInputDisposition = "not_submitted"
	ExternalInputUncertain    ExternalInputDisposition = "uncertain"
	ExternalInputPending      ExternalInputDisposition = "pending"
)

type WorkerRef struct {
	// Observation-only facts for placing Work, never lifecycle inputs.
	asleepUntil *time.Time
	relaunch    string
	ID          string `json:"id"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	Summary     string `json:"summary,omitempty"`
	Note        string `json:"-"` // what Mewla says of the turn, for Brain (classifier.Worker.Note)
	Phase       string `json:"phase,omitempty"`
	Handed      string `json:"handed,omitempty"` // classifier.Worker.Handed
	Cwd         string `json:"cwd,omitempty"`
	Command     string `json:"command,omitempty"`
	// ExecutorID and Provider name the executor the Session runs, when Mewla
	// launched it from one.
	ExecutorID string     `json:"executor_id,omitempty"`
	Provider   string     `json:"provider,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	ProcessID  int        `json:"process_id,omitempty"`
	Updated    time.Time  `json:"updated_at"`
	Hidden     bool       `json:"hidden,omitempty"`
	Delegated  bool       `json:"delegated,omitempty"`
}

// HostProblem says why Brain has no running host, so a client shows the
// actual problem instead of waiting for a host that is not coming.
type HostProblem struct {
	// Code is not_installed, unsupported, start_failed, not_started or not_ready.
	Code     string `json:"code"`
	Executor string `json:"executor"`
	Detail   string `json:"detail"`
	// SuggestExecutor is another installed agent, when the host's own cannot
	// run here (not installed, an unsupported version): `mewla brain use <id>`
	// moves Brain to it.
	SuggestExecutor string `json:"suggest_executor,omitempty"`
	// InstalledExecutors are the other configured agents installed on this
	// computer. A client offers to switch Brain's executor
	// only when there is one to switch to.
	InstalledExecutors []string `json:"installed_executors,omitempty"`
	// SignIn: a not_ready agent's own screen asks the person to sign in (log
	// in, a login method, an API key), so the app's one next step is that
	// agent's own sign-in in Brain's terminal. It clears with the problem the
	// moment the agent is ready.
	SignIn bool `json:"sign_in,omitempty"`
}

// AgentInstall is an agent a client offers to install when Brain has none:
// the client starts Command as a terminal Session on this computer, where the
// install and the sign-in run and Brain then moves to the agent.
type AgentInstall struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Command string `json:"command"`
}

// ExecutorState is what a client needs to offer an executor as a choice: only
// an installed agent is one.
type ExecutorState struct {
	Installed bool `json:"installed"`
}

type Snapshot struct {
	Personality string        `json:"personality"`
	CurrentWork []CurrentWork `json:"current_work"`
	OpenWork    []OpenWork    `json:"open_work"`
	// Asks are what Brain needs from the person (asks.go): the open ones, and
	// the newest closed so their cards say how they ended.
	Asks []asks.Ask `json:"asks,omitempty"`
	// TakesEmoji: this computer keeps the person's emoji (brain_react). An app
	// offers them only then.
	TakesEmoji   bool                  `json:"takes_emoji"`
	WorkBacklog  WorkBacklog           `json:"work_backlog"`
	Workers      []WorkerRef           `json:"workers"`
	HostWorker   *WorkerRef            `json:"host_worker,omitempty"`
	HostExecutor *work.WorkerExecutor  `json:"host_executor,omitempty"`
	HostProblem  *HostProblem          `json:"host_problem,omitempty"`
	Executors    []work.WorkerExecutor `json:"executors"`
	// ExecutorStates is each executor's install and sign-in state, by id.
	ExecutorStates map[string]ExecutorState `json:"executor_states,omitempty"`
	// AgentInstalls are the agents this computer can install for Brain, while
	// Brain can't start because no agent is installed here.
	AgentInstalls []AgentInstall `json:"agent_installs,omitempty"`
	// ProviderOutages are the agent families whose model provider is refusing
	// requests right now (a rate limit, an overload, a dropped network). While
	// one lasts Mewla holds the work that depends on it instead of failing it;
	// a client says so in one line in Brain's Chat, and it clears by itself.
	ProviderOutages []watcher.ProviderOutage `json:"provider_outages,omitempty"`
	ChatThreadID    string                   `json:"chat_thread_id,omitempty"`
	Workspace       string                   `json:"workspace,omitempty"`
	WorklogPath     string                   `json:"worklog_path,omitempty"`
	GeneratedAt     time.Time                `json:"generated_at"`
	// HeardUntil is up to when Brain has read what the person said (heardUntil).
	HeardUntil time.Time `json:"-"`
	// Things are what the Works belong to (things.go); LeftOpen names the last
	// closed Work of each thing with none open that is not finished.
	Things   []Thing           `json:"-"`
	LeftOpen map[string]string `json:"-"`
	// Told is what Brain told the person that they have not seen, by Work
	// (told.go); Closed the Works that ended lately, and those told of.
	Told   map[string][]Told `json:"-"`
	Closed []endedWork       `json:"-"`
}

type BrainContext struct {
	ThreadID    string          `json:"thread_id,omitempty"`
	Workspace   string          `json:"workspace,omitempty"`
	WorklogPath string          `json:"worklog_path,omitempty"`
	Notes       []WorkspaceNote `json:"notes"`
	Personality string          `json:"personality,omitempty"`
	CurrentWork []CurrentWork   `json:"current_work"`
	// Asks are what Brain asked of the person that is still open.
	Asks         []asks.Ask            `json:"asks,omitempty"`
	WorkBacklog  WorkBacklog           `json:"work_backlog"`
	Things       []OpenThing           `json:"things"`
	Playbooks    []PlaybookEntry       `json:"playbooks,omitempty"`
	HostWorker   *WorkerRef            `json:"host_worker,omitempty"`
	HostExecutor *work.WorkerExecutor  `json:"host_executor,omitempty"`
	Executors    []work.WorkerExecutor `json:"executors"`
	Workers      []WorkerRef           `json:"workers"`
	// Stale lists open Work nothing live is pending on (kept by the closure
	// judge, a read result, or plain idle) and delegated Sessions left idle
	// with no open Work, for Brain to close or continue (stale.go).
	Stale *StaleList `json:"stale,omitempty"`
	// ProgressJudge is what the progress judge did in the last 24 hours, so
	// Brain and the person can see its count and spend without the log.
	ProgressJudge ProgressJudgeDay `json:"progress_judge"`
	// WatchJudge is what Watch's judgment did in the last 24 hours; absent
	// while Watch is unavailable.
	WatchJudge  *WatchJudgeDay `json:"watch_judge,omitempty"`
	GeneratedAt time.Time      `json:"generated_at"`
}

// WorkspaceNote locates a private Brain note without inlining it; Brain reads
// the file when it is relevant. Over-budget notes need compaction.
type WorkspaceNote struct {
	Path        string `json:"path"`
	Bytes       int64  `json:"bytes"`
	BudgetBytes int64  `json:"budget_bytes"`
	OverBudget  bool   `json:"over_budget,omitempty"`
}

type HousekeepingReport struct {
	Workspace            string          `json:"workspace,omitempty"`
	CurrentPath          string          `json:"current_path"`
	Notes                []WorkspaceNote `json:"notes"`
	UnmanagedPaths       []string        `json:"unmanaged_paths,omitempty"`
	PolicyPaths          []string        `json:"policy_paths"`
	PlaybookPaths        []string        `json:"playbook_paths"`
	WorklogPath          string          `json:"worklog_path"`
	OpenDelegatedWorkers []WorkerRef     `json:"open_delegated_workers"`
	ChangedPaths         []string        `json:"changed_paths"`
	RecommendedNextSteps []string        `json:"recommended_next_steps,omitempty"`
	GeneratedAt          time.Time       `json:"generated_at"`
}

type WorkspaceTree struct {
	Workspace string           `json:"workspace,omitempty"`
	Path      string           `json:"path,omitempty"`
	Entries   []WorkspaceEntry `json:"entries"`
	// Total is how many entries the folder holds (matching the request's
	// query), Folders how many of them are folders: entries come folders first.
	Total   int `json:"total"`
	Folders int `json:"folders"`
	// Next asks for the page after this one; empty when this page ends the folder.
	Next        string    `json:"next,omitempty"`
	GeneratedAt time.Time `json:"generated_at"`
}

type WorkspaceEntry struct {
	Name       string           `json:"name"`
	Path       string           `json:"path"`
	Kind       string           `json:"kind"`
	Size       int64            `json:"size,omitempty"`
	ModifiedAt time.Time        `json:"modified_at,omitempty"`
	Children   []WorkspaceEntry `json:"children,omitempty"`
}

type WorkspaceFile struct {
	DataURL    string    `json:"data_url,omitempty"`
	Name       string    `json:"name"`
	Path       string    `json:"path"`
	Kind       string    `json:"kind"`
	Language   string    `json:"language"`
	Content    string    `json:"content"`
	Size       int64     `json:"size,omitempty"`
	ModifiedAt time.Time `json:"modified_at,omitempty"`
}

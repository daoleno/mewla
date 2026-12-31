package control

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/agentuse"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/browser"
	"github.com/daoleno/mewla/daemon/calendar"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/connections"
	"github.com/daoleno/mewla/daemon/enrollment"
	"github.com/daoleno/mewla/daemon/feed"
	"github.com/daoleno/mewla/daemon/gc"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/memorysearch"
	"github.com/daoleno/mewla/daemon/modelprofiles"
	"github.com/daoleno/mewla/daemon/outsideagents"
	"github.com/daoleno/mewla/daemon/phone"
	"github.com/daoleno/mewla/daemon/platform"
	"github.com/daoleno/mewla/daemon/screen"
	"github.com/daoleno/mewla/daemon/statedir"
	"github.com/daoleno/mewla/daemon/trigger"
	"github.com/daoleno/mewla/daemon/vdisplay"
	"github.com/daoleno/mewla/daemon/watch"
	"github.com/daoleno/mewla/daemon/watcher"
)

const SocketName = "control.sock"

// BrainWorkListOptions are `mewla brain work list`'s -all and -full.
type BrainWorkListOptions struct {
	All  bool `json:"all,omitempty"`
	Full bool `json:"full,omitempty"`
}

type Request struct {
	// Gone ends when the client that asked hangs up (killed, or tired of
	// waiting); set by the server, for what is no use to anyone after that.
	Gone              context.Context               `json:"-"`
	BrowserRequest    *browser.Request              `json:"browser_request,omitempty"`
	ConnectionRequest *connections.Request          `json:"connection_request,omitempty"`
	WatchRequest      *watch.Request                `json:"watch_request,omitempty"`
	ComputersRequest  *computers.Request            `json:"computers_request,omitempty"`
	AgentsRequest     *outsideagents.ControlRequest `json:"agents_request,omitempty"`
	ComputerAction    *screen.AgentAction           `json:"computer_action,omitempty"`
	DisplayAction     *vdisplay.Action              `json:"display_action,omitempty"`
	PhoneAction       *phone.AgentAction            `json:"phone_action,omitempty"`
	// IPhoneAction is one action on the iPhone, through iPhone Mirroring (type "iphone"); its
	// answer is PhoneResult.
	IPhoneAction *phone.AgentAction `json:"iphone_action,omitempty"`
	ProcessID    int                `json:"process_id,omitempty"`
	// Path is what mewla gc why asks about (type "gc_why", when ProcessID is 0).
	Path         string `json:"path,omitempty"`
	ProcessStart string `json:"process_start,omitempty"`
	Type         string `json:"type"`
	Name         string `json:"name,omitempty"`
	Executor     string `json:"executor,omitempty"`
	ExecutorID   string `json:"executor_id,omitempty"`
	Command      string `json:"command,omitempty"`
	Cwd          string `json:"cwd,omitempty"`
	Prompt       string `json:"prompt,omitempty"`
	PromptFile   string `json:"prompt_file,omitempty"`
	Profile      string `json:"profile,omitempty"`
	ProfileID    string `json:"profile_id,omitempty"`
	ConnectionID string `json:"connection_id,omitempty"`
	// FallbackConnectionID is the fallback provider_set_fallback sets ("" clears).
	FallbackConnectionID string                                 `json:"fallback_connection_id,omitempty"`
	ModelID              string                                 `json:"model_id,omitempty"`
	ReasoningEffort      string                                 `json:"reasoning_effort,omitempty"`
	ModelIDs             []string                               `json:"model_ids,omitempty"`
	ProviderConnection   *modelprofiles.ProviderConnectionInput `json:"provider_connection,omitempty"`
	Runtime              *modelprofiles.ThreadRuntimeChoice     `json:"runtime,omitempty"`
	Generation           int64                                  `json:"generation,omitempty"` // internal CAS only; ignored on Provider activate
	Operation            string                                 `json:"operation,omitempty"`
	WorkerID             string                                 `json:"worker_id,omitempty"`
	Client               string                                 `json:"client,omitempty"`
	Credential           string                                 `json:"credential,omitempty"`
	Status               string                                 `json:"status,omitempty"`
	Phase                string                                 `json:"phase,omitempty"`
	Attention            string                                 `json:"attention,omitempty"`
	Summary              string                                 `json:"summary,omitempty"`
	TaskClass            string                                 `json:"task_class,omitempty"`
	EventKind            string                                 `json:"event_kind,omitempty"`
	DetailsJSON          string                                 `json:"details_json,omitempty"`
	LeaseSeconds         int                                    `json:"lease_seconds,omitempty"`
	ProgressEventID      string                                 `json:"progress_event_id,omitempty"`
	TurnID               string                                 `json:"turn_id,omitempty"`
	EventID              string                                 `json:"event_id,omitempty"`
	HandlingID           string                                 `json:"handling_id,omitempty"`
	ProviderTurnID       string                                 `json:"provider_turn_id,omitempty"`
	Text                 string                                 `json:"text,omitempty"`
	// EchoID and Apply are mewla brain claim-echo's: the stored echo row the
	// admission (ID) claims, and whether to write it (otherwise a dry run).
	EchoID string `json:"echo_id,omitempty"`
	Apply  bool   `json:"apply,omitempty"`
	// Plan is mewla brain backfill-head's: the plan id a dry run returned,
	// which -apply writes only while it is still the plan.
	Plan string `json:"plan,omitempty"`
	// ProviderCommand is one of the agent's own slash commands (worker_send:
	// /compact), typed outside any Turn.
	ProviderCommand      string                              `json:"provider_command,omitempty"`
	Submit               bool                                `json:"submit,omitempty"`
	Hidden               bool                                `json:"hidden,omitempty"`
	Force                bool                                `json:"force,omitempty"`
	ID                   string                              `json:"id,omitempty"`
	Revision             int64                               `json:"revision,omitempty"`
	Minutes              int                                 `json:"minutes,omitempty"`
	Actor                string                              `json:"actor,omitempty"`
	Reason               string                              `json:"reason,omitempty"`
	EnrollmentOpen       *bool                               `json:"enrollment_open,omitempty"`
	EnrollmentCode       string                              `json:"enrollment_code,omitempty"`
	CalendarItem         *calendar.Item                      `json:"calendar_item,omitempty"`
	Trigger              *trigger.Trigger                    `json:"trigger,omitempty"`
	BrainWork            *brain.Work                         `json:"brain_work,omitempty"`
	Thing                brain.ThingRef                      `json:"thing,omitzero"`
	BrainWorkEvent       *brain.WorkEvent                    `json:"brain_work_event,omitempty"`
	BrainWorkDisposition *brain.WorkReviewDispositionRequest `json:"brain_work_disposition,omitempty"`
	WorkID               string                              `json:"work_id,omitempty"`
	// BrainWorkList asks brain_work_list for the compact listing (what
	// `mewla brain work list` prints), so terminal Work and objectives are
	// left out by the daemon instead of shipped whole and dropped by the CLI.
	BrainWorkList *BrainWorkListOptions `json:"brain_work_list,omitempty"`
	// Computer starts the Worker on another of the person's computers (worker
	// spawn -computer); its Work stays here.
	Computer string `json:"computer,omitempty"`
	// CallerSession is the Mewla Session the CLI runs in (MEWLA_WORKER_ID): a
	// managed identity, Brain or one of its Workers, not a person's shell.
	CallerSession string `json:"caller_session,omitempty"`
	// Caller marks a command another computer runs here, or a Worker another
	// computer started here (MEWLA_CALLER, "computer:<name>"). It gets no
	// -force, pairing, device, consent or rules writes, and reaches no further
	// computer; a Session on this computer does all of those. Cooperative: a process that
	// clears its environment is not stopped by it.
	Caller     string   `json:"caller,omitempty"`
	WorkFields []string `json:"work_fields,omitempty"`
	// WorkWaitUntil is when the named wait a work update sets ends (-until).
	WorkWaitUntil     *time.Time                        `json:"work_wait_until,omitempty"`
	Service           *watcher.ManagedServiceDescriptor `json:"service,omitempty"`
	ServiceID         string                            `json:"service_id,omitempty"`
	ServiceGeneration string                            `json:"service_generation,omitempty"`
	// FeedAction is what "feed" does: show, again, on or off.
	FeedAction   string             `json:"feed_action,omitempty"`
	TunnelAction string             `json:"tunnel_action,omitempty"`
	ServiceUnit  string             `json:"service_unit,omitempty"`
	Memory       *MemoryRequest     `json:"memory,omitempty"`
	AgentEvent   *AgentEventRequest `json:"agent_event,omitempty"`
	ApprovalID   string             `json:"approval_id,omitempty"`
	// ApprovalBasis is what an answer relied on (the brief sentence that
	// authorizes an approved action); worker_approve from Brain requires it.
	ApprovalBasis string `json:"approval_basis,omitempty"`
	OptionID      string `json:"option_id,omitempty"`
	// PromptID names the pane prompt worker_answer is composed for. A menu
	// prompt takes PromptChoice, the number of the option; a choice prompt
	// takes PromptAnswers, a JSON array with one {"selected":[zero-based
	// option indexes],"other":"text"} per question.
	PromptID      string          `json:"prompt_id,omitempty"`
	PromptChoice  int             `json:"prompt_choice,omitempty"`
	PromptAnswers json.RawMessage `json:"prompt_answers,omitempty"`
	// PromptEscalate hands a blocked action Brain holds to the user instead of
	// answering it; the reason goes in ApprovalBasis.
	PromptEscalate bool `json:"prompt_escalate,omitempty"`
	// Version is the version daemon_upgrade restarts onto: the installed
	// executable must report it.
	Version string `json:"version,omitempty"`
}

// AgentEventRequest carries one agent hook call to the daemon. Payload is the
// agent's own JSON, read from the hook's stdin and passed through untouched.
type AgentEventRequest struct {
	// Source names the agent whose hook fired.
	Source string `json:"source"`
	// WorkerID is the Worker the hook ran under (MEWLA_WORKER_ID), when the
	// environment carries it.
	WorkerID string `json:"worker_id,omitempty"`
	// Env is the part of the hook's environment that names the Worker's own
	// scratch (MEWLA_BUILD_TMPDIR and MEWLA_WORKER_RESOURCE_UNIT); the daemon
	// checks it against the scratch directory's ownership marker.
	Env     map[string]string `json:"env,omitempty"`
	Payload json.RawMessage   `json:"payload"`
	// Quick asks for an answer that waits for nobody: one that would is
	// answered Hold, and the hook asks again without it.
	Quick bool `json:"quick,omitempty"`
}

// MemoryRequest is a memory_search (Query, From, Since, Until, Limit) or
// memory_show (ID, Around) call over Brain chat.
type MemoryRequest struct {
	Query  string    `json:"query,omitempty"`
	From   string    `json:"from,omitempty"`
	Since  time.Time `json:"since,omitempty"`
	Until  time.Time `json:"until,omitempty"`
	Limit  int       `json:"limit,omitempty"`
	ID     string    `json:"id,omitempty"`
	Around int       `json:"around,omitempty"`
}

type PersistenceOutcome string

const (
	PersistenceApplied        PersistenceOutcome = "applied"
	PersistenceVerifiedAbsent PersistenceOutcome = "verified_absent"
	PersistenceUnknown        PersistenceOutcome = "unknown"
)

type PairingInfo struct {
	// MacLAN is set only by the daemon managed by the Mac app's LaunchAgent.
	MacLAN          *bool     `json:"mac_lan,omitempty"`
	Token           string    `json:"token"`
	ExpiresAt       time.Time `json:"expires_at"`
	DaemonID        string    `json:"daemon_id"`
	DaemonPublicKey string    `json:"daemon_public_key"`
	// ShortLinks says the daemon serves /p/<token> for this computer's browser.
	ShortLinks bool `json:"short_links,omitempty"`
}

type Response struct {
	Browser     *browser.Response     `json:"browser,omitempty"`
	Connections *connections.Response `json:"connections,omitempty"`
	// Feed answers "feed": the person's daily cards.
	Feed           *feed.View                   `json:"feed,omitempty"`
	Watch          *watch.Response              `json:"watch,omitempty"`
	Computers      *computers.Result            `json:"computers,omitempty"`
	Agents         *outsideagents.ControlResult `json:"agents,omitempty"`
	AgentUse       *agentuse.Status             `json:"agent_use,omitempty"`
	ComputerResult *screen.AgentResult          `json:"computer_result,omitempty"`
	DisplayResult  *vdisplay.Result             `json:"display_result,omitempty"`
	// ScreenList answers "screen_list": what Screen lists, the agents'
	// displays and the pages left for the person.
	ScreenList        []vdisplay.Info                  `json:"screen_list,omitempty"`
	PhoneResult       *phone.AgentResult               `json:"phone_result,omitempty"`
	ResourceTelemetry *watcher.MachineResourceSnapshot `json:"resource_telemetry,omitempty"`
	Daemon            *DaemonStatus                    `json:"daemon,omitempty"`
	OK                bool                             `json:"ok"`
	HookOutput        string                           `json:"hook_output,omitempty"`
	Hold              bool                             `json:"hold,omitempty"`
	Approvals         []Approval                       `json:"approvals,omitempty"`
	Error             *Error                           `json:"error,omitempty"`
	Worker            *Worker                          `json:"worker,omitempty"`
	// LeaseCapped answers "worker_progress": the report asked for a lease
	// longer than the cap (24 h) and it was cut to it; Worker.LeaseSeconds is
	// what applies.
	LeaseCapped          bool                                     `json:"lease_capped,omitempty"`
	Workers              []Worker                                 `json:"workers,omitempty"`
	WorkerReceipt        *WorkerReceipt                           `json:"worker_receipt,omitempty"`
	Executor             *Executor                                `json:"executor,omitempty"`
	Executors            []Executor                               `json:"executors,omitempty"`
	Context              any                                      `json:"context,omitempty"`
	ScreenCapability     *screen.Capability                       `json:"screen_capability,omitempty"`
	Housekeeping         any                                      `json:"housekeeping,omitempty"`
	EchoRepair           *brain.StoredEchoRepair                  `json:"echo_repair,omitempty"`
	HeadRepair           *brain.HeadRepair                        `json:"head_repair,omitempty"`
	BrainHost            *brain.HostState                         `json:"brain_host,omitempty"`
	Playbooks            any                                      `json:"playbooks,omitempty"`
	Text                 string                                   `json:"text,omitempty"`
	Workspace            string                                   `json:"workspace,omitempty"`
	CalendarItem         *calendar.Item                           `json:"calendar_item,omitempty"`
	CalendarItems        []calendar.Item                          `json:"calendar_items,omitempty"`
	Trigger              *trigger.View                            `json:"trigger,omitempty"`
	Triggers             []trigger.View                           `json:"triggers,omitempty"`
	Devices              []auth.DeviceInfo                        `json:"devices,omitempty"`
	RemovedDevices       []auth.RemovedDevice                     `json:"removed_devices,omitempty"`
	Enrollments          []enrollment.Request                     `json:"enrollments,omitempty"`
	EnrollmentWindow     *enrollment.Window                       `json:"enrollment_window,omitempty"`
	Pairing              *PairingInfo                             `json:"pairing,omitempty"`
	PersistenceOutcome   PersistenceOutcome                       `json:"persistence_outcome,omitempty"`
	PersistenceDurable   *bool                                    `json:"persistence_durable,omitempty"`
	Confirmation         string                                   `json:"confirmation,omitempty"`
	TurnID               string                                   `json:"turn_id,omitempty"`
	BrainWork            *brain.Work                              `json:"brain_work,omitempty"`
	BrainWorks           []brain.Work                             `json:"brain_work_items,omitempty"`
	BrainWorkEvent       *brain.WorkEvent                         `json:"brain_work_event,omitempty"`
	BrainWorkEvents      []brain.WorkEvent                        `json:"brain_work_events,omitempty"`
	BrainWorkTranscripts []brain.WorkTranscriptLink               `json:"brain_work_transcripts,omitempty"`
	Providers            *modelprofiles.ProviderCatalogProjection `json:"providers,omitempty"`
	LocalProviders       []modelprofiles.LocalProvider            `json:"local_providers,omitempty"`
	ProviderUsage        *modelprofiles.ConnectionUsage           `json:"provider_usage,omitempty"`
	ThreadRuntime        *modelprofiles.ThreadRuntimeSelection    `json:"thread_runtime,omitempty"`
	SessionRoute         *modelprofiles.WireSessionSnapshot       `json:"session_route,omitempty"`
	Binding              *modelprofiles.WireBinding               `json:"binding,omitempty"`
	ServiceTunnel        *watcher.ServiceTunnel                   `json:"service_tunnel,omitempty"`
	ServiceSnapshot      *watcher.SessionServiceSnapshot          `json:"service_snapshot,omitempty"`
	Service              *watcher.ManagedServiceDescriptor        `json:"service,omitempty"`
	MemoryHits           []memorysearch.Hit                       `json:"memory_hits,omitempty"`
	MemoryMessages       []memorysearch.Message                   `json:"memory_messages,omitempty"`
	// After runs once the response has been written to the caller (the
	// daemon restarting only after it said it will).
	After func() `json:"-"`
	// Why is mewla gc why's answer (type "gc_why").
	Why *gc.Why `json:"why,omitempty"`
}

// DaemonStatus is a running daemon's identity as the daemon itself reports it
// (control request "daemon_status"), so a caller can tell whose process and
// which executable owns the control socket without inspecting the process table.
type DaemonStatus struct {
	PID        int    `json:"pid"`
	Executable string `json:"executable"`
	Version    string `json:"version,omitempty"`
	// Addr is the address the daemon serves HTTP on.
	Addr string `json:"addr,omitempty"`
	// Started is when this process image started: a daemon that restarted
	// itself in place keeps its PID but not this.
	Started time.Time `json:"started,omitzero"`
}

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type WorkerReceipt struct {
	WorkID      lifecycle.WorkID         `json:"work_id"`
	Admission   lifecycle.AdmissionState `json:"admission"`
	OwnsAttempt bool                     `json:"owns_attempt"`
}

type Worker struct {
	ID                  string     `json:"id"`
	Name                string     `json:"name"`
	Status              string     `json:"status"`
	Summary             string     `json:"summary,omitempty"`
	Phase               string     `json:"phase,omitempty"`
	Attention           string     `json:"attention,omitempty"`
	TaskClass           string     `json:"task_class,omitempty"`
	EventKind           string     `json:"event_kind,omitempty"`
	DetailsJSON         string     `json:"details_json,omitempty"`
	NeedsAttention      bool       `json:"needs_attention,omitempty"`
	LastProgressAt      *time.Time `json:"last_progress_at,omitempty"`
	ExpectedNextCheckAt *time.Time `json:"expected_next_check_at,omitempty"`
	// AsleepUntil is set while the agent sleeps within its running turn by its
	// own choice (Codex's Persistent mode): at work, only quiet.
	AsleepUntil  *time.Time `json:"asleep_until,omitempty"`
	LeaseSeconds int        `json:"lease_seconds,omitempty"`
	// Handed is classifier.Worker.Handed: "waiting" or "not_sent".
	Handed     string     `json:"handed,omitempty"`
	Cwd        string     `json:"cwd,omitempty"`
	Command    string     `json:"command,omitempty"`
	ExecutorID string     `json:"executor_id,omitempty"`
	UpdatedAt  time.Time  `json:"updated_at,omitempty"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
	Hidden     bool       `json:"hidden,omitempty"`
	Delegated  bool       `json:"delegated,omitempty"`
	// Computer is the other computer this Worker runs on; LentTo the computer
	// whose Brain owns this Worker running here.
	Computer   string `json:"computer,omitempty"`
	LentTo     string `json:"lent_to,omitempty"`
	ComputerID string `json:"computer_id,omitempty"`
	LentID     string `json:"lent_id,omitempty"`
	// ComputerQuietSince is when Computer was last heard from, while it is
	// not connected.
	ComputerQuietSince *time.Time `json:"computer_quiet_since,omitempty"`
	// PromptID is the id of the blocking prompt open in the Worker's terminal,
	// the one `mewla worker answer -prompt` takes. PromptUnidentified says why
	// a dialog that is open has none.
	PromptID           string `json:"prompt_id,omitempty"`
	PromptUnidentified string `json:"prompt_unidentified,omitempty"`
}

// Approval is a decision a Worker's agent is waiting on. Each option carries
// the agent's own id; a decision names one of them.
type Approval struct {
	ID       string `json:"id"`
	WorkerID string `json:"worker_id"`
	Kind     string `json:"kind,omitempty"`
	Tool     string `json:"tool,omitempty"`
	Summary  string `json:"summary,omitempty"`
	// Does is the agent's own line for what the call is for.
	Does string `json:"does,omitempty"`
	// Route says who answers now: "brain" first for a delegated Worker's
	// blocked action, "user" once Brain escalated or did not answer.
	Route   string           `json:"route,omitempty"`
	Options []ApprovalOption `json:"options"`
}

// ApprovalOption is one answer the agent offers.
type ApprovalOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Scope string `json:"scope,omitempty"`
}

type ExecutorCapabilities struct {
	InteractiveTTY   bool `json:"interactive_tty"`
	StructuredEvents bool `json:"structured_events"`
}

type Executor struct {
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Provider     string               `json:"provider"`
	Command      string               `json:"command,omitempty"`
	Capabilities ExecutorCapabilities `json:"capabilities"`
	Host         bool                 `json:"host,omitempty"`
	// Models and ReasoningLevels are what the installed agent says it takes,
	// only in the answer to "brain_executors". Missing when it does not say;
	// OffersError is why.
	Models          []ExecutorModel `json:"models,omitempty"`
	ReasoningLevels []string        `json:"reasoning_levels,omitempty"`
	OffersError     string          `json:"offers_error,omitempty"`
}

// ExecutorModel is one model an agent lists: the id to pass as -model, and the
// levels to pass as -reasoning.
type ExecutorModel struct {
	ID              string   `json:"id"`
	Name            string   `json:"name,omitempty"`
	ReasoningLevels []string `json:"reasoning_levels,omitempty"`
}

type Handler interface {
	HandleControlRequest(Request) Response
}

// DefaultSocketPath is the daemon's control socket: control.sock in the state
// directory's run folder, or a short name for it when that path is too long
// for a unix socket (platform.SocketPath).
func DefaultSocketPath(stateDir string) (string, error) {
	runDir, err := RunDir(stateDir)
	if err != nil {
		return "", err
	}
	return platform.SocketPath(filepath.Join(runDir, SocketName)), nil
}

// RunDir is the state directory's run folder, where the daemon's lifecycle
// locks live. It is never derived from the control socket, which may sit in
// the shared short socket directory.
func RunDir(stateDir string) (string, error) {
	if stateDir == "" {
		// A Session started by a daemon with its own state directory talks to
		// that daemon, not to the one in the home directory.
		stateDir = strings.TrimSpace(os.Getenv("MEWLA_STATE_DIR"))
	}
	if stateDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		stateDir = statedir.Default(home)
	}
	return filepath.Join(stateDir, "run"), nil
}

func ErrorResponse(code, message string) Response {
	return Response{
		OK: false,
		Error: &Error{
			Code:    code,
			Message: message,
		},
	}
}

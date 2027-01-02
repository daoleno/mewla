package server

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/answered"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/deviceaudit"

	"github.com/google/uuid"

	"github.com/daoleno/mewla/daemon/addressbook"
	"github.com/daoleno/mewla/daemon/agentuse"
	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/attachment"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/browser"
	"github.com/daoleno/mewla/daemon/calendar"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/clientaddr"
	"github.com/daoleno/mewla/daemon/codexctl"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/connections"
	"github.com/daoleno/mewla/daemon/diag"
	"github.com/daoleno/mewla/daemon/enrollment"
	"github.com/daoleno/mewla/daemon/ghosttyvt"
	"github.com/daoleno/mewla/daemon/livetext"
	"github.com/daoleno/mewla/daemon/modelprofiles"
	"github.com/daoleno/mewla/daemon/outsideagents"
	"github.com/daoleno/mewla/daemon/pairlink"
	"github.com/daoleno/mewla/daemon/phone"
	"github.com/daoleno/mewla/daemon/phonedata"
	"github.com/daoleno/mewla/daemon/push"
	"github.com/daoleno/mewla/daemon/screen"
	"github.com/daoleno/mewla/daemon/screencast"
	skillmgmt "github.com/daoleno/mewla/daemon/skills"
	"github.com/daoleno/mewla/daemon/stats"
	"github.com/daoleno/mewla/daemon/stills"
	"github.com/daoleno/mewla/daemon/terminal"
	"github.com/daoleno/mewla/daemon/trigger"
	"github.com/daoleno/mewla/daemon/usage"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/whatsnew"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/gorilla/websocket"
	"github.com/oklog/ulid/v2"
)

const maxCodexAssetBytes = 6 << 20
const codexConversationSubscriptionInterval = 220 * time.Millisecond
const maxUploadFileBytes int64 = 2 << 30
const maxUploadStoreBytes int64 = 8 << 30
const uploadNameHeader = "X-Mewla-Upload-Name"
const maxUploadNameBytes = 1024
const maxUploadNameHeaderBytes = maxUploadNameBytes * 3
const uploadRetention = 7 * 24 * time.Hour

type uploadLimits struct {
	fileBytes  int64
	storeBytes int64
	retention  time.Duration
}

func productionUploadLimits() uploadLimits {
	return uploadLimits{
		fileBytes:  maxUploadFileBytes,
		storeBytes: maxUploadStoreBytes,
		retention:  uploadRetention,
	}
}

// upgrader negotiates permessage-deflate when the client offers it: snapshots
// and transcripts are JSON and markdown, which shrink several times over a
// phone or proxy link.
var upgrader = websocket.Upgrader{
	CheckOrigin:       func(r *http.Request) bool { return true },
	EnableCompression: true,
}

type notificationPusher interface {
	SetRegistration(deviceID, token, serverRef string)
	ForgetDevice(deviceID string)
	NotifyWorker(kind string, notice push.WorkerNotice) error
	NotifyScheduledResult(title, status, threadID, resultID, text string) error
}

// deviceInfoPusher is a pusher that keeps what a device says about itself:
// its platform and whether it wants strong calendar alerts.
type deviceInfoPusher interface {
	SetDevice(deviceID, platform, locale, zone string, strongAlerts bool)
}

// notificationRecorder is how the server tells Watch what the phone did with
// notifications, and which ones it held back. It is optional.
type notificationRecorder interface {
	NotificationSuppressed(kind, workerID, title, body, reason string)
	NotificationResponse(id, action string, at time.Time)
	NotificationEngaged(action, workerID string)
}

// Server handles WebSocket connections from the Mewla mobile app.
type Server struct {
	// What Session pages keep in localStorage (session_page_store.go).
	pageStores sessionPageStores

	releaseMail func(context.Context) error
	// liveText holds the replies streaming to the Brain host (Brain Chat's
	// live text); nil, or off, shows none.
	liveText *livetext.Hub
	// liveAdmitted keeps the replies once seen to be the Brain host's main
	// thread, so a later transcript line never takes a showing reply back.
	liveAdmitted sync.Map
	// liveShown keeps, by reply and stream key (liveShownKey), the body a live row last showed: a row
	// whose next text cannot be read as that text grown shows it again rather
	// than going away for a tick.
	liveShown sync.Map
	// gitTouches keeps what each Session's recent calls said, for the worktree its Git review follows.
	gitTouches gitTouchCache
	// sessionActionsOverride stands in for reading a Session's transcript; a test seam.
	sessionActionsOverride func(targetID string) []work.ConversationAction
	browsers               *browser.Manager
	displays               Displays
	stills                 *stills.Book
	pageNews               pageNews
	screen                 *screen.Service
	// viewers counts the open Screen and display views (a person watching or
	// holding a screen): an update waits for them (Viewers).
	viewers            atomic.Int64
	standbyDevices     sync.Map // one prepared display per paired device
	screenLoopbackOnly bool
	// videoReady says whether this computer can encode agents' displays as
	// video (screencast.EncoderReady); tests replace it.
	videoReady  func() error
	phone       *phone.Manager
	phoneData   *phonedata.Manager
	phonePing   time.Duration // the phone's ping interval; zero is the default
	connections *connections.Manager
	// comics makes a moment in Chat into a comic (comics.go); nil has none.
	comics Comics
	// feed is the person's daily cards (feed.go); nil has none.
	feed Feed
	// genuiImages finds cards' pictures (genui_images.go).
	genuiImages     *imageFinder
	genuiImagesOnce sync.Once
	auth            *auth.Manager
	watcher         *watcher.Watcher
	watchSwitch     WatchSwitch
	quickScreen     QuickScreen
	// glanceFiles are the files Quick Chat's glances made, which a drop may remove (quick_screen.go).
	glanceMu    sync.Mutex
	glanceFiles map[string]bool
	// quickScreenTold is the Screen in Quick Chat state the apps were last told (QuickScreenChanged, glanceMu).
	quickScreenTold []byte
	terminal        *terminal.Manager
	hostTerminal    *terminal.HostBackend // opens session host Sessions; SetVersion names the daemon to the host
	terminalTarget  func(id string) (watcher.TerminalTarget, error)
	pusher          notificationPusher
	// pushes sends what pusher is asked off the event loop, in order (push_sender.go); nil until Run.
	pushes         *pushSender
	deviceHook     func(timeZone, locale string)
	personHook     func()
	notifications  notificationRecorder
	appStates      map[*websocket.Conn]string
	doneNotified   map[string]bool        // Work ID -> its done push already went out this run
	workerPushed   map[string]*workerPush // Worker -> its last blocked or failed push; see worker_push_dedupe.go
	workerPushPath string
	// sessionRuns: each Session run's folder, so an ended run's files still open (session_runs.go).
	sessionRuns *sessionRuns
	// drafts: the Sessions whose composer holds the person's unsent text (person_hold.go).
	drafts        sessionDrafts
	workerPushNow func() time.Time
	// promptHolds are delegated Sessions' open prompts, Brain's before they
	// are the person's (prompt_hold.go). holdAfter and brainAnswers replace the
	// clock's timer and Brain's state in tests.
	promptHolds       map[string]*promptHold
	holdAfter         func(time.Duration, func())
	brainAnswers      func() bool
	stats             *stats.Collector
	work              *work.Store
	execs             *work.ExecutorConfig
	brain             *brain.Service
	holdsCache        holdsCache
	resourceSampler   *watcher.ResourceSampler
	oomGuard          bool
	profiles          *modelprofiles.Owner
	calendar          *calendar.Store
	calendarScheduler *calendar.Scheduler
	computers         *computers.Manager
	// Workers across computers: the threads kept here of this computer's
	// Workers elsewhere (remote_sessions.go), and those given to the owners
	// of the ones that run here (lent_sessions.go).
	remoteThreads  *remoteThreads
	remoteTerminal *remoteTerminalBackend
	lentThreads    lentThreads
	lentTerminals  lentTerminals
	// lentTerminalBackend opens those views in a test; nil is the host's.
	lentTerminalBackend        terminal.Backend
	lentFiles                  lentFiles
	openRequests               openRequestsCache
	outsideAgents              *outsideagents.Manager
	outsideAgentsDoor          http.Handler
	computerName               string
	agentUse                   *agentuse.Service
	grantRequests              GrantRequests
	whatsNew                   *whatsnew.Store
	daemonUpdater              DaemonUpdater
	agentKeeper                AgentKeeper
	version                    string
	providerConversationLoader func(reader *work.ProviderConversationReader, workerID string) (work.CodexConversation, error)
	// brainTickObserve, when set by a test, hears what each Brain-scoped
	// subscription tick did; see the brainTick constants.
	brainTickObserve           func(brainTick)
	promptPaneOverride         PanePrompts
	answerClaudeChoiceOverride func(workerID string, questions []watcher.ClaudeChoiceQuestion, answers []watcher.ClaudeChoiceAnswer) error
	rewindMessageOverride      func(workerID string, request watcher.MessageRewindRequest) error
	rewound                    rewoundMessages
	// stopped holds the Stop lines of each Session's thread
	// (stopped_commands.go).
	stopped                      stoppedCommandsLog
	sendInputOverride            func(workerID, text string) error
	sendInputWithReceiptOverride func(workerID, text, receipt string) error
	sendActionOverride           func(workerID, action string) error
	killSessionOverride          func(workerID string) error
	probeSessionOverride         func(workerID string) (watcher.SessionPresence, error)
	// promptSuggestionOverride stands in for watcher.PromptSuggestion in tests.
	promptSuggestionOverride func(string) string
	getWorkerOverride        func(workerID string) *classifier.Worker
	// modelSetBudget replaces sessionModelSetBudget (tests: the refusal without its 16 s).
	modelSetBudget time.Duration
	// skillsMutationExecuteOverride / pluginMutationExecuteOverride replace the
	// production executor in handler tests so ownership and cancellation can be
	// proven without touching real Plugin or Skill state.
	skillsMutationExecuteOverride func(ctx context.Context, command skillmgmt.MutationCommand, options skillmgmt.MutationExecutionOptions) (skillmgmt.MutationExecution, error)
	pluginMutationExecuteOverride func(ctx context.Context, command skillmgmt.PluginMutationCommand, options skillmgmt.MutationExecutionOptions) (skillmgmt.MutationExecution, error)
	// codexLiveDial opens the live native Codex app-server control surface for
	// a Session's control socket. Nil (tests, legacy embedded sessions) keeps
	// SetThreadRuntime on the route-only path. Production New installs the
	// codexctl client.
	codexLiveDial              func(ctx context.Context, socketPath string) (codexctl.LiveControl, error)
	brainSnapshotBroadcastHook func(payload map[string]any)
	live                       liveHub // live state, see live_state.go
	uploadDir                  string
	uploadStore                *attachment.Store
	// firstMessageSend submits a create_session's first message once the agent is ready (tests replace it).
	firstMessageSend           func(workerID, command, text string) error
	sessionFileWorkerLoader    func(workerID string) *classifier.Worker
	sessionFileCapabilityClock func() time.Time
	authRevocationUnsubscribe  func()
	runtimeClosing             bool
	terminalCleanup            terminalCleanupOwner
	tlsConfig                  *tls.Config
	transportPin               string
	addresses                  *addressbook.Store
	directEndpoints            func() []DirectEndpoint
	linkRoute                  func() (LinkRoute, bool)
	private                    *privateListeners
	enrollments                *enrollment.Manager
	enrollmentObserver         func(enrollment.Request)
	webUIFiles                 fs.FS
	// webPort is the port this daemon listens on (0 until it binds): a
	// loopback web UI is this daemon's only on it.
	webPort atomic.Int32

	workSubID                   int
	workSub                     <-chan work.Event
	calendarSubID               int
	triggers                    *trigger.Engine
	triggerSubID                int
	triggerSub                  <-chan trigger.Trigger
	deleteTrigger               func(id string) error
	calendarSub                 <-chan calendar.Event
	brainWorkSubID              int
	brainWorkSub                <-chan brain.WorkChange
	brainHostRecovery           chan struct{}
	signalSystemStartupComplete bool
	// logChanges makes a failure that repeats on every tick one line, and its end another.
	logChanges applog.Changes
	// brainHostReconcileFailed: the last Host continuity pass failed, so the
	// pass that ends the failure is broadcast too.
	brainHostReconcileFailed atomic.Bool
	workerFeed               workerFeed
	codexThread              func(sessionID string) string

	// hostBlockSignature is the blocked state and prompt of the Brain host that
	// the last brain_snapshot carried, so only a change in it is broadcast.
	// handleWatcherEvent runs on one goroutine and is its only user.
	hostBlockSignature string

	clients    map[*websocket.Conn]*authenticatedClient
	active     map[*websocket.Conn]string
	outboxes   map[*websocket.Conn]*clientOutbox
	inputLanes sessionInputLanes
	keyLanes   sessionInputLanes
	codexSubs  map[*websocket.Conn]map[string]codexConversationSubscription
	// conversationHolds keeps what ended subscriptions sent, for their device to resume.
	conversationHolds conversationHolds
	// turnPool keeps TURN credentials asked for ahead of a view (turn_pool.go).
	turnPool turnPool
	// relayRoute is the one TURN transport a view's computer gathers through (relay_route.go).
	relayRoute         relayRoute
	skillsInventories  map[*websocket.Conn]skillsInventoryRequest
	skillsMutations    map[*websocket.Conn]skillsMutationRequest
	skillsInspects     map[*websocket.Conn]skillsInspectRequest
	pluginsInventories map[*websocket.Conn]pluginsInventoryRequest
	pluginsMutations   map[*websocket.Conn]pluginsMutationRequest
	pluginRuntime      skillmgmt.PluginRuntime
	mu                 sync.Mutex
	enrollmentRateMu   sync.Mutex
	refusals           refusalLog
	enrollmentRates    map[string][]time.Time
	auditDedupe        deviceAuditDedupe
	deviceAuditOn      atomic.Bool
	agentLevelsFn      func(*classifier.Worker) map[string]string
	agentActivityFn    func(workerID string) AgentActivity
	agentApprovals     AgentApprovals
	// sessionModels are the agents' own model menus by provider (session_models.go).
	sessionModels map[string]SessionModels
	// answered is the answered-request ledger (answered_requests.go);
	// prompts tracks open screen prompts for it.
	answered *answered.Ledger
	prompts  promptWatch
	// afterPromptLeft runs a prompt's check once it has stayed off the
	// screen for the grace; nil is time.AfterFunc. Tests run it themselves.
	afterPromptLeft func(grace time.Duration, check func())
}

// SetReleaseMail releases every address the agents hold, which deleting the
// Mewla account does first.
func (s *Server) SetReleaseMail(release func(context.Context) error) {
	s.releaseMail = release
}

// SetTLSConfig enables identity-bound TLS alongside local HTTP.
func (s *Server) SetTLSConfig(config *tls.Config) {
	s.tlsConfig = config
}

// SetTransportPin is the SPKI SHA-256 of this computer's transport key: a
// device header bound to it ("pin:") was made inside TLS pinned to this key.
func (s *Server) SetTransportPin(pin string) {
	s.transportPin = strings.ToLower(strings.TrimSpace(pin))
}

func (s *Server) SetCalendar(store *calendar.Store, scheduler *calendar.Scheduler) {
	s.calendar, s.calendarScheduler = store, scheduler
	if store != nil {
		s.calendarSubID, s.calendarSub = store.Subscribe()
	}
}

func (s *Server) closeEventSubscriptions() {
	if s.work != nil && s.workSub != nil {
		s.work.Unsubscribe(s.workSubID)
	}
	if s.calendar != nil && s.calendarSub != nil {
		s.calendar.Unsubscribe(s.calendarSubID)
	}
	if s.triggers != nil && s.triggerSub != nil {
		s.triggers.Store().Unsubscribe(s.triggerSubID)
	}
	if s.brain != nil && s.brainWorkSub != nil {
		s.brain.UnsubscribeWork(s.brainWorkSubID)
	}
}

type codexConversationSubscription struct {
	cancel     context.CancelFunc
	generation string
	// end ends it for a reason: a socket gone or a resume on another socket
	// keeps what it sent for its device (conversationHolds).
	end func(cause error)
}

type authenticatedClient struct {
	deviceID string
	mewlaApp bool
	revoked  atomic.Bool
}

type terminalCleanupState uint8

const (
	terminalCleanupOpen terminalCleanupState = iota
	terminalCleanupDraining
	terminalCleanupClosed
)

type terminalCleanupOwner struct {
	mu      sync.Mutex
	state   terminalCleanupState
	running int
	drained chan struct{}
	execute func(cleanup func())
}

func (o *terminalCleanupOwner) Submit(cleanup func()) {
	if cleanup == nil {
		return
	}
	o.mu.Lock()
	if o.state != terminalCleanupOpen {
		o.mu.Unlock()
		panic("terminal cleanup submitted after draining began")
	}
	if o.drained == nil {
		o.drained = make(chan struct{})
	}
	o.running++
	execute := o.execute
	o.mu.Unlock()
	go func() {
		defer o.finish()
		if execute != nil {
			execute(cleanup)
			return
		}
		cleanup()
	}()
}

func (o *terminalCleanupOwner) finish() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.running--
	if o.state == terminalCleanupDraining && o.running == 0 {
		o.state = terminalCleanupClosed
		close(o.drained)
	}
}

func (o *terminalCleanupOwner) Drain() {
	o.mu.Lock()
	if o.drained == nil {
		o.drained = make(chan struct{})
	}
	if o.state == terminalCleanupOpen {
		o.state = terminalCleanupDraining
		if o.running == 0 {
			o.state = terminalCleanupClosed
			close(o.drained)
		}
	}
	drained := o.drained
	o.mu.Unlock()
	<-drained
}

type clientDetachWork struct {
	conn *websocket.Conn
}

// New creates a WebSocket server.
func New(authManager *auth.Manager, w *watcher.Watcher, pusher *push.Client, sc *stats.Collector, workStore *work.Store, execs *work.ExecutorConfig, brainService *brain.Service) *Server {
	uploadDir := ""
	if authManager != nil {
		uploadDir = filepath.Join(authManager.StorageDir(), "uploads")
	}
	hostTerminal := &terminal.HostBackend{}
	remoteTerminal := &remoteTerminalBackend{}
	if w != nil {
		remoteTerminal.pane = w
	}
	srv := &Server{
		auth:               authManager,
		watcher:            w,
		hostTerminal:       hostTerminal,
		remoteTerminal:     remoteTerminal,
		terminal:           terminal.NewManager(hostTerminal, remoteTerminal),
		stats:              sc,
		work:               workStore,
		execs:              execs,
		brain:              brainService,
		brainHostRecovery:  make(chan struct{}, 1),
		videoReady:         screencast.EncoderReady,
		resourceSampler:    watcher.NewResourceSampler(),
		uploadDir:          uploadDir,
		workerPushPath:     workerPushPath(authManager),
		sessionRuns:        newSessionRuns(authManager),
		uploadStore:        &attachment.Store{Dir: uploadDir},
		clients:            make(map[*websocket.Conn]*authenticatedClient),
		active:             make(map[*websocket.Conn]string),
		appStates:          make(map[*websocket.Conn]string),
		outboxes:           make(map[*websocket.Conn]*clientOutbox),
		codexSubs:          make(map[*websocket.Conn]map[string]codexConversationSubscription),
		skillsInventories:  make(map[*websocket.Conn]skillsInventoryRequest),
		skillsMutations:    make(map[*websocket.Conn]skillsMutationRequest),
		skillsInspects:     make(map[*websocket.Conn]skillsInspectRequest),
		pluginsInventories: make(map[*websocket.Conn]pluginsInventoryRequest),
		pluginsMutations:   make(map[*websocket.Conn]pluginsMutationRequest),
		pluginRuntime:      skillmgmt.NewPluginRuntime(),
		enrollmentRates:    make(map[string][]time.Time),
	}
	if brainService != nil {
		srv.brainWorkSubID, srv.brainWorkSub = brainService.SubscribeWork()
		// A Session the person has open or has typed in is never torn down under them.
		brainService.SetPersonHolds(srv.personHold)
	}
	srv.sessionModels = map[string]SessionModels{work.WorkerProviderDSH: dshSessionModels{}}
	srv.codexLiveDial = func(ctx context.Context, socketPath string) (codexctl.LiveControl, error) {
		return codexctl.Open(ctx, socketPath, codexctl.DialOptions{})
	}
	if workStore != nil {
		srv.workSubID, srv.workSub = workStore.Subscribe()
	}
	if authManager != nil {
		srv.authRevocationUnsubscribe = authManager.SubscribeRevocations(
			srv.revokeAuthenticatedDevice,
		)
	}
	if pusher != nil {
		// A nil *push.Client in the interface would pass every nil check.
		srv.pusher = pusher
	}
	srv.terminal.SetCleanupSubmitter(srv.terminalCleanup.Submit)
	srv.terminalTarget = srv.openableTerminal
	srv.turnPool.fetched = srv.relayRoute.warm
	return srv
}

type clientMessage struct {
	// SessionIDs on brain_session_works: the Sessions whose Work to name.
	SessionIDs []string `json:"session_ids"`
	// Told on brain_told_seen: by Work, the replies about it the person saw.
	Told map[string][]string `json:"told"`
	// ReplyTo on send_input: the piece of Brain's thread the message answers;
	// on brain_react the piece Emoji goes on.
	ReplyTo *work.ConversationReplyTo `json:"reply_to"`
	Emoji   string                    `json:"emoji"`
	// SaysNews on brain_work_read: this app sends brain_told_seen itself.
	SaysNews          bool                 `json:"says_news"`
	ConnectionRequest *connections.Request `json:"connection_request"`
	DSHAnswer         json.RawMessage      `json:"dsh_answer"`
	DSHAfterRev       *int64               `json:"dsh_after_rev"`
	ChoiceAnswer      json.RawMessage      `json:"choice_answer"`
	PromptAnswer      json.RawMessage      `json:"prompt_answer"`
	MessageRewind     json.RawMessage      `json:"message_rewind"`
	ServiceID         string               `json:"service_id"`
	ServiceGeneration string               `json:"service_generation"`
	TunnelAction      string               `json:"tunnel_action"`
	Type              string               `json:"type"`
	RequestID         string               `json:"request_id"`
	// HasDraft: session_draft, whether the Session's composer holds unsent text.
	HasDraft bool   `json:"has_draft"`
	WorkerID string `json:"worker_id"`
	// Computer is a paired computer's daemon id: a file preview names a file there instead of a Session's.
	Computer       string          `json:"computer"`
	TargetID       string          `json:"target_id"`
	Cwd            string          `json:"cwd"`
	Worktree       string          `json:"worktree"`        // git requests: the worktree of the repository to act on
	RepositoryOnly bool            `json:"repository_only"` // git_diff_status: only whether cwd is a repository
	Command        string          `json:"command"`
	Name           string          `json:"name"`
	StartedAt      json.RawMessage `json:"started_at"`
	SessionID      string          `json:"session_id"`
	Text           string          `json:"text"`
	// WorkID on send_input to Brain: the Work the person attached in Brain
	// chat. Brain receives the message framed with it; the person's bubble
	// shows their words and the Work's title (brain/work_input.go).
	WorkID string `json:"work_id"`
	// FeedCardID is the feed card the message is about.
	FeedCardID           string                  `json:"feed_card_id"`
	SnoozeUntil          *time.Time              `json:"snooze_until,omitempty"`
	SnoozeSeconds        int64                   `json:"snooze_seconds,omitempty"`
	Key                  string                  `json:"key"`
	OptionID             string                  `json:"option_id"`
	Data                 string                  `json:"data"`
	Body                 string                  `json:"body"`
	Action               string                  `json:"action"`
	PushToken            string                  `json:"push_token"`
	Platform             string                  `json:"platform"`
	StrongAlerts         *bool                   `json:"strong_alerts"`
	SnoozeMinutes        int                     `json:"snooze_minutes"`
	NotificationID       string                  `json:"notification_id"`
	AppState             string                  `json:"app_state"`
	OccurredAtMS         int64                   `json:"occurred_at_ms"`
	ServerRef            string                  `json:"server_ref"`
	TimeZone             string                  `json:"time_zone"`
	Locale               string                  `json:"locale"`
	Cols                 int                     `json:"cols"`
	Rows                 int                     `json:"rows"`
	Col                  int                     `json:"col"`
	Row                  int                     `json:"row"`
	Lines                int                     `json:"lines"`
	Scroll               bool                    `json:"scroll,omitempty"`
	Since                *terminal.HistoryCursor `json:"since,omitempty"`
	ProcessID            int                     `json:"process_id"`
	Path                 string                  `json:"path"`
	FileGeneration       string                  `json:"file_generation"`
	ID                   string                  `json:"id"`
	Project              string                  `json:"project"`
	Frontmatter          map[string]interface{}  `json:"frontmatter"`
	BaseMtime            string                  `json:"base_mtime"`
	Prompt               string                  `json:"prompt"`
	Executor             string                  `json:"executor"`
	ExecutorID           string                  `json:"executor_id"`
	Client               string                  `json:"client"`
	AdapterID            string                  `json:"adapter_id"`
	Personality          string                  `json:"personality"`
	Done                 bool                    `json:"done"`
	CalendarItem         *calendar.Item          `json:"calendar_item"`
	Revision             int64                   `json:"revision"`
	ConversationScopeKey string                  `json:"conversation_scope_key"`
	// FirstEvents, on codex_conversation_subscribe, asks for the thread's first
	// snapshot in two parts: the newest FirstEvents events, then the rest as
	// the next revision's delta (codexConversationFirstPage).
	FirstEvents int `json:"first_events,omitempty"`
	// LiveText, on codex_conversation_subscribe, says the client takes Brain
	// Chat's live text: partial reply rows, stream_key and the body_from /
	// body_append short form of a delta's bodies.
	LiveText bool `json:"live_text,omitempty"`
	// PromptSuggestion asks a conversation subscription for the next prompt
	// Claude suggests (prompt_suggestion.go).
	PromptSuggestion bool `json:"prompt_suggestion,omitempty"`
	// ResumeGeneration and ResumeRevision, on codex_conversation_subscribe,
	// are the generation of the subscription this device had on its last
	// socket and the revision it holds: the daemon goes on from there when it
	// can (codex_conversation_resumed), else sends the snapshot.
	ResumeGeneration string `json:"resume_generation,omitempty"`
	ResumeRevision   int64  `json:"resume_revision,omitempty"`
	// MaxEdge asks codex_asset for a picture no longer than this on its long
	// side (attachment.FitImage): a thread's row, not the full-size viewer.
	MaxEdge            int                                    `json:"max_edge,omitempty"`
	Attachments        []attachment.File                      `json:"attachments"`
	Generation         int64                                  `json:"generation"`
	Limit              int                                    `json:"limit"`
	WorkspaceAfter     string                                 `json:"page_after,omitempty"`  // brain_workspace_tree's cursor; not "after": brain_history_page's is a number
	WorkspaceFilter    string                                 `json:"name_filter,omitempty"` // brain_workspace_tree: only the names holding it
	Operation          string                                 `json:"operation"`
	Scope              string                                 `json:"scope"`
	SkillAgents        []string                               `json:"agents"`
	SkillID            string                                 `json:"skill_id"`
	SkillRoot          string                                 `json:"root_path"`
	SkillCanonical     string                                 `json:"canonical_path"`
	SkillAllowedRoot   string                                 `json:"allowed_root"`
	Source             string                                 `json:"source"`
	SkillName          string                                 `json:"skill_name"`
	Ref                string                                 `json:"ref"`
	PluginID           string                                 `json:"plugin_id"`
	PluginCopyID       string                                 `json:"plugin_copy_id"`
	PluginName         string                                 `json:"plugin_name"`
	PluginHost         string                                 `json:"plugin_host"`
	PluginSource       string                                 `json:"plugin_source"`
	PluginVersion      string                                 `json:"plugin_version"`
	PluginRevision     string                                 `json:"plugin_revision"`
	ProfileID          string                                 `json:"profile_id"`
	ConnectionID       string                                 `json:"connection_id"`
	FallbackID         string                                 `json:"fallback_connection_id"`
	ModelID            string                                 `json:"model_id"`
	ModelIDs           []string                               `json:"model_ids"`
	ReasoningEffort    string                                 `json:"reasoning_effort"`
	Runtime            *modelprofiles.ThreadRuntimeChoice     `json:"runtime"`
	Credential         string                                 `json:"credential"`
	ProviderConnection *modelprofiles.ProviderConnectionInput `json:"provider_connection"`
	GitRepoRoot        string                                 `json:"repo_root"`
	GitPaths           []string                               `json:"paths"` // also session_file_exists' paths
	GitPatch           string                                 `json:"patch"`
	GitMessage         string                                 `json:"message"`
	GitSHA             string                                 `json:"sha"`
	GitBranch          string                                 `json:"branch"`
	GitCreate          bool                                   `json:"create"`
	GitSkip            int                                    `json:"skip"`
	GitUndo            []gitDiscardUndo                       `json:"undo"`
}

// Handler exposes the daemon's complete origin as one transport boundary.
// LAN, tunnels, reverse proxies, and Mewla Relay all use this same handler so
// /ws and the HTTP streaming routes cannot drift between transports.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	webUI := s.webUIHandler()
	mux.HandleFunc("/ws", s.handleWS)
	mux.Handle("/browser", s.appRoute(webUI, http.HandlerFunc(s.handleBrowser)))
	mux.Handle("/screen", s.appRoute(webUI, http.HandlerFunc(s.handleScreen)))
	mux.HandleFunc("/screen/viewer", s.handleScreenViewer)
	mux.HandleFunc("/display", s.handleDisplay)
	mux.HandleFunc("/display/viewer", s.handleDisplayViewer)
	mux.HandleFunc("/display/standby", s.handleDisplayStandby)
	mux.HandleFunc("/display/picture", s.handleDisplayPicture)
	mux.HandleFunc("/plugins/oauth/callback", func(w http.ResponseWriter, r *http.Request) {
		if s.connections == nil {
			http.Error(w, "Plugins unavailable", http.StatusServiceUnavailable)
			return
		}
		s.connections.BrowserOAuthCallback(w, r, s.webUIAdmitted(r))
	})
	mux.Handle("/resources", s.appRoute(webUI, http.HandlerFunc(s.handleResourceTelemetryHTTP)))
	mux.HandleFunc(widgetSnapshotPath, s.handleWidgetSnapshot) // live: read-only widget snapshot
	mux.HandleFunc("/pair", s.handlePair)
	mux.HandleFunc("/p/", s.handleShortPairLink)
	mux.HandleFunc("/enrollment/request", s.handleEnrollmentRequest)
	mux.HandleFunc("/enrollment/status", s.handleEnrollmentStatus)
	mux.HandleFunc("/enrollment/pending", s.handleEnrollmentPending)
	mux.HandleFunc("/enrollment/window", s.handleEnrollmentWindow)
	mux.HandleFunc("/enrollment/approve", s.handleEnrollmentApprove)
	mux.HandleFunc("/auth-check", s.handleAuthCheck)
	mux.HandleFunc("/devices", s.handleDevices)
	mux.HandleFunc("/computer", s.handleComputer)
	mux.HandleFunc(computers.DirectPath, s.handleComputerDirect)
	mux.HandleFunc("/computers/invite", s.handleComputersInvite)
	mux.HandleFunc("/computers/rules", s.handleComputerRules)
	mux.HandleFunc("/computers/allow", s.handleComputerAllow)
	mux.HandleFunc("/computers", s.handleComputers)
	mux.HandleFunc("/agents", s.handleAgents)
	mux.HandleFunc("/usage", s.handleUsage)
	mux.HandleFunc("/genui", s.handleGenui)
	mux.HandleFunc("/comics", s.handleComics)
	mux.Handle("/feed", s.appRoute(webUI, http.HandlerFunc(s.handleFeed)))
	mux.HandleFunc("/mcp", s.handleMCP)
	mux.HandleFunc("/agent-use", s.handleAgentUse)
	mux.HandleFunc("/watch", s.handleWatch)
	mux.HandleFunc("/quick-screen", s.handleQuickScreen)
	mux.HandleFunc("/quick-screen/read", s.handleQuickScreenRead)
	mux.HandleFunc("/brain/grant-request", s.handleGrantRequest)
	mux.HandleFunc("/agent-updates", s.handleAgentUpdates)
	mux.HandleFunc("/daemon-update", s.handleDaemonUpdate)
	mux.HandleFunc("/daemon-update/terminals", s.handleRestartTerminals)
	mux.HandleFunc("/phone", s.handlePhone)
	mux.HandleFunc("/iphone", s.handleIPhone)
	mux.HandleFunc("/phone/device", s.handlePhoneDevice)
	mux.HandleFunc(phoneDataPath, s.handlePhoneData)
	mux.Handle("/friends", s.appRoute(webUI, http.HandlerFunc(s.handleFriends)))
	mux.HandleFunc("/upload", s.handleUpload)
	mux.HandleFunc("/session-file-capability", s.handleSessionFileCapability)
	mux.HandleFunc("/session-file", s.handleSessionFileBinary)
	mux.HandleFunc("/session-page-grant", s.handleSessionPageGrant)
	mux.HandleFunc(sessionPagePrefix, s.handleSessionPage)
	mux.HandleFunc("/health", s.handleHealth)
	mux.Handle("/", webUI)
	return withCORS(mux)
}

// RunWithReady starts the HTTP server and calls onReady only after the TCP
// listener has been acquired successfully.
func (s *Server) RunWithReady(ctx context.Context, addr string, onReady func()) error {
	defer s.closeEventSubscriptions()
	tcp, err := net.Listen("tcp", addr)
	if err != nil {
		s.shutdownAuthenticatedClients()
		s.terminalCleanup.Drain()
		return err
	}
	if s.connections != nil {
		if bound, ok := tcp.Addr().(*net.TCPAddr); ok {
			s.connections.SetLoopbackPort(bound.Port)
		}
	}
	if bound, ok := tcp.Addr().(*net.TCPAddr); ok {
		s.webPort.Store(int32(bound.Port))
	}
	var listener net.Listener = tcp
	if s.tlsConfig != nil {
		listener = &tlsHTTPListener{Listener: tcp, config: s.tlsConfig.Clone()}
	}
	runtimeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.startLive(runtimeCtx) // live state
	go s.warmHistoryIndex(runtimeCtx)
	srv := &http.Server{Handler: s.Handler()}

	var runtime sync.WaitGroup
	runtime.Add(7)
	s.pushes = newPushSender()
	go func() { defer runtime.Done(); s.pushes.run(runtimeCtx) }()
	s.resumePromptHolds()
	go func() { defer runtime.Done(); s.runResourceTelemetry(runtimeCtx) }()
	go func() { defer runtime.Done(); s.runBrainHostContinuity(runtimeCtx) }()
	go func() { defer runtime.Done(); s.runPrivateListeners(runtimeCtx) }()
	go func() {
		defer runtime.Done()
		s.broadcastEvents(runtimeCtx)
	}()
	go func() {
		defer runtime.Done()
		s.runBrainSessionReconcile(runtimeCtx)
	}()
	go func() { defer runtime.Done(); s.runWorkerFeedReconcile(runtimeCtx) }()

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-runtimeCtx.Done()
		s.shutdownAuthenticatedClientsFor(context.Cause(runtimeCtx))
		_ = srv.Shutdown(context.Background())
	}()

	if onReady != nil {
		onReady()
	} else {
		logger.Info("mewla listening", slog.String("addr", listener.Addr().String()))
	}
	serveErr := srv.Serve(listener)
	cancel()
	<-shutdownDone
	runtime.Wait()
	s.terminalCleanup.Drain()
	return serveErr
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	if !websocket.IsWebSocketUpgrade(r) {
		if _, ok := s.authenticateRequest(w, r, "mewla-probe"); !ok {
			return
		}
		s.writeJSONWithAssertion(w, http.StatusOK, "mewla-probe", s.probeAnswer(r, map[string]any{
			"ok":                true,
			"daemon_id":         s.auth.DaemonID(),
			"daemon_public_key": s.auth.PublicKeyHex(),
		}))
		return
	}
	device, ok := s.authenticateRequest(w, r, "mewla-connect")
	if !ok {
		return
	}
	app := clientAppFromRequest(r)
	if err := s.auth.RecordClientApp(device.ID, app); err != nil {
		wsLogger.Warn("could not keep the app version", applog.Err(err), slog.String("device", device.ID))
	}

	conn, err := upgrader.Upgrade(w, r, websocketAuthResponseHeader(r))
	if err != nil {
		wsLogger.Warn("websocket upgrade failed", applog.Err(err), slog.String("addr", r.RemoteAddr), slog.String("device", device.ID))
		return
	}
	keepBacklogInOutbox(conn.UnderlyingConn())
	// The first frame proves this is the computer the app paired: the daemon
	// key signs the nonce of the app's own connect, before anything else can
	// be queued for the socket. Older apps ignore it.
	if proof, err := s.challengeProof(auth.ConnectProofPurpose, auth.AuthorizationNonce(authorizationFromRequest(r))); err == nil {
		proof["type"] = "daemon_proof"
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if err := conn.WriteJSON(proof); err != nil {
			_ = conn.Close()
			return
		}
		_ = conn.SetWriteDeadline(time.Time{})
	}
	owner := &authenticatedClient{
		deviceID: device.ID,
		mewlaApp: app.AppPlatform != "",
	}
	if !s.bindAuthenticatedClient(conn, owner, r) {
		_ = conn.Close()
		return
	}
	defer s.terminal.ForgetOwner(clientID(conn))
	defer s.detachAuthenticatedClient(conn, owner)

	wsLogger.Debug("client connected", slog.String("addr", r.RemoteAddr), slog.String("device", device.ID), slog.Int("clients", s.clientCount()))
	connectedAt := time.Now()
	from := requestOrigin(r)
	s.audit(deviceaudit.Entry{Event: deviceaudit.Connected, DeviceID: device.ID, Name: device.Name, IP: from.IP, Via: from.Via, UserAgent: from.UserAgent, Detail: strings.TrimSpace(app.AppPlatform + " " + app.AppVersion)})
	sent := map[string]int{}
	defer func() {
		s.audit(deviceaudit.Entry{Event: deviceaudit.Disconnected, DeviceID: device.ID, Name: device.Name, IP: from.IP, Via: from.Via, Detail: connectionSummary(time.Since(connectedAt), sent)})
	}()
	link := keepWebSocketAlive(conn)
	link.deflate = clientOffersDeflate(r)
	defer link.stop()
	// Brain first: an app opens on Brain, and subscribes to its thread once it
	// knows the thread. Work and Calendar go in the bulk lane (isBulkMessage),
	// behind whatever thread the app opens meanwhile.
	s.sendBrainSnapshot(conn, "")
	s.sendWorkerSessionList(conn)
	if s.work != nil {
		s.sendJSON(conn, map[string]any{
			"type":       "work_items_snapshot",
			"work_items": s.workItemsForClients(),
		})
	}
	if s.calendar != nil {
		s.sendCalendarSnapshot(conn, "")
	}
	if s.triggers != nil {
		s.sendTriggersSnapshot(conn, "")
	}
	s.sendTransportKey(conn)
	// The route first: an app paired by the hosted address takes its pairing as a
	// Relay route, then the direct addresses that follow apply to it.
	s.sendLinkRoute(conn)
	s.sendDirectEndpoints(conn)

	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			out := s.outboxStats(conn)
			if cause := link.endCause(err, out); cause != "peer-closed" || out.peerWrite != "" || !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) || out.sent >= wsQuietCloseLogBytes {
				// Without this line a phone that lost its connection leaves no
				// trace here: connect and disconnect are verbose-only. The
				// cause says which end hung up. Only a close frame that says
				// goodbye is quiet: a reset or an abrupt close is the phone
				// vanishing, which is what this line is for. So is a goodbye
				// after megabytes: types= says what the link carried.
				// A phone that vanished (peer-closed) is routine; the daemon
				// ending a connection, or a phone that went silent, is not.
				level := slog.LevelWarn
				if cause == "peer-closed" {
					level = slog.LevelDebug
				}
				wsLogger.Log(context.Background(), level, "client connection lost",
					applog.Err(err), slog.String("addr", r.RemoteAddr), slog.String("device", device.ID),
					slog.Duration("age", time.Since(connectedAt).Round(time.Second)), slog.String("cause", cause), slog.String("link", link.describe(out)))
			}
			break
		}
		_ = conn.SetReadDeadline(time.Now().Add(wsReadIdleTimeout))
		if owner.revoked.Load() ||
			s.auth == nil ||
			!s.auth.IsDeviceTrusted(owner.deviceID) {
			break
		}
		handled := time.Now()
		if kind := clientMessageType(msg); len(sent) < 256 || sent[kind] > 0 {
			sent[kind]++
		}
		s.handleClientMessage(conn, msg)
		if took := time.Since(handled); took >= slowClientMessageLog {
			// This connection reads its next message only after this one: a
			// conversation asked for behind it waits as long (a web reload's
			// chat came ~5 s late, 0.4.28 gate). Says which message held it.
			wsLogger.Warn("slow client message", slog.String("type", clientMessageType(msg)), slog.String("device", device.ID), slog.Duration("took", took.Round(time.Millisecond)))
		}
	}

	wsLogger.Debug("client disconnected", slog.String("addr", r.RemoteAddr), slog.String("device", device.ID), slog.Int("clients", s.clientCount()))
}

func (s *Server) bindAuthenticatedClient(
	conn *websocket.Conn,
	owner *authenticatedClient,
	r *http.Request,
) bool {
	if conn == nil || owner == nil || strings.TrimSpace(owner.deviceID) == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runtimeClosing ||
		s.auth == nil ||
		!s.auth.IsDeviceTrusted(owner.deviceID) {
		owner.revoked.Store(true)
		return false
	}
	// What the upgrade offered is set before the client is visible: a broadcast
	// can queue a message for it as soon as it is in s.clients.
	outbox := newClientOutbox(conn)
	if clientOffersFrameDeflate(r) {
		outbox.useFrameDeflate()
	}
	if clientOffersTailless(r) {
		outbox.useTailless()
	}
	if !clientOffers(r, cardsSubprotocol) {
		outbox.useCardsAsText()
	}
	outbox.asksAsText.Store(!clientOffers(r, asksSubprotocol))
	s.clients[conn] = owner
	s.active[conn] = ""
	s.outboxes[conn] = outbox
	s.codexSubs[conn] = map[string]codexConversationSubscription{}
	return true
}

func (s *Server) detachAuthenticatedClient(
	conn *websocket.Conn,
	owner *authenticatedClient,
) {
	s.mu.Lock()
	var work clientDetachWork
	if s.clients[conn] == owner {
		work = s.removeClientLocked(conn)
	}
	s.mu.Unlock()
	s.completeClientDetach(work)
}

// deviceIDOf is the paired device behind an authenticated connection.
func (s *Server) deviceIDOf(conn *websocket.Conn) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if owner := s.clients[conn]; owner != nil {
		return owner.deviceID
	}
	return ""
}

func (s *Server) revokeAuthenticatedDevice(deviceID string) {
	normalizedID := strings.TrimSpace(deviceID)
	if normalizedID == "" {
		return
	}
	if s.pusher != nil {
		// A revoked phone must stop hearing what its agents say.
		s.pusher.ForgetDevice(normalizedID)
	}
	var revoked []clientDetachWork
	s.mu.Lock()
	for conn, owner := range s.clients {
		if owner == nil || owner.deviceID != normalizedID {
			continue
		}
		revoked = append(revoked, s.removeClientLocked(conn))
	}
	s.mu.Unlock()

	for _, work := range revoked {
		s.completeClientDetach(work)
	}
	s.forgetUnpairedScreenDevices()
}

// ServiceRestart marks a stop cause that is this daemon restarting (in place
// onto a new build, an update's handover): it answers again in seconds.
type ServiceRestart interface{ ServiceRestart() }

// restartCloseWait bounds how long a restart waits for its close frames to go
// out: a phone that reads nothing must not hold the restart.
const restartCloseWait = time.Second

func (s *Server) shutdownAuthenticatedClients() { s.shutdownAuthenticatedClientsFor(nil) }

// shutdownAuthenticatedClientsFor drops every phone. On a restart (cause is a
// ServiceRestart) each is told so first with the WebSocket close 1012
// (Service Restart), and the app dials again at once on a short cadence
// instead of its backoff (client/core/transport.ts): the owner's dev daemon
// restarts on every Go save (62 times on 12-09), and without the close each
// was a bare reset the app could not tell from a lost network.
func (s *Server) shutdownAuthenticatedClientsFor(cause error) {
	var closing []clientDetachWork
	s.mu.Lock()
	if s.runtimeClosing {
		s.mu.Unlock()
		return
	}
	s.runtimeClosing = true
	for conn := range s.clients {
		closing = append(closing, s.removeClientLocked(conn))
	}
	unsubscribe := s.authRevocationUnsubscribe
	s.authRevocationUnsubscribe = nil
	s.mu.Unlock()

	var restart ServiceRestart
	if errors.As(cause, &restart) {
		tellRestarting(closing)
	}
	for _, work := range closing {
		s.completeClientDetach(work)
	}
	if unsubscribe != nil {
		unsubscribe()
	}
}

// tellRestarting sends each socket the close 1012, all at once, within
// restartCloseWait.
func tellRestarting(closing []clientDetachWork) {
	frame := websocket.FormatCloseMessage(websocket.CloseServiceRestart, "restarting")
	deadline := time.Now().Add(restartCloseWait)
	var sent sync.WaitGroup
	for _, work := range closing {
		if work.conn == nil {
			continue
		}
		sent.Add(1)
		go func(conn *websocket.Conn) {
			defer sent.Done()
			_ = conn.WriteControl(websocket.CloseMessage, frame, deadline)
		}(work.conn)
	}
	sent.Wait()
}

func (s *Server) removeClientLocked(
	conn *websocket.Conn,
) clientDetachWork {
	owner, exists := s.clients[conn]
	if !exists {
		return clientDetachWork{}
	}
	if owner != nil {
		owner.revoked.Store(true)
	}
	s.cancelCodexSubscriptionsLocked(conn)
	s.cancelSkillsRequestsLocked(conn)
	terminalCleanup := s.terminal.DetachAll(clientID(conn))
	s.terminalCleanup.Submit(terminalCleanup)
	delete(s.clients, conn)
	delete(s.active, conn)
	delete(s.appStates, conn)
	if outbox := s.outboxes[conn]; outbox != nil {
		outbox.close()
	}
	delete(s.outboxes, conn)
	delete(s.codexSubs, conn)
	return clientDetachWork{conn: conn}
}

func (s *Server) completeClientDetach(work clientDetachWork) {
	if work.conn != nil {
		_ = work.conn.Close()
	}
}

func (s *Server) clientCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.clients)
}

func (s *Server) cancelSkillsRequestsLocked(conn *websocket.Conn) {
	if inventory, ok := s.skillsInventories[conn]; ok {
		inventory.cancel()
		delete(s.skillsInventories, conn)
	}
	if plugins, ok := s.pluginsInventories[conn]; ok {
		plugins.cancel()
		delete(s.pluginsInventories, conn)
	}
	if mutation, ok := s.skillsMutations[conn]; ok {
		mutation.cancel()
		delete(s.skillsMutations, conn)
	}
	if inspect, ok := s.skillsInspects[conn]; ok {
		inspect.cancel()
		delete(s.skillsInspects, conn)
	}
	if mutation, ok := s.pluginsMutations[conn]; ok {
		mutation.cancel()
		delete(s.pluginsMutations, conn)
	}
}

// handleShortPairLink turns http://127.0.0.1:9876/p/<token> into the browser
// pairing page for this origin. The token is the secret either way; only
// loopback requests to a loopback host are served, so the origin in the
// connect link is this computer.
func (s *Server) handleShortPairLink(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	host, _, err := net.SplitHostPort(r.Host)
	remote, _, remoteErr := net.SplitHostPort(r.RemoteAddr)
	if err != nil || remoteErr != nil || !loopbackHost(host) || !loopbackHost(remote) {
		http.NotFound(w, r)
		return
	}
	token, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(r.URL.Path, "/p/"))
	if err != nil || len(token) != 32 {
		http.NotFound(w, r)
		return
	}
	link, err := pairlink.ConnectLink("ws://"+r.Host, s.auth.PublicKeyHex(), hex.EncodeToString(token), s.computerName)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	fragment := url.Values{}
	fragment.Set("pair", link)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, "/#"+fragment.Encode(), http.StatusFound)
}

func loopbackHost(host string) bool {
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// pairErrorStatus maps a pairing failure to its HTTP status: conflicts name an
// identity that cannot be paired as asked; everything else is unauthorized.
func pairErrorStatus(err error) int {
	if errors.Is(err, auth.ErrWrongDaemon) || errors.Is(err, auth.ErrDeviceKeyMismatch) {
		return http.StatusConflict
	}
	return http.StatusUnauthorized
}

func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var raw struct {
		EnrollmentToken   string `json:"enrollment_token"`
		ExpectedDaemonID  string `json:"expected_daemon_id"`
		ExpectedPublicKey string `json:"expected_daemon_public_key"`
		DeviceID          string `json:"device_id"`
		DeviceName        string `json:"device_name"`
		DevicePublicKey   string `json:"device_public_key"`
		// Challenge is the app's own 16 bytes (hex): the answer signs it, so a
		// recorded answer proves nothing to the next app. Older apps send none.
		Challenge string `json:"challenge"`
		// A Mewla computer pairs with its identity: its daemon key and its
		// binding of the device key to it (auth.EnrollComputer).
		DaemonPublicKey string `json:"daemon_public_key"`
		ComputerBinding string `json:"computer_binding"`
		// Platform is the app's ("android", "ios", "web", "desktop" for the
		// Mac app), for the pair_ok count only. Older apps send none.
		Platform string `json:"platform"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	decoder := json.NewDecoder(r.Body)
	if decoder.Decode(&raw) != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid json body", http.StatusBadRequest)
		return
	}
	// A bad challenge is refused before the one-time code is spent on it.
	var proof map[string]any
	if raw.Challenge != "" {
		signed, err := s.challengeProof(auth.PairChallengePurpose, raw.Challenge)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		proof = signed
	}

	from := requestOrigin(r)
	if name := enrollment.BrowserName(from.UserAgent); name != "" && raw.Platform == "web" {
		raw.DeviceName = name
	}
	_, pairedBefore := s.auth.Device(strings.TrimSpace(raw.DeviceID))
	var device *auth.TrustedDevice
	var err error
	if raw.DaemonPublicKey != "" || raw.ComputerBinding != "" {
		device, err = s.auth.EnrollComputer(raw.EnrollmentToken, raw.ExpectedDaemonID, raw.ExpectedPublicKey, raw.DeviceID, raw.DeviceName, raw.DevicePublicKey,
			auth.ComputerIdentity{DaemonPublicKeyHex: raw.DaemonPublicKey, BindingHex: raw.ComputerBinding})
	} else {
		device, err = s.auth.EnrollDevice(raw.EnrollmentToken, raw.ExpectedDaemonID, raw.ExpectedPublicKey, raw.DeviceID, raw.DeviceName, raw.DevicePublicKey)
	}
	if err != nil {
		s.recordUsage("pair_failed", map[string]string{"reason": pairFailureClass(err)})
		http.Error(w, err.Error(), pairErrorStatus(err))
		return
	}
	// The platform tells a phone or browser from the Mac app pairing itself
	// over loopback, which every Mac app start does once.
	s.recordUsage("pair_ok", map[string]string{"transport": usage.OneOf(clientaddr.Path(r), usage.Transports), "platform": usagePlatform(raw.Platform)})
	if device.Kind != auth.DeviceKindComputer {
		if err := s.auth.SetPairedFrom(device.ID, from); err != nil {
			logger.Warn("could not keep where a device paired from", applog.Err(err), slog.String("device", device.ID))
		}
		s.audit(deviceaudit.Entry{Event: deviceaudit.PairLink, DeviceID: device.ID, Name: device.Name, IP: from.IP, Via: from.Via, UserAgent: from.UserAgent})
		// News only of a device that was not paired: not a pairing again (mewla
		// web, a reinstall keeping its id), and not Mewla for Mac pairing
		// itself over loopback at its start.
		if !pairedBefore && !(raw.Platform == "desktop" && clientaddr.Path(r) == "loopback") {
			s.DeviceAdded(device, from)
		}
	}

	answer := map[string]any{
		"ok":                true,
		"daemon_id":         s.auth.DaemonID(),
		"daemon_public_key": s.auth.PublicKeyHex(),
		"device_id":         device.ID,
		"device_name":       device.Name,
	}
	if proof != nil {
		answer["proof"] = proof
	}
	s.writeJSONWithAssertion(w, http.StatusOK, "mewla-pair", answer)
}

// challengeProof is the daemon's answer to a caller-chosen challenge, beside
// the response's own assertion (which older apps check): purpose, time,
// challenge and signature.
func (s *Server) challengeProof(purpose auth.ChallengePurpose, challengeHex string) (map[string]any, error) {
	assertion, err := s.auth.CreateChallengeAssertionFor(purpose, challengeHex)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"purpose":   string(purpose),
		"timestamp": assertion.Timestamp,
		"nonce":     assertion.NonceHex,
		"signature": assertion.SignatureHex,
	}, nil
}

// probeAnswer is a paired device's /auth-check answer: the daemon's old
// assertion, and a proof over the nonce of the device's own signed request.
func (s *Server) probeAnswer(r *http.Request, payload map[string]any) map[string]any {
	if proof, err := s.challengeProof(auth.ProbeChallengePurpose, auth.AuthorizationNonce(authorizationFromRequest(r))); err == nil {
		payload["proof"] = proof
	}
	return payload
}

func (s *Server) handleAuthCheck(w http.ResponseWriter, r *http.Request) {
	device, ok := s.authenticateRequest(w, r, "mewla-probe")
	if !ok {
		return
	}
	s.writeJSONWithAssertion(w, http.StatusOK, "mewla-probe", s.probeAnswer(r, map[string]any{
		"ok":                true,
		"device_id":         device.ID,
		"daemon_id":         s.auth.DaemonID(),
		"daemon_public_key": s.auth.PublicKeyHex(),
		"name":              s.computerName,
	}))
}

func (s *Server) handleDevices(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if _, ok := s.authenticateRequest(w, r, auth.DeviceListPurpose); !ok {
			return
		}
		s.writeJSONWithAssertion(w, http.StatusOK, auth.DeviceListPurpose, map[string]any{
			"devices": s.listedDevices(),
			"removed": s.auth.RemovedDevices(),
		})
	case http.MethodPut:
		s.handleDeviceRename(w, r)
	case http.MethodPost:
		s.handleDeviceRestore(w, r)
	case http.MethodDelete:
		var raw struct {
			DeviceID string `json:"device_id"`
			// Removed: clear the record of a device a Session removed, not revoke.
			Removed bool `json:"removed"`
		}
		decodeErr := json.NewDecoder(
			io.LimitReader(r.Body, 4<<10),
		).Decode(&raw)
		deviceID := strings.TrimSpace(raw.DeviceID)
		purpose := auth.DeviceRevokePurpose(deviceID)
		if raw.Removed {
			purpose = auth.DeviceForgetPurpose(deviceID)
		}
		requester, ok := s.authenticateRequest(w, r, purpose)
		if !ok {
			return
		}
		if decodeErr != nil || deviceID == "" {
			writeDeviceAPIError(
				w,
				http.StatusBadRequest,
				"invalid_device",
				"A valid device_id is required.",
			)
			return
		}
		if raw.Removed {
			forgotten, forgetErr := s.auth.ForgetRemoved(deviceID)
			switch {
			case forgetErr != nil:
				logger.Error("could not clear a removed device record", applog.Err(forgetErr), slog.String("device", deviceID))
				writeDeviceAPIError(w, http.StatusInternalServerError, "device_forget_failed", "The record could not be cleared.")
			case !forgotten:
				writeDeviceAPIError(w, http.StatusNotFound, "device_not_found", "There is no record of that device.")
			default:
				s.writeJSONWithAssertion(w, http.StatusOK, purpose, map[string]any{"ok": true, "device_id": deviceID, "forgotten": true})
			}
			return
		}
		persistence, err := s.auth.RevokeDeviceFrom(deviceID, requester.ID)
		if !persistence.Applied {
			if errors.Is(err, auth.ErrUnknownDevice) {
				writeDeviceAPIError(
					w,
					http.StatusNotFound,
					"device_not_found",
					"The trusted device was not found.",
				)
				return
			}
			logger.Error("could not revoke trusted device", applog.Err(err), slog.String("device", deviceID))
			writeDeviceAPIError(
				w,
				http.StatusInternalServerError,
				"device_revoke_failed",
				"The device could not be revoked.",
			)
			return
		}
		if err != nil {
			logger.Warn("revoked trusted device but directory durability is uncertain", applog.Err(err), slog.String("device", deviceID))
		}
		s.writeJSONWithAssertion(w, http.StatusOK, purpose, map[string]any{
			"ok":                  true,
			"device_id":           deviceID,
			"persistence_applied": persistence.Applied,
			"persistence_durable": persistence.Durable,
		})
	default:
		writeDeviceAPIError(
			w,
			http.StatusMethodNotAllowed,
			"method_not_allowed",
			"Method not allowed.",
		)
	}
}

// listedDevices is the paired devices as GET /devices lists them, each with the
// browser its User-Agent names.
func (s *Server) listedDevices() []auth.DeviceInfo {
	devices := s.auth.ListDevices()
	for i := range devices {
		if from := devices[i].PairedFrom; from != nil && from.UserAgent != "" {
			named := *from
			named.Browser = enrollment.BrowserName(from.UserAgent)
			devices[i].PairedFrom = &named
		}
	}
	return devices
}

// handleDeviceRename names a paired phone, browser or app (PUT /devices).
func (s *Server) handleDeviceRename(w http.ResponseWriter, r *http.Request) {
	var raw struct {
		DeviceID string `json:"device_id"`
		Name     string `json:"name"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&raw)
	purpose := auth.DeviceRenamePurpose(raw.DeviceID, raw.Name)
	if _, ok := s.authenticateRequest(w, r, purpose); !ok {
		return
	}
	// The purpose joins id and name with a NUL: an id holding one could be read as another pair.
	if decodeErr != nil || strings.TrimSpace(raw.DeviceID) == "" || strings.ContainsRune(raw.DeviceID, 0) {
		writeDeviceAPIError(w, http.StatusBadRequest, "invalid_device", "A valid device_id is required.")
		return
	}
	info, err := s.auth.RenameDevice(raw.DeviceID, raw.Name)
	switch {
	case errors.Is(err, auth.ErrUnknownDevice):
		writeDeviceAPIError(w, http.StatusNotFound, "device_not_found", "The trusted device was not found.")
	case errors.Is(err, auth.ErrInvalidDeviceName):
		writeDeviceAPIError(w, http.StatusBadRequest, "invalid_name", "The name is empty.")
	case err != nil:
		logger.Error("could not rename trusted device", applog.Err(err), slog.String("device", raw.DeviceID))
		writeDeviceAPIError(w, http.StatusInternalServerError, "device_rename_failed", "The device could not be renamed.")
	default:
		s.writeJSONWithAssertion(w, http.StatusOK, purpose, map[string]any{"ok": true, "device_id": info.ID, "name": info.Name})
	}
}

// handleDeviceRestore trusts again a device the person revoked a moment ago
// (POST /devices: the app's Undo).
func (s *Server) handleDeviceRestore(w http.ResponseWriter, r *http.Request) {
	var raw struct {
		DeviceID string `json:"device_id"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&raw)
	deviceID := strings.TrimSpace(raw.DeviceID)
	purpose := auth.DeviceRestorePurpose(deviceID)
	requester, ok := s.authenticateRequest(w, r, purpose)
	if !ok {
		return
	}
	if decodeErr != nil || deviceID == "" {
		writeDeviceAPIError(w, http.StatusBadRequest, "invalid_device", "A valid device_id is required.")
		return
	}
	persistence, err := s.auth.RestoreDevice(deviceID, requester.ID)
	switch {
	case errors.Is(err, auth.ErrRestoreExpired):
		writeDeviceAPIError(w, http.StatusGone, "restore_expired", "The device can no longer be restored.")
	case !persistence.Applied:
		logger.Error("could not restore trusted device", applog.Err(err), slog.String("device", deviceID))
		writeDeviceAPIError(w, http.StatusInternalServerError, "device_restore_failed", "The device could not be restored.")
	default:
		s.writeJSONWithAssertion(w, http.StatusOK, purpose, map[string]any{"ok": true, "device_id": deviceID})
	}
}

func writeDeviceAPIError(
	w http.ResponseWriter,
	status int,
	code string,
	message string,
) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	})
}

func (s *Server) handleClientMessage(conn *websocket.Conn, msg []byte) {
	var raw clientMessage
	if err := json.Unmarshal(msg, &raw); err != nil {
		wsLogger.Warn("rejected malformed message", applog.Err(err), slog.String("addr", conn.RemoteAddr().String()), slog.Int("bytes", len(msg)))
		return
	}

	if s.handleLiveMessage(conn, msg, raw) { // live state
		return
	}

	if s.asksElsewhere(raw) {
		// Answered by another computer: never on the connection's read loop.
		go s.handleElsewhere(conn, raw)
		return
	}

	if s.handleModelProfileMessage(conn, raw) {
		return
	}

	if s.handleHistoryMessage(conn, msg, raw) {
		return
	}

	switch raw.Type {
	case "connections":
		s.handleConnections(conn, raw)
	case "list_worker_sessions", "set_active_worker", "create_session", "kill_worker":
		s.handleSessionLifecycleMessage(conn, raw)
	case "session_draft":
		// The person's unsent text in a Session's composer holds it from teardown (person_hold.go).
		s.drafts.set(raw.WorkerID, raw.HasDraft, time.Now())
	case "client_diagnostic":
		s.handleClientDiagnostic(conn, raw)
	case "link_ping":
		// The app asks right after its network changed: an answer is the
		// socket working on the new network (client/core/transport.ts).
		s.sendJSON(conn, map[string]any{"type": "link_pong", "request_id": raw.RequestID})
	case "send_input":
		s.handleQueuedSessionInput(conn, raw)
	case "send_key", "send_action":
		if computers.IsRemoteWorkerID(raw.WorkerID) {
			s.queueRemoteKey(conn, raw)
			return
		}
		s.handleSessionInputMessage(conn, raw)
	case "approval_decision":
		s.handleApprovalDecision(conn, raw)
	case "answer_choice":
		go s.handleAnswerChoice(conn, raw)
	case "answer_prompt":
		go s.handleAnswerPrompt(conn, raw)
	case "rewind_message":
		go s.handleRewindMessage(conn, raw)
	case "git_diff_status", "git_diff_patch", "git_diff_file_content", "git_repo_paths", "git_repo_file_content", "list_dir":
		s.handleRepositoryMessage(conn, raw)
	case "git_stage", "git_unstage", "git_discard", "git_discard_undo", "git_hunk", "git_commit", "git_push", "git_pull", "git_fetch", "git_switch", "git_branches", "git_log", "git_show":
		// Mutations can wait on the network (push, pull), so they never block the read loop.
		go s.handleGitMessage(conn, raw)
	case "service_tunnel":
		s.handleServiceTunnel(conn, raw)
	case "list_session_services":
		s.handleListSessionServices(conn, raw)
	case "list_work_items":
		s.handleListWorkItems(conn, raw)
	case "write_work_item":
		s.handleWriteWorkItem(conn, raw)
	case "delete_work_item":
		s.handleDeleteWorkItem(conn, raw)
	case "list_calendar_items":
		s.sendCalendarSnapshot(conn, raw.RequestID)
	case "get_calendar_item":
		s.handleGetCalendarItem(conn, raw)
	case "create_calendar_item":
		s.handleCreateCalendarItem(conn, raw)
	case "update_calendar_item":
		s.handleUpdateCalendarItem(conn, raw)
	case "cancel_calendar_item":
		s.handleCancelCalendarItem(conn, raw)
	case "run_calendar_item":
		s.handleRunCalendarItem(conn, raw)
	case "snooze_calendar_item":
		s.handleSnoozeCalendarItem(conn, raw)
	case "done_calendar_item":
		s.handleDoneCalendarItem(conn, raw)
	case "list_triggers":
		s.sendTriggersSnapshot(conn, raw.RequestID)
	case "pause_trigger", "resume_trigger", "delete_trigger":
		s.handleTriggerRequest(conn, raw)
	case "check_trigger":
		// A check runs up to its timeout: off the connection's read loop.
		go s.handleTriggerRequest(conn, raw)
	case "computers":
		s.handleComputersList(conn, raw)
	case "brain_snapshot":
		s.sendBrainSnapshot(conn, raw.RequestID)
	case "brain_context":
		s.handleBrainContext(conn, raw)
	case "brain_gc":
		s.handleBrainGC(conn, raw)
	case "brain_work_read":
		s.handleBrainWorkRead(conn, raw)
	case "brain_told_seen":
		s.handleBrainToldSeen(conn, raw)
	case "brain_work_detail":
		s.handleBrainWorkDetail(conn, raw)
	case "brain_session_works":
		s.handleBrainSessionWorks(conn, raw)
	case "brain_work_shown_set":
		s.handleBrainWorkShownSet(conn, raw)
	case "answered_requests":
		s.handleAnsweredRequests(conn, raw)
	case "brain_work_action":
		// A reply waits on the Brain host's input admission; keep reading.
		go s.handleBrainWorkAction(conn, raw)
	case "brain_ask_action":
		// As for a Work: the answer waits on the Brain host's input admission.
		go s.handleBrainAskAction(conn, raw)
	case "brain_react":
		s.handleBrainReact(conn, raw)
	case "brain_set_executor":
		s.handleBrainSetExecutor(conn, raw)
	case "brain_chat_new":
		s.handleBrainChatNew(conn, raw)
	case "brain_workspace_tree":
		s.handleBrainWorkspaceTree(conn, raw)
	case "brain_workspace_file":
		s.handleBrainWorkspaceFile(conn, raw)
	case "register_push":
		if raw.PushToken != "" && s.pusher != nil {
			s.pusher.SetRegistration(s.deviceIDOf(conn), raw.PushToken, raw.ServerRef)
			if pusher, ok := s.pusher.(deviceInfoPusher); ok {
				pusher.SetDevice(s.deviceIDOf(conn), raw.Platform, raw.Locale, raw.TimeZone, raw.StrongAlerts == nil || *raw.StrongAlerts)
			}
			if s.deviceHook != nil {
				s.deviceHook(strings.TrimSpace(raw.TimeZone), strings.TrimSpace(raw.Locale))
			}
			s.sendJSON(conn, map[string]any{"type": "push_registered", "ok": true})
		}
	case "notification_response":
		s.handleNotificationResponse(raw)
	case "app_state":
		s.handleAppState(conn, raw)
	case "person_here":
		// They touched the app, or opened it on a phone: what waits for them may go on.
		if s.personHook != nil {
			s.personHook()
		}
	case "codex_conversation_subscribe":
		s.handleCodexConversationSubscribe(conn, raw)
	case "codex_conversation_unsubscribe":
		s.handleCodexConversationUnsubscribe(conn, raw)
	case "skills_inventory":
		s.handleSkillsInventory(conn, raw)
	case "skills_command":
		s.handleSkillsCommand(conn, raw)
	case "skills_mutation":
		s.handleSkillsMutation(conn, raw)
	case "skills_inspect":
		s.handleSkillsInspect(conn, raw)
	case "plugins_inventory":
		s.handlePluginsInventory(conn, raw)
	case "plugin_command":
		s.handlePluginCommand(conn, raw)
	case "plugin_mutation":
		s.handlePluginMutation(conn, raw)
	case "terminal_snapshot":
		s.handleTerminalMessage(conn, raw)
	case "codex_asset":
		s.handleCodexAsset(conn, raw)
	case "session_file_metadata":
		s.handleSessionFileMetadata(conn, raw)
	case "session_file_text":
		s.handleSessionFileText(conn, raw)
	case "session_file_exists":
		s.handleSessionFileExists(conn, raw)
	case "terminal_history", "terminal_open", "terminal_input", "terminal_resize", "terminal_close":
		s.handleTerminalMessage(conn, raw)
	case "get_stats":
		if resp := s.stats.Stats(); resp != nil {
			payload := map[string]any{
				"type":       "stats_data",
				"request_id": raw.RequestID,
				"ranges":     resp.Ranges,
				"pricing":    resp.Pricing,
			}
			// Official subscription usage is only meaningful for the direct
			// ChatGPT/Codex login. When the effective Codex connection is a
			// routed Provider/API-key connection, suppress the subscription
			// even if stale official usage is still cached on this host.
			if resp.CodexSubscription != nil && resp.CodexSubscription.AuthKind == "official" &&
				(s.profiles == nil || !s.profiles.CodexRoutedDefault()) {
				payload["codexSubscription"] = resp.CodexSubscription
			}
			s.sendJSON(conn, payload)
		} else {
			s.sendJSON(conn, map[string]any{
				"type":       "stats_data",
				"request_id": raw.RequestID,
				"ranges":     map[string]any{},
			})
		}
	case "dsh_interaction":
		// A snapshot request that waits for a change must not hold the read loop.
		go s.handleDSHInteraction(conn, raw)
	case "session_image":
		s.handleDSHImage(conn, raw)
	case "get_resource_telemetry":
		s.handleGetResourceTelemetry(conn, raw)
	case "gc_restore":
		s.handleGCRestore(conn, raw)
	case "whats_new_get", "whats_new_seen", "whats_new_note":
		s.handleWhatsNew(conn, raw, msg)
	default:
		wsLogger.Warn("rejected unknown message type", slog.String("type", raw.Type), slog.String("addr", conn.RemoteAddr().String()), slog.String("request", raw.RequestID))
		if raw.RequestID != "" {
			s.sendErrorWithRequestID(conn, raw.RequestID, "unknown_message_type", fmt.Sprintf("Unknown message type: %s", raw.Type))
		}
	}
}

func (s *Server) handleSessionLifecycleMessage(conn *websocket.Conn, raw clientMessage) {
	switch raw.Type {
	case "list_worker_sessions":
		s.sendWorkerSessionList(conn)
	case "set_active_worker":
		s.mu.Lock()
		s.active[conn] = raw.WorkerID
		recorder := s.notifications
		s.mu.Unlock()
		if recorder != nil && strings.TrimSpace(raw.WorkerID) != "" {
			recorder.NotificationEngaged(notificationViewed, strings.TrimSpace(raw.WorkerID))
		}
	case "create_session":
		// An app that predates the bypass default still sends its Claude preset
		// in Auto mode; Mewla has no Auto mode, so that Session starts in full
		// authority like every other.
		command := work.MigrateClaudeAutoMode(strings.TrimSpace(raw.Command))
		// An agent whose program is not on this computer only ends in "exit
		// 127" inside a Session nobody can use: refuse before anything is
		// made (nothing is written for it, no folder is trusted), with the
		// cause. A shell and a custom command are never refused here.
		if missing := work.MissingAgentFor(command); missing != nil {
			logger.Warn("create_session refused, agent not installed", slog.String("program", missing.Program), slog.String("command", command))
			payload := map[string]any{
				"type":       "error",
				"request_id": raw.RequestID,
				"code":       "agent_not_installed",
				"message":    missing.Message(),
				"agent":      missing.Name,
				"program":    missing.Program,
			}
			if missing.Install != "" {
				payload["install"] = missing.Install
			}
			s.sendJSON(conn, payload)
			return
		}
		if work.InferWorkerProvider(command) == work.WorkerProviderDSH {
			ensured, err := work.EnsureDSHSessionLaunchCommand(command)
			if err != nil {
				s.sendErrorWithRequestID(conn, raw.RequestID, "create_session_failed", err.Error())
				return
			}
			command = ensured
		}
		if work.InferWorkerProvider(command) == work.WorkerProviderPi {
			ensured, err := work.EnsurePiSessionLaunchCommand(command)
			if err != nil {
				s.sendJSON(conn, map[string]any{
					"type":       "error",
					"code":       "create_session_failed",
					"message":    err.Error(),
					"request_id": raw.RequestID,
				})
				return
			}
			command = ensured
		}
		firstMessage, firstErr := s.prepareFirstMessage(command, raw.Text, raw.Attachments)
		if firstErr != nil {
			code := "create_session_failed"
			var refused *firstMessageError
			if errors.As(firstErr, &refused) {
				code = refused.code
			}
			s.sendErrorWithRequestID(conn, raw.RequestID, code, firstErr.Error())
			return
		}
		connectionID := strings.TrimSpace(raw.ConnectionID)
		if connectionID == "" {
			connectionID = strings.TrimSpace(raw.ProfileID)
		}
		if err := work.TrustChosenFolder(command, ghosttyvt.StoredDir(strings.TrimSpace(raw.Cwd))); err != nil {
			logger.Warn("create_session could not trust the chosen folder", applog.Err(err), slog.String("path", raw.Cwd))
		}
		workerID, routeSnap, persist, err := s.createSessionWithProfiles(raw.TargetID, watcher.CreateSessionOptions{
			Cwd:     raw.Cwd,
			Command: command,
			Name:    raw.Name,
			// The person's own Session: its Chat shows Claude's next-prompt suggestion.
			PromptSuggestion: true,
		}, connectionID, raw.ModelID)
		if err != nil && (!persist.Applied || strings.TrimSpace(workerID) == "") {
			code := "create_session_failed"
			if mapped := modelprofiles.ControlErrorCode(err); mapped != "" && mapped != modelprofiles.CodeProfilesUnavailable {
				code = mapped
			}
			s.sendJSON(conn, map[string]any{
				"type":       "error",
				"code":       code,
				"message":    err.Error(),
				"request_id": raw.RequestID,
			})
			return
		}
		response := map[string]any{
			"type":       "session_created",
			"request_id": raw.RequestID,
			"worker_id":  workerID,
		}
		launched := command
		if worker := s.watcher.GetWorker(workerID); worker != nil {
			response["worker_session"] = s.workerSessionWire(worker)
			if strings.TrimSpace(worker.Command) != "" {
				launched = worker.Command
			}
		}
		if firstMessage != nil {
			response["first_message"] = "pending"
		}
		if routeSnap != nil {
			response["session_route"] = routeSnap
			if outcome, durable := modelprofiles.WirePersistFields(persist); outcome != "" {
				response["persistence_outcome"] = outcome
				response["persistence_durable"] = durable
			}
			if err != nil {
				response["persistence_warning"] = err.Error()
			}
		}
		s.sendJSON(conn, response)
		if firstMessage != nil {
			go s.deliverFirstMessage(workerID, launched, raw.RequestID, firstMessage)
		}
	case "kill_worker":
		teardown := s.teardownWorkerSession(raw.WorkerID)
		if teardown.Err != nil {
			logger.Error("kill_worker failed", applog.Err(teardown.Err), applog.Session(raw.WorkerID), slog.String("request", raw.RequestID))
			code := modelprofiles.ControlErrorCode(teardown.Err)
			if code == "" || code == modelprofiles.CodeProfilesUnavailable || code == "close_failed" {
				code = "kill_failed"
			}
			payload := map[string]any{
				"type":    "error",
				"code":    code,
				"message": teardown.Err.Error(),
			}
			if raw.RequestID != "" {
				payload["request_id"] = raw.RequestID
			}
			if teardown.Persist.Applied {
				outcome, durable := modelprofiles.WirePersistFields(teardown.Persist)
				if outcome != "" {
					payload["persistence_outcome"] = outcome
					payload["persistence_durable"] = durable
				}
			}
			s.sendJSON(conn, payload)
			return
		}
		// The Session is confirmed gone; this reply, not its absence from some
		// later list, is what tells the client the terminate succeeded.
		s.sendJSON(conn, map[string]any{
			"type":       "worker_killed",
			"request_id": raw.RequestID,
			"worker_id":  raw.WorkerID,
		})
	}
}

func (s *Server) handleSessionInputMessage(conn *websocket.Conn, raw clientMessage) {
	switch raw.Type {
	case "send_input":
		// The phone sends the person's text and the staged files as typed
		// fields; this is the one place they become what a provider receives.
		// The final newline is the transport's submit delimiter.
		// The phone names its attachments by path; only files the upload store
		// holds may reach a provider, which can read whatever the path says.
		files, confineErr := s.uploadStore.ConfineAll(raw.Attachments)
		if confineErr != nil {
			s.sendJSON(conn, map[string]any{
				"type": "input_failed", "request_id": raw.RequestID,
				"code": "attachment_not_uploaded", "message": confineErr.Error(),
			})
			break
		}
		s.glancesSent(files)
		// The agent reads them where it runs.
		if files, confineErr = s.filesForWorker(raw.WorkerID, files); confineErr != nil {
			s.sendJSON(conn, map[string]any{
				"type": "input_failed", "request_id": raw.RequestID,
				"code": "send_input_failed", "message": confineErr.Error(),
			})
			break
		}
		message := attachment.Message{Text: raw.Text, Files: files}.Render()
		if message == "" {
			s.sendJSON(conn, map[string]any{
				"type": "input_failed", "request_id": raw.RequestID,
				"code": "send_input_failed", "message": "Message is empty.",
			})
			break
		}
		// The person asking again lets Brain use their screen after a Stop in Quick Chat.
		s.personAsked(raw.WorkerID, raw.Text)
		brainSteering := false
		if s.brain != nil {
			var steeringErr error
			brainSteering, steeringErr = s.brain.NoteUserSteering(raw.WorkerID)
			if steeringErr != nil {
				s.sendJSON(conn, map[string]any{
					"type": "input_failed", "request_id": raw.RequestID,
					"code": "send_input_failed", "message": steeringErr.Error(),
				})
				break
			}
		}
		var brainAdmission brain.BrainInputAdmission
		// A message about a Work: Brain reads it framed with the Work.
		aboutWork := ""
		if brainSteering && strings.TrimSpace(raw.WorkID) != "" {
			if framed, ok := s.brain.WorkInputBody(raw.WorkID, raw.RequestID, raw.ConversationScopeKey, raw.Text, files, raw.ReplyTo); ok {
				message, aboutWork = framed, strings.TrimSpace(raw.WorkID)
			}
		}
		// One about a card of the feed: Brain reads it with the card.
		aboutCard, cardTitle := "", ""
		if brainSteering && aboutWork == "" && raw.FeedCardID != "" && s.feed != nil {
			if framed, title, ok := s.feed.Discuss(raw.FeedCardID, message); ok {
				message, aboutCard, cardTitle = framed, raw.FeedCardID, title
			}
		}
		// One that answers a piece about no Work: Brain reads which.
		if brainSteering && aboutWork == "" {
			message = s.brain.ReplyInputBody(raw.RequestID, raw.ConversationScopeKey, raw.ReplyTo, message)
		}
		recordWork := func() {
			if aboutWork == "" {
				return
			}
			disposition := brain.ExternalInputAccepted
			if brainAdmission.State == brain.BrainInputAdmissionUncertain {
				disposition = brain.ExternalInputUncertain
			}
			if recordErr := s.brain.RecordWorkInput(aboutWork, raw.RequestID, raw.Text, files, disposition); recordErr != nil {
				logger.Warn("Brain could not record the message on its Work", applog.Err(recordErr), slog.String("work", aboutWork), slog.String("request", raw.RequestID))
			}
		}
		if brainSteering {
			prepared, created, prepareErr := s.brain.PrepareHostWorkInput(
				raw.WorkerID,
				raw.RequestID,
				message,
				raw.ConversationScopeKey,
				brain.WorkInput{WorkID: aboutWork, CardID: aboutCard, CardTitle: cardTitle, Text: raw.Text, ReplyTo: raw.ReplyTo},
			)
			if prepareErr != nil {
				s.brain.CancelUserSteering(raw.WorkerID)
				logger.Error("Brain could not prepare user input", applog.Err(prepareErr), applog.Session(raw.WorkerID), slog.String("request", raw.RequestID))
				s.sendJSON(conn, map[string]any{
					"type":       "input_failed",
					"request_id": raw.RequestID,
					"code":       "send_input_failed",
					"message":    prepareErr.Error(),
				})
				break
			}
			brainAdmission = prepared
			if !created {
				// Accepted is an idempotent duplicate that may still need
				// timeline projection. Terminal non-admission states never cross
				// the provider mutation boundary again.
				s.brain.CancelUserSteering(raw.WorkerID)
				if prepared.State == brain.BrainInputAdmissionAccepted {
					if admitErr := s.brain.AdmitHostUserInput(prepared); admitErr == nil {
						s.sendJSON(conn, map[string]any{"type": "input_sent", "request_id": raw.RequestID})
						break
					}
				}
				if prepared.State == brain.BrainInputAdmissionNotSubmitted {
					s.sendJSON(conn, map[string]any{
						"type":       "input_failed",
						"request_id": raw.RequestID,
						"code":       "input_not_submitted",
						"message":    "This request was not submitted. Retry with a new request id.",
					})
					break
				}
				if prepared.State == brain.BrainInputAdmissionUncertain {
					s.sendJSON(conn, map[string]any{
						"type":       "input_pending",
						"request_id": raw.RequestID,
						"code":       "input_uncertain",
						"message":    "Delivery could not be proven and was not replayed.",
					})
					break
				}
				s.sendJSON(conn, map[string]any{"type": "input_pending", "request_id": raw.RequestID})
				break
			}
		}
		// A model picked during the turn that just ended is made before this
		// message reaches the agent, so the message runs on it.
		s.SettleSessionModels(raw.WorkerID)
		err := s.sendInputWithReceipt(raw.WorkerID, message+"\n", raw.RequestID)
		if err != nil {
			inputOutcome := watcher.InputOutcomeFromError(err)
			if watcher.IsStaleReceiptMismatch(err) {
				// The receipt is durably bound to a different payload: a
				// legacy/stale binding detected strictly before provider
				// mutation. The daemon keeps the fail-closed guard; the app
				// invalidates this stale identity and transparently resubmits
				// the same logical input once with a fresh identity.
				if brainSteering {
					if abortErr := s.brain.AbortHostUserInput(brainAdmission.RequestID, brainAdmission.ThreadID); abortErr != nil {
						logger.Error("Brain could not abort stale user input", applog.Err(abortErr), applog.Session(raw.WorkerID), slog.String("request", raw.RequestID))
						s.brain.CancelUserSteering(raw.WorkerID)
						s.sendJSON(conn, map[string]any{
							"type":       "input_pending",
							"request_id": raw.RequestID,
						})
						break
					}
					s.brain.CancelUserSteering(raw.WorkerID)
				}
				s.sendJSON(conn, map[string]any{
					"type":       "input_failed",
					"request_id": raw.RequestID,
					"code":       "stale_receipt_invalidated",
					"message":    err.Error(),
				})
				break
			}
			if inputOutcome == watcher.InputAmbiguous {
				if brainSteering {
					if releaseErr := s.brain.ReleaseHostUserInputAttempt(brainAdmission.RequestID, brainAdmission.ThreadID); releaseErr != nil {
						logger.Error("Brain could not release ambiguous user input", applog.Err(releaseErr), applog.Session(raw.WorkerID), slog.String("request", raw.RequestID))
					}
					brainAdmission.State = brain.BrainInputAdmissionUncertain
					recordWork()
				}
				s.sendJSON(conn, map[string]any{
					"type":       "input_pending",
					"request_id": raw.RequestID,
					"code":       "input_uncertain",
					"message":    "Delivery could not be proven and was not replayed.",
				})
				break
			}
			if brainSteering {
				if abortErr := s.brain.AbortHostUserInput(brainAdmission.RequestID, brainAdmission.ThreadID); abortErr != nil {
					// The provider proved non-submission, but failure to durably
					// remove the intent must remain a no-replay pending outcome.
					logger.Error("Brain could not abort user input", applog.Err(abortErr), applog.Session(raw.WorkerID), slog.String("request", raw.RequestID))
					s.brain.CancelUserSteering(raw.WorkerID)
					s.sendJSON(conn, map[string]any{"type": "input_pending", "request_id": raw.RequestID})
					break
				}
				s.brain.CancelUserSteering(raw.WorkerID)
				code, message := "input_not_submitted", "This request was not submitted. Retry with a new request id."
				if errors.Is(err, watcher.ErrPromptOpen) {
					// Brain's own question (or permission) is open: the app says to answer it, not to retry.
					code, message = "prompt_open", err.Error()
				}
				s.sendJSON(conn, map[string]any{
					"type":       "input_failed",
					"request_id": raw.RequestID,
					"code":       code,
					"message":    message,
				})
				break
			}
			logger.Error("send_input failed", applog.Err(err), applog.Session(raw.WorkerID), slog.String("request", raw.RequestID))
			code := "send_input_failed"
			if errors.Is(err, watcher.ErrPromptOpen) {
				code = "prompt_open"
			} else if s.computers.RefusedBy(raw.WorkerID) != "" {
				code = "computer_refused"
			}
			s.sendJSON(conn, map[string]any{
				"type":       "input_failed",
				"request_id": raw.RequestID,
				"code":       code,
				"message":    err.Error(),
			})
		} else {
			// Sent: the composer's draft no longer holds the Session. A
			// message to a delegated Worker is a follow-up on its Work
			// (brain/person_message.go).
			s.drafts.set(raw.WorkerID, false, time.Now())
			if !brainSteering && s.brain != nil {
				if _, _, noteErr := s.brain.NotePersonMessage(raw.WorkerID, raw.RequestID, message); noteErr != nil {
					logger.Warn("Brain could not note the person message", applog.Err(noteErr), applog.Session(raw.WorkerID), slog.String("request", raw.RequestID))
				}
			}
			if brainSteering {
				if admitErr := s.brain.AdmitHostUserInput(brainAdmission); admitErr != nil {
					// Provider already accepted. Canonical Brain persistence failed,
					// so do not falsely ack input_sent. Pending preserves the local
					// row for transcript recovery without encouraging a duplicate retry.
					logger.Error("Brain could not admit user input", applog.Err(admitErr), applog.Session(raw.WorkerID), slog.String("request", raw.RequestID))
					s.sendJSON(conn, map[string]any{
						"type":       "input_pending",
						"request_id": raw.RequestID,
					})
					break
				}
				recordWork()
			}
			s.sendJSON(conn, map[string]any{
				"type":       "input_sent",
				"request_id": raw.RequestID,
			})
		}
	case "send_key", "send_action":
		s.answerSessionKey(conn, raw, s.pressSessionKey(raw))
	}
}

func (s *Server) handleRepositoryMessage(conn *websocket.Conn, raw clientMessage) {
	switch raw.Type {
	case "git_diff_status":
		var payload gitDiffStatusPayload
		var err error
		if raw.RepositoryOnly {
			payload, err = s.buildGitRepositoryStatus(raw.TargetID, raw.Cwd)
		} else {
			folder := s.gitFolder(raw.TargetID, raw.Cwd, raw.Worktree)
			payload, err = s.buildGitDiffStatus(raw.TargetID, folder)
			if err == nil {
				s.attachWorktrees(&payload, raw.TargetID, folder)
			}
		}
		if err != nil {
			s.sendErrorWithRequestID(conn, raw.RequestID, "git_diff_status_failed", err.Error())
			return
		}
		s.sendJSON(conn, map[string]any{
			"type":       "git_diff_status",
			"request_id": raw.RequestID,
			"status":     payload,
		})
	case "git_diff_patch":
		payload, err := s.buildGitDiffPatch(raw.TargetID, s.gitFolder(raw.TargetID, raw.Cwd, raw.Worktree), raw.Path)
		if err != nil {
			s.sendErrorWithRequestID(conn, raw.RequestID, "git_diff_patch_failed", err.Error())
			return
		}
		s.sendJSON(conn, map[string]any{
			"type":       "git_diff_patch",
			"request_id": raw.RequestID,
			"patch":      payload,
		})
	case "git_diff_file_content":
		payload, err := s.buildGitDiffFileContent(raw.TargetID, s.gitFolder(raw.TargetID, raw.Cwd, raw.Worktree), raw.Path, raw.Scope)
		if err != nil {
			s.sendErrorWithRequestID(conn, raw.RequestID, "git_diff_file_content_failed", err.Error())
			return
		}
		s.sendJSON(conn, map[string]any{
			"type":       "git_diff_file_content",
			"request_id": raw.RequestID,
			"content":    payload,
		})
	case "git_repo_paths":
		payload, err := s.buildGitRepoPaths(raw.TargetID, s.gitFolder(raw.TargetID, raw.Cwd, raw.Worktree))
		if err != nil {
			s.sendErrorWithRequestID(conn, raw.RequestID, "git_repo_paths_failed", err.Error())
			return
		}
		s.sendJSON(conn, map[string]any{
			"type":       "git_repo_paths",
			"request_id": raw.RequestID,
			"browser":    payload,
		})
	case "git_repo_file_content":
		payload, err := s.buildGitRepoFileContent(raw.TargetID, s.gitFolder(raw.TargetID, raw.Cwd, raw.Worktree), raw.Path)
		if err != nil {
			s.sendErrorWithRequestID(conn, raw.RequestID, "git_repo_file_content_failed", err.Error())
			return
		}
		s.sendJSON(conn, map[string]any{
			"type":       "git_repo_file_content",
			"request_id": raw.RequestID,
			"content":    payload,
		})
	case "list_dir":
		dirPath := raw.Cwd
		if dirPath == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				s.sendJSON(conn, map[string]any{
					"type":       "error",
					"code":       "list_dir_failed",
					"message":    err.Error(),
					"request_id": raw.RequestID,
				})
				return
			}
			dirPath = home
		}
		dirPath = filepath.Clean(dirPath)
		entries, err := os.ReadDir(dirPath)
		if err != nil {
			s.sendJSON(conn, map[string]any{
				"type":       "error",
				"code":       "list_dir_failed",
				"message":    err.Error(),
				"request_id": raw.RequestID,
			})
			return
		}
		dirs := make([]map[string]string, 0)
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			if len(name) > 0 && name[0] == '.' {
				continue
			}
			dirs = append(dirs, map[string]string{
				"name": name,
				"path": filepath.Join(dirPath, name),
			})
		}
		s.sendJSON(conn, map[string]any{
			"type":       "dir_list",
			"request_id": raw.RequestID,
			"path":       dirPath,
			"entries":    dirs,
		})
	}
}

// handleTerminalMessage owns the terminal protocol family. The outer client
// dispatcher only selects the family, keeping terminal ownership and error
// shaping together.
func (s *Server) handleTerminalMessage(conn *websocket.Conn, raw clientMessage) {
	switch raw.Type {
	case "terminal_history":
		// The cursor asks for the scrollback after it.
		if raw.Since == nil {
			s.sendErrorWithRequestID(conn, raw.RequestID, "terminal_history_failed", "terminal_history needs a cursor (since)")
			return
		}
		delta, ok, err := s.terminal.HistoryFrom(clientID(conn), raw.SessionID, *raw.Since)
		if err == nil && !ok {
			err = fmt.Errorf("session has no scrollback")
		}
		if err != nil {
			s.sendErrorWithRequestID(conn, raw.RequestID, "terminal_history_failed", err.Error())
			return
		}
		s.sendJSON(conn, map[string]any{"type": "terminal_history", "request_id": raw.RequestID, "session_id": raw.SessionID, "history": delta})

	case "terminal_snapshot":
		text, err := s.watcher.CapturePaneContent(raw.TargetID)
		if err != nil {
			s.sendErrorWithRequestID(conn, raw.RequestID, "terminal_snapshot_failed", err.Error())
			return
		}
		s.sendJSON(conn, map[string]any{"type": "terminal_snapshot", "request_id": raw.RequestID, "target_id": raw.TargetID, "text": text})
	case "terminal_open":
		targetID := raw.TargetID
		if targetID == "" {
			targetID = raw.WorkerID
		}
		logger.Debug("terminal opening", applog.Session(targetID), slog.Int("cols", raw.Cols), slog.Int("rows", raw.Rows), slog.String("addr", conn.RemoteAddr().String()))
		if computers.IsRemoteWorkerID(targetID) && s.watcher != nil && s.watcher.GetWorker(targetID) != nil {
			// This computer's Worker on another computer: its pane is there (remote_terminal.go).
			if _, err := s.terminal.Open(clientID(conn), remoteTerminalBackendName, targetID, terminal.OpenOptions{Cols: raw.Cols, Rows: raw.Rows}, func(v any) { s.sendJSONWhenRoom(conn, v) }); err != nil {
				s.sendJSON(conn, map[string]any{"type": "terminal_error", "code": "open_failed", "target_id": targetID, "message": err.Error()})
			}
			return
		}
		target, err := s.terminalTarget(targetID)
		if err != nil {
			logger.Warn("terminal cannot open", applog.Err(err), applog.Session(targetID))
			s.sendJSON(conn, map[string]any{"type": "terminal_error", "code": "open_failed", "target_id": targetID, "message": err.Error()})
			return
		}
		_, err = s.terminal.Open(clientID(conn), terminal.HostBackendName, targetID, terminal.OpenOptions{Cols: raw.Cols, Rows: raw.Rows, Socket: target.Socket}, func(v any) { s.sendJSONWhenRoom(conn, v) })
		if err != nil {
			logger.Warn("terminal cannot open", applog.Err(err), applog.Session(targetID))
			s.sendJSON(conn, map[string]any{"type": "terminal_error", "code": "open_failed", "target_id": targetID, "message": err.Error()})
			return
		}
		logger.Debug("terminal opened", applog.Session(targetID))
	case "terminal_input":
		// scroll: what a scroll drag made (wheel presses, cursor keys) is reading, not typing: it never takes
		// the Session's size from another viewer.
		input := s.terminal.Input
		if raw.Scroll {
			input = s.terminal.ScrollInput
		}
		if err := input(clientID(conn), raw.SessionID, raw.Data); err != nil {
			s.sendJSON(conn, map[string]any{"type": "terminal_error", "session_id": raw.SessionID, "code": "input_failed", "message": err.Error()})
		}
	case "terminal_resize":
		if err := s.terminal.Resize(clientID(conn), raw.SessionID, raw.Cols, raw.Rows); err != nil {
			s.sendJSON(conn, map[string]any{"type": "terminal_error", "session_id": raw.SessionID, "code": "resize_failed", "message": err.Error()})
		}
	case "terminal_close":
		if err := s.terminal.Close(clientID(conn), raw.SessionID); err != nil {
			s.sendJSON(conn, map[string]any{"type": "terminal_error", "session_id": raw.SessionID, "code": "close_failed", "message": err.Error()})
		}
	}
}

// openableTerminal resolves where a Terminal view opens: only a present
// Session this daemon owns, through the backend the watcher says runs it.
// The client's backend field does not choose.
func (s *Server) openableTerminal(id string) (watcher.TerminalTarget, error) {
	unavailable := fmt.Errorf("target is not an available Mewla-owned Session")
	target, owned := s.watcher.TerminalTarget(id)
	if !owned {
		return watcher.TerminalTarget{}, unavailable
	}
	presence, err := s.watcher.ProbeSession(id)
	if err != nil {
		return watcher.TerminalTarget{}, err
	}
	if presence != watcher.SessionPresencePresent {
		return watcher.TerminalTarget{}, unavailable
	}
	return target, nil
}

// sendWorkerSessionList sends the full list, current as of the seq it carries.
// It is sent once when a client connects and again only when the client asks
// after noticing a gap in the sequenced changes.
func (s *Server) sendWorkerSessionList(conn *websocket.Conn) {
	s.workerFeed.snapshot(s.visibleWorkerSessionWires, func(data []byte) {
		var lite []byte
		if outbox := s.outboxFor(conn); outbox != nil && outbox.isTailless() {
			lite = withoutTerminalTail(data)
		}
		if err := s.queueFeedMessage(conn, data, lite); err != nil {
			if errors.Is(err, errOutboxClosed) {
				wsLogger.Debug("send to closed client", applog.Err(err), slog.String("addr", conn.RemoteAddr().String()))
				return
			}
			wsLogger.Warn("send to client failed", applog.Err(err), slog.String("addr", conn.RemoteAddr().String()))
		}
	})
}

type resolvedCodexConversationWorker struct {
	targetID    string
	worker      classifier.Worker
	provider    string
	fromWatcher bool
	// remote is the kept thread of a Worker on another computer.
	remote *remoteThread
	ready  bool
	reason string
}

func (s *Server) resolveCodexConversationWorker(raw clientMessage) resolvedCodexConversationWorker {
	targetID := strings.TrimSpace(raw.TargetID)
	if targetID == "" {
		targetID = strings.TrimSpace(raw.WorkerID)
	}

	if resolved, ok := s.resolveRemoteThread(targetID); ok {
		return resolved
	}

	var worker classifier.Worker
	workerFromWatcher := false
	if targetID != "" {
		if snapshot := s.watcher.GetWorker(targetID); snapshot != nil {
			worker = *snapshot
			workerFromWatcher = true
		}
	}
	startedAt := clientStartedAt(raw.StartedAt)
	if worker.ID == "" && targetID != "" && startedAt.IsZero() {
		// A Session that ended and left the list (a Worker reclaimed after
		// its Work closed), opened from its Work by id alone: its chat is
		// its last recorded run's conversation (session_runs.go).
		if run, ok := s.sessionRuns.last(targetID); ok && run.Command != "" {
			worker = classifier.Worker{ID: run.WorkerID, Cwd: run.Cwd, Command: run.Command, StartedAt: time.UnixMilli(run.StartedAtMS), ProcessID: run.ProcessID}
			return resolvedCodexConversationWorker{
				targetID: targetID,
				worker:   worker,
				provider: s.structuredProviderForWorker(&worker),
				ready:    true,
			}
		}
	}
	if worker.ID == "" {
		if targetID != "" && startedAt.IsZero() {
			return resolvedCodexConversationWorker{
				targetID: targetID,
				ready:    false,
				reason:   "session_not_ready",
			}
		}
		worker = classifier.Worker{
			ID:        targetID,
			Name:      raw.Name,
			Cwd:       raw.Cwd,
			Command:   raw.Command,
			StartedAt: startedAt,
			ProcessID: raw.ProcessID,
		}
	}
	if raw.ProcessID > 0 && worker.ProcessID == 0 {
		worker.ProcessID = raw.ProcessID
	}
	if !startedAt.IsZero() && (!workerFromWatcher || worker.StartedAt.IsZero()) {
		worker.StartedAt = startedAt
	}
	if worker.ID == "" && strings.TrimSpace(worker.Cwd) == "" {
		return resolvedCodexConversationWorker{
			targetID: targetID,
			ready:    false,
			reason:   "worker_not_found",
		}
	}
	if workerFromWatcher {
		worker = s.endedRunWorker(worker)
	}
	return resolvedCodexConversationWorker{
		targetID:    targetID,
		worker:      worker,
		provider:    s.structuredProviderForWorker(&worker),
		fromWatcher: workerFromWatcher,
		ready:       true,
	}
}

func (s *Server) sendInputWithReceipt(workerID, text, receipt string) error {
	if s != nil && s.sendInputWithReceiptOverride != nil {
		return s.sendInputWithReceiptOverride(strings.TrimSpace(workerID), text, strings.TrimSpace(receipt))
	}
	if s != nil && s.sendInputOverride != nil {
		return s.sendInputOverride(strings.TrimSpace(workerID), text)
	}
	if s == nil || s.watcher == nil {
		return fmt.Errorf("executor watcher unavailable")
	}
	if strings.TrimSpace(receipt) == "" {
		return s.watcher.SendInput(strings.TrimSpace(workerID), text)
	}
	return s.watcher.SendInputWithReceipt(strings.TrimSpace(workerID), text, strings.TrimSpace(receipt))
}

func (s *Server) sendAction(workerID, action string) error {
	if s != nil && s.sendActionOverride != nil {
		return s.sendActionOverride(strings.TrimSpace(workerID), action)
	}
	if s == nil || s.watcher == nil {
		return fmt.Errorf("executor watcher unavailable")
	}
	return s.watcher.SendAction(strings.TrimSpace(workerID), action)
}

func (s *Server) loadProviderConversationSnapshot(
	reader *work.ProviderConversationReader,
	resolved resolvedCodexConversationWorker,
	now time.Time,
) (work.CodexConversation, error) {
	conversation, err := s.loadProviderConversation(reader, resolved, now)
	if err != nil {
		return work.CodexConversation{}, err
	}
	return work.SanitizeConversationProjection(conversation), nil
}

// loadProviderConversation loads the provider conversation without applying
// the user-facing sanitize projection. The subscription loop runs the version
// skip before sanitize so an unchanged poll performs no history work at all;
// every sent payload is still sanitized afterwards.
func (s *Server) loadProviderConversation(
	reader *work.ProviderConversationReader,
	resolved resolvedCodexConversationWorker,
	now time.Time,
) (work.CodexConversation, error) {
	var conversation work.CodexConversation
	var err error
	if resolved.remote != nil {
		conversation, _ = resolved.remote.now()
	} else if s.providerConversationLoader != nil {
		conversation, err = s.providerConversationLoader(reader, strings.TrimSpace(resolved.targetID))
	} else {
		conversation, err = reader.Load(resolved.worker, resolved.provider, now)
	}
	if err != nil {
		return work.CodexConversation{}, err
	}
	return s.rewound.apply(strings.TrimSpace(resolved.targetID), conversation), nil
}

func (s *Server) handleListSessionServices(conn *websocket.Conn, raw clientMessage) {
	payload, err := s.watcher.DiscoverSessionServices()
	if err != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "list_session_services_failed", err.Error())
		return
	}
	s.sendJSON(conn, map[string]any{
		"type":         "session_service_list",
		"request_id":   raw.RequestID,
		"generated_at": payload.GeneratedAt,
		"interfaces":   payload.Interfaces,
		"services":     payload.Services,
	})
}

func (s *Server) handleCodexConversationSubscribe(conn *websocket.Conn, raw clientMessage) {
	subscriptionID := strings.TrimSpace(raw.RequestID)
	if subscriptionID == "" {
		subscriptionID = strings.TrimSpace(raw.TargetID)
	}
	if subscriptionID == "" {
		subscriptionID = strings.TrimSpace(raw.WorkerID)
	}
	if subscriptionID == "" {
		s.sendErrorWithRequestID(conn, raw.RequestID, "codex_conversation_subscribe_failed", "missing subscription id")
		return
	}

	ctx, end := context.WithCancelCause(context.Background())
	generation := uuid.NewString()
	s.mu.Lock()
	if s.codexSubs[conn] == nil {
		s.codexSubs[conn] = map[string]codexConversationSubscription{}
	}
	if previous := s.codexSubs[conn][subscriptionID]; previous.cancel != nil {
		previous.cancel()
	}
	s.codexSubs[conn][subscriptionID] = codexConversationSubscription{
		cancel:     func() { end(nil) },
		generation: generation,
		end:        end,
	}
	s.mu.Unlock()

	go s.runCodexConversationSubscription(ctx, conn, raw, subscriptionID, generation)
}

func (s *Server) handleCodexConversationUnsubscribe(conn *websocket.Conn, raw clientMessage) {
	subscriptionID := strings.TrimSpace(raw.RequestID)
	if subscriptionID == "" {
		subscriptionID = strings.TrimSpace(raw.TargetID)
	}
	if subscriptionID == "" {
		subscriptionID = strings.TrimSpace(raw.WorkerID)
	}
	if subscriptionID == "" {
		return
	}
	s.mu.Lock()
	if sub := s.codexSubs[conn][subscriptionID]; sub.cancel != nil {
		sub.cancel()
		delete(s.codexSubs[conn], subscriptionID)
	}
	s.mu.Unlock()
}

func (s *Server) cancelCodexSubscriptionsLocked(conn *websocket.Conn) {
	for id, sub := range s.codexSubs[conn] {
		if sub.end != nil {
			sub.end(errConversationSocketGone)
		} else if sub.cancel != nil {
			sub.cancel()
		}
		delete(s.codexSubs[conn], id)
	}
}

// brainTick says how much of a Brain-scoped conversation a tick had to project.
type brainTick string

const (
	// brainTickIdle: nothing the conversation is made from had moved.
	brainTickIdle brainTick = "idle"
	// brainTickSame: something had moved and the projection that followed was
	// the answer already sent.
	brainTickSame brainTick = "same"
	// brainTickBrain: only the Brain side had moved; the provider conversation
	// was not read again.
	brainTickBrain brainTick = "brain"
	// brainTickProvider: the provider conversation had moved.
	brainTickProvider brainTick = "provider"
	// brainTickLive: only Brain Chat's live rows had moved; the last
	// projection took them.
	brainTickLive brainTick = "live"
)

func (s *Server) observeBrainTick(tick brainTick) {
	if s.brainTickObserve != nil {
		s.brainTickObserve(tick)
	}
}

type codexConversationSubscriptionSnapshot struct {
	conversation        work.CodexConversation
	fingerprint         string
	providerFingerprint string
	eventsByID          map[string]work.CodexConversationEvent
	// A Brain-scoped snapshot also remembers what the last projection that ran
	// was made from, whether or not it changed the answer: the provider
	// conversation it read (sanitized, as the Brain overlay takes it) with the
	// key that names it, and the key of the Brain side. A tick whose keys equal
	// these has nothing to project.
	providerConversation work.CodexConversation
	providerKey          providerProjectionKey
	brainKey             brainProjectionKey
	// eventFingerprints memoizes per-event content fingerprints so unchanged
	// history is never re-hashed on later polls or deltas.
	eventFingerprints map[string]string
	revision          int64
	// readerVersion is the provider reader content version of this snapshot.
	// 0 means unknown (test loader or non-cached provider); never skip then.
	readerVersion int64
	// overlayVersion is the version of the thread's own overlays (rewinds,
	// answered requests) this snapshot was projected with.
	overlayVersion uint64
	attached       bool
	// liveBase is the projection before Brain Chat's live rows went on,
	// liveProvider the host conversation they were checked against, and
	// liveSig the rows themselves (liveRowsSignature).
	liveBase     work.CodexConversation
	liveProvider []work.CodexConversationEvent
	liveSig      string
	liveSentAt   time.Time
}

func (s *Server) runCodexConversationSubscription(
	ctx context.Context,
	conn *websocket.Conn,
	raw clientMessage,
	subscriptionID string,
	generation string,
) {
	reader := work.NewProviderConversationReader()
	device := s.connDevice(conn)
	var previous *codexConversationSubscriptionSnapshot
	defer func() {
		s.mu.Lock()
		if current, ok := s.codexSubs[conn][subscriptionID]; ok && current.generation == generation {
			delete(s.codexSubs[conn], subscriptionID)
		}
		s.mu.Unlock()
		// A socket gone, or the device resuming on its next one: what was
		// sent is kept for it to go on from.
		cause := context.Cause(ctx)
		if previous != nil && device != "" && (errors.Is(cause, errConversationSocketGone) || errors.Is(cause, errConversationTakenOver)) {
			s.conversationHolds.keep(generation, device, codexConversationResumeKey(raw), previous, time.Now())
		}
	}()

	if resumed := s.resumeCodexConversation(ctx, conn, raw, device); resumed != nil {
		if !s.isCurrentCodexSubscription(conn, subscriptionID, generation) {
			return
		}
		previous = resumed
		s.sendJSON(conn, map[string]any{
			"type":       "codex_conversation_resumed",
			"request_id": subscriptionID,
			"generation": generation,
			"revision":   resumed.revision,
		})
	}

	ticker := time.NewTicker(codexConversationSubscriptionInterval)
	defer ticker.Stop()
	remoteNews, release := s.followRemoteThread(raw)
	defer release()
	var suggestion promptSuggestionFollower
	for {
		news := remoteNews()
		s.publishCodexConversationSubscription(ctx, conn, raw, subscriptionID, generation, reader, &previous)
		s.publishPromptSuggestion(conn, raw, subscriptionID, generation, previous, &suggestion, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-news:
		}
	}
}

func (s *Server) publishCodexConversationSubscription(
	ctx context.Context,
	conn *websocket.Conn,
	raw clientMessage,
	subscriptionID string,
	generation string,
	reader *work.ProviderConversationReader,
	previous **codexConversationSubscriptionSnapshot,
) {
	if ctx.Err() != nil || !s.isCurrentCodexSubscription(conn, subscriptionID, generation) {
		return
	}
	resolved := s.resolveCodexConversationWorker(raw)
	if !resolved.ready {
		conversation := work.CodexConversation{
			Available: false,
			Reason:    resolved.reason,
			Events:    []work.CodexConversationEvent{},
		}
		fingerprint := fmt.Sprintf(
			"sync:%s:%s:%s",
			resolved.targetID,
			resolved.reason,
			codexConversationSubscriptionFingerprint(conversation),
		)
		if (*previous) != nil && (*previous).fingerprint == fingerprint {
			return
		}
		revision := int64(1)
		if (*previous) != nil {
			revision = (*previous).revision + 1
		}
		if !s.isCurrentCodexSubscription(conn, subscriptionID, generation) {
			return
		}
		s.sendJSON(conn, codexConversationSyncStatusPayload(
			subscriptionID,
			generation,
			resolved.targetID,
			revision,
			resolved.reason,
		))
		*previous = &codexConversationSubscriptionSnapshot{
			conversation: conversation,
			fingerprint:  fingerprint,
			eventsByID:   map[string]work.CodexConversationEvent{},
			revision:     revision,
		}
		return
	}

	now := time.Now()
	// The thread's overlays (a rewind, answered requests, Stop lines) move apart from
	// the provider transcript; either moving reprojects it.
	rewoundVersion := s.rewound.version() + s.answeredLedger().Version() + s.stopped.Version()
	conversation, err := s.loadProviderConversation(reader, resolved, now)
	if took := time.Since(now); took >= slowSessionInputLog {
		// A snapshot cannot arrive before this load returns; the phone only
		// sees its own "no snapshot after 8000ms".
		wsLogger.Warn("slow conversation load",
			applog.Session(resolved.targetID), slog.String("scope", raw.ConversationScopeKey),
			slog.Int("events", len(conversation.Events)), slog.Duration("took", took.Round(time.Millisecond)))
	}
	if err != nil {
		if !s.isCurrentCodexSubscription(conn, subscriptionID, generation) {
			return
		}
		s.sendJSON(conn, map[string]any{
			"type":       "error",
			"request_id": subscriptionID,
			"generation": generation,
			"code":       "codex_conversation_subscribe_failed",
			"message":    err.Error(),
		})
		return
	}
	readerVersion := reader.ConversationVersion()
	changedIDs := reader.ChangedEventIDs()
	brainScoped := strings.HasPrefix(strings.TrimSpace(raw.ConversationScopeKey), "brain-thread:")

	// Content-version fast path: the reader proves nothing changed, so the
	// whole poll is O(1) — no sanitize, fingerprint, eventsByID, or delta.
	// This requires a content-versioned provider (OpenCode cache), a stable
	// conversation identity and attachment state, and no Brain overlay (which
	// changes independently of the provider source). The check runs before
	// sanitize so the unchanged-poll claim is truthful end to end.
	if readerVersion != 0 && (*previous) != nil &&
		(*previous).readerVersion == readerVersion &&
		(*previous).overlayVersion == rewoundVersion &&
		(*previous).attached == resolved.fromWatcher &&
		codexConversationIdentity((*previous).conversation) == codexConversationIdentity(conversation) &&
		!brainScoped {
		return
	}

	projectionStart := time.Now()
	var (
		providerKey         providerProjectionKey
		brainKey            brainProjectionKey
		providerFingerprint string
		reusedProvider      bool
		// liveBase is set when only Brain Chat's live rows moved: the last
		// projection, without its live rows, is the answer to put them on.
		liveBase     *work.CodexConversation
		liveProvider []work.CodexConversationEvent
	)
	live := brainScoped && raw.LiveText && s.liveText != nil
	// A Session's own chat takes the replies its agent reports as they are
	// written (Pi); it has no gateway-read replies to check against the
	// transcript, and no cheaper path to skip a tick, as the projection runs
	// on every tick anyway.
	sessionLive := !brainScoped && raw.LiveText && s.liveText != nil && s.liveText.Enabled()
	if brainScoped {
		// The keys are read before anything is projected: a write that lands
		// while the projection runs is then newer than its key and the next tick
		// projects again, where a key read afterwards would call it seen.
		providerKey = newProviderProjectionKey(reader.ConversationStamp(), resolved.fromWatcher, rewoundVersion, conversation)
		brainKey = s.brainProjectionKey(raw.ConversationScopeKey)
		if last := *previous; last != nil && providerKey.stamp != 0 && last.providerKey == providerKey {
			if last.brainKey == brainKey {
				if !s.liveRowsMoved(live, last) {
					s.observeBrainTick(brainTickIdle)
					return
				}
				liveBase, liveProvider = &last.liveBase, last.liveProvider
			} else {
				// Only the Brain side moved: the provider conversation is the one
				// the last projection sanitized.
				conversation = last.providerConversation
				providerFingerprint = last.providerFingerprint
				reusedProvider = true
			}
		}
	}
	if liveBase == nil && !reusedProvider {
		if resolved.remote == nil {
			// One from another computer was projected there.
			conversation = projectProviderConversation(conversation, brainScoped)
		} else if !sessionLive {
			conversation.Events = withoutLiveRows(conversation.Events)
		}
		conversation = conversationForProviderAttachment(conversation, resolved.fromWatcher)
		// A Brain-scoped provider conversation with no parse stamp can only be
		// told unchanged by its content; one with a stamp that moved is projected
		// whole, and the answer's own fingerprint below decides what is sent.
		if brainScoped && providerKey.stamp == 0 {
			providerFingerprint = codexConversationSubscriptionFingerprint(conversation)
		}
		if last := *previous; brainScoped && providerKey.stamp == 0 && last != nil &&
			last.providerFingerprint == providerFingerprint &&
			last.brainKey == brainKey && last.attached == resolved.fromWatcher {
			last.providerKey = providerKey
			if !s.liveRowsMoved(live, last) {
				s.observeBrainTick(brainTickSame)
				return
			}
			liveBase, liveProvider = &last.liveBase, last.liveProvider
		}
	}
	var providerConversation work.CodexConversation
	if liveBase != nil {
		conversation = *liveBase
		providerConversation = (*previous).providerConversation
		s.observeBrainTick(brainTickLive)
	} else {
		providerConversation = conversation
		if !brainScoped {
			// Answered requests join the Session's thread after its projection;
			// Brain's thread takes its own in brainScopedConversation.
			conversation = s.withAnsweredRequests(resolved.targetID, conversation)
			conversation = s.withStoppedCommands(resolved.targetID, conversation)
		}
		if brainScoped {
			conversation, liveProvider = s.brainScopedConversationWithHost(raw.ConversationScopeKey, conversation, now)
			if reusedProvider {
				s.observeBrainTick(brainTickBrain)
			} else {
				s.observeBrainTick(brainTickProvider)
			}
		}
	}
	// Brain Chat's live text goes on the projection last, and only for a
	// subscriber that takes it: nothing above (the durable timeline, the
	// materialized rows) ever sees a live row.
	liveBaseConversation := conversation
	liveSig := ""
	if live {
		rows := s.brainLiveRows(liveProvider)
		liveSig = liveRowsSignature(rows)
		asideWhileOnEvent(rows, conversation.Activity)
		conversation.Events = withLiveRows(conversation.Events, rows)
	} else if sessionLive {
		conversation.Events = withLiveRows(conversation.Events, s.sessionLiveRows(resolved.targetID, conversation.Events))
	}
	if took := time.Since(projectionStart); took >= slowSessionInputLog {
		// The other half of a slow first snapshot: the load above is logged
		// on its own, and this is the Brain overlay and sanitize after it.
		wsLogger.Warn("slow conversation projection",
			applog.Session(resolved.targetID), slog.String("scope", raw.ConversationScopeKey),
			slog.Int("events", len(conversation.Events)), slog.Duration("took", took.Round(time.Millisecond)))
	}

	// Never-erase guard: an unavailable empty load (transcript miss, malformed
	// partial write, mtime flap) must never replace an authoritative non-empty
	// history — neither as a snapshot (empty identity is treated as a new
	// conversation) nor as a delete-everything delta. Hold the last-known-good
	// serving state instead; the next poll either restores the same source via
	// delta or binds a genuinely new conversation via snapshot. This is a
	// monotonicity invariant, not a retry heuristic: nothing is re-sent and no
	// timer is involved.
	if (*previous) != nil &&
		(*previous).conversation.Available &&
		len((*previous).conversation.Events) > 0 &&
		!conversation.Available &&
		len(conversation.Events) == 0 {
		if identity := codexConversationIdentity(conversation); identity == "" ||
			identity == codexConversationIdentity((*previous).conversation) {
			return
		}
	}

	// Memoized fingerprints/deltas are only sound when the provider reader
	// proves an authoritative nonzero content version AND the conversation is
	// not a Brain-thread overlay (which appends independently of the provider
	// source). Codex, Claude, Grok, and Pi return version 0 and must
	// retain the full pre-existing fingerprint and delta behavior: their
	// stable-ID in-place updates change event content without any changed-id
	// report, and a memoized fingerprint would suppress the delta forever.
	useMemoized := readerVersion != 0 && !brainScoped
	var fingerprint codexConversationFingerprintMemo
	if useMemoized {
		fingerprint = codexConversationSubscriptionFingerprintMemoized(
			conversation,
			(*previous),
			changedIDs,
		)
	} else {
		fingerprint = codexConversationFingerprintMemo{
			fingerprint: codexConversationSubscriptionFingerprint(conversation),
		}
	}
	if (*previous) != nil && (*previous).fingerprint == fingerprint.fingerprint {
		if brainScoped {
			// The answer is the one already sent, and what it was made from has
			// moved on: remember that, or every tick would find the keys behind
			// and project again until the answer next changed.
			last := *previous
			last.providerKey, last.brainKey = providerKey, brainKey
			last.providerFingerprint, last.providerConversation = providerFingerprint, providerConversation
			last.attached = resolved.fromWatcher
			last.liveBase, last.liveProvider, last.liveSig = liveBaseConversation, liveProvider, liveSig
		}
		return
	}
	next := codexConversationSubscriptionSnapshot{
		conversation:         conversation,
		fingerprint:          fingerprint.fingerprint,
		providerFingerprint:  providerFingerprint,
		providerConversation: providerConversation,
		providerKey:          providerKey,
		brainKey:             brainKey,
		eventsByID:           codexConversationEventsByID(conversation.Events),
		eventFingerprints:    fingerprint.eventFingerprints,
		revision:             1,
		readerVersion:        readerVersion,
		overlayVersion:       rewoundVersion,
		attached:             resolved.fromWatcher,
		liveBase:             liveBaseConversation,
		liveProvider:         liveProvider,
		liveSig:              liveSig,
	}
	if (*previous) != nil {
		next.liveSentAt = (*previous).liveSentAt
		if liveSig != (*previous).liveSig {
			next.liveSentAt = time.Now()
		}
	}
	if (*previous) != nil {
		next.revision = (*previous).revision + 1
	}

	if (*previous) == nil || !(*previous).conversation.Available ||
		codexConversationIdentity((*previous).conversation) != codexConversationIdentity(conversation) {
		if !s.isCurrentCodexSubscription(conn, subscriptionID, generation) {
			return
		}
		first, older := codexConversationFirstPage(conversation, raw.FirstEvents)
		s.sendJSON(conn, codexConversationSnapshotPayload(
			subscriptionID,
			generation,
			resolved.targetID,
			next.revision,
			first,
		))
		// The rest of the thread follows as the next revisions, a page at a
		// time and the newest first, so what the client holds after the last
		// is the whole conversation, as later deltas expect. One delta of
		// the 200 older events was one call of 125 ms on a dev box for an
		// app to take in, and more than NSH's 2 s on the owner's phone
		// (11-14); a page is a call of its own.
		pages := codexConversationOlderPages(older)
		final := next.revision + int64(len(pages))
		for index, page := range pages {
			if !s.isCurrentCodexSubscription(conn, subscriptionID, generation) {
				return
			}
			from := codexConversationSubscriptionSnapshot{conversation: first, revision: next.revision + int64(index)}
			to := codexConversationSubscriptionSnapshot{conversation: next.conversation, revision: from.revision + 1}
			s.sendJSON(conn, codexConversationDeltaPayload(
				subscriptionID,
				generation,
				resolved.targetID,
				from,
				to,
				page,
				nil,
			))
		}
		next.revision = final
		*previous = &next
		return
	}

	var upserts []work.CodexConversationEvent
	var deletes []string
	if useMemoized {
		upserts, deletes = codexConversationDeltaMemoized(
			(*previous).eventsByID,
			(*previous).eventFingerprints,
			conversation.Events,
			next.eventFingerprints,
		)
	} else {
		upserts, deletes = codexConversationDelta(
			(*previous).eventsByID,
			conversation.Events,
		)
	}
	// With live text off the delta is the one every client gets.
	liveOn := (live || sessionLive) && s.liveText.Enabled()
	if liveOn {
		upserts = shortBodies((*previous).eventsByID, upserts, deletes)
	}
	if !s.isCurrentCodexSubscription(conn, subscriptionID, generation) {
		return
	}
	delta := codexConversationDeltaPayload(
		subscriptionID,
		generation,
		resolved.targetID,
		**previous,
		next,
		upserts,
		deletes,
	)
	if liveOn {
		compactDeltaMetadata(delta, (*previous).conversation)
	}
	s.sendJSON(conn, delta)
	*previous = &next
}

// brainProjectionKey names the Brain side of a Brain-scoped conversation: what
// the overlay reads besides the provider conversation. Each part is a counter
// of the thing that owns the data, so comparing keys reads none of it. The
// Store's moves with every write that can change the timeline, the Work and
// Event rows, the chat state and the Host binding; the calendar's with every
// committed change to a scheduled result. held is time alone: rows that wait
// for a turn's end come back without a write when it stays out.
type brainProjectionKey struct {
	store    uint64
	calendar uint64
	answered uint64
	held     bool
}

func (s *Server) brainProjectionKey(scopeKey string) brainProjectionKey {
	const prefix = "brain-thread:"
	if s.brain == nil || !strings.HasPrefix(strings.TrimSpace(scopeKey), prefix) {
		return brainProjectionKey{}
	}
	key := brainProjectionKey{store: s.brain.ConversationProjectionVersion(), answered: s.answeredLedger().Version(), held: s.brain.HoldsEndedTurn()}
	if s.calendar != nil {
		key.calendar = s.calendar.Generation()
	}
	return key
}

// providerProjectionKey names a loaded provider conversation by what is cheap
// to read of it: the parse its events came from (zero when the load was not a
// retained parse, which proves nothing), the facts the load adds around the
// events, the overlay that was applied to them and whether the Session is
// attached. Equal keys with a nonzero stamp are the same conversation. The
// file's modification time is not part of it: the Brain overlay replaces
// Updated, and a transcript that is still being written moves its time faster
// than a large one parses.
type providerProjectionKey struct {
	stamp     uint64
	attached  bool
	rewound   uint64
	available bool
	path      string
	sessionID string
	cwd       string
	source    string
	reason    string
	events    int
	activity  providerActivityKey
}

type providerActivityKey struct {
	present   bool
	id        string
	status    work.ProviderActivityStatus
	startedAt string
	settledAt string
}

func newProviderProjectionKey(stamp uint64, attached bool, rewound uint64, conversation work.CodexConversation) providerProjectionKey {
	key := providerProjectionKey{
		stamp: stamp, attached: attached, rewound: rewound,
		available: conversation.Available, path: conversation.Path, sessionID: conversation.SessionID,
		cwd: conversation.CWD, source: conversation.Source, reason: conversation.Reason,
		events: len(conversation.Events),
	}
	if activity := conversation.Activity; activity != nil {
		key.activity = providerActivityKey{
			present: true, id: activity.ID, status: activity.Status,
			startedAt: activity.StartedAt, settledAt: activity.SettledAt,
		}
	}
	return key
}

func conversationForProviderAttachment(conversation work.CodexConversation, attached bool) work.CodexConversation {
	if !attached {
		// Detached transcripts remain valid history but cannot claim a current
		// executor Activity.
		conversation.Activity = nil
	}
	return conversation
}

func codexConversationSyncStatusPayload(
	subscriptionID string,
	generation string,
	targetID string,
	revision int64,
	reason string,
) map[string]any {
	return map[string]any{
		"type":            "codex_conversation_sync_status",
		"request_id":      subscriptionID,
		"generation":      generation,
		"worker_id":       targetID,
		"conversation_id": "",
		"revision":        revision,
		"state":           "syncing",
		"reason":          reason,
	}
}

// maxConversationFirstEvents bounds first_events; a thread is 240 events.
const maxConversationFirstEvents = 240

// codexConversationFirstPage splits a thread's first snapshot for a client that
// asked for its newest firstEvents events first: the conversation with only
// those, and the other events, which follow as deltas. Events the chat leaves
// out (Aside) are among the others: after a night of Workers the newest 40 may
// all be such, and the chat would open empty. A phone behind a slow
// link paints the end of the thread from some 20 KB (deflated) instead of
// waiting for all of it (250 KB for a Brain thread): the rest arrives while
// the person reads. firstEvents <= 0, or a thread no longer than that, is one
// snapshot as before.
func codexConversationFirstPage(conversation work.CodexConversation, firstEvents int) (work.CodexConversation, []work.CodexConversationEvent) {
	if firstEvents <= 0 || firstEvents > maxConversationFirstEvents || len(conversation.Events) <= firstEvents {
		return conversation, nil
	}
	page := make([]work.CodexConversationEvent, 0, firstEvents)
	others := make([]work.CodexConversationEvent, 0, len(conversation.Events))
	for _, event := range slices.Backward(conversation.Events) {
		if !event.Aside && len(page) < firstEvents {
			page = append(page, event)
		} else {
			others = append(others, event)
		}
	}
	slices.Reverse(page)
	slices.Reverse(others)
	first := conversation
	first.Events = page
	return first, others
}

// codexConversationOlderPageEvents is how many of a thread's older events
// one delta carries after its first page (first_events).
const codexConversationOlderPageEvents = 40

// codexConversationOlderPages splits the events before a first page into
// pages of codexConversationOlderPageEvents, the newest page first: the
// client draws the thread upwards from what it already shows.
func codexConversationOlderPages(older []work.CodexConversationEvent) [][]work.CodexConversationEvent {
	var pages [][]work.CodexConversationEvent
	for end := len(older); end > 0; end -= codexConversationOlderPageEvents {
		start := end - codexConversationOlderPageEvents
		if start < 0 {
			start = 0
		}
		pages = append(pages, older[start:end])
	}
	return pages
}

func codexConversationSnapshotPayload(
	subscriptionID string,
	generation string,
	targetID string,
	revision int64,
	conversation work.CodexConversation,
) map[string]any {
	return map[string]any{
		"type":            "codex_conversation_snapshot",
		"request_id":      subscriptionID,
		"generation":      generation,
		"worker_id":       targetID,
		"conversation_id": codexConversationIdentity(conversation),
		"revision":        revision,
		"conversation":    conversation,
	}
}

func codexConversationDeltaPayload(
	subscriptionID string,
	generation string,
	targetID string,
	previous codexConversationSubscriptionSnapshot,
	next codexConversationSubscriptionSnapshot,
	upserts []work.CodexConversationEvent,
	deletes []string,
) map[string]any {
	conversation := next.conversation
	delta := map[string]any{
		"type":            "codex_conversation_delta",
		"request_id":      subscriptionID,
		"generation":      generation,
		"worker_id":       targetID,
		"conversation_id": codexConversationIdentity(conversation),
		"base_revision":   previous.revision,
		"revision":        next.revision,
		"available":       conversation.Available,
		"reason":          conversation.Reason,
		"source":          conversation.Source,
		"path":            conversation.Path,
		"session_id":      conversation.SessionID,
		"cwd":             conversation.CWD,
		"updated_at":      conversation.Updated,
		"upserts":         upserts,
		"deletes":         deletes,
	}
	if !providerActivitiesEqual(previous.conversation.Activity, conversation.Activity) {
		// The key is intentionally present with nil when a prior Activity clears.
		delta["activity"] = conversation.Activity
	}
	return delta
}

func (s *Server) isCurrentCodexSubscription(conn *websocket.Conn, subscriptionID, generation string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	subscriptions := s.codexSubs[conn]
	current, ok := subscriptions[subscriptionID]
	return ok && current.generation == generation
}

// projectProviderConversation is a provider conversation as the apps see it.
// Brain's Chat overlays the Host Session's live conversation, so it leaves out
// what every other path to Chat leaves out: Mewla's private Host prompts
// (activation, bootstrap, handoff) with what the agent did and said about
// them, and the provider's refusal of a Work delivery that is replayed. Both
// are read before sanitizing drops the Work-event inputs, which end a private
// turn and are what a refusal answered.
func projectProviderConversation(conversation work.CodexConversation, brainScoped bool) work.CodexConversation {
	if brainScoped {
		conversation.Events = brainOverlayEvents(conversation.Events)
	}
	return work.SanitizeConversationProjection(conversation)
}

// brainOverlayEvents is what Chat's overlay keeps of the Host Session's live
// conversation. A Host transcript opens on Mewla's bootstrap and activation,
// so the private-turn filter applies to one that carries any of its prompts;
// a conversation with none (an agent's Session read in a Brain scope) has
// nothing private in it and keeps its opening rows.
func brainOverlayEvents(events []work.CodexConversationEvent) []work.CodexConversationEvent {
	for _, event := range events {
		if event.Kind == "user_message" && event.Origin != work.ConversationOriginProvider && work.IsPrivateHostPrompt(event.Body) {
			return brain.HostChatEvents(events)
		}
	}
	return brain.WithProgressMarks(brain.SuppressRefusedWorkReplies(events))
}

func (s *Server) brainScopedConversation(scopeKey string, conversation work.CodexConversation, now time.Time) work.CodexConversation {
	merged, _ := s.brainScopedConversationWithHost(scopeKey, conversation, now)
	return merged
}

// brainScopedConversationWithHost is brainScopedConversation that also returns
// the current host's own conversation events it laid over the timeline (none
// for another thread): what Brain Chat's live text is checked against.
func (s *Server) brainScopedConversationWithHost(scopeKey string, conversation work.CodexConversation, now time.Time) (work.CodexConversation, []work.CodexConversationEvent) {
	const prefix = "brain-thread:"
	if s.brain == nil || !strings.HasPrefix(strings.TrimSpace(scopeKey), prefix) {
		return conversation, nil
	}
	threadID := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(scopeKey), prefix))
	if threadID == "" {
		return conversation, nil
	}
	known, err := s.brain.HasChatThread(threadID)
	if err != nil {
		conversation.Available = false
		conversation.Reason = "brain_threads_unavailable"
		return conversation, nil
	}
	if !known {
		conversation.Available = false
		conversation.Reason = "brain_thread_unknown"
		conversation.Events = []work.CodexConversationEvent{}
		conversation.Activity = nil
		return conversation, nil
	}
	currentThreadID, currentThreadErr := s.brain.ChatThreadID()
	if currentThreadErr != nil {
		conversation.Available = false
		conversation.Reason = "brain_threads_unavailable"
		return conversation, nil
	}
	isCurrentThread := currentThreadErr == nil && strings.TrimSpace(currentThreadID) != "" &&
		threadID == strings.TrimSpace(currentThreadID)

	liveActivity := conversation.Activity
	providerEvents := []work.CodexConversationEvent(nil)
	if isCurrentThread {
		// Durable finals come from the Host Executor Session transcript
		// identity. Live cwd matching is never the recurring authority.
		bound, boundErr := s.brain.HostBoundProviderConversation()
		if boundErr == nil && bound.Available {
			conversation = work.PreferHostBoundConversation(conversation, bound)
			_ = s.brain.MaterializeProviderConversation(threadID, bound)
		}
		_ = s.brain.MaterializeProviderConversation(threadID, conversation)
		providerEvents = conversation.Events
	} else {
		liveActivity = nil
	}

	timelineItems, timelineErr := s.brain.ThreadTimelineView(threadID, 0)
	if timelineErr != nil {
		conversation.Available = false
		conversation.Reason = "brain_timeline_unavailable"
		return conversation, nil
	}
	eventsByID := make(map[string]int, len(timelineItems)+len(providerEvents)+8)
	uniqueEvents := make([]work.CodexConversationEvent, 0, len(timelineItems)+len(providerEvents)+8)
	appendUnique := func(event work.CodexConversationEvent) {
		id := strings.TrimSpace(event.ID)
		if id != "" {
			if index, ok := eventsByID[id]; ok {
				uniqueEvents[index] = event
				return
			}
			eventsByID[id] = len(uniqueEvents)
		}
		uniqueEvents = append(uniqueEvents, event)
	}
	for _, event := range timelineItemsToConversationEventsForServer(timelineItems) {
		appendUnique(event)
	}
	// Current-host provider events overlay the durable timeline so tools,
	// streaming partials, and live Activity remain visible. An empty provider
	// snapshot leaves the durable timeline intact. Durable calendar/work_result
	// rows win over provider duplicates with the same ID. User rows come only
	// from the durable timeline: materialization above already decided which
	// provider inputs echo a Brain admission and which are independent Terminal
	// inputs, so the overlay never makes a second, live-only decision.
	for _, event := range providerEvents {
		if strings.TrimSpace(event.Kind) == "user_message" {
			continue
		}
		id := strings.TrimSpace(event.ID)
		if id != "" {
			if index, ok := eventsByID[id]; ok {
				existing := uniqueEvents[index]
				if existing.Source == "calendar_result" || existing.Source == "work_result" {
					continue
				}
				uniqueEvents[index] = event
				continue
			}
			eventsByID[id] = len(uniqueEvents)
		}
		uniqueEvents = append(uniqueEvents, event)
	}
	results := []calendar.ScheduledResult{}
	if s.calendar != nil {
		results = s.calendar.ScheduledResults(threadID, 0)
	}
	for _, result := range results {
		appendUnique(calendarResultConversationEvent(result))
	}
	for _, event := range s.brainThreadAnsweredRequests(threadID) {
		appendUnique(event)
	}
	uniqueEvents = withoutWatchEvents(uniqueEvents)
	if lifecycleErr := s.brain.AnnotateWorkResultEvents(uniqueEvents); lifecycleErr != nil {
		conversation.Available = false
		conversation.Reason = "brain_work_lifecycle_unavailable"
		return conversation, nil
	}

	sort.SliceStable(uniqueEvents, func(left, right int) bool {
		return brainConversationEventLess(uniqueEvents[left], uniqueEvents[right])
	})
	running := liveActivity != nil && liveActivity.Status == work.ProviderActivityRunning
	if !isCurrentThread {
		s.brain.AnnotatePageAside(uniqueEvents)
	} else if s.brain.AnnotateAside(uniqueEvents, running) {
		onEvent := *liveActivity
		onEvent.Aside = true
		liveActivity = &onEvent
	}
	conversation.Events = uniqueEvents
	conversation.Activity = liveActivity
	conversation.Available = true
	conversation.Reason = ""
	conversation.Source = "brain_chat"
	conversation.SessionID = prefix + threadID
	conversation.Updated = &now
	return conversation, providerEvents
}

// timelineItemsToConversationEventsForServer adapts brain timeline rows without
// importing unexported helpers across packages.
func timelineItemsToConversationEventsForServer(items []brain.TimelineItem) []work.CodexConversationEvent {
	return brain.TimelineItemsToConversationEvents(items)
}

func calendarResultConversationEvent(result calendar.ScheduledResult) work.CodexConversationEvent {
	title := strings.TrimSpace(result.Title)
	status := strings.TrimSpace(string(result.Status))
	if title != "" && status != "" {
		title += " " + status
	}
	body := strings.TrimSpace(result.Body)
	if heading := strings.TrimSpace(result.Title + " " + status); heading != "" {
		body = strings.TrimSpace(strings.TrimPrefix(body, "**"+heading+"**"))
	}
	return work.CodexConversationEvent{
		ID:        result.ID,
		Timestamp: result.CreatedAt.Format(time.RFC3339Nano),
		Kind:      "status",
		Title:     title,
		Body:      body,
		Status:    status,
		Source:    "calendar_result",
	}
}

func brainConversationEventLess(left, right work.CodexConversationEvent) bool {
	leftTime, leftOK := parseConversationEventTime(left.Timestamp)
	rightTime, rightOK := parseConversationEventTime(right.Timestamp)
	if leftOK != rightOK {
		// Structured events normally carry timestamps. Legacy undated events sort
		// first so they cannot pin a later scheduled result at the footer.
		return !leftOK
	}
	if leftOK && !leftTime.Equal(rightTime) {
		return leftTime.Before(rightTime)
	}
	if left.Seq != right.Seq {
		return left.Seq < right.Seq
	}
	return left.ID < right.ID
}

func parseConversationEventTime(value string) (time.Time, bool) {
	parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(value))
	return parsed, err == nil
}

func codexConversationIdentity(conversation work.CodexConversation) string {
	if strings.TrimSpace(conversation.SessionID) != "" {
		return conversation.SessionID
	}
	if strings.TrimSpace(conversation.Path) != "" {
		return conversation.Path
	}
	return conversation.CWD
}

type codexConversationFingerprintMemo struct {
	fingerprint       string
	eventFingerprints map[string]string
}

// codexConversationSubscriptionFingerprintMemoized computes the conversation
// fingerprint while memoizing per-event fingerprints. Only events listed in
// changedIDs (or missing from the previous memo) are re-hashed; the rest of
// the history is never re-read for hashing. O(events) small-string work per
// poll instead of O(total conversation text).
func codexConversationSubscriptionFingerprintMemoized(
	conversation work.CodexConversation,
	previous *codexConversationSubscriptionSnapshot,
	changedIDs []string,
) codexConversationFingerprintMemo {
	hash := fnv.New64a()
	writeFingerprintString(hash, codexConversationIdentity(conversation))
	writeFingerprintString(hash, conversation.Path)
	writeFingerprintString(hash, conversation.SessionID)
	writeFingerprintBool(hash, conversation.Available)
	writeFingerprintString(hash, conversation.Reason)
	writeFingerprintString(hash, conversation.Source)
	writeFingerprintString(hash, conversation.CWD)
	writeProviderActivityFingerprint(hash, conversation.Activity)

	eventFingerprints := map[string]string{}
	if previous != nil {
		for id, fingerprint := range previous.eventFingerprints {
			eventFingerprints[id] = fingerprint
		}
	}
	changed := make(map[string]struct{}, len(changedIDs)+1)
	for _, id := range changedIDs {
		changed[id] = struct{}{}
	}
	writeFingerprintInt(hash, len(conversation.Events))
	for _, event := range conversation.Events {
		id := strings.TrimSpace(event.ID)
		if _, ok := eventFingerprints[id]; !ok || event.Source == answeredConversationKind {
			// New or unknown event: its fingerprint must be computed. An
			// answered request is an overlay the reader does not version.
			changed[id] = struct{}{}
		}
		if _, needs := changed[id]; needs {
			eventFingerprints[id] = codexConversationEventFingerprint(event)
		}
		writeFingerprintString(hash, id)
		writeFingerprintString(hash, eventFingerprints[id])
	}
	return codexConversationFingerprintMemo{
		fingerprint:       fmt.Sprintf("%016x", hash.Sum64()),
		eventFingerprints: eventFingerprints,
	}
}

// codexConversationDeltaMemoized computes the upsert/delete sets against
// memoized per-event fingerprints so unchanged events are compared by a short
// hash string instead of re-hashing their full text.
func codexConversationDeltaMemoized(
	previous map[string]work.CodexConversationEvent,
	previousFingerprints map[string]string,
	next []work.CodexConversationEvent,
	nextFingerprints map[string]string,
) ([]work.CodexConversationEvent, []string) {
	var upserts []work.CodexConversationEvent
	nextIDs := make(map[string]struct{}, len(next))
	for _, event := range next {
		id := strings.TrimSpace(event.ID)
		if id == "" {
			upserts = append(upserts, event)
			continue
		}
		nextIDs[id] = struct{}{}
		if _, ok := previous[id]; !ok ||
			previousFingerprints[id] != nextFingerprints[id] {
			upserts = append(upserts, event)
		}
	}
	var deletes []string
	for id := range previous {
		if _, ok := nextIDs[id]; !ok {
			deletes = append(deletes, id)
		}
	}
	return upserts, deletes
}

func codexConversationSubscriptionFingerprint(conversation work.CodexConversation) string {
	hash := fnv.New64a()
	writeFingerprintString(hash, codexConversationIdentity(conversation))
	writeFingerprintString(hash, conversation.Path)
	writeFingerprintString(hash, conversation.SessionID)
	writeFingerprintBool(hash, conversation.Available)
	writeFingerprintString(hash, conversation.Reason)
	writeFingerprintString(hash, conversation.Source)
	writeFingerprintString(hash, conversation.CWD)
	writeProviderActivityFingerprint(hash, conversation.Activity)
	writeCodexConversationEventsFingerprint(hash, conversation.Events)
	return fmt.Sprintf("%016x", hash.Sum64())
}

func writeProviderActivityFingerprint(w io.Writer, activity *work.ProviderActivity) {
	if activity == nil {
		writeFingerprintString(w, "")
		return
	}
	writeFingerprintString(w, activity.ID)
	writeFingerprintString(w, string(activity.Status))
	writeFingerprintString(w, activity.StartedAt)
	writeFingerprintString(w, activity.SettledAt)
	writeFingerprintBool(w, activity.Aside)
}

func providerActivitiesEqual(left, right *work.ProviderActivity) bool {
	return left == right || left != nil && right != nil &&
		left.ID == right.ID &&
		left.Status == right.Status &&
		left.StartedAt == right.StartedAt &&
		left.SettledAt == right.SettledAt &&
		left.Aside == right.Aside
}

func codexConversationEventsFingerprint(events []work.CodexConversationEvent) string {
	hash := fnv.New64a()
	writeCodexConversationEventsFingerprint(hash, events)
	return fmt.Sprintf("%016x", hash.Sum64())
}

func codexConversationEventsByID(events []work.CodexConversationEvent) map[string]work.CodexConversationEvent {
	byID := make(map[string]work.CodexConversationEvent, len(events))
	for _, event := range events {
		if strings.TrimSpace(event.ID) == "" {
			continue
		}
		byID[event.ID] = event
	}
	return byID
}

func codexConversationDelta(
	previous map[string]work.CodexConversationEvent,
	next []work.CodexConversationEvent,
) ([]work.CodexConversationEvent, []string) {
	var upserts []work.CodexConversationEvent
	nextIDs := make(map[string]struct{}, len(next))
	for _, event := range next {
		id := strings.TrimSpace(event.ID)
		if id == "" {
			upserts = append(upserts, event)
			continue
		}
		nextIDs[id] = struct{}{}
		if previousEvent, ok := previous[id]; !ok || codexConversationEventFingerprint(previousEvent) != codexConversationEventFingerprint(event) {
			upserts = append(upserts, event)
		}
	}
	var deletes []string
	for id := range previous {
		if _, ok := nextIDs[id]; !ok {
			deletes = append(deletes, id)
		}
	}
	return upserts, deletes
}

func codexConversationEventFingerprint(event work.CodexConversationEvent) string {
	hash := fnv.New64a()
	writeCodexConversationEventFingerprint(hash, event)
	return fmt.Sprintf("%016x", hash.Sum64())
}

func writeCodexConversationEventsFingerprint(w io.Writer, events []work.CodexConversationEvent) {
	writeFingerprintInt(w, len(events))
	for _, event := range events {
		writeCodexConversationEventFingerprint(w, event)
	}
}

func writeCodexConversationEventFingerprint(w io.Writer, event work.CodexConversationEvent) {
	writeFingerprintString(w, event.ID)
	writeFingerprintInt(w, event.Seq)
	writeFingerprintString(w, event.Timestamp)
	writeFingerprintString(w, event.Kind)
	writeFingerprintString(w, event.Role)
	writeFingerprintString(w, event.Title)
	writeFingerprintString(w, event.Body)
	writeFingerprintInt(w, len(event.Attachments))
	for _, file := range event.Attachments {
		writeFingerprintString(w, file.Name)
		writeFingerprintString(w, file.Path)
		writeFingerprintString(w, file.ContentType)
	}
	writeFingerprintString(w, event.Command)
	writeFingerprintString(w, event.ToolName)
	writeFingerprintString(w, event.Input)
	writeFingerprintString(w, event.Output)
	writeFingerprintString(w, event.CallID)
	if event.ExitCode == nil {
		writeFingerprintString(w, "")
	} else {
		writeFingerprintInt(w, *event.ExitCode)
	}
	writeFingerprintString(w, event.Status)
	writeFingerprintString(w, event.PluginAccountID)
	writeFingerprintString(w, event.GrantPermission)
	writeFingerprintString(w, event.ComicJSON)
	writeFingerprintString(w, event.FeedCardID)
	writeFingerprintBool(w, event.Partial)
	writeFingerprintBool(w, event.Aside)
	writeFingerprintBool(w, event.Transient)
	writeFingerprintString(w, event.StreamKey)
	writeFingerprintString(w, event.BodyFrom)
	writeFingerprintString(w, event.BodyAppend)
	writeFingerprintStrings(w, event.Files)
	writeFingerprintFileChanges(w, event.FileChanges)
	writeFingerprintString(w, event.Explanation)
	writeFingerprintPlan(w, event.Plan)
	writeFingerprintChoice(w, event.Choice)
	writeFingerprintString(w, event.Source)
	writeFingerprintString(w, event.Origin)
	writeFingerprintSubagent(w, event.Subagent)
	// The Work card and the other typed rows. A change in any of these alone
	// (a review settling, a Session closing, a card read) is a change to send.
	writeFingerprintString(w, event.WorkID)
	writeFingerprintString(w, event.WorkSession)
	if to := event.ReplyTo; to != nil {
		writeFingerprintString(w, to.MessageID+"\n"+to.From+"\n"+to.Words+"\n"+to.AskID+"\n"+to.WorkID+"\n"+to.Title)
	}
	for _, on := range event.Reactions {
		writeFingerprintString(w, on.Emoji+"\n"+on.WorkID+"\n"+on.Words+"\n"+strconv.FormatInt(on.At, 10))
	}
	writeFingerprintInt(w, len(event.Reactions))
	writeFingerprintString(w, event.SessionName)
	writeFingerprintBool(w, event.Unread)
	writeFingerprintString(w, event.WorkReviewState)
	writeFingerprintString(w, event.WorkSessionState)
	writeFingerprintBool(w, event.WorkResultCurrent)
	writeFingerprintString(w, event.WorkPhase)
	writeFingerprintString(w, event.WorkAttention)
	writeFingerprintString(w, event.WorkEventKind)
	writeFingerprintString(w, event.WorkDetailsJSON)
	writeFingerprintString(w, event.WorkWaitFor)
	for _, action := range event.WorkActions {
		writeFingerprintString(w, action.Kind)
		writeFingerprintString(w, action.URL)
		writeFingerprintString(w, action.SessionID)
		writeFingerprintString(w, action.Cwd)
		writeFingerprintString(w, action.Path)
	}
	writeFingerprintInt(w, len(event.WorkActions))
	if request := event.Request; request == nil {
		writeFingerprintString(w, "")
	} else {
		encoded, _ := json.Marshal(request)
		writeFingerprintString(w, string(encoded))
	}
	writeFingerprintTool(w, event.Tool)
}

// writeFingerprintTool: a call's time and result can change while its raw
// fields do not (the time comes from fields the wire leaves out).
func writeFingerprintTool(w io.Writer, tool *work.ConversationTool) {
	if tool == nil {
		writeFingerprintString(w, "")
		return
	}
	encoded, _ := json.Marshal(tool)
	writeFingerprintString(w, string(encoded))
}

func writeFingerprintSubagent(w io.Writer, subagent *work.CodexConversationSubagent) {
	if subagent == nil {
		writeFingerprintString(w, "")
		return
	}
	writeFingerprintString(w, subagent.AgentID)
	writeFingerprintString(w, subagent.Type)
	writeFingerprintString(w, subagent.Description)
	writeFingerprintBool(w, subagent.Finished)
	writeFingerprintString(w, subagent.StartedAt)
	writeFingerprintString(w, subagent.EndedAt)
	writeCodexConversationEventsFingerprint(w, subagent.Steps)
}

func writeFingerprintChoice(w io.Writer, choice *work.ConversationChoice) {
	if choice == nil {
		writeFingerprintString(w, "")
		return
	}
	encoded, _ := json.Marshal(choice)
	writeFingerprintString(w, string(encoded))
}

func writeFingerprintFileChanges(w io.Writer, changes []work.CodexConversationFileChange) {
	writeFingerprintInt(w, len(changes))
	for _, change := range changes {
		writeFingerprintString(w, change.Path)
		writeFingerprintString(w, change.MovePath)
		writeFingerprintString(w, change.Operation)
		if change.Additions == nil {
			writeFingerprintString(w, "")
		} else {
			writeFingerprintInt(w, *change.Additions)
		}
		if change.Deletions == nil {
			writeFingerprintString(w, "")
		} else {
			writeFingerprintInt(w, *change.Deletions)
		}
	}
}

func writeFingerprintString(w io.Writer, value string) {
	var buffer [24]byte
	_, _ = w.Write(append(strconv.AppendInt(buffer[:0], int64(len(value)), 10), ':'))
	_, _ = io.WriteString(w, value)
	_, _ = io.WriteString(w, "\x00")
}

func writeFingerprintBool(w io.Writer, value bool) {
	if value {
		writeFingerprintString(w, "true")
		return
	}
	writeFingerprintString(w, "false")
}

func writeFingerprintInt(w io.Writer, value int) {
	_, _ = fmt.Fprintf(w, "%d\x00", value)
}

func writeFingerprintStrings(w io.Writer, values []string) {
	writeFingerprintInt(w, len(values))
	for _, value := range values {
		writeFingerprintString(w, value)
	}
}

func writeFingerprintPlan(w io.Writer, steps []work.CodexPlanStep) {
	writeFingerprintInt(w, len(steps))
	for _, step := range steps {
		writeFingerprintString(w, step.Step)
		writeFingerprintString(w, step.Status)
	}
}

func clientStartedAt(raw json.RawMessage) time.Time {
	if len(raw) == 0 || string(raw) == "null" {
		return time.Time{}
	}
	var numeric float64
	if err := json.Unmarshal(raw, &numeric); err == nil && numeric > 0 {
		seconds := int64(numeric)
		nanos := int64((numeric - float64(seconds)) * 1_000_000_000)
		if numeric > 10_000_000_000 {
			seconds = int64(numeric / 1000)
			nanos = int64(numeric-float64(seconds*1000)) * int64(time.Millisecond)
		}
		return time.Unix(seconds, nanos).UTC()
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return time.Time{}
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return time.Time{}
	}
	if parsed, err := time.Parse(time.RFC3339Nano, text); err == nil {
		return parsed.UTC()
	}
	if parsed, err := time.Parse(time.RFC3339, text); err == nil {
		return parsed.UTC()
	}
	return time.Time{}
}

func (s *Server) handleCodexAsset(conn *websocket.Conn, raw clientMessage) {
	path := strings.TrimSpace(raw.Path)
	if path == "" {
		s.sendErrorWithRequestID(conn, raw.RequestID, "codex_asset_failed", "missing asset path")
		return
	}
	named := path
	if s.remoteWorkerComputer(raw.WorkerID) != "" {
		// The path is on the computer the Worker runs on.
		local, done, err := s.workerPicture(raw.WorkerID, path)
		if err != nil {
			s.sendErrorWithRequestID(conn, raw.RequestID, "codex_asset_failed", err.Error())
			return
		}
		defer done()
		path = local
	}
	if !filepath.IsAbs(path) {
		if strings.TrimSpace(raw.Cwd) == "" {
			s.sendErrorWithRequestID(conn, raw.RequestID, "codex_asset_failed", "relative asset path requires cwd")
			return
		}
		path = filepath.Join(raw.Cwd, path)
	}
	path = filepath.Clean(path)
	if named = strings.TrimSpace(named); s.remoteWorkerComputer(raw.WorkerID) == "" {
		named = path
	}

	info, err := os.Stat(path)
	if err != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "codex_asset_failed", err.Error())
		return
	}
	if info.IsDir() {
		s.sendErrorWithRequestID(conn, raw.RequestID, "codex_asset_failed", "asset path is a directory")
		return
	}
	if info.Size() > maxCodexAssetBytes {
		s.sendErrorWithRequestID(conn, raw.RequestID, "codex_asset_failed", "asset is too large to preview")
		return
	}

	data, err := os.ReadFile(path)
	if err != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "codex_asset_failed", err.Error())
		return
	}
	contentType := codexAssetContentType(path, data)
	if !strings.HasPrefix(contentType, "image/") {
		s.sendErrorWithRequestID(conn, raw.RequestID, "codex_asset_failed", "asset is not a supported image")
		return
	}
	if raw.MaxEdge > 0 {
		data, contentType = attachment.FitImage(data, min(max(raw.MaxEdge, 64), 4096))
	}

	s.sendJSON(conn, map[string]any{
		"type":         "codex_asset",
		"request_id":   raw.RequestID,
		"path":         named,
		"content_type": contentType,
		"data_url":     "data:" + contentType + ";base64," + base64.StdEncoding.EncodeToString(data),
	})
}

func codexAssetContentType(path string, data []byte) string {
	contentType := http.DetectContentType(data)
	if strings.HasPrefix(contentType, "image/") {
		return contentType
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	}
	return contentType
}

// workItemsForClients is the Work read model clients load: calendar Work they
// can still reach, each with its full body.
func (s *Server) workItemsForClients() []*work.Item {
	linked := map[string]bool{}
	if s.calendar != nil {
		for _, item := range s.calendar.List() {
			if id := strings.TrimSpace(item.LinkedWorkID); id != "" {
				linked[id] = true
			}
		}
	}
	live := map[string]bool{}
	for _, session := range s.currentVisibleWorkerSessions() {
		live[session.ID] = true
	}
	return work.InUseCalendarWorkItems(s.work.List(), linked, live)
}

func (s *Server) handleListWorkItems(conn *websocket.Conn, raw clientMessage) {
	if s.work == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "list_work_items_failed", "work store not configured")
		return
	}
	s.sendJSON(conn, map[string]any{
		"type":       "work_items_snapshot",
		"request_id": raw.RequestID,
		"work_items": s.workItemsForClients(),
	})
}

func (s *Server) sendBrainSnapshot(conn *websocket.Conn, requestID string) {
	if s.brain == nil {
		return
	}
	snapshot, err := s.brain.Snapshot()
	if err != nil {
		s.sendErrorWithRequestID(conn, requestID, "brain_snapshot_failed", err.Error())
		return
	}
	s.replyBrainSnapshot(conn, requestID, snapshot)
}

func (s *Server) replyBrainSnapshot(conn *websocket.Conn, requestID string, snapshot brain.Snapshot) {
	s.mu.Lock()
	client := s.clients[conn]
	s.mu.Unlock()
	if client != nil && client.mewlaApp {
		snapshot.ProviderOutages = s.chatHostOutages(snapshot)
	}
	payload, err := s.brainSnapshotWire(snapshot)
	if err != nil {
		s.sendErrorWithRequestID(conn, requestID, "brain_snapshot_failed", err.Error())
		return
	}
	s.sendJSON(conn, map[string]any{
		"type":       "brain_snapshot",
		"request_id": requestID,
		"brain":      payload,
	})
}

func (s *Server) handleBrainSetExecutor(conn *websocket.Conn, raw clientMessage) {
	if s.brain == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_unavailable", "Brain is not configured")
		return
	}
	executorID := strings.TrimSpace(raw.ExecutorID)
	if executorID == "" {
		executorID = strings.TrimSpace(raw.AdapterID)
	}
	// The choice is kept and answered at once; bringing the new Host up takes
	// as long as the agent takes to open, so the Host continuity owner does it
	// and clients follow the snapshots (and a host_problem if it fails).
	snapshot, err := s.brain.SelectHostExecutor(executorID)
	if err != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_set_executor_failed", err.Error())
		return
	}
	s.replyBrainSnapshot(conn, raw.RequestID, snapshot)
	select {
	case s.brainHostRecovery <- struct{}{}:
	default:
	}
	s.broadcastBrainHostCapabilityRefresh()
}

func (s *Server) handleBrainContext(conn *websocket.Conn, raw clientMessage) {
	if s.brain == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_unavailable", "Brain is not configured")
		return
	}
	context, err := s.brain.Context()
	if err != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_context_failed", err.Error())
		return
	}
	s.sendJSON(conn, map[string]any{
		"type":       "brain_context",
		"request_id": raw.RequestID,
		"context":    context,
	})
}

func (s *Server) handleBrainGC(conn *websocket.Conn, raw clientMessage) {
	if s.brain == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_unavailable", "Brain is not configured")
		return
	}
	report, err := s.brain.Housekeeping()
	if err != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_gc_failed", err.Error())
		return
	}
	s.sendJSON(conn, map[string]any{
		"type":         "brain_gc",
		"request_id":   raw.RequestID,
		"housekeeping": report,
	})
}

func (s *Server) handleBrainWorkRead(conn *websocket.Conn, raw clientMessage) {
	if s.brain == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_unavailable", "Brain is not configured")
		return
	}
	changed, err := s.brain.MarkWorkRead(strings.TrimSpace(raw.ID), raw.SaysNews)
	if err != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_work_read_failed", err.Error())
		return
	}
	s.sendJSON(conn, map[string]any{
		"type":       "brain_work_read",
		"request_id": raw.RequestID,
		"work_id":    strings.TrimSpace(raw.ID),
	})
	// Read is one state for the person: every other app drops its unread
	// mark now, not at Brain's next unrelated change.
	if changed {
		s.broadcastBrainSnapshot()
	}
}

// handleBrainToldSeen records that the person saw what Brain told them of
// Works, on whichever app; every other app takes them out of New.
func (s *Server) handleBrainToldSeen(conn *websocket.Conn, raw clientMessage) {
	if s.brain == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_unavailable", "Brain is not configured")
		return
	}
	changed, err := s.brain.SeenTold(raw.Told)
	if err != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_told_seen_failed", err.Error())
		return
	}
	s.sendJSON(conn, map[string]any{"type": "brain_told_seen", "request_id": raw.RequestID})
	if changed {
		s.broadcastBrainSnapshot()
	}
}

// handleBrainWorkShownSet records the person's correction of a Work's row:
// Name is the field (title, project, kind, with or thing_name), Text its value, empty to
// hand it back. The reply carries how the Work now reads.
func (s *Server) handleBrainWorkShownSet(conn *websocket.Conn, raw clientMessage) {
	if s.brain == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_unavailable", "Brain is not configured")
		return
	}
	item, err := s.brain.SetWorkShown(raw.ID, brain.ShownField(strings.TrimSpace(raw.Name)), raw.Text)
	if err != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_work_shown_set_failed", brainWorkActionMessage(err))
		return
	}
	s.sendJSON(conn, map[string]any{
		"type":       "brain_work_shown_set",
		"request_id": raw.RequestID,
		"work_id":    item.ID,
		"shown":      item.Shown,
	})
}

// handleBrainWorkDetail answers one Work's detail page, current or closed.
func (s *Server) handleBrainWorkDetail(conn *websocket.Conn, raw clientMessage) {
	if s.brain == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_unavailable", "Brain is not configured")
		return
	}
	detail, err := s.brain.WorkDetail(strings.TrimSpace(raw.ID))
	if err != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_work_detail_failed", brainWorkActionMessage(err))
		return
	}
	s.sendJSON(conn, map[string]any{
		"type":       "brain_work_detail",
		"request_id": raw.RequestID,
		"work":       detail,
	})
}

// handleBrainSessionWorks names the Work of each Session the request lists
// (a computer's list of Workers opens each Worker's Work, finished ones too):
// read only, this Brain's Works only. A Session with no Work is left out.
func (s *Server) handleBrainSessionWorks(conn *websocket.Conn, raw clientMessage) {
	if s.brain == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_unavailable", "Brain is not configured")
		return
	}
	type named struct {
		brain.SessionWork
		// RefusedBy names the computer that took back this one's yes with the
		// Session on it.
		RefusedBy string `json:"refused_by,omitempty"`
	}
	works := []named{}
	for _, work := range s.brain.SessionWorks(raw.SessionIDs) {
		works = append(works, named{SessionWork: work, RefusedBy: s.computers.RefusedBy(work.SessionID)})
	}
	s.sendJSON(conn, map[string]any{
		"type":       "brain_session_works",
		"request_id": raw.RequestID,
		"works":      works,
	})
}

// handleBrainWorkAction applies one user action from a Work slip. The reply
// carries the Brain admission outcome so the slip never claims Brain heard an
// answer whose delivery is unknown.
func (s *Server) handleBrainWorkAction(conn *websocket.Conn, raw clientMessage) {
	if s.brain == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_unavailable", "Brain is not configured")
		return
	}
	// A reply names its files by path; only files the upload store holds may
	// reach Brain, which can read whatever the path says.
	files, confineErr := s.uploadStore.ConfineAll(raw.Attachments)
	if confineErr != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "attachment_not_uploaded", confineErr.Error())
		return
	}
	s.glancesSent(files)
	asked, _ := s.workQuestionBefore(raw.ID)
	result, err := s.brain.ActOnWork(brain.WorkUserActionRequest{
		WorkID: strings.TrimSpace(raw.ID), Kind: brain.WorkUserActionKind(strings.TrimSpace(raw.Action)),
		Text: raw.Text, SnoozeUntil: raw.SnoozeUntil, SnoozeFor: time.Duration(raw.SnoozeSeconds) * time.Second,
		RequestID: raw.RequestID, Attachments: files,
	})
	if err != nil && !errors.Is(err, brain.ErrWorkCleanupPending) {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_work_action_failed", brainWorkActionMessage(err))
		return
	}
	s.recordWorkReply(asked, result, s.answeredByConn(conn))
	s.sendJSON(conn, map[string]any{
		"type":       "brain_work_action",
		"request_id": raw.RequestID,
		"work_id":    result.Work.ID,
		"status":     result.Work.Status,
		"event_id":   result.Event.ID,
		"admission":  result.Admission,
	})
	s.broadcastBrainSnapshot()
}

// handleBrainAskAction answers what Brain asked in its reply, or takes it off
// the person's list ("dismiss", which sends Brain nothing).
func (s *Server) handleBrainAskAction(conn *websocket.Conn, raw clientMessage) {
	if s.brain == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_unavailable", "Brain is not configured")
		return
	}
	var ask asks.Ask
	var admission brain.ExternalInputDisposition
	var err error
	switch raw.Action {
	case "answer":
		ask, admission, err = s.brain.AnswerAsk(brain.AskAnswer{ID: raw.ID, Text: raw.Text, RequestID: raw.RequestID})
	case "dismiss":
		ask, err = s.brain.DismissAsk(raw.ID)
	default:
		err = fmt.Errorf("unknown action %q", raw.Action)
	}
	if err != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_ask_action_failed", brainAskActionMessage(ask, err))
		return
	}
	s.sendJSON(conn, map[string]any{"type": "brain_ask_action", "request_id": raw.RequestID, "ask": ask, "admission": admission})
	s.broadcastBrainSnapshot()
}

// handleBrainReact puts the person's emoji on a piece of Brain's chat, or takes
// it back (an empty one).
func (s *Server) handleBrainReact(conn *websocket.Conn, raw clientMessage) {
	if s.brain == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_unavailable", "Brain is not configured")
		return
	}
	at, err := s.brain.React(brain.PersonReaction{On: raw.ReplyTo, WorkID: raw.WorkID, Text: raw.Text, Emoji: raw.Emoji})
	if err != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_react_failed", err.Error())
		return
	}
	answer := map[string]any{"type": "brain_react", "request_id": raw.RequestID}
	if !at.IsZero() {
		answer["at"] = at.UnixMilli()
	}
	s.sendJSON(conn, answer)
}

func brainAskActionMessage(ask asks.Ask, err error) string {
	switch {
	case errors.Is(err, asks.ErrNotFound):
		return "Brain no longer asks this."
	case errors.Is(err, asks.ErrClosed) && ask.Answer != "":
		return "Already settled: " + ask.Answer
	case errors.Is(err, asks.ErrClosed):
		return "This is already settled."
	case errors.Is(err, brain.ErrAskNotAnswered):
		return "Brain did not get your answer. Try again."
	}
	return err.Error()
}

func brainWorkActionMessage(err error) string {
	switch {
	case errors.Is(err, brain.ErrWorkCloseConflict):
		return "Brain is reading this Work right now. Try again in a moment."
	case errors.Is(err, brain.ErrWorkRevisionConflict):
		return "This Work just changed. Look again and retry."
	case errors.Is(err, brain.ErrWorkNotFound):
		return "This Work no longer exists."
	}
	return err.Error()
}

func (s *Server) handleBrainChatNew(conn *websocket.Conn, raw clientMessage) {
	if s.brain == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_unavailable", "Brain is not configured")
		return
	}
	snapshot, err := s.brain.NewChat()
	if err != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "brain_chat_new_failed", err.Error())
		return
	}
	s.replyBrainSnapshot(conn, raw.RequestID, snapshot)
}

// The installed app renders every outage it receives at the foot of Chat.
// During a switch the selected executor can already name the next host.
// Resolve the observed host using the same command family as the watcher,
// or the host's configured executor for an opaque launcher.
func (s *Server) chatHostOutages(snapshot brain.Snapshot) []watcher.ProviderOutage {
	if len(snapshot.ProviderOutages) == 0 || snapshot.HostWorker == nil {
		return nil
	}
	host := s.lookupWorker(snapshot.HostWorker.ID)
	if host == nil {
		return nil
	}
	family := watcher.ProviderFamily(host.Command)
	if family == "" {
		_, provider := s.workerExecutor(host)
		switch provider {
		case work.WorkerProviderAntigravity:
			family = "agy-session"
		default:
			family = provider
		}
	}
	for _, outage := range snapshot.ProviderOutages {
		if family != "" && outage.Provider == family {
			return []watcher.ProviderOutage{outage}
		}
	}
	return nil
}

func (s *Server) brainSnapshotWire(snapshot brain.Snapshot) (map[string]any, error) {
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	if _, ok := payload["host_adapter"]; !ok && snapshot.HostExecutor != nil {
		payload["host_adapter"] = snapshot.HostExecutor
	}
	if _, ok := payload["adapters"]; !ok && snapshot.Executors != nil {
		payload["adapters"] = snapshot.Executors
	}
	payload["work_list"] = brain.NewWorkList(snapshot, time.Now())
	s.enrichBrainSnapshotHostWorkerCapabilities(payload, snapshot)
	return payload, nil
}

// enrichBrainSnapshotHostAgentCapabilities attaches the same flat capabilities
// object as worker_session wire onto brain_snapshot.host_worker. Derivation uses
// the hidden watcher Agent + Model Profiles route table only; missing agent or
// profile owner fail closed to false. The host stays Hidden and is never added
// to worker_session_list.
func (s *Server) enrichBrainSnapshotHostWorkerCapabilities(payload map[string]any, snapshot brain.Snapshot) {
	if payload == nil {
		return
	}
	hostRaw, ok := payload["host_worker"]
	if !ok || hostRaw == nil {
		return
	}
	hostMap, ok := hostRaw.(map[string]any)
	if !ok {
		return
	}
	sessionID := ""
	if snapshot.HostWorker != nil {
		sessionID = strings.TrimSpace(snapshot.HostWorker.ID)
	}
	if sessionID == "" {
		if id, _ := hostMap["id"].(string); strings.TrimSpace(id) != "" {
			sessionID = strings.TrimSpace(id)
		}
	}
	hostMap["capabilities"] = s.hostWorkerWireCapabilities(sessionID)
	if host := s.lookupWorker(sessionID); host != nil {
		// The blocking prompt the app answers through answer_prompt; only a
		// blocked host has one.
		if host.State == classifier.StateBlocked && host.Prompt != nil {
			hostMap["prompt"] = host.Prompt
		}
		executorID, provider := s.workerExecutor(host)
		if executorID != "" {
			hostMap["executor_id"] = executorID
		}
		if provider != "" {
			hostMap["provider"] = provider
		}
	}
	payload["host_worker"] = hostMap
}

func visibleWorkerSessions(workers []*classifier.Worker) []*classifier.Worker {
	if len(workers) == 0 {
		return nil
	}
	out := make([]*classifier.Worker, 0, len(workers))
	for _, worker := range workers {
		if worker == nil || worker.Hidden {
			continue
		}
		out = append(out, worker)
	}
	return out
}

func (s *Server) currentVisibleWorkerSessions() []*classifier.Worker {
	// The owned-VM fixture serves the full handler without a watcher. A chat
	// WebSocket must get an empty session list, not a system-process panic
	// that also breaks the shared native tunnel retries.
	if s == nil || s.watcher == nil {
		return nil
	}
	return visibleWorkerSessions(s.watcher.Workers())
}

func (s *Server) handleWriteWorkItem(conn *websocket.Conn, raw clientMessage) {
	if s.work == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "write_work_item_failed", "work store not configured")
		return
	}

	now := time.Now().UTC()
	project := strings.TrimSpace(raw.Project)
	if project == "" {
		project = "inbox"
	}

	id := strings.TrimSpace(raw.ID)
	if id == "" {
		id = ulid.Make().String()
	}

	path := strings.TrimSpace(raw.Path)
	if path == "" {
		path = filepath.Join(s.work.Root, project, buildWorkFilename(now, raw.Body, id))
	}

	frontmatter := work.Frontmatter{
		ID:      id,
		Created: now,
	}
	if existing, ok := s.work.GetByID(id); ok {
		frontmatter = existing.Frontmatter
	}
	applyFrontmatterOverrides(&frontmatter, raw.Frontmatter)

	var baseMtime time.Time
	if strings.TrimSpace(raw.BaseMtime) != "" {
		parsed, err := time.Parse(time.RFC3339Nano, raw.BaseMtime)
		if err == nil {
			baseMtime = parsed
		}
	}

	written, err := s.work.Write(&work.Item{
		ID:          frontmatter.ID,
		Path:        path,
		Project:     project,
		Body:        raw.Body,
		Frontmatter: frontmatter,
	}, baseMtime)
	if err != nil {
		if errors.Is(err, work.ErrConflict) {
			current, _ := s.work.GetByID(id)
			s.sendJSON(conn, map[string]any{
				"type":       "error",
				"request_id": raw.RequestID,
				"code":       "conflict",
				"message":    "work item changed on disk",
				"current":    current,
			})
			return
		}
		s.sendErrorWithRequestID(conn, raw.RequestID, "write_work_item_failed", err.Error())
		return
	}

	s.sendJSON(conn, map[string]any{
		"type":       "work_item_written",
		"request_id": raw.RequestID,
		"work_item":  written,
	})
}

func (s *Server) handleDeleteWorkItem(conn *websocket.Conn, raw clientMessage) {
	if s.work == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "delete_work_item_failed", "work store not configured")
		return
	}
	if err := s.work.Delete(strings.TrimSpace(raw.ID)); err != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "delete_work_item_failed", err.Error())
		return
	}
	s.sendJSON(conn, map[string]any{
		"type":       "work_item_deleted_ack",
		"request_id": raw.RequestID,
		"id":         strings.TrimSpace(raw.ID),
	})
}

func (s *Server) sendJSON(conn *websocket.Conn, v any) {
	s.sendJSONQueued(conn, v, false)
}

// sendJSONWhenRoom is for a stream owned by this one client (terminal output):
// it waits for the client's queue to drain instead of dropping the client, so
// the stream slows to the client's pace.
func (s *Server) sendJSONWhenRoom(conn *websocket.Conn, v any) {
	s.sendJSONQueued(conn, v, true)
}

func (s *Server) sendJSONQueued(conn *websocket.Conn, v any, waitForRoom bool) {
	data, err := json.Marshal(v)
	if err != nil {
		wsLogger.Error("could not encode a message for the client", applog.Err(err))
		return
	}
	if err := s.queueMessage(conn, websocket.TextMessage, data, waitForRoom); err != nil {
		// A closed outbox is the normal end of a client; failLocked already
		// logged any abnormal drop with its remote address.
		if errors.Is(err, errOutboxClosed) {
			wsLogger.Debug("send to closed client", applog.Err(err), slog.String("addr", conn.RemoteAddr().String()))
			return
		}
		wsLogger.Warn("send to client failed", applog.Err(err), slog.String("addr", conn.RemoteAddr().String()))
	}
}

func (s *Server) sendErrorWithRequestID(conn *websocket.Conn, requestID, code, message string) {
	s.sendJSON(conn, errorMessage(requestID, code, message))
}

func errorMessage(requestID, code, message string) map[string]any {
	return map[string]any{
		"type":       "error",
		"request_id": requestID,
		"code":       code,
		"message":    message,
	}
}

func (s *Server) broadcastEvents(ctx context.Context) {
	calendarSub := s.calendarSub
	triggerSub := s.triggerSub
	brainWorkSub := s.brainWorkSub
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-s.watcher.Events():
			s.handleWatcherEvent(ev)
		case ie, ok := <-s.workSub:
			if !ok {
				s.workSub = nil
				continue
			}
			s.handleWorkEvent(ie)
		case event, ok := <-calendarSub:
			if !ok {
				calendarSub = nil
				continue
			}
			s.handleCalendarEvent(event)
		case item, ok := <-triggerSub:
			if !ok {
				triggerSub = nil
				continue
			}
			s.handleTriggerEvent(item)
		case change, ok := <-brainWorkSub:
			if !ok {
				brainWorkSub = nil
				continue
			}
			s.calendarWorkChanged(change.WorkID)
			// The changes already waiting are one snapshot, not one each: a Work
			// created or a Worker's report writes several at once, and after a
			// stall the channel holds up to 32. Each was a full brain_snapshot
			// (135 KB on the owner's Brain, 12-18) to every app, which remade
			// Brain for every one (31 in 65 ms after a stalled push, 12-18).
			drainWorkChanges(&brainWorkSub, s.calendarWorkChanged)
			if err := s.brain.ReconcileWorkChange(); err != nil {
				s.logChanges.Err(logger, slog.LevelWarn, "work change reconcile", "Brain durable Work change reconciliation failed", err)
			} else if s.logChanges.Cleared("work change reconcile") {
				logger.Info("Brain durable Work change reconciliation recovered")
			}
			s.broadcastBrainSnapshot()
		}
	}
}

// drainWorkChanges takes the Work changes already waiting on sub, each to
// changed. A sub found closed is set to nil.
func drainWorkChanges(sub *<-chan brain.WorkChange, changed func(workID string)) {
	for {
		select {
		case change, ok := <-*sub:
			if !ok {
				*sub = nil
				return
			}
			changed(change.WorkID)
		default:
			return
		}
	}
}

// ProviderAvailabilityChanged runs when an agent family's provider became
// unavailable or answers again: Brain's lane delivers what it held, and every
// client gets the snapshot whose provider_outages shows or clears the line in
// Brain's Chat.
func (s *Server) ProviderAvailabilityChanged() {
	if s.brain == nil {
		return
	}
	s.brain.ProviderAvailabilityChanged()
	s.broadcastBrainSnapshot()
}

func (s *Server) broadcastBrainSnapshot() {
	if s.brain == nil {
		return
	}
	snapshot, err := s.brain.Snapshot()
	if err != nil {
		s.logChanges.Err(logger, slog.LevelWarn, "snapshot broadcast", "Brain snapshot broadcast failed", err)
		return
	}
	if s.logChanges.Cleared("snapshot broadcast") {
		logger.Info("Brain snapshot broadcast recovered")
	}
	s.emitBrainSnapshotBroadcast(snapshot)
}

// broadcastBrainHostCapabilityRefresh projects brain_snapshot for Hidden-host
// discovery/removal without ensureHostAgent. Continuity (create/resume/rebind)
// is owned by startup, Host-removal recovery, and NewChat, not projection.
func (s *Server) broadcastBrainHostCapabilityRefresh() {
	if s.brain == nil {
		return
	}
	snapshot, err := s.brain.ProjectionSnapshot()
	if err != nil {
		s.logChanges.Err(logger, slog.LevelWarn, "host capability refresh", "Brain Host capability refresh failed", err)
		return
	}
	if s.logChanges.Cleared("host capability refresh") {
		logger.Info("Brain Host capability refresh recovered")
	}
	s.emitBrainSnapshotBroadcast(snapshot)
}

func (s *Server) emitBrainSnapshotBroadcast(snapshot brain.Snapshot) {
	s.observeLive(snapshot) // live state
	s.liveRuntime().listMoved(snapshot, time.Now())
	payload, err := s.brainSnapshotWire(snapshot)
	if err != nil {
		s.logChanges.Err(logger, slog.LevelWarn, "snapshot projection", "Brain snapshot projection failed", err)
		return
	}
	if s.logChanges.Cleared("snapshot projection") {
		logger.Info("Brain snapshot projection recovered")
	}
	message := map[string]any{
		"type":  "brain_snapshot",
		"brain": payload,
	}
	if s.brainSnapshotBroadcastHook != nil {
		s.brainSnapshotBroadcastHook(message)
	}
	if len(snapshot.ProviderOutages) == 0 {
		s.broadcastJSON(message)
		return
	}
	full, err := json.Marshal(message)
	if err != nil {
		return
	}
	appPayload := maps.Clone(payload)
	if outages := s.chatHostOutages(snapshot); len(outages) > 0 {
		appPayload["provider_outages"] = outages
	} else {
		delete(appPayload, "provider_outages")
	}
	app, err := json.Marshal(map[string]any{"type": "brain_snapshot", "brain": appPayload})
	if err == nil {
		s.broadcastAppVariant(full, app)
	}
}

// calendarWorkChanged re-sends the item of a Calendar occurrence's Work that
// changed when one of its runs says it needs the person: that row reads it only
// while the Work is open, so closing the Work turns it Done on every client.
func (s *Server) calendarWorkChanged(workID string) {
	if item, ok := s.calendarItemForWorkChange(workID); ok {
		s.broadcastJSON(map[string]any{"type": "calendar_item_changed", "calendar_item": item})
	}
}

// calendarItemForWorkChange is the item (as clients read it) a Work change
// re-sends, when the Work is a Calendar occurrence's and one run of its item
// says it needs the person.
func (s *Server) calendarItemForWorkChange(workID string) (calendar.Item, bool) {
	if s.calendar == nil || s.brain == nil {
		return calendar.Item{}, false
	}
	itemID, ok := s.brain.CalendarItemOfWork(workID)
	if !ok {
		return calendar.Item{}, false
	}
	item, err := s.calendar.Get(itemID)
	if err != nil || !calendar.HasNeedsYouRun(item) {
		return calendar.Item{}, false
	}
	return s.calendarForClients(item), true
}

func (s *Server) handleCalendarEvent(event calendar.Event) {
	s.broadcastJSON(map[string]any{"type": "calendar_item_changed", "calendar_item": s.calendarForClients(event.Item)})
	if s.brain != nil {
		if _, err := s.brain.RouteCalendarEvent(event); err != nil {
			diag.Report("calendar.work_routing", diag.SeverityWarn, "", fmt.Sprintf("item %s: %v", event.Item.ID, err))
		}
	}
	if event.ScheduledResult == nil || s.pusher == nil {
		return
	}
	result, pusher := *event.ScheduledResult, s.pusher
	s.sendPush(func() error {
		return pusher.NotifyScheduledResult(result.Title, string(result.Status), result.ThreadID, result.ID, result.NotificationText)
	}, func(err error) { logPushFailure("scheduled-result", "result="+result.ID, err) })
}

func (s *Server) handleWorkEvent(ev work.Event) {
	switch ev.Type {
	case work.EventChanged:
		if !work.IsCalendarWorkItem(ev.Item) {
			return
		}
		s.broadcastJSON(map[string]any{
			"type":      "work_item_changed",
			"path":      ev.Path,
			"id":        ev.ID,
			"work_item": ev.Item,
		})
	case work.EventDeleted:
		s.broadcastJSON(map[string]any{
			"type": "work_item_deleted",
			"path": ev.Path,
			"id":   ev.ID,
		})
	}
}

// signalSystemStartupOutcome decides whether the startup pass is finished. A
// failure is retried on the next tick unless nothing but refused cleanups of
// Sessions Mewla does not own remains: those never change by retrying.
func signalSystemStartupOutcome(complete bool, err error) (done, refused bool) {
	if err == nil {
		return complete, false
	}
	if complete && brain.OnlyCleanupRefusals(err) {
		return true, true
	}
	return false, false
}

// runBrainSessionReconcile lets Brain settle Sessions whose owner is missing,
// whose delegation lease expired or whose Event delivery was interrupted.
// Leases expire with time, so this keeps a timer; it broadcasts nothing.
func (s *Server) runBrainSessionReconcile(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if s.brain == nil || s.watcher == nil || !s.watcher.SnapshotReady() {
				continue
			}
			allWorkerSessions := s.watcher.Workers()
			if !s.signalSystemStartupComplete {
				complete, err := s.brain.ReconcileSignalSystemStartup(allWorkerSessions, 64)
				done, refused := signalSystemStartupOutcome(complete, err)
				switch {
				case refused:
					// Every Session left is one Mewla does not own. Retrying
					// every tick would only repeat the same refusal (and its
					// ownership probes) forever, so report it once and stop.
					logger.Info("Brain signal-system startup reconciliation finished, left alone", applog.Err(err))
				case err != nil:
					// A failure that lists the same Sessions every tick is one
					// line until it changes.
					s.logChanges.Err(logger, slog.LevelWarn, "startup reconcile", "Brain signal-system startup reconciliation failed", err)
				case done:
					if s.logChanges.Cleared("startup reconcile") {
						logger.Info("Brain signal-system startup reconciliation recovered")
					}
					logger.Info("Brain signal-system startup reconciliation complete")
				}
				if refused || done {
					s.logChanges.Cleared("startup reconcile")
				}
				s.signalSystemStartupComplete = done
			}
			s.brain.ReconcileDelegatedSessions(allWorkerSessions)
			s.reclaimFinishedCalendarSessions()
		}
	}
}

// calendarReclaimWindow bounds how far back finished scheduled-action runs
// are looked at for a Session left alive.
const calendarReclaimWindow = 7 * 24 * time.Hour

// reclaimFinishedCalendarSessions removes the Worker Session of each finished
// scheduled-action run once it sits idle at its prompt: the run's result is in
// and nothing else uses that Session. A Session still at work is looked at
// again on the next tick.
func (s *Server) reclaimFinishedCalendarSessions() {
	if s.calendar == nil || s.watcher == nil || s.brain == nil {
		return
	}
	for _, sessionID := range s.calendar.FinishedRunSessions(time.Now().Add(-calendarReclaimWindow)) {
		if s.watcher.GetWorker(sessionID) == nil {
			s.logChanges.Cleared("calendar reclaim " + sessionID)
			continue
		}
		reclaimed, err := s.brain.ReclaimFinishedRunSession(sessionID)
		scope := "calendar reclaim " + sessionID
		switch {
		case err != nil:
			// Tried again every tick: one line until the failure changes.
			s.logChanges.Err(logger, slog.LevelWarn, scope, "could not reclaim finished scheduled-action Session", err, applog.Session(sessionID))
		case reclaimed:
			s.logChanges.Cleared(scope)
			logger.Info("reclaimed finished scheduled-action Session", applog.Session(sessionID))
		default:
			if s.logChanges.Cleared(scope) {
				logger.Info("finished scheduled-action Session no longer fails to reclaim", applog.Session(sessionID))
			}
		}
	}
}

func (s *Server) handleWatcherEvent(ev watcher.SessionEvent) {
	if ev.Type == "worker_state_change" || ev.Type == "worker_removed" {
		// A launched Calendar action ends when its Worker does, even if its
		// Work file never changes.
		s.calendarScheduler.WorkerChanged()
	}
	if ev.Worker != nil && ev.Worker.Hidden {
		// A Session that was listed and has become hidden leaves the list now,
		// not at the next reconcile.
		s.workerFeed.retire(ev.Worker.ID, s.broadcastFeed)
		if s.brain != nil {
			if _, err := s.brain.ObserveHostSessionEvent(ev); err != nil {
				logger.Warn("Brain Host event dispatch failed", applog.Err(err))
			}
			// Hidden hosts stay off worker_session_list. Refresh brain_snapshot
			// only when the current Host appears or disappears so capabilities
			// converge after reconnect discovery, or when it becomes blocked,
			// stops being blocked or moves to another prompt so the Brain chat
			// can show it — never on output/turn noise,
			// without launching a provider from projection. Current-Host removal
			// separately wakes the continuity lifecycle owner.
			if s.shouldBroadcastHiddenHostBrainSnapshot(ev) {
				s.noteHostBlockSignature(ev)
				s.broadcastBrainHostCapabilityRefresh()
				if ev.Type == "worker_removed" {
					// Recovery can wait for provider readiness. Wake its lifecycle
					// owner without blocking consumption of watcher events.
					select {
					case s.brainHostRecovery <- struct{}{}:
					default:
					}
				}
			}
		}
		return
	}

	switch ev.Type {
	case "worker_discovered", "worker_state_change", "worker_metadata_change", "worker_removed":
		// A Session that starts or stops running or asking changes the live state.
		defer s.observeLiveSessions()
	}
	switch ev.Type {
	case "worker_discovered":
		if ev.Worker != nil {
			s.publishWorkerSession("worker_session_created", ev.Worker)
		}
	case "worker_output":
		if ev.Worker != nil {
			s.publishWorkerSessionOutput(ev.Worker)
		}
	case "worker_state_change":
		if ev.Worker != nil {
			s.publishWorkerSessionChange(ev.Worker)
		}
		s.observePromptLifecycle(ev)
		s.maybeNotifyForSessionEvent(ev)
		s.routeSessionEventToBrain(ev)
	case "worker_metadata_change":
		if ev.Worker != nil {
			s.publishWorkerSessionChange(ev.Worker)
		}
		s.observePromptLifecycle(ev)
		s.routeSessionEventToBrain(ev)
	case "worker_removed":
		s.observePromptLifecycle(ev)
		if ev.Worker != nil {
			s.publishWorkerSession("worker_session_archived", ev.Worker)
		}
		s.maybeNotifyForSessionEvent(ev)
		s.routeSessionEventToBrain(ev)
	}
}

// shouldBroadcastHiddenHostBrainSnapshot admits only current-Host discovery and
// removal for capability projection. Those refreshes must not call
// ensureHostAgent. Output chunks, turn state, and unrelated Hidden agents never
// churn brain_snapshot.
func (s *Server) shouldBroadcastHiddenHostBrainSnapshot(ev watcher.SessionEvent) bool {
	if s == nil || s.brain == nil || ev.Worker == nil || !ev.Worker.Hidden {
		return false
	}
	switch ev.Type {
	case "worker_discovered", "worker_removed":
	default:
		return s.hostBlockChanged(ev)
	}
	hostID := s.brain.CurrentHostSessionID()
	if hostID == "" {
		return false
	}
	return hostID == strings.TrimSpace(ev.Worker.ID)
}

// hostBlockSignature names what a phone can act on for the Brain host: it is
// empty unless the host is blocked, and then carries the prompt it is blocked on.
func hostBlockSignature(worker *classifier.Worker) string {
	if worker == nil || worker.State != classifier.StateBlocked {
		return ""
	}
	if worker.Prompt == nil {
		return "blocked"
	}
	// The whole shape: a question completed from the transcript after it was
	// first read, or asked again, is news for the Brain chat.
	return "blocked|" + worker.Prompt.Shape()
}

// noteHostBlockSignature records what the brain_snapshot about to be sent
// carries for the host.
func (s *Server) noteHostBlockSignature(ev watcher.SessionEvent) {
	if ev.Type == "worker_removed" {
		s.hostBlockSignature = ""
		return
	}
	s.hostBlockSignature = hostBlockSignature(ev.Worker)
}

// hostBlockChanged reports whether the current host became blocked, stopped
// being blocked, or moved to another prompt since the last brain_snapshot. The
// Brain chat answers the host's prompts, so it needs these changes as they
// happen; hidden hosts are not on worker_session_list.
func (s *Server) hostBlockChanged(ev watcher.SessionEvent) bool {
	if s == nil || s.brain == nil || ev.Worker == nil || !ev.Worker.Hidden {
		return false
	}
	switch ev.Type {
	case "worker_state_change", "worker_metadata_change":
	default:
		return false
	}
	hostID := s.brain.CurrentHostSessionID()
	if hostID == "" || hostID != strings.TrimSpace(ev.Worker.ID) {
		return false
	}
	return hostBlockSignature(ev.Worker) != s.hostBlockSignature
}

func (s *Server) routeSessionEventToBrain(ev watcher.SessionEvent) {
	if s.brain == nil {
		return
	}
	woke, err := s.brain.RouteSessionEvent(ev)
	if err != nil {
		logger.Warn("Brain Work event routing failed", applog.Err(err), applog.Session(ev.WorkerID))
		return
	}
	if woke {
		logger.Debug("Brain Work event dispatched", applog.Session(ev.WorkerID))
	}
}

// logPushFailure reports a push that could not be delivered. No registered
// device is the normal state until a phone enables notifications, so it only
// appears with MEWLA_LOG_VERBOSE.
func logPushFailure(kind, target string, err error) {
	if errors.Is(err, push.ErrNoRegistration) {
		pushLogger.Debug("push skipped", applog.Err(err), slog.String("kind", kind), slog.String("target", target))
		return
	}
	if errors.Is(err, push.ErrCredentials) {
		// The push client already logged this once for the device.
		pushLogger.Debug("push failed", applog.Err(err), slog.String("kind", kind), slog.String("target", target))
		return
	}
	pushLogger.Warn("push failed", applog.Err(err), slog.String("kind", kind), slog.String("target", target))
}

func (s *Server) maybeNotifyForSessionEvent(ev watcher.SessionEvent) {
	if s.pusher == nil || ev.Worker == nil || ev.Worker.Hidden || !ev.Worker.Delegated {
		return
	}
	if ev.Type == "worker_removed" {
		s.noteWorkerMoved(ev.WorkerID, "")
		return
	}
	if ev.Type == "worker_state_change" && ev.OldState != ev.NewState && ev.NewState != string(classifier.StateBlocked) {
		s.noteWorkerMoved(ev.WorkerID, ev.NewState)
	}
	// Push notifications are an actionable lifecycle projection, not a raw
	// classifier surface. Markerless delegated Sessions (empty TurnID) and
	// stale event projections from a superseded turn must never notify done,
	// failed, or blocked. The canonical Turn Ledger is the only owner.
	if s.brain == nil || strings.TrimSpace(ev.TurnID) == "" {
		s.noteSuppressedNotification(ev, "no_turn_marker")
		return
	}
	current, found, err := s.brain.Turn(ev.WorkerID)
	if err != nil || !found || current.TurnID != strings.TrimSpace(ev.TurnID) {
		return
	}
	if ev.Type != "worker_state_change" || ev.OldState == ev.NewState {
		return
	}
	kind, ok := workerNotificationKind(ev.NewState)
	if !ok {
		return
	}
	// Blocked on its own report, the Worker asks Brain, not the owner: Brain
	// decides, and reaches the owner only with its Work's question.
	if kind == push.KindWorkerBlocked && !asksOwner(ev.Worker, len(s.pendingApprovals(ev.WorkerID))) {
		s.noteSuppressedNotification(ev, "brain_decides")
		return
	}
	if kind == push.KindWorkerBlocked && s.holdForBrain(ev) {
		s.noteSuppressedNotification(ev, reasonBrainFirst)
		return
	}
	if s.hasActiveViewer(ev.WorkerID) {
		s.noteSuppressedNotification(ev, "person_viewing_session")
		return
	}
	// A done push is a nicety: skip it while the app is open in front of the
	// person, and send only the first one a Work earns in a run. blocked and
	// failed need the person, so they go out, but once per question: the same
	// prompt flickering, re-rendering or surviving a restart is not a new one.
	if reason := s.doneSuppression(ev, kind); reason != "" {
		s.noteSuppressedNotification(ev, reason)
		return
	}
	if reason, first := s.workerPushSuppression(ev, kind); reason != "" {
		if first {
			s.noteSuppressedNotification(ev, reason)
		}
		return
	}
	// Sent off the event loop: what the notification is about (the Work's and
	// Brain's update) goes on to every app now, not after Expo answers.
	pusher, notice, workerID := s.pusher, s.workerNotice(ev), ev.WorkerID
	s.sendPush(func() error { return pusher.NotifyWorker(kind, notice) }, func(err error) {
		logPushFailure(strings.ReplaceAll(kind, "_", "-"), "worker="+workerID, err)
		if errors.Is(err, push.ErrNoRegistration) || errors.Is(err, errPushBacklog) {
			// Nobody was told: a phone that registers while the question is
			// still open must still hear it.
			s.forgetWorkerPush(workerID)
		}
	})
}

func (s *Server) broadcast(data []byte) {
	s.broadcastAppVariant(data, nil)
}

func (s *Server) broadcastAppVariant(data, app []byte) {
	s.mu.Lock()
	conns := maps.Clone(s.clients)
	s.mu.Unlock()

	for conn, client := range conns {
		message := data
		if app != nil && client != nil && client.mewlaApp {
			message = app
		}
		if err := s.queueMessage(conn, websocket.TextMessage, message, false); err != nil {
			s.mu.Lock()
			work := s.removeClientLocked(conn)
			s.mu.Unlock()
			s.completeClientDetach(work)
		}
	}
}

func (s *Server) broadcastJSON(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.broadcast(data)
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	s.handleUploadWithLimits(w, r, productionUploadLimits())
}

func (s *Server) handleUploadWithLimits(w http.ResponseWriter, r *http.Request, limits uploadLimits) {
	if _, ok := s.authenticateRequest(w, r, "mewla-upload"); !ok {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	originalName, err := decodeUploadNameHeader(r.Header.Values(uploadNameHeader))
	if err != nil {
		logUploadRejected(r, "", http.StatusBadRequest, err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(r.Header.Get("Content-Type")) == "" {
		logUploadRejected(r, originalName, http.StatusBadRequest, errors.New("missing Content-Type"))
		http.Error(w, "Content-Type header is required", http.StatusBadRequest)
		return
	}
	if r.ContentLength > limits.fileBytes {
		logUploadRejected(r, originalName, http.StatusRequestEntityTooLarge, fmt.Errorf("declared size exceeds %d byte limit", limits.fileBytes))
		writeUploadTooLarge(w, limits)
		return
	}
	if s.uploadDir == "" {
		logUploadRejected(r, originalName, http.StatusServiceUnavailable, errors.New("upload storage unavailable"))
		http.Error(w, "upload storage unavailable", http.StatusServiceUnavailable)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, limits.fileBytes)
	started := time.Now()
	logger.Debug("upload start", slog.String("addr", r.RemoteAddr), slog.Int64("content_length", r.ContentLength),
		slog.String("transport", r.Header.Get("X-Mewla-Upload-Transport")), slog.String("user_agent", r.UserAgent()), slog.String("name", originalName))
	file, err := s.uploadStore.Save(r.Context(), r.Body, attachment.File{
		Name: originalName, ContentType: r.Header.Get("Content-Type"), Size: r.ContentLength,
	}, attachment.Limits{FileBytes: limits.fileBytes, StoreBytes: limits.storeBytes, Retention: limits.retention})
	if err != nil {
		status := &uploadStatusWriter{ResponseWriter: w}
		w := http.ResponseWriter(status)
		defer func() {
			logUploadRejected(r, originalName, status.code, fmt.Errorf("save after %dms: %w", time.Since(started).Milliseconds(), err))
		}()
		switch {
		case errors.Is(err, attachment.ErrCapacity):
			http.Error(w, err.Error(), http.StatusInsufficientStorage)
		case errors.Is(err, attachment.ErrTooLarge):
			writeUploadTooLarge(w, limits)
		default:
			var pathErr *os.PathError
			if errors.As(err, &pathErr) {
				http.Error(w, "upload storage unavailable", http.StatusInternalServerError)
				return
			}
			writeUploadReadError(w, err, limits)
		}
		return
	}
	duration := time.Since(started)
	rateMiB := 0.0
	if duration > 0 {
		rateMiB = float64(file.Size) / (1024 * 1024) / duration.Seconds()
	}
	logger.Debug("upload complete", slog.String("addr", r.RemoteAddr), slog.Int64("bytes", int64(file.Size)), slog.Duration("took", duration),
		slog.String("rate_mib_s", fmt.Sprintf("%.2f", rateMiB)), slog.String("transport", r.Header.Get("X-Mewla-Upload-Transport")))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"path": file.Path, "name": originalName})
}

// AttachmentStore is shared with verified channel adapters. Network handlers
// still authenticate before accessing it; it exposes no unauthenticated route.
func (s *Server) AttachmentStore() *attachment.Store { return s.uploadStore }

func cleanupUploadStore(dir string, now time.Time, limits uploadLimits) (int64, error) {
	return attachment.Inspect(dir, now, attachment.Limits{FileBytes: limits.fileBytes, StoreBytes: limits.storeBytes, Retention: limits.retention}, true)
}

func safeUploadExtension(name string) string { return attachment.SafeExtension(name) }

func decodeUploadNameHeader(values []string) (string, error) {
	if len(values) == 0 {
		return "", errors.New("upload filename header is required")
	}
	if len(values) != 1 {
		return "", errors.New("upload filename header must appear once")
	}
	encoded := values[0]
	if len(encoded) > maxUploadNameHeaderBytes {
		return "", errors.New("upload filename header is too long")
	}
	for index := range encoded {
		if encoded[index] < 0x21 || encoded[index] > 0x7e {
			return "", errors.New("upload filename header is invalid")
		}
	}
	decoded, err := url.PathUnescape(encoded)
	if err != nil || !utf8.ValidString(decoded) {
		return "", errors.New("upload filename header is invalid")
	}
	if len(decoded) > maxUploadNameBytes {
		return "", errors.New("upload filename header is too long")
	}
	if strings.TrimSpace(decoded) == "" {
		return "", errors.New("upload filename header is invalid")
	}
	for _, char := range decoded {
		if unicode.IsControl(char) {
			return "", errors.New("upload filename header is invalid")
		}
	}
	return decoded, nil
}

// uploadStatusWriter remembers the status a failed upload was answered with.
type uploadStatusWriter struct {
	http.ResponseWriter
	code int
}

func (w *uploadStatusWriter) WriteHeader(code int) {
	w.code = code
	w.ResponseWriter.WriteHeader(code)
}

// logUploadRejected records one failed upload with the status it was sent.
func logUploadRejected(r *http.Request, name string, status int, err error) {
	diag.Report("server.upload", diag.SeverityWarn, "", fmt.Sprintf("remote=%q name=%q content_length=%d transport=%q status=%d: %v",
		r.RemoteAddr, name, r.ContentLength, r.Header.Get("X-Mewla-Upload-Transport"), status, err))
}

func writeUploadReadError(w http.ResponseWriter, err error, limits uploadLimits) {
	var maxBytesError *http.MaxBytesError
	if errors.As(err, &maxBytesError) {
		writeUploadTooLarge(w, limits)
		return
	}
	http.Error(w, err.Error(), http.StatusBadRequest)
}

func writeUploadTooLarge(w http.ResponseWriter, limits uploadLimits) {
	http.Error(w, fmt.Sprintf("upload exceeds the %s file limit", formatUploadBytes(limits.fileBytes)), http.StatusRequestEntityTooLarge)
}

func formatUploadBytes(size int64) string {
	for _, unit := range []struct {
		bytes int64
		name  string
	}{
		{bytes: 1 << 30, name: "GiB"},
		{bytes: 1 << 20, name: "MiB"},
		{bytes: 1 << 10, name: "KiB"},
	} {
		if size >= unit.bytes && size%unit.bytes == 0 {
			return fmt.Sprintf("%d %s", size/unit.bytes, unit.name)
		}
	}
	return fmt.Sprintf("%d bytes", size)
}

func (s *Server) authenticateRequest(w http.ResponseWriter, r *http.Request, purpose string) (*auth.TrustedDevice, bool) {
	device, err := s.auth.VerifyAuthorization(authorizationFromRequest(r), purpose, 5*time.Minute, s.requestBinding(r))
	if err != nil {
		s.logRefusedRequest(r, purpose, err)
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return nil, false
	}
	auth.NotifyAuthenticated(r.Context())
	s.auditSignedRequest(r, device, purpose)
	return device, true
}

// requestBinding says whether a v2 device header's binding is the way this
// request came (security review 11-23, PR B item 6): a host in the middle that
// the app was made to talk to cannot hand the app's signature on to this
// computer, since it names that host.
//   - "pin:<pin>": made inside TLS pinned to this computer's transport key; it
//     must be this computer's pin, over TLS.
//   - "host:<name>" over TLS this daemon terminated (Mewla Relay, the hosted
//     address): the SNI must name it, so whoever forwards through the relay,
//     which routes by SNI, cannot reach this computer with it.
//   - "host:<name>" over plain HTTP: the request's Host, and nothing else.
//     X-Forwarded-Host is a client's word even through a proxy on this
//     computer (Cloudflare Tunnel and tailscale serve pass one a client sent),
//     so trusting it from loopback let any host relay through them (security
//     review 11-23, round 2 F1). A tunnel that keeps the public Host routes by
//     it, so a host in the middle cannot reach this computer through it with
//     its own name. A Host that is an address (a proxy's upstream, a LAN IP,
//     localhost) says nothing of the name the app used and is accepted from
//     any peer: whoever reaches a plain listener sets its Host anyway, so
//     refusing would stop no relay, only the proxies that rewrite Host.
//     Binding holds only where every path to this daemon is TLS it terminates,
//     or a tunnel that keeps the public Host.
func (s *Server) requestBinding(r *http.Request) auth.BindingCheck {
	return func(binding string) bool {
		if pin, ok := strings.CutPrefix(binding, "pin:"); ok {
			return r.TLS != nil && s.transportPin != "" && pin == s.transportPin
		}
		host, ok := strings.CutPrefix(binding, "host:")
		if !ok {
			return false
		}
		if r.TLS != nil && r.TLS.ServerName != "" {
			return bindingHostname(r.TLS.ServerName) == host
		}
		seen := bindingHostname(r.Host)
		if seen == host {
			return true
		}
		return r.TLS == nil && (seen == "localhost" || net.ParseIP(seen) != nil)
	}
}

// bindingHostname is a Host (or SNI) as a binding names it: lowercase, no
// port, no IPv6 brackets, no trailing dot (client/core deviceAuthContract.ts
// bindingHost, line for line).
func bindingHostname(hostport string) string {
	host := strings.ToLower(strings.TrimSpace(hostport))
	if split, _, err := net.SplitHostPort(host); err == nil {
		host = split
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	return strings.TrimSuffix(host, ".")
}

// authSubprotocolPrefix starts the one WebSocket subprotocol a browser offers
// to carry its device authorization: the browser WebSocket API cannot set an
// Authorization header, and a credential in the URL lands in proxy and tunnel
// logs. The rest of the protocol name is the base64url of the same header
// value, so every signature, purpose and replay check is unchanged.
const authSubprotocolPrefix = "mewla.auth."

func authorizationFromRequest(r *http.Request) string {
	if value := strings.TrimSpace(r.Header.Get("Authorization")); value != "" {
		return value
	}
	if !websocket.IsWebSocketUpgrade(r) {
		return ""
	}
	for _, protocol := range websocket.Subprotocols(r) {
		encoded, ok := strings.CutPrefix(protocol, authSubprotocolPrefix)
		if !ok || encoded == "" {
			continue
		}
		decoded, err := base64.RawURLEncoding.DecodeString(encoded)
		if err != nil {
			return ""
		}
		return string(decoded)
	}
	return ""
}

// websocketAuthResponseHeader selects the authorization subprotocol the
// browser offered; a browser fails the connection if the server selects none
// of the protocols it asked for. Requests that sent a header get no header.
func websocketAuthResponseHeader(r *http.Request) http.Header {
	if strings.TrimSpace(r.Header.Get("Authorization")) != "" {
		return nil
	}
	for _, protocol := range websocket.Subprotocols(r) {
		if strings.HasPrefix(protocol, authSubprotocolPrefix) {
			return http.Header{"Sec-Websocket-Protocol": {protocol}}
		}
	}
	return nil
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if isAllowedCORSOrigin(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Add("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, POST, DELETE, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isAllowedCORSOrigin(origin string) bool {
	if origin == "" {
		return false
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	host := parsed.Hostname()
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// handleHealth answers a liveness probe. With ?challenge=<16 bytes hex> the
// response is signed over that challenge, which proves the answerer holds the
// daemon key now; the plain response is a recorded-able identity hint only.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	payload := map[string]any{
		"status":            "ok",
		"daemon_id":         s.auth.DaemonID(),
		"daemon_public_key": s.auth.PublicKeyHex(),
		"version":           s.version,
		// This daemon signs the app's challenges (/pair, /auth-check, the
		// socket's first frame): an app holding it to proofs tells an older
		// Mewla, which says nothing here, by name.
		"connect_proof": true,
	}
	challenge, challenged := r.URL.Query()["challenge"]
	if !challenged {
		s.writeJSONWithAssertion(w, http.StatusOK, "mewla-health", payload)
		return
	}
	if len(challenge) != 1 {
		http.Error(w, "challenge must be given once", http.StatusBadRequest)
		return
	}
	assertion, err := s.auth.CreateChallengeAssertion(challenge[0])
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeSignedJSON(w, http.StatusOK, string(auth.HealthChallengePurpose), assertion, payload)
}

func (s *Server) writeJSONWithAssertion(w http.ResponseWriter, status int, purpose string, payload map[string]any) {
	assertion, err := s.auth.CreateServerAssertion(purpose)
	if err != nil {
		http.Error(w, "failed to sign daemon response", http.StatusInternalServerError)
		return
	}

	writeSignedJSON(w, status, purpose, assertion, payload)
}

func writeSignedJSON(w http.ResponseWriter, status int, purpose string, assertion auth.ServerAssertion, payload map[string]any) {
	payload["assertion_purpose"] = purpose
	payload["assertion_timestamp"] = assertion.Timestamp
	payload["assertion_nonce"] = assertion.NonceHex
	payload["assertion_signature"] = assertion.SignatureHex

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func clientID(conn *websocket.Conn) string {
	return fmt.Sprintf("%p", conn)
}

func applyFrontmatterOverrides(fm *work.Frontmatter, raw map[string]interface{}) {
	if fm == nil || raw == nil {
		return
	}

	extra := make(map[string]interface{}, len(fm.Extra))
	for key, value := range fm.Extra {
		extra[key] = value
	}
	if value, ok := raw["extra"]; ok {
		extra = map[string]interface{}{}
		if nested, ok := value.(map[string]interface{}); ok {
			for nestedKey, nestedValue := range nested {
				extra[nestedKey] = nestedValue
			}
		}
	}
	for key, value := range raw {
		if key == "extra" {
			continue
		}
		switch key {
		case "id":
			if s, ok := value.(string); ok && strings.TrimSpace(s) != "" {
				fm.ID = strings.TrimSpace(s)
			}
		case "kind":
			if s, ok := value.(string); ok {
				fm.Kind = strings.TrimSpace(s)
			}
		case "created":
			if parsed, ok := parseRFC3339Value(value); ok {
				fm.Created = parsed
			}
		case "done":
			if parsed, ok := parseRFC3339Value(value); ok {
				fm.Done = &parsed
			} else {
				fm.Done = nil
			}
		case "started":
			if parsed, ok := parseRFC3339Value(value); ok {
				fm.Started = &parsed
			} else {
				fm.Started = nil
			}
		case "status":
			if s, ok := value.(string); ok {
				fm.Status = strings.TrimSpace(s)
			}
		case "title":
			if s, ok := value.(string); ok {
				fm.Title = strings.TrimSpace(s)
			}
		case "worker_session":
			if s, ok := value.(string); ok {
				fm.WorkerSession = s
			}
		default:
			extra[key] = value
		}
	}
	if len(extra) == 0 {
		fm.Extra = nil
		return
	}
	fm.Extra = extra
}

func parseRFC3339Value(value interface{}) (time.Time, bool) {
	switch typed := value.(type) {
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return time.Time{}, false
		}
		if parsed, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
			return parsed, true
		}
	case nil:
		return time.Time{}, false
	}
	return time.Time{}, false
}

func buildWorkFilename(now time.Time, body, fallbackID string) string {
	return now.Format("2006-01-02") + "-" + slugifyWorkTitle(firstLine(body), fallbackID) + ".md"
}

func slugifyWorkTitle(line, fallback string) string {
	trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "#"))
	if trimmed == "" {
		return strings.ToLower(fallback)
	}

	out := make([]rune, 0, len(trimmed))
	lastDash := false
	for _, r := range strings.ToLower(trimmed) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			out = append(out, r)
			lastDash = false
		case r == ' ' || r == '-' || r == '_':
			if !lastDash {
				out = append(out, '-')
				lastDash = true
			}
		}
	}
	slug := strings.Trim(string(out), "-")
	if slug == "" {
		slug = strings.ToLower(fallback)
	}
	if len(slug) > 60 {
		slug = strings.Trim(slug[:60], "-")
	}
	if slug == "" {
		return strings.ToLower(fallback)
	}
	return slug
}

func firstLine(value string) string {
	if idx := strings.IndexByte(value, '\n'); idx >= 0 {
		return value[:idx]
	}
	return value
}

func (s *Server) hasActiveViewer(workerID string) bool {
	target := strings.TrimSpace(workerID)
	if target == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, activeWorkerID := range s.active {
		if strings.TrimSpace(activeWorkerID) == target {
			return true
		}
	}

	return false
}

func (s *Server) outboxStats(conn *websocket.Conn) outboxStats {
	s.mu.Lock()
	outbox := s.outboxes[conn]
	s.mu.Unlock()
	if outbox == nil {
		return outboxStats{}
	}
	return outbox.stats()
}

func (s *Server) outboxFor(conn *websocket.Conn) *clientOutbox {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.outboxes[conn]
}

// queueMessage hands one message to the client's writer. It never writes to
// the socket, so a client that stops reading cannot stall its caller.
func (s *Server) queueMessage(conn *websocket.Conn, messageType int, data []byte, waitForRoom bool) error {
	s.mu.Lock()
	outbox, ok := s.outboxes[conn]
	s.mu.Unlock()
	if !ok {
		return errOutboxClosed
	}
	return outbox.enqueue(messageType, data, waitForRoom)
}

// withoutWatchEvents drops what Watch put in a thread for its own runs.
func withoutWatchEvents(events []work.CodexConversationEvent) []work.CodexConversationEvent {
	kept := events[:0:0]
	for _, event := range events {
		if event.Kind == "user_message" && strings.HasPrefix(event.ID, "watch:") {
			continue
		}
		kept = append(kept, event)
	}
	return kept
}

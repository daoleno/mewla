package work

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/daoleno/mewla/daemon/answered"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/attachment"
	"github.com/daoleno/mewla/daemon/classifier"

	"github.com/daoleno/mewla/daemon/providerpaths"
)

const (
	maxCodexConversationEvents = 240
	maxCodexConversationBody   = 8000
	maxCodexConversationRead   = 4 << 20
)

type CodexConversation struct {
	Available bool                     `json:"available"`
	Reason    string                   `json:"reason,omitempty"`
	Source    string                   `json:"source,omitempty"`
	Path      string                   `json:"path,omitempty"`
	SessionID string                   `json:"session_id,omitempty"`
	CWD       string                   `json:"cwd,omitempty"`
	Updated   *time.Time               `json:"updated_at,omitempty"`
	Activity  *ProviderActivity        `json:"activity,omitempty"`
	Events    []CodexConversationEvent `json:"events"`
	// ProviderActivities is parser-internal lifecycle history used only to
	// reconcile an exact previously recorded ActivityID after a reusable
	// provider session has advanced to a later native turn. It is never a UI
	// event surface and is not serialized.
	ProviderActivities []ProviderActivity `json:"-"`
	// Turns are the Activities Events happened in, oldest first, Activity the
	// last; only LoadClaudeHostConversationSince fills it. They tell which turn
	// took a message the provider has since moved on from.
	Turns []ProviderActivity `json:"-"`
	// CompactedAt is when the provider last compacted the conversation (Claude's
	// compact_boundary record), "" when it never did. Parser-internal, like
	// ProviderActivities: turn recovery waits on it after sending /compact.
	CompactedAt string `json:"-"`
	// CompactFailedAt is when the provider last recorded that a compaction it
	// was asked for failed (Claude's local_command record for /compact with a
	// failed outcome), and CompactFailure what it said.
	CompactFailedAt string `json:"-"`
	CompactFailure  string `json:"-"`
}

type ProviderActivityStatus string

const (
	ProviderActivityRunning     ProviderActivityStatus = "running"
	ProviderActivityCompleted   ProviderActivityStatus = "completed"
	ProviderActivityFailed      ProviderActivityStatus = "failed"
	ProviderActivityInterrupted ProviderActivityStatus = "interrupted"
	ProviderActivityCancelled   ProviderActivityStatus = "cancelled"
)

// ProviderActivity is the provider/executor's current lifecycle fact.
// Transcript rendering and local send acknowledgements cannot create it.
type ProviderActivity struct {
	ID        string                 `json:"id"`
	Status    ProviderActivityStatus `json:"status"`
	StartedAt string                 `json:"started_at"`
	SettledAt string                 `json:"settled_at,omitempty"`
	// Error is the provider's own structured error record that ended this
	// Activity (a Claude API error message, a Codex error event). A transport
	// drop can end an Activity as completed; Error keeps that distinguishable.
	Error *ProviderActivityError `json:"error,omitempty"`
	// Sleep is set while the running Activity sleeps by the agent's own
	// choice (Codex's clock tool).
	Sleep *ProviderSleep `json:"sleep,omitempty"`
	// Aside: Brain is on a Work's event, not on what the person wrote, so its
	// chat does not say Working (brain/aside.go).
	Aside bool `json:"aside,omitempty"`
}

// ProviderSleep is a wait the agent chose within its turn.
type ProviderSleep struct {
	Since string `json:"since"`
	Until string `json:"until"`
}

// ProviderActivityError is the provider-native error that settled an
// Activity. Code is the provider's error category, HTTPStatus its upstream
// status when recorded, and Message the provider's own one-line text.
type ProviderActivityError struct {
	Code       string `json:"code,omitempty"`
	HTTPStatus int    `json:"http_status,omitempty"`
	Message    string `json:"message,omitempty"`
}

// providerActivityLifecycle keeps only the provider's current Activity. A
// repeated start preserves its clock, a distinct start cannot replace a running
// Activity, and only a distinct start after settlement advances the lifecycle.
type providerActivityLifecycle struct {
	activity *ProviderActivity
	// past are the settled Activities before it, oldest first, when keepPast.
	past     []ProviderActivity
	keepPast bool
}

func (l *providerActivityLifecycle) start(id, startedAt string) {
	id = strings.TrimSpace(id)
	startedAt = normalizeProviderActivityTimestamp(startedAt)
	if id == "" || startedAt == "" {
		return
	}
	if l.activity != nil {
		if l.activity.Status == ProviderActivityRunning {
			return
		}
		if l.activity.ID == id {
			return
		}
		if l.keepPast {
			l.past = append(l.past, *l.snapshot())
		}
	}
	l.activity = &ProviderActivity{
		ID:        id,
		Status:    ProviderActivityRunning,
		StartedAt: startedAt,
	}
}

func (l *providerActivityLifecycle) settle(id string, status ProviderActivityStatus, settledAt string) {
	id = strings.TrimSpace(id)
	status = normalizedProviderActivityTerminalStatus(status)
	settledAt = normalizeProviderActivityTimestamp(settledAt)
	if status == "" {
		return
	}
	if l.activity == nil {
		if id == "" || settledAt == "" {
			return
		}
		l.activity = &ProviderActivity{
			ID:        id,
			Status:    ProviderActivityRunning,
			StartedAt: settledAt,
		}
	}
	if id != "" && l.activity.ID != id {
		return
	}
	if l.activity.Status != ProviderActivityRunning {
		return
	}
	l.activity.Status = status
	l.activity.SettledAt = settledAt
	l.activity.Sleep = nil
}

// recordError attaches the provider error record that settled the current
// Activity at settledAt. With trailing, the record may follow the settlement
// (Claude flushes partial text as end_turn before writing its error record);
// it then ends the same Activity at its own time. A later Activity starts
// without an error.
func (l *providerActivityLifecycle) recordError(settledAt string, err ProviderActivityError, trailing bool) {
	settledAt = normalizeProviderActivityTimestamp(settledAt)
	if l == nil || l.activity == nil || l.activity.Status == ProviderActivityRunning || settledAt == "" {
		return
	}
	if l.activity.SettledAt != settledAt {
		if !trailing || parseNormalizedCodexTimestamp(settledAt).Before(parseNormalizedCodexTimestamp(l.activity.SettledAt)) {
			return
		}
		l.activity.SettledAt = settledAt
	}
	err.Code = strings.TrimSpace(err.Code)
	err.Message = truncateRunes(strings.TrimSpace(err.Message), 400)
	if err.Code == "" && err.Message == "" && err.HTTPStatus == 0 {
		return
	}
	l.activity.Error = &err
}

func normalizeProviderActivityTimestamp(value string) string {
	value = normalizeCodexTimestamp(value)
	if parseNormalizedCodexTimestamp(value).IsZero() {
		return ""
	}
	return value
}

func (l *providerActivityLifecycle) running() bool {
	return l != nil && l.activity != nil && l.activity.Status == ProviderActivityRunning
}

func (l *providerActivityLifecycle) snapshot() *ProviderActivity {
	if l == nil || l.activity == nil {
		return nil
	}
	activity := *l.activity
	if l.activity.Error != nil {
		err := *l.activity.Error
		activity.Error = &err
	}
	return &activity
}

func (l *providerActivityLifecycle) adopt(other *providerActivityLifecycle) {
	if other == nil {
		l.activity = nil
		return
	}
	l.activity = other.snapshot()
}

func normalizedProviderActivityTerminalStatus(status ProviderActivityStatus) ProviderActivityStatus {
	switch status {
	case ProviderActivityCompleted:
		return ProviderActivityCompleted
	case ProviderActivityFailed:
		return ProviderActivityFailed
	case ProviderActivityInterrupted:
		return ProviderActivityInterrupted
	case ProviderActivityCancelled:
		return ProviderActivityCancelled
	default:
		return ""
	}
}

func providerActivityID(sourceID, providerID string, lineNumber int) string {
	sourceID = firstNonEmpty(strings.TrimSpace(sourceID), "conversation")
	providerID = strings.TrimSpace(providerID)
	if providerID != "" {
		return fmt.Sprintf("%s:activity:%s", sourceID, providerID)
	}
	if lineNumber < 1 {
		lineNumber = 1
	}
	return fmt.Sprintf("%s:activity:line-%d", sourceID, lineNumber)
}

func conversationWithActivity(conversation CodexConversation, lifecycle *providerActivityLifecycle) CodexConversation {
	conversation.Activity = lifecycle.snapshot()
	return conversation
}

// ConversationOriginProvider marks a user-role record the provider wrote into
// its own transcript, such as the summary that opens a compacted Claude
// conversation. The person did not type it.
const ConversationOriginProvider = "provider"

// ConversationOriginDelegated marks a user-role record that is the brief
// Mewla handed a delegated Worker (the typed "Execute: " intent and one exact
// paste), not something the person typed. Its Body stays the whole brief;
// the apps show the task and fold the rest.
const ConversationOriginDelegated = "delegated"

// ConversationKindUpdate is a line the provider's own terminal prints as the
// agent speaking between steps (Claude "updates" thinking). It is not hidden
// reasoning and not a final message.
const ConversationKindUpdate = "update"

type CodexConversationEvent struct {
	ID        string `json:"id"`
	Seq       int    `json:"seq"`
	Timestamp string `json:"timestamp,omitempty"`
	Kind      string `json:"kind"`
	Role      string `json:"role,omitempty"`
	Title     string `json:"title,omitempty"`
	Body      string `json:"body,omitempty"`
	Command   string `json:"command,omitempty"`
	ToolName  string `json:"tool_name,omitempty"`
	Input     string `json:"input,omitempty"`
	Output    string `json:"output,omitempty"`
	CallID    string `json:"call_id,omitempty"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	Status    string `json:"status,omitempty"`
	// Rejected says a finished tool call did not run because the provider
	// recorded it as refused (by the person at its prompt, or a permission
	// rule). Daemon-internal; it is not on the wire.
	Rejected bool `json:"-"`
	// Background says a call has its result but its work goes on (Claude's
	// background commands and monitors): Status stays running until the task
	// ends, though the turn does not wait for it. Daemon-internal; it is not on
	// the wire.
	Background bool `json:"-"`
	// ProviderError is set on the text of a provider failure record (Claude's
	// isApiErrorMessage): the words are the provider refusing the request,
	// not the agent's reply. Daemon-internal; it is not on the wire.
	ProviderError *ProviderActivityError `json:"-"`
	// StreamKey names the reply text block an assistant message is, the same
	// while it streams (Brain Chat's live text) and once final, so a client
	// keeps one row across the swap. Claude: "<message id>:<text block>".
	StreamKey string `json:"stream_key,omitempty"`
	// CodexItemID is the item id of a Codex reply whose turn the read could
	// not place (no stream key): its live text is held back, never shown
	// beside or over a row. Daemon-internal; it is not on the wire.
	CodexItemID string `json:"-"`
	// BodyFrom and BodyAppend are a delta's short form of Body, sent only to a
	// subscriber that asked for it: Body is the body of the event BodyFrom
	// names, as the subscriber holds it, followed by BodyAppend.
	BodyFrom   string `json:"body_from,omitempty"`
	BodyAppend string `json:"body_append,omitempty"`
	// Partial means the provider may update this same logical event ID again.
	// It does not imply or permit client-side splitting of completed text.
	Partial bool `json:"partial,omitempty"`
	// Progress marks Brain's message that only says where a Worker stands, by
	// the line it ended with (package asks); Body is without that line.
	// Daemon-internal; it is not on the wire.
	Progress bool `json:"-"`
	// Aside marks a row of Brain's chat that the chat leaves out: where a
	// Worker stands, which the state line and the Work's page have
	// (brain/aside.go). An app from before draws the row as it always did.
	Aside bool `json:"aside,omitempty"`
	// Transient means a provider projection may be absent from a later provider
	// snapshot and is therefore safe to delete during reconciliation.
	Transient   bool                          `json:"transient,omitempty"`
	Files       []string                      `json:"files,omitempty"`
	FileChanges []CodexConversationFileChange `json:"file_changes,omitempty"`
	Explanation string                        `json:"explanation,omitempty"`
	Plan        []CodexPlanStep               `json:"plan,omitempty"`
	Choice      *ConversationChoice           `json:"choice,omitempty"`
	Source      string                        `json:"source,omitempty"`
	// Origin says who wrote a user_message when the provider records it:
	// empty is the person, ConversationOriginProvider is the provider itself
	// (Claude's compaction summary), ConversationOriginDelegated is Mewla
	// handing a delegated Worker its brief (Claude only: its native record
	// keeps the delegated intent and paste envelope). Consumers read this
	// field; they never infer authorship from the text.
	Origin string `json:"origin,omitempty"`
	// Attachments are the files a user_message carried, as typed fields; Body
	// is then the text the person wrote. The apps render chips from this and
	// never read a tag out of Body.
	Attachments []attachment.File `json:"attachments,omitempty"`
	// Work-card fields are only set for Brain timeline Source=work_result items.
	WorkID      string `json:"work_id,omitempty"`
	WorkSession string `json:"work_session_id,omitempty"`
	// ReplyTo is the piece of Brain's thread this message of the person answers.
	ReplyTo *ConversationReplyTo `json:"reply_to,omitempty"`
	// Reactions are the person's emoji on pieces of this message of Brain's chat.
	Reactions   []ConversationReaction `json:"reactions,omitempty"`
	SessionName string                 `json:"session_name,omitempty"`
	Unread      bool                   `json:"unread,omitempty"`
	// Work result lifecycle is separate from the immutable result fact in
	// Status: queued attention, admitted review, handled disposition, and
	// Session finalization are different authorities.
	WorkReviewState   string `json:"work_review_state,omitempty"`
	WorkSessionState  string `json:"work_session_state,omitempty"`
	WorkResultCurrent bool   `json:"work_result_current"`
	WorkPhase         string `json:"work_phase,omitempty"`
	WorkAttention     string `json:"work_attention,omitempty"`
	WorkEventKind     string `json:"work_event_kind,omitempty"`
	WorkDetailsJSON   string `json:"work_details_json,omitempty"`
	WorkWaitFor       string `json:"work_wait_for,omitempty"`
	// WorkActions are the result's typed next steps (brain/work_result_actions.go).
	WorkActions []ResultAction `json:"work_actions,omitempty"`
	// PluginAccountID is the Extensions account a plugin notice is about.
	PluginAccountID string `json:"plugin_account_id,omitempty"`
	// GrantPermission is the permission a Source=grant_request card asks for
	// (screen_recording, accessibility or chrome); Status is asked, opened,
	// restart, granted or declined.
	GrantPermission string `json:"grant_permission,omitempty"`
	// ComicJSON is a Source=comic row's comic as the apps draw it (comics.View).
	ComicJSON string `json:"comic_json,omitempty"`
	// FeedCardID is the feed card (feed.Card) a user_message is about; Title is
	// then its headline.
	FeedCardID string `json:"feed_card_id,omitempty"`
	// Request is set only for Source=request_answered rows: a request (a
	// prompt, an approval, a question) and how it was answered.
	Request *answered.Request `json:"request,omitempty"`
	// Subagent is set on a delegating tool call (Claude's Task or Agent) whose
	// own transcript the provider keeps beside the conversation: the steps the
	// subagent took, so the apps never infer them from the call's text.
	Subagent *CodexConversationSubagent `json:"subagent,omitempty"`
	// Tool is what a tool call did, in the same words for every agent
	// (conversation_tool.go). The wire projection sets it; readers leave it nil.
	Tool *ConversationTool `json:"tool,omitempty"`
	// StartedAt and EndedAt are when a tool call began and when its result
	// came, as the provider recorded them; Tool.DurationMS is read from them.
	// Daemon-internal.
	StartedAt string `json:"-"`
	EndedAt   string `json:"-"`
	// AdmissionSHA256 is the exact provider-native user input digest when the
	// source preserves those bytes separately from its display projection.
	AdmissionSHA256 string `json:"-"`
	// AdmissionUnwrappedSHA256 preserves an exact alternative only when a provider
	// adds a recognized whole-message transport envelope. Never a display digest.
	AdmissionUnwrappedSHA256 string `json:"-"`
	// Scripted is set on a user_message a program handed the agent (a
	// headless run; transcript_launch.go). Daemon-internal; it is not on the
	// wire.
	Scripted bool `json:"-"`
}

// ConversationReplyTo is the one piece of a thread a message answers: the
// message it stands in, whose that is ("brain" or "you", the person) and its
// first words, by which the apps find the piece in it.
type ConversationReplyTo struct {
	MessageID string `json:"message_id"`
	From      string `json:"from,omitempty"`
	Words     string `json:"words,omitempty"`
	// Text is the whole piece, as an app sends it with a message: what Brain
	// reads of it, and which asks stand in it. It is not kept.
	Text string `json:"text,omitempty"`
	// AskID is the ask a quoted question is; the apps go to its card.
	AskID string `json:"ask_id,omitempty"`
	// WorkID and Title are the Work a quoted question belongs to. They are only
	// shown: what an app sends here is dropped.
	WorkID string `json:"work_id,omitempty"`
	Title  string `json:"title,omitempty"`
}

// ConversationReaction is the person's emoji on one piece of a message, named
// as ConversationReplyTo names it. Emoji is empty once it was taken back; At is
// when the piece was last changed, in Unix milliseconds.
type ConversationReaction struct {
	At     int64  `json:"at,omitempty"`
	Emoji  string `json:"emoji"`
	Words  string `json:"words,omitempty"`
	WorkID string `json:"work_id,omitempty"`
}

// ResultAction is one next step a Work result truthfully offers. Kind is
// pull_request (URL), git_review (SessionID, Cwd: the repository root),
// file (SessionID, Cwd, Path relative to Cwd), brain_file or brain_folder
// (Path relative to the Brain workspace). The client labels and routes them.
type ResultAction struct {
	Kind      string `json:"kind"`
	URL       string `json:"url,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	Cwd       string `json:"cwd,omitempty"`
	Path      string `json:"path,omitempty"`
}

// CodexConversationSubagent is the work a delegated subagent did, read from the
// transcript the provider writes for it.
type CodexConversationSubagent struct {
	AgentID     string `json:"agent_id"`
	Type        string `json:"type,omitempty"`
	Description string `json:"description,omitempty"`
	// Finished is true once the subagent has stopped: the provider marked it,
	// or its transcript ends on an answer with no call still running.
	Finished bool `json:"finished"`
	// StartedAt and EndedAt are the first and last record of its transcript.
	StartedAt string `json:"started_at,omitempty"`
	EndedAt   string `json:"ended_at,omitempty"`
	// Steps are its tool calls, oldest first. A subagent it started in turn
	// carries its own Subagent.
	Steps []CodexConversationEvent `json:"steps"`
}

type CodexConversationFileChange struct {
	Path      string `json:"path"`
	MovePath  string `json:"move_path,omitempty"`
	Operation string `json:"operation"`
	Additions *int   `json:"additions,omitempty"`
	Deletions *int   `json:"deletions,omitempty"`
}

type CodexPlanStep struct {
	Step   string `json:"step"`
	Status string `json:"status"`
}

func (r *ProviderConversationReader) loadCodexConversationForWorker(worker classifier.Worker, now time.Time) (CodexConversation, error) {
	if strings.TrimSpace(worker.Cwd) == "" {
		r.resetSource()
		return CodexConversation{
			Available: false,
			Reason:    "missing_cwd",
			Events:    []CodexConversationEvent{},
		}, nil
	}

	candidate, ok, err := r.selectCodexTranscript(worker, now)
	if err != nil {
		r.resetSource()
		return CodexConversation{}, err
	}
	if !ok {
		r.resetSource()
		return CodexConversation{
			Available: false,
			Reason:    "transcript_not_found",
			Events:    []CodexConversationEvent{},
		}, nil
	}

	conversation, err := r.loadCodexConversation(candidate.Path)
	if err != nil {
		return CodexConversation{}, err
	}
	conversation.Available = true
	conversation.Source = "codex_rollout"
	conversation.Path = candidate.Path
	conversation.SessionID = firstNonEmpty(conversation.SessionID, candidate.Meta.ID, candidate.Row.ID)
	conversation.CWD = firstNonEmpty(conversation.CWD, candidate.Meta.CWD)
	conversation.Updated = &candidate.Updated
	if conversation.Events == nil {
		conversation.Events = []CodexConversationEvent{}
	}
	return conversation, nil
}

func (r *ProviderConversationReader) loadCodexConversation(path string) (CodexConversation, error) {
	return r.loadFileConversation(WorkerProviderCodex, path, parseCodexConversation)
}

func parseCodexConversation(path string) (CodexConversation, error) {
	file, err := os.Open(path)
	if err != nil {
		return CodexConversation{}, err
	}
	defer file.Close()

	// The bounded parser may seek past session_meta on large rollouts. Read
	// that immutable header from this same open file first so every lifecycle
	// row — including a lone task_complete in the retained tail — derives the
	// same session-scoped Activity identity that was published when
	// task_started was still in the parse window. Failure stays backward-
	// compatible: malformed/legacy files continue through the ordinary tail
	// parser and use the path-scoped id.
	meta, _ := readCodexMetaFromReader(file)

	if err := seekCodexConversationTail(file); err != nil {
		return CodexConversation{}, err
	}
	lineOffset, err := file.Seek(0, io.SeekCurrent)
	if err != nil {
		return CodexConversation{}, err
	}
	builder := newCodexConversationBuilder(filepath.Base(path))
	builder.sessionID = strings.TrimSpace(meta.ID)
	builder.cwd = strings.TrimSpace(meta.CWD)
	// A rewound thread continues in a new file that holds only what came after
	// the rewind point. Read the kept turns from the segments it builds on,
	// unless a large file's window already starts past them.
	markerBase := 0
	if lineOffset == 0 {
		markerBase = consumeCodexHistorySegments(builder, path, meta)
	}
	reader := bufio.NewReader(file)
	for {
		currentLineOffset := lineOffset
		line, err := reader.ReadBytes('\n')
		lineOffset += int64(len(line))
		if len(bytes.TrimSpace(line)) > 0 {
			builder.consumeLine(markerBase+codexConversationLineMarker(currentLineOffset), line)
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			return CodexConversation{}, err
		}
	}
	return builder.conversation(), nil
}

func codexConversationLineMarker(offset int64) int {
	if offset < 0 {
		return 1
	}
	return int(offset) + 1
}

func seekCodexConversationTail(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() <= maxCodexConversationRead {
		_, err = file.Seek(0, io.SeekStart)
		return err
	}
	if _, err := file.Seek(info.Size()-maxCodexConversationRead, io.SeekStart); err != nil {
		return err
	}
	reader := bufio.NewReader(file)
	if _, err := reader.ReadBytes('\n'); err != nil && err != io.EOF {
		return err
	}
	offset, err := file.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if _, err := file.Seek(offset-int64(reader.Buffered()), io.SeekStart); err != nil {
		return err
	}
	return nil
}

type codexConversationBuilder struct {
	// turnError is the error the current turn's chat already shows: Codex
	// can say it twice (an error event, then the turn's own end).
	turnError string
	// turnFailed is set once the turn's failure row carries its
	// ProviderError: Codex can say it twice (an error event, then the
	// turn's end), and a turn fails once.
	turnFailed           bool
	sourceID             string
	sessionID            string
	cwd                  string
	activityLifecycle    providerActivityLifecycle
	slashCommandActivity bool
	activityProviderID   string
	providerActivities   []ProviderActivity
	events               []CodexConversationEvent
	// maxEvents bounds events (maxCodexConversationEvents when zero); dropped
	// counts the oldest events a full parse let go to stay inside it.
	maxEvents            int
	dropped              int
	commandByCall        map[string]string
	commandCallBySession map[string]string
	eventByCall          map[string]int
	sessionByCall        map[string]string
	// sleepCall is the call the running turn sleeps in.
	sleepCall string
	// persistent is set while turns run in Codex's Persistent mode.
	persistent bool
	// assistantMirror is the assistant message the previous record showed,
	// waiting for its other form (see codexAssistantForm).
	assistantMirror *codexAssistantForm
	// previousRecordLine and currentRecordLine number the records that can
	// sit between a reply and its mirror: everything but token telemetry.
	previousRecordLine int
	currentRecordLine  int
	// assistantItemIDs are the response_item ids already shown, per turn
	// (turn + "\x00" + id).
	assistantItemIDs map[string]struct{}
	// turnID is the turn the records being read belong to (task_started's or
	// turn_context's); itemTurns, the turn of each agent message Codex named
	// in an item_completed record (written just before its response item).
	turnID string
	// originator is the newest session_meta's, turnLaunch what the current
	// turn's start says (transcript_launch.go).
	originator          string
	turnLaunch          string
	itemTurns           map[string]string
	seenStatusKeys      map[string]struct{}
	pendingReasoningID  string
	patchEventSeen      bool
	pendingUserEcho     *codexPendingUserEcho
	unpairedAdmissions  int
	nextAdmissionPaired bool
	// code is what code-mode cells ran (codex_code_mode.go).
	code *codexCodeMode
}

// response_item/message/user is a rendering echo in current Codex rollouts;
// event_msg/user_message is the admission boundary. Defer the response form by
// one record so an adjacent admission can replace it without body/time dedupe,
// while response-only legacy rollouts retain a safe fallback row.
type codexPendingUserEcho struct {
	lineNumber int
	timestamp  string
	text       string
	// exact is the input as Codex recorded it, before display cleaning: the
	// bytes the person submitted, which an admission's digest is taken of.
	exact string
}

// codexAssistantForm is one record of an assistant reply. Codex rollouts
// before 0.17x wrote each reply twice, as event_msg/agent_message and as
// response_item/message (role assistant, with its item id), on adjacent
// records and with the same text, in either order; current Codex writes only
// the response_item, and some turns only the event. The second form of a
// reply is its mirror: it is the record right after the first, of the other
// form, with the same text. That adjacency is the reply's identity, so a
// genuine repeat ("Done." twice, in one turn or two) is never taken for a
// mirror, whatever its distance in lines or seconds.
type codexAssistantForm struct {
	lineNumber int
	response   bool
	text       string
}

func newCodexConversationBuilder(sourceID string) *codexConversationBuilder {
	return &codexConversationBuilder{
		sourceID:             sourceID,
		commandByCall:        map[string]string{},
		commandCallBySession: map[string]string{},
		eventByCall:          map[string]int{},
		sessionByCall:        map[string]string{},
		assistantItemIDs:     map[string]struct{}{},
		itemTurns:            map[string]string{},
		seenStatusKeys:       map[string]struct{}{},
	}
}

func (b *codexConversationBuilder) startActivity(providerID, timestamp string, lineNumber int) {
	providerID = strings.TrimSpace(providerID)
	if providerID != "" && b.activityLifecycle.running() &&
		b.activityProviderID != "" && providerID != b.activityProviderID {
		// A newer native turn is authoritative evidence that an older turn with
		// no terminal row is no longer current. This occurs after an interrupted
		// host/executor. Let the new turn own Activity instead of pinning the UI
		// to the old running clock forever.
		b.activityLifecycle = providerActivityLifecycle{}
		b.activityProviderID = ""
	}
	if b.activityLifecycle.activity != nil && !b.activityLifecycle.running() {
		b.retainProviderActivity(b.activityLifecycle.activity)
	}
	previousActivityID := ""
	if b.activityLifecycle.activity != nil {
		previousActivityID = b.activityLifecycle.activity.ID
	}
	id := ""
	if providerID != "" {
		if b.activityLifecycle.running() && b.activityProviderID == "" {
			// Some Codex rollouts write the user row before the provider turn ID.
			// Correlate that later fact without changing the already-published ID.
			b.activityProviderID = providerID
			id = b.activityLifecycle.activity.ID
		} else {
			id = providerActivityID(firstNonEmpty(b.sessionID, b.sourceID), providerID, lineNumber)
		}
	} else if b.activityLifecycle.running() {
		id = b.activityLifecycle.activity.ID
	} else {
		id = providerActivityID(firstNonEmpty(b.sessionID, b.sourceID), "", lineNumber)
	}
	b.activityLifecycle.start(id, timestamp)
	if b.activityLifecycle.activity != nil && b.activityLifecycle.activity.ID != previousActivityID {
		b.activityProviderID = providerID
	}
}

// maxCodexProviderActivities is a recovery-only resource ceiling, not a
// correctness window: it bounds the probe payload to 64 fixed-size lifecycle
// records already encountered in the 4 MiB conversation tail, without a
// second history owner or full-file scan. Correctness never depends on finding
// an older record. A desired ActivityID displaced by the 65th terminal is
// deliberately unavailable, so watcher binding fails closed and requires
// explicit offline reconciliation.
const maxCodexProviderActivities = 64

func (b *codexConversationBuilder) retainProviderActivity(activity *ProviderActivity) {
	if activity == nil || strings.TrimSpace(activity.ID) == "" ||
		normalizedProviderActivityTerminalStatus(activity.Status) == "" {
		return
	}
	for index := range b.providerActivities {
		if b.providerActivities[index].ID == activity.ID {
			b.providerActivities[index] = *activity
			return
		}
	}
	b.providerActivities = append(b.providerActivities, *activity)
	if len(b.providerActivities) > maxCodexProviderActivities {
		b.providerActivities = append(
			[]ProviderActivity(nil),
			b.providerActivities[len(b.providerActivities)-maxCodexProviderActivities:]...,
		)
	}
}

func (b *codexConversationBuilder) providerActivitySnapshots() []ProviderActivity {
	activities := append([]ProviderActivity(nil), b.providerActivities...)
	if current := b.activityLifecycle.snapshot(); current != nil {
		replaced := false
		for index := range activities {
			if activities[index].ID != current.ID {
				continue
			}
			activities[index] = *current
			replaced = true
			break
		}
		if !replaced {
			activities = append(activities, *current)
		}
	}
	if len(activities) > maxCodexProviderActivities {
		activities = activities[len(activities)-maxCodexProviderActivities:]
	}
	return activities
}

func (b *codexConversationBuilder) settleActivity(providerID string, status ProviderActivityStatus, timestamp string, lineNumber int) {
	providerID = strings.TrimSpace(providerID)
	id := ""
	if b.activityLifecycle.running() {
		if providerID != "" && b.activityProviderID != "" && providerID != b.activityProviderID {
			return
		}
		if providerID != "" && b.activityProviderID == "" {
			b.activityProviderID = providerID
		}
		id = b.activityLifecycle.activity.ID
	} else if providerID != "" {
		id = providerActivityID(firstNonEmpty(b.sessionID, b.sourceID), providerID, lineNumber)
	} else if b.activityLifecycle.activity == nil {
		id = providerActivityID(firstNonEmpty(b.sessionID, b.sourceID), "", lineNumber)
	}
	b.activityLifecycle.settle(id, status, timestamp)
}

func codexAbortedActivityStatus(reason string) ProviderActivityStatus {
	reason = strings.ToLower(strings.TrimSpace(reason))
	if strings.Contains(reason, "cancel") {
		return ProviderActivityCancelled
	}
	return ProviderActivityInterrupted
}

func (b *codexConversationBuilder) consumeLine(lineNumber int, line []byte) {
	var envelope struct {
		Type      string          `json:"type"`
		Timestamp string          `json:"timestamp"`
		Payload   json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(line, &envelope) != nil {
		return
	}
	isAdmission := envelope.Type == "event_msg" && codexEventPayloadType(envelope.Payload) == "user_message"
	b.nextAdmissionPaired = false
	if b.pendingUserEcho != nil {
		if isAdmission {
			b.pendingUserEcho = nil
			b.nextAdmissionPaired = true
		} else {
			b.flushPendingUserEcho()
		}
	}

	if !(envelope.Type == "event_msg" && codexEventPayloadType(envelope.Payload) == "token_count") {
		b.previousRecordLine, b.currentRecordLine = b.currentRecordLine, lineNumber
	}

	timestamp := normalizeCodexTimestamp(envelope.Timestamp)
	switch envelope.Type {
	case "session_meta":
		b.consumeSessionMeta(envelope.Payload)
	case "event_msg":
		b.consumeEvent(lineNumber, timestamp, envelope.Payload)
	case "response_item":
		b.consumeResponseItem(lineNumber, timestamp, envelope.Payload)
	case "turn_context":
		var context struct {
			TurnID string `json:"turn_id"`
			Effort string `json:"effort"`
		}
		if json.Unmarshal(envelope.Payload, &context) != nil {
			return
		}
		b.persistent = context.Effort == codexPersistentEffort
		if turn := strings.TrimSpace(context.TurnID); turn != "" {
			b.turnID = turn
		}
	}
}

func codexEventPayloadType(raw json.RawMessage) string {
	var payload struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return ""
	}
	return strings.TrimSpace(payload.Type)
}

func (b *codexConversationBuilder) flushPendingUserEcho() {
	pending := b.pendingUserEcho
	if pending == nil {
		return
	}
	b.pendingUserEcho = nil
	b.startActivity("", pending.timestamp, pending.lineNumber)
	b.slashCommandActivity = isCodexSlashCommandInvocation(pending.text)
	b.addMessage(pending.lineNumber, pending.timestamp, "user", pending.text)
	// A response_item-only user row is the provider-native admitted payload,
	// not merely a display echo. Preserve its exact digest just like the paired
	// event_msg shape so restart recovery can correlate a pending transaction
	// without cwd/latest-session guessing or input replay.
	b.markAdmissionDigest(pending.lineNumber, pending.exact)
}

func (b *codexConversationBuilder) consumeSessionMeta(raw json.RawMessage) {
	var payload struct {
		ID         string `json:"id"`
		CWD        string `json:"cwd"`
		Originator string `json:"originator"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return
	}
	if id := strings.TrimSpace(payload.ID); id != "" {
		b.sessionID = id
	}
	if cwd := strings.TrimSpace(payload.CWD); cwd != "" {
		b.cwd = cwd
	}
	if originator := strings.TrimSpace(payload.Originator); originator != "" {
		b.originator = originator
	}
}

func (b *codexConversationBuilder) consumeEvent(lineNumber int, timestamp string, raw json.RawMessage) {
	var payload struct {
		Type              string          `json:"type"`
		Message           string          `json:"message"`
		Phase             string          `json:"phase"`
		CallID            string          `json:"call_id"`
		ExitCode          *int            `json:"exit_code"`
		Status            string          `json:"status"`
		Command           []string        `json:"command"`
		AggregatedOutput  string          `json:"aggregated_output"`
		Explanation       string          `json:"explanation"`
		Plan              []CodexPlanStep `json:"plan"`
		Text              string          `json:"text"`
		Query             string          `json:"query"`
		Action            json.RawMessage `json:"action"`
		AdditionalDetails string          `json:"additional_details"`
		Reason            string          `json:"reason"`
		TurnID            string          `json:"turn_id"`
		Item              struct {
			Type string `json:"type"`
			ID   string `json:"id"`
		} `json:"item"`
		CodexErrorInfo json.RawMessage `json:"codex_error_info"`
		NumTurns       *int            `json:"num_turns"`
		RateLimits     json.RawMessage `json:"rate_limits"`
		// Error is a turn's failure as its end records it (task_complete):
		// what the provider refused, e.g. a model the route does not offer.
		Error json.RawMessage `json:"error"`
		// TurnAttribution of task_started says what started the turn.
		TurnAttribution *codexTurnAttribution `json:"turn_attribution"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return
	}

	if shouldFinishPendingReasoningForEvent(payload.Type) {
		b.finishPendingReasoning()
	}

	switch payload.Type {
	case "task_started", "turn_started", "item_started", "item_completed":
		// Codex can emit enough tool/item traffic for task_started to fall
		// outside the bounded tail while the turn is still active. Native item
		// rows carry the same turn_id and therefore recover the exact running
		// Activity identity; only a later turn terminal settles it.
		b.startActivity(payload.TurnID, timestamp, lineNumber)
		if payload.Type == "item_completed" && (payload.Item.Type == "CommandExecution" || payload.Item.Type == "FileChange" || payload.Item.Type == "ImageView" || payload.Item.Type == "McpToolCall") {
			var record struct {
				Item          codexItemRecord `json:"item"`
				StartedAtMS   int64           `json:"started_at_ms"`
				CompletedAtMS int64           `json:"completed_at_ms"`
			}
			if json.Unmarshal(raw, &record) == nil {
				b.addCodeItem(lineNumber, timestamp, payload.TurnID, record.Item, record.StartedAtMS, record.CompletedAtMS)
			}
		}
		if payload.Type == "item_completed" && payload.Item.Type == "AgentMessage" {
			if item, turn := strings.TrimSpace(payload.Item.ID), strings.TrimSpace(payload.TurnID); item != "" && turn != "" {
				if len(b.itemTurns) >= codexItemTurnsLimit {
					clear(b.itemTurns)
				}
				b.itemTurns[item] = turn
			}
		}
		if payload.Type == "task_started" || payload.Type == "turn_started" {
			b.turnLaunch = codexTurnLaunchOf(payload.TurnAttribution)
			if turn := strings.TrimSpace(payload.TurnID); turn != "" {
				b.turnID = turn
			}
			b.turnError = ""
			b.turnFailed = false
			b.addStatus(lineNumber, timestamp, "Task started", "")
		}
	case "task_complete", "turn_complete":
		b.codeTurnEnded(payload.TurnID)
		// A turn the provider refused ends here with its error and no reply
		// (Codex 0.4.28 gate: a model the route does not offer answered 404):
		// the chat says so, never nothing.
		if message, info, failed := codexTurnEndError(payload.Error); failed {
			failure := ProviderActivityError{
				Code:       codexErrorInfoCode(info),
				HTTPStatus: codexErrorInfoStatus(info),
				Message:    firstLine(message),
			}
			b.settleActivity(payload.TurnID, ProviderActivityFailed, timestamp, lineNumber)
			b.activityLifecycle.recordError(timestamp, failure, false)
			b.finishPendingReasoning()
			b.addTurnError(lineNumber, timestamp, message, &failure)
			break
		}
		b.settleActivity(payload.TurnID, ProviderActivityCompleted, timestamp, lineNumber)
	case "turn_aborted":
		b.codeTurnEnded(payload.TurnID)
		b.settleActivity(payload.TurnID, codexAbortedActivityStatus(payload.Reason), timestamp, lineNumber)
		if reason := cleanConversationText(payload.Reason); reason != "" {
			b.addStatusWithState(lineNumber, timestamp, "Turn aborted", reason, "failed")
		}
	case "error":
		var failure *ProviderActivityError
		if codexErrorAffectsTurnStatus(payload.CodexErrorInfo) {
			failure = &ProviderActivityError{
				Code:       codexErrorInfoCode(payload.CodexErrorInfo),
				HTTPStatus: codexErrorInfoStatus(payload.CodexErrorInfo),
				Message:    firstLine(payload.Message),
			}
			b.settleActivity(payload.TurnID, ProviderActivityFailed, timestamp, lineNumber)
			b.activityLifecycle.recordError(timestamp, *failure, false)
			b.finishPendingReasoning()
		}
		b.addTurnError(lineNumber, timestamp, payload.Message, failure)
	case "stream_error":
		b.startActivity(payload.TurnID, timestamp, lineNumber)
		title := cleanConversationText(payload.Message)
		if title == "" {
			title = "Stream interrupted"
		}
		b.addStatusWithState(lineNumber, timestamp, title, payload.AdditionalDetails, "running")
	case "warning", "guardian_warning":
		title := "Codex warning"
		if payload.Type == "guardian_warning" {
			title = "Guardian warning"
		}
		b.addStatusWithState(lineNumber, timestamp, title, payload.Message, "warning")
	case "context_compacted":
		body := ""
		if payload.NumTurns != nil && *payload.NumTurns > 0 {
			body = fmt.Sprintf("%d user turn", *payload.NumTurns)
			if *payload.NumTurns != 1 {
				body += "s"
			}
			body += " summarized"
		}
		b.addStatusWithState(lineNumber, timestamp, "Context compacted", body, "done")
	case "token_count":
		if title, body, ok := codexRateLimitStatus(payload.RateLimits); ok {
			b.addStatusWithState(lineNumber, timestamp, title, body, "failed")
		}
	case "user_message":
		b.startActivity("", timestamp, lineNumber)
		b.slashCommandActivity = isCodexSlashCommandInvocation(payload.Message)
		b.addMessage(lineNumber, timestamp, "user", payload.Message)
		b.markAdmissionDigest(lineNumber, payload.Message)
		if len(b.events) > 0 && b.events[len(b.events)-1].ID == b.eventID(lineNumber) && !b.nextAdmissionPaired {
			b.unpairedAdmissions++
		}
		b.nextAdmissionPaired = false
	case "history_entry":
		b.addHistoryEntry(lineNumber, timestamp, payload.Message)
		if b.slashCommandActivity {
			b.settleActivity("", ProviderActivityCompleted, timestamp, lineNumber)
			b.slashCommandActivity = false
		}
	case "agent_message":
		title := ""
		if strings.TrimSpace(payload.Phase) != "" {
			title = strings.TrimSpace(payload.Phase)
		}
		b.addAssistantForm(lineNumber, timestamp, payload.Message, title, false, "")
	case "agent_reasoning":
		b.upsertReasoning(lineNumber, timestamp, payload.Text, false)
	case "web_search_begin":
		b.upsertWebSearchBegin(lineNumber, timestamp, payload.CallID)
	case "web_search_end":
		b.upsertWebSearchEnd(lineNumber, timestamp, payload.CallID, payload.Query, payload.Action, "done")
	case "exec_command_end":
		command := shellCommandLabel(payload.Command)
		if command == "" {
			command = b.commandByCall[payload.CallID]
		}
		if command == "" {
			command = "command"
		}
		exitCode := 0
		if payload.ExitCode != nil {
			exitCode = *payload.ExitCode
		}
		b.upsertCommandEnd(lineNumber, timestamp, payload.CallID, command, exitCode, payload.AggregatedOutput)
	case "patch_apply_end":
		status := strings.TrimSpace(payload.Status)
		if (status == "" || status == "success") && b.patchEventSeen {
			return
		}
		if status == "" || status == "success" {
			b.addStatus(lineNumber, timestamp, "Patch applied", "")
		} else {
			b.addStatus(lineNumber, timestamp, "Patch "+status, "")
		}
	case "plan_update":
		b.addPlanUpdate(lineNumber, timestamp, "", payload.Explanation, payload.Plan)
	}
}

func (b *codexConversationBuilder) consumeResponseItem(lineNumber int, timestamp string, raw json.RawMessage) {
	var payload struct {
		Type      string          `json:"type"`
		ID        string          `json:"id"`
		Role      string          `json:"role"`
		Content   json.RawMessage `json:"content"`
		Name      string          `json:"name"`
		Namespace string          `json:"namespace"`
		Arguments string          `json:"arguments"`
		CallID    string          `json:"call_id"`
		Status    string          `json:"status"`
		Input     string          `json:"input"`
		Output    json.RawMessage `json:"output"`
		Summary   json.RawMessage `json:"summary"`
		Action    json.RawMessage `json:"action"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return
	}

	switch payload.Type {
	case "message":
		b.finishPendingReasoning()
		text := codexConversationContentText(payload.Content)
		switch payload.Role {
		case "user":
			if b.unpairedAdmissions > 0 {
				b.unpairedAdmissions--
				return
			}
			b.pendingUserEcho = &codexPendingUserEcho{
				lineNumber: lineNumber,
				timestamp:  timestamp,
				text:       text,
				exact:      codexUserInputExactText(payload.Content, text),
			}
		case "assistant":
			b.addAssistantForm(lineNumber, timestamp, text, "", true, payload.ID)
		}
	case "web_search_call":
		callID := firstNonEmpty(payload.CallID, payload.ID)
		b.upsertWebSearchEnd(lineNumber, timestamp, callID, "", payload.Action, codexWebSearchStatus(payload.Status))
	case "function_call":
		if payload.Namespace == codexClockNamespace && payload.Name == "sleep" &&
			b.startSleep(timestamp, payload.CallID, payload.Arguments) {
			// In Persistent mode the Session says until when it sleeps: no row.
		} else if isCodexPlanTool(payload.Name) {
			explanation, plan := codexPlanToolArguments(payload.Arguments)
			b.addPlanUpdate(lineNumber, timestamp, payload.CallID, explanation, plan)
		} else if isCodexExecWrapperTool(payload.Name) {
			b.addCodeCell(lineNumber, timestamp, payload.CallID, payload.Arguments)
		} else if isCodexCodeWaitTool(payload.Name) && b.codeWait(timestamp, payload.CallID, payload.Arguments) {
			// A wait on a known cell carries that cell's end: no row of its own.
		} else if isCodexCommandTool(payload.Name) {
			command := codexExecCommand(payload.Arguments)
			if command != "" {
				b.commandByCall[payload.CallID] = command
				b.addCommandStart(lineNumber, timestamp, payload.CallID, command)
			}
		} else {
			callID := strings.TrimSpace(payload.CallID)
			command := ""
			if sessionID := codexToolSessionID(payload.Arguments); sessionID != "" && callID != "" {
				b.sessionByCall[callID] = sessionID
				if commandCallID := b.commandCallBySession[sessionID]; commandCallID != "" {
					command = b.commandByCall[commandCallID]
				}
			}
			b.addToolStart(lineNumber, timestamp, payload.CallID, payload.Name, payload.Arguments, "running", command)
		}
	case "function_call_output":
		if b.endSleep(payload.CallID) {
			return
		}
		output := codexFunctionOutputText(payload.Output, payload.Content)
		if b.codeOutput(lineNumber, timestamp, payload.CallID, output) {
			return
		}
		if sessionID := b.sessionByCall[strings.TrimSpace(payload.CallID)]; sessionID != "" {
			b.updateSessionCommandOutput(lineNumber, timestamp, sessionID, output)
		}
		b.updateCallOutput(lineNumber, timestamp, payload.CallID, output)
	case "custom_tool_call":
		if payload.Name == "apply_patch" {
			b.addPatchEvent(lineNumber, timestamp, payload.CallID, payload.Input)
		} else if isCodexExecWrapperTool(payload.Name) {
			// The call is complete; the cell it starts runs until its output.
			b.addCodeCell(lineNumber, timestamp, payload.CallID, payload.Input)
		} else {
			b.addToolStart(lineNumber, timestamp, payload.CallID, payload.Name, payload.Input, "done", "")
		}
	case "custom_tool_call_output":
		output := codexFunctionOutputText(payload.Output, payload.Content)
		if b.codeOutput(lineNumber, timestamp, payload.CallID, output) {
			return
		}
		if sessionID := b.sessionByCall[strings.TrimSpace(payload.CallID)]; sessionID != "" {
			b.updateSessionCommandOutput(lineNumber, timestamp, sessionID, output)
		}
		b.updateCallOutput(lineNumber, timestamp, payload.CallID, output)
	case "reasoning":
		b.upsertReasoning(lineNumber, timestamp, codexConversationContentText(payload.Summary), true)
	}
}

// codexClockNamespace is the namespace of Codex's clock tools: "sleep" is how a
// turn waits, in Persistent mode for up to twelve hours at a time. The record
// has its call when it begins and nothing more until it ends.
const (
	codexClockNamespace   = "clock"
	codexPersistentEffort = "persistent"
)

// startSleep notes the running turn's sleep and says whether the turn is in
// Persistent mode.
func (b *codexConversationBuilder) startSleep(timestamp, callID, arguments string) bool {
	b.sleepCall = strings.TrimSpace(callID)
	var input struct {
		DurationMs int64 `json:"duration_ms"`
	}
	since := parseNormalizedCodexTimestamp(normalizeCodexTimestamp(timestamp))
	if !b.activityLifecycle.running() || since.IsZero() || json.Unmarshal([]byte(arguments), &input) != nil || input.DurationMs <= 0 {
		return b.persistent
	}
	b.activityLifecycle.activity.Sleep = &ProviderSleep{
		Since: since.Format(time.RFC3339Nano),
		Until: since.Add(time.Duration(input.DurationMs) * time.Millisecond).Format(time.RFC3339Nano),
	}
	return b.persistent
}

// endSleep wakes the turn if callID is the call it sleeps in, and says whether
// that sleep has no row.
func (b *codexConversationBuilder) endSleep(callID string) bool {
	if b.sleepCall == "" || b.sleepCall != strings.TrimSpace(callID) {
		return false
	}
	b.sleepCall = ""
	if activity := b.activityLifecycle.activity; activity != nil {
		activity.Sleep = nil
	}
	return b.persistent
}

func shouldFinishPendingReasoningForEvent(eventType string) bool {
	switch eventType {
	case "task_started",
		"turn_started",
		"item_started",
		"item_completed",
		"task_complete",
		"turn_complete",
		"turn_aborted",
		"user_message",
		"history_entry",
		"agent_message",
		"exec_command_end",
		"patch_apply_end",
		"plan_update":
		return true
	default:
		return false
	}
}

func (b *codexConversationBuilder) addMessage(lineNumber int, timestamp, role, text string) {
	b.addMessageWithTitle(lineNumber, timestamp, role, text, "")
}

func (b *codexConversationBuilder) markAdmissionDigest(lineNumber int, exact string) {
	id := b.eventID(lineNumber)
	for index := len(b.events) - 1; index >= 0; index-- {
		if b.events[index].ID != id || b.events[index].Kind != "user_message" {
			continue
		}
		b.events[index].AdmissionSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(exact)))
		return
	}
}

func (b *codexConversationBuilder) addHistoryEntry(lineNumber int, timestamp, text string) {
	text = CleanCodexDisplayText(text)
	if text == "" || isTranscriptBoilerplate(text) {
		return
	}
	b.addEvent(CodexConversationEvent{
		ID:        b.eventID(lineNumber),
		Timestamp: timestamp,
		Kind:      "status",
		Title:     "Codex",
		Body:      truncateConversationBody(text),
		Source:    "codex_rollout",
	})
}

// addAssistantForm shows one record of an assistant reply unless it is the
// mirror of the reply the previous record showed (codexAssistantForm), or a
// response item already shown under the same id.
func (b *codexConversationBuilder) addAssistantForm(lineNumber int, timestamp, text, title string, response bool, itemID string) {
	text = CleanCodexDisplayText(text)
	if text == "" || isTranscriptBoilerplate(text) {
		return
	}
	// A reply is its turn and its item: the turn Codex names it under (its
	// item_completed record), else the turn being read. Read again in its
	// turn it shows once; the same id in another turn (a provider that gave
	// two replies one id) is another reply with its own key. The key comes
	// from the reply's own records, never from how much of the file the read
	// holds, so a row keeps its key as the read window moves.
	turn := ""
	if itemID = strings.TrimSpace(itemID); response && itemID != "" {
		turn = b.itemTurns[itemID]
		if turn == "" {
			turn = b.turnID
		}
		place := turn + "\x00" + itemID
		if _, shown := b.assistantItemIDs[place]; shown {
			return
		}
		b.assistantItemIDs[place] = struct{}{}
	}
	if mirror := b.assistantMirror; mirror != nil && mirror.lineNumber == b.previousRecordLine &&
		mirror.response != response && mirror.text == text {
		b.assistantMirror = nil
		return
	}
	before := len(b.events)
	b.addMessageWithTitle(lineNumber, timestamp, "assistant", text, title)
	// A response item's row is keyed by its item id, the id the app-server
	// streamed it under (live text). An event form has no id: its row, and
	// the response mirror after it, stay keyless as they always were, so a
	// row once read never changes what it is named by.
	if response && itemID != "" && len(b.events) > before {
		// A reply whose turn the read cannot name (its turn began before the
		// window and Codex wrote no item_completed for it) has no key: its
		// live text is held back (CodexItemID), never matched by guess.
		if key := CodexStreamKey(turn, itemID); key != "" {
			b.events[len(b.events)-1].StreamKey = key
		} else {
			b.events[len(b.events)-1].CodexItemID = itemID
		}
	}
	b.assistantMirror = &codexAssistantForm{lineNumber: lineNumber, response: response, text: text}
}

// CodexStreamKey is the stream key of a Codex reply: its turn and its item
// id, which the app-server streams it under (live text: codex.MessageKey) and
// the rollout keeps (the turn's records and the response item), as its one
// text block. A provider may give two turns' replies one item id; the turn
// tells them apart. No key without both.
func CodexStreamKey(turnID, itemID string) string {
	turnID, itemID = strings.TrimSpace(turnID), strings.TrimSpace(itemID)
	if turnID == "" || itemID == "" {
		return ""
	}
	return ClaudeStreamKey("codex:"+turnID+"/"+itemID, 1)
}

// codexItemTurnsLimit bounds the item_completed turns kept: each is read by
// the response item written right after it.
const codexItemTurnsLimit = 64

func (b *codexConversationBuilder) addMessageWithTitle(lineNumber int, timestamp, role, text, title string) {
	text = CleanCodexDisplayText(text)
	if text == "" || isTranscriptBoilerplate(text) {
		return
	}
	kind := "assistant_message"
	if role == "user" {
		kind = "user_message"
	}
	b.addEvent(CodexConversationEvent{
		ID:        b.eventID(lineNumber),
		Timestamp: timestamp,
		Kind:      kind,
		Role:      role,
		Title:     cleanConversationText(title),
		Body:      text,
		Source:    "codex_rollout",
	})
}

func isCodexSlashCommandInvocation(value string) bool {
	trimmed := strings.TrimSpace(value)
	if !strings.HasPrefix(trimmed, "/") {
		return false
	}
	if strings.Contains(trimmed, "\n") {
		firstLine, _, _ := strings.Cut(trimmed, "\n")
		trimmed = strings.TrimSpace(firstLine)
	}
	if len(trimmed) < 2 {
		return false
	}
	for index, r := range trimmed[1:] {
		if r == ' ' || r == '\t' {
			return index > 0
		}
		if r == '-' {
			continue
		}
		if r >= 'a' && r <= 'z' {
			continue
		}
		if index > 0 && r >= '0' && r <= '9' {
			continue
		}
		return false
	}
	return true
}

func (b *codexConversationBuilder) addCommandStart(lineNumber int, timestamp, callID, command string) {
	callID = strings.TrimSpace(callID)
	if callID == "" {
		b.addEvent(CodexConversationEvent{
			ID:        b.eventID(lineNumber),
			Timestamp: timestamp,
			Kind:      "command",
			Title:     "Command",
			Command:   cleanConversationText(command),
			Status:    "running",
			Source:    "codex_rollout",
		})
		return
	}
	if _, exists := b.eventByCall[callID]; exists {
		return
	}
	event := CodexConversationEvent{
		ID:        b.eventID(lineNumber),
		Timestamp: timestamp,
		Kind:      "command",
		Title:     "Command",
		Command:   cleanConversationText(command),
		CallID:    callID,
		Status:    "running",
		Source:    "codex_rollout",
	}
	if b.addEvent(event) {
		b.eventByCall[callID] = len(b.events) - 1
	}
}

func (b *codexConversationBuilder) upsertCommandEnd(lineNumber int, timestamp, callID, command string, exitCode int, output string) {
	status := "done"
	title := "Command finished"
	if exitCode != 0 {
		status = "failed"
		title = "Command failed"
	}
	body := codexCommandOutputBody(output)
	if body != "" {
		body = truncateConversationBody(body)
	}
	if index, exists := b.eventByCall[strings.TrimSpace(callID)]; exists && index >= 0 && index < len(b.events) {
		if b.events[index].Kind != "command" {
			return
		}
		b.events[index].Title = title
		b.events[index].Command = cleanConversationText(command)
		b.events[index].ExitCode = &exitCode
		b.events[index].Status = status
		b.events[index].Body = body
		if timestamp != "" {
			b.events[index].endTool(timestamp)
		}
		return
	}
	b.addEvent(CodexConversationEvent{
		ID:        b.eventID(lineNumber),
		Timestamp: timestamp,
		Kind:      "command",
		Title:     title,
		Command:   cleanConversationText(command),
		CallID:    strings.TrimSpace(callID),
		ExitCode:  &exitCode,
		Status:    status,
		Body:      body,
		Source:    "codex_rollout",
	})
}

func (b *codexConversationBuilder) updateCommandOutput(lineNumber int, timestamp, callID, output string) {
	callID = strings.TrimSpace(callID)
	if index, exists := b.eventByCall[callID]; exists && index >= 0 && index < len(b.events) {
		if b.events[index].Kind != "command" {
			return
		}
		body := cleanConversationText(output)
		if sessionID := codexProcessSessionID(body); sessionID != "" {
			b.commandCallBySession[sessionID] = callID
			b.events[index].Status = "running"
			b.events[index].Title = "Command"
			body = codexCommandOutputBody(body)
		} else if exitCode := codexFunctionOutputExitCode(body); exitCode != nil {
			b.events[index].ExitCode = exitCode
			b.events[index].Status = "done"
			b.events[index].Title = "Command finished"
			if *exitCode != 0 {
				b.events[index].Status = "failed"
				b.events[index].Title = "Command failed"
			}
			body = codexCommandOutputBody(body)
			if timestamp != "" {
				b.events[index].endTool(timestamp)
			}
		} else if body != "" {
			status := codexToolOutputStatus(body)
			b.events[index].Status = status
			if status == "failed" {
				b.events[index].Title = "Command failed"
			} else {
				b.events[index].Title = "Command finished"
			}
			if timestamp != "" {
				b.events[index].endTool(timestamp)
			}
		}
		b.events[index].Body = truncateConversationBody(body)
	}
}

func (b *codexConversationBuilder) updateSessionCommandOutput(lineNumber int, timestamp, sessionID, output string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	callID := b.commandCallBySession[sessionID]
	if callID == "" {
		return
	}
	b.updateCommandOutput(lineNumber, timestamp, callID, output)
}

func (b *codexConversationBuilder) upsertWebSearchBegin(lineNumber int, timestamp, callID string) {
	callID = strings.TrimSpace(callID)
	if callID == "" {
		return
	}
	if index, exists := b.eventByCall[callID]; exists && index >= 0 && index < len(b.events) {
		if b.events[index].Kind == "web_search" {
			b.events[index].Status = "running"
			if timestamp != "" {
				b.events[index].endTool(timestamp)
			}
		}
		return
	}
	if b.addEvent(CodexConversationEvent{
		ID:        b.eventID(lineNumber),
		Timestamp: timestamp,
		Kind:      "web_search",
		Title:     "Web Search",
		CallID:    callID,
		Status:    "running",
		Source:    "codex_rollout",
	}) && callID != "" {
		b.eventByCall[callID] = len(b.events) - 1
	}
}

func (b *codexConversationBuilder) upsertWebSearchEnd(lineNumber int, timestamp, callID, query string, action json.RawMessage, status string) {
	callID = strings.TrimSpace(callID)
	body := codexWebSearchDetail(query, action)
	input := codexWebSearchActionText(action)
	status = codexWebSearchStatus(status)
	if callID != "" {
		if index, exists := b.eventByCall[callID]; exists && index >= 0 && index < len(b.events) {
			if b.events[index].Kind == "web_search" {
				b.events[index].Body = truncateConversationBody(body)
				b.events[index].Input = truncateConversationBody(input)
				b.events[index].Status = status
				if timestamp != "" {
					b.events[index].endTool(timestamp)
				}
				return
			}
		}
	}
	if callID == "" && b.isDuplicateRecentWebSearch(timestamp, body, input) {
		return
	}
	if b.addEvent(CodexConversationEvent{
		ID:        b.eventID(lineNumber),
		Timestamp: timestamp,
		Kind:      "web_search",
		Title:     "Web Search",
		Body:      body,
		Input:     input,
		CallID:    callID,
		Status:    status,
		Source:    "codex_rollout",
	}) && callID != "" {
		b.eventByCall[callID] = len(b.events) - 1
	}
}

func (b *codexConversationBuilder) isDuplicateRecentWebSearch(timestamp, body, input string) bool {
	if len(b.events) == 0 {
		return false
	}
	previous := b.events[len(b.events)-1]
	if previous.Kind != "web_search" {
		return false
	}
	if strings.TrimSpace(previous.CallID) == "" {
		return false
	}
	if cleanConversationText(previous.Body) != cleanConversationText(body) ||
		cleanConversationText(previous.Input) != cleanConversationText(input) {
		return false
	}
	previousTimestamp := parseNormalizedCodexTimestamp(previous.Timestamp)
	currentTimestamp := parseNormalizedCodexTimestamp(timestamp)
	if previousTimestamp.IsZero() || currentTimestamp.IsZero() {
		return true
	}
	delta := currentTimestamp.Sub(previousTimestamp)
	if delta < 0 {
		delta = -delta
	}
	return delta <= 2*time.Second
}

func (b *codexConversationBuilder) addPatchEvent(lineNumber int, timestamp, callID, input string) {
	callID = strings.TrimSpace(callID)
	fileChanges := patchFileChanges(input)
	files := patchSurfacesFromChanges(fileChanges)
	title := "Patch"
	if len(files) > 0 {
		title = fmt.Sprintf("Patch %d file", len(files))
		if len(files) > 1 {
			title += "s"
		}
	}
	event := CodexConversationEvent{
		ID:          b.eventID(lineNumber),
		Timestamp:   timestamp,
		Kind:        "patch",
		Title:       title,
		Body:        truncateConversationBody(input),
		Files:       files,
		FileChanges: fileChanges,
		CallID:      callID,
		Source:      "codex_rollout",
	}
	if callID != "" {
		if index, exists := b.eventByCall[callID]; exists && index >= 0 && index < len(b.events) {
			existingID := b.events[index].ID
			b.events[index] = event
			b.events[index].ID = existingID
			b.patchEventSeen = true
			return
		}
	}
	if b.addEvent(event) && callID != "" {
		b.eventByCall[callID] = len(b.events) - 1
	}
	b.patchEventSeen = true
}

func (b *codexConversationBuilder) addExecWrapperCall(lineNumber int, timestamp, callID, input, status string) {
	calls := parseCodexExecWrapper(input)
	if len(calls) == 0 {
		b.addToolStart(lineNumber, timestamp, callID, "tool", input, status, "")
		return
	}
	if len(calls) == 1 {
		b.addNestedCodexToolCall(lineNumber, timestamp, callID, calls[0], input, status)
		return
	}
	names := make([]string, 0, len(calls))
	for _, call := range calls {
		names = append(names, call.Name)
	}
	b.addToolStart(lineNumber, timestamp, callID, "multi:"+strings.Join(names, ","), input, status, "")
}

func (b *codexConversationBuilder) addNestedCodexToolCall(
	lineNumber int,
	timestamp, callID string,
	call nestedCodexToolCall,
	rawInput, status string,
) {
	switch call.Name {
	case "exec_command", "shell_command":
		command := nestedCallCommand(call)
		if command == "" {
			b.addToolStart(lineNumber, timestamp, callID, call.Name, rawInput, status, "")
			return
		}
		b.commandByCall[strings.TrimSpace(callID)] = command
		b.addCommandStart(lineNumber, timestamp, callID, command)
		if status != "" && status != "running" {
			if index, exists := b.eventByCall[strings.TrimSpace(callID)]; exists && index >= 0 && index < len(b.events) {
				b.events[index].Status = status
			}
		}
	case "apply_patch":
		patch := nestedCallPatchText(call)
		if patch == "" {
			b.addToolStart(lineNumber, timestamp, callID, call.Name, rawInput, status, "")
			return
		}
		b.addPatchEvent(lineNumber, timestamp, callID, patch)
	case "update_plan":
		explanation, plan := nestedCallPlan(call)
		if len(plan) == 0 && explanation == "" {
			b.addToolStart(lineNumber, timestamp, callID, call.Name, rawInput, status, "")
			return
		}
		b.addPlanUpdate(lineNumber, timestamp, callID, explanation, plan)
	case "view_image":
		path := nestedCallViewPath(call)
		input := rawInput
		if path != "" {
			encoded, err := json.Marshal(map[string]string{"path": path})
			if err == nil {
				input = string(encoded)
			}
		}
		b.addToolStart(lineNumber, timestamp, callID, call.Name, input, status, "")
	default:
		b.addToolStart(lineNumber, timestamp, callID, call.Name, rawInput, status, "")
	}
}

func (b *codexConversationBuilder) addToolStart(lineNumber int, timestamp, callID, name, input, status, command string) {
	callID = strings.TrimSpace(callID)
	name = cleanToolName(name)
	if name == "" {
		name = "tool"
	}
	input = codexToolPayloadText(input)
	status = cleanConversationText(status)
	if status == "" {
		status = "running"
	}
	if input == "" && command == "" && status == "running" && isConversationToolDisplayOptional(name) {
		return
	}
	event := CodexConversationEvent{
		ID:        b.eventID(lineNumber),
		Timestamp: timestamp,
		Kind:      "tool",
		Title:     "Tool",
		ToolName:  name,
		Input:     input,
		Command:   cleanConversationText(command),
		CallID:    callID,
		Status:    status,
		Source:    "codex_rollout",
	}
	if callID != "" {
		if index, exists := b.eventByCall[callID]; exists && index >= 0 && index < len(b.events) {
			b.events[index].Title = event.Title
			b.events[index].ToolName = event.ToolName
			b.events[index].Input = event.Input
			if event.Command != "" {
				b.events[index].Command = event.Command
			}
			b.events[index].Status = event.Status
			if timestamp != "" {
				b.events[index].endTool(timestamp)
			}
			return
		}
	}
	if b.addEvent(event) && callID != "" {
		b.eventByCall[callID] = len(b.events) - 1
	}
}

func isConversationToolDisplayOptional(name string) bool {
	switch strings.TrimSpace(strings.TrimPrefix(name, "functions.")) {
	case "read_file", "read", "list_files", "list", "glob", "search", "grep":
		return true
	default:
		return false
	}
}

func (b *codexConversationBuilder) updateCallOutput(lineNumber int, timestamp, callID, output string) {
	callID = strings.TrimSpace(callID)
	if callID == "" {
		return
	}
	if index, exists := b.eventByCall[callID]; exists && index >= 0 && index < len(b.events) {
		switch b.events[index].Kind {
		case "command":
			b.updateCommandOutput(lineNumber, timestamp, callID, output)
		case "tool":
			b.events[index].Output = codexToolPayloadText(output)
			b.events[index].Status = codexToolOutputStatus(output)
			if timestamp != "" {
				b.events[index].endTool(timestamp)
			}
		case "patch":
			// Codex renders apply_patch as a file-change cell. The paired
			// custom_tool_call_output is only protocol acknowledgement.
			if timestamp != "" {
				b.events[index].endTool(timestamp)
			}
		}
		return
	}
	output = codexToolPayloadText(output)
	if output == "" {
		return
	}
	exitCode := codexFunctionOutputExitCode(output)
	if codexToolOutputStatus(output) != "failed" && (exitCode == nil || *exitCode == 0) {
		// The result of a call this read never saw (the bounded tail began
		// after it): a row could not say what it did, so one that went well has
		// none. A failure keeps its row.
		return
	}
	b.addEvent(CodexConversationEvent{
		ID:        b.eventID(lineNumber),
		Timestamp: timestamp,
		Kind:      "tool",
		Title:     "Tool output",
		ToolName:  "tool",
		Output:    output,
		CallID:    callID,
		Status:    codexToolOutputStatus(output),
		Source:    "codex_rollout",
	})
}

func (b *codexConversationBuilder) addPlanUpdate(lineNumber int, timestamp, callID, explanation string, plan []CodexPlanStep) {
	explanation = cleanConversationText(explanation)
	steps := make([]CodexPlanStep, 0, len(plan))
	for _, item := range plan {
		step := cleanConversationText(item.Step)
		if step == "" {
			continue
		}
		steps = append(steps, CodexPlanStep{
			Step:   step,
			Status: normalizePlanStepStatus(item.Status),
		})
	}
	if explanation == "" && len(steps) == 0 {
		return
	}

	b.addEvent(CodexConversationEvent{
		ID:          b.eventID(lineNumber),
		Timestamp:   timestamp,
		Kind:        "plan",
		Title:       "Updated Plan",
		Body:        explanation,
		Explanation: explanation,
		Plan:        steps,
		CallID:      strings.TrimSpace(callID),
		Status:      "done",
		Source:      "codex_rollout",
	})
}

func (b *codexConversationBuilder) addStatus(lineNumber int, timestamp, title, body string) {
	b.addStatusWithState(lineNumber, timestamp, title, body, "")
}

// addTurnError shows a turn's error in the chat once per turn: the same
// message on a later turn is that turn's error and shows again.
// addTurnError shows a Codex error. failure is set when the error ends the
// turn: the row then carries it as ProviderError, once per turn, and Brain's
// Chat keeps it as the turn's reply (a refusal, not an answer).
func (b *codexConversationBuilder) addTurnError(lineNumber int, timestamp, message string, failure *ProviderActivityError) {
	message = cleanConversationText(message)
	if message == "" {
		message = "Codex reported an error."
	}
	if b.turnError == message {
		// The turn's end repeating a non-fatal error's words: that row is
		// the turn's failure.
		if failure != nil && !b.turnFailed {
			for index := len(b.events) - 1; index >= 0; index-- {
				if b.events[index].Kind == "status" && b.events[index].Title == "Codex error" {
					b.turnFailed = true
					told := *failure
					b.events[index].ProviderError = &told
					break
				}
			}
		}
		return
	}
	b.turnError = message
	event := CodexConversationEvent{
		ID:        b.eventID(lineNumber),
		Timestamp: timestamp,
		Kind:      "status",
		Title:     "Codex error",
		Body:      message,
		Status:    "failed",
		Source:    "codex_rollout",
	}
	if failure != nil && !b.turnFailed {
		b.turnFailed = true
		told := *failure
		event.ProviderError = &told
	}
	b.addEvent(event)
}

// codexTurnEndError reads the error a turn's end carries: an object with its
// message (and Codex's error info), or a bare message.
func codexTurnEndError(raw json.RawMessage) (message string, info json.RawMessage, failed bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", nil, false
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		text = strings.TrimSpace(text)
		return text, nil, text != ""
	}
	var object struct {
		Message        string          `json:"message"`
		CodexErrorInfo json.RawMessage `json:"codex_error_info"`
	}
	if json.Unmarshal(raw, &object) != nil {
		return "", nil, false
	}
	message = strings.TrimSpace(object.Message)
	if message == "" && len(bytes.TrimSpace(object.CodexErrorInfo)) == 0 {
		return "", nil, false
	}
	return message, object.CodexErrorInfo, true
}

func (b *codexConversationBuilder) addStatusWithState(lineNumber int, timestamp, title, body, status string) {
	title = cleanConversationText(title)
	body = cleanConversationText(body)
	status = cleanConversationText(status)
	if isLowSignalCodexStatus(title, body) {
		return
	}
	key := title + "\x00" + body
	if _, exists := b.seenStatusKeys[key]; exists {
		return
	}
	b.seenStatusKeys[key] = struct{}{}
	b.addEvent(CodexConversationEvent{
		ID:        b.eventID(lineNumber),
		Timestamp: timestamp,
		Kind:      "status",
		Title:     title,
		Body:      body,
		Status:    status,
		Source:    "codex_rollout",
	})
}

func (b *codexConversationBuilder) upsertReasoning(lineNumber int, timestamp, text string, finalize bool) {
	text = CleanCodexDisplayText(text)
	if text == "" || isTranscriptBoilerplate(text) {
		if finalize {
			b.finishPendingReasoning()
		}
		return
	}
	if index := b.pendingReasoningEventIndex(); index >= 0 {
		event := &b.events[index]
		if event.Kind == "commentary" {
			event.Title = "Reasoning"
			if finalize {
				event.Body = text
			} else {
				event.Body = mergeCodexReasoningText(event.Body, text)
			}
			if event.Timestamp == "" {
				event.Timestamp = timestamp
			}
			if finalize {
				event.Status = "done"
				event.Partial = false
				b.pendingReasoningID = ""
			} else {
				event.Status = "running"
				event.Partial = true
			}
			return
		}
	}

	event := CodexConversationEvent{
		ID:        b.eventID(lineNumber),
		Timestamp: timestamp,
		Kind:      "commentary",
		Title:     "Reasoning",
		Body:      text,
		Status:    "running",
		Partial:   !finalize,
		Source:    "codex_rollout",
	}
	if finalize {
		event.Status = "done"
	}
	if b.addEvent(event) && !finalize {
		b.pendingReasoningID = event.ID
	}
	if finalize {
		b.pendingReasoningID = ""
	}
}

func mergeCodexReasoningText(current, incoming string) string {
	current = CleanCodexDisplayText(current)
	incoming = CleanCodexDisplayText(incoming)
	if current == "" || strings.HasPrefix(incoming, current) {
		return incoming
	}
	if incoming == "" || strings.HasPrefix(current, incoming) {
		return current
	}
	return current + "\n\n" + incoming
}

func (b *codexConversationBuilder) finishPendingReasoning() {
	index := b.pendingReasoningEventIndex()
	if index < 0 {
		b.pendingReasoningID = ""
		return
	}
	event := &b.events[index]
	if event.Kind == "commentary" && event.Status == "running" {
		event.Status = "done"
		event.Partial = false
	}
	b.pendingReasoningID = ""
}

func (b *codexConversationBuilder) pendingReasoningEventIndex() int {
	if strings.TrimSpace(b.pendingReasoningID) == "" {
		return -1
	}
	for index := len(b.events) - 1; index >= 0; index-- {
		if b.events[index].ID == b.pendingReasoningID {
			return index
		}
	}
	return -1
}

func (b *codexConversationBuilder) addEvent(event CodexConversationEvent) bool {
	event.Body = normalizeConversationEventBody(event.Kind, event.Body)
	event.Command = truncateRunes(cleanConversationText(event.Command), 800)
	event.ToolName = truncateRunes(cleanToolName(event.ToolName), 120)
	event.Input = truncateConversationBody(event.Input)
	event.Output = truncateConversationBody(event.Output)
	event.Explanation = truncateConversationBody(event.Explanation)
	if isTranscriptBoilerplate(event.Body) {
		event.Body = ""
	}
	if isTranscriptBoilerplate(event.Command) {
		event.Command = ""
	}
	if isTranscriptBoilerplate(event.ToolName) {
		event.ToolName = ""
	}
	if isTranscriptBoilerplate(event.Input) {
		event.Input = ""
	}
	if isTranscriptBoilerplate(event.Output) {
		event.Output = ""
	}
	if isTranscriptBoilerplate(event.Explanation) {
		event.Explanation = ""
	}
	for index := range event.Plan {
		event.Plan[index].Step = truncateRunes(cleanConversationText(event.Plan[index].Step), 240)
		event.Plan[index].Status = normalizePlanStepStatus(event.Plan[index].Status)
	}
	event.Plan = filterVisibleCodexPlanSteps(event.Plan)
	if event.Kind == "" || (event.Body == "" && event.Title == "" && event.Command == "" && event.ToolName == "" && event.Input == "" && event.Output == "" && len(event.Files) == 0 && len(event.FileChanges) == 0 && event.Explanation == "" && len(event.Plan) == 0) {
		return false
	}
	if event.ID == "" {
		event.ID = b.eventID(len(b.events) + 1)
	}
	event.Scripted = event.Kind == "user_message" && b.scripted()
	b.events = append(b.events, event)
	limit := b.maxEvents
	if limit <= 0 {
		limit = maxCodexConversationEvents
	}
	if len(b.events) > limit {
		b.dropped += len(b.events) - limit
		copy(b.events, b.events[len(b.events)-limit:])
		b.events = b.events[:limit]
	}
	b.reindexEvents()
	return true
}

func filterVisibleCodexPlanSteps(steps []CodexPlanStep) []CodexPlanStep {
	if len(steps) == 0 {
		return steps
	}
	out := steps[:0]
	for _, step := range steps {
		if step.Step == "" || isTranscriptBoilerplate(step.Step) {
			continue
		}
		out = append(out, step)
	}
	return out
}

func (b *codexConversationBuilder) reindexEvents() {
	b.eventByCall = map[string]int{}
	for index := range b.events {
		if b.events[index].Seq <= 0 {
			b.events[index].Seq = stableCodexEventSeq(b.events[index].ID, index)
		}
		if callID := strings.TrimSpace(b.events[index].CallID); callID != "" {
			b.eventByCall[callID] = index
		}
	}
}

func stableCodexEventSeq(eventID string, fallbackIndex int) int {
	trimmed := strings.TrimSpace(eventID)
	if trimmed != "" {
		if separator := strings.LastIndex(trimmed, ":"); separator >= 0 && separator+1 < len(trimmed) {
			if value, err := strconv.Atoi(trimmed[separator+1:]); err == nil && value > 0 {
				return value
			}
		}
	}
	return fallbackIndex + 1
}

func (b *codexConversationBuilder) eventID(lineNumber int) string {
	if b.sessionID != "" {
		return fmt.Sprintf("%s:%d", b.sessionID, lineNumber)
	}
	return fmt.Sprintf("%s:%d", b.sourceID, lineNumber)
}

func (b *codexConversationBuilder) conversation() CodexConversation {
	b.flushPendingUserEcho()
	if b.events == nil {
		b.events = []CodexConversationEvent{}
	}
	if b.activityLifecycle.activity != nil && !b.activityLifecycle.running() {
		b.finishPendingReasoning()
	}
	b.reindexEvents()
	events := append(append(make([]CodexConversationEvent, 0, len(b.events)), b.events...), b.codeRunningRows()...)
	for index := range events {
		maskCodexStepSecrets(&events[index])
	}
	return conversationWithActivity(CodexConversation{
		Available:          true,
		Source:             "codex_rollout",
		SessionID:          b.sessionID,
		CWD:                b.cwd,
		Events:             events,
		ProviderActivities: b.providerActivitySnapshots(),
	}, &b.activityLifecycle)
}

// maskCodexStepSecrets hides credentials in what a step shows, its title,
// command, arguments and output, wherever the reader wrote them; what the
// person and the agent said is left as they said it.
func maskCodexStepSecrets(event *CodexConversationEvent) {
	switch event.Kind {
	case "user_message", "assistant_message", "commentary", "reasoning":
		return
	}
	event.Title = MaskSecrets(event.Title)
	event.Body = MaskSecrets(event.Body)
	event.Command = MaskSecrets(event.Command)
	event.Input = MaskSecrets(event.Input)
	event.Output = MaskSecrets(event.Output)
	event.Explanation = MaskSecrets(event.Explanation)
}

func codexConversationContentText(raw json.RawMessage) string {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return ""
	}
	if raw[0] == '"' {
		return CleanCodexDisplayText(jsonString(raw))
	}
	var items []map[string]json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return ""
	}
	var parts []string
	for _, item := range items {
		itemType := jsonString(item["type"])
		switch itemType {
		case "input_text", "output_text", "text", "summary_text":
			if text := CleanCodexDisplayText(jsonString(item["text"])); text != "" {
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

// codexUserInputExactText is a user message's submitted bytes: its one
// input_text exactly as Codex recorded it. Display cleaning (blank-line runs,
// trailing spaces) changes what a person sees, never what they sent. Content
// that is not a single text part keeps the displayed text.
func codexUserInputExactText(raw json.RawMessage, display string) string {
	var items []map[string]json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return display
	}
	exact, texts := "", 0
	for _, item := range items {
		switch jsonString(item["type"]) {
		case "input_text", "text":
			exact = jsonString(item["text"])
			texts++
		}
	}
	if texts != 1 {
		return display
	}
	return exact
}

func codexFunctionOutputText(rawOutput, rawContent json.RawMessage) string {
	if text := codexConversationContentText(rawOutput); text != "" {
		return text
	}
	if text := codexConversationContentText(rawContent); text != "" {
		return text
	}
	if text := codexJSONPayloadText(rawOutput); text != "" {
		return text
	}
	if text := codexJSONPayloadText(rawContent); text != "" {
		return text
	}
	return ""
}

func codexJSONPayloadText(raw json.RawMessage) string {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return ""
	}
	if raw[0] == '"' {
		return cleanConversationText(jsonString(raw))
	}
	var pretty bytes.Buffer
	if json.Indent(&pretty, bytes.TrimSpace(raw), "", "  ") == nil {
		return cleanConversationText(pretty.String())
	}
	return cleanConversationText(string(raw))
}

func codexToolPayloadText(value string) string {
	value = cleanConversationText(value)
	if value == "" {
		return ""
	}
	var pretty bytes.Buffer
	if json.Indent(&pretty, []byte(value), "", "  ") == nil {
		return cleanConversationText(pretty.String())
	}
	return value
}

func codexWebSearchStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "failed", "error":
		return "failed"
	case "running", "in_progress", "in-progress", "inprogress":
		return "running"
	default:
		return "done"
	}
}

func codexErrorAffectsTurnStatus(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return true
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return true
	}
	return !codexErrorInfoContainsNonTurnFatal(value)
}

// codexErrorInfoCode names a codex_error_info value: the string itself, or
// the single key of its object form ({"response_too_many_failed_attempts":…}).
func codexErrorInfoCode(raw json.RawMessage) string {
	var value any
	if json.Unmarshal(bytes.TrimSpace(raw), &value) != nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return typed
	case map[string]any:
		for key := range typed {
			return key
		}
	}
	return ""
}

// codexErrorInfoStatus is the upstream HTTP status a codex_error_info object
// records ({"http_connection_failed":{"http_status_code":502}}), or 0.
func codexErrorInfoStatus(raw json.RawMessage) int {
	var value map[string]struct {
		Status *int `json:"http_status_code"`
	}
	if json.Unmarshal(bytes.TrimSpace(raw), &value) != nil {
		return 0
	}
	for _, detail := range value {
		if detail.Status != nil {
			return *detail.Status
		}
	}
	return 0
}

func firstLine(text string) string {
	text = strings.TrimSpace(text)
	if index := strings.IndexByte(text, '\n'); index >= 0 {
		text = strings.TrimSpace(text[:index])
	}
	return text
}

func codexErrorInfoContainsNonTurnFatal(value any) bool {
	switch typed := value.(type) {
	case string:
		return typed == "thread_rollback_failed" || typed == "active_turn_not_steerable"
	case map[string]any:
		for key, nested := range typed {
			if key == "thread_rollback_failed" || key == "active_turn_not_steerable" {
				return true
			}
			if codexErrorInfoContainsNonTurnFatal(nested) {
				return true
			}
		}
	case []any:
		for _, item := range typed {
			if codexErrorInfoContainsNonTurnFatal(item) {
				return true
			}
		}
	}
	return false
}

func codexRateLimitStatus(raw json.RawMessage) (string, string, bool) {
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", "", false
	}
	var payload struct {
		LimitID              string `json:"limit_id"`
		LimitName            string `json:"limit_name"`
		PlanType             string `json:"plan_type"`
		RateLimitReachedType string `json:"rate_limit_reached_type"`
		Primary              *struct {
			UsedPercent   float64 `json:"used_percent"`
			WindowMinutes *int64  `json:"window_minutes"`
		} `json:"primary"`
		Secondary *struct {
			UsedPercent   float64 `json:"used_percent"`
			WindowMinutes *int64  `json:"window_minutes"`
		} `json:"secondary"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return "", "", false
	}
	reachedType := strings.TrimSpace(payload.RateLimitReachedType)
	if reachedType == "" {
		return "", "", false
	}

	title := codexRateLimitTitle(reachedType)
	parts := []string{}
	if limit := firstNonEmpty(payload.LimitName, payload.LimitID); limit != "" {
		parts = append(parts, "Limit: "+cleanConversationText(limit))
	}
	if plan := cleanConversationText(payload.PlanType); plan != "" {
		parts = append(parts, "Plan: "+plan)
	}
	if payload.Primary != nil {
		parts = append(parts, codexRateLimitWindowText("Primary", payload.Primary.UsedPercent, payload.Primary.WindowMinutes))
	}
	if payload.Secondary != nil {
		parts = append(parts, codexRateLimitWindowText("Secondary", payload.Secondary.UsedPercent, payload.Secondary.WindowMinutes))
	}
	if len(parts) == 0 {
		parts = append(parts, strings.ReplaceAll(reachedType, "_", " "))
	}
	return title, strings.Join(parts, "\n"), true
}

func codexRateLimitTitle(reachedType string) string {
	switch strings.TrimSpace(reachedType) {
	case "workspace_owner_credits_depleted":
		return "Workspace credits depleted"
	case "workspace_member_credits_depleted":
		return "Member credits depleted"
	case "workspace_owner_usage_limit_reached":
		return "Workspace usage limit reached"
	case "workspace_member_usage_limit_reached":
		return "Member usage limit reached"
	default:
		return "Rate limit reached"
	}
}

func codexRateLimitWindowText(label string, usedPercent float64, windowMinutes *int64) string {
	value := fmt.Sprintf("%s window: %.0f%% used", label, usedPercent)
	if windowMinutes != nil && *windowMinutes > 0 {
		value += fmt.Sprintf(" over %dm", *windowMinutes)
	}
	return value
}

func codexWebSearchActionText(action json.RawMessage) string {
	if len(bytes.TrimSpace(action)) == 0 || bytes.Equal(bytes.TrimSpace(action), []byte("null")) {
		return ""
	}
	return codexJSONPayloadText(action)
}

func codexWebSearchDetail(query string, action json.RawMessage) string {
	query = cleanConversationText(query)
	var payload struct {
		Type    string   `json:"type"`
		Query   string   `json:"query"`
		Queries []string `json:"queries"`
		URL     string   `json:"url"`
		Pattern string   `json:"pattern"`
	}
	if len(bytes.TrimSpace(action)) > 0 && json.Unmarshal(action, &payload) == nil {
		switch payload.Type {
		case "search":
			if value := codexWebSearchQuery(payload.Query, payload.Queries); value != "" {
				return value
			}
		case "open_page":
			if url := cleanConversationText(payload.URL); url != "" {
				return url
			}
		case "find_in_page":
			pattern := cleanConversationText(payload.Pattern)
			url := cleanConversationText(payload.URL)
			switch {
			case pattern != "" && url != "":
				return fmt.Sprintf("'%s' in %s", pattern, url)
			case pattern != "":
				return fmt.Sprintf("'%s'", pattern)
			case url != "":
				return url
			}
		default:
			if value := firstNonEmpty(payload.Query, payload.URL, payload.Pattern); value != "" {
				return cleanConversationText(value)
			}
		}
	}
	return query
}

func codexWebSearchQuery(query string, queries []string) string {
	query = cleanConversationText(query)
	if query != "" {
		return query
	}
	first := ""
	for _, item := range queries {
		if first = cleanConversationText(item); first != "" {
			break
		}
	}
	if first == "" {
		return ""
	}
	if len(queries) > 1 {
		return first + " ..."
	}
	return first
}

func codexFunctionOutputExitCode(output string) *int {
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		var value string
		switch {
		case strings.HasPrefix(trimmed, "Exit code:"):
			value = strings.TrimSpace(strings.TrimPrefix(trimmed, "Exit code:"))
		case strings.HasPrefix(trimmed, "Process exited with code "):
			value = strings.TrimSpace(strings.TrimPrefix(trimmed, "Process exited with code "))
		default:
			continue
		}
		if fields := strings.Fields(value); len(fields) > 0 {
			value = fields[0]
		}
		exitCode, err := strconv.Atoi(value)
		if err != nil {
			return nil
		}
		return &exitCode
	}
	return nil
}

func codexProcessSessionID(output string) string {
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		const prefix = "Process running with session ID "
		if !strings.HasPrefix(trimmed, prefix) {
			continue
		}
		value := strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
		if fields := strings.Fields(value); len(fields) > 0 {
			return fields[0]
		}
	}
	return ""
}

func codexToolSessionID(arguments string) string {
	var payload map[string]json.RawMessage
	if json.Unmarshal([]byte(arguments), &payload) != nil {
		return ""
	}
	raw := bytes.TrimSpace(payload["session_id"])
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	if raw[0] == '"' {
		return strings.TrimSpace(jsonString(raw))
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return ""
	}
	switch typed := value.(type) {
	case json.Number:
		return strings.TrimSpace(typed.String())
	case float64:
		return strconv.FormatInt(int64(typed), 10)
	default:
		return strings.TrimSpace(fmt.Sprint(typed))
	}
}

func codexCommandOutputBody(output string) string {
	lines := strings.Split(cleanConversationText(output), "\n")
	bodyLines := lines
	for index, line := range lines {
		if strings.TrimSpace(line) == "Output:" {
			bodyLines = lines[index+1:]
			break
		}
	}
	var kept []string
	for _, line := range bodyLines {
		if isCodexCommandMetadataLine(line) {
			continue
		}
		kept = append(kept, line)
	}
	return cleanConversationText(strings.Join(kept, "\n"))
}

func isCodexCommandMetadataLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, "Chunk ID:") ||
		strings.HasPrefix(trimmed, "Wall time:") ||
		strings.HasPrefix(trimmed, "Process exited with code ") ||
		strings.HasPrefix(trimmed, "Process running with session ID ") ||
		strings.HasPrefix(trimmed, "Original token count:") ||
		strings.HasPrefix(trimmed, "Total output lines:")
}

func codexToolOutputStatus(output string) string {
	normalized := strings.ToLower(cleanConversationText(output))
	switch {
	case normalized == "":
		return "done"
	case strings.Contains(normalized, "failed to parse function arguments"):
		return "failed"
	case strings.HasPrefix(normalized, "script failed"):
		// Codex code mode: the cell (or a wait on one) ended in an error.
		return "failed"
	case strings.HasPrefix(normalized, "error:"):
		return "failed"
	case strings.Contains(normalized, "\nerror:"):
		return "failed"
	case strings.Contains(normalized, "toolcallerror"):
		return "failed"
	default:
		return "done"
	}
}

func isCodexCommandTool(name string) bool {
	normalized := strings.TrimSpace(name)
	normalized = strings.TrimPrefix(normalized, "functions.")
	switch normalized {
	case "exec_command", "shell_command":
		return true
	default:
		return false
	}
}

// isCodexCodeWaitTool reports code mode's wait on a yielded cell.
func isCodexCodeWaitTool(name string) bool {
	return strings.TrimPrefix(strings.TrimSpace(name), "functions.") == "wait"
}

func isCodexPlanTool(name string) bool {
	normalized := strings.TrimSpace(name)
	normalized = strings.TrimPrefix(normalized, "functions.")
	return normalized == "update_plan"
}

func codexPlanToolArguments(arguments string) (string, []CodexPlanStep) {
	var payload struct {
		Explanation string          `json:"explanation"`
		Plan        []CodexPlanStep `json:"plan"`
	}
	if json.Unmarshal([]byte(arguments), &payload) != nil {
		return "", nil
	}
	return payload.Explanation, payload.Plan
}

func normalizePlanStepStatus(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "completed":
		return "completed"
	case "in_progress", "in-progress", "inprogress":
		return "in_progress"
	default:
		return "pending"
	}
}

func cleanToolName(name string) string {
	return truncateRunes(cleanConversationText(name), 120)
}

func normalizeCodexTimestamp(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.Format(time.RFC3339Nano)
		}
	}
	return value
}

func parseNormalizedCodexTimestamp(value string) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

func cleanConversationText(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\n")
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	lines := strings.Split(value, "\n")
	out := make([]string, 0, len(lines))
	blankRun := 0
	for _, line := range lines {
		line = strings.TrimRight(line, " \t")
		if strings.TrimSpace(line) == "" {
			blankRun++
			if blankRun <= 1 {
				out = append(out, "")
			}
			continue
		}
		blankRun = 0
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func isConversationMessageKind(kind string) bool {
	switch strings.TrimSpace(kind) {
	case "user_message", "assistant_message":
		return true
	default:
		return false
	}
}

// normalizeConversationEventBody keeps full cleaned user/assistant prose and
// applies the shared payload bound only to non-message event bodies.
func normalizeConversationEventBody(kind, body string) string {
	if isConversationMessageKind(kind) {
		return cleanConversationText(body)
	}
	return truncateConversationBody(body)
}

func truncateConversationBody(value string) string {
	value = cleanConversationText(value)
	if value == "" {
		return ""
	}
	return truncateRunes(value, maxCodexConversationBody)
}

func isLowSignalCodexStatus(title, body string) bool {
	switch strings.TrimSpace(title) {
	case "Task started":
		return true
	}
	return false
}

const maxCodexHistorySegments = 32

type codexHistorySegment struct {
	path string
	end  int64
}

// consumeCodexHistorySegments feeds the builder the turns a rewound segment
// inherits, oldest first, and returns the marker offset the segment's own
// lines continue from so ids stay unique and ordered across files.
func consumeCodexHistorySegments(builder *codexConversationBuilder, path string, meta codexMeta) int {
	var chain []codexHistorySegment
	current := meta
	for len(chain) < maxCodexHistorySegments && current.HistoryBase != nil {
		basePath, ok := findCodexSegment(path, current.HistoryBase.ThreadID)
		if !ok {
			break
		}
		chain = append(chain, codexHistorySegment{path: basePath, end: current.HistoryBase.EndByteOffset})
		baseMeta, err := readCodexMeta(basePath)
		if err != nil {
			break
		}
		current = baseMeta
	}
	markerBase := 0
	for index := len(chain) - 1; index >= 0; index-- {
		markerBase += consumeCodexSegmentPrefix(builder, chain[index], markerBase)
	}
	return markerBase
}

// findCodexSegment locates the rollout file of one segment by its thread id.
// Segments of a rewound thread live next to each other under sessions/.
func findCodexSegment(activePath, threadID string) (string, bool) {
	if strings.ContainsAny(threadID, `*?[]/\`) {
		return "", false
	}
	normalized := filepath.ToSlash(activePath)
	root := ""
	if index := strings.LastIndex(normalized, "/sessions/"); index >= 0 {
		root = filepath.FromSlash(normalized[:index+len("/sessions")])
	}
	var patterns []string
	if root != "" {
		patterns = append(patterns, filepath.Join(root, "*", "*", "*", "rollout-*"+threadID+".jsonl"))
	}
	patterns = append(patterns, filepath.Join(filepath.Dir(activePath), "rollout-*"+threadID+".jsonl"))
	for _, pattern := range patterns {
		matches, _ := filepath.Glob(pattern)
		sort.Strings(matches)
		for _, match := range matches {
			if match != activePath {
				return match, true
			}
		}
	}
	return "", false
}

func consumeCodexSegmentPrefix(builder *codexConversationBuilder, segment codexHistorySegment, markerBase int) int {
	file, err := os.Open(segment.path)
	if err != nil {
		return 0
	}
	defer file.Close()
	start := int64(0)
	if segment.end > maxCodexConversationRead {
		start = segment.end - maxCodexConversationRead
	}
	if _, err := file.Seek(start, io.SeekStart); err != nil {
		return 0
	}
	reader := bufio.NewReader(io.LimitReader(file, segment.end-start))
	offset := start
	if start > 0 {
		skipped, _ := reader.ReadBytes('\n')
		offset += int64(len(skipped))
	}
	for {
		line, err := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			builder.consumeLine(markerBase+codexConversationLineMarker(offset), line)
		}
		offset += int64(len(line))
		if err != nil {
			break
		}
	}
	builder.flushPendingUserEcho()
	return int(segment.end)
}

// codexSelectionMaxAge bounds how long a selection is reused even while the
// Codex state files look unchanged, so a choice that depended on something the
// signature cannot see (another rollout file's modification time) is revisited.
const codexSelectionMaxAge = 15 * time.Second

type codexSelectionCache struct {
	valid     bool
	signature string
	at        time.Time
	found     bool
	candidate codexTranscriptCandidate
}

// codexStateSignature identifies the state of Codex's thread database: size
// and modification time of the database and its write-ahead log. Codex records
// a new or switched thread there, so while it holds still the selection cannot
// have changed. An unreadable database has no signature and is never cached.
func codexStateSignature() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	db := providerpaths.CodexStateDB(home)
	var parts []string
	for _, path := range []string{db, db + "-wal"} {
		info, err := os.Stat(path)
		if err != nil {
			if path == db {
				return ""
			}
			parts = append(parts, "-")
			continue
		}
		parts = append(parts, fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano()))
	}
	return strings.Join(parts, "|")
}

// selectCodexTranscript is findCodexTranscript with the previous answer reused
// while the thread database is unchanged, the answer is younger than
// codexSelectionMaxAge, and the chosen rollout still exists. An idle Codex pane
// is then polled with a few stat calls instead of forking sqlite3, ps and lsof
// and parsing up to 48 rollout headers twice a second.
func (r *ProviderConversationReader) selectCodexTranscript(worker classifier.Worker, now time.Time) (codexTranscriptCandidate, bool, error) {
	// A Worker Mewla started is bound to its thread, and so to its rollout, the
	// moment Codex announces it: nothing to find, so no guess to get wrong. A
	// bound Worker whose rollout does not exist yet has no turn to show.
	if path := CodexBoundRollout(worker.ID); path != "" {
		info, err := os.Stat(path)
		if err != nil {
			return codexTranscriptCandidate{}, false, nil
		}
		meta, err := cachedCodexMeta(path)
		if err != nil {
			return codexTranscriptCandidate{}, false, nil
		}
		return codexTranscriptCandidate{Meta: meta, Path: path, Updated: info.ModTime()}, true, nil
	}
	// The one case left on discovery is a Codex that Mewla did not start with
	// its own app-server (a session opened by hand): it has no binding, so its
	// rollout is found by its folder, its start and the files it holds open.
	signature := codexStateSignature()
	cache := r.codexSelection
	if cache.valid && signature != "" && signature == cache.signature {
		if age := now.Sub(cache.at); age >= 0 && age < codexSelectionMaxAge {
			if !cache.found {
				codexLookupCost.SelectionHits.Add(1)
				return codexTranscriptCandidate{}, false, nil
			}
			if info, err := os.Stat(cache.candidate.Path); err == nil {
				candidate := cache.candidate
				candidate.Updated = info.ModTime()
				codexLookupCost.SelectionHits.Add(1)
				return candidate, true, nil
			}
		}
	}
	candidate, ok, err := findCodexTranscript(worker, now)
	if err != nil || signature == "" {
		r.codexSelection = codexSelectionCache{}
		return candidate, ok, err
	}
	r.codexSelection = codexSelectionCache{valid: true, signature: signature, at: now, found: ok, candidate: candidate}
	return candidate, ok, nil
}

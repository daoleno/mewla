package brain

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/statedir"
)

const (
	defaultPersonality = "calm, direct, warm, pragmatic"
	worklogDirName     = "worklog"
	policiesDirName    = "policies"
)

type Store struct {
	Root string

	mu sync.Mutex
	// sweptRevision is the engine revision each Work was last projected at
	// by SweepLifecycle (under mu).
	sweptRevision map[string]uint64
	subMu         sync.Mutex
	subs          map[int]chan WorkChange
	nextSub       int
	now           func() time.Time
	timelineCache timelineReadCache
	// standingWork is the Trigger-owned Work check (SetStandingWork).
	standingWork atomic.Value
	turnCache    turnReadCache
	hostTurns    hostTurns
	// chatViews are the threads as their chats show them (chat_cards.go).
	chatViews map[string]*chatView
	// brainRuns says Brain is at work, as the live chat last knew it, and
	// brainRan when it last was; asideUntil is when the rows of a turn whose
	// end is not stored yet come back, in Unix nanoseconds (aside.go).
	brainRuns  bool
	brainRan   time.Time
	asideUntil atomic.Int64

	// workWorkers caches state/work_workers.jsonl (work_workers.go) under its
	// own lock: the snapshot reads it while holding mu.
	workWorkersMu sync.Mutex
	workWorkers   map[string]WorkWorkerRecord

	// things is state/things.json once read (things.go), under its own lock.
	thingsMu sync.Mutex
	things   *thingsFile
	toldMu   sync.Mutex
	told     *toldFile

	// db is state/brain.db: the lifecycle engine's tables, the presentation
	// rows and the timeline (presentation_store.go). presentation is the last
	// committed presentation image, generation the database generation it was
	// read or committed at. rev advances on every write that can change a
	// conversation projection (the presentation rows and timeline, the chat
	// state and the host session binding), so caches and invalidation keys
	// compare a number instead of file times. See Version.
	db              *sql.DB
	presentation    presentationDatabase
	presentationGen int64
	// presentationSeq counts the images the Store has held, so what is derived
	// from an image can be told from what is derived from the next one.
	presentationSeq uint64
	// aliasSnapshot is a deep copy of the committed image taken at the last
	// load, for presentationAliasCheck.
	aliasSnapshot    presentationDatabase
	aliasSnapshotSet bool
	// restedAt is when Works were last put to rest (resting.go).
	restedAt time.Time
	// restingCards are the cards the chat has of resting Works' older results.
	restingCards  restingCards
	lifecycleMemo workResultLifecycleMemo
	// unprojectedMemo is the last unprojected-admission pass, valid while
	// rev has not moved: the reconcile tick asks every few seconds and the
	// answer only changes when the timeline or presentation image does.
	unprojectedMemo unprojectedAdmissionsMemo
	rev             atomic.Uint64

	// fsm is the canonical delegated-Work lifecycle engine (docs/work-lifecycle.md).
	fsm *lifecycle.Engine
	// pending is PendingInputAdmissions' pass over every Work, kept per
	// lifecycle seq.
	pending pendingAdmissions

	// onHostReply hears each Host reply as it first lands in Chat (OnHostReply).
	onHostReply atomic.Pointer[func(HostReply)]
	// onPersonAsk hears each message a person sends Brain as it is admitted
	// (OnPersonAsk); onHostActivated each Host that took its activation
	// (OnHostActivated).
	onPersonAsk     atomic.Pointer[func()]
	onHostActivated atomic.Pointer[func(executorID string)]
	// asks is what Brain needs from the person (asks.go); asksRead lets one
	// read of its replies run at a time.
	asks *asks.Book
	// phoneOffers says which kind of phone data a reply may offer (connect.go).
	phoneOffers atomic.Pointer[PhoneOffers]
	// reactions are the person's emoji on Brain's chat (reactions.go).
	reactions *reactionBook
	asksRead  sync.Mutex
	// personSpoke latches PersonHasSpoken once a person's admission exists.
	personSpoke atomic.Bool

	// presentationFault is an optional Store-scoped fault seam run at the start
	// of every presentation commit. Nil means no fault.
	presentationFault func() error
	// projectBrainInputAdmission is an optional Store-scoped fault seam for the
	// recoverable timeline projection. Nil uses the production append.
	projectBrainInputAdmission func(BrainInputAdmission) error
	// replaceHostBindingWrite is an optional Store-scoped seam used only by
	// ReplaceHostSessionBinding. Nil means writeJSONFile (production default).
	replaceHostBindingWrite func(path string, value any) error
	// seedGates holds back a seeded workspace file (slash path) while its
	// feature is off, so Brain is not told about a feature that is not there.
	seedGates map[string]func() bool
}

// Close releases the Brain database. Call it after all Store users have stopped.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func DefaultRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(statedir.Default(home), "brain"), nil
}

func NewStore(root string) (*Store, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("brain root required")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	store := &Store{
		Root: root,
		subs: map[int]chan WorkChange{},
		now:  time.Now,
	}
	timing := newOpenTiming()
	if err := os.MkdirAll(store.statePath(), 0o700); err != nil {
		return nil, err
	}
	dbPath := filepath.Join(store.statePath(), stateDatabaseName)
	warmDatabaseFile(dbPath)
	timing.lap("warm")
	db, err := openBrainDatabase(dbPath)
	if err != nil {
		return nil, err
	}
	store.db = db
	timing.lap("open")
	image, generation, err := readLiveImage(db, store.nowUTC())
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open Brain presentation database: %w", err)
	}
	store.presentation, store.presentationGen = image, generation
	store.presentationSeq = 1
	timing.lap("image")
	// The canonical delegated-Work lifecycle engine keeps its Event log and
	// Work rows in the same database. Startup reads the current rows
	// directly; reducer determinism remains an audit/test property.
	fsm, err := lifecycle.Open(db)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open work lifecycle engine: %w", err)
	}
	store.fsm = fsm
	timing.lap("lifecycle")
	// The engine shares the Store clock (read dynamically through nowUTC), so
	// supervisor sweeps and event timestamps follow the same time authority.
	fsm.SetNow(store.nowUTC)
	if err := store.ensureFiles(); err != nil {
		return nil, err
	}
	timing.lap("files")
	if store.asks, err = asks.OpenBook(AsksPath(root)); err != nil {
		_ = db.Close()
		return nil, err
	}
	if store.reactions, err = openReactionBook(root); err != nil {
		_ = db.Close()
		return nil, err
	}
	store.readAsks()
	store.readTold()
	if err := store.rebuildFSMProjections(timing); err != nil {
		// Lifecycle already recovered. Derived read-model repair must not
		// prevent the daemon from starting: a stale or historical projection
		// row is not process-fatal.
		logger.Warn("could not repair Lifecycle projections", applog.Err(err))
	}
	logger.Info("Brain store opened", slog.String("stages", timing.String()))
	return store, nil
}

// warmDatabaseFile reads the database and its WAL once, front to back, before
// the store loads them. SQLite reads the image page by page in tree order:
// on a file the kernel has dropped from its cache during a long uptime that
// is a few hundred MB of scattered small reads, 6.6 s against 1.4 s warm on a
// 596 MB brain.db, and the daemon listens only after the load. One
// sequential pass costs 0.2-0.3 s on that file and makes the load a warm one.
// A file that is not there yet is nothing to warm.
func warmDatabaseFile(path string) {
	buf := make([]byte, 4<<20)
	for _, name := range []string{path, path + "-wal"} {
		file, err := os.Open(name)
		if err != nil {
			continue
		}
		for {
			if _, err := file.Read(buf); err != nil {
				break
			}
		}
		_ = file.Close()
	}
}

// openTiming says where a Brain store's open went: the daemon listens only
// after it, so on every restart phones wait for it.
type openTiming struct {
	last  time.Time
	parts []string
}

func newOpenTiming() *openTiming { return &openTiming{last: time.Now()} }

func (t *openTiming) lap(name string) {
	if t == nil {
		return
	}
	now := time.Now()
	t.parts = append(t.parts, name+"="+now.Sub(t.last).Round(10*time.Millisecond).String())
	t.last = now
}

func (t *openTiming) String() string { return strings.Join(t.parts, " ") }

// FSM exposes the canonical Work lifecycle engine for supervisor loops.
func (s *Store) FSM() *lifecycle.Engine {
	return s.fsm
}

func (s *Store) WorkspacePath() string {
	return filepath.Join(s.Root, "workspace")
}

// WorklogPath returns the private Brain Worklog directory for this runtime
// store. It is always derived from the configured Brain workspace so callers
// never resolve Worklog references relative to their project cwd.
func (s *Store) WorklogPath() string {
	if s == nil {
		return ""
	}
	return filepath.Join(s.WorkspacePath(), worklogDirName)
}

// StateDir is the directory holding the Brain chat log and runtime state.
func (s *Store) StateDir() string {
	return s.statePath()
}

func (s *Store) HostSessionPath() string {
	return hostSessionPath(s.Root)
}

func hostSessionPath(root string) string {
	return filepath.Join(root, "state", "host_session.json")
}

// Version is a counter that advances on every write that can change a thread
// conversation projection. Callers use it only as an invalidation key: when it
// is unchanged since they last looked, nothing they derived from the Store has
// changed; canonical content still comes from the normal Store readers after
// it moves. Every writer of those inputs lives in this process (the Store owns
// the database, chat_state.json and host_session.json), so no file is stat'd.
func (s *Store) Version() uint64 {
	if s == nil {
		return 0
	}
	return s.rev.Load()
}

// HostReplacementsPath is an append-only audit log for Brain host replacements.
// One JSON object per line; safe to tail for diagnosing @N → @M session loss.
func (s *Store) HostReplacementsPath() string {
	return filepath.Join(s.statePath(), "host_replacements.jsonl")
}

func (s *Store) ChatStatePath() string {
	return filepath.Join(s.statePath(), "chat_state.json")
}

// HostReplacementEvent is a durable audit record for Host identity and
// foreground-ownership replacement.
type HostReplacementEvent struct {
	At               time.Time `json:"at"`
	Reason           string    `json:"reason"`
	FromID           string    `json:"from_id,omitempty"`
	ToID             string    `json:"to_id,omitempty"`
	FromExecutorID   string    `json:"from_executor_id,omitempty"`
	FromCommand      string    `json:"from_command,omitempty"`
	ResolvedExecutor string    `json:"resolved_executor,omitempty"`
	Detail           string    `json:"detail,omitempty"`
}

// AppendHostReplacement writes one audit line. Failures are non-fatal for callers.
func (s *Store) AppendHostReplacement(event HostReplacementEvent) error {
	if s == nil {
		return fmt.Errorf("brain store is not configured")
	}
	if event.At.IsZero() {
		event.At = time.Now().UTC()
	}
	event.Reason = strings.TrimSpace(event.Reason)
	if event.Reason == "" {
		return fmt.Errorf("host replacement reason required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.statePath(), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(s.HostReplacementsPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(raw, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(s.HostReplacementsPath()))
}

func (s *Store) Snapshot() (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked(nil)
}

func (s *Store) HostSessionID() (string, error) {
	session, err := s.HostSession()
	if err != nil {
		return "", err
	}
	return session.ID, nil
}

type HostSession struct {
	ID                string
	ExecutorID        string
	UpdatedAt         time.Time
	ProviderSessionID string
	TranscriptPath    string
	ProviderDataRoot  string
}

func (s *Store) HostSession() (HostSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readHostSessionLocked()
}

func (s *Store) SetHostSessionID(id string) error {
	return s.SetHostSession(id, "")
}

func (s *Store) SetHostSession(id, executorID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.rev.Add(1)
	id = strings.TrimSpace(id)
	executorID = strings.TrimSpace(executorID)
	if id == "" {
		return writeHostSessionFile(s.HostSessionPath(), hostSessionFile{})
	}
	previous, _ := s.readHostSessionLocked()
	host := hostSessionFile{
		ID:         id,
		ExecutorID: executorID,
		UpdatedAt:  time.Now().UTC(),
	}
	if previous.ID == id {
		host.ProviderSessionID = previous.ProviderSessionID
		host.TranscriptPath = previous.TranscriptPath
		host.ProviderDataRoot = previous.ProviderDataRoot
	}
	return writeHostSessionFile(s.HostSessionPath(), host)
}

// ReplaceHostSessionBinding atomically writes a new host Session together
// with its provider binding in one JSON write. On failure the previous file is
// unchanged (writeAtomic rename).
func (s *Store) ReplaceHostSessionBinding(id, executorID, providerSessionID, transcriptPath, providerDataRoot string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.rev.Add(1)
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("host session id required")
	}
	return s.writeReplaceHostSessionBinding(s.HostSessionPath(), hostSessionFile{
		ID:                id,
		ExecutorID:        strings.TrimSpace(executorID),
		UpdatedAt:         time.Now().UTC(),
		ProviderSessionID: strings.TrimSpace(providerSessionID),
		TranscriptPath:    strings.TrimSpace(transcriptPath),
		ProviderDataRoot:  strings.TrimSpace(providerDataRoot),
	})
}

func (s *Store) writeReplaceHostSessionBinding(path string, value any) error {
	if s != nil && s.replaceHostBindingWrite != nil {
		return s.replaceHostBindingWrite(path, value)
	}
	return writeHostSessionFile(path, value)
}

// SetHostExecutorID is a person's choice of Brain's agent (mewla brain use,
// the app's Switch executor, first run, setup): it is remembered as explicit
// and Mewla never moves Brain off it by itself.
func (s *Store) SetHostExecutorID(executorID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.rev.Add(1)
	if err := setHostExecutorID(s.HostSessionPath(), executorID); err != nil {
		return err
	}
	return markHostExecutorExplicit(hostExecutorExplicitPath(s.Root), executorID)
}

// setImplicitHostExecutorID moves Brain to another agent without recording a
// person's choice, so a later heal may move it again.
func (s *Store) setImplicitHostExecutorID(executorID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.rev.Add(1)
	return setHostExecutorID(s.HostSessionPath(), executorID)
}

// HostExecutorExplicit is the agent a person chose for Brain, or "" when
// Brain's agent was only picked by default. An install that predates the
// record has none, and is treated as picked by default.
func (s *Store) HostExecutorExplicit() string {
	raw, err := os.ReadFile(hostExecutorExplicitPath(s.Root))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func hostExecutorExplicitPath(root string) string {
	return filepath.Join(root, "state", "host_executor_explicit")
}

func markHostExecutorExplicit(path, executorID string) error {
	executorID = strings.TrimSpace(executorID)
	if executorID == "" {
		return nil
	}
	return atomicfile.Write(path, []byte(executorID+"\n"), 0o600)
}

// SaveHostExecutorID is SetHostExecutorID for a Brain root that no running
// daemon owns: first run saves the agent chosen for Brain without opening
// the Store.
func SaveHostExecutorID(root, executorID string) error {
	if err := setHostExecutorID(hostSessionPath(root), executorID); err != nil {
		return err
	}
	return markHostExecutorExplicit(hostExecutorExplicitPath(root), executorID)
}

// LoadHostSession reads the Brain host binding under root without opening
// the Store.
func LoadHostSession(root string) (HostSession, error) {
	return readHostSession(hostSessionPath(root))
}

func setHostExecutorID(path, executorID string) error {
	executorID = strings.TrimSpace(executorID)
	host, err := readHostSession(path)
	if err != nil {
		return err
	}
	next := hostSessionFile{
		ID:         host.ID,
		ExecutorID: executorID,
		UpdatedAt:  time.Now().UTC(),
	}
	if strings.TrimSpace(host.ExecutorID) == executorID || strings.TrimSpace(host.ExecutorID) == "" {
		next.ProviderSessionID = host.ProviderSessionID
		next.TranscriptPath = host.TranscriptPath
		next.ProviderDataRoot = host.ProviderDataRoot
	}
	return writeHostSessionFile(path, next)
}

// SetHostProviderTranscript persists the stable Host Executor Session provider
// transcript identity. Empty values clear the binding.
func (s *Store) SetHostProviderTranscript(providerSessionID, transcriptPath, providerDataRoot string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	host, err := s.readHostSessionLocked()
	if err != nil {
		return err
	}
	if strings.TrimSpace(host.ID) == "" {
		return fmt.Errorf("host session required before binding provider transcript")
	}
	return s.writeHostProviderTranscriptLocked(host, providerSessionID, transcriptPath, providerDataRoot)
}

// Resolution performs provider IO outside the store lock. Re-prove the entire
// binding before committing: both a Host replacement and another native-thread
// resolver can invalidate that observation while it is in flight.
func (s *Store) compareAndSetHostProviderTranscript(expected HostSession, providerSessionID, transcriptPath, providerDataRoot string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	host, err := s.readHostSessionLocked()
	if err != nil {
		return false, err
	}
	if host != expected || host.ID == "" {
		return false, nil
	}
	if host.ProviderSessionID == providerSessionID && host.TranscriptPath == transcriptPath && host.ProviderDataRoot == providerDataRoot {
		return true, nil
	}
	if err := s.writeHostProviderTranscriptLocked(host, providerSessionID, transcriptPath, providerDataRoot); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) writeHostProviderTranscriptLocked(host HostSession, providerSessionID, transcriptPath, providerDataRoot string) error {
	defer s.rev.Add(1)
	return writeHostSessionFile(s.HostSessionPath(), hostSessionFile{
		ID:                host.ID,
		ExecutorID:        host.ExecutorID,
		UpdatedAt:         time.Now().UTC(),
		ProviderSessionID: strings.TrimSpace(providerSessionID),
		TranscriptPath:    strings.TrimSpace(transcriptPath),
		ProviderDataRoot:  strings.TrimSpace(providerDataRoot),
	})
}

func (s *Store) snapshotLocked(workers []WorkerRef) (Snapshot, error) {
	profile, err := s.readProfileLocked()
	if err != nil {
		return Snapshot{}, err
	}
	if workers == nil {
		workers = []WorkerRef{}
	}
	return Snapshot{
		Personality: firstNonEmpty(profile.Personality, defaultPersonality),
		Workers:     workers,
		Workspace:   s.WorkspacePath(),
		WorklogPath: s.WorklogPath(),
		Asks:        s.shownAsks(),
		TakesEmoji:  s.reactions != nil,
		GeneratedAt: time.Now().UTC(),
	}, nil
}

func (s *Store) ensureFiles() error {
	if err := os.MkdirAll(s.statePath(), 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(s.WorkspacePath(), 0o700); err != nil {
		return err
	}
	if err := s.reconcileManagedWorkspace(); err != nil {
		return err
	}
	if err := ensureFile(s.memoryPath(), []byte("# Brain Memory\n\n")); err != nil {
		return err
	}
	if err := s.seedWorkspaceFiles(); err != nil {
		return err
	}
	if err := ensureFile(s.HostSessionPath(), []byte("{}\n")); err != nil {
		return err
	}
	// Seed the history with the binding that exists today.
	s.archiveCurrentHostSession()
	if err := ensureFile(s.ChatStatePath(), []byte("{}\n")); err != nil {
		return err
	}
	profilePath := s.profilePath()
	if _, err := os.Stat(profilePath); errors.Is(err, os.ErrNotExist) {
		profile := profileFile{
			Personality: defaultPersonality,
		}
		return writeJSONFile(profilePath, profile)
	} else if err != nil {
		return err
	}
	return nil
}

func (s *Store) ChatThreadID() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.readChatStateLocked("")
	if err != nil {
		return "", err
	}
	return state.ThreadID, nil
}

func (s *Store) ChatThreadIDs() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.readChatStateLocked("")
	if err != nil {
		return nil, err
	}
	return append([]string(nil), state.ThreadIDs...), nil
}

func (s *Store) HasChatThread(threadID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return false, nil
	}
	state, err := s.loadChatStateLocked("")
	if err != nil {
		return false, err
	}
	for _, known := range state.ThreadIDs {
		if known == threadID {
			return true, nil
		}
	}
	return false, nil
}

type ChatState struct {
	ThreadID  string
	ThreadIDs []string
}

func (s *Store) ChatState(threadID string) (ChatState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readChatStateLocked(threadID)
}

func (s *Store) SetChatState(state ChatState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setChatStateLocked(state)
}

func (s *Store) readChatStateLocked(threadID string) (ChatState, error) {
	return s.loadChatStateLocked(threadID)
}

func (s *Store) loadChatStateLocked(threadID string) (ChatState, error) {
	state, err := s.readChatStateFileLocked()
	if err != nil {
		return ChatState{}, err
	}
	changed := false
	if strings.TrimSpace(state.ThreadID) == "" {
		if strings.TrimSpace(threadID) != "" {
			state.ThreadID = strings.TrimSpace(threadID)
		} else {
			state.ThreadID = newChatThreadID()
		}
		changed = true
	}
	state.ThreadIDs = normalizeUniqueStrings(append(state.ThreadIDs, state.ThreadID))
	if changed {
		if err := s.writeChatStateLocked(state); err != nil {
			return ChatState{}, err
		}
	}
	return state, nil
}

func (s *Store) setChatStateLocked(state ChatState) error {
	previous, err := s.readChatStateFileLocked()
	if err != nil {
		return err
	}
	state.ThreadID = strings.TrimSpace(state.ThreadID)
	if state.ThreadID == "" {
		state.ThreadID = strings.TrimSpace(previous.ThreadID)
	}
	state.ThreadIDs = normalizeUniqueStrings(append(append(append(
		[]string{}, previous.ThreadIDs...), previous.ThreadID), state.ThreadIDs...))
	return s.writeChatStateLocked(state)
}

func (s *Store) statePath() string {
	return filepath.Join(s.Root, "state")
}

func (s *Store) memoryPath() string {
	return filepath.Join(s.WorkspacePath(), "memory.md")
}

func (s *Store) profilePath() string {
	return filepath.Join(s.statePath(), "profile.json")
}

func (s *Store) profileNotesPath() string {
	return filepath.Join(s.WorkspacePath(), "profile.md")
}

func (s *Store) currentPath() string {
	return filepath.Join(s.WorkspacePath(), "current.md")
}

func (s *Store) workspaceInstructionsPath() string {
	return filepath.Join(s.WorkspacePath(), "AGENTS.md")
}

func (s *Store) policiesPath() string {
	return filepath.Join(s.WorkspacePath(), policiesDirName)
}

func (s *Store) policyPath(name string) string {
	return filepath.Join(s.policiesPath(), name)
}

func (s *Store) worklogPath() string {
	return s.WorklogPath()
}

func (s *Store) worklogReadmePath() string {
	return filepath.Join(s.worklogPath(), "README.md")
}

type profileFile struct {
	Personality string `json:"personality"`
}

type hostSessionFile struct {
	ID                string    `json:"id,omitempty"`
	ExecutorID        string    `json:"executor_id,omitempty"`
	UpdatedAt         time.Time `json:"updated_at,omitempty"`
	ProviderSessionID string    `json:"provider_session_id,omitempty"`
	TranscriptPath    string    `json:"transcript_path,omitempty"`
	ProviderDataRoot  string    `json:"provider_data_root,omitempty"`
}

type chatStateFile struct {
	ThreadID  string   `json:"thread_id,omitempty"`
	ThreadIDs []string `json:"thread_ids,omitempty"`
}

func (s *Store) readHostSessionLocked() (HostSession, error) {
	return readHostSession(s.HostSessionPath())
}

func readHostSession(path string) (HostSession, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return HostSession{}, nil
	}
	if err != nil {
		return HostSession{}, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return HostSession{}, nil
	}
	var host hostSessionFile
	if err := json.Unmarshal(raw, &host); err != nil {
		return HostSession{}, err
	}
	return HostSession{
		ID:                strings.TrimSpace(host.ID),
		ExecutorID:        strings.TrimSpace(host.ExecutorID),
		UpdatedAt:         host.UpdatedAt,
		ProviderSessionID: strings.TrimSpace(host.ProviderSessionID),
		TranscriptPath:    strings.TrimSpace(host.TranscriptPath),
		ProviderDataRoot:  strings.TrimSpace(host.ProviderDataRoot),
	}, nil
}

func (s *Store) readChatStateFileLocked() (ChatState, error) {
	raw, err := os.ReadFile(s.ChatStatePath())
	if errors.Is(err, os.ErrNotExist) {
		return ChatState{}, nil
	}
	if err != nil {
		return ChatState{}, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return ChatState{}, nil
	}
	file, err := decodeChatStateFile(raw)
	if err != nil {
		return ChatState{}, err
	}
	return ChatState{
		ThreadID:  strings.TrimSpace(file.ThreadID),
		ThreadIDs: normalizeUniqueStrings(file.ThreadIDs),
	}, nil
}

func decodeChatStateFile(raw []byte) (chatStateFile, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return chatStateFile{}, nil
	}
	if trimmed[0] != '{' {
		return chatStateFile{}, fmt.Errorf("decode Brain chat state: expected a JSON object")
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	var encoded struct {
		ThreadID  json.RawMessage `json:"thread_id"`
		ThreadIDs json.RawMessage `json:"thread_ids"`
	}
	if err := decoder.Decode(&encoded); err != nil {
		return chatStateFile{}, fmt.Errorf("decode Brain chat state: %w", err)
	}
	if trailing := bytes.TrimSpace(trimmed[decoder.InputOffset():]); len(trailing) != 0 {
		return chatStateFile{}, fmt.Errorf("decode Brain chat state: trailing data after JSON object")
	}
	var file chatStateFile
	if encoded.ThreadID != nil {
		if bytes.Equal(bytes.TrimSpace(encoded.ThreadID), []byte("null")) {
			return chatStateFile{}, fmt.Errorf("decode Brain chat state: thread_id must be a JSON string")
		}
		if err := json.Unmarshal(encoded.ThreadID, &file.ThreadID); err != nil {
			return chatStateFile{}, fmt.Errorf("decode Brain chat state: thread_id must be a JSON string: %w", err)
		}
	}
	if encoded.ThreadIDs != nil {
		if bytes.Equal(bytes.TrimSpace(encoded.ThreadIDs), []byte("null")) {
			return chatStateFile{}, fmt.Errorf("decode Brain chat state: thread_ids must be a JSON array of strings")
		}
		var values []json.RawMessage
		if err := json.Unmarshal(encoded.ThreadIDs, &values); err != nil {
			return chatStateFile{}, fmt.Errorf("decode Brain chat state: thread_ids must be a JSON array of strings: %w", err)
		}
		file.ThreadIDs = make([]string, 0, len(values))
		for index, raw := range values {
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				return chatStateFile{}, fmt.Errorf("decode Brain chat state: thread_ids[%d] must be a JSON string", index)
			}
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return chatStateFile{}, fmt.Errorf("decode Brain chat state: thread_ids[%d] must be a JSON string: %w", index, err)
			}
			file.ThreadIDs = append(file.ThreadIDs, value)
		}
	}
	return file, nil
}

func (s *Store) readProfileLocked() (profileFile, error) {
	raw, err := os.ReadFile(s.profilePath())
	if errors.Is(err, os.ErrNotExist) {
		return profileFile{Personality: defaultPersonality}, nil
	}
	if err != nil {
		return profileFile{}, err
	}
	var profile profileFile
	if err := json.Unmarshal(raw, &profile); err != nil {
		return profileFile{}, err
	}
	if strings.TrimSpace(profile.Personality) == "" {
		profile.Personality = defaultPersonality
	}
	return profile, nil
}

func (s *Store) writeChatStateLocked(state ChatState) error {
	defer s.rev.Add(1)
	state.ThreadID = strings.TrimSpace(state.ThreadID)
	if state.ThreadID == "" {
		state.ThreadID = newChatThreadID()
	}
	state.ThreadIDs = normalizeUniqueStrings(append(state.ThreadIDs, state.ThreadID))
	return writeJSONFile(s.ChatStatePath(), chatStateFile{
		ThreadID:  state.ThreadID,
		ThreadIDs: state.ThreadIDs,
	})
}

func normalizeUniqueStrings(values []string) []string {
	out := make([]string, 0, len(values))
	seen := map[string]struct{}{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func newChatThreadID() string {
	return fmt.Sprintf("brain_%d", time.Now().UTC().UnixNano())
}

func ensureFile(path string, initial []byte) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if initial == nil {
		initial = []byte{}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, initial, 0o600)
}

const defaultProfileNotes = `# Brain Profile

Record user-authored preferences, background, and working style here.
`

const defaultCurrentContext = `# Current Brain Context

Active objectives, decisions and next actions needed to resume after a Host change. Work/Event state is authoritative; keep this short and delete finished items.
`

const defaultWorklogReadme = `# Brain Worklog

Private Brain reports, one file per topic (` + "`YYYY-MM-DD-topic.md`" + `). Write one only when the record will be read again; delete records that no longer matter.
`

func writeJSONFile(path string, value any) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeAtomic(path, raw, 0o600)
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(path, data, perm)
}

func syncDirectory(path string) error {
	return atomicfile.SyncDir(path)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

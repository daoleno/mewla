package work

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/lazyre"
)

// Claude Code transcript assumptions (filesystem format, not a public API):
//   - Sessions live at ~/.claude/projects/<cwd-with-/replaced-by->/<sessionId>.jsonl
//   - Filename stem matches sessionId
//   - JSONL records use type user|assistant|system|attachment|... with message.content
//     blocks: text, thinking, tool_use; tool_result appears on subsequent user records
//   - Stable record identity uses uuid; tool_use blocks expose id for call pairing
const (
	claudeConversationSource = "claude_code_transcript"
	maxClaudeConversationAge = 72 * time.Hour
)

type claudeTranscriptCandidate struct {
	ID        string
	CWD       string
	Path      string
	CreatedAt time.Time
	Updated   time.Time
}

func (r *ProviderConversationReader) loadClaudeConversationForWorker(worker classifier.Worker, now time.Time) (CodexConversation, error) {
	if strings.TrimSpace(worker.Cwd) == "" {
		r.resetSource()
		return CodexConversation{
			Available: false,
			Reason:    "missing_cwd",
			Events:    []CodexConversationEvent{},
		}, nil
	}

	candidate, ok, err := findClaudeTranscript(worker, now)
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

	conversation, err := r.loadClaudeConversation(candidate.Path)
	if err != nil {
		return CodexConversation{
			Available: false,
			Reason:    "transcript_malformed",
			Path:      candidate.Path,
			SessionID: candidate.ID,
			CWD:       candidate.CWD,
			Updated:   &candidate.Updated,
			Events:    []CodexConversationEvent{},
		}, nil
	}
	conversation.Available = true
	conversation.Source = claudeConversationSource
	conversation.Path = candidate.Path
	conversation.SessionID = firstNonEmpty(conversation.SessionID, candidate.ID)
	conversation.CWD = firstNonEmpty(conversation.CWD, candidate.CWD)
	conversation.Updated = &candidate.Updated
	if conversation.Events == nil {
		conversation.Events = []CodexConversationEvent{}
	}
	return conversation, nil
}

func (r *ProviderConversationReader) loadClaudeConversation(path string) (CodexConversation, error) {
	return r.loadFileConversationStat(WorkerProviderClaude, path, parseClaudeConversation, claudeTranscriptStat)
}

// ClaudeBoundTranscript is the transcript of the conversation a Claude Worker
// is bound to (the transcript_path its SessionStart hook reported), empty for a
// Worker with no binding. The daemon installs it from the agent events it
// receives; tests leave it unset.
var ClaudeBoundTranscript = func(workerID string) string { return "" }

// claudeKnownTranscript reads the one transcript a Worker is known to have
// without listing a directory: the one its hooks reported, else the one named by
// the session id Mewla launched it with. found is false when neither is known
// or the file is not there yet (Claude writes it on the first prompt).
func claudeKnownTranscript(worker classifier.Worker, configDirs []string, resumeID string) (candidate claudeTranscriptCandidate, known, found bool) {
	paths := []string{}
	if bound := ClaudeBoundTranscript(worker.ID); bound != "" {
		paths = append(paths, bound)
		// The reported path is where the conversation would live for the
		// cwd; a conversation resumed from another folder lives where it was
		// born, so a reported file that is not there is looked for by its id.
		if info, err := os.Stat(bound); err != nil || info.IsDir() {
			id := strings.TrimSuffix(filepath.Base(bound), ".jsonl")
			root := filepath.Dir(filepath.Dir(filepath.Dir(bound)))
			if filepath.Base(filepath.Dir(filepath.Dir(bound))) == "projects" {
				if path, found := claudeConversationTranscript(root, worker.Cwd, id); found {
					paths = append(paths, path)
				}
			}
		}
	} else if resumeID != "" {
		for _, dir := range configDirs {
			for _, cwd := range transcriptCWDCandidates(strings.TrimSpace(worker.Cwd)) {
				paths = append(paths, filepath.Join(claudeProjectDir(dir, cwd), resumeID+".jsonl"))
			}
			// A conversation resumed from another folder stays where it was born.
			if path, found := claudeConversationTranscript(dir, worker.Cwd, resumeID); found {
				paths = append(paths, path)
			}
		}
	}
	if len(paths) == 0 {
		return claudeTranscriptCandidate{}, false, false
	}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			continue
		}
		updated := info.ModTime()
		return claudeTranscriptCandidate{
			ID:        strings.TrimSuffix(filepath.Base(path), ".jsonl"),
			CWD:       strings.TrimSpace(worker.Cwd),
			Path:      path,
			CreatedAt: claudeTranscriptCreatedAt(path, updated),
			Updated:   updated,
		}, true, true
	}
	return claudeTranscriptCandidate{}, true, false
}

func findClaudeTranscript(worker classifier.Worker, now time.Time) (claudeTranscriptCandidate, bool, error) {
	cwd := strings.TrimSpace(worker.Cwd)
	if cwd == "" {
		return claudeTranscriptCandidate{}, false, nil
	}
	resumeID := claudeResumeSessionID(worker.Command)
	configDir, ok, err := claudeWorkerConfigDir(worker)
	if err != nil || !ok {
		return claudeTranscriptCandidate{}, false, err
	}
	// The live process registry is exact and follows in-process session
	// changes (/branch, /resume), which the launch command's --resume cannot.
	owned, ownedFound := claudeTranscriptCandidate{}, false
	if candidate, isOwned, found := claudeProcessOwnedTranscript(worker, configDir); isOwned {
		if found {
			return candidate, true, nil
		}
		owned, ownedFound = candidate, true
	}
	// A transcript Mewla knows by name is read, or waited for, directly. The
	// listing below is for a Claude opened by hand, which names nothing.
	if candidate, known, found := claudeKnownTranscript(worker, []string{configDir}, resumeID); known {
		return candidate, found, nil
	}
	if ownedFound {
		return owned, false, nil
	}

	var candidates []claudeTranscriptCandidate
	for _, candidateCWD := range transcriptCWDCandidates(cwd) {
		projectDir := claudeProjectDir(configDir, candidateCWD)
		entries, err := os.ReadDir(projectDir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return claudeTranscriptCandidate{}, false, err
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
				continue
			}
			path := filepath.Join(projectDir, entry.Name())
			info, err := entry.Info()
			if err != nil {
				continue
			}
			updated := info.ModTime()
			if resumeID == "" && !isClaudeTranscriptFresh(updated, now) {
				continue
			}
			meta, err := readClaudeMeta(path)
			if err != nil {
				continue
			}
			sessionCWD := firstNonEmpty(meta.CWD, candidateCWD)
			if meta.CWD != "" && !pathsEquivalent(meta.CWD, candidateCWD) && !pathsEquivalent(meta.CWD, cwd) {
				continue
			}
			sessionID := firstNonEmpty(meta.SessionID, strings.TrimSuffix(entry.Name(), ".jsonl"))
			createdAt := claudeTranscriptCreatedAt(path, updated)
			candidates = append(candidates, claudeTranscriptCandidate{
				ID:        sessionID,
				CWD:       sessionCWD,
				Path:      path,
				CreatedAt: createdAt,
				Updated:   updated,
			})
		}
	}
	if len(candidates) == 0 {
		return claudeTranscriptCandidate{}, false, nil
	}

	if resumeID != "" {
		matched, ok := matchClaudeTranscriptID(candidates, resumeID)
		return matched, ok, nil
	}

	freshCandidates := freshClaudeTranscriptCandidates(candidates, now)
	if len(freshCandidates) == 0 {
		return claudeTranscriptCandidate{}, false, nil
	}
	// Prefer an unambiguous bind. Never fall back to "newest file in cwd" when
	// multiple sessions exist — that can surface an unrelated conversation.
	if matched, ok := matchClaudeTranscriptToWorkerStart(freshCandidates, worker.StartedAt); ok {
		return matched, true, nil
	}
	if matched, ok := matchClaudeTranscriptToActiveSession(freshCandidates, worker.StartedAt); ok {
		return matched, true, nil
	}
	if worker.StartedAt.IsZero() && len(freshCandidates) == 1 {
		return freshCandidates[0], true, nil
	}
	return claudeTranscriptCandidate{}, false, nil
}

// claudeWorkerConfigDir resolves the Claude config root the Worker's process
// uses. ok=false means it cannot be resolved safely (relative path).
func claudeWorkerConfigDir(worker classifier.Worker) (string, bool, error) {
	configDir := cachedProcessTreeEnvironValue(worker.ProcessID, "CLAUDE_CONFIG_DIR")
	if configDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false, err
		}
		if worker.ProcessID > 0 {
			if processHome := cachedProcessTreeEnvironValue(worker.ProcessID, "HOME"); processHome != "" {
				home = processHome
			}
		}
		configDir = filepath.Join(home, ".claude")
	}
	if !filepath.IsAbs(configDir) {
		// A process-local relative config directory cannot be resolved safely
		// from the daemon's cwd. Never bind another account's HOME transcript.
		return "", false, nil
	}
	return configDir, true, nil
}

// ClaudeLiveSessionTranscript reports the session the Worker's live Claude
// process has registered, when its transcript exists. It follows in-process
// session changes such as /branch.
func ClaudeLiveSessionTranscript(worker classifier.Worker) (sessionID, path string, ok bool) {
	configDir, resolved, err := claudeWorkerConfigDir(worker)
	if err != nil || !resolved {
		return "", "", false
	}
	candidate, owned, found := claudeProcessOwnedTranscript(worker, configDir)
	if !owned || !found || strings.TrimSpace(candidate.ID) == "" {
		return "", "", false
	}
	return candidate.ID, candidate.Path, true
}

// claudeProcessOwnedTranscript binds the transcript named by Claude's process
// registry (<config>/sessions/<pid>.json) for the Worker's live process. The
// start-time heuristic below cannot separate Sessions launched within seconds
// in one cwd; the registry is exact. owned reports a live record for this
// process: its transcript is then the only candidate, even before Claude's
// first write creates it. Registry failures (missing, stale, malformed or
// other-cwd records) are not evidence loss; they leave the heuristic in charge.
func claudeProcessOwnedTranscript(worker classifier.Worker, configDir string) (candidate claudeTranscriptCandidate, owned, found bool) {
	if worker.ProcessID <= 0 {
		return claudeTranscriptCandidate{}, false, false
	}
	record, live, err := claudeProcessRecord(configDir, worker.ProcessID)
	if err != nil || !live || !pathsEquivalent(record.Cwd, worker.Cwd) {
		return claudeTranscriptCandidate{}, false, false
	}
	path, found := claudeConversationTranscript(configDir, record.Cwd, record.SessionID)
	if !found {
		return claudeTranscriptCandidate{}, true, false
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return claudeTranscriptCandidate{}, true, false
	}
	updated := info.ModTime()
	return claudeTranscriptCandidate{
		ID:        record.SessionID,
		CWD:       record.Cwd,
		Path:      path,
		CreatedAt: claudeTranscriptCreatedAt(path, updated),
		Updated:   updated,
	}, true, true
}

func isClaudeTranscriptFresh(updated, now time.Time) bool {
	if updated.IsZero() || now.IsZero() {
		return true
	}
	if updated.After(now.Add(10 * time.Minute)) {
		return true
	}
	return now.Sub(updated) <= maxClaudeConversationAge
}

func freshClaudeTranscriptCandidates(candidates []claudeTranscriptCandidate, now time.Time) []claudeTranscriptCandidate {
	if len(candidates) == 0 {
		return nil
	}
	fresh := make([]claudeTranscriptCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		if isClaudeTranscriptFresh(candidate.Updated, now) {
			fresh = append(fresh, candidate)
		}
	}
	return fresh
}

func matchClaudeTranscriptID(candidates []claudeTranscriptCandidate, sessionID string) (claudeTranscriptCandidate, bool) {
	sessionID = strings.TrimSpace(strings.ToLower(sessionID))
	if sessionID == "" {
		return claudeTranscriptCandidate{}, false
	}
	for _, candidate := range candidates {
		if strings.ToLower(strings.TrimSpace(candidate.ID)) == sessionID ||
			strings.ToLower(strings.TrimSuffix(filepath.Base(candidate.Path), ".jsonl")) == sessionID {
			return candidate, true
		}
	}
	return claudeTranscriptCandidate{}, false
}

func claudeResumeSessionID(command string) string {
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) == 0 {
		return ""
	}
	base := strings.ToLower(filepath.Base(strings.Trim(fields[0], `"'`)))
	base = strings.TrimSuffix(base, ".exe")
	if base != "claude" && base != "cc" && !strings.Contains(base, "claude") {
		return ""
	}
	for index, field := range fields[1:] {
		trimmed := strings.Trim(field, `"'`)
		lower := strings.ToLower(trimmed)
		switch {
		case lower == "resume" || lower == "--resume" || lower == "-r" || lower == "--session-id":
			nextIndex := index + 2
			if nextIndex < len(fields) {
				sessionID := strings.Trim(fields[nextIndex], `"'`)
				if sessionID != "" && !strings.HasPrefix(sessionID, "-") {
					return sessionID
				}
			}
		case strings.HasPrefix(lower, "--resume="), strings.HasPrefix(lower, "--session-id="):
			if idx := strings.Index(trimmed, "="); idx >= 0 {
				return strings.Trim(trimmed[idx+1:], `"'`)
			}
		}
	}
	return ""
}

func matchClaudeTranscriptToWorkerStart(candidates []claudeTranscriptCandidate, startedAt time.Time) (claudeTranscriptCandidate, bool) {
	if startedAt.IsZero() {
		return claudeTranscriptCandidate{}, false
	}
	startedAt = startedAt.UTC()
	minCreatedAt := startedAt.Add(-5 * time.Second)
	maxCreatedAt := startedAt.Add(2 * time.Minute)
	bestIndex := -1
	var bestDelta time.Duration
	for index, candidate := range candidates {
		createdAt := candidate.CreatedAt.UTC()
		if createdAt.IsZero() || createdAt.Before(minCreatedAt) || createdAt.After(maxCreatedAt) {
			continue
		}
		if candidate.Updated.Before(startedAt) {
			continue
		}
		delta := createdAt.Sub(startedAt)
		if delta < 0 {
			delta = -delta
		}
		if bestIndex == -1 || delta < bestDelta ||
			(delta == bestDelta && candidate.Updated.After(candidates[bestIndex].Updated)) {
			bestIndex = index
			bestDelta = delta
		}
	}
	if bestIndex == -1 {
		return claudeTranscriptCandidate{}, false
	}
	// Reject near-ties: two sessions created equally close to StartedAt are ambiguous.
	for index, candidate := range candidates {
		if index == bestIndex {
			continue
		}
		createdAt := candidate.CreatedAt.UTC()
		if createdAt.IsZero() || createdAt.Before(minCreatedAt) || createdAt.After(maxCreatedAt) {
			continue
		}
		delta := createdAt.Sub(startedAt)
		if delta < 0 {
			delta = -delta
		}
		if delta == bestDelta || (delta <= 2*time.Second && bestDelta <= 2*time.Second) {
			return claudeTranscriptCandidate{}, false
		}
	}
	return candidates[bestIndex], true
}

func matchClaudeTranscriptToActiveSession(candidates []claudeTranscriptCandidate, startedAt time.Time) (claudeTranscriptCandidate, bool) {
	if len(candidates) == 0 || startedAt.IsZero() {
		return claudeTranscriptCandidate{}, false
	}
	startedAt = startedAt.UTC()
	minCreatedAt := startedAt.Add(-maxCodexActiveTranscriptStartBackdate)
	maxCreatedAt := startedAt.Add(2 * time.Minute)
	var eligible []claudeTranscriptCandidate
	for _, candidate := range candidates {
		if candidate.Updated.IsZero() || candidate.Updated.Before(startedAt) {
			continue
		}
		createdAt := candidate.CreatedAt.UTC()
		if createdAt.IsZero() || createdAt.Before(minCreatedAt) || createdAt.After(maxCreatedAt) {
			continue
		}
		eligible = append(eligible, candidate)
	}
	if len(eligible) != 1 {
		return claudeTranscriptCandidate{}, false
	}
	return eligible[0], true
}

func claudeTranscriptCreatedAt(path string, fallback time.Time) time.Time {
	file, err := os.Open(path)
	if err != nil {
		return fallback
	}
	defer file.Close()

	reader := bufio.NewReader(file)
	for lineCount := 0; lineCount < 40; lineCount++ {
		line, err := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var envelope struct {
				Timestamp string `json:"timestamp"`
			}
			if json.Unmarshal(line, &envelope) == nil {
				if parsed := parseNormalizedCodexTimestamp(envelope.Timestamp); !parsed.IsZero() {
					return parsed
				}
			}
		}
		if err != nil {
			break
		}
	}
	return fallback
}

func parseClaudeConversation(path string) (CodexConversation, error) {
	conversation, err := parseClaudeConversationEvents(path)
	if err != nil {
		return CodexConversation{}, err
	}
	attachClaudeSubagents(&conversation, path)
	return conversation, nil
}

// parseClaudeConversationEvents answers what parseClaudeConversationFull
// would, but a transcript that only grew since the last parse costs the bytes
// it grew by: see claude_incremental.go.
func parseClaudeConversationEvents(path string) (CodexConversation, error) {
	return parseClaudeConversationIncremental(path)
}

// parseClaudeConversationFull is the definition of the answer: two passes over
// the whole file. The incremental parse reaches the same answer from less, and
// the tests hold it to this one.
func parseClaudeConversationFull(path string) (CodexConversation, error) {
	builder := newClaudeConversationBuilder(strings.TrimSuffix(filepath.Base(path), ".jsonl"))
	abandoned, err := claudeAbandonedRecords(path)
	if err != nil {
		return CodexConversation{}, err
	}
	builder.abandoned = abandoned
	if err := consumeClaudeJSONL(path, builder.consumeLine); err != nil {
		return CodexConversation{}, err
	}
	if builder.supportedRecords == 0 {
		return CodexConversation{}, fmt.Errorf("claude transcript has no supported records")
	}
	return builder.conversation(), nil
}

func consumeClaudeJSONL(path string, consume func(int, []byte)) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	// A transcript is read front to back; a large buffer keeps that to a read
	// per megabyte instead of one per 4 KiB.
	reader := bufio.NewReaderSize(file, claudeReadBuffer)
	lineNumber := 0
	for {
		line, err := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			lineNumber++
			consume(lineNumber, line)
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

// claudeReadBuffer is the read size of a sequential pass over a transcript.
const claudeReadBuffer = 1 << 20

// consumeClaudeLines feeds the non-blank lines of data to consume, numbering
// them from firstLine like consumeClaudeJSONL numbers a whole file.
func consumeClaudeLines(data []byte, firstLine int, consume func(int, []byte)) {
	lineNumber := firstLine - 1
	for len(data) > 0 {
		end := bytes.IndexByte(data, '\n')
		line := data
		if end >= 0 {
			line, data = data[:end+1], data[end+1:]
		} else {
			data = nil
		}
		if len(bytes.TrimSpace(line)) > 0 {
			lineNumber++
			consume(lineNumber, line)
		}
	}
}

type claudeConversationBuilder struct {
	sourceID         string
	sessionID        string
	cwd              string
	supportedRecords int
	events           []CodexConversationEvent
	eventByCall      map[string]int
	// apiError is the provider failure of the record being consumed; the
	// events it adds carry it as ProviderError.
	apiError          *ProviderActivityError
	activityLifecycle providerActivityLifecycle
	// denialKind is the toolDenialKind of the record being read: its tool
	// results are calls that were refused.
	denialKind string
	// pendingChoiceCalls are AskUserQuestion calls without a result yet.
	pendingChoiceCalls []string
	// pendingTaskTurn holds the activity a task notification would open. It
	// starts only once the provider actually answers with an assistant record.
	pendingTaskTurn claudePendingTaskTurn
	// abandoned holds the uuids of records on branches Claude left behind when
	// the user rewound to an earlier prompt. They stay in the file but are no
	// longer part of the conversation.
	abandoned map[string]struct{}
	// backgroundCalls are the calls whose work goes on after their result, by
	// task id (claude_background.go).
	backgroundCalls map[string]claudeBackgroundCall
	// silentCalls are the calls that make no row (claudeSilentTools).
	silentCalls map[string]bool
	// personCommand is the event of the last command the person ran with "!".
	personCommand string
	// sidechain reads a subagent's own transcript, whose every record is marked
	// isSidechain; the main conversation leaves those records out.
	sidechain bool
	// firstTimestamp and lastTimestamp bracket a sidechain's records.
	firstTimestamp string
	lastTimestamp  string
	// textBlocks counts the text blocks seen per API message id.
	textBlocks map[string]int
	// evicted counts the oldest events compactEvents dropped from a builder
	// that keeps consuming a growing transcript.
	evicted int
	// compactedAt is the timestamp of the newest compact_boundary record;
	// compactFailedAt that of the newest failed /compact, compactFailure its
	// output.
	compactedAt     string
	compactFailedAt string
	compactFailure  string
	// scripted is set while the record being read was written by a Claude a
	// program started (transcript_launch.go).
	scripted bool
}

type claudePendingTaskTurn struct {
	id        string
	startedAt string
}

func newClaudeConversationBuilder(sourceID string) *claudeConversationBuilder {
	return &claudeConversationBuilder{
		sourceID:    strings.TrimSpace(sourceID),
		eventByCall: map[string]int{},
	}
}

func isSupportedClaudeRecordType(recordType string) bool {
	switch strings.ToLower(strings.TrimSpace(recordType)) {
	case "user", "assistant", "system", "attachment", "permission-mode",
		"file-history-snapshot", "last-prompt", "mode", "progress", "queue-operation":
		return true
	default:
		return false
	}
}

func (b *claudeConversationBuilder) consumeLine(lineNumber int, line []byte) {
	var envelope struct {
		Type        string `json:"type"`
		Subtype     string `json:"subtype"`
		Operation   string `json:"operation"`
		UUID        string `json:"uuid"`
		Timestamp   string `json:"timestamp"`
		SessionID   string `json:"sessionId"`
		SessionID2  string `json:"session_id"`
		CWD         string `json:"cwd"`
		IsMeta      bool   `json:"isMeta"`
		IsSidechain bool   `json:"isSidechain"`
		TurnOrigin  string `json:"turnOrigin"`
		// Entrypoint says how the Claude that wrote the record was started.
		Entrypoint string `json:"entrypoint"`
		// PromptSource "queued" marks a user record of a prompt Claude took
		// while busy; it carries the queued prompt's bare paste envelope.
		PromptSource string `json:"promptSource"`
		// IsCompactSummary marks the summary Claude writes to open a compacted
		// conversation; it is a user-role record the person did not type.
		IsCompactSummary bool `json:"isCompactSummary"`
		Origin           struct {
			Kind string `json:"kind"`
		} `json:"origin"`
		Attachment    json.RawMessage `json:"attachment"`
		ToolUseResult json.RawMessage `json:"toolUseResult"`
		// ToolDenialKind is set on the result record of a tool call that was
		// refused ("user-rejected", "permission-rule"): the structured fact
		// that the call did not run because it was not allowed.
		ToolDenialKind string `json:"toolDenialKind"`
		// Claude Code writes a provider/transport failure as a synthetic
		// assistant record: isApiErrorMessage, an error category and, when
		// known, the upstream status.
		// ThinkingDisplay "updates" marks a record whose non-empty thinking
		// text Claude Code prints in its terminal as a "●" line.
		ThinkingDisplay   string `json:"thinkingDisplay"`
		IsAPIErrorMessage bool   `json:"isApiErrorMessage"`
		Error             string `json:"error"`
		APIErrorStatus    int    `json:"apiErrorStatus"`
		// A system local_command record is the outcome of a slash command
		// Claude ran itself (/compact): its name, how it ended, and its
		// output as the content.
		CommandRun struct {
			Command string `json:"command"`
		} `json:"commandRun"`
		CommandOutcome struct {
			Kind string `json:"kind"`
		} `json:"commandOutcome"`
		Content json.RawMessage `json:"content"`
		Message struct {
			ID         string          `json:"id"`
			Role       string          `json:"role"`
			Model      string          `json:"model"`
			Content    json.RawMessage `json:"content"`
			StopReason string          `json:"stop_reason"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &envelope) != nil {
		return
	}
	if !isSupportedClaudeRecordType(envelope.Type) {
		return
	}
	b.supportedRecords++
	b.scripted = claudeProgramEntrypoints[envelope.Entrypoint]
	if b.sessionID == "" {
		b.sessionID = firstNonEmpty(envelope.SessionID, envelope.SessionID2, b.sourceID)
	}
	if b.cwd == "" {
		b.cwd = strings.TrimSpace(envelope.CWD)
	}
	// Keep provider-internal linkage/metadata out of the shared conversation:
	// parentUuid, toolUseResult, attachments, permission mode, sidechains, etc.
	if envelope.IsSidechain != b.sidechain {
		return
	}
	if b.sidechain {
		if stamp := normalizeCodexTimestamp(envelope.Timestamp); stamp != "" {
			if b.firstTimestamp == "" {
				b.firstTimestamp = stamp
			}
			b.lastTimestamp = stamp
		}
	}
	if _, left := b.abandoned[envelope.UUID]; left && envelope.UUID != "" {
		return
	}
	timestamp := normalizeCodexTimestamp(envelope.Timestamp)
	recordID := firstNonEmpty(strings.TrimSpace(envelope.UUID), fmt.Sprintf("line-%d", lineNumber))

	switch envelope.Type {
	case "user":
		if envelope.IsMeta {
			return
		}
		if claudeInterruptMarker(envelope.Message.Content) {
			// Claude records Esc as a user-shaped line. It is the end of the
			// turn the person stopped, not a prompt: it neither shows as one
			// nor opens a turn that would never finish.
			b.activityLifecycle.settle("", ProviderActivityInterrupted, timestamp)
			return
		}
		if b.consumePersonCommand(lineNumber, recordID, timestamp, envelope.Message.Content) {
			return
		}
		activityID := providerActivityID(firstNonEmpty(b.sessionID, b.sourceID), recordID, lineNumber)
		// A compaction's summary carries the origin of the turn it lands in and
		// is no notice of it: it stays in the conversation. A turn compacted
		// before its first reply is still dated and named from the summary,
		// which Brain's delivery of events taken meanwhile holds to.
		if envelope.IsCompactSummary {
			if strings.TrimSpace(envelope.TurnOrigin) == "task_notification" && !b.activityLifecycle.running() {
				b.pendingTaskTurn = claudePendingTaskTurn{id: activityID, startedAt: timestamp}
			}
		} else if b.consumeTaskNotification(timestamp, envelope.Origin.Kind, envelope.TurnOrigin, envelope.Message.Content) {
			if !b.activityLifecycle.running() {
				b.pendingTaskTurn = claudePendingTaskTurn{id: activityID, startedAt: timestamp}
			}
			return
		}
		origin := ""
		if envelope.IsCompactSummary {
			origin = ConversationOriginProvider
		}
		b.denialKind = strings.TrimSpace(envelope.ToolDenialKind)
		pastedInput := claudePastedInput
		if envelope.PromptSource == claudeQueuedPromptSource {
			pastedInput = claudeQueuedPastedInput
		}
		consumed := b.consumeUserContent(lineNumber, recordID, timestamp, origin, envelope.Message.Content, envelope.ToolUseResult, pastedInput)
		b.denialKind = ""
		// The summary of a compaction is Claude's, not a prompt: it opens no
		// turn. A /compact the person sent gets no reply, so a turn it opened
		// would run until the next message; a turn compacted on its way keeps
		// running from its own prompt.
		if consumed && !envelope.IsCompactSummary &&
			!b.activityLifecycle.running() {
			b.pendingTaskTurn = claudePendingTaskTurn{}
			b.activityLifecycle.start(activityID, timestamp)
		}
	case "assistant":
		if pending := b.pendingTaskTurn; pending.id != "" {
			b.pendingTaskTurn = claudePendingTaskTurn{}
			if !b.activityLifecycle.running() {
				b.activityLifecycle.start(pending.id, pending.startedAt)
			}
		}
		if envelope.IsAPIErrorMessage {
			b.apiError = &ProviderActivityError{
				Code:       envelope.Error,
				HTTPStatus: envelope.APIErrorStatus,
				Message:    claudeAPIErrorText(envelope.Message.Content),
			}
		}
		if !claudeFillerReply(envelope.Message.Model, envelope.Message.Content) {
			b.consumeAssistantContent(lineNumber, recordID, timestamp, envelope.ThinkingDisplay, envelope.Message.ID, envelope.Message.Content)
		}
		if apiError := b.apiError; apiError != nil {
			b.apiError = nil
			// The error record ends Claude's turn whatever its stop reason.
			b.activityLifecycle.settle("", ProviderActivityCompleted, timestamp)
			b.activityLifecycle.recordError(timestamp, *apiError, true)
		} else if !claudeAssistantRecordContinuesTurn(
			envelope.Message.StopReason,
			envelope.Message.Content,
		) {
			b.activityLifecycle.settle("", ProviderActivityCompleted, timestamp)
		}
	case "queue-operation":
		// A background task's end is queued the moment it comes, however long
		// Claude is busy before it is told.
		if envelope.Operation == "enqueue" {
			b.consumeTaskNotification(timestamp, "", "", envelope.Content)
		}
	case "attachment":
		// A notification delivered mid-turn rides along with the running turn;
		// it never opens activity of its own.
		b.consumeTaskNotificationAttachment(lineNumber, recordID, timestamp, envelope.Attachment)
	case "system":
		// Claude marks the start of a compacted conversation; the record
		// itself stays off the shared conversation surface.
		if envelope.Subtype == "compact_boundary" && timestamp != "" {
			b.compactedAt = timestamp
		}
		if envelope.Subtype == "local_command" && envelope.CommandRun.Command == "compact" &&
			envelope.CommandOutcome.Kind == "failed" && timestamp != "" {
			b.compactFailedAt = timestamp
			b.compactFailure = claudeLocalCommandOutput(envelope.Content)
		}
	default:
		// Skip permission-mode/file-history-snapshot and other
		// provider-internal records from the shared conversation surface.
	}
}

// claudeFillerReply reports the words Claude Code writes as the model's when a
// turn needed none ("No response requested." after a resume).
func claudeFillerReply(model string, raw json.RawMessage) bool {
	if model != "<synthetic>" {
		return false
	}
	text, ok := claudeUserPlainText(raw)
	return ok && strings.TrimSpace(text) == "No response requested."
}

// claudeAPIErrorText is the first line of the error record's own text.
func claudeAPIErrorText(raw json.RawMessage) string {
	if text, ok := claudeUserPlainText(raw); ok {
		return firstLine(text)
	}
	return ""
}

func claudeAssistantRecordContinuesTurn(stopReason string, raw json.RawMessage) bool {
	stopReason = strings.ToLower(strings.TrimSpace(stopReason))
	if stopReason == "max_tokens" || stopReason == "stop_sequence" {
		// Unlike Claude's progressive end_turn projection, these stop reasons are
		// authoritative terminal facts even when the final record only contains
		// thinking. Waiting for a later text row would leave Working stale.
		return false
	}
	if stopReason != "end_turn" {
		return true
	}
	var items []claudeContentBlock
	if json.Unmarshal(raw, &items) != nil {
		return false
	}
	for _, item := range items {
		if strings.EqualFold(strings.TrimSpace(item.Type), "text") && strings.TrimSpace(item.Text) != "" {
			return false
		}
	}
	// Claude writes thinking and text blocks as separate records. A terminal
	// stop reason on a thinking-only record still has visible content to come.
	return true
}

func (b *claudeConversationBuilder) consumeUserContent(lineNumber int, recordID, timestamp, origin string, raw, toolUseResult json.RawMessage, pastedInput func(string) (string, bool)) bool {
	if len(bytes.TrimSpace(raw)) == 0 {
		return false
	}
	if raw[0] == '"' {
		var text string
		if json.Unmarshal(raw, &text) == nil {
			b.addUserMessage(lineNumber, recordID, 0, timestamp, origin, text, pastedInput)
			return claudeVisibleUserText(text)
		}
		return false
	}
	var items []claudeContentBlock
	if json.Unmarshal(raw, &items) != nil {
		return false
	}
	hasUserText := false
	textIndex := 0
	toolUseResults := claudeToolUseResults(raw, toolUseResult)
	for index, item := range items {
		switch strings.ToLower(strings.TrimSpace(item.Type)) {
		case "text":
			textIndex++
			b.addUserMessage(lineNumber, recordID, textIndex, timestamp, origin, item.Text, pastedInput)
			hasUserText = hasUserText || claudeVisibleUserText(item.Text)
		case "tool_result":
			b.settleChoice(item.ToolUseID, toolUseResults[strings.TrimSpace(item.ToolUseID)], item.IsError)
			if b.silentCalls[strings.TrimSpace(item.ToolUseID)] {
				continue
			}
			if !item.IsError && b.leaveRunning(item.ToolUseID, timestamp, toolUseResults[strings.TrimSpace(item.ToolUseID)]) {
				continue
			}
			output := claudeContentText(item.Content)
			if !item.IsError && b.modelResult(item.ToolUseID, toolUseResults[strings.TrimSpace(item.ToolUseID)]) {
				output = ""
			}
			if item.IsError {
				if output == "" {
					output = "Tool failed"
				}
				b.updateToolResult(lineNumber, recordID, index, timestamp, item.ToolUseID, output, true)
			} else {
				b.updateToolResult(lineNumber, recordID, index, timestamp, item.ToolUseID, output, false)
				b.settleFileChange(item.ToolUseID, toolUseResults[strings.TrimSpace(item.ToolUseID)])
			}
		}
	}
	return hasUserText
}

// consumeTaskNotification reads a provider background-task notification: it
// settles the call that started the task and makes no event of its own. Claude
// marks these records with origin.kind "task-notification"; records without
// origin fall back to the strict block parser. Human-origin input (including a
// pasted notification) stays a user message.
func (b *claudeConversationBuilder) consumeTaskNotification(timestamp, originKind, turnOrigin string, raw json.RawMessage) bool {
	originKind = strings.ToLower(strings.TrimSpace(originKind))
	if originKind == "human" {
		return false
	}
	text, ok := claudeUserPlainText(raw)
	if !ok {
		return false
	}
	notifications, parsed := ParseTaskNotifications(text)
	if !parsed {
		// A structurally marked notification in an unknown shape still is not
		// user input.
		return originKind == "task-notification" || strings.TrimSpace(turnOrigin) == "task_notification"
	}
	for _, notification := range notifications {
		b.settleNotification(notification, timestamp)
	}
	return true
}

// consumeTaskNotificationAttachment projects what Claude delivered into an
// already running turn: queued task notifications, and the person's own prompt
// when Claude absorbed it mid-turn. A prompt taken that way is recorded only as
// this attachment, never as a later user record, so without projecting it a
// message sent while Claude was busy would never show up in the conversation.
func (b *claudeConversationBuilder) consumeTaskNotificationAttachment(lineNumber int, recordID, timestamp string, raw json.RawMessage) {
	var attachment struct {
		Type        string          `json:"type"`
		CommandMode string          `json:"commandMode"`
		Prompt      json.RawMessage `json:"prompt"`
		Origin      struct {
			Kind string `json:"kind"`
		} `json:"origin"`
	}
	if json.Unmarshal(raw, &attachment) != nil || attachment.Type != "queued_command" {
		return
	}
	if attachment.CommandMode == "task-notification" || attachment.Origin.Kind == "task-notification" {
		b.consumeTaskNotification(timestamp, "task-notification", "", attachment.Prompt)
		return
	}
	if attachment.Origin.Kind != "human" || attachment.CommandMode != "prompt" {
		return
	}
	if text, ok := claudeUserPlainText(attachment.Prompt); ok {
		b.addUserMessage(lineNumber, recordID, 0, timestamp, "", text, claudeQueuedPastedInput)
	}
}

// claudeUserPlainText returns the text of a user record made only of text
// content (a string, or text blocks). Tool results disqualify the record.
func claudeUserPlainText(raw json.RawMessage) (string, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "", false
	}
	if raw[0] == '"' {
		var text string
		return text, json.Unmarshal(raw, &text) == nil
	}
	var items []claudeContentBlock
	if json.Unmarshal(raw, &items) != nil || len(items) == 0 {
		return "", false
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		if !strings.EqualFold(strings.TrimSpace(item.Type), "text") {
			return "", false
		}
		parts = append(parts, item.Text)
	}
	return strings.Join(parts, "\n"), true
}

func claudeVisibleUserText(text string) bool {
	text = CleanCodexDisplayText(text)
	return text != "" && !isTranscriptBoilerplate(text)
}

func (b *claudeConversationBuilder) consumeAssistantContent(lineNumber int, recordID, timestamp, thinkingDisplay, messageID string, raw json.RawMessage) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return
	}
	if raw[0] == '"' {
		var text string
		if json.Unmarshal(raw, &text) == nil {
			b.addMessage(lineNumber, recordID, 0, timestamp, "assistant", "", text)
		}
		return
	}
	var items []claudeContentBlock
	if json.Unmarshal(raw, &items) != nil {
		return
	}
	textIndex := 0
	thinkingIndex := 0
	toolIndex := 0
	for _, item := range items {
		switch strings.ToLower(strings.TrimSpace(item.Type)) {
		case "thinking":
			thinkingIndex++
			b.addThinking(lineNumber, recordID, thinkingIndex, timestamp, item.Thinking, thinkingDisplay == claudeThinkingDisplayUpdates)
		case "text":
			textIndex++
			before := len(b.events)
			b.addMessage(lineNumber, recordID, textIndex, timestamp, "assistant", "", item.Text)
			b.keyStreamedText(messageID, before)
		case "tool_use":
			toolIndex++
			b.addToolUse(lineNumber, recordID, toolIndex, timestamp, item)
		}
	}
}

// keyStreamedText names the text block an assistant record just added by the
// API message it came in and its place among that message's text blocks
// (Claude writes one record per block, in order), the key Brain Chat's live
// text gives the same block while it streams.
func (b *claudeConversationBuilder) keyStreamedText(messageID string, before int) {
	messageID = strings.TrimSpace(messageID)
	if messageID == "" {
		return
	}
	if b.textBlocks == nil {
		b.textBlocks = map[string]int{}
	}
	b.textBlocks[messageID]++
	if len(b.events) > before {
		b.events[len(b.events)-1].StreamKey = ClaudeStreamKey(messageID, b.textBlocks[messageID])
	}
}

// ClaudeStreamKey is the stream key of a reply's text block: the API message
// id and the block's place among its text blocks, from 1.
func ClaudeStreamKey(messageID string, ordinal int) string {
	return fmt.Sprintf("%s:%d", strings.TrimSpace(messageID), ordinal)
}

type claudeContentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Name      string          `json:"name"`
	ID        string          `json:"id"`
	Input     json.RawMessage `json:"input"`
	Content   json.RawMessage `json:"content"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
}

func (b *claudeConversationBuilder) addMessage(lineNumber int, recordID string, index int, timestamp, role, origin, text string) {
	b.addNativeMessage(lineNumber, recordID, index, timestamp, role, origin, text, claudePastedInput)
}

// addUserMessage records a user input whose paste envelope has the form
// pastedInput decodes; each Claude record kind has its own exact form.
func (b *claudeConversationBuilder) addUserMessage(lineNumber int, recordID string, index int, timestamp, origin, text string, pastedInput func(string) (string, bool)) {
	b.addNativeMessage(lineNumber, recordID, index, timestamp, "user", origin, text, pastedInput)
}

func (b *claudeConversationBuilder) addNativeMessage(lineNumber int, recordID string, index int, timestamp, role, origin, text string, pastedInput func(string) (string, bool)) {
	exact := text
	text = CleanCodexDisplayText(text)
	if text == "" || isTranscriptBoilerplate(text) {
		return
	}
	inner, pasted := "", false
	if role == "user" {
		inner, pasted = pastedInput(exact)
		// Visibility is decided on the native wrapped bytes above; the paste
		// envelope itself is transport, so show only what the user submitted.
		if display := cleanConversationText(inner); pasted && display != "" {
			text = display
		} else if stripped := stripClaudeEmbeddedPasteEnvelopes(text); !pasted && stripped != "" {
			text = stripped
		}
	}
	kind := "assistant_message"
	if role == "user" {
		kind = "user_message"
	}
	event := CodexConversationEvent{
		ID:        b.messageEventID(recordID, role, index),
		Seq:       claudeEventSeq(lineNumber, index),
		Timestamp: timestamp,
		Kind:      kind,
		Role:      role,
		Body:      text,
		Source:    claudeConversationSource,
		Origin:    origin,
	}
	if role == "user" {
		// Retain literal native bytes as well as the strict transport-envelope
		// alternative. A user can also submit literal wrapper-like text.
		event.AdmissionSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(exact)))
		if pasted {
			event.AdmissionUnwrappedSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(inner)))
		} else if brief, delegated := UnwrapClaudeDelegatedInput(exact); delegated {
			event.AdmissionUnwrappedSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(brief)))
			if event.Origin == "" {
				event.Origin = ConversationOriginDelegated
			}
		} else if brief, typed := ClaudeTypedBrief(exact); typed {
			event.AdmissionUnwrappedSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(brief)))
		}
	}
	if b.addEvent(event) {
		b.abandonPendingChoices()
	}
}

// claudeThinkingDisplayUpdates is the thinkingDisplay Claude Code sets when it
// prints a thinking block's text in the terminal as an agent update.
const claudeThinkingDisplayUpdates = "updates"

// addThinking records a non-empty thinking block. An "updates" block is words
// the terminal shows, so it is an update event; any other is Reasoning.
func (b *claudeConversationBuilder) addThinking(lineNumber int, recordID string, index int, timestamp, text string, update bool) {
	text = CleanCodexDisplayText(text)
	if text == "" || isTranscriptBoilerplate(text) {
		return
	}
	event := CodexConversationEvent{
		ID:        b.eventID(recordID, "thinking", index),
		Seq:       claudeEventSeq(lineNumber, index),
		Timestamp: timestamp,
		Kind:      "commentary",
		Title:     "Reasoning",
		Body:      text,
		Status:    "done",
		Source:    claudeConversationSource,
	}
	if update {
		event.Kind = ConversationKindUpdate
		event.Role = "assistant"
		event.Title = ""
	}
	b.addEvent(event)
}

func (b *claudeConversationBuilder) addToolUse(lineNumber int, recordID string, index int, timestamp string, item claudeContentBlock) {
	name := cleanToolName(item.Name)
	if name == "" {
		name = "tool"
	}
	callID := strings.TrimSpace(item.ID)
	if claudeSilentTools[name] {
		if b.silentCalls == nil {
			b.silentCalls = map[string]bool{}
		}
		b.silentCalls[callID] = true
		return
	}
	inputText := claudeToolInputJSON(item.Input)
	if strings.EqualFold(name, "Bash") {
		command := claudeToolInputString(item.Input, "command")
		description := claudeToolInputString(item.Input, "description")
		body := description
		if body == "" {
			body = command
		}
		event := CodexConversationEvent{
			ID:        b.toolEventID(callID, recordID, index),
			Seq:       claudeEventSeq(lineNumber, index),
			Timestamp: timestamp,
			Kind:      "command",
			Command:   command,
			Body:      body,
			CallID:    callID,
			Status:    "running",
			Source:    claudeConversationSource,
		}
		if b.addEvent(event) && callID != "" {
			b.eventByCall[callID] = len(b.events) - 1
		}
		return
	}

	event := CodexConversationEvent{
		ID:        b.toolEventID(callID, recordID, index),
		Seq:       claudeEventSeq(lineNumber, index),
		Timestamp: timestamp,
		Kind:      "tool",
		Title:     "Tool",
		ToolName:  name,
		Input:     inputText,
		CallID:    callID,
		Status:    "running",
		Source:    claudeConversationSource,
	}
	if surface := claudeToolSurface(name, item.Input); surface != "" {
		event.Files = []string{surface}
	}
	if name == ClaudeAskUserQuestionTool {
		event.Choice = parseClaudeAskUserQuestion(item.Input)
		if event.Choice != nil && callID != "" {
			b.pendingChoiceCalls = append(b.pendingChoiceCalls, callID)
		}
	}
	if b.addEvent(event) && callID != "" {
		b.eventByCall[callID] = len(b.events) - 1
	}
}

func (b *claudeConversationBuilder) settleChoice(callID string, toolUseResult json.RawMessage, isError bool) {
	eventIndex, exists := b.eventByCall[strings.TrimSpace(callID)]
	if !exists || eventIndex < 0 || eventIndex >= len(b.events) || b.events[eventIndex].Choice == nil {
		return
	}
	choice := *b.events[eventIndex].Choice
	settleClaudeChoice(&choice, toolUseResult, isError)
	b.events[eventIndex].Choice = &choice
}

// settleFileChange gives a finished Edit, MultiEdit or Write the file it
// changed with its line counts, from the hunks Claude recorded for it
// (toolUseResult.structuredPatch), as a Codex patch carries them.
func (b *claudeConversationBuilder) settleFileChange(callID string, toolUseResult json.RawMessage) {
	eventIndex, exists := b.eventByCall[strings.TrimSpace(callID)]
	if !exists || eventIndex < 0 || eventIndex >= len(b.events) {
		return
	}
	event := &b.events[eventIndex]
	if change, ok := claudeFileChange(event.ToolName, toolUseResult); ok {
		event.FileChanges = []CodexConversationFileChange{change}
	}
}

func claudeFileChange(toolName string, toolUseResult json.RawMessage) (CodexConversationFileChange, bool) {
	if toolName != "Edit" && toolName != "MultiEdit" && toolName != "Write" || len(toolUseResult) == 0 {
		return CodexConversationFileChange{}, false
	}
	var result struct {
		Type            string  `json:"type"`
		FilePath        string  `json:"filePath"`
		Content         *string `json:"content"`
		StructuredPatch []struct {
			Lines []string `json:"lines"`
		} `json:"structuredPatch"`
	}
	if json.Unmarshal(toolUseResult, &result) != nil || strings.TrimSpace(result.FilePath) == "" {
		return CodexConversationFileChange{}, false
	}
	change := CodexConversationFileChange{Path: strings.TrimSpace(result.FilePath), Operation: "update"}
	added, removed := 0, 0
	if result.Type == "create" {
		// A new file has no hunks: every line of it is added.
		change.Operation = "add"
		if result.Content != nil && *result.Content != "" {
			added = strings.Count(strings.TrimSuffix(*result.Content, "\n"), "\n") + 1
		}
	} else {
		if result.StructuredPatch == nil {
			return CodexConversationFileChange{}, false
		}
		for _, hunk := range result.StructuredPatch {
			for _, line := range hunk.Lines {
				switch {
				case strings.HasPrefix(line, "+"):
					added++
				case strings.HasPrefix(line, "-"):
					removed++
				}
			}
		}
	}
	change.Additions = intPointer(added)
	change.Deletions = intPointer(removed)
	return change, true
}

// claudeDenialInterrupted is the toolDenialKind of a call whose result was
// never recorded because the session ended under it.
const claudeDenialInterrupted = "interrupted"

func (b *claudeConversationBuilder) updateToolResult(lineNumber int, recordID string, index int, timestamp, callID, output string, isError bool) {
	callID = strings.TrimSpace(callID)
	output = truncateConversationBody(codexToolPayloadText(output))
	status := "done"
	// interrupted: Claude lost the call when its process ended; it was not refused.
	interrupted := b.denialKind == claudeDenialInterrupted
	if b.denialKind != "" {
		output = claudeRefusal(b.denialKind, output)
	}
	if interrupted {
		status = "interrupted"
	} else if isError {
		status = "failed"
	} else if output != "" {
		status = codexToolOutputStatus(output)
	}
	if callID != "" {
		if eventIndex, exists := b.eventByCall[callID]; exists && eventIndex >= 0 && eventIndex < len(b.events) {
			b.events[eventIndex].Output = output
			b.events[eventIndex].Status = status
			b.events[eventIndex].Rejected = b.denialKind != "" && !interrupted
			if interrupted {
				b.events[eventIndex].ExitCode = nil
			} else if isError {
				code := 1
				b.events[eventIndex].ExitCode = &code
			} else if b.events[eventIndex].ExitCode == nil && b.events[eventIndex].Kind == "command" {
				code := 0
				b.events[eventIndex].ExitCode = &code
			}
			if timestamp != "" {
				b.events[eventIndex].endTool(timestamp)
			}
			return
		}
	}
	if output == "" && !isError {
		return
	}
	event := CodexConversationEvent{
		ID:        b.toolEventID(callID, recordID, index),
		Seq:       claudeEventSeq(lineNumber, index),
		Timestamp: timestamp,
		Kind:      "tool",
		Title:     "Tool output",
		ToolName:  "tool",
		Output:    output,
		CallID:    callID,
		Status:    status,
		Source:    claudeConversationSource,
	}
	if isError {
		code := 1
		event.ExitCode = &code
	}
	b.addEvent(event)
}

func (b *claudeConversationBuilder) addEvent(event CodexConversationEvent) bool {
	event.Body = normalizeConversationEventBody(event.Kind, event.Body)
	event.ToolName = truncateRunes(cleanToolName(event.ToolName), 120)
	event.Input = truncateConversationBody(event.Input)
	event.Output = truncateConversationBody(event.Output)
	event.Command = truncateRunes(cleanConversationText(event.Command), maxConversationCommand)
	if event.Kind == "" || (event.Body == "" && event.Title == "" && event.Command == "" && event.ToolName == "" && event.Input == "" && event.Output == "") {
		return false
	}
	if event.ID == "" {
		event.ID = b.eventID(fmt.Sprintf("event-%d", b.evicted+len(b.events)+1), "event", 0)
	}
	if b.apiError != nil && event.ProviderError == nil {
		failure := *b.apiError
		event.ProviderError = &failure
	}
	event.Scripted = b.scripted && event.Kind == "user_message"
	b.events = append(b.events, event)
	return true
}

func (b *claudeConversationBuilder) messageEventID(recordID, role string, index int) string {
	return b.eventID(recordID, role, index)
}

func (b *claudeConversationBuilder) toolEventID(callID, recordID string, index int) string {
	if callID = strings.TrimSpace(callID); callID != "" {
		return "claude-tool:" + callID
	}
	return b.eventID(recordID, "tool", index)
}

func (b *claudeConversationBuilder) eventID(recordID, kind string, index int) string {
	sourceID := firstNonEmpty(b.sessionID, b.sourceID, "claude")
	recordID = firstNonEmpty(strings.TrimSpace(recordID), "record")
	if index > 0 {
		return fmt.Sprintf("%s:%s:%s:%d", sourceID, recordID, kind, index)
	}
	return fmt.Sprintf("%s:%s:%s", sourceID, recordID, kind)
}

func claudeEventSeq(lineNumber, index int) int {
	if lineNumber <= 0 {
		lineNumber = 1
	}
	if index < 0 {
		index = 0
	}
	return lineNumber*100 + index
}

func (b *claudeConversationBuilder) conversation() CodexConversation {
	if b.events == nil {
		b.events = []CodexConversationEvent{}
	}
	if len(b.events) > maxCodexConversationEvents {
		b.events = b.events[len(b.events)-maxCodexConversationEvents:]
	}
	return b.conversationOf(b.events)
}

// conversationOf is the conversation showing events, which it numbers in place.
func (b *claudeConversationBuilder) conversationOf(events []CodexConversationEvent) CodexConversation {
	for index := range events {
		if events[index].Seq <= 0 {
			events[index].Seq = index + 1
		}
	}
	return conversationWithActivity(CodexConversation{
		Available:       true,
		Source:          claudeConversationSource,
		SessionID:       firstNonEmpty(b.sessionID, b.sourceID),
		CWD:             b.cwd,
		Events:          events,
		CompactedAt:     b.compactedAt,
		CompactFailedAt: b.compactFailedAt,
		CompactFailure:  b.compactFailure,
	}, &b.activityLifecycle)
}

// claudeLocalCommandOutput is the text of a local_command record's content,
// without the <local-command-stdout>/<local-command-stderr> wrapper.
func claudeLocalCommandOutput(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return ""
	}
	text = strings.TrimSpace(text)
	for _, tag := range []string{"local-command-stderr", "local-command-stdout"} {
		text = strings.TrimSuffix(strings.TrimPrefix(text, "<"+tag+">"), "</"+tag+">")
	}
	return strings.TrimSpace(text)
}

func claudeToolInputJSON(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err == nil {
		return compact.String()
	}
	return string(raw)
}

func claudeToolInputString(raw json.RawMessage, key string) string {
	var input map[string]json.RawMessage
	if json.Unmarshal(raw, &input) != nil {
		return ""
	}
	return jsonString(input[key])
}

// Claude Code 2.1.285 wraps bracketed terminal pastes with these exact outer
// bytes. Decode one whole envelope only; do not trim, normalize, search for a
// payload substring, or recursively unwrap. Both IDs must match. Unknown or
// nested forms stay raw and therefore fail closed for an inner submission.
var claudePasteEnvelope = lazyre.New(`(?s)\A\n\n<pasted_content id="([0-9a-f]{4})">\n(.*)\n</pasted_content id="([0-9a-f]{4})">\n\z`)

// claudeDelegatedInputPrefix is the intent Mewla types before it pastes a
// delegated Worker's brief (watcher.DelegatedInputPrefix); Claude wraps only the
// pasted part.
const claudeDelegatedInputPrefix = "Execute: "

// ClaudeTypedBrief is the brief of a delegated message Claude Code (2.1.330)
// records without its paste envelope: Mewla's typed intent, then the bare
// brief. It only names the digest a pending prompt is compared with; it never
// marks a message as Mewla's (a person may type "Execute: …" too), and a
// person's text cannot match a delegated prompt, which carries its own turn id.
func ClaudeTypedBrief(raw string) (string, bool) {
	rest, found := strings.CutPrefix(raw, claudeDelegatedInputPrefix)
	// A paste envelope, whole or broken, is the envelope's to read.
	if !found || strings.TrimSpace(rest) == "" || strings.Contains(rest, "<pasted_content") || strings.Contains(rest, "</pasted_content") {
		return "", false
	}
	return rest, true
}

// UnwrapClaudeDelegatedInput recovers the exact brief Mewla submitted from a
// native delegated user message: the typed intent prefix followed by one whole
// paste envelope. Anything else, including a prefix with no envelope, stays raw
// and fails closed, so a person's own message never reads as a delegated input.
func UnwrapClaudeDelegatedInput(raw string) (string, bool) {
	rest, found := strings.CutPrefix(raw, claudeDelegatedInputPrefix)
	if !found {
		return "", false
	}
	return claudePastedInput(rest)
}

func claudePastedInput(raw string) (string, bool) {
	return claudeWholePasteEnvelope(claudePasteEnvelope, raw)
}

// claudeQueuedPasteEnvelope is how Claude Code (2.1.323) records a paste it
// absorbed mid-turn: the queued_command prompt is the bare envelope, with no
// "\n\n" before it and no "\n" after. Only queued prompts are read this way;
// a typed user record keeps the strict typed-submit form above.
var claudeQueuedPasteEnvelope = lazyre.New(`(?s)\A<pasted_content id="([0-9a-f]{4})">\n(.*)\n</pasted_content id="([0-9a-f]{4})">\z`)

// claudeQueuedPromptSource is the promptSource of a user record holding a
// prompt Claude Code (2.1.318 to 2.1.330) took while busy. Such a send is
// recorded either as this record or as a queued_command attachment, never both,
// and both carry the prompt in the same queued form.
const claudeQueuedPromptSource = "queued"

// claudeQueuedPastedInput decodes a queued_command prompt's paste envelope, so
// a message sent while Claude was busy keeps the submitted text's digest and
// its Brain admission claims the echo even when display cleaning changes it.
func claudeQueuedPastedInput(raw string) (string, bool) {
	if inner, ok := claudeWholePasteEnvelope(claudeQueuedPasteEnvelope, raw); ok {
		return inner, true
	}
	// Claude Code 2.1.325 keeps the typed intent in a queued prompt: Mewla's
	// "Execute: " and the paste as it was typed ("\n\n" before the envelope),
	// still with no "\n" after it.
	rest, typed := strings.CutPrefix(raw, claudeDelegatedInputPrefix)
	if !typed {
		return "", false
	}
	return claudeWholePasteEnvelope(claudeQueuedTypedPasteEnvelope, rest)
}

// claudeQueuedTypedPasteEnvelope is the typed paste of a queued delegated
// prompt after Mewla's intent prefix (Claude Code 2.1.325).
var claudeQueuedTypedPasteEnvelope = lazyre.New(`(?s)\A\n\n<pasted_content id="([0-9a-f]{4})">\n(.*)\n</pasted_content id="([0-9a-f]{4})">\z`)

func claudeWholePasteEnvelope(envelope *lazyre.Regexp, raw string) (string, bool) {
	parts := envelope.FindStringSubmatch(raw)
	if parts == nil || parts[1] != parts[3] || strings.Contains(parts[2], "<pasted_content") || strings.Contains(parts[2], "</pasted_content") {
		return "", false
	}
	return parts[2], true
}

// claudePasteDisplayEnvelope is the same envelope after display trimming, the
// form durable presentation rows kept before paste envelopes were unwrapped.
var claudePasteDisplayEnvelope = lazyre.New(`(?s)\A<pasted_content id="([0-9a-f]{4})">\n(.*)\n</pasted_content id="([0-9a-f]{4})">\z`)

// UnwrapClaudePasteDisplay recovers the submitted text from a display-trimmed
// Claude paste envelope. It is a presentation repair for legacy rows only;
// admission evidence uses the exact native bytes (claudePastedInput).
func UnwrapClaudePasteDisplay(body string) (string, bool) {
	return claudeWholePasteEnvelope(claudePasteDisplayEnvelope, body)
}

var claudeEmbeddedPasteOpen = lazyre.New(`<pasted_content id="([0-9a-f]{4})">\n`)

// SubmittedText is a prompt as it was sent, out of the envelope Claude puts
// around what Mewla pastes: its hooks are handed the wrapped form, and the
// conversation read from its transcript carries this one.
func SubmittedText(prompt string) string {
	if inner, pasted := claudePastedInput(prompt); pasted {
		return strings.TrimSpace(inner)
	}
	return stripClaudeEmbeddedPasteEnvelopes(strings.TrimSpace(prompt))
}

// stripClaudeEmbeddedPasteEnvelopes removes paste envelopes that Claude puts
// around a paste inside typed text (for example "Execute: " followed by a
// pasted brief). Display only: each pair needs matching IDs and no nesting,
// and admission digests keep the native bytes.
func stripClaudeEmbeddedPasteEnvelopes(text string) string {
	if !strings.Contains(text, "<pasted_content") {
		return text
	}
	var out strings.Builder
	rest := text
	for {
		loc := claudeEmbeddedPasteOpen.FindStringSubmatchIndex(rest)
		if loc == nil {
			break
		}
		closeTag := "\n</pasted_content id=\"" + rest[loc[2]:loc[3]] + "\">"
		end := strings.Index(rest[loc[1]:], closeTag)
		if end < 0 {
			break
		}
		inner := rest[loc[1] : loc[1]+end]
		if strings.Contains(inner, "<pasted_content") || strings.Contains(inner, "</pasted_content") {
			break
		}
		out.WriteString(rest[:loc[0]])
		out.WriteString(inner)
		rest = rest[loc[1]+end+len(closeTag):]
	}
	out.WriteString(rest)
	return strings.TrimSpace(out.String())
}

// claudeAbandonedRecords finds the records Claude left behind by rewinding.
// Rewinding to an earlier prompt does not rewrite the transcript: the edited
// prompt is appended as a second child of the same parent, and the old prompt
// with everything under it stays in the file. Two human prompts sharing a
// parent mark that fork; the later one is the live branch. Rewinding to the
// very first prompt forks at the root: two prompts with no parent.
func claudeAbandonedRecords(path string) (map[string]struct{}, error) {
	var scan claudeBranchScan
	if err := consumeClaudeJSONL(path, scan.add); err != nil {
		return nil, err
	}
	return scan.abandoned(), nil
}

// claudeBranchScan collects what rewind detection needs from a run of lines:
// every live record's parent link and the human prompts under each parent.
type claudeBranchScan struct {
	records       []claudeBranchRecord
	humanChildren map[string][]string
}

type claudeBranchRecord struct {
	uuid   string
	parent string
}

func (s *claudeBranchScan) add(_ int, line []byte) {
	var envelope claudePromptEnvelope
	if json.Unmarshal(line, &envelope) != nil || envelope.UUID == "" || envelope.IsSidechain {
		return
	}
	s.records = append(s.records, claudeBranchRecord{uuid: envelope.UUID, parent: envelope.ParentUUID})
	if !envelope.humanPrompt() {
		return
	}
	if s.humanChildren == nil {
		s.humanChildren = map[string][]string{}
	}
	s.humanChildren[envelope.ParentUUID] = append(s.humanChildren[envelope.ParentUUID], envelope.UUID)
}

func (s *claudeBranchScan) abandoned() map[string]struct{} {
	abandoned := map[string]struct{}{}
	for _, children := range s.humanChildren {
		for _, uuid := range children[:len(children)-1] {
			abandoned[uuid] = struct{}{}
		}
	}
	if len(abandoned) == 0 {
		return nil
	}
	for _, record := range s.records {
		if _, left := abandoned[record.parent]; left {
			abandoned[record.uuid] = struct{}{}
		}
	}
	return abandoned
}

// openParents counts the distinct parents the scanned records point at that
// the scan did not see. A window of a transcript whose records hang off one
// such parent has no branch that starts before it.
func (s *claudeBranchScan) openParents() int {
	seen := make(map[string]struct{}, len(s.records))
	for _, record := range s.records {
		seen[record.uuid] = struct{}{}
	}
	open := map[string]struct{}{}
	for _, record := range s.records {
		if record.parent == "" {
			continue
		}
		if _, ok := seen[record.parent]; !ok {
			open[record.parent] = struct{}{}
		}
	}
	return len(open)
}

type claudePromptEnvelope struct {
	Type        string `json:"type"`
	UUID        string `json:"uuid"`
	ParentUUID  string `json:"parentUuid"`
	IsMeta      bool   `json:"isMeta"`
	IsSidechain bool   `json:"isSidechain"`
	Origin      struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// humanPrompt reports a record a person typed: not a tool result, an
// interrupt note, a meta record or a notification.
func (e claudePromptEnvelope) humanPrompt() bool {
	if e.Type != "user" || e.IsMeta {
		return false
	}
	if kind := strings.TrimSpace(e.Origin.Kind); kind != "" && kind != "human" {
		return false
	}
	return !bytes.Contains(e.Message.Content, []byte(`"tool_result"`)) &&
		!bytes.Contains(e.Message.Content, []byte(claudeInterruptPrefix))
}

const claudeInterruptPrefix = "[Request interrupted by user"

// claudeInterruptMarker reports Claude's own note that the person stopped it.
func claudeInterruptMarker(raw json.RawMessage) bool {
	text, ok := claudeUserPlainText(raw)
	return ok && strings.HasPrefix(strings.TrimSpace(text), claudeInterruptPrefix)
}

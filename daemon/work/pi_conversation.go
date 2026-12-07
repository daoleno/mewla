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
	"strconv"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/providerpaths"
)

const (
	piConversationSource = "pi_session_jsonl"
	maxPiConversationAge = 72 * time.Hour
)

type piTranscriptCandidate struct {
	ID        string
	CWD       string
	Path      string
	CreatedAt time.Time
	Updated   time.Time
}

func (r *ProviderConversationReader) loadPiConversationForWorker(worker classifier.Worker, now time.Time) (CodexConversation, error) {
	if strings.TrimSpace(worker.Cwd) == "" {
		r.resetSource()
		return CodexConversation{
			Available: false,
			Reason:    "missing_cwd",
			Events:    []CodexConversationEvent{},
		}, nil
	}

	candidate, ok, err := r.findPiTranscript(worker, now)
	if err != nil {
		r.resetSource()
		return CodexConversation{}, err
	}
	if !ok {
		r.resetSource()
		// Missing transcript is expected until the first assistant flush while
		// the process is still alive. Callers must not treat this as idle or
		// delivery failure by itself.
		return CodexConversation{
			Available: false,
			Reason:    "transcript_not_found",
			Events:    []CodexConversationEvent{},
		}, nil
	}

	conversation, err := r.loadPiConversation(candidate.Path)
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
	conversation.Source = piConversationSource
	conversation.Path = candidate.Path
	conversation.SessionID = firstNonEmpty(conversation.SessionID, candidate.ID)
	conversation.CWD = firstNonEmpty(conversation.CWD, candidate.CWD)
	conversation.Updated = &candidate.Updated
	if conversation.Events == nil {
		conversation.Events = []CodexConversationEvent{}
	}
	return conversation, nil
}

func (r *ProviderConversationReader) loadPiConversation(path string) (CodexConversation, error) {
	return r.loadFileConversation(WorkerProviderPi, path, parsePiConversation)
}

// findPiTranscript binds the Pi session for an agent: an explicitly owned
// --session path first, then --session-dir, then the pinned shared per-CWD
// candidate, then a fresh shared-directory auto-bind. Interactive Pi TUIs
// launched without --session only persist under the shared directory, so
// auto-binding keeps the Interface attached instead of collapsing to
// Working-only.
func (r *ProviderConversationReader) findPiTranscript(worker classifier.Worker, now time.Time) (piTranscriptCandidate, bool, error) {
	if path := PiOwnedSessionPath(worker.Command); path != "" {
		candidate, ok, err := readPiOwnedSessionCandidate(path, worker.Cwd, now)
		if err != nil || ok {
			return candidate, ok, err
		}
		// Owned path not yet flushed: honest missing transcript.
		return piTranscriptCandidate{}, false, nil
	}
	if dir := PiOwnedSessionDir(worker.Command); dir != "" {
		return findPiExclusiveSessionDir(dir, worker, now)
	}
	if pinned := strings.TrimSpace(r.piPinnedSessionPath); pinned != "" {
		candidate, ok, err := readPiOwnedSessionCandidate(pinned, worker.Cwd, now)
		if err == nil && ok && piTranscriptBelongsToInstance(candidate, worker.StartedAt) {
			return candidate, true, nil
		}
		r.piPinnedSessionPath = ""
	}
	// Owned-directory auto-bind: the durable binding can be unavailable even
	// though the Mewla-owned transcript exists and is fresh — argv-rewritten
	// node-based Pi and daemon-restart re-discovery both lose the launch
	// command. The authoritative owned JSONL is then the only recoverable
	// record; without this scan the Interface projects an empty
	// transcript_not_found timeline while the Terminal keeps rendering the
	// very same conversation. Selection is fail-closed and identical to the
	// shared-directory rules: a unique startedAt-window match wins, otherwise
	// the freshest unambiguous candidate binds, and wrong-cwd, stale, or
	// ambiguous candidates never bind.
	if candidate, ok, err := findPiOwnedCWDTranscript(worker, now); err != nil || ok {
		if ok {
			r.piPinnedSessionPath = candidate.Path
		}
		return candidate, ok, err
	}
	candidate, ok, err := findPiSharedCWDTranscript(worker, now)
	if err != nil || !ok {
		return candidate, ok, err
	}
	r.piPinnedSessionPath = candidate.Path
	return candidate, true, nil
}

// piTranscriptBelongsToInstance reports whether a Pi transcript may be
// pinned or participate in owned/shared auto-bind selection for the current
// agent instance. With a known nonzero startedAt, a transcript belongs to
// the instance only when its header CreatedAt lies in the startedAt window
// (this process created it) or its mtime is not earlier than startedAt
// (resume continuity: this process has been writing it). A frozen
// pre-restart transcript — CreatedAt outside the window and mtime before
// the restart — never participates, so the owned scan cannot re-pin it and
// shadow the new shared transcript of a restarted bare Pi. With zero
// startedAt there is no instance signal: existing freshest behavior is
// retained.
func piTranscriptBelongsToInstance(candidate piTranscriptCandidate, startedAt time.Time) bool {
	if startedAt.IsZero() {
		return true
	}
	if len(piWindowCandidates([]piTranscriptCandidate{candidate}, startedAt)) > 0 {
		return true
	}
	return !candidate.Updated.IsZero() && !candidate.Updated.Before(startedAt)
}

// findPiOwnedCWDTranscript auto-binds the Mewla-owned per-CWD Pi session
// directory (~/.mewla/provider-sessions/pi) for windows whose durable owned
// binding is unavailable. A unique StartedAt window match wins; otherwise the
// freshest unambiguous transcript binds. Wrong-cwd and stale transcripts
// never bind; equal-window or equal-updated candidates refuse as ambiguous
// rather than guessing.
func findPiOwnedCWDTranscript(worker classifier.Worker, now time.Time) (piTranscriptCandidate, bool, error) {
	if strings.TrimSpace(worker.Cwd) == "" {
		return piTranscriptCandidate{}, false, nil
	}
	root, err := piOwnedSessionRoot("")
	if err != nil {
		return piTranscriptCandidate{}, false, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return piTranscriptCandidate{}, false, nil
		}
		return piTranscriptCandidate{}, false, err
	}
	var candidates []piTranscriptCandidate
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		path := filepath.Join(root, entry.Name())
		candidate, ok, err := readPiOwnedSessionCandidate(path, worker.Cwd, now)
		if err != nil || !ok || !piTranscriptBelongsToInstance(candidate, worker.StartedAt) {
			continue
		}
		candidates = append(candidates, candidate)
	}
	if len(candidates) == 0 {
		return piTranscriptCandidate{}, false, nil
	}
	if len(piWindowCandidates(candidates, worker.StartedAt)) > 0 {
		if matched, ok := matchPiTranscriptToWorkerStart(candidates, worker.StartedAt); ok {
			return matched, true, nil
		}
		return piTranscriptCandidate{}, false, nil
	}
	return freshestPiTranscript(candidates)
}

// findPiSharedCWDTranscript binds Pi's shared per-CWD session directory
// (~/.pi/agent/sessions/--<cwd>--). A unique StartedAt window match wins;
// otherwise the freshest unambiguous transcript binds. Wrong-cwd and stale
// transcripts never bind.
func findPiSharedCWDTranscript(worker classifier.Worker, now time.Time) (piTranscriptCandidate, bool, error) {
	if strings.TrimSpace(worker.Cwd) == "" {
		return piTranscriptCandidate{}, false, nil
	}
	sessionsDir, err := piAgentSessionsDir()
	if err != nil {
		return piTranscriptCandidate{}, false, err
	}
	dir := filepath.Join(sessionsDir, encodePiSessionDirName(worker.Cwd))
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return piTranscriptCandidate{}, false, nil
		}
		return piTranscriptCandidate{}, false, err
	}
	var candidates []piTranscriptCandidate
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		candidate, ok, err := readPiOwnedSessionCandidate(path, worker.Cwd, now)
		if err != nil || !ok || !piTranscriptBelongsToInstance(candidate, worker.StartedAt) {
			continue
		}
		candidates = append(candidates, candidate)
	}
	if len(candidates) == 0 {
		return piTranscriptCandidate{}, false, nil
	}
	if len(piWindowCandidates(candidates, worker.StartedAt)) > 0 {
		if matched, ok := matchPiTranscriptToWorkerStart(candidates, worker.StartedAt); ok {
			return matched, true, nil
		}
		return piTranscriptCandidate{}, false, nil
	}
	return freshestPiTranscript(candidates)
}

func piWindowCandidates(candidates []piTranscriptCandidate, startedAt time.Time) []piTranscriptCandidate {
	if startedAt.IsZero() {
		return nil
	}
	startedAt = startedAt.UTC()
	// Header CreatedAt may not precede the process start: this instance
	// writes its own header only after it begins (positive flush latency).
	// The negative margin was dropped because a frozen pre-restart
	// transcript within it would be re-admitted after a sub-second restart.
	minCreatedAt := startedAt
	maxCreatedAt := startedAt.Add(2 * time.Minute)
	out := make([]piTranscriptCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		createdAt := candidate.CreatedAt.UTC()
		if createdAt.IsZero() || createdAt.Before(minCreatedAt) || createdAt.After(maxCreatedAt) {
			continue
		}
		out = append(out, candidate)
	}
	return out
}

func matchPiTranscriptToWorkerStart(candidates []piTranscriptCandidate, startedAt time.Time) (piTranscriptCandidate, bool) {
	window := piWindowCandidates(candidates, startedAt)
	if len(window) == 0 {
		return piTranscriptCandidate{}, false
	}
	bestIndex := 0
	bestDelta := time.Duration(0)
	for index, candidate := range window {
		delta := candidate.CreatedAt.UTC().Sub(startedAt.UTC())
		if delta < 0 {
			delta = -delta
		}
		if index == 0 || delta < bestDelta {
			bestIndex = index
			bestDelta = delta
		}
	}
	for index, candidate := range window {
		if index == bestIndex {
			continue
		}
		delta := candidate.CreatedAt.UTC().Sub(startedAt.UTC())
		if delta < 0 {
			delta = -delta
		}
		if delta == bestDelta {
			return piTranscriptCandidate{}, false
		}
	}
	return window[bestIndex], true
}

// freshestPiTranscript binds the most recently updated fresh transcript;
// equal-updated candidates refuse as ambiguous rather than guessing.
func freshestPiTranscript(candidates []piTranscriptCandidate) (piTranscriptCandidate, bool, error) {
	if len(candidates) == 0 {
		return piTranscriptCandidate{}, false, nil
	}
	bestIndex := 0
	for index, candidate := range candidates {
		if index == 0 || candidate.Updated.After(candidates[bestIndex].Updated) {
			bestIndex = index
		}
	}
	for index, candidate := range candidates {
		if index == bestIndex {
			continue
		}
		if candidate.Updated.Equal(candidates[bestIndex].Updated) {
			return piTranscriptCandidate{}, false, nil
		}
	}
	return candidates[bestIndex], true, nil
}

// piAgentSessionsDir resolves Pi's shared session root. It honors Pi's
// PI_CODING_AGENT_DIR override and defaults to ~/.pi/agent/sessions.
func piAgentSessionsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(providerpaths.PiAgentDir(home), "sessions"), nil
}

// encodePiSessionDirName mirrors pi-mono's SessionManager cwd encoding:
// --<cwd without leading slash>-- with /, \ and : replaced by -.
func encodePiSessionDirName(cwd string) string {
	trimmed := strings.TrimLeft(strings.TrimSpace(cwd), `/\\`)
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-")
	return "--" + replacer.Replace(trimmed) + "--"
}

func readPiOwnedSessionCandidate(path, workerCWD string, now time.Time) (piTranscriptCandidate, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return piTranscriptCandidate{}, false, nil
		}
		return piTranscriptCandidate{}, false, err
	}
	if info.IsDir() {
		return piTranscriptCandidate{}, false, nil
	}
	meta, err := readPiSessionHeader(path)
	if err != nil {
		return piTranscriptCandidate{}, false, nil
	}
	if !piHeaderMatchesWorker(meta, workerCWD) {
		return piTranscriptCandidate{}, false, nil
	}
	updated := info.ModTime()
	if !isPiTranscriptFresh(updated, now) {
		return piTranscriptCandidate{}, false, nil
	}
	return piTranscriptCandidate{
		ID:        firstNonEmpty(meta.ID, strings.TrimSuffix(filepath.Base(path), ".jsonl")),
		CWD:       firstNonEmpty(meta.CWD, workerCWD),
		Path:      path,
		CreatedAt: meta.CreatedAt,
		Updated:   updated,
	}, true, nil
}

func findPiExclusiveSessionDir(dir string, worker classifier.Worker, now time.Time) (piTranscriptCandidate, bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return piTranscriptCandidate{}, false, nil
		}
		return piTranscriptCandidate{}, false, err
	}
	var candidates []piTranscriptCandidate
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		candidate, ok, err := readPiOwnedSessionCandidate(path, worker.Cwd, now)
		if err != nil {
			return piTranscriptCandidate{}, false, err
		}
		if !ok {
			continue
		}
		if !worker.StartedAt.IsZero() {
			created := candidate.CreatedAt.UTC()
			// Header CreatedAt may not precede the process start: the
			// transcript of this instance is written after the process
			// begins (positive flush latency only).
			if created.IsZero() || created.Before(worker.StartedAt.UTC()) || created.After(worker.StartedAt.UTC().Add(2*time.Minute)) {
				continue
			}
		}
		candidates = append(candidates, candidate)
	}
	if len(candidates) != 1 {
		return piTranscriptCandidate{}, false, nil
	}
	return candidates[0], true, nil
}

type piSessionHeader struct {
	Type      string
	Version   int
	ID        string
	CWD       string
	CreatedAt time.Time
}

func readPiSessionHeader(path string) (piSessionHeader, error) {
	file, err := os.Open(path)
	if err != nil {
		return piSessionHeader{}, err
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	for {
		line, err := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			var header struct {
				Type      string `json:"type"`
				Version   int    `json:"version"`
				ID        string `json:"id"`
				CWD       string `json:"cwd"`
				Timestamp string `json:"timestamp"`
			}
			if json.Unmarshal(trimmed, &header) != nil {
				return piSessionHeader{}, fmt.Errorf("invalid pi session header")
			}
			if strings.ToLower(strings.TrimSpace(header.Type)) != "session" {
				return piSessionHeader{}, fmt.Errorf("missing pi session header")
			}
			if header.Version != 0 && header.Version < 2 {
				return piSessionHeader{}, fmt.Errorf("unsupported pi session version %d", header.Version)
			}
			createdAt := parseNormalizedCodexTimestamp(normalizeCodexTimestamp(header.Timestamp))
			return piSessionHeader{
				Type:      header.Type,
				Version:   header.Version,
				ID:        strings.TrimSpace(header.ID),
				CWD:       strings.TrimSpace(header.CWD),
				CreatedAt: createdAt,
			}, nil
		}
		if err != nil {
			if err == io.EOF {
				return piSessionHeader{}, fmt.Errorf("empty pi session")
			}
			return piSessionHeader{}, err
		}
	}
}

func piHeaderMatchesWorker(meta piSessionHeader, workerCWD string) bool {
	workerCWD = strings.TrimSpace(workerCWD)
	if workerCWD == "" || meta.CWD == "" {
		return meta.CWD == "" && workerCWD == ""
	}
	for _, candidate := range transcriptCWDCandidates(workerCWD) {
		if pathsEquivalent(meta.CWD, candidate) || pathsEquivalent(meta.CWD, workerCWD) {
			return true
		}
	}
	return false
}

func isPiTranscriptFresh(updated, now time.Time) bool {
	if updated.IsZero() || now.IsZero() {
		return true
	}
	if updated.After(now.Add(10 * time.Minute)) {
		return true
	}
	return now.Sub(updated) <= maxPiConversationAge
}

func parsePiConversation(path string) (CodexConversation, error) {
	builder := newPiConversationBuilder(strings.TrimSuffix(filepath.Base(path), ".jsonl"))
	err := scanJSONLLines(path, builder.consumeLine)
	if err != nil {
		return CodexConversation{}, err
	}
	return builder.result(), nil
}

type piConversationBuilder struct {
	sourceID  string
	sessionID string
	cwd       string
	entries   map[string]piSessionEntry
	// turnEndsHere says the entry being projected ends its turn (see result).
	turnEndsHere      bool
	order             []string
	leafID            string
	activityLifecycle providerActivityLifecycle
}

type piSessionEntry struct {
	ID        string
	ParentID  string
	Timestamp string
	Type      string
	Raw       json.RawMessage
}

func newPiConversationBuilder(sourceID string) *piConversationBuilder {
	return &piConversationBuilder{
		sourceID: strings.TrimSpace(sourceID),
		entries:  map[string]piSessionEntry{},
	}
}

func (b *piConversationBuilder) consumeLine(lineNumber int, line []byte) {
	var base struct {
		Type      string          `json:"type"`
		ID        string          `json:"id"`
		ParentID  *string         `json:"parentId"`
		Timestamp string          `json:"timestamp"`
		Version   int             `json:"version"`
		CWD       string          `json:"cwd"`
		Message   json.RawMessage `json:"message"`
	}
	if json.Unmarshal(line, &base) != nil {
		return
	}
	entryType := strings.ToLower(strings.TrimSpace(base.Type))
	if entryType == "session" {
		if b.sessionID == "" {
			b.sessionID = strings.TrimSpace(base.ID)
		}
		if b.cwd == "" {
			b.cwd = strings.TrimSpace(base.CWD)
		}
		return
	}
	id := strings.TrimSpace(base.ID)
	if id == "" {
		id = fmt.Sprintf("line-%d", lineNumber)
	}
	parentID := ""
	if base.ParentID != nil {
		parentID = strings.TrimSpace(*base.ParentID)
	}
	b.entries[id] = piSessionEntry{
		ID:        id,
		ParentID:  parentID,
		Timestamp: normalizeCodexTimestamp(base.Timestamp),
		Type:      entryType,
		Raw:       append(json.RawMessage(nil), line...),
	}
	b.order = append(b.order, id)
	b.leafID = id
}

// piEntryIsUserMessage reports a message entry of the person's.
func piEntryIsUserMessage(entry piSessionEntry) bool {
	if entry.Type != "message" {
		return false
	}
	var envelope struct {
		Message struct {
			Role string `json:"role"`
		} `json:"message"`
	}
	return json.Unmarshal(entry.Raw, &envelope) == nil &&
		strings.EqualFold(strings.TrimSpace(envelope.Message.Role), "user")
}

func (b *piConversationBuilder) result() CodexConversation {
	chain := b.activeParentChain()
	events := make([]CodexConversationEvent, 0, len(chain))
	eventByCall := map[string]int{}
	seq := 0
	for index, entry := range chain {
		// An entry with a descendant on the active parent chain is an
		// intermediate response: the provider recovered and continued after
		// it. Terminal interpretation belongs only to the chain leaf.
		hasDescendant := index < len(chain)-1
		// An error the person answered next (or nothing did) ended its
		// turn: it is the turn's failure, though the chain goes on.
		b.turnEndsHere = !hasDescendant || piEntryIsUserMessage(chain[index+1])
		switch entry.Type {
		case "message":
			seq = b.projectMessage(entry, &events, eventByCall, seq, hasDescendant)
		case "custom_message":
			// Extension messages participate in LLM context; skip from chat body.
		default:
			// model_change / thinking_level_change / compaction / branch_summary /
			// session_info / label / custom stay out of the shared chat body.
		}
	}
	return conversationWithActivity(CodexConversation{
		SessionID: firstNonEmpty(b.sessionID, b.sourceID),
		CWD:       b.cwd,
		Events:    events,
	}, &b.activityLifecycle)
}

func (b *piConversationBuilder) activeParentChain() []piSessionEntry {
	if b.leafID == "" {
		return nil
	}
	var chain []piSessionEntry
	seen := map[string]struct{}{}
	current := b.leafID
	for current != "" {
		if _, dup := seen[current]; dup {
			break
		}
		seen[current] = struct{}{}
		entry, ok := b.entries[current]
		if !ok {
			break
		}
		chain = append(chain, entry)
		current = entry.ParentID
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain
}

func (b *piConversationBuilder) projectMessage(
	entry piSessionEntry,
	events *[]CodexConversationEvent,
	eventByCall map[string]int,
	seq int,
	hasDescendant bool,
) int {
	var envelope struct {
		Message struct {
			Role         string          `json:"role"`
			Content      json.RawMessage `json:"content"`
			StopReason   string          `json:"stopReason"`
			ErrorMessage string          `json:"errorMessage"`
			ToolCallID   string          `json:"toolCallId"`
			ToolName     string          `json:"toolName"`
			IsError      bool            `json:"isError"`
			Command      string          `json:"command"`
			Output       string          `json:"output"`
			ExitCode     *int            `json:"exitCode"`
			Cancelled    bool            `json:"cancelled"`
			Timestamp    int64           `json:"timestamp"`
		} `json:"message"`
	}
	if json.Unmarshal(entry.Raw, &envelope) != nil {
		return seq
	}
	role := strings.ToLower(strings.TrimSpace(envelope.Message.Role))
	timestamp := entry.Timestamp
	if timestamp == "" && envelope.Message.Timestamp > 0 {
		timestamp = normalizeCodexTimestamp(time.UnixMilli(envelope.Message.Timestamp).UTC().Format(time.RFC3339Nano))
	}
	switch role {
	case "user":
		exact := piUserText(envelope.Message.Content)
		if exact == "" {
			return seq
		}
		seq++
		event := CodexConversationEvent{
			ID:              firstNonEmpty(entry.ID, fmt.Sprintf("%s:user:%d", b.sourceID, seq)),
			Seq:             seq,
			Timestamp:       timestamp,
			Kind:            "user_message",
			Role:            "user",
			Body:            exact,
			AdmissionSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(exact))),
		}
		*events = append(*events, event)
		if !b.activityLifecycle.running() {
			b.activityLifecycle.start(
				providerActivityID(firstNonEmpty(b.sessionID, b.sourceID), entry.ID, seq),
				timestamp,
			)
		}
	case "assistant":
		seq = b.projectAssistant(entry, envelope.Message.Content, envelope.Message.StopReason, envelope.Message.ErrorMessage, timestamp, envelope.Message.Timestamp, events, eventByCall, seq, hasDescendant)
	case "toolresult":
		seq++
		callID := strings.TrimSpace(envelope.Message.ToolCallID)
		body := piContentText(envelope.Message.Content)
		status := "completed"
		if envelope.Message.IsError {
			status = "failed"
		}
		event := CodexConversationEvent{
			ID:        firstNonEmpty(entry.ID, fmt.Sprintf("%s:tool-result:%d", b.sourceID, seq)),
			Seq:       seq,
			Timestamp: timestamp,
			Kind:      "tool_result",
			ToolName:  strings.TrimSpace(envelope.Message.ToolName),
			CallID:    callID,
			Output:    body,
			Status:    status,
		}
		if index, ok := eventByCall[callID]; ok && index >= 0 && index < len(*events) {
			(*events)[index].Output = body
			(*events)[index].Status = status
			(*events)[index].Partial = false
			(*events)[index].endTool(timestamp)
		} else {
			*events = append(*events, event)
		}
	case "bashexecution":
		seq++
		status := "completed"
		if envelope.Message.Cancelled {
			status = "cancelled"
		}
		*events = append(*events, CodexConversationEvent{
			ID:        firstNonEmpty(entry.ID, fmt.Sprintf("%s:bash:%d", b.sourceID, seq)),
			Seq:       seq,
			Timestamp: timestamp,
			Kind:      "command",
			Command:   strings.TrimSpace(envelope.Message.Command),
			Output:    envelope.Message.Output,
			ExitCode:  envelope.Message.ExitCode,
			Status:    status,
		})
	}
	return seq
}

func (b *piConversationBuilder) projectAssistant(
	entry piSessionEntry,
	raw json.RawMessage,
	stopReason, errorMessage, timestamp string,
	messageMillis int64,
	events *[]CodexConversationEvent,
	eventByCall map[string]int,
	seq int,
	hasDescendant bool,
) int {
	blocks := piContentBlocks(raw)
	textBlocks := 0
	for _, block := range blocks {
		blockType := strings.ToLower(strings.TrimSpace(block.Type))
		switch blockType {
		case "thinking":
			text := strings.TrimSpace(block.Thinking)
			if text == "" {
				continue
			}
			seq++
			*events = append(*events, CodexConversationEvent{
				ID:        firstNonEmpty(entry.ID+"-thinking", fmt.Sprintf("%s:thinking:%d", b.sourceID, seq)),
				Seq:       seq,
				Timestamp: timestamp,
				Kind:      "reasoning",
				Body:      text,
				Partial:   false,
				Transient: true,
			})
		case "text":
			// Every text block counts, an empty one too: the live text numbers
			// the blocks as Pi opens them.
			textBlocks++
			text := strings.TrimSpace(block.Text)
			if text == "" {
				continue
			}
			seq++
			event := CodexConversationEvent{
				ID:        firstNonEmpty(entry.ID+"-text", fmt.Sprintf("%s:assistant:%d", b.sourceID, seq)),
				Seq:       seq,
				Timestamp: timestamp,
				Kind:      "assistant_message",
				Role:      "assistant",
				Body:      text,
				Partial:   false,
			}
			if messageMillis > 0 {
				event.StreamKey = PiStreamKey(messageMillis, textBlocks)
			}
			*events = append(*events, event)
		case "toolcall":
			seq++
			callID := firstNonEmpty(block.ID, fmt.Sprintf("call-%d", seq))
			input, _ := json.Marshal(block.Arguments)
			event := CodexConversationEvent{
				ID:        firstNonEmpty(entry.ID+"-"+callID, fmt.Sprintf("%s:tool:%d", b.sourceID, seq)),
				Seq:       seq,
				Timestamp: timestamp,
				Kind:      "tool_call",
				ToolName:  strings.TrimSpace(block.Name),
				CallID:    callID,
				Input:     string(input),
				Status:    "running",
				Partial:   true,
			}
			*events = append(*events, event)
			eventByCall[callID] = len(*events) - 1
		}
	}
	stopReason = strings.ToLower(strings.TrimSpace(stopReason))
	switch stopReason {
	case "tooluse":
		if !b.activityLifecycle.running() {
			b.activityLifecycle.start(
				providerActivityID(firstNonEmpty(b.sessionID, b.sourceID), entry.ID, seq),
				timestamp,
			)
		}
	case "error":
		if strings.TrimSpace(errorMessage) != "" {
			seq++
			event := CodexConversationEvent{
				ID:        firstNonEmpty(entry.ID+"-error", fmt.Sprintf("%s:error:%d", b.sourceID, seq)),
				Seq:       seq,
				Timestamp: timestamp,
				Kind:      "status",
				Title:     "error",
				Body:      strings.TrimSpace(errorMessage),
				Status:    "failed",
			}
			if b.turnEndsHere {
				// The turn ended on it: the provider's refusal is the turn's
				// reply, kept as such in Brain's Chat.
				event.ProviderError = &ProviderActivityError{Message: firstLine(errorMessage)}
			}
			*events = append(*events, event)
		}
		settleRunningPiTools(events, "failed")
		if hasDescendant {
			// The error record has a descendant on the active parent chain: the
			// provider recovered and continued (for example an upstream HTTP
			// error that Pi retried inside the same user turn). This is a
			// recoverable intermediate response, never a terminal Activity —
			// the current Activity stays live until a real terminal boundary.
		} else {
			b.activityLifecycle.settle("", ProviderActivityFailed, timestamp)
		}
	case "aborted":
		settleRunningPiTools(events, "cancelled")
		b.activityLifecycle.settle("", ProviderActivityInterrupted, timestamp)
	case "stop", "length":
		b.activityLifecycle.settle("", ProviderActivityCompleted, timestamp)
	}
	return seq
}

// settleRunningPiTools converges still-running tool calls at an authoritative
// assistant turn boundary (abort/error) so the Interface never leaves a tool
// permanently "running" after the turn ended.
func settleRunningPiTools(events *[]CodexConversationEvent, status string) {
	for i := range *events {
		event := &(*events)[i]
		if event.Kind != "tool_call" {
			continue
		}
		current := strings.ToLower(strings.TrimSpace(event.Status))
		if current == "running" || current == "pending" || event.Partial {
			event.Status = status
			event.Partial = false
		}
	}
}

type piContentBlock struct {
	Type      string         `json:"type"`
	Text      string         `json:"text"`
	Thinking  string         `json:"thinking"`
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

func piUserText(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return ""
	}
	if raw[0] == '"' {
		var text string
		if json.Unmarshal(raw, &text) == nil {
			return text
		}
	}
	return piContentText(raw)
}

func piContentText(raw json.RawMessage) string {
	blocks := piContentBlocks(raw)
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Type == "text" || block.Type == "" {
			if text := strings.TrimSpace(block.Text); text != "" {
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func piContentBlocks(raw json.RawMessage) []piContentBlock {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	if raw[0] == '"' {
		var text string
		if json.Unmarshal(raw, &text) == nil {
			return []piContentBlock{{Type: "text", Text: text}}
		}
	}
	var blocks []piContentBlock
	if json.Unmarshal(raw, &blocks) == nil {
		return blocks
	}
	return nil
}

func scanJSONLLines(path string, consume func(lineNumber int, line []byte)) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	reader := bufio.NewReader(file)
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

// PiStreamKey is the stream key of a Pi reply's text block: the message by the
// timestamp Pi stamps on it when the reply starts (kept in the session file)
// and the block's place among the message's text blocks, from 1. It is the key
// the live text gives the same block while Pi's extension streams it.
func PiStreamKey(messageMillis int64, ordinal int) string {
	return ClaudeStreamKey("pi:"+strconv.FormatInt(messageMillis, 10), ordinal)
}

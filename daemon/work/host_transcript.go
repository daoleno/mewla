package work

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

// HostTranscriptIdentity is the stable provider conversation binding for a
// Brain Host Executor Session. SessionID/Path/DataRoot are provider-native
// (Codex rollout, Grok session dir, Claude jsonl, OpenCode ses_*, and so on).
// A previous executor's identity is not a valid binding for a new host.
type HostTranscriptIdentity struct {
	Provider  string
	SessionID string
	Path      string
	DataRoot  string
}

// Bound reports whether the identity names a provider conversation.
func (identity HostTranscriptIdentity) Bound() bool {
	return strings.TrimSpace(identity.SessionID) != "" || strings.TrimSpace(identity.Path) != ""
}

// Codex converts the host identity into the Codex-specific rollout shape.
func (identity HostTranscriptIdentity) Codex() CodexTranscriptIdentity {
	return CodexTranscriptIdentity{
		SessionID: strings.TrimSpace(identity.SessionID),
		Path:      strings.TrimSpace(identity.Path),
		DataRoot:  strings.TrimSpace(identity.DataRoot),
	}
}

func hostTranscriptFromCodex(provider string, identity CodexTranscriptIdentity) HostTranscriptIdentity {
	return HostTranscriptIdentity{
		Provider:  strings.ToLower(strings.TrimSpace(provider)),
		SessionID: strings.TrimSpace(identity.SessionID),
		Path:      strings.TrimSpace(identity.Path),
		DataRoot:  strings.TrimSpace(identity.DataRoot),
	}
}

// ResolveHostTranscriptIdentityForAgent binds the live host process to its
// current provider conversation. An existing identity is kept only when it
// still belongs to that provider; a previous executor's transcript cannot win.
func ResolveHostTranscriptIdentityForWorker(
	worker classifier.Worker,
	existing HostTranscriptIdentity,
	provider string,
) HostTranscriptIdentity {
	provider = normalizeHostTranscriptProvider(provider, worker)
	existing = normalizeHostTranscriptIdentity(existing)
	if !hostIdentityUsable(existing, provider) {
		existing = HostTranscriptIdentity{}
	}
	if hostIdentityUsable(existing, provider) && provider != WorkerProviderCodex && provider != "" {
		// A live Claude process may move to a new session in place (/branch);
		// its registry record is authoritative over the saved binding.
		if provider == WorkerProviderClaude {
			// A saved path Claude does not write (a resumed conversation lives
			// in the folder it was born in) is replaced the same way.
			if sessionID, path, ok := ClaudeLiveSessionTranscript(worker); ok && (sessionID != existing.SessionID || path != existing.Path) {
				return HostTranscriptIdentity{
					Provider:  provider,
					SessionID: sessionID,
					Path:      path,
					DataRoot:  hostDataRootForPath(path, provider),
				}
			}
		}
		existing.Provider = provider
		return existing
	}

	switch provider {
	case WorkerProviderCodex, "":
		resolved := ResolveCodexTranscriptIdentityForWorker(worker, existing.Codex())
		out := hostTranscriptFromCodex(WorkerProviderCodex, resolved)
		if provider != "" {
			out.Provider = provider
		}
		return out
	case WorkerProviderAntigravity:
		// The id is the binding; whether agy can replay the conversation is the
		// reader's question, not the binding's.
		return resolveAntigravityTranscriptIdentity(worker)
	default:
		conversation, err := NewProviderConversationReader().Load(worker, provider, time.Now().UTC())
		if err != nil || !conversation.Available {
			return HostTranscriptIdentity{Provider: provider}
		}
		sessionID := strings.TrimSpace(conversation.SessionID)
		path := strings.TrimSpace(conversation.Path)
		if sessionID == "" && path == "" {
			return HostTranscriptIdentity{Provider: provider}
		}
		return HostTranscriptIdentity{
			Provider:  provider,
			SessionID: sessionID,
			Path:      path,
			DataRoot:  hostDataRootForPath(path, provider),
		}
	}
}

// LoadHostConversationByIdentity loads the bound host conversation through the
// existing provider readers. It never invents a second parser and never falls
// back to a different provider's transcript.
func LoadHostConversationByIdentity(identity HostTranscriptIdentity) (CodexConversation, error) {
	identity = normalizeHostTranscriptIdentity(identity)
	if !identity.Bound() {
		return CodexConversation{
			Available: false,
			Reason:    "host_transcript_unbound",
			Events:    []CodexConversationEvent{},
		}, nil
	}
	return NewProviderConversationReader().LoadByIdentity(identity)
}

// LoadClaudeHostConversationSince reads a bound Claude transcript for proving
// what the Host was given: it holds every event written after since and the
// turns they happened in, where LoadByIdentity keeps the newest that Chat shows.
func LoadClaudeHostConversationSince(identity HostTranscriptIdentity, since time.Time) (CodexConversation, error) {
	return NewProviderConversationReader().loadBoundFileConversation(identity, claudeConversationSource, func(path string) (CodexConversation, error) {
		return parseClaudeConversationSince(path, since)
	})
}

// LoadByIdentity reads a previously bound provider conversation. Source
// selection is the identity; cwd matching is not authority.
func (r *ProviderConversationReader) LoadByIdentity(identity HostTranscriptIdentity) (CodexConversation, error) {
	if r == nil {
		r = NewProviderConversationReader()
	}
	r.stamp = 0
	identity = normalizeHostTranscriptIdentity(identity)
	if HostTranscriptIdentityConflictsWithProvider(identity, identity.Provider) {
		r.resetSource()
		return CodexConversation{Available: false, Reason: "host_transcript_provider_mismatch", Events: []CodexConversationEvent{}}, nil
	}
	if !identity.Bound() {
		r.resetSource()
		return CodexConversation{
			Available: false,
			Reason:    "host_transcript_unbound",
			Events:    []CodexConversationEvent{},
		}, nil
	}

	switch identity.Provider {
	case WorkerProviderCodex, "":
		return r.loadCodexConversationByIdentity(identity.Codex())
	case WorkerProviderGrok:
		return r.loadBoundGrokConversation(identity)
	case WorkerProviderClaude:
		return r.loadBoundFileConversation(identity, claudeConversationSource, r.loadClaudeConversation)
	case WorkerProviderDSH:
		return r.loadBoundFileConversation(identity, dshConversationSource, r.loadDSHConversation)
	case WorkerProviderPi:
		return r.loadBoundFileConversation(identity, piConversationSource, r.loadPiConversation)
	case WorkerProviderOpenCode:
		return r.loadBoundOpenCodeConversation(identity)
	case WorkerProviderAntigravity:
		if strings.HasSuffix(identity.Path, ".jsonl") {
			// The log of Mewla's own Session program.
			return r.loadBoundFileConversation(identity, antigravitySessionSource, func(path string) (CodexConversation, error) {
				return r.loadFileConversation(WorkerProviderAntigravity, path, ParseAntigravitySessionLog)
			})
		}
		id := firstNonEmpty(identity.SessionID, strings.TrimSuffix(filepath.Base(identity.Path), ".db"))
		return r.loadAntigravityConversationByID(id)
	default:
		r.resetSource()
		return CodexConversation{
			Available: false,
			Reason:    "not_structured_agent",
			Events:    []CodexConversationEvent{},
		}, nil
	}
}

// HostTranscriptIdentityConflictsWithProvider rejects positive evidence of a
// different provider, including bindings persisted by an older Host-switch
// race. Missing, partial and legacy headers are not proof of a mismatch and
// must not destroy a resumable native identity. Inspect structured metadata,
// never directory names: provider data roots can be customized.
func HostTranscriptIdentityConflictsWithProvider(identity HostTranscriptIdentity, provider string) bool {
	identity = normalizeHostTranscriptIdentity(identity)
	provider = strings.ToLower(strings.TrimSpace(provider))
	if identity.Provider != "" && provider != "" && identity.Provider != provider {
		return true
	}
	if identity.Path == "" || (provider != WorkerProviderCodex && provider != WorkerProviderClaude) {
		return false
	}
	file, err := os.Open(identity.Path)
	if err != nil {
		return false
	}
	defer file.Close()
	scanner := bufio.NewScanner(io.LimitReader(file, maxCodexMetaReadBytes))
	scanner.Buffer(make([]byte, 4096), maxCodexMetaRecordBytes)
	for records := 0; records < maxCodexMetaRecords && scanner.Scan(); records++ {
		var header struct {
			Type      string `json:"type"`
			SessionID string `json:"sessionId"`
			Payload   struct {
				ID string `json:"id"`
			} `json:"payload"`
		}
		if json.Unmarshal(scanner.Bytes(), &header) != nil {
			continue
		}
		if header.Type == "session_meta" && header.Payload.ID != "" {
			return provider != WorkerProviderCodex
		}
		if header.SessionID != "" && (header.Type == "user" || header.Type == "assistant" || header.Type == "system") {
			return provider != WorkerProviderClaude
		}
	}
	return false
}

func (r *ProviderConversationReader) loadBoundGrokConversation(identity HostTranscriptIdentity) (CodexConversation, error) {
	path := strings.TrimSpace(identity.Path)
	if path == "" || !hostIdentityUsable(identity, WorkerProviderGrok) {
		r.resetSource()
		return CodexConversation{
			Available: false,
			Reason:    "transcript_not_found",
			Events:    []CodexConversationEvent{},
		}, nil
	}
	conversation, err := r.loadGrokConversation(path)
	if err != nil {
		return CodexConversation{}, err
	}
	conversation.Available = true
	conversation.Source = "grok_session"
	conversation.Path = path
	conversation.SessionID = firstNonEmpty(conversation.SessionID, identity.SessionID, filepath.Base(path))
	if conversation.Events == nil {
		conversation.Events = []CodexConversationEvent{}
	}
	return conversation, nil
}

func (r *ProviderConversationReader) loadBoundFileConversation(
	identity HostTranscriptIdentity,
	source string,
	load func(string) (CodexConversation, error),
) (CodexConversation, error) {
	path := strings.TrimSpace(identity.Path)
	if path == "" {
		r.resetSource()
		return CodexConversation{
			Available: false,
			Reason:    "transcript_not_found",
			Events:    []CodexConversationEvent{},
		}, nil
	}
	if _, err := os.Stat(path); err != nil {
		r.resetSource()
		return CodexConversation{
			Available: false,
			Reason:    "transcript_not_found",
			Events:    []CodexConversationEvent{},
		}, nil
	}
	conversation, err := load(path)
	if err != nil {
		return CodexConversation{}, err
	}
	conversation.Available = true
	conversation.Source = firstNonEmpty(conversation.Source, source)
	conversation.Path = path
	conversation.SessionID = firstNonEmpty(conversation.SessionID, identity.SessionID, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	if conversation.Events == nil {
		conversation.Events = []CodexConversationEvent{}
	}
	return conversation, nil
}

func (r *ProviderConversationReader) loadBoundOpenCodeConversation(identity HostTranscriptIdentity) (CodexConversation, error) {
	sessionID := strings.TrimSpace(identity.SessionID)
	if sessionID == "" {
		r.resetSource()
		return CodexConversation{
			Available: false,
			Reason:    "transcript_not_found",
			Events:    []CodexConversationEvent{},
		}, nil
	}
	conversation, err := r.loadOpenCodeConversation(sessionID)
	if err != nil {
		return CodexConversation{}, err
	}
	conversation.Available = true
	conversation.SessionID = firstNonEmpty(conversation.SessionID, sessionID)
	if conversation.Events == nil {
		conversation.Events = []CodexConversationEvent{}
	}
	return conversation, nil
}

func normalizeHostTranscriptProvider(provider string, worker classifier.Worker) string {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" || provider == WorkerProviderCustom {
		provider = InferWorkerProvider(worker.Command, worker.Name)
	}
	return provider
}

func normalizeHostTranscriptIdentity(identity HostTranscriptIdentity) HostTranscriptIdentity {
	identity.Provider = strings.ToLower(strings.TrimSpace(identity.Provider))
	identity.SessionID = strings.TrimSpace(identity.SessionID)
	identity.Path = strings.TrimSpace(identity.Path)
	identity.DataRoot = strings.TrimSpace(identity.DataRoot)
	return identity
}

func hostIdentityUsable(identity HostTranscriptIdentity, provider string) bool {
	identity = normalizeHostTranscriptIdentity(identity)
	provider = strings.ToLower(strings.TrimSpace(provider))
	if identity.Provider != "" && provider != "" && identity.Provider != provider {
		return false
	}
	if !identity.Bound() {
		return false
	}
	switch provider {
	case WorkerProviderGrok:
		return grokSessionDirUsable(identity.Path)
	case WorkerProviderCodex, "":
		if identity.Path != "" {
			info, err := os.Stat(identity.Path)
			return err == nil && !info.IsDir()
		}
		return identity.SessionID != ""
	case WorkerProviderOpenCode:
		// The session lives behind the OpenCode service; the id is the identity.
		return strings.HasPrefix(identity.SessionID, "ses")
	default:
		if identity.Path == "" {
			return false
		}
		_, err := os.Stat(identity.Path)
		return err == nil
	}
}

func grokSessionDirUsable(path string) bool {
	path = strings.TrimSpace(path)
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return false
	}
	if _, err := os.Stat(filepath.Join(path, grokChatHistoryFile)); err == nil {
		return true
	}
	_, err = os.Stat(filepath.Join(path, grokSummaryFile))
	return err == nil
}

func hostDataRootForPath(path, provider string) string {
	path = filepath.Clean(strings.TrimSpace(path))
	if path == "" {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case WorkerProviderCodex:
		return dataRootForPath(path, nil)
	case WorkerProviderClaude:
		const marker = string(os.PathSeparator) + ".claude" + string(os.PathSeparator)
		if index := strings.Index(path, marker); index >= 0 {
			return path[:index] + string(os.PathSeparator) + ".claude"
		}
	case WorkerProviderGrok:
		const marker = string(os.PathSeparator) + ".grok" + string(os.PathSeparator)
		if index := strings.Index(path, marker); index > 0 {
			return path[:index]
		}
	}
	return ""
}

// IsPrivateHostPrompt reports Brain activation/bootstrap/handoff inputs that must never
// become visible Interface rows.
func IsPrivateHostPrompt(body string) bool {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return false
	}
	if strings.Contains(trimmed, "Brain host executor handoff:") {
		return true
	}
	if strings.Contains(trimmed, "Brain Host activation contract:") {
		return true
	}
	if strings.Contains(trimmed, "You are Brain inside ") {
		return true
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "treat this bootstrap as a map") {
		return true
	}
	return isGrokBootstrapUserMessage(trimmed)
}

// SuppressPrivateHostTurns drops every private Host prompt and its resulting
// assistant/tool output. A later public user turn ends suppression, including
// when activation is injected after earlier public history on native resume.
func SuppressPrivateHostTurns(events []CodexConversationEvent) []CodexConversationEvent {
	if len(events) == 0 {
		return events
	}
	suppressPrivateOutput := true
	// out stays nil, and the caller keeps the events it passed, until the first
	// event is dropped: a conversation with nothing private in it is the usual
	// one, and copying it for every read would be the cost of reading it.
	var out []CodexConversationEvent
	for index, event := range events {
		keep := true
		switch strings.TrimSpace(event.Kind) {
		case "user_message":
			if event.Origin == ConversationOriginProvider {
				// The agent's own record (Claude's compaction summary) is
				// never a private prompt, though it opens with a
				// <system-reminder> as a bootstrap does: kept, Chat shows it as
				// "Conversation compacted". The conversation it continues is
				// the public one, and so is what the agent says next.
				suppressPrivateOutput = false
			} else if IsPrivateHostPrompt(event.Body) {
				suppressPrivateOutput = true
				keep = false
			} else {
				suppressPrivateOutput = false
			}
		default:
			keep = !suppressPrivateOutput
		}
		if !keep {
			if out == nil {
				out = append(make([]CodexConversationEvent, 0, len(events)), events[:index]...)
			}
			continue
		}
		if out != nil {
			out = append(out, event)
		}
	}
	if out == nil {
		return events
	}
	return out
}

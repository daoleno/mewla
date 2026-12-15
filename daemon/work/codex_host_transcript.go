package work

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/workerproc"
)

// CodexTranscriptIdentity is the stable provider transcript binding for a Host
// Executor Session. It is established from the target host process/executor
// session (provider data root + rollout/session path) and survives cwd moves.
type CodexTranscriptIdentity struct {
	SessionID string
	Path      string
	// DataRoot is the provider process HOME / data root that owns .codex.
	// Daemon os.UserHomeDir is never the owner when this is set.
	DataRoot string
}

// boundCodexIdentity is the transcript of a Codex that Mewla started, named by
// the thread it announced rather than found by the files its process holds
// open. The announcement is the binding from the moment it is made: Codex
// names a new thread's rollout before it writes the file (at the first turn),
// and in that gap the process may hold some other conversation's rollout open
// (a startup read of its history), which must never stand in for it.
func boundCodexIdentity(worker classifier.Worker) (CodexTranscriptIdentity, bool) {
	path := strings.TrimSpace(CodexBoundRollout(worker.ID))
	if path == "" {
		return CodexTranscriptIdentity{}, false
	}
	return CodexTranscriptIdentity{
		SessionID: sessionIDFromCodexRolloutPath(path),
		Path:      path,
		DataRoot:  dataRootForPath(path, providerDataRootsForProcessTree(worker.ProcessID)),
	}, true
}

// CodexAnnouncementContradicts reports that a Codex Worker Mewla started has
// announced a thread other than the one identity names: a binding proven
// before the announcement, or from a file the process merely had open, is
// then stale however recently it was proven. It runs on every capture tick, so
// it compares names only: no file is opened and no process is listed.
func CodexAnnouncementContradicts(worker classifier.Worker, identity CodexTranscriptIdentity) bool {
	announced := strings.TrimSpace(CodexBoundRollout(worker.ID))
	if announced == "" {
		return false
	}
	if path := strings.TrimSpace(identity.Path); path != "" {
		return filepath.Clean(path) != filepath.Clean(announced)
	}
	session, named := strings.TrimSpace(identity.SessionID), codexRolloutNameSessionID(announced)
	return session != "" && named != "" && session != named
}

// ResolveCodexTranscriptIdentity binds a live Codex process tree to its
// provider session/path. Open rollout FDs and the process environment data
// root win over daemon HOME and current cwd.
func ResolveCodexTranscriptIdentity(processID int) (CodexTranscriptIdentity, bool) {
	if processID <= 0 {
		return CodexTranscriptIdentity{}, false
	}
	dataRoots := providerDataRootsForProcessTree(processID)
	openPaths := openCodexRolloutPathsForProcess(processID)
	envSessionID := strings.TrimSpace(firstProcessTreeEnvironValue(processID, "CODEX_THREAD_ID"))

	if len(openPaths) > 1 {
		return CodexTranscriptIdentity{}, false
	}
	if len(openPaths) == 1 {
		path := openPaths[0]
		sessionID := sessionIDFromCodexRolloutPath(path)
		if sessionID == "" {
			sessionID = envSessionID
		}
		dataRoot := dataRootForPath(path, dataRoots)
		return CodexTranscriptIdentity{
			SessionID: sessionID,
			Path:      path,
			DataRoot:  dataRoot,
		}, true
	}

	if envSessionID != "" {
		for _, root := range dataRoots {
			if row, ok, err := lookupCodexThreadByIDInRoot(envSessionID, root); err == nil && ok {
				path := strings.TrimSpace(row.RolloutPath)
				if path == "" {
					continue
				}
				if _, err := os.Stat(path); err != nil {
					continue
				}
				return CodexTranscriptIdentity{
					SessionID: envSessionID,
					Path:      path,
					DataRoot:  root,
				}, true
			}
		}
		// Daemon HOME is only a last-resort fallback, never the owner while a
		// process-local data root exists.
		if len(dataRoots) == 0 {
			if row, ok, err := lookupCodexThreadByIDInRoot(envSessionID, ""); err == nil && ok {
				path := strings.TrimSpace(row.RolloutPath)
				if path != "" {
					if _, err := os.Stat(path); err == nil {
						return CodexTranscriptIdentity{SessionID: envSessionID, Path: path}, true
					}
				}
			}
		}
	}

	if len(dataRoots) == 0 {
		return CodexTranscriptIdentity{}, false
	}
	return CodexTranscriptIdentity{DataRoot: dataRoots[0]}, false
}

// ResolveCodexTranscriptIdentityForWorker follows a single rollout open by the
// Host process tree, including native thread switches within the same process.
// Without unambiguous live evidence, retain the durable binding. Cwd matching
// and a process's inherited thread ID cannot override an existing binding.
func ResolveCodexTranscriptIdentityForWorker(
	worker classifier.Worker,
	existing CodexTranscriptIdentity,
) CodexTranscriptIdentity {
	if identity, ok := boundCodexIdentity(worker); ok {
		return identity
	}
	existing.SessionID = strings.TrimSpace(existing.SessionID)
	existing.Path = strings.TrimSpace(existing.Path)
	existing.DataRoot = strings.TrimSpace(existing.DataRoot)
	paths := openCodexRolloutPathsForProcess(worker.ProcessID)
	if len(paths) > 1 {
		return existing
	}
	if len(paths) == 1 {
		path := paths[0]
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return CodexTranscriptIdentity{
				SessionID: sessionIDFromCodexRolloutPath(path),
				Path:      path,
				DataRoot:  dataRootForPath(path, providerDataRootsForProcessTree(worker.ProcessID)),
			}
		}
	}
	if existing.Path != "" {
		if _, err := os.Stat(existing.Path); err == nil {
			if existing.SessionID == "" {
				existing.SessionID = sessionIDFromCodexRolloutPath(existing.Path)
			}
			if existing.DataRoot == "" {
				existing.DataRoot = dataRootForPath(existing.Path, nil)
			}
			return existing
		}
	}
	if existing.SessionID != "" {
		roots := []string{}
		if existing.DataRoot != "" {
			roots = append(roots, existing.DataRoot)
		}
		roots = append(roots, providerDataRootsForProcessTree(worker.ProcessID)...)
		for _, root := range uniqueStrings(roots) {
			if row, ok, err := lookupCodexThreadByIDInRoot(existing.SessionID, root); err == nil && ok {
				path := strings.TrimSpace(row.RolloutPath)
				if path == "" {
					continue
				}
				if _, err := os.Stat(path); err != nil {
					continue
				}
				return CodexTranscriptIdentity{
					SessionID: existing.SessionID,
					Path:      path,
					DataRoot:  firstNonEmpty(root, existing.DataRoot),
				}
			}
		}
	}
	if resolved, ok := ResolveCodexTranscriptIdentity(worker.ProcessID); ok {
		return resolved
	}
	return existing
}

// LoadCodexConversationByIdentity loads a Codex rollout by stable session/path
// identity under the bound provider data root. It never selects "latest by cwd".
func LoadCodexConversationByIdentity(identity CodexTranscriptIdentity) (CodexConversation, error) {
	return NewProviderConversationReader().loadCodexConversationByIdentity(identity)
}

// loadCodexConversationByIdentity is the reader-owning form. An unchanged
// rollout reuses this reader's parsed source instead of reparsing the tail, so
// callers that poll an identity (Host transcript capture) only pay the source
// stat check. Read errors still surface unchanged: a missing or unreadable
// rollout is never masked by retained state.
func (r *ProviderConversationReader) loadCodexConversationByIdentity(identity CodexTranscriptIdentity) (CodexConversation, error) {
	identity.SessionID = strings.TrimSpace(identity.SessionID)
	identity.Path = strings.TrimSpace(identity.Path)
	identity.DataRoot = strings.TrimSpace(identity.DataRoot)
	path := identity.Path
	if path == "" && identity.SessionID != "" {
		row, ok, err := lookupCodexThreadByIDInRoot(identity.SessionID, identity.DataRoot)
		if err != nil {
			return CodexConversation{}, err
		}
		if !ok {
			return CodexConversation{
				Available: false,
				Reason:    "transcript_not_found",
				Events:    []CodexConversationEvent{},
			}, nil
		}
		path = strings.TrimSpace(row.RolloutPath)
	}
	if path == "" {
		return CodexConversation{
			Available: false,
			Reason:    "transcript_not_found",
			Events:    []CodexConversationEvent{},
		}, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return CodexConversation{
			Available: false,
			Reason:    "transcript_not_found",
			Events:    []CodexConversationEvent{},
		}, nil
	}
	conversation, err := r.loadCodexConversation(path)
	if err != nil {
		return CodexConversation{}, err
	}
	conversation.Available = true
	conversation.Source = "codex_rollout"
	conversation.Path = path
	if conversation.SessionID == "" {
		conversation.SessionID = identity.SessionID
	}
	if conversation.SessionID == "" {
		conversation.SessionID = sessionIDFromCodexRolloutPath(path)
	}
	if conversation.SessionID == "" {
		if meta, metaErr := readCodexMeta(path); metaErr == nil {
			conversation.SessionID = strings.TrimSpace(meta.ID)
			conversation.CWD = firstNonEmpty(conversation.CWD, meta.CWD)
		}
	}
	updated := info.ModTime()
	conversation.Updated = &updated
	if conversation.Events == nil {
		conversation.Events = []CodexConversationEvent{}
	}
	return conversation, nil
}

// PreferHostBoundConversation returns the bound host transcript when the live
// agent snapshot is unavailable, empty of durable chat, or attached a different
// rollout via cwd matching. Cwd must not override the Host Session bind.
func PreferHostBoundConversation(live, bound CodexConversation) CodexConversation {
	if !bound.Available {
		return live
	}
	if !live.Available || len(live.Events) == 0 {
		return bound
	}
	if strings.TrimSpace(live.Path) != "" &&
		strings.TrimSpace(bound.Path) != "" &&
		filepath.Clean(live.Path) != filepath.Clean(bound.Path) {
		return bound
	}
	return live
}

func lookupCodexThreadByIDInRoot(sessionID, dataRoot string) (codexThreadRow, bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return codexThreadRow{}, false, nil
	}
	dbPath, ok, err := codexStateDBPath(dataRoot)
	if err != nil || !ok {
		return codexThreadRow{}, false, err
	}
	rows, err := queryCodexThreadByID(dbPath, sessionID)
	if err != nil {
		return codexThreadRow{}, false, err
	}
	if len(rows) == 0 {
		return codexThreadRow{}, false, nil
	}
	return rows[0], true, nil
}

func codexStateDBPath(dataRoot string) (string, bool, error) {
	dataRoot = strings.TrimSpace(dataRoot)
	if dataRoot == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false, err
		}
		dataRoot = home
	}
	dbPath := filepath.Join(dataRoot, ".codex", "state_5.sqlite")
	if _, err := os.Stat(dbPath); err != nil {
		return "", false, nil
	}
	return dbPath, true, nil
}

func providerDataRootsForProcessTree(processID int) []string {
	var roots []string
	for _, pid := range append([]int{processID}, procDescendantPIDs(processID)...) {
		if home := strings.TrimSpace(procEnvironValue(pid, "HOME")); home != "" {
			roots = append(roots, filepath.Clean(home))
		}
	}
	return uniqueStrings(roots)
}

func firstProcessTreeEnvironValue(processID int, key string) string {
	for _, pid := range append([]int{processID}, procDescendantPIDs(processID)...) {
		if value := strings.TrimSpace(procEnvironValue(pid, key)); value != "" {
			return value
		}
	}
	return ""
}

func dataRootForPath(path string, preferred []string) string {
	path = filepath.Clean(strings.TrimSpace(path))
	for _, root := range preferred {
		root = filepath.Clean(strings.TrimSpace(root))
		if root == "" {
			continue
		}
		prefix := root + string(os.PathSeparator) + ".codex" + string(os.PathSeparator)
		if strings.HasPrefix(path, prefix) || path == filepath.Join(root, ".codex") {
			return root
		}
	}
	const marker = string(os.PathSeparator) + ".codex" + string(os.PathSeparator) + "sessions" + string(os.PathSeparator)
	if index := strings.Index(path, marker); index > 0 {
		return path[:index]
	}
	return ""
}

func sessionIDFromCodexRolloutPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if meta, err := readCodexMeta(path); err == nil {
		if id := strings.TrimSpace(meta.ID); id != "" {
			return id
		}
	}
	return codexRolloutNameSessionID(path)
}

// codexRolloutNameSessionID is the thread id a rollout's file name carries
// (rollout-<timestamp>-<uuid>.jsonl), read from the name alone.
func codexRolloutNameSessionID(path string) string {
	base := strings.TrimSuffix(filepath.Base(strings.TrimSpace(path)), ".jsonl")
	if !strings.HasPrefix(base, "rollout-") {
		return ""
	}
	parts := strings.Split(base, "-")
	if len(parts) < 6 {
		return ""
	}
	return strings.Join(parts[len(parts)-5:], "-")
}

func procEnvironValue(processID int, key string) string {
	if processID <= 0 || strings.TrimSpace(key) == "" {
		return ""
	}
	prefix := key + "="
	for _, entry := range workerproc.Environ(processID) {
		if strings.HasPrefix(entry, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(entry, prefix))
		}
	}
	return ""
}

func procDescendantPIDs(root int) []int {
	return workerproc.Descendants(root)
}

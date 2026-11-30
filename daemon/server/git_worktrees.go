package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/platform"
	"github.com/daoleno/mewla/daemon/work"
)

// A Worker is launched in a repository's shared checkout and then works in a linked worktree of
// it, so the folder a Session reports is not where its changes are. Git review follows the
// worktree the Session last ran a command or wrote a file in, and lists the repository's
// worktrees so the person can read any of them.

// gitWorktree is one entry of `git worktree list`.
type gitWorktree struct {
	Path     string
	Branch   string
	Detached bool
	Main     bool
}

// gitWorktreeInfo is a worktree as the status lists it.
type gitWorktreeInfo struct {
	Path string `json:"path"`
	// Name is the branch, the folder's name when HEAD is detached.
	Name     string `json:"name"`
	Detached bool   `json:"detached,omitempty"`
	Main     bool   `json:"main,omitempty"`
	// Touched: the Session ran a command or wrote a file here.
	Touched bool `json:"touched,omitempty"`
	// Changes counts the changed files (as git status lists them); nil when it was not counted in time.
	Changes *int `json:"changes,omitempty"`
}

const (
	gitWorktreeCountTimeout  = 5 * time.Second
	gitWorktreeCountParallel = 4
	// A Session's recent calls are read again at most this often per Session.
	gitWorktreeTouchTTL = 4 * time.Second
)

// listGitWorktrees lists the worktrees of the repository that holds dir: the main checkout first,
// then the linked ones that still exist. Bare entries and ones git has marked prunable are left
// out. Not a repository: an error (errNotGitRepository).
func listGitWorktrees(dir string) ([]gitWorktree, error) {
	out, err := gitCommandOutput(dir, false, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var list []gitWorktree
	var current *gitWorktree
	var bare, prunable bool
	first := true
	flush := func() {
		if current != nil && first {
			// git lists the main checkout first.
			current.Main = !bare
		}
		if current != nil {
			first = false
		}
		if current != nil && !bare && !prunable {
			if info, statErr := os.Stat(current.Path); statErr == nil && info.IsDir() {
				list = append(list, *current)
			}
		}
		current, bare, prunable = nil, false, false
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			current = &gitWorktree{Path: filepath.Clean(strings.TrimPrefix(line, "worktree "))}
		case current == nil:
		case strings.HasPrefix(line, "branch "):
			current.Branch = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
		case line == "detached":
			current.Detached = true
		case line == "bare":
			bare = true
		case line == "prunable" || strings.HasPrefix(line, "prunable "):
			prunable = true
		}
	}
	flush()
	return list, nil
}

func (w gitWorktree) name() string {
	if w.Branch != "" && !w.Detached {
		return w.Branch
	}
	return filepath.Base(w.Path)
}

func findGitWorktree(list []gitWorktree, path string) (gitWorktree, bool) {
	path = filepath.Clean(path)
	for _, worktree := range list {
		if samePath(worktree.Path, path) {
			return worktree, true
		}
	}
	return gitWorktree{}, false
}

func mainGitWorktree(list []gitWorktree) gitWorktree {
	for _, worktree := range list {
		if worktree.Main {
			return worktree
		}
	}
	return list[0]
}

func samePath(a, b string) bool {
	if a == b {
		return true
	}
	if ra, err := filepath.EvalSymlinks(a); err == nil {
		a = ra
	}
	if rb, err := filepath.EvalSymlinks(b); err == nil {
		b = rb
	}
	return a == b
}

// gitFolder is the folder a Git request acts on. The folder the Session reported, unless the
// repository has more than one worktree: then the one the person chose (`worktree`; the main
// checkout once that one is gone), else the one the Session last worked in, else the folder it
// reported.
func (s *Server) gitFolder(targetID, cwd, worktree string) string {
	if cwd == "" && targetID != "" && s.watcher != nil {
		if worker := s.watcher.GetWorker(targetID); worker != nil {
			cwd = worker.Cwd
		}
	}
	if cwd == "" {
		return ""
	}
	list, err := listGitWorktrees(cwd)
	if err != nil || len(list) < 2 {
		return cwd
	}
	if worktree != "" {
		if chosen, ok := findGitWorktree(list, worktree); ok {
			return chosen.Path
		}
		return mainGitWorktree(list).Path
	}
	if touched := s.touchedGitWorktrees(targetID, list); len(touched) > 0 {
		return touched[0].Path
	}
	return cwd
}

// touchedGitWorktrees are the worktrees the Session ran a command or wrote a file in, the last
// one first.
func (s *Server) touchedGitWorktrees(targetID string, list []gitWorktree) []gitWorktree {
	actions := s.sessionActions(targetID)
	if len(actions) == 0 {
		return nil
	}
	return touchedWorktrees(actions, list)
}

// touchedWorktrees names the worktrees whose folder the calls' words mention. Where it wrote
// files comes before where it only ran commands (a Worker in its worktree runs `git -C` on the
// shared checkout now and then, and has not moved), each newest first.
func touchedWorktrees(actions []work.ConversationAction, list []gitWorktree) []gitWorktree {
	var edits, commands []string
	for _, action := range actions {
		if action.Edit {
			edits = append(edits, action.Text)
		} else {
			commands = append(commands, action.Text)
		}
	}
	seen := map[string]bool{}
	var touched []gitWorktree
	for _, texts := range [][]string{edits, commands} {
		for _, worktree := range mentionedWorktrees(texts, list) {
			if !seen[worktree.Path] {
				seen[worktree.Path] = true
				touched = append(touched, worktree)
			}
		}
	}
	return touched
}

// mentionedWorktrees names, newest first, the worktrees whose folder a call's words mention.
func mentionedWorktrees(texts []string, list []gitWorktree) []gitWorktree {
	byLength := append([]gitWorktree(nil), list...)
	sort.SliceStable(byLength, func(a, b int) bool { return len(byLength[a].Path) > len(byLength[b].Path) })
	var touched []gitWorktree
	seen := map[string]bool{}
	for _, text := range texts {
		type hit struct {
			at       int
			worktree gitWorktree
		}
		var hits []hit
		claimed := map[int]bool{}
		for _, worktree := range byLength {
			for _, at := range pathMentions(text, worktree.Path) {
				if claimed[at] {
					continue
				}
				claimed[at] = true
				hits = append(hits, hit{at, worktree})
			}
		}
		// The call's last mention is where it ended up.
		sort.SliceStable(hits, func(a, b int) bool { return hits[a].at > hits[b].at })
		for _, h := range hits {
			if !seen[h.worktree.Path] {
				seen[h.worktree.Path] = true
				touched = append(touched, h.worktree)
			}
		}
	}
	return touched
}

// pathMentions are the offsets where text names the folder dir itself or something under it, not
// another folder whose name only begins or ends the same.
func pathMentions(text, dir string) []int {
	var at []int
	for from := 0; from < len(text); {
		index := strings.Index(text[from:], dir)
		if index < 0 {
			break
		}
		start := from + index
		end := start + len(dir)
		from = end
		if start > 0 && isPathChar(text[start-1]) {
			continue
		}
		if end < len(text) && isPathChar(text[end]) {
			continue
		}
		at = append(at, start)
	}
	return at
}

func isPathChar(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	// A "/" after the folder is what goes under it; the ones that cannot continue a name are not here.
	return c == '.' || c == '-' || c == '_' || c == '~' || c == '+' || c == '@' || c == '%'
}

// gitTouchCache keeps what each Session's recent calls said, so a page's several requests (and a
// chip refreshing after a turn) read the transcript once.
type gitTouchCache struct {
	mu      sync.Mutex
	entries map[string]*gitTouchEntry
}

type gitTouchEntry struct {
	mu      sync.Mutex
	reader  *work.ProviderConversationReader
	at      time.Time
	actions []work.ConversationAction
}

func (c *gitTouchCache) entry(targetID string) *gitTouchEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]*gitTouchEntry{}
	}
	entry := c.entries[targetID]
	if entry == nil {
		if len(c.entries) >= 64 {
			c.entries = map[string]*gitTouchEntry{}
		}
		entry = &gitTouchEntry{reader: work.NewProviderConversationReader()}
		c.entries[targetID] = entry
	}
	return entry
}

// sessionActions reads the Session's recent calls through the same reader its chat uses, so
// every agent that has a transcript answers the same way.
func (s *Server) sessionActions(targetID string) []work.ConversationAction {
	if s.sessionActionsOverride != nil {
		return s.sessionActionsOverride(targetID)
	}
	if targetID == "" || s.watcher == nil {
		return nil
	}
	entry := s.gitTouches.entry(targetID)
	entry.mu.Lock()
	defer entry.mu.Unlock()
	now := time.Now()
	if !entry.at.IsZero() && now.Sub(entry.at) < gitWorktreeTouchTTL {
		return entry.actions
	}
	entry.at = now
	entry.actions = nil
	resolved := s.resolveCodexConversationWorker(clientMessage{TargetID: targetID})
	if !resolved.ready || resolved.provider == "" {
		return nil
	}
	conversation, err := s.loadProviderConversation(entry.reader, resolved, now)
	if err != nil || !conversation.Available {
		return nil
	}
	entry.actions = work.ConversationActions(conversation)
	return entry.actions
}

// attachWorktrees adds the repository's worktrees to a status read in folder, when it has more
// than one. The main checkout names the repository.
func (s *Server) attachWorktrees(payload *gitDiffStatusPayload, targetID, folder string) {
	if !payload.Available {
		return
	}
	list, err := listGitWorktrees(folder)
	if err != nil || len(list) < 2 {
		return
	}
	payload.RepoName = filepath.Base(mainGitWorktree(list).Path)
	touched := s.touchedGitWorktrees(targetID, list)
	rank := map[string]int{}
	for index, worktree := range touched {
		rank[worktree.Path] = index + 1
	}
	infos := make([]gitWorktreeInfo, len(list))
	for index, worktree := range list {
		infos[index] = gitWorktreeInfo{Path: worktree.Path, Name: worktree.name(), Detached: worktree.Detached, Main: worktree.Main, Touched: rank[worktree.Path] > 0}
	}
	sort.SliceStable(infos, func(a, b int) bool {
		left, right := rank[infos[a].Path], rank[infos[b].Path]
		switch {
		case left > 0 && right > 0:
			return left < right
		case left > 0 || right > 0:
			return left > 0
		case infos[a].Main != infos[b].Main:
			return infos[a].Main
		}
		return infos[a].Name < infos[b].Name
	})
	countGitWorktreeChanges(infos, payload.RepoRoot, payload.FileCount)
	payload.Worktrees = infos
}

// countGitWorktreeChanges fills each worktree's changed-file count: the read one from the status
// already made, the others by `git status`, a few at a time, within a time budget (a count not
// made in it stays empty).
func countGitWorktreeChanges(infos []gitWorktreeInfo, readRoot string, readCount int) {
	ctx, cancel := context.WithTimeout(context.Background(), gitWorktreeCountTimeout)
	defer cancel()
	slots := make(chan struct{}, gitWorktreeCountParallel)
	var wait sync.WaitGroup
	for index := range infos {
		if samePath(infos[index].Path, readRoot) {
			count := readCount
			infos[index].Changes = &count
			continue
		}
		wait.Add(1)
		go func(info *gitWorktreeInfo) {
			defer wait.Done()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return
			}
			if count, ok := countGitStatusFiles(ctx, info.Path); ok {
				info.Changes = &count
			}
		}(&infos[index])
	}
	wait.Wait()
}

// countGitStatusFiles is how many files `git status` lists in the worktree, as the review counts them.
func countGitStatusFiles(ctx context.Context, root string) (int, bool) {
	cmd := platform.WithoutConsoleWindow(exec.CommandContext(ctx, "git", "-C", root, "status", "--porcelain=v1", "-z", "--untracked-files=normal"))
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return 0, false
	}
	records := strings.Split(string(out), "\x00")
	count := 0
	for index := 0; index < len(records); index++ {
		line := records[index]
		if len(line) < 4 || (line[0] == '!' && line[1] == '!') {
			continue
		}
		if line[0] == 'R' || line[0] == 'C' || line[1] == 'R' || line[1] == 'C' {
			index++
		}
		count++
	}
	return count, true
}

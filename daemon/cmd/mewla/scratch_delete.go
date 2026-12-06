package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/agentevents/claude"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/scratchdelete"
)

// Claude Code asks about `rm -rf "$(cat file)"` even in bypassPermissions
// (its "Dangerous rm operation on possibly-empty variable path" check), and no
// permission rule or PreToolUse answer settles it; the PermissionRequest hook
// does. Brain approved every such delete inside the Worker's own scratch, so
// this answers it: a delegated Worker's Bash command whose every statement
// scratchdelete understands and whose every deletion target resolves (symlinks
// followed) inside the Worker's own scratch or worktree is allowed at once and
// written to the Work with the resolved paths. Anything else goes to Brain as
// before.

const (
	scratchUnitEnv    = "MEWLA_WORKER_RESOURCE_UNIT"
	scratchDirEnv     = "MEWLA_BUILD_TMPDIR"
	scratchMarkerName = ".mewla-worker-unit"

	// maxOwnedWorktrees bounds what one Worker can have recorded.
	maxOwnedWorktrees = 64
)

// scratchHookEnv is what the hook forwards of its environment.
func scratchHookEnv(getenv func(string) string) map[string]string {
	env := map[string]string{}
	for _, name := range []string{scratchUnitEnv, scratchDirEnv} {
		if value := strings.TrimSpace(getenv(name)); value != "" {
			env[name] = value
		}
	}
	return env
}

// bashCommand is the command of a Bash tool call.
func bashCommand(payload claude.Payload) (string, bool) {
	if strings.TrimSpace(payload.ToolName) != "Bash" {
		return "", false
	}
	var input struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(payload.ToolInput, &input); err != nil || strings.TrimSpace(input.Command) == "" {
		return "", false
	}
	return input.Command, true
}

// scratchScope is what the delegated Worker owns, or false when that cannot be
// shown: the Worker is not delegated, the hook named no scratch, or the
// directory is not a scratch this daemon made for that unit (it sits directly
// under the daemon's scratch root and its ownership marker names the unit).
func (s *agentEventService) scratchScope(workerID string, env map[string]string) (scratchdelete.Scope, bool) {
	if s.scratchRoot == "" || !s.isDelegated(workerID) {
		return scratchdelete.Scope{}, false
	}
	unit, dir := env[scratchUnitEnv], env[scratchDirEnv]
	if unit == "" || dir == "" {
		return scratchdelete.Scope{}, false
	}
	scratch, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return scratchdelete.Scope{}, false
	}
	root, err := filepath.EvalSymlinks(s.scratchRoot)
	if err != nil || filepath.Dir(scratch) != root {
		return scratchdelete.Scope{}, false
	}
	marker, err := os.ReadFile(filepath.Join(scratch, scratchMarkerName))
	if err != nil || strings.TrimSpace(string(marker)) != unit {
		return scratchdelete.Scope{}, false
	}
	vars := map[string]string{
		"TMPDIR": scratch, "TMP": scratch, "TEMP": scratch, scratchDirEnv: scratch,
	}
	if s.worktreeRoot != "" {
		vars["MEWLA_WORKTREE_ROOT"] = s.worktreeRoot
	}
	return scratchdelete.Scope{Vars: vars, Scratch: scratch, Worktrees: s.worktreesOf(workerID)}, true
}

// worktreesOf are the worktrees the Worker owns: the one it was started in and
// the ones its own `git worktree add` commands made.
func (s *agentEventService) worktreesOf(workerID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.ownedWorktrees[workerID]...)
}

// noteLaunchWorktree records the worktree a Worker was started in. Only the
// SessionStart of a fresh start says where that was; later hooks carry a
// directory the Worker may have moved to.
func (s *agentEventService) noteLaunchWorktree(workerID string, payload claude.Payload) {
	if s.worktreeRoot == "" || payload.HookEvent != "SessionStart" || payload.Source != "startup" || payload.Cwd == "" {
		return
	}
	rel, err := filepath.Rel(s.worktreeRoot, payload.Cwd)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return
	}
	s.ownWorktrees(workerID, filepath.Join(s.worktreeRoot, strings.Split(rel, string(filepath.Separator))[0]))
}

// noteWorktreeAdds records the worktrees a Worker's Bash command is about to
// make, so deleting them later counts as deleting its own.
func (s *agentEventService) noteWorktreeAdds(workerID string, payload claude.Payload, env map[string]string) {
	command, ok := bashCommand(payload)
	if !ok || s.worktreeRoot == "" || !strings.Contains(command, "worktree") {
		return
	}
	scope, ok := s.scratchScope(workerID, env)
	if !ok {
		return
	}
	added := scratchdelete.WorktreeAdds(command, scope, s.worktreeRoot)
	if len(added) == 0 {
		return
	}
	s.ownWorktrees(workerID, added...)
}

func (s *agentEventService) ownWorktrees(workerID string, paths ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	owned := s.ownedWorktrees[workerID]
	for _, path := range paths {
		if len(owned) >= maxOwnedWorktrees {
			break
		}
		owned = append(owned, path)
	}
	s.ownedWorktrees[workerID] = owned
}

// allowScratchDelete answers a permission prompt for a Bash command that only
// deletes inside the Worker's own scratch or worktree. It returns the hook
// output and true when it did; the request then never reaches Brain.
func (s *agentEventService) allowScratchDelete(workerID string, payload claude.Payload, a agentevents.Approval, env map[string]string) (string, bool) {
	command, ok := bashCommand(payload)
	if !ok {
		return "", false
	}
	scope, ok := s.scratchScope(workerID, env)
	if !ok {
		return "", false
	}
	verdict := scratchdelete.Evaluate(command, scope)
	if !verdict.Allow {
		return "", false
	}
	output, ok := claude.Decision("allow")
	if !ok {
		return "", false
	}
	permissionLogger.Info("allowed a delete inside the Session's own scratch", applog.Session(workerID), slog.String("targets", strings.Join(verdict.Targets, ", ")))
	if s.gate.audit != nil {
		details := actionDetails(workerID, a)
		details["outcome"] = "auto_allowed"
		details["answered_by"] = "mewla"
		details["basis"] = "every deletion target resolves inside the Worker's own scratch or worktree"
		details["resolved_paths"] = verdict.Targets
		s.gate.audit(workerID, "auto_allowed", fmt.Sprintf("Allowed automatically, deletes only inside the Worker's own scratch or worktree (%s): %s", strings.Join(verdict.Targets, ", "), describeAction(a)), details)
	}
	return output, true
}

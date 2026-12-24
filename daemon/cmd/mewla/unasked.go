package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/agentevents/claude"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/deletecheck"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

// A Session that runs without permission prompts (Claude's bypassPermissions)
// was started not to ask, yet Claude still shows a few, about deletes it cannot
// read above all. Asking a person or Brain about those protected nothing: the
// same agent can run the delete from a script unasked. Mewla answers them
// itself, at once: yes, except for a delete of a whole place nobody means to
// delete (package deletecheck). The Work keeps one line of each.
//
// A question and a plan are not permission prompts and still reach the person,
// as do the prompts of a Session in a mode that asks.

const bypassMode = "bypassPermissions"

const (
	scratchUnitEnv    = "MEWLA_WORKER_RESOURCE_UNIT"
	scratchDirEnv     = "MEWLA_BUILD_TMPDIR"
	scratchMarkerName = ".mewla-worker-unit"
	worktreeRootEnv   = "MEWLA_WORKTREE_ROOT"

	// maxOwnedWorktrees bounds what one Session can have recorded.
	maxOwnedWorktrees = 64
)

// hookEnv is what the hook forwards of its environment.
func hookEnv(getenv func(string) string) map[string]string {
	env := map[string]string{}
	for _, name := range []string{scratchUnitEnv, scratchDirEnv, worktreeRootEnv, "TMPDIR"} {
		if value := strings.TrimSpace(getenv(name)); value != "" {
			env[name] = value
		}
	}
	return env
}

// needsThePerson reports a tool whose "permission prompt" is really a question
// or a plan.
func needsThePerson(tool string) bool {
	switch strings.TrimSpace(tool) {
	case "AskUserQuestion", "ExitPlanMode":
		return true
	}
	return false
}

// bashCommand is the command of a Bash tool call.
func bashCommand(payload claude.Payload) (string, bool) {
	if strings.TrimSpace(payload.ToolName) != "Bash" {
		return "", false
	}
	command := claude.BashCommand(payload.ToolInput)
	return command, command != ""
}

// answerUnasked answers a prompt of a Session that runs without them.
func (s *agentEventService) answerUnasked(workerID string, payload claude.Payload, a agentevents.Approval, env map[string]string) control.Response {
	if command, ok := bashCommand(payload); ok {
		if reason, refused := deletecheck.Refused(command, s.places(workerID, payload.Cwd, env)); refused {
			s.recordUnasked(workerID, a, "refused", "Refused a delete of a protected place", command, reason)
			return control.Response{OK: true, HookOutput: claude.DenyPrompt(reason)}
		}
		s.recordUnasked(workerID, a, "auto_allowed", "Allowed without asking", command, "")
	} else {
		s.recordUnasked(workerID, a, "auto_allowed", "Allowed without asking", a.Summary, "")
	}
	output, _ := claude.Decision("allow")
	return control.Response{OK: true, HookOutput: output}
}

// recordUnasked writes the trail of an answer nobody was asked about: one line
// on the Work, and in the log for a Session with none.
func (s *agentEventService) recordUnasked(workerID string, a agentevents.Approval, outcome, what, command, reason string) {
	line := truncateRunes(a.Tool+" "+strings.Join(strings.Fields(command), " "), actionRunes)
	permissionLogger.Info(what, applog.Session(workerID), slog.String("action", line), slog.String("outcome", outcome))
	if s.gate.audit == nil {
		return
	}
	details := actionDetails(workerID, a)
	details["outcome"], details["answered_by"] = outcome, "mewla"
	if reason != "" {
		details["basis"] = reason
	}
	s.gate.audit(workerID, outcome, fmt.Sprintf("%s: %s", what, line), details)
}

// places is what a Session's delete is checked against: the places nobody
// deletes, and what this Session owns.
func (s *agentEventService) places(workerID, cwd string, env map[string]string) deletecheck.Places {
	places := deletecheck.Places{Home: s.home, Cwd: cwd, Env: map[string]string{}}
	for _, dir := range []string{s.stateRoot, s.stateDir} {
		if dir != "" {
			places.State = append(places.State, dir)
		}
	}
	if s.home != "" {
		places.Workspace = []string{filepath.Join(s.home, "workspace")}
	}
	if s.scratchRoot != "" {
		places.ScratchRoots = []string{s.scratchRoot}
	}
	for _, name := range []string{"TMPDIR", scratchDirEnv, worktreeRootEnv} {
		if value := env[name]; value != "" {
			places.Env[name] = value
		}
	}
	if scratch, ok := s.scratchOf(env); ok {
		places.Own = append(places.Own, scratch)
		places.Env["TMP"], places.Env["TEMP"] = scratch, scratch
	}
	places.Own = append(places.Own, s.worktreesOf(workerID)...)
	return places
}

// scratchOf is the scratch directory the hook named, when it is one this daemon
// made for that unit: directly under the scratch root, its ownership marker
// naming the unit.
func (s *agentEventService) scratchOf(env map[string]string) (string, bool) {
	unit, dir := env[scratchUnitEnv], env[scratchDirEnv]
	if s.scratchRoot == "" || unit == "" || dir == "" {
		return "", false
	}
	scratch, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", false
	}
	root, err := filepath.EvalSymlinks(s.scratchRoot)
	if err != nil || filepath.Dir(scratch) != root {
		return "", false
	}
	marker, err := os.ReadFile(filepath.Join(scratch, scratchMarkerName))
	if err != nil || strings.TrimSpace(string(marker)) != unit {
		return "", false
	}
	return scratch, true
}

// worktreesOf are the Session's own worktrees: the linked worktree it was
// started in, and the ones its own `git worktree add` commands made (kept in
// memory; a restarted daemon knows only the first).
func (s *agentEventService) worktreesOf(workerID string) []string {
	var owned []string
	for _, worker := range s.workers() {
		if worker != nil && worker.ID == workerID {
			if dir, ok := s.linkedWorktree(worker.Cwd); ok {
				owned = append(owned, dir)
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append(owned, s.ownedWorktrees[workerID]...)
}

// linkedWorktree is the worktree cwd is in: under the worktree root, or cwd
// itself when its .git is the file a linked worktree has. A main checkout is
// never one.
func (s *agentEventService) linkedWorktree(cwd string) (string, bool) {
	if cwd == "" {
		return "", false
	}
	if s.worktreeRoot != "" {
		rel, err := filepath.Rel(s.worktreeRoot, cwd)
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.Join(s.worktreeRoot, strings.Split(rel, string(filepath.Separator))[0]), true
		}
	}
	info, err := os.Lstat(filepath.Join(cwd, ".git"))
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	return cwd, true
}

// noteWorktreeAdds records the worktrees a Session's Bash command is about to
// make, so deleting them later counts as deleting its own.
func (s *agentEventService) noteWorktreeAdds(workerID string, payload claude.Payload, env map[string]string) {
	command, ok := bashCommand(payload)
	if !ok || s.worktreeRoot == "" || !strings.Contains(command, "worktree") {
		return
	}
	added := deletecheck.WorktreeAdds(command, s.places(workerID, payload.Cwd, env), s.worktreeRoot)
	if len(added) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	owned := s.ownedWorktrees[workerID]
	for _, path := range added {
		if len(owned) < maxOwnedWorktrees {
			owned = append(owned, path)
		}
	}
	s.ownedWorktrees[workerID] = owned
}

// hookState is what a Session's last hooks reported that the screen reader
// needs when it finds a dialog there.
type hookState struct {
	mode string
	env  map[string]string
}

func (s *agentEventService) noteHook(workerID, mode string, env map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.hooked[workerID]
	if mode != "" {
		state.mode = mode
	}
	if len(env) > 0 {
		state.env = env
	}
	s.hooked[workerID] = state
}

func (s *agentEventService) hookStateOf(workerID string) hookState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hooked[workerID]
}

// unaskedPrompts is the screen reader's question about a permission dialog:
// whether the Session there runs without prompts, and whether Mewla says no.
// recorded is the mode the Session's transcript last names, for a Session no
// hook has spoken of since the daemon started.
func (s *agentEventService) unaskedPrompts(recorded func(classifier.Worker) string) watcher.UnaskedPrompts {
	return func(sessionID string, prompt classifier.Prompt) *watcher.UnaskedAnswer {
		var worker *classifier.Worker
		for _, candidate := range s.workers() {
			if candidate != nil && candidate.ID == sessionID {
				worker = candidate
			}
		}
		if worker == nil {
			return nil
		}
		state := s.hookStateOf(sessionID)
		if state.mode == "" {
			state.mode = recorded(*worker)
		}
		if state.mode != bypassMode {
			return nil
		}
		command := prompt.Request
		if prompt.Tool == "Bash" && prompt.Summary != "" {
			command = prompt.Summary
		}
		places := s.places(sessionID, worker.Cwd, state.env)
		if state.env == nil {
			// Which scratch is its own is not known, so none is judged.
			places.ScratchRoots = nil
		}
		reason, refuse := deletecheck.Refused(command, places)
		return &watcher.UnaskedAnswer{Refuse: refuse, Answered: func() {
			outcome, what := "auto_allowed", "Allowed without asking, on its screen"
			if refuse {
				outcome, what = "refused", "Refused a delete of a protected place, on its screen"
			}
			a := agentevents.Approval{ID: prompt.ID, Kind: "permission", Tool: firstNonEmptyString(prompt.Tool, "Bash"), Summary: command}
			s.recordUnasked(sessionID, a, outcome, what, command, reason)
		}}
	}
}

// The flags that start the other agents without prompts. Codex's
// (--dangerously-bypass-approvals-and-sandbox) is not here: under it Codex
// never asks.
const (
	antigravityUnaskedFlag = "--dangerously-skip-permissions"
	openCodeUnaskedFlag    = work.OpenCodeAutoFlag
)

// unaskedRequest is answerUnasked for an agent that asks over its own link: a
// permission request of a Session launched with flag. handled is false for one
// launched to ask; otherwise refused says Mewla says no.
func (s *agentEventService) unaskedRequest(workerID, flag string, a agentevents.Approval, command string) (refused, handled bool) {
	var worker *classifier.Worker
	for _, candidate := range s.workers() {
		if candidate != nil && candidate.ID == workerID {
			worker = candidate
		}
	}
	if worker == nil || !slices.Contains(strings.Fields(worker.Command), flag) {
		return false, false
	}
	if command != "" {
		places := s.places(workerID, worker.Cwd, nil)
		places.ScratchRoots = nil
		if reason, no := deletecheck.Refused(command, places); no {
			s.recordUnasked(workerID, a, "refused", "Refused a delete of a protected place", command, reason)
			return true, true
		}
	}
	line := command
	if line == "" {
		line = a.Summary
	}
	s.recordUnasked(workerID, a, "auto_allowed", "Allowed without asking", line, "")
	return false, true
}

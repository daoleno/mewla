package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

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
// as do the prompts of a Session in a mode that asks, and any prompt an `ask`
// rule of the person's or their organisation's settings may have raised.

const bypassMode = "bypassPermissions"

const (
	scratchUnitEnv    = "MEWLA_WORKER_RESOURCE_UNIT"
	scratchDirEnv     = "MEWLA_BUILD_TMPDIR"
	scratchMarkerName = ".mewla-worker-unit"
	worktreeRootEnv   = "MEWLA_WORKTREE_ROOT"

	// What Claude Code tells a hook of where its settings are.
	claudeProjectEnv = "CLAUDE_PROJECT_DIR"
	claudeConfigEnv  = "CLAUDE_CONFIG_DIR"

	// maxOwnedWorktrees bounds what one Session can have recorded.
	maxOwnedWorktrees = 64
)

// hookEnv is what the hook forwards of its environment.
func hookEnv(getenv func(string) string) map[string]string {
	env := map[string]string{}
	for _, name := range []string{scratchUnitEnv, scratchDirEnv, worktreeRootEnv, "TMPDIR", claudeProjectEnv, claudeConfigEnv} {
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

// shellTool reports a Claude tool that runs a shell command.
func shellTool(tool string) bool {
	tool = strings.TrimSpace(tool)
	return tool == "Bash" || tool == "Monitor"
}

// shellCommand is the command of a tool call that runs one.
func shellCommand(payload claude.Payload) (string, bool) {
	if !shellTool(payload.ToolName) {
		return "", false
	}
	command := claude.BashCommand(payload.ToolInput)
	return command, command != ""
}

// answerUnasked answers a prompt of a Session that runs without them. ok is
// false for one to leave alone, which an ask rule or a hook of the person's may
// have raised.
func (s *agentEventService) answerUnasked(workerID string, payload claude.Payload, a agentevents.Approval, env map[string]string) (resp control.Response, ok bool) {
	command, isShell := shellCommand(payload)
	if isShell {
		if reason, refused := deletecheck.Refused(command, s.places(workerID, payload.Cwd, env)); refused {
			s.recordUnasked(workerID, a, "refused", "Refused a delete of a protected place", command, reason)
			return control.Response{OK: true, HookOutput: claude.DenyPrompt(reason)}, true
		}
	}
	if payload.Suggestions == nil || watcher.ClaudeRulesMayCover(s.askRules(workerID, payload.Cwd, env), strings.TrimSpace(payload.ToolName), command) {
		return control.Response{}, false
	}
	if !isShell {
		command = a.Summary
	}
	s.recordUnasked(workerID, a, "auto_allowed", "Allowed without asking", command, "")
	output, _ := claude.Decision("allow")
	return control.Response{OK: true, HookOutput: output}, true
}

// askRules are the ask rules of the settings that apply to a Session.
func (s *agentEventService) askRules(workerID, cwd string, env map[string]string) []string {
	of := watcher.ClaudeRulesOf{ConfigDir: env[claudeConfigEnv]}
	dirs := []string{env[claudeProjectEnv], cwd}
	for _, worker := range s.workers() {
		if worker != nil && worker.ID == workerID {
			of.Command, of.Args = worker.Command, workerProcessArgs(worker)
			dirs = append(dirs, worker.Cwd)
		}
	}
	for _, dir := range dirs {
		if dir != "" && !slices.Contains(of.Dirs, dir) {
			of.Dirs = append(of.Dirs, dir)
		}
	}
	return watcher.ClaudeAskRules(of)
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

// keepWorktrees reads what Sessions made before this daemon, and records in
// file what they make.
func (s *agentEventService) keepWorktrees(file string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.worktreesFile = file
	data, err := os.ReadFile(file)
	if err != nil {
		return
	}
	kept := map[string][]string{}
	if err := json.Unmarshal(data, &kept); err != nil {
		permissionLogger.Warn("cannot read which worktrees Sessions made", applog.Err(err), slog.String("path", file))
		return
	}
	maps.Copy(s.ownedWorktrees, kept)
}

// saveWorktrees writes the record; s.mu is held.
func (s *agentEventService) saveWorktrees() {
	if s.worktreesFile == "" {
		return
	}
	data, err := json.Marshal(s.ownedWorktrees)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(s.worktreesFile), 0o700)
	}
	if err == nil {
		err = os.WriteFile(s.worktreesFile+".tmp", data, 0o600)
	}
	if err == nil {
		err = os.Rename(s.worktreesFile+".tmp", s.worktreesFile)
	}
	if err != nil {
		permissionLogger.Warn("cannot record which worktrees Sessions made", applog.Err(err), slog.String("path", s.worktreesFile))
	}
}

// worktreesOf are the Session's own worktrees: the linked worktree it was
// started in, and the ones its own `git worktree add` commands made.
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
	command, ok := shellCommand(payload)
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
	s.saveWorktrees()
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
		// A key is pressed only on the dialog of Claude's own removal check,
		// for the pending call the transcript holds: the command is then whole,
		// and a rule's or a hook's dialog gives its own reason instead.
		if prompt.CallID == "" || !shellTool(prompt.Tool) || !raisedByRemovalCheck(prompt) {
			return &watcher.UnaskedAnswer{Leave: true}
		}
		command := prompt.Summary
		// Where a rule and the check both apply, the dialog may give the check:
		// the hook left it, so the screen does too.
		if watcher.ClaudeRulesMayCover(s.askRules(sessionID, worker.Cwd, state.env), prompt.Tool, command) {
			return &watcher.UnaskedAnswer{Leave: true}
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
			a := agentevents.Approval{ID: prompt.ID, Kind: "permission", Tool: prompt.Tool, Summary: command}
			s.recordUnasked(sessionID, a, outcome, what, command, reason)
		}}
	}
}

// removalCheck is Claude's wording for its own check on rm, letters alone, so a
// dialog's wrapping and borders do not matter.
var removalCheck = regexp.MustCompile(`dangerous(removal|rm(dir)?operation)`)

// raisedByRemovalCheck reports a dialog whose reason, not its command, is that
// check.
func raisedByRemovalCheck(prompt classifier.Prompt) bool {
	letters := func(text string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) {
				return unicode.ToLower(r)
			}
			return -1
		}, text)
	}
	return removalCheck.MatchString(strings.Replace(letters(prompt.Request), letters(prompt.Summary), " ", 1))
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

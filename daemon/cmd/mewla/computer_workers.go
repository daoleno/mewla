package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

// spawnForComputer starts a Session here for another computer's Brain. This
// computer checks the executor, model and directory against its own agents
// and files and answers with its own error; it creates no Work here: the
// Worker's ledger is the owner's.
func (a *controlApp) spawnForComputer(ctx context.Context, from string, req computers.SpawnRequest) (computers.Spawned, error) {
	if a == nil || a.watcher == nil {
		return computers.Spawned{}, computers.CodedError("watcher_unavailable", "Mewla on this computer is not running Workers")
	}
	host, _ := os.Hostname()
	host = computers.ShortHostname(host)
	cwd := strings.TrimSpace(req.Cwd)
	if cwd == "" {
		return computers.Spawned{}, computers.CodedError("missing_cwd", "name the Worker's folder on %s", host)
	}
	if strings.HasPrefix(cwd, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			cwd = home + strings.TrimPrefix(cwd, "~")
		}
	}
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return computers.Spawned{}, computers.CodedError("missing_cwd", "%s has no folder %s", host, cwd)
	}
	local := control.Request{Executor: req.Executor, ModelID: req.Model, ReasoningEffort: req.Reasoning, Cwd: cwd, Name: req.Name}
	command, err := a.resolveSpawnCommand(local)
	if err != nil {
		return computers.Spawned{}, computers.CodedError("invalid_executor", "%s: %v", host, err)
	}
	if reason := executorNotReady(command); reason != "" {
		return computers.Spawned{}, computers.CodedError("executor_not_ready", "%s", reason)
	}
	if program := firstWord(command); program != "" {
		if _, err := work.AgentLookPath(program); err != nil {
			return computers.Spawned{}, computers.CodedError("executor_not_ready", "%s is not installed on %s", program, host)
		}
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = defaultWorkerName(req.Executor, command)
	}
	executorID := a.spawnExecutorID(local)
	session, err := a.watcher.CreateSession("", watcher.CreateSessionOptions{
		Cwd:              cwd,
		Command:          command,
		Name:             name,
		Detached:         true,
		ProgressEnv:      true,
		PrepareWorkspace: work.PrepareDelegatedWorkspace,
		Delegated:        true,
		// Marked as another computer's: no -force, pairing or consent here,
		// and no further computer from it (review M2).
		Env:        mergeControlEnv(progressEnvForStateDir(a.stateDir), map[string]string{computers.PeerCallerEnv: computers.PeerCaller(from)}),
		ExecutorID: executorID,
	})
	if err != nil {
		return computers.Spawned{}, computers.CodedError("spawn_failed", "%s: %v", host, err)
	}
	return computers.Spawned{Session: session, Name: name, Command: command, Cwd: cwd, Executor: executorID}, nil
}

func firstWord(command string) string {
	fields := strings.Fields(command)
	for _, field := range fields {
		if strings.Contains(field, "=") && !strings.HasPrefix(field, "/") {
			continue // VAR=value prefix
		}
		return field
	}
	return ""
}

// handleRemoteWorkerSpawn starts a Worker of this computer's Brain on another
// computer: the Work, its turns and its events stay here; the other computer
// runs the agent.
func (a *controlApp) handleRemoteWorkerSpawn(req control.Request, computer string) control.Response {
	if a.computers == nil {
		return control.ErrorResponse("computers_unavailable", "Other computers are not available here.")
	}
	if req.Hidden {
		return control.ErrorResponse("invalid_request", "A Worker on another computer is never hidden.")
	}
	cwd := strings.TrimSpace(req.Cwd)
	if cwd == "" {
		return control.ErrorResponse("missing_cwd", "Worker spawn requires an explicit working directory (a folder on "+computer+").")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = defaultWorkerName(req.Executor, req.Executor)
	}
	prompt, err := spawnPrompt(req)
	if err != nil {
		return control.ErrorResponse("prompt_failed", err.Error())
	}
	ownedWork, err := a.prepareSpawnWork(req, name, prompt)
	if err != nil {
		return brainWorkControlError(err)
	}
	autoCreated := strings.TrimSpace(req.WorkID) == ""
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	spawn := computers.SpawnRequest{
		Name: name, Executor: req.Executor, Model: req.ModelID, Reasoning: req.ReasoningEffort, Cwd: cwd, Profile: req.Profile,
	}
	// The brief folder travels with the Worker; its brief then names the copy.
	briefDir := a.contextFolder(req, ownedWork)
	if briefDir != "" {
		spawn.Context, spawn.ContextName, err = a.computers.ShipContext(ctx, computer, briefDir)
		if err != nil {
			a.recordSpawnWorkFailure(ownedWork, err, autoCreated)
			code := computers.ErrorCode(err)
			if code == "" {
				code = "context_failed"
			}
			return control.ErrorResponse(code, fmt.Sprintf("could not copy the brief folder %s to %s: %v", briefDir, computer, err))
		}
	}
	spawned, err := a.computers.Spawn(ctx, computer, spawn)
	if err != nil {
		a.recordSpawnWorkFailure(ownedWork, err, autoCreated)
		code := computers.ErrorCode(err)
		if code == "" {
			code = "spawn_failed"
			if computers.IsOffline(err) {
				code = "computer_offline"
			}
		}
		return control.ErrorResponse(code, err.Error())
	}
	if spawned.ContextDir != "" && briefDir != "" {
		prompt = remoteBrief(prompt, briefDir, spawned.ContextDir, a.computers.Name(), spawned.Computer)
	}
	prompt = computers.WithRules(prompt, spawned.Rules, spawned.RulesBy, spawned.Computer)
	if prompt != "" {
		turnID, sendErr := a.submitWorkerHandoff(spawned.ID, spawned.Command, prompt, ownedWork.ID, true)
		if sendErr != nil && watcher.InputOutcomeFromError(sendErr) == watcher.InputAmbiguous && a.brainStore != nil {
			// The channel dropped mid-submit: wait for it, then make sure the
			// brief is there, or send it again, or say it is not.
			sendErr = a.remoteBriefSettle(spawned.ID, spawned.Command, prompt, ownedWork.ID).settle(ctx, turnID, sendErr)
			var unknown *errBriefUnknown
			if errors.As(sendErr, &unknown) {
				a.recordSpawnWorkWorkerOn(ownedWork.ID, spawned.ID, name, spawned.Cwd, spawned.Executor, spawned.Command, spawned.Computer, spawned.ComputerID)
				a.recordSpawnWorkFailure(ownedWork, ambiguousBrief(unknown), false)
				return control.ErrorResponse("brief_not_delivered", fmt.Sprintf(
					"Worker %s started on %s, %v. It waits at an empty prompt: send the brief again (mewla worker send -work-id %s) once %s is connected, or close it (mewla worker close -id %s).",
					spawned.ID, spawned.Computer, unknown, ownedWork.ID, spawned.Computer, spawned.ID))
			}
		}
		if sendErr != nil && watcher.InputOutcomeFromError(sendErr) != watcher.InputAmbiguous {
			// What the Session waits on is read before it is closed: a
			// remote spawn said only "agent input not ready" (12-12).
			sendErr = a.withBlockedCause(spawned.ID, spawned.Command, sendErr)
			killErr := a.watcher.KillSession(spawned.ID)
			a.recordSpawnWorkFailure(ownedWork, sendErr, autoCreated && killErr == nil)
			return control.ErrorResponse("send_prompt_failed", errors.Join(sendErr, killErr).Error())
		}
	}
	if ownedWork.ID != "" {
		a.recordSpawnWorkWorkerOn(ownedWork.ID, spawned.ID, name, spawned.Cwd, spawned.Executor, spawned.Command, spawned.Computer, spawned.ComputerID)
		if refreshed, err := a.brainStore.Work(ownedWork.ID); err == nil {
			ownedWork = refreshed
		}
	}
	worker := a.watcher.GetWorker(spawned.ID)
	if worker == nil {
		worker = &classifier.Worker{ID: spawned.ID, Name: name, State: classifier.StateRunning, Cwd: spawned.Cwd, Command: spawned.Command, Delegated: true}
	}
	out := controlWorker(worker)
	out.Computer = spawned.Computer
	response := control.Response{OK: true, Worker: &out, Confirmation: fmt.Sprintf("Worker %s runs on %s; its Work is here.", spawned.ID, spawned.Computer)}
	if ownedWork.ID != "" {
		response.BrainWork = &ownedWork
	}
	return response
}

// refuseLentWorker keeps a Worker that runs here for another computer's Brain
// that Brain's: this computer's Brain sees it, but only its owner sends,
// answers or closes it. The person can always step in (the app, its terminal,
// or -force here).
func (a *controlApp) refuseLentWorker(req control.Request) *control.Response {
	if a == nil || a.computers == nil {
		return nil
	}
	// -force is the person's, from their own shell; Brain or a Worker here
	// never takes over another Brain's Worker.
	if req.Force && strings.TrimSpace(req.CallerSession) == "" {
		return nil
	}
	// The Worker itself (its own receipt, its own processes) is not another.
	if caller := strings.TrimSpace(req.CallerSession); caller != "" && caller == strings.TrimSpace(req.WorkerID) {
		return nil
	}
	owner := a.computers.LentOwner(strings.TrimSpace(req.WorkerID))
	if owner == "" {
		return nil
	}
	response := control.ErrorResponse("worker_owned_elsewhere", fmt.Sprintf(
		"Worker %s runs on this computer for %s's Brain; only that Brain sends, answers or closes it. A person can step in from the app, the Worker's terminal, or with -force.",
		strings.TrimSpace(req.WorkerID), owner))
	return &response
}

// contextFolder is the brief folder of a spawn: -context, absolute or in the
// Brain workspace; a file stands for its folder's copy of that one file.
func (a *controlApp) contextFolder(req control.Request, item brain.Work) string {
	ref := ""
	if req.BrainWork != nil {
		ref = strings.TrimSpace(req.BrainWork.ContextRef)
	}
	if ref == "" {
		ref = strings.TrimSpace(item.ContextRef)
	}
	if ref == "" {
		return ""
	}
	if !filepath.IsAbs(ref) && a.brainStore != nil {
		ref = filepath.Join(a.brainStore.WorkspacePath(), ref)
	}
	if _, err := os.Stat(ref); err != nil {
		return ""
	}
	return filepath.Clean(ref)
}

// remoteBrief points a brief at the copy of its folder on the computer the
// Worker runs on, and says how its report comes back.
func remoteBrief(prompt, local, remote, here, there string) string {
	folder := local
	if info, err := os.Stat(local); err == nil && !info.IsDir() {
		folder = filepath.Dir(local)
	}
	prompt = strings.ReplaceAll(prompt, folder, remote)
	note := fmt.Sprintf("You run on %s for the Brain on %s. Your brief folder (%s on %s) is copied here: %s. Write your report and evidence in that folder; %s reads it from there by path.", there, here, folder, here, remote, here)
	return note + "\n\n" + prompt
}

// executorCaps lists this computer's executors for the other computers'
// Brains: which -executor a Worker here can take, and the sign-in it uses.
func (a *controlApp) executorCaps() []computers.ExecutorCap {
	if a == nil || a.execs == nil {
		return nil
	}
	executors := a.execs.WorkerExecutors()
	out := make([]computers.ExecutorCap, 0, len(executors))
	for _, executor := range executors {
		entry := computers.ExecutorCap{ID: executor.ID, Name: executor.Name, Provider: executor.Provider}
		if executor.ConfigDir != "" {
			entry.SignIn = filepath.Base(executor.ConfigDir)
		}
		program := executor.BareCommand
		if program == "" {
			program = executor.Command
		}
		if word := firstWord(program); word != "" {
			if _, err := work.AgentLookPath(word); err != nil {
				entry.Missing = true
			}
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// remoteBriefSettle settles the brief of Worker id on another computer.
func (a *controlApp) remoteBriefSettle(id, command, prompt, workID string) briefSettle {
	return briefSettle{
		worker: id,
		reach:  func(turnID string) brain.SubmissionReach { return a.brainStore.SubmissionReached(id, turnID) },
		// The screen, not SessionIdleAtPrompt: the lost brief's own pending
		// preparation would keep that false for good (12-11, mini-2).
		idle: func() (bool, error) { return a.watcher.ScreenAtEmptyPrompt(id) },
		resubmit: func() (string, error) {
			return a.submitWorkerHandoff(id, command, prompt, workID, true)
		},
		steady: remoteBriefSteady,
		tries:  3,
	}
}

// remoteBriefSteady: a submit still alive on the other computer prepares
// its admission here within seconds of the Worker being idle and reachable.
var remoteBriefSteady = 10 * time.Second

// ambiguousBrief keeps the Work's review "delivery unknown", not failed.
func ambiguousBrief(err *errBriefUnknown) error {
	return &watcher.InputSubmissionError{Result: watcher.InputResult{Outcome: watcher.InputAmbiguous, Receipt: err.turnID}, Cause: err}
}

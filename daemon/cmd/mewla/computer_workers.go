package main

import (
	"context"
	"errors"
	"fmt"
	"os"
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
		Env:              progressEnvForStateDir(a.stateDir),
		ExecutorID:       executorID,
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
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	spawned, err := a.computers.Spawn(ctx, computer, computers.SpawnRequest{
		Name: name, Executor: req.Executor, Model: req.ModelID, Reasoning: req.ReasoningEffort, Cwd: cwd, Profile: req.Profile,
	})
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
	if prompt != "" {
		_, sendErr := a.submitWorkerHandoff(spawned.ID, spawned.Command, prompt, ownedWork.ID, true)
		if sendErr != nil && watcher.InputOutcomeFromError(sendErr) != watcher.InputAmbiguous {
			killErr := a.watcher.KillSession(spawned.ID)
			a.recordSpawnWorkFailure(ownedWork, sendErr, autoCreated && killErr == nil)
			return control.ErrorResponse("send_prompt_failed", errors.Join(sendErr, killErr).Error())
		}
	}
	if ownedWork.ID != "" {
		a.recordSpawnWorkWorker(ownedWork.ID, spawned.ID, name, spawned.Cwd, spawned.Executor, spawned.Command)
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

var _ = brain.WorkOpen

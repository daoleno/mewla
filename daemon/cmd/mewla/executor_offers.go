package main

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/agentmodels"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/work"
)

// executorOffersWait bounds how long `mewla brain executors` waits for the
// agents to say what they take; one that has not by then is listed without.
const executorOffersWait = 5 * time.Second

// fillExecutorOffers asks each executor's own program for its models and
// reasoning levels, all at once.
func fillExecutorOffers(executors []control.Executor) {
	ctx, cancel := context.WithTimeout(context.Background(), executorOffersWait)
	defer cancel()
	var wait sync.WaitGroup
	for i := range executors {
		wait.Add(1)
		go func(executor *control.Executor) {
			defer wait.Done()
			executor.Models, executor.ReasoningLevels = executorOffer(ctx, executor.Provider, executor.Command)
		}(&executors[i])
	}
	wait.Wait()
}

func executorOffer(ctx context.Context, provider, command string) ([]control.ExecutorModel, []string) {
	program := work.LaunchProgram(command)
	var models []control.ExecutorModel
	switch provider {
	case work.WorkerProviderClaude:
		home, _ := os.UserHomeDir()
		listed, err := work.ReadClaudeModels(ctx, command, home, os.Environ())
		if err != nil {
			break
		}
		for _, model := range listed {
			models = append(models, control.ExecutorModel{ID: model.Value, Name: model.DisplayName, ReasoningLevels: model.Efforts})
		}
	default:
		for _, model := range agentmodels.Models(provider, program) {
			models = append(models, control.ExecutorModel{ID: model.ID, Name: model.Name, ReasoningLevels: model.Levels})
		}
	}
	if len(models) > 0 {
		return models, nil
	}
	levels, _ := agentmodels.Levels(provider, program, "")
	return nil, levels
}

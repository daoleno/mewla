package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/daoleno/mewla/daemon/agentmodels"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/logonce"
	"github.com/daoleno/mewla/daemon/work"
)

// executorOffersWait bounds how long `mewla brain executors` waits for the
// agents to say what they take; one that has not by then is listed with that
// as its reason, and its answer is there for the next time.
var executorOffersWait = 5 * time.Second

type executorOffer struct {
	models []control.ExecutorModel
	levels []string
	err    error
}

// fillExecutorOffers asks each executor's own program for its models and
// reasoning levels, all at once.
func fillExecutorOffers(executors []control.Executor) {
	ctx, cancel := context.WithTimeout(context.Background(), executorOffersWait)
	defer cancel()
	offers := make([]chan executorOffer, len(executors))
	for i, executor := range executors {
		offers[i] = make(chan executorOffer, 1)
		go func(out chan<- executorOffer) { out <- askExecutorOffer(ctx, executor.Provider, executor.Command) }(offers[i])
	}
	for i := range executors {
		var offer executorOffer
		select {
		case offer = <-offers[i]:
		case <-ctx.Done():
			// One that answered in time is not blamed for another's wait.
			select {
			case offer = <-offers[i]:
			default:
				offer.err = fmt.Errorf("no answer within %s", executorOffersWait)
			}
		}
		executors[i].Models, executors[i].ReasoningLevels = offer.models, offer.levels
		if offer.err != nil {
			executors[i].OffersError = offer.err.Error()
		}
	}
}

// claudeOfferNotes logs a Claude Code that does not list its models, once per
// cause; agentmodels logs the others.
var claudeOfferNotes logonce.Log

func askExecutorOffer(ctx context.Context, provider, command string) executorOffer {
	program := work.LaunchProgram(command)
	var offer executorOffer
	switch provider {
	case work.WorkerProviderClaude:
		home, _ := os.UserHomeDir()
		listed, err := work.ReadClaudeModels(ctx, command, home, os.Environ())
		if ctx.Err() != nil {
			err = fmt.Errorf("no answer within %s", executorOffersWait)
		}
		if err != nil {
			offer.err = fmt.Errorf("its models could not be read: %w", err)
		}
		claudeOfferNotes.Note("executor_offers.claude", offer.err)
		for _, model := range listed {
			offer.models = append(offer.models, control.ExecutorModel{ID: model.Value, Name: model.DisplayName, ReasoningLevels: model.Efforts})
		}
	default:
		listed, _ := agentmodels.Models(provider, program)
		for _, model := range listed {
			offer.models = append(offer.models, control.ExecutorModel{ID: model.ID, Name: model.Name, ReasoningLevels: model.Levels})
		}
	}
	if len(offer.models) > 0 {
		return offer
	}
	levels, err := agentmodels.Levels(provider, program, "")
	offer.levels = levels
	if err != nil {
		offer.err = errors.Join(offer.err, err)
	}
	return offer
}

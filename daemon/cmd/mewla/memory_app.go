package main

import (
	"context"
	"errors"

	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/memorysearch"
)

// handleMemory answers memory_search and memory_show from the Brain chat log.
// memorysearch.Use opens the index, catches it up with the log and closes it
// per call: a warm refresh reads only the rows appended since the last one.
func (a *controlApp) handleMemory(req control.Request) control.Response {
	if a == nil || a.brainStore == nil {
		return control.ErrorResponse("brain_unavailable", "Brain chat is not configured.")
	}
	if req.Memory == nil {
		return control.ErrorResponse("invalid_memory_request", "Memory request is required.")
	}
	var response control.Response
	err := memorysearch.Use(context.Background(), a.brainStore.StateDir(), a.brainStore, func(index *memorysearch.Index) error {
		ctx := context.Background()
		switch req.Type {
		case "memory_search":
			hits, err := index.Search(ctx, memorysearch.SearchOptions{
				Query: req.Memory.Query, From: req.Memory.From,
				Since: req.Memory.Since, Until: req.Memory.Until, Limit: req.Memory.Limit,
			})
			if err != nil {
				response = control.ErrorResponse("memory_search_failed", err.Error())
				return nil
			}
			response = control.Response{OK: true, MemoryHits: hits}
		default:
			messages, err := index.Show(ctx, req.Memory.ID, req.Memory.Around)
			switch {
			case errors.Is(err, memorysearch.ErrNotFound):
				response = control.ErrorResponse("memory_not_found", err.Error())
			case err != nil:
				response = control.ErrorResponse("memory_show_failed", err.Error())
			default:
				response = control.Response{OK: true, MemoryMessages: messages}
			}
		}
		return nil
	})
	if err != nil {
		return control.ErrorResponse("memory_unavailable", err.Error())
	}
	return response
}

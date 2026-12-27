package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/memorysearch"
	"github.com/gorilla/websocket"
)

// historyRequest is a request about the person's chat history: a search, or a
// page of a Brain thread around one of its messages.
type historyRequest struct {
	RequestID string `json:"request_id"`
	Query     string `json:"query"`
	// ThreadID keeps a search to one Brain thread; a page is always of one.
	ThreadID string `json:"thread_id"`
	From     string `json:"from"`
	Limit    int    `json:"limit"`
	// ID is the message a page is around; Before and After how many rows it
	// takes on each side.
	ID     string `json:"id"`
	Before int    `json:"before"`
	After  int    `json:"after"`
}

// historySearchTimeout bounds one search, the index's catch-up included.
const historySearchTimeout = 30 * time.Second

// handleHistoryMessage answers brain_history_search and brain_history_page;
// it reports whether the message was one of them.
func (s *Server) handleHistoryMessage(conn *websocket.Conn, msg []byte, raw clientMessage) bool {
	switch raw.Type {
	case "brain_history_search", "brain_history_page":
	default:
		return false
	}
	var req historyRequest
	if err := json.Unmarshal(msg, &req); err != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "invalid_history_request", "History request is malformed.")
		return true
	}
	if s.brain == nil {
		s.sendErrorWithRequestID(conn, req.RequestID, "brain_unavailable", "Brain is not configured")
		return true
	}
	if raw.Type == "brain_history_search" {
		// The index catches up with the chat first (a whole rebuild after an
		// upgrade): off the connection's read loop.
		go s.handleHistorySearch(conn, req)
		return true
	}
	s.handleHistoryPage(conn, req)
	return true
}

func (s *Server) handleHistorySearch(conn *websocket.Conn, req historyRequest) {
	ctx, cancel := context.WithTimeout(context.Background(), historySearchTimeout)
	defer cancel()
	result, err := s.brain.FindHistory(ctx, memorysearch.FindOptions{
		Query: req.Query, Conv: strings.TrimSpace(req.ThreadID), From: req.From, Limit: req.Limit,
	})
	if err != nil {
		s.sendErrorWithRequestID(conn, req.RequestID, "brain_history_search_failed", err.Error())
		return
	}
	s.sendJSON(conn, map[string]any{
		"type":       "brain_history_search",
		"request_id": req.RequestID,
		"query":      req.Query,
		"hits":       result.Hits,
		"total":      result.Total,
	})
}

// handleHistoryPage sends the rows of a Brain thread around a message as
// conversation events, as the thread's subscription projects its durable rows.
func (s *Server) handleHistoryPage(conn *websocket.Conn, req historyRequest) {
	page, err := s.brain.ThreadTimelinePage(req.ThreadID, req.ID, req.Before, req.After)
	if errors.Is(err, brain.ErrTimelineRowNotFound) {
		s.sendErrorWithRequestID(conn, req.RequestID, "brain_history_not_found", "That message is not in this chat.")
		return
	}
	if err != nil {
		s.sendErrorWithRequestID(conn, req.RequestID, "brain_history_page_failed", err.Error())
		return
	}
	events := withoutWatchEvents(brain.TimelineItemsToConversationEvents(page.Items))
	if err := s.brain.AnnotateWorkResultEvents(events); err != nil {
		s.sendErrorWithRequestID(conn, req.RequestID, "brain_history_page_failed", err.Error())
		return
	}
	s.brain.AnnotateAside(events, false)
	for index := range events {
		// The message the page was opened at is what the person came for.
		if events[index].ID == strings.TrimSpace(req.ID) {
			events[index].Aside = false
		}
	}
	s.sendJSON(conn, map[string]any{
		"type":       "brain_history_page",
		"request_id": req.RequestID,
		"thread_id":  page.ThreadID,
		"id":         strings.TrimSpace(req.ID),
		"events":     events,
		"older":      page.Older,
		"newer":      page.Newer,
	})
}

// warmHistoryIndex rebuilds an index an upgrade left behind, in the background.
func (s *Server) warmHistoryIndex(ctx context.Context) {
	if s.brain == nil {
		return
	}
	if err := s.brain.WarmHistory(ctx); err != nil && ctx.Err() == nil {
		logger.Warn("memory index rebuild failed", applog.Err(err))
	}
}

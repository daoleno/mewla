package server

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/calendar"
	"github.com/gorilla/websocket"
)

// calendarForClients is calendarItemWire for an item as the person sees it: a
// run that needs them reads that only while its Work is open (calendar.
// WithRunsFollowingWork), so Today, Month, the Mac and every count follow it.
func (s *Server) calendarForClients(item calendar.Item) calendar.Item {
	return calendarItemWire(s.calendarRunsFollowWork(item))
}

func (s *Server) calendarRunsFollowWork(item calendar.Item) calendar.Item {
	if s.brain == nil {
		return item
	}
	return calendar.WithRunsFollowingWork(item, s.brain.CalendarRunWorkOpen)
}

// calendarItemWire is a calendar item as lists, broadcasts and mutation
// replies carry it: its newest runs, each with a one-line preview in place of
// its result. Every run keeps its full result, so a daily item grows by one
// deliverable a day; get_calendar_item still returns every run in full.
func calendarItemWire(item calendar.Item) calendar.Item {
	item = silentWhenQuiet(calendar.WithoutStaleFailure(item))
	runs := item.Runs
	if len(runs) > calendarWireRuns {
		runs = runs[len(runs)-calendarWireRuns:]
	}
	item.Runs = make([]calendar.Run, len(runs))
	for index, run := range runs {
		run.ResultPreview = calendar.ResultPreview(run.Result)
		run.Result = ""
		item.Runs[index] = run
	}
	if len(item.Runs) == 0 {
		item.Runs = nil
	}
	return item
}

// silentWhenQuiet hands a quiet item out as one whose alert has rung and is
// answered: an app from before quiet items arms no alarm for it.
func silentWhenQuiet(item calendar.Item) calendar.Item {
	if item.Quiet {
		at := item.NextAt
		item.AlertedAt, item.AckedAt, item.SnoozedUntil = &at, &at, nil
	}
	return item
}

// calendarWireRuns is how many runs a list or broadcast carries per item.
const calendarWireRuns = 10

func (s *Server) sendCalendarSnapshot(conn *websocket.Conn, requestID string) {
	if s.calendar == nil {
		s.sendErrorWithRequestID(conn, requestID, "calendar_unavailable", "calendar store not configured")
		return
	}
	items := s.calendar.List()
	for i := range items {
		items[i] = s.calendarForClients(items[i])
	}
	s.sendJSON(conn, map[string]any{"type": "calendar_items_snapshot", "request_id": requestID, "calendar_items": items})
}
func (s *Server) handleGetCalendarItem(conn *websocket.Conn, raw clientMessage) {
	if s.calendar == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "calendar_unavailable", "calendar store not configured")
		return
	}
	item, err := s.calendar.Get(strings.TrimSpace(raw.ID))
	if err != nil {
		s.sendCalendarError(conn, raw.RequestID, err)
		return
	}
	s.sendJSON(conn, map[string]any{"type": "calendar_item", "request_id": raw.RequestID, "calendar_item": silentWhenQuiet(calendar.WithoutStaleFailure(s.calendarRunsFollowWork(item)))})
}
func (s *Server) handleCreateCalendarItem(conn *websocket.Conn, raw clientMessage) {
	if s.calendar == nil || raw.CalendarItem == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "invalid_calendar_item", "calendar item is required")
		return
	}
	item, err := s.calendar.Create(*raw.CalendarItem)
	if err != nil {
		s.sendCalendarError(conn, raw.RequestID, err)
		return
	}
	s.sendJSON(conn, map[string]any{"type": "calendar_item_created", "request_id": raw.RequestID, "calendar_item": s.calendarForClients(item)})
}
func (s *Server) handleUpdateCalendarItem(conn *websocket.Conn, raw clientMessage) {
	if s.calendar == nil || raw.CalendarItem == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "invalid_calendar_item", "calendar item is required")
		return
	}
	item, err := s.calendar.Update(*raw.CalendarItem, raw.Revision)
	if err != nil {
		s.sendCalendarError(conn, raw.RequestID, err)
		return
	}
	s.sendJSON(conn, map[string]any{"type": "calendar_item_updated", "request_id": raw.RequestID, "calendar_item": s.calendarForClients(item)})
}
func (s *Server) handleCancelCalendarItem(conn *websocket.Conn, raw clientMessage) {
	if s.calendar == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "calendar_unavailable", "calendar store not configured")
		return
	}
	cancel := s.calendar.Cancel
	if s.calendarScheduler != nil {
		cancel = s.calendarScheduler.Cancel // stops a running action's agent too
	}
	item, err := cancel(strings.TrimSpace(raw.ID), raw.Revision)
	if err != nil {
		s.sendCalendarError(conn, raw.RequestID, err)
		return
	}
	s.sendJSON(conn, map[string]any{"type": "calendar_item_cancelled", "request_id": raw.RequestID, "calendar_item": s.calendarForClients(item)})
}
func (s *Server) handleRunCalendarItem(conn *websocket.Conn, raw clientMessage) {
	if s.calendarScheduler == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "calendar_unavailable", "calendar scheduler not configured")
		return
	}
	item, err := s.calendarScheduler.RunNow(context.Background(), strings.TrimSpace(raw.ID))
	if err != nil {
		s.sendCalendarError(conn, raw.RequestID, err)
		return
	}
	s.sendJSON(conn, map[string]any{"type": "calendar_item_running", "request_id": raw.RequestID, "calendar_item": s.calendarForClients(item)})
}

// maxSnoozeMinutes bounds a snooze: a day.
const maxSnoozeMinutes = 24 * 60

func (s *Server) handleSnoozeCalendarItem(conn *websocket.Conn, raw clientMessage) {
	if s.calendar == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "calendar_unavailable", "calendar store not configured")
		return
	}
	if raw.SnoozeMinutes < 1 || raw.SnoozeMinutes > maxSnoozeMinutes {
		s.sendErrorWithRequestID(conn, raw.RequestID, "invalid_snooze", "snooze_minutes must be between 1 and 1440")
		return
	}
	item, err := s.calendar.Snooze(strings.TrimSpace(raw.ID), time.Now().Add(time.Duration(raw.SnoozeMinutes)*time.Minute))
	if err != nil {
		s.sendCalendarError(conn, raw.RequestID, err)
		return
	}
	s.sendJSON(conn, map[string]any{"type": "calendar_item_updated", "request_id": raw.RequestID, "calendar_item": s.calendarForClients(item)})
}
func (s *Server) handleDoneCalendarItem(conn *websocket.Conn, raw clientMessage) {
	if s.calendar == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "calendar_unavailable", "calendar store not configured")
		return
	}
	item, err := s.calendar.Done(strings.TrimSpace(raw.ID))
	if err != nil {
		s.sendCalendarError(conn, raw.RequestID, err)
		return
	}
	s.sendJSON(conn, map[string]any{"type": "calendar_item_updated", "request_id": raw.RequestID, "calendar_item": s.calendarForClients(item)})
}
func (s *Server) sendCalendarError(conn *websocket.Conn, requestID string, err error) {
	code := "calendar_request_failed"
	switch {
	case errors.Is(err, calendar.ErrNotFound):
		code = "calendar_not_found"
	case errors.Is(err, calendar.ErrConflict):
		code = "conflict"
	case errors.Is(err, calendar.ErrClaimed):
		code = "already_running"
	}
	s.sendErrorWithRequestID(conn, requestID, code, err.Error())
}

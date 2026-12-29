package brain

import (
	"fmt"
	"strings"
	"time"
)

// workEventKindWindowClosed is the Work Event of a browser window Mewla closed
// because nobody used it.
const workEventKindWindowClosed = "session.window_closed"

// RecordWindowClosed notes in the record of the Work a Session last worked on
// that its unused browser window was closed. It is history: it does not wake
// Brain and tells nobody. A Session of no Work leaves no note.
func (s *Service) RecordWindowClosed(sessionID, line string, at time.Time) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("brain service is not configured")
	}
	sessionID = strings.TrimSpace(sessionID)
	workID, ok := s.store.WorkOfSession(sessionID)
	if !ok {
		return nil
	}
	_, err := s.store.appendWorkAuditEvent(WorkEvent{
		WorkID: workID, Kind: workEventKindWindowClosed,
		DedupeKey:  fmt.Sprintf("session:%s:window_closed:%d", sessionID, at.UTC().UnixNano()),
		PayloadRef: "session:" + sessionID, SourceName: sessionID,
		Summary: strings.TrimSpace(line), CreatedAt: at.UTC(),
	})
	return err
}

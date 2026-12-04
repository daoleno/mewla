package server

import (
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
)

// A Session the person holds is never torn down under them (Adam, 12-04: he
// was typing a long background into a Worker's Session when its Work closed;
// the Session went and his text with it). The person holds a Session while a
// connected app has it on screen (set_active_worker), and while its composer
// holds text they typed and have not sent (session_draft), which the app
// reports as it changes and which outlives the socket: the phone locked
// mid-sentence still holds it, for a day (brain.WaitDefaultEnd) at most.
// Drafts are kept in memory: a daemon restart forgets them until the app
// reports again.
type sessionDrafts struct {
	mu sync.Mutex
	// at: when the app last said the Session's composer holds a draft.
	at map[string]time.Time
}

// set records whether the Session's composer holds a draft now.
func (d *sessionDrafts) set(sessionID string, held bool, now time.Time) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !held {
		delete(d.at, sessionID)
		return
	}
	if d.at == nil {
		d.at = map[string]time.Time{}
	}
	d.at[sessionID] = now
}

// holds says whether a draft reported less than a day ago holds the Session.
func (d *sessionDrafts) holds(sessionID string, now time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	at, ok := d.at[strings.TrimSpace(sessionID)]
	if ok && now.Sub(at) >= brain.WaitDefaultEnd {
		delete(d.at, strings.TrimSpace(sessionID))
		return false
	}
	return ok
}

// personHold says why the person holds a Session, or "" (brain.SetPersonHolds).
func (s *Server) personHold(sessionID string) string {
	switch {
	case s.drafts.holds(sessionID, time.Now()):
		return "the person has typed in it and not sent"
	case s.hasActiveViewer(sessionID):
		return "the person has it open"
	}
	return ""
}

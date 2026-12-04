package brain

import (
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/google/uuid"
)

// A person writing to a delegated Worker in its Session (Adam, 12-04: he gave
// a Worker a long background in its Session, the Worker answered, its Work was
// closed as finished and the Session torn down, his words with it). Nothing
// told Brain: the message went straight to the agent, so the Work's last
// input stayed the Worker's earlier result. Now the person's message is a
// follow-up on the Work:
//
//   - it lands on the Work as a person.message event (not actionable: Brain is
//     not woken, the Worker already has it), so Brain's work show, the closure
//     judge, the progress card's judge and a later Worker of the Work read it;
//   - a closed Work reopens (whoever closed it), so its Session is not in the
//     cleanup set;
//   - the closure judge leaves the Work alone until the Worker has acted on
//     it: while its Session is at work, and for settleDebounce after it;
//   - a Worker another one took over, or whose Work's wait ended, is kept for
//     WaitDefaultEnd after the person last wrote to it;
//   - a closed Work's Session the person wrote to after its turn is torn down
//     only once it rests, even when its turn reported done (the Worker may be
//     answering them; before 12-04 it was cut off at once).
//
// What a person types into the terminal goes to the agent keystroke by
// keystroke and is not seen here; the Chat composer's message is.
const personMessageKind = "person.message"

// personWorkerMessageMax bounds the text kept on the event, in runes.
const personWorkerMessageMax = 4000

// NotePersonMessage records that the person sent text to sessionID. It
// returns the Work it was recorded on, and false when the Session is no
// delegated Worker's (Brain's own, or one the person started).
func (s *Service) NotePersonMessage(sessionID, requestID, text string) (string, bool, error) {
	if s == nil || s.store == nil {
		return "", false, nil
	}
	sessionID, text = strings.TrimSpace(sessionID), strings.TrimSpace(text)
	if sessionID == "" || text == "" {
		return "", false, nil
	}
	if hostID, err := s.store.HostSessionID(); err != nil || strings.TrimSpace(hostID) == sessionID {
		return "", false, err
	}
	turn, ok := s.store.workerTurnOf(sessionID)
	if !ok {
		return "", false, nil
	}
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		requestID = uuid.NewString()
	}
	if runes := []rune(text); len(runes) > personWorkerMessageMax {
		text = string(runes[:personWorkerMessageMax]) + "…"
	}
	_, created, err := s.store.AppendWorkEvent(WorkEvent{
		WorkID:     turn.WorkID,
		Kind:       personMessageKind,
		DedupeKey:  "person-message:" + sessionID + ":" + requestID,
		PayloadRef: "session:" + sessionID,
		SourceName: "person",
		Summary:    text,
	})
	if err != nil || !created {
		return turn.WorkID, err == nil, err
	}
	if _, err := s.store.ReopenWorkForPerson(turn.WorkID, "The person wrote to its Worker."); err != nil {
		return turn.WorkID, true, err
	}
	return turn.WorkID, true, nil
}

// workerTurnOf is the delegated Turn a Session runs now, when a Work owns it.
func (s *Store) workerTurnOf(sessionID string) (TurnRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	turn, ok := currentTurnForSession(s.readPresentationLocked(), sessionID)
	if !ok || isHostHandlingTurn(turn) || strings.TrimSpace(turn.WorkID) == "" {
		return TurnRecord{}, false
	}
	return turn, true
}

// ReopenWorkForPerson reopens a closed Work the person followed up on, whoever
// closed it. It is a no-op for an open Work.
func (s *Store) ReopenWorkForPerson(workID, reason string) (bool, error) {
	return s.reopenClosedWork(workID, func(*lifecycle.State) bool { return true }, func(id lifecycle.WorkID) error {
		_, err := s.fsm.ReopenForPerson(id, reason)
		return err
	})
}

// lastPersonMessages is when the person last wrote to each Session, from the
// Work events.
func lastPersonMessages(events []WorkEvent) map[string]time.Time {
	out := map[string]time.Time{}
	for _, event := range events {
		if event.Kind != personMessageKind {
			continue
		}
		session := strings.TrimPrefix(event.PayloadRef, "session:")
		if event.CreatedAt.After(out[session]) {
			out[session] = event.CreatedAt
		}
	}
	return out
}

// sessionRester is the watcher's look at whether a Session has rested since
// its agent's last turn ended (watcher.SessionSettledIdle).
type sessionRester interface {
	SessionSettledIdle(sessionID string, now time.Time) bool
}

// personMessageUnanswered says the Work's latest input is a person's message
// its Worker has not acted on yet: it arrived less than settleDebounce ago, or
// the Session it went to is still at work. A Session no longer listed can
// answer nothing and holds nothing.
func (s *Service) personMessageUnanswered(item Work, now time.Time) bool {
	events, err := s.store.ListWorkEvents(item.ID)
	if err != nil {
		return false
	}
	var latest WorkEvent
	for _, event := range events {
		if event.Kind == personMessageKind && !event.CreatedAt.Before(latest.CreatedAt) {
			latest = event
		}
	}
	if latest.Kind == "" {
		return false
	}
	if now.Sub(latest.CreatedAt) < settleDebounce {
		return true
	}
	session := strings.TrimPrefix(latest.PayloadRef, "session:")
	if s.watcher == nil || s.watcher.GetWorker(session) == nil {
		return false
	}
	rester, ok := s.watcher.(sessionRester)
	return ok && !rester.SessionSettledIdle(session, now)
}

// SetPersonHolds tells the Session cleanup which Sessions a person holds: one
// they have open, or whose composer holds what they typed and have not sent.
// hold returns why, or "" when nothing holds the Session. The teardown waits
// while it holds, whatever closed the Work.
func (s *Service) SetPersonHolds(hold func(sessionID string) string) { s.personHold = hold }

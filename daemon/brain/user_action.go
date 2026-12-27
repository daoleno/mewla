package brain

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/attachment"
	"github.com/daoleno/mewla/daemon/lazyre"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/google/uuid"
)

// WorkUserActionKind is what the user did to a Work from its slip. Every
// action appends one user.* Event, so Brain reads the decision as a fact.
//
//   - reply: an answer (free text or one of Brain's choices). It reaches Brain
//     as a turn input naming the Work, clears Brain's question and releases a
//     user_input wait. Brain still decides what happens next.
//   - close: the user is satisfied. The Work closes as done, by the user.
//   - dismiss: not needed anymore. The Work closes as cancelled, by the user.
//   - stop: cancel running Work and close its delegated Worker Session.
//   - snooze: hide the Work from Needs you until a time. Nothing is
//     scheduled; the app compares the time, the daemon only records it.
//
// A user close is final: Brain records nothing more and never reopens it.
type WorkUserActionKind string

const (
	WorkUserReply   WorkUserActionKind = "reply"
	WorkUserClose   WorkUserActionKind = "close"
	WorkUserDismiss WorkUserActionKind = "dismiss"
	WorkUserStop    WorkUserActionKind = "stop"
	WorkUserSnooze  WorkUserActionKind = "snooze"
)

// WorkUserActor names the user on every Event and close they make.
const WorkUserActor = "user"

const workChoiceLimit = 4

var ErrWorkUserAction = errors.New("Brain Work user action")

// WorkUserAction is the user's newest decision on a Work, projected on its
// slip until a newer result comes back.
type WorkUserAction struct {
	Kind      WorkUserActionKind `json:"kind"`
	Text      string             `json:"text,omitempty"`
	At        time.Time          `json:"at"`
	EventID   string             `json:"event_id"`
	Admission string             `json:"admission,omitempty"`
}

type WorkUserActionRequest struct {
	WorkID string             `json:"work_id"`
	Kind   WorkUserActionKind `json:"kind"`
	// Text is the reply; for a choice it is the choice itself.
	Text string `json:"text,omitempty"`
	// A snooze names its end one of two ways: SnoozeUntil, a time the client
	// chose (tomorrow morning where the phone is), or SnoozeFor, a length
	// from now on this computer's clock (an hour), so the phone's clock never
	// moves it. Exactly one is set; which lengths to offer is the client's.
	SnoozeUntil *time.Time    `json:"snooze_until,omitempty"`
	SnoozeFor   time.Duration `json:"-"`
	// Attachments are files the reply carries. The caller has confined them to
	// the upload store; they reach Brain as the same attachment tag a chat
	// message carries, so Brain reads them by path.
	Attachments []attachment.File `json:"attachments,omitempty"`
	// RequestID makes a retried reply the same Brain input.
	RequestID string `json:"request_id,omitempty"`
}

type WorkUserActionResult struct {
	Work      Work                     `json:"work"`
	Event     WorkEvent                `json:"event"`
	Admission ExternalInputDisposition `json:"admission,omitempty"`
}

// applyWorkQuestion sets or clears what Brain asks the user. Choices are
// trimmed, de-duplicated and bounded so the slip stays one row of buttons; the
// recommended choice is kept only while it is one of them.
func applyWorkQuestion(item Work, question *string, choices *[]string, recommended *string, now time.Time) Work {
	if question != nil {
		item.Question = strings.TrimSpace(*question)
	}
	if choices != nil {
		item.Choices = normalizeWorkChoices(*choices)
	}
	if recommended != nil {
		item.Recommended = strings.Join(strings.Fields(*recommended), " ")
	}
	if !slices.Contains(item.Choices, item.Recommended) {
		item.Recommended = ""
	}
	if item.Question == "" {
		item.Question, item.Choices, item.QuestionAt, item.Recommended = "", nil, nil, ""
		return item
	}
	at := now.UTC()
	item.QuestionAt = &at
	return item
}

func normalizeWorkChoices(values []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		value = strings.Join(strings.Fields(value), " ")
		if value == "" || seen[value] || len(out) == workChoiceLimit {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// WorkReplyBody is the Brain turn input for a reply: the Work it answers,
// by title and id, then the user's words and, last, the attachment tag.
func WorkReplyBody(item Work, text string, files []attachment.File) string {
	text = attachment.Message{Text: text, Files: files}.Render()
	header := workReplyHead(item)
	if item.Status == WorkDone || item.Status == WorkCancelled {
		// Asked about after it closed and not reopened (WorkInputBody reopens
		// it first; this is when that failed).
		header += "\n(It is closed: " + string(item.Status) + ".)"
	} else if question := strings.TrimSpace(item.Question); question != "" {
		header += "\n> " + question
	} else if item.Wake != nil {
		// Nothing was asked, so the reply ends no wait: say so, or Brain
		// takes the Work for woken.
		header += "\n(Its wait still stands: " + firstNonEmpty(strings.TrimSpace(item.WaitFor), item.Wake.Ref) + ". Change or end it if this reply settles it.)"
	}
	return header + "\n" + text
}

// workReplySummary is what the slip and the Event show of a reply: the words,
// or the file names when the reply is only files.
func workReplySummary(request WorkUserActionRequest) string {
	if request.Text != "" || len(request.Attachments) == 0 {
		return request.Text
	}
	names := make([]string, 0, len(request.Attachments))
	for _, file := range request.Attachments {
		names = append(names, firstNonEmpty(strings.TrimSpace(file.Name), "file"))
	}
	return strings.Join(names, ", ")
}

// RecordWorkUserAction appends the user's decision for a non-closing action
// (reply or snooze) and applies its effect in one replacement: a reply clears
// Brain's question and, when the Work asked, releases its user_input wait; a
// snooze records its time.
func (s *Store) RecordWorkUserAction(request WorkUserActionRequest, admission ExternalInputDisposition, receipt string) (Work, WorkEvent, error) {
	request.WorkID = strings.TrimSpace(request.WorkID)
	request.Text = strings.TrimSpace(request.Text)
	now := s.nowUTC()
	s.mu.Lock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		s.mu.Unlock()
		return Work{}, WorkEvent{}, err
	}
	index := workIndex(database.BrainWork, request.WorkID)
	if index < 0 {
		s.mu.Unlock()
		return Work{}, WorkEvent{}, ErrWorkNotFound
	}
	item := database.BrainWork[index]
	if item.Status == WorkDone || item.Status == WorkCancelled {
		s.mu.Unlock()
		return Work{}, WorkEvent{}, fmt.Errorf("%w: Work %s is already closed", ErrWorkUserAction, item.ID)
	}
	event := WorkEvent{
		ID: uuid.NewString(), WorkID: item.ID, SourceName: WorkUserActor,
		Actionable: false, CreatedAt: now,
	}
	switch request.Kind {
	case WorkUserReply:
		event.Kind = "user.replied"
		event.DedupeKey = "user:reply:" + receipt
		event.PayloadRef = receipt
		event.Summary = workReplySummary(request)
		details, _ := json.Marshal(map[string]any{"admission": string(admission), "question": item.Question, "choices": item.Choices,
			"recommended": item.Recommended, "attachments": request.Attachments})
		event.DetailsJSON = string(details)
		if st, stateErr := s.fsmState(item.ID); stateErr == nil && st != nil && st.Wake != nil && st.Wake.Kind == lifecycle.WakeKind(WorkWakeUserInput) &&
			strings.TrimSpace(item.Question) != "" {
			// The person answered what Brain asked. A reply on a Work that asks
			// nothing is a message to Brain: the wait stays until Brain decides.
			if _, err := s.fsm.ClearWait(st.ID, st.Wake.Kind, st.Wake.Ref, receipt); err != nil {
				s.mu.Unlock()
				return Work{}, WorkEvent{}, err
			}
			if err := s.fsmSyncWorkLocked(&database, item.ID, now); err != nil {
				s.mu.Unlock()
				return Work{}, WorkEvent{}, err
			}
		}
		database.BrainWork[index] = applyWorkQuestion(database.BrainWork[index], new(string), nil, nil, now)
	case WorkUserSnooze:
		until, err := workSnoozeUntil(request, now)
		if err != nil {
			s.mu.Unlock()
			return Work{}, WorkEvent{}, err
		}
		event.Kind = "user.snoozed"
		event.DedupeKey = "user:snooze:" + until.Format(time.RFC3339Nano)
		event.Summary = "Snoozed until " + until.Format(time.RFC3339)
		database.BrainWork[index].SnoozedUntil = &until
	default:
		s.mu.Unlock()
		return Work{}, WorkEvent{}, fmt.Errorf("%w: %q is not recorded here", ErrWorkUserAction, request.Kind)
	}
	for _, current := range database.BrainWorkEvents {
		if current.WorkID == item.ID && current.DedupeKey == event.DedupeKey {
			s.mu.Unlock()
			return database.BrainWork[index], current, nil
		}
	}
	recorded, err := appendWorkEventLocked(&database, index, event, true)
	if err == nil {
		err = s.persistPresentationLocked(database)
	}
	item = database.BrainWork[index]
	s.mu.Unlock()
	if err != nil {
		return Work{}, WorkEvent{}, err
	}
	s.broadcastWorkChange(item.ID)
	return item, recorded, nil
}

// workSnoozeMax bounds a snooze length: past it a typo, not a choice.
const workSnoozeMax = 366 * 24 * time.Hour

// workSnoozeUntil resolves a snooze request's end: its time, or its length
// from now. Exactly one is set, and the end is in the future.
func workSnoozeUntil(request WorkUserActionRequest, now time.Time) (time.Time, error) {
	switch {
	case request.SnoozeUntil != nil && request.SnoozeFor != 0:
		return time.Time{}, fmt.Errorf("%w: a snooze takes a time or a length, not both", ErrWorkUserAction)
	case request.SnoozeFor != 0:
		if request.SnoozeFor < 0 || request.SnoozeFor > workSnoozeMax {
			return time.Time{}, fmt.Errorf("%w: a snooze length is between a second and a year", ErrWorkUserAction)
		}
		return now.Add(request.SnoozeFor).UTC(), nil
	case request.SnoozeUntil == nil || !request.SnoozeUntil.After(now):
		return time.Time{}, fmt.Errorf("%w: snooze needs a future time", ErrWorkUserAction)
	}
	return request.SnoozeUntil.UTC(), nil
}

// latestWorkUserActions is, per Work, the user's newest decision that no
// newer result has superseded. One pass over the event log serves every Work:
// a Brain with thousands of Works and tens of thousands of events otherwise
// rescans the whole log once per Work on every snapshot.
func latestWorkUserActions(database presentationDatabase) map[string]*WorkEvent {
	latest := map[string]*WorkEvent{}
	for index := range database.BrainWorkEvents {
		event := &database.BrainWorkEvents[index]
		if isResultEvent(event.Kind) {
			if _, ok := latest[event.WorkID]; ok {
				latest[event.WorkID] = nil
			}
			continue
		}
		if strings.HasPrefix(event.Kind, "user.") ||
			(event.Kind == "brain.work_closed" && event.SourceName == WorkUserActor) {
			latest[event.WorkID] = event
		}
	}
	return latest
}

func workUserActionFromEvent(latest *WorkEvent) *WorkUserAction {
	if latest == nil {
		return nil
	}
	action := &WorkUserAction{Text: latest.Summary, At: latest.CreatedAt.UTC(), EventID: latest.ID}
	switch latest.Kind {
	case "user.replied":
		action.Kind = WorkUserReply
		var details struct {
			Admission string `json:"admission"`
		}
		if latest.DetailsJSON != "" && json.Unmarshal([]byte(latest.DetailsJSON), &details) == nil {
			action.Admission = details.Admission
		}
	case "user.snoozed":
		action.Kind = WorkUserSnooze
	default:
		action.Kind = WorkUserClose
	}
	return action
}

// ActOnWork applies one user action from a Work slip. Closing actions use the
// audited close path with the user as actor; a reply is submitted to Brain
// through the same admission as any user message, then recorded on the Work.
func (s *Service) ActOnWork(request WorkUserActionRequest) (WorkUserActionResult, error) {
	if s == nil || s.store == nil {
		return WorkUserActionResult{}, fmt.Errorf("brain service is not configured")
	}
	request.WorkID = strings.TrimSpace(request.WorkID)
	request.Text = strings.TrimSpace(request.Text)
	item, err := s.store.Work(request.WorkID)
	if err != nil {
		return WorkUserActionResult{}, err
	}
	switch request.Kind {
	case WorkUserReply:
		if request.Text == "" && len(request.Attachments) == 0 {
			return WorkUserActionResult{}, fmt.Errorf("%w: a reply needs text or a file", ErrWorkUserAction)
		}
		requestID := firstNonEmpty(strings.TrimSpace(request.RequestID), uuid.NewString())
		receipt := "work-reply:" + item.ID + ":" + requestID
		if event, found := s.store.workEventByDedupe(item.ID, "user:reply:"+receipt); found {
			// A retried request: Brain already has this reply.
			return WorkUserActionResult{Work: item, Event: event, Admission: ExternalInputAccepted}, nil
		}
		admission, submitErr := s.SubmitWorkInput(receipt, WorkReplyBody(item, request.Text, request.Attachments), WorkInput{WorkID: item.ID, Text: request.Text})
		if submitErr != nil || admission == ExternalInputNotSubmitted {
			if submitErr == nil {
				submitErr = fmt.Errorf("Brain did not receive the reply")
			}
			return WorkUserActionResult{Admission: admission}, submitErr
		}
		updated, event, err := s.store.RecordWorkUserAction(request, admission, receipt)
		return WorkUserActionResult{Work: updated, Event: event, Admission: admission}, err
	case WorkUserSnooze:
		updated, event, err := s.store.RecordWorkUserAction(request, "", "")
		return WorkUserActionResult{Work: updated, Event: event}, err
	case WorkUserClose, WorkUserDismiss, WorkUserStop:
		status := WorkDone
		reason := firstNonEmpty(request.Text, "Closed by the user: done.")
		if request.Kind != WorkUserClose {
			status = WorkCancelled
			reason = firstNonEmpty(request.Text, "Dismissed by the user: not needed anymore.")
		}
		session := ""
		if request.Kind == WorkUserStop {
			if item.AttemptSessionID == "" || !item.AttemptDelegated {
				return WorkUserActionResult{}, fmt.Errorf("%w: Work %s has no running Worker", ErrWorkUserAction, item.ID)
			}
			session = item.AttemptSessionID
			reason = firstNonEmpty(request.Text, "Stopped by the user.")
		}
		closed, err := s.CloseWork(WorkCloseRequest{
			WorkID: item.ID, ExpectedRevision: item.Revision, Status: status,
			Actor: WorkUserActor, Reason: reason,
		})
		if err != nil && !errors.Is(err, ErrWorkCleanupPending) {
			return WorkUserActionResult{}, err
		}
		if session != "" && !s.isHostSession(session) {
			// Cancelling released the Attempt; the Worker it ran in goes too.
			if teardownErr := s.teardownOwnedSession(session); teardownErr != nil {
				err = errors.Join(err, fmt.Errorf("%w: %s: %w", ErrWorkCleanupPending, item.ID, teardownErr))
			}
		}
		// The last open Work of a thing, closed by the person: the thing is done
		// with it, as nothing on their page could end it.
		if thing, left := s.store.ThingLeftOpenBy(closed.ID); left {
			if _, thingErr := s.store.CloseThing(thing.ID); thingErr != nil {
				err = errors.Join(err, thingErr)
			}
		}
		event, _ := s.store.latestWorkEvent(closed.ID, "brain.work_closed")
		return WorkUserActionResult{Work: closed, Event: event}, err
	default:
		return WorkUserActionResult{}, fmt.Errorf("%w: unknown action %q", ErrWorkUserAction, request.Kind)
	}
}

func (s *Service) isHostSession(sessionID string) bool {
	host, err := s.store.HostSession()
	return err != nil || strings.TrimSpace(host.ID) == strings.TrimSpace(sessionID)
}

func (s *Store) workEventByDedupe(workID, dedupeKey string) (WorkEvent, bool) {
	events, err := s.ListWorkEvents(workID)
	if err != nil {
		return WorkEvent{}, false
	}
	for _, event := range events {
		if event.DedupeKey == dedupeKey {
			return event, true
		}
	}
	return WorkEvent{}, false
}

func (s *Store) latestWorkEvent(workID, kind string) (WorkEvent, bool) {
	events, err := s.ListWorkEvents(workID)
	if err != nil {
		return WorkEvent{}, false
	}
	for index := len(events) - 1; index >= 0; index-- {
		if events[index].Kind == kind {
			return events[index], true
		}
	}
	return WorkEvent{}, false
}

// workReplyHead is the first line of a message the person sent on a Work's
// page; workRepliedOn reads that Work's id from it, "" when there is none.
func workReplyHead(item Work) string {
	return "Re: " + firstNonEmpty(strings.TrimSpace(item.Title), item.ID) + " (work " + item.ID + ")"
}

func workRepliedOn(text string) string {
	if match := workReplyHeadIn.FindStringSubmatch(text); match != nil {
		return match[1]
	}
	return ""
}

// The line's end may have become a space.
var workReplyHeadIn = lazyre.New(`^Re: [^\n]*? \(work ([^\s()]+)\)(?:\s|$)`)

package brain

import (
	"encoding/json"
	"log/slog"
	"maps"
	"strings"

	"github.com/daoleno/mewla/daemon/applog"

	"github.com/daoleno/mewla/daemon/attachment"
	"github.com/daoleno/mewla/daemon/work"
)

// A message the person wrote about a Work (Brain chat with the Work attached,
// or an answer to what the Work asks) reaches Brain framed with that Work
// (WorkReplyBody): its title and id, what it asks or waits on. The framing is
// for Brain. The person's bubble shows what they wrote, and the Work's title
// beside it (owner 12-09, Adam: "Re: … (work 959d…) (Its wait still stands …)"
// showed as if he had typed it), or the question they answered quoted over it
// (answered_shown.go).

// workInputShown is how one such message shows in Brain chat.
type workInputShown struct {
	workID string
	cardID string
	title  string
	text   string
	reply  *work.ConversationReplyTo
	emoji  bool
}

// workDisplayTitle is a Work's title as its row reads it: the person's or the
// judge's, else Brain's.
func workDisplayTitle(item Work) string {
	if item.Shown != nil {
		if title := strings.TrimSpace(item.Shown.Title); title != "" {
			return title
		}
	}
	return strings.TrimSpace(item.Title)
}

// workReplyReceiptPrefix opens the receipt of a reply sent from a Work's page
// before admissions named their Work ("work-reply:<work>:<request>").
const workReplyReceiptPrefix = "work-reply:"

// workInputsShown reads, for the given user rows (admission receipts), the
// Work each is about and what the person wrote: from the admission, or for a
// reply admitted before admissions named their Work, from its user.replied
// event.
func (s *Store) workInputsShown(ids map[string]bool) map[string]workInputShown {
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	works := map[string]Work{}
	for _, item := range database.BrainWork {
		works[item.ID] = item
	}
	out := map[string]workInputShown{}
	for _, admission := range database.BrainInputAdmissions {
		if !ids[admission.RequestID] || strings.TrimSpace(admission.WorkID) == "" && admission.AskID == "" && admission.CardID == "" && admission.ReplyTo == nil && !admission.Emoji {
			continue
		}
		shown := workInputShown{workID: admission.WorkID, cardID: admission.CardID, title: admission.CardTitle, text: admission.PersonText, reply: admission.ReplyTo, emoji: admission.Emoji}
		if item, ok := works[admission.WorkID]; ok {
			shown.title = workDisplayTitle(item)
		}
		out[admission.RequestID] = shown
	}
	for _, event := range s.replyEventsLocked(database, ids, out) {
		receipt := strings.TrimSpace(event.PayloadRef)
		if event.Kind != "user.replied" || !ids[receipt] || !strings.HasPrefix(receipt, workReplyReceiptPrefix) {
			continue
		}
		if _, known := out[receipt]; known {
			continue
		}
		shown := workInputShown{workID: event.WorkID, text: strings.TrimSpace(event.Summary)}
		var details struct {
			Attachments []attachment.File `json:"attachments"`
		}
		if json.Unmarshal([]byte(event.DetailsJSON), &details) == nil && len(details.Attachments) > 0 &&
			shown.text == workReplySummary(WorkUserActionRequest{Attachments: details.Attachments}) {
			// Only files: the summary is their names, which the file cards show.
			shown.text = ""
		}
		if item, ok := works[event.WorkID]; ok {
			shown.title = workDisplayTitle(item)
		}
		out[receipt] = shown
	}
	s.showAnswers(out, ids, database.BrainInputAdmissions, works)
	return out
}

// replyEventsLocked are the events that may be the replies ids name: those in
// memory, and those of each resting Work an unanswered receipt names.
func (s *Store) replyEventsLocked(database presentationDatabase, ids map[string]bool, known map[string]workInputShown) []WorkEvent {
	if database.resting == nil {
		return database.BrainWorkEvents
	}
	about := map[string]bool{}
	for id := range ids {
		rest, ok := strings.CutPrefix(id, workReplyReceiptPrefix)
		if _, done := known[id]; done || !ok {
			continue
		}
		for at := range rest { // "<work>:<request>", and either may hold a colon
			if rest[at] == ':' && database.resting.of(rest[:at]) != nil {
				about[rest[:at]] = true
			}
		}
	}
	events, err := s.eventsWithLocked(maps.Keys(about))
	if err != nil {
		logger.Warn("could not read what the person wrote about old Works", applog.Err(err))
		return database.BrainWorkEvents
	}
	return events
}

// annotateWorkInputs shows each message about a Work as the person wrote it:
// their words (the files are already typed fields), the Work's id and title.
func (s *Service) annotateWorkInputs(events []work.CodexConversationEvent) {
	ids := map[string]bool{}
	for _, event := range events {
		if event.Kind == timelineKindUserMessage && strings.TrimSpace(event.AdmissionSHA256) != "" {
			ids[strings.TrimSpace(event.ID)] = true
		}
	}
	if len(ids) == 0 {
		return
	}
	shown := s.store.workInputsShown(ids)
	for index := range events {
		about, ok := shown[strings.TrimSpace(events[index].ID)]
		if !ok || events[index].Kind != timelineKindUserMessage {
			continue
		}
		events[index].Body = about.text
		events[index].WorkID = about.workID
		events[index].FeedCardID = about.cardID
		events[index].Title = about.title
		events[index].ReplyTo = about.reply
		events[index].Aside = about.emoji
	}
}

// WorkInputBody is what Brain receives for a message the person wrote about a
// Work in Brain chat: the message framed with the Work. ok is false when the
// Work is gone; the message then goes as it is.
//
// A closed Work is reopened by it, whoever closed it (owner 12-09, Adam: a
// redo stays in the same Work, its rounds on that Work's page): the person
// following up on a Work is a follow-up, as their message to its Worker is
// (person_message.go). Brain is told so and continues there. The same request
// sent again (the app's retry) gets the body it was first admitted with.
func (s *Service) WorkInputBody(workID, receipt, conversationScopeKey, text string, files []attachment.File, reply *work.ConversationReplyTo) (string, bool) {
	if s == nil || s.store == nil {
		return "", false
	}
	workID = strings.TrimSpace(workID)
	if prior, ok := s.workInputAdmitted(workID, receipt, conversationScopeKey); ok {
		return prior, true
	}
	item, err := s.store.Work(workID)
	if err != nil {
		return "", false
	}
	if was := item.Status; was == WorkDone || was == WorkCancelled {
		if reopened, err := s.store.ReopenWorkForPerson(item.ID, "The person asked Brain about it again."); err != nil {
			logger.Warn("could not reopen the Work the person asked about", applog.Err(err), slog.String("work", item.ID))
		} else if reopened {
			if open, err := s.store.Work(item.ID); err == nil {
				return s.withReplyTo(workReopenedBody(open, was, text, files), reply, item.ID), true
			}
		}
	}
	return s.withReplyTo(WorkReplyBody(item, text, files), reply, item.ID), true
}

// workReopenedBody is WorkReplyBody for a Work the person's message reopened:
// Brain reads that it was closed and continues it in this Work.
func workReopenedBody(item Work, was WorkStatus, text string, files []attachment.File) string {
	body := WorkReplyBody(item, text, files)
	first, rest, _ := strings.Cut(body, "\n")
	return first + "\n(It was " + string(was) + "; this message from the person reopened it. Continue it here, in this Work, not in a new one.)\n" + rest
}

// workInputAdmitted is the body a request about workID was already admitted
// with, on the thread it goes to.
func (s *Service) workInputAdmitted(workID, receipt, conversationScopeKey string) (string, bool) {
	threadID := threadIDFromConversationScopeKey(conversationScopeKey)
	if threadID == "" {
		var err error
		if threadID, err = s.store.ChatThreadID(); err != nil {
			return "", false
		}
	}
	admission, found, err := s.store.BrainInputAdmission(receipt, threadID)
	if err != nil || !found || strings.TrimSpace(admission.WorkID) != workID {
		return "", false
	}
	return admission.DisplayBody, true
}

// RecordWorkInput records a message about an open Work (one it reopened, too)
// as the person's reply on it, as a reply from its page was: it shows in the
// Work's thread and answers what the Work asked. A Work still closed (its
// reopen failed) records nothing.
func (s *Service) RecordWorkInput(workID, receipt, text string, files []attachment.File, admission ExternalInputDisposition) error {
	if s == nil || s.store == nil {
		return nil
	}
	item, err := s.store.Work(strings.TrimSpace(workID))
	if err != nil || item.Status == WorkDone || item.Status == WorkCancelled {
		return nil
	}
	_, _, err = s.store.RecordWorkUserAction(WorkUserActionRequest{WorkID: item.ID, Kind: WorkUserReply, Text: text, Attachments: files}, admission, receipt)
	return err
}

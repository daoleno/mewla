package brain

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/google/uuid"
)

// What Brain needs from the person is part of its reply (package asks): each
// reply that lands in Chat is read once for its ask blocks, by its timeline
// row, so an ask is held whatever comes after it and whichever Host wrote it.
// It touches no Work: one it names is only a link.

// asksClosedShown is how many closed asks the apps get, for the cards in Chat
// that say how they ended.
const asksClosedShown = 40

// workAskPrefix is the shortest part of a Work's id that names its question in
// a settled block; the note writes workAskID.
const workAskPrefix = 8

// AsksPath is the asks' file, read by the prompt hook when the daemon is away.
func AsksPath(root string) string { return filepath.Join(root, "state", asks.FileName) }

// readAsks reads the replies that landed since the last read. The first read
// of all starts at the end: what stands in an old chat asks nothing.
func (s *Store) readAsks() {
	if s == nil || s.asks == nil {
		return
	}
	s.asksRead.Lock()
	defer s.asksRead.Unlock()
	from := s.asks.ReadTo()
	var end int64
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM timeline`).Scan(&end); err != nil {
		logger.Warn("could not read Brain's replies for asks", applog.Err(err))
		return
	}
	if from >= end {
		return
	}
	var replies []asks.Reply
	if from >= 0 {
		rows, err := s.db.Query(`SELECT seq, body FROM timeline WHERE seq > ? AND seq <= ? AND body LIKE ? ORDER BY seq`, from, end, "%"+asks.Language+"%")
		if err != nil {
			logger.Warn("could not read Brain's replies for asks", applog.Err(err))
			return
		}
		replies, err = scanAskReplies(rows)
		if err != nil {
			logger.Warn("could not read Brain's replies for asks", applog.Err(err))
			return
		}
	}
	s.checkConnects(replies)
	workAsks, changed, err := s.asks.Read(replies, end)
	if err != nil {
		// The cursor stays: the next reply reads these again.
		logger.Error("could not keep what Brain asks", applog.Err(err))
		return
	}
	for _, block := range workAsks {
		s.settleWorkQuestion(block)
	}
	s.connectsSettled(replies)
	if changed {
		s.broadcastWorkChange("")
	}
}

func scanAskReplies(rows *sql.Rows) ([]asks.Reply, error) {
	var out []asks.Reply
	err := eachReply(rows, func(row int64, item TimelineItem) {
		out = append(out, asks.Reply{Row: row, MessageID: item.ID, ThreadID: item.ThreadID, At: item.CreatedAt.UTC(), Blocks: asks.Blocks(item.Body)})
	})
	return out, err
}

// eachReply reads Brain's own replies among timeline rows (seq, body).
func eachReply(rows *sql.Rows, read func(row int64, item TimelineItem)) error {
	defer rows.Close()
	for rows.Next() {
		var row int64
		var body string
		if err := rows.Scan(&row, &body); err != nil {
			return err
		}
		var item TimelineItem
		if err := json.Unmarshal([]byte(body), &item); err != nil {
			return fmt.Errorf("decode timeline item: %w", err)
		}
		if item.Kind != timelineKindAssistantMessage || item.Role != "assistant" {
			continue
		}
		read(row, item)
	}
	return rows.Err()
}

// settleWorkQuestion ends a Work's own question (work update -question) that
// Brain settles in its reply, as clearing it from the command line does.
func (s *Store) settleWorkQuestion(block asks.Block) {
	if len(block.ID) < workAskPrefix {
		return
	}
	items, err := s.ListWork()
	if err != nil {
		return
	}
	for _, item := range items {
		if strings.TrimSpace(item.Question) == "" || item.Status == WorkDone || item.Status == WorkCancelled || !strings.HasPrefix(item.ID, block.ID) {
			continue
		}
		if _, err := s.UpdateWork(item.ID, WorkUpdate{Question: new(string)}); err != nil {
			logger.Warn("could not settle a Work's question", applog.Work(item.ID), applog.Err(err))
		}
		return
	}
}

func workAskID(id string) string {
	if len(id) > workAskPrefix && strings.Count(id, "-") == 4 {
		return id[:workAskPrefix]
	}
	return id
}

// shownAsks are the asks the apps draw: every open one and the newest closed.
func (s *Store) shownAsks() []asks.Ask {
	if s == nil || s.asks == nil {
		return nil
	}
	all := s.asks.All()
	closed := 0
	for _, item := range all {
		if item.State != asks.Open {
			closed++
		}
	}
	out := all[:0]
	for _, item := range all {
		if item.State != asks.Open {
			if closed--; closed >= asksClosedShown {
				continue
			}
		}
		out = append(out, item)
	}
	return out
}

func openAsks(items []asks.Ask) []asks.Ask {
	var out []asks.Ask
	for _, item := range items {
		if item.State == asks.Open {
			out = append(out, item)
		}
	}
	return out
}

// withAsk is the Work with what Brain asks the person on it as its question:
// its own, else the newest one asked in a reply that names it.
func (s *Store) withAsk(item Work) Work {
	if s.asks == nil || strings.TrimSpace(item.Question) != "" {
		return item
	}
	var newest asks.Ask
	for _, ask := range openAsks(s.asks.All()) {
		if ask.WorkID == item.ID && !ask.AskedAt.Before(newest.AskedAt) {
			newest = ask
		}
	}
	item.Question = newest.Question
	return item
}

// AskNote is what Brain is told of asks beside each message: the reminder of
// the form, and what is still open (the asks and the Works' own questions).
func (s *Service) AskNote() string {
	if s == nil || s.store == nil || s.store.asks == nil {
		return ""
	}
	now := s.nowUTC()
	open, dismissed := asks.Lines(s.store.asks.All(), now)
	if items, err := s.store.ListWork(); err == nil {
		for _, item := range items {
			question := strings.TrimSpace(item.Question)
			if question == "" || item.Status == WorkDone || item.Status == WorkCancelled || readOnceWork(item.ID) {
				continue
			}
			at := item.UpdatedAt
			if item.QuestionAt != nil {
				at = *item.QuestionAt
			}
			open = append(open, asks.Line{ID: workAskID(item.ID), Question: question, At: at})
		}
	}
	return asks.Note(open, dismissed, now)
}

// ErrAskNotAnswered: the answer never reached Brain, so the ask stays open.
var ErrAskNotAnswered = errors.New("Brain did not receive the answer")

// AskAnswer is the person's press on an ask's card, or their own words there.
type AskAnswer struct {
	ID   string
	Text string
	// RequestID makes a retried answer the same Brain input.
	RequestID string
}

// answerHead opens the person's message that answers an ask.
func answerHead(item asks.Ask) string {
	return "Re: " + strings.Join(strings.Fields(item.Question), " ") + " (ask " + item.ID + ")\n"
}

// AnswerAsk sends the person's answer to Brain as their message and closes the
// ask. An answer Brain did not get leaves it open.
func (s *Service) AnswerAsk(answer AskAnswer) (asks.Ask, ExternalInputDisposition, error) {
	if s == nil || s.store == nil || s.store.asks == nil {
		return asks.Ask{}, ExternalInputNotSubmitted, fmt.Errorf("brain service is not configured")
	}
	answer.Text = strings.TrimSpace(answer.Text)
	item, err := s.store.asks.Get(strings.TrimSpace(answer.ID))
	if err != nil {
		return item, ExternalInputNotSubmitted, err
	}
	if answer.Text == "" {
		return item, ExternalInputNotSubmitted, fmt.Errorf("an answer needs words")
	}
	return s.answerAsk(item, answer.Text, "ask-answer:"+item.ID+":"+firstNonEmpty(strings.TrimSpace(answer.RequestID), uuid.NewString()))
}

// answerAsk sends text to Brain as item's answer under receipt, and closes item once Brain has it.
func (s *Service) answerAsk(item asks.Ask, text, receipt string) (asks.Ask, ExternalInputDisposition, error) {
	if item.State != asks.Open {
		if threadID, err := s.store.ChatThreadID(); err == nil {
			if _, sent, err := s.store.BrainInputAdmission(receipt, threadID); err == nil && sent {
				return item, ExternalInputAccepted, nil // the same press again
			}
		}
		return item, ExternalInputNotSubmitted, asks.ErrClosed
	}
	question := strings.Join(strings.Fields(item.Question), " ")
	askedIn := ""
	if len(item.Places) > 0 {
		askedIn = item.Places[len(item.Places)-1].MessageID
	}
	admission, submitErr := s.submitExternalUserInput(receipt, answerHead(item)+text, "",
		WorkInput{AskID: item.ID, AskedIn: askedIn, Text: question + "\n" + text})
	if submitErr != nil || admission == ExternalInputNotSubmitted {
		if submitErr == nil {
			submitErr = ErrAskNotAnswered
		}
		return item, admission, submitErr
	}
	closed, err := s.store.asks.End(item.ID, asks.Answered, text, s.nowUTC())
	if errors.Is(err, asks.ErrClosed) {
		err = nil // Brain settled it while the answer was on its way
	}
	s.store.broadcastWorkChange("")
	return closed, admission, err
}

// DismissAsk takes an ask off the person's list for good. It sends nothing:
// Brain reads of it beside its next messages.
func (s *Service) DismissAsk(id string) (asks.Ask, error) {
	if s == nil || s.store == nil || s.store.asks == nil {
		return asks.Ask{}, fmt.Errorf("brain service is not configured")
	}
	item, err := s.store.asks.End(strings.TrimSpace(id), asks.Dismissed, "", s.nowUTC())
	if err != nil {
		if errors.Is(err, asks.ErrClosed) && item.State == asks.Dismissed {
			return item, nil
		}
		return item, err
	}
	if offers := s.store.offers(); item.Connect != "" && offers != nil {
		offers.Refuse(item.Connect)
	}
	s.store.broadcastWorkChange("")
	return item, nil
}

// withoutStatements takes Brain's closing statement out of its replies: Chat
// never shows it, and a reply that is nothing else is no message. That it said
// it is only progress stays with the row (Progress), beside its text.
func withoutStatements(events []work.CodexConversationEvent) []work.CodexConversationEvent {
	var out []work.CodexConversationEvent
	for index, event := range events {
		body := event.Body
		if strings.TrimSpace(event.Kind) == timelineKindAssistantMessage {
			event.Progress = event.Progress || asks.IsProgress(body)
			body = asks.Shown(body, event.Partial)
		}
		if body == event.Body {
			if out != nil {
				out = append(out, event)
			}
			continue
		}
		if out == nil {
			out = append(make([]work.CodexConversationEvent, 0, len(events)), events[:index]...)
		}
		if event.Body = body; strings.TrimSpace(body) != "" {
			out = append(out, event)
		}
	}
	if out == nil {
		return events
	}
	return out
}

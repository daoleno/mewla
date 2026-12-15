package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/gorilla/websocket"
)

// answerChoiceRequest is the client payload for answer_choice. It names the
// pending tool call and picks option indexes; the questions themselves are
// re-read from the provider transcript, never trusted from the client.
type answerChoiceRequest struct {
	CallID  string            `json:"call_id"`
	Answers []ChoiceSelection `json:"answers"`
}

// ChoiceSelection answers one question: zero-based option indexes and/or
// free text for the Other row.
type ChoiceSelection struct {
	Selected []int  `json:"selected"`
	Other    string `json:"other"`
}

const answerChoiceConfirmTimeout = 8 * time.Second

// choiceGoneSettle is how long the transcript gets to record a question the
// Terminal no longer shows (answered there a moment ago) before Mewla says
// the screen, not the question, is what it cannot read.
const choiceGoneSettle = 1500 * time.Millisecond

func (s *Server) handleAnswerChoice(conn *websocket.Conn, raw clientMessage) {
	var request answerChoiceRequest
	if len(raw.ChoiceAnswer) == 0 || json.Unmarshal(raw.ChoiceAnswer, &request) != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "answer_choice_invalid", "missing choice answer")
		return
	}
	resolved := s.resolveCodexConversationWorker(raw)
	if !resolved.ready || !resolved.fromWatcher || resolved.provider != work.WorkerProviderClaude {
		s.sendErrorWithRequestID(conn, raw.RequestID, "answer_choice_refused", "This Session is not a live Claude Session.")
		return
	}
	load := s.choiceConversationLoader(resolved)
	// The question, read before the answer settles it.
	var asked *work.CodexConversationEvent
	if conversation, loadErr := load(); loadErr == nil {
		if event, ok := work.PendingConversationChoice(conversation, request.CallID); ok {
			asked = &event
		}
	}
	answers, err := s.answerChoice(resolved.targetID, request, load)
	if err != nil {
		code, message := "answer_choice_failed", err.Error()
		logger.Warn("answer_choice failed", applog.Err(err), applog.Session(resolved.targetID), slog.String("call", request.CallID))
		if errors.Is(err, watcher.ErrClaudeChoiceGone) {
			code, message = "answer_choice_gone", "This question has already passed."
		} else if errors.Is(err, watcher.ErrClaudeChoiceRefused) {
			code = "answer_choice_refused"
			message = strings.TrimPrefix(message, watcher.ErrClaudeChoiceRefused.Error()+": ")
			message = strings.ToUpper(message[:1]) + message[1:] + "."
		}
		s.sendErrorWithRequestID(conn, raw.RequestID, code, message)
		return
	}
	if asked != nil {
		s.recordAnswered(ChoiceAnswerRecord(resolved.targetID, *asked, answers, s.answeredByConn(conn), time.Now()))
	}
	s.sendJSON(conn, map[string]any{
		"type":       "choice_answered",
		"request_id": raw.RequestID,
		"worker_id":  resolved.targetID,
		"call_id":    request.CallID,
		"answers":    answers,
	})
}

// answerChoice drives the pending choice and returns the answers Claude
// recorded, after proving they are exactly the requested ones.
func (s *Server) answerChoice(workerID string, request answerChoiceRequest, load func() (work.CodexConversation, error)) ([]string, error) {
	drive := s.answerClaudeChoiceOverride
	if drive == nil {
		drive = s.watcher.AnswerClaudeChoice
	}
	return driveChoiceAnswer(workerID, request, load, drive)
}

// driveChoiceAnswer is the one answer path of a pending AskUserQuestion, shared
// by the app and `mewla worker answer`: questions come from the transcript,
// never from the caller, and the recorded answers are checked against the
// requested ones.
func driveChoiceAnswer(workerID string, request answerChoiceRequest, load func() (work.CodexConversation, error), drive func(string, []watcher.ClaudeChoiceQuestion, []watcher.ClaudeChoiceAnswer) error) ([]string, error) {
	conversation, err := load()
	if err != nil {
		return nil, err
	}
	event, ok := work.PendingConversationChoice(conversation, request.CallID)
	if !ok {
		return nil, watcher.ErrClaudeChoiceGone
	}
	questions := make([]watcher.ClaudeChoiceQuestion, len(event.Choice.Questions))
	for index, question := range event.Choice.Questions {
		options := make([]string, len(question.Options))
		for option := range question.Options {
			options[option] = question.Options[option].Label
		}
		questions[index] = watcher.ClaudeChoiceQuestion{
			Question:    question.Question,
			Header:      question.Header,
			MultiSelect: question.MultiSelect,
			Options:     options,
			AllowsOther: question.AllowsOther(),
		}
	}
	answers := make([]watcher.ClaudeChoiceAnswer, len(request.Answers))
	for index, answer := range request.Answers {
		answers[index] = watcher.ClaudeChoiceAnswer{Selected: answer.Selected, Other: answer.Other}
	}
	expected, err := watcher.ExpectedClaudeChoiceAnswers(questions, answers)
	if err != nil {
		return nil, err
	}
	if err := drive(workerID, questions, answers); err != nil {
		if errors.Is(err, watcher.ErrClaudeChoiceGone) && !choicePassed(load, request.CallID, choiceGoneSettle) {
			// The transcript still waits for this answer: the question has not
			// passed, the Terminal only does not show it as Mewla can read it.
			logger.Warn("answer_choice: screen says gone, transcript says pending", applog.Err(err), applog.Session(workerID), slog.String("call", request.CallID))
			return nil, fmt.Errorf("%w: the Terminal doesn't show this question; answer it there", watcher.ErrClaudeChoiceRefused)
		}
		return nil, err
	}
	deadline := time.Now().Add(answerChoiceConfirmTimeout)
	for {
		conversation, err := load()
		if err == nil {
			if recorded, settled := settledConversationChoice(conversation, request.CallID); settled {
				if recorded.State != work.ConversationChoiceAnswered {
					return nil, fmt.Errorf("Claude recorded the question as %s", recorded.State)
				}
				for index, parts := range expected {
					if index >= len(recorded.Answers) || !watcher.ClaudeChoiceAnswerMatches(recorded.Answers[index], parts) {
						return recorded.Answers, fmt.Errorf("Claude recorded %q for question %d, expected %q", strings.Join(recorded.Answers, " / "), index+1, strings.Join(parts, ", "))
					}
				}
				return recorded.Answers, nil
			}
		}
		if !time.Now().Before(deadline) {
			return nil, fmt.Errorf("the answer was submitted but Claude has not recorded it yet")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// choicePassed reports whether the transcript stops waiting for this call
// within settle: answered, dismissed or replaced.
func choicePassed(load func() (work.CodexConversation, error), callID string, settle time.Duration) bool {
	deadline := time.Now().Add(settle)
	for {
		if conversation, err := load(); err == nil {
			if _, pending := work.PendingConversationChoice(conversation, callID); !pending {
				return true
			}
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func settledConversationChoice(conversation work.CodexConversation, callID string) (work.ConversationChoice, bool) {
	for _, event := range conversation.Events {
		if event.CallID == callID && event.Choice != nil && event.Choice.State != work.ConversationChoicePending {
			return *event.Choice, true
		}
	}
	return work.ConversationChoice{}, false
}

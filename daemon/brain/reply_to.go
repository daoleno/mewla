package brain

import (
	"strings"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/work"
)

// replyWordsMax bounds the quoted words, in runes: enough to know the piece by.
const replyWordsMax = 200

// CleanReplyTo is `send_input`'s reply_to as it is kept and framed: one line of
// words, an id with no space in it; nil when it names nothing. An app from
// before it sends none, and a daemon from before it ignores it: the message is
// then the words alone.
func CleanReplyTo(to *work.ConversationReplyTo) *work.ConversationReplyTo {
	if to == nil {
		return nil
	}
	out := work.ConversationReplyTo{MessageID: strings.TrimSpace(to.MessageID), From: "brain", Words: strings.Join(strings.Fields(to.Words), " ")}
	if to.From == "you" {
		out.From = "you"
	}
	if len(out.MessageID) > 200 || strings.ContainsAny(out.MessageID, " \t\r\n()") {
		out.MessageID = ""
	}
	if utf8.RuneCountInString(out.Words) > replyWordsMax {
		out.Words = string([]rune(out.Words)[:replyWordsMax-1]) + "…"
	}
	if out.MessageID == "" {
		return nil
	}
	// An answer sent again after an edit still quotes its ask.
	if id := strings.TrimSpace(to.AskID); out.From == "brain" && len(id) <= 32 && !strings.ContainsAny(id, " \t\r\n()") {
		out.AskID = id
	}
	return &out
}

// replyToLine says which words of the thread the person's message answers: the
// piece they held and replied to, with the asks written in it.
func (s *Service) replyToLine(from *work.ConversationReplyTo, workID string) string {
	to := CleanReplyTo(from)
	if to == nil {
		return ""
	}
	whose := "your"
	if to.From == "you" {
		whose = "their own"
	}
	said, marks := pieceSaid(from.Text, to.Words), ""
	if to.From == "brain" && s != nil && s.store != nil {
		text := from.Text
		if text == "" {
			text = to.Words
		}
		ids, _ := s.asksInPiece(to.MessageID, workID, text)
		// A quoted question may be cut, or without its link, and so name none.
		if len(ids) == 0 && to.AskID != "" && s.store.asks != nil {
			if _, err := s.store.asks.Get(to.AskID); err == nil {
				ids = []string{to.AskID}
			}
		}
		marks = s.asksMarks(ids, workID)
	}
	// A question that stands in no message is named by its words alone.
	if said != "" && (strings.HasPrefix(to.MessageID, workQuestionID) || strings.HasPrefix(to.MessageID, "ask:")) {
		return "(They reply to your question: \"" + said + "\"" + marks + ")"
	}
	if said == "" {
		return "(They reply to " + whose + " message " + to.MessageID + marks + ".)"
	}
	return "(They reply to these words of " + whose + " message " + to.MessageID + ": \"" + said + "\"" + marks + ")"
}

// ReplyInputBody is what Brain receives for a message that answers a piece of
// the thread which is about no Work; about one, WorkInputBody frames it. A
// request sent again reads as it first did, wherever its ask stands by now.
func (s *Service) ReplyInputBody(receipt, conversationScopeKey string, to *work.ConversationReplyTo, message string) string {
	if CleanReplyTo(to) == nil {
		return message
	}
	if prior, ok := s.workInputAdmitted("", receipt, conversationScopeKey); ok {
		return prior
	}
	if line := s.replyToLine(to, ""); line != "" {
		return line + "\n" + message
	}
	return message
}

// withReplyTo puts what a message about a Work answers under the line that
// names the Work.
func (s *Service) withReplyTo(body string, to *work.ConversationReplyTo, workID string) string {
	line := s.replyToLine(to, workID)
	if line == "" {
		return body
	}
	head, rest, _ := strings.Cut(body, "\n")
	return head + "\n" + line + "\n" + rest
}

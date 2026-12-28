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
	return &out
}

// replyToLine says which words of the thread the person's message answers: the
// piece they held and replied to.
func replyToLine(to *work.ConversationReplyTo) string {
	to = CleanReplyTo(to)
	if to == nil {
		return ""
	}
	whose := "your"
	if to.From == "you" {
		whose = "their own"
	}
	if to.Words == "" {
		return "(They reply to " + whose + " message " + to.MessageID + ".)"
	}
	return "(They reply to these words of " + whose + " message " + to.MessageID + ": \"" + to.Words + "\")"
}

// ReplyInputBody is what Brain receives for a message that answers a piece of
// the thread which is about no Work; about one, WorkInputBody frames it.
func ReplyInputBody(to *work.ConversationReplyTo, message string) string {
	if line := replyToLine(to); line != "" {
		return line + "\n" + message
	}
	return message
}

// withReplyTo puts what a message about a Work answers under the line that
// names the Work.
func withReplyTo(body string, to *work.ConversationReplyTo) string {
	line := replyToLine(to)
	if line == "" {
		return body
	}
	head, rest, _ := strings.Cut(body, "\n")
	return head + "\n" + line + "\n" + rest
}

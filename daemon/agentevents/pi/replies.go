package pi

import (
	"strings"

	"github.com/daoleno/mewla/daemon/livetext"
)

// StreamSource is the source a Pi reply carries in live text and in rows.
const StreamSource = "pi"

// MessageKey names a Pi assistant message by the timestamp Pi stamps on it when
// the reply starts and keeps in its session file, so a reply streaming live and
// the row Pi writes for it are one: the live text's message id and the stream
// key of the row (work.PiStreamKey) are both built from it.
func MessageKey(timestamp string) string {
	return "pi:" + strings.TrimSpace(timestamp)
}

// Replies feeds one Worker's reply text, as its extension sends it, to the live
// text hub. A reply is one assistant message: reply_start opens it, reply_text
// adds to a text block, reply_end ends it. Pi's thinking is not sent.
type Replies struct {
	hub     *livetext.Hub
	session string
	mid     string
	stream  *livetext.Stream
}

// NewReplies returns the feed of the Worker's Session.
func NewReplies(hub *livetext.Hub, session string) *Replies {
	return &Replies{hub: hub, session: session}
}

// Apply takes one extension message; any other is not a reply's.
func (r *Replies) Apply(msg Message) {
	switch msg.T {
	case "reply_start":
		r.end(false)
		if strings.TrimSpace(msg.MID) == "" {
			return
		}
		r.mid = msg.MID
		r.stream = r.hub.OpenStream(r.session, StreamSource, MessageKey(msg.MID))
	case "reply_text":
		if r.stream != nil && msg.MID == r.mid {
			r.stream.Text(msg.Index, msg.Delta)
		}
	case "reply_end":
		if msg.MID == r.mid {
			r.end(true)
		}
	}
}

// Close ends a reply still open when the extension goes: what came stays.
func (r *Replies) Close() { r.end(false) }

func (r *Replies) end(complete bool) {
	if r.stream != nil {
		r.stream.Close(complete)
	}
	r.stream, r.mid = nil, ""
}

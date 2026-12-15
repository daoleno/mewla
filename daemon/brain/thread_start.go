package brain

import (
	"strconv"
	"strings"
	"time"
)

// threadStartSkew is how far before its chat began a provider row may be
// stamped and still be the chat's: the Host starts after the chat does, so a
// row of its conversation is later, give or take clock rounding.
const threadStartSkew = 5 * time.Second

// chatThreadStart is when a chat began, read from its id (newChatThreadID
// names the moment). A thread id of another shape carries no start.
func chatThreadStart(threadID string) (time.Time, bool) {
	raw, ok := strings.CutPrefix(strings.TrimSpace(threadID), "brain_")
	if !ok {
		return time.Time{}, false
	}
	ns, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || ns <= 0 {
		return time.Time{}, false
	}
	return time.Unix(0, ns).UTC(), true
}

// predatesChat reports a provider transcript row stamped before its chat
// began. A chat starts with a fresh conversation (New chat hands nothing
// over), so such a row is another conversation's, brought in by a binding to
// the wrong transcript: it is neither written nor shown, and a row already
// stored stays in the store. Brain's own rows (a person's message, Work
// cards, Calendar results) are never judged by this.
func predatesChat(origin, kind string, createdAt, start time.Time) bool {
	if origin != TimelineOriginTranscript && origin != TimelineOriginProvider {
		return false
	}
	switch kind {
	case timelineKindUserMessage, timelineKindAssistantMessage, timelineKindUpdate:
	default:
		return false
	}
	return !createdAt.IsZero() && createdAt.Before(start.Add(-threadStartSkew))
}

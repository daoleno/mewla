package server

import (
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/comics"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/gorilla/websocket"
)

// promptSuggestionInterval is how often a watched Chat reads its agent's input
// box. Claude draws its suggestion some seconds after a turn, so a finished
// turn is read again and again while somebody looks.
const promptSuggestionInterval = 800 * time.Millisecond

// promptSuggestionFollower is what one Chat subscription was last told.
type promptSuggestionFollower struct {
	sent   string
	turn   string
	readAt time.Time
}

// publishPromptSuggestion tells a Chat that asked for it the next prompt
// Claude suggests, "" when it suggests none. It goes beside the conversation,
// not in it: it is what the input box shows now, not something that was said.
// Nothing is read while a turn runs, and a new turn starts from nothing, so
// the same words suggested again are sent again.
func (s *Server) publishPromptSuggestion(
	conn *websocket.Conn,
	raw clientMessage,
	subscriptionID string,
	generation string,
	snapshot *codexConversationSubscriptionSnapshot,
	follower *promptSuggestionFollower,
	now time.Time,
) {
	if !raw.PromptSuggestion || !s.isCurrentCodexSubscription(conn, subscriptionID, generation) {
		return
	}
	targetID := strings.TrimSpace(raw.TargetID)
	if targetID == "" {
		targetID = strings.TrimSpace(raw.WorkerID)
	}
	turn, running, available := "", false, false
	if snapshot != nil {
		available = snapshot.conversation.Available
		if activity := snapshot.conversation.Activity; activity != nil {
			turn, running = activity.ID, activity.Status == work.ProviderActivityRunning
		}
	}
	suggestion := ""
	if available && !running {
		if turn == follower.turn && now.Sub(follower.readAt) < promptSuggestionInterval {
			return
		}
		follower.readAt = now
		suggestion = s.promptSuggestion(targetID)
	}
	told := suggestion == follower.sent && (suggestion == "" || turn == follower.turn)
	follower.turn, follower.sent = turn, suggestion
	if told {
		return
	}
	s.sendJSON(conn, map[string]any{
		"type":       "codex_conversation_suggestion",
		"request_id": subscriptionID,
		"generation": generation,
		"worker_id":  targetID,
		"suggestion": suggestion,
	})
}

func (s *Server) promptSuggestion(targetID string) string {
	suggestion := ""
	if s.promptSuggestionOverride != nil {
		suggestion = s.promptSuggestionOverride(targetID)
	} else {
		suggestion = s.watcher.PromptSuggestion(targetID)
	}
	// While comics are off Brain is told nothing of them, but a chat that had
	// some keeps suggesting the next one.
	if s.brain != nil && comics.Asked(suggestion) && (s.comics == nil || !s.comics.Setting().Enabled) && targetID == s.brain.CurrentHostSessionID() {
		return ""
	}
	return suggestion
}

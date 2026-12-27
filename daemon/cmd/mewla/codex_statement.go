package main

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/codexctl"
	"github.com/daoleno/mewla/daemon/work"
)

// Codex's own Stop hook runs only once the person trusts it in Codex, so a
// turn of Brain's Codex is checked here, as its app-server says it completed.
// One whose reply does not say what it needs from the person gets a turn of its
// own with that note and no message: Chat has nothing to hide, and the reply
// stands as it was written.

// codexStatement follows a thread's turns for that check. Only the session's
// loop touches it, but for backTurn's answer (codexSession.mu).
type codexStatement struct {
	// turn is the turn last said its reply is the last message of.
	turn, last string
	// back is the turn that was sent back: it is never sent back again.
	back string
	// sending: the turn that goes back is being started.
	sending bool
}

func (s *codexSession) checkStatement(ctx context.Context, client *codexctl.Client, method string, params json.RawMessage, thread string) {
	if (method != "item/completed" && method != "turn/completed") || thread == "" || s.owner.stated == nil || !s.owner.stated(s.workerID) {
		return
	}
	var p struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
		Item     struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"item"`
		Turn struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"turn"`
	}
	if json.Unmarshal(params, &p) != nil || p.ThreadID != thread {
		return
	}
	if method == "turn/completed" && p.Turn.Status == "completed" && s.owner.answered != nil {
		s.owner.answered()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if method == "item/completed" {
		if p.Item.Type == "agentMessage" && strings.TrimSpace(p.Item.Text) != "" {
			s.statement.turn, s.statement.last = p.TurnID, p.Item.Text
		}
		return
	}
	if p.Turn.Status != "completed" || s.statement.turn != p.Turn.ID || asks.Stated(s.statement.last) {
		return
	}
	if s.statement.sending || s.statement.back == p.Turn.ID {
		logUnstatedReply(work.WorkerProviderCodex)
		return
	}
	s.statement.sending = true
	notes := map[string]string{}
	if s.owner.notes != nil {
		maps.Copy(notes, s.owner.notes(s.workerID, ""))
	}
	notes["mewla.asks.missing"] = asks.SendBack
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		turn, err := client.StartTurn(ctx, thread, "", "", notes)
		s.mu.Lock()
		s.statement.sending, s.statement.back = false, turn
		s.mu.Unlock()
		if err != nil {
			eventsLogger.Warn("could not ask Brain's Codex what its reply needs from the person", applog.Err(err), applog.Session(s.workerID))
		}
	}()
}

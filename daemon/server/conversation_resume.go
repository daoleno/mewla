package server

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Resuming a conversation on a new socket. A phone's connection drops many
// times a day (Android cuts a backgrounded app's sockets about 5 s after it
// leaves the screen: 1,201 drops in 3 days on the owner's phone, 11-29), and
// each reconnect asked every open chat for its whole snapshot again, some
// 250 KB compressed for Brain's thread. The daemon now keeps what a
// subscription last sent when its socket goes away. The same device asking
// again with that subscription's generation and the revision it holds gets
// the rest as deltas from there, and the snapshot only when they don't match.

const (
	// heldConversationTTL is how long a conversation is kept for its device
	// after the socket went away.
	heldConversationTTL = 10 * time.Minute
	// heldConversationsPerDevice and heldConversationsMax bound what is kept.
	heldConversationsPerDevice = 8
	heldConversationsMax       = 64
	// resumeTakeOverWait is how long a resume waits for the subscription it
	// takes over (still on the device's old socket, which the daemon has not
	// seen go yet) to hand over what it sent.
	resumeTakeOverWait = 3 * time.Second
)

var (
	// errConversationSocketGone ends a subscription whose socket closed.
	errConversationSocketGone = errors.New("the socket went away")
	// errConversationTakenOver ends a subscription its device resumed on a
	// newer socket.
	errConversationTakenOver = errors.New("resumed on the device's newer socket")
)

type heldConversation struct {
	device   string
	key      string
	snapshot *codexConversationSubscriptionSnapshot
	at       time.Time
}

// conversationHolds is what ended subscriptions last sent, by generation.
type conversationHolds struct {
	mu      sync.Mutex
	held    map[string]heldConversation
	waiting map[string]chan struct{}
}

// keep holds what the subscription of this generation last sent.
func (h *conversationHolds) keep(generation, device, key string, snapshot *codexConversationSubscriptionSnapshot, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.held == nil {
		h.held = map[string]heldConversation{}
	}
	h.held[generation] = heldConversation{device: device, key: key, snapshot: snapshot, at: now}
	h.pruneLocked(device, now)
	if ready := h.waiting[generation]; ready != nil {
		close(ready)
		delete(h.waiting, generation)
	}
}

func (h *conversationHolds) pruneLocked(device string, now time.Time) {
	perDevice := 0
	for generation, held := range h.held {
		if now.Sub(held.at) > heldConversationTTL {
			delete(h.held, generation)
		} else if held.device == device {
			perDevice++
		}
	}
	for perDevice > heldConversationsPerDevice || len(h.held) > heldConversationsMax {
		oldest, found := "", false
		for generation, held := range h.held {
			if perDevice > heldConversationsPerDevice && held.device != device {
				continue
			}
			if !found || held.at.Before(h.held[oldest].at) {
				oldest, found = generation, true
			}
		}
		if !found {
			return
		}
		if h.held[oldest].device == device {
			perDevice--
		}
		delete(h.held, oldest)
	}
}

// ready is closed once the subscription of this generation is held.
func (h *conversationHolds) ready(generation string) <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.held[generation]; ok {
		done := make(chan struct{})
		close(done)
		return done
	}
	if h.waiting == nil {
		h.waiting = map[string]chan struct{}{}
	}
	if h.waiting[generation] == nil {
		h.waiting[generation] = make(chan struct{})
	}
	return h.waiting[generation]
}

// take hands over what the subscription of this generation last sent, if it
// was the same device's, of the same conversation, at the revision the
// device holds; it is gone after either way. why says what did not match.
func (h *conversationHolds) take(generation, device, key string, revision int64, now time.Time) (snapshot *codexConversationSubscriptionSnapshot, why string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.waiting, generation)
	held, ok := h.held[generation]
	if !ok {
		return nil, "not_held"
	}
	if held.device != device || held.key != key {
		return nil, "other_conversation"
	}
	delete(h.held, generation)
	if now.Sub(held.at) > heldConversationTTL {
		return nil, "expired"
	}
	if held.snapshot.revision != revision {
		return nil, "revision"
	}
	return held.snapshot, ""
}

// codexConversationResumeKey is the conversation a subscription follows.
func codexConversationResumeKey(raw clientMessage) string {
	return strings.Join([]string{
		strings.TrimSpace(raw.TargetID),
		strings.TrimSpace(raw.WorkerID),
		strings.TrimSpace(raw.ConversationScopeKey),
	}, "\x00")
}

func (s *Server) connDevice(conn *websocket.Conn) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if owner := s.clients[conn]; owner != nil {
		return owner.deviceID
	}
	return ""
}

// resumeCodexConversation is what the subscription the request resumes last
// sent, or nil when it asks for none or it cannot be had. A subscription of
// that generation still live on the device's older socket is ended and
// hands over.
func (s *Server) resumeCodexConversation(ctx context.Context, conn *websocket.Conn, raw clientMessage, device string) *codexConversationSubscriptionSnapshot {
	generation := strings.TrimSpace(raw.ResumeGeneration)
	if generation == "" || raw.ResumeRevision <= 0 || device == "" {
		return nil
	}
	ready := s.conversationHolds.ready(generation)
	if s.takeOverCodexSubscription(conn, device, generation) {
		timer := time.NewTimer(resumeTakeOverWait)
		select {
		case <-ready:
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
	}
	snapshot, why := s.conversationHolds.take(generation, device, codexConversationResumeKey(raw), raw.ResumeRevision, time.Now())
	if snapshot == nil {
		logger.Debug("conversation resume refused", slog.String("device", device), slog.String("reason", why))
	}
	return snapshot
}

// takeOverCodexSubscription ends the device's subscription of this generation
// on another socket, and says whether there was one.
func (s *Server) takeOverCodexSubscription(conn *websocket.Conn, device, generation string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for other, subs := range s.codexSubs {
		if other == conn {
			continue
		}
		if owner := s.clients[other]; owner == nil || owner.deviceID != device {
			continue
		}
		for _, sub := range subs {
			if sub.generation == generation && sub.end != nil {
				sub.end(errConversationTakenOver)
				return true
			}
		}
	}
	return false
}

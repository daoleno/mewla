package server

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/push"
	"github.com/daoleno/mewla/daemon/watcher"
)

// What the phone did with a notification, as the app and the server report it.
const (
	notificationTapped    = "tapped"
	notificationViewed    = "viewed"
	notificationOpenedApp = "opened_app"
)

// NotificationPresence is what the phone was doing at a moment: connected, in
// the foreground, and with a given Session open.
type NotificationPresence struct {
	Foreground bool
	// ForegroundKnown is false when an app is connected but has never said
	// whether it is in the foreground (an older app version).
	ForegroundKnown bool
	Connected       bool
	Viewing         bool
}

// SetNotificationRecorder lets Watch hear what the phone does with
// notifications and which ones the server held back.
func (s *Server) SetNotificationRecorder(recorder notificationRecorder) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notifications = recorder
}

func (s *Server) notificationRecorder() notificationRecorder {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.notifications
}

// handleNotificationResponse hears that the person tapped a notification. The
// app sends only the notification's id, the action and when it happened.
func (s *Server) handleNotificationResponse(raw clientMessage) {
	recorder := s.notificationRecorder()
	id := strings.TrimSpace(raw.NotificationID)
	if recorder == nil || id == "" {
		return
	}
	action := strings.TrimSpace(raw.Action)
	if action == "" {
		action = notificationTapped
	}
	var at time.Time
	if raw.OccurredAtMS > 0 {
		at = time.UnixMilli(raw.OccurredAtMS)
	}
	recorder.NotificationResponse(id, action, at)
}

// handleAppState keeps whether this connection's app is in the foreground, and
// counts bringing the app forward as a (weak) response to recent notifications.
func (s *Server) handleAppState(conn *websocket.Conn, raw clientMessage) {
	state := strings.TrimSpace(raw.AppState)
	s.mu.Lock()
	s.appStates[conn] = state
	recorder := s.notifications
	s.mu.Unlock()
	if recorder != nil && state == "active" {
		recorder.NotificationEngaged(notificationOpenedApp, "")
	}
}

// NotificationPresence says what the phone was doing when a notification about
// workerID went out.
func (s *Server) NotificationPresence(workerID string) NotificationPresence {
	target := strings.TrimSpace(workerID)
	s.mu.Lock()
	defer s.mu.Unlock()
	presence := NotificationPresence{Connected: len(s.clients) > 0}
	// With no app connected, it is certainly not in the foreground.
	presence.ForegroundKnown = !presence.Connected
	for conn := range s.clients {
		if state := s.appStates[conn]; state != "" {
			presence.ForegroundKnown = true
			if state == "active" {
				presence.Foreground = true
			}
		}
		if target != "" && strings.TrimSpace(s.active[conn]) == target {
			presence.Viewing = true
		}
	}
	return presence
}

// doneSuppression says why a worker_done push should not go out, or "" when it
// should. The first done of a Work in a run is pushed (the Work's later
// versions and progress stay in the app); blocked or failed on the Work starts
// a new run, since the person then acted on it.
func (s *Server) doneSuppression(ev watcher.SessionEvent, kind string) string {
	workID := ""
	if s.brain != nil {
		workID, _ = s.brain.TurnWorkID(ev.WorkerID, ev.TurnID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if kind != push.KindWorkerDone {
		if workID != "" {
			delete(s.doneNotified, workID)
		}
		return ""
	}
	foreground := false
	for conn := range s.clients {
		if s.appStates[conn] == "active" {
			foreground = true
			break
		}
	}
	if foreground {
		return "app_in_foreground"
	}
	if workID == "" {
		return ""
	}
	if s.doneNotified[workID] {
		return "work_already_notified"
	}
	if s.doneNotified == nil {
		s.doneNotified = make(map[string]bool)
	}
	s.doneNotified[workID] = true
	return ""
}

// noteSuppressedNotification records a Worker notification the server decided
// not to send, so Watch can tell a rightly quiet moment from a missed one.
func (s *Server) noteSuppressedNotification(ev watcher.SessionEvent, reason string) {
	recorder := s.notificationRecorder()
	if recorder == nil || ev.Worker == nil || ev.Type != "worker_state_change" || ev.OldState == ev.NewState {
		return
	}
	kind, ok := workerNotificationKind(ev.NewState)
	if !ok {
		return
	}
	title, body := push.WorkerMessageText(kind, s.workerNotice(ev))
	recorder.NotificationSuppressed(kind, ev.WorkerID, title, body, reason)
}

// asksOwner reports whether a Session's state is the owner's to answer. A
// delegated Worker's own report (--attention user_input, blocked) is
// addressed to Brain, which asks the owner only through its Work's question
// (`mewla brain work update -question`); a prompt or an approval on its
// terminal (a sign-in, an approval outside the brief) is the owner's. A
// Session the owner started keeps asking the owner (owner 2026-11-13).
func asksOwner(worker *classifier.Worker, approvals int) bool {
	if worker == nil {
		return false
	}
	if approvals > 0 || worker.State == classifier.StateBlocked && terminalPromptID(worker) != "" {
		return true
	}
	return worker.NeedsAttention && !worker.Delegated
}

// terminalPromptID is the blocking prompt open in a Session's terminal: its
// ID, "-" for one without an ID, "" for none.
func terminalPromptID(worker *classifier.Worker) string {
	if worker == nil {
		return ""
	}
	if worker.Prompt != nil {
		if worker.Prompt.ID != "" {
			return worker.Prompt.ID
		}
		return "-"
	}
	if worker.DetailsJSON != "" {
		var details struct {
			Prompt struct {
				ID string `json:"id"`
			} `json:"prompt"`
		}
		if json.Unmarshal([]byte(worker.DetailsJSON), &details) == nil && details.Prompt.ID != "" {
			return details.Prompt.ID
		}
	}
	return ""
}

// workerNotificationKind is the notification a Worker's new state earns, if any.
func workerNotificationKind(state string) (string, bool) {
	switch state {
	case "blocked":
		return push.KindWorkerBlocked, true
	case "failed":
		return push.KindWorkerFailed, true
	case "done":
		return push.KindWorkerDone, true
	}
	return "", false
}

// workerNotice is what a Worker notification says about the Worker of a
// session event. A Worker stopped at a prompt is told in plain words, never
// by its summary, which carries the command.
func (s *Server) workerNotice(ev watcher.SessionEvent) push.WorkerNotice {
	notice := push.WorkerNotice{WorkerID: ev.WorkerID, Window: ev.Worker.Window, Summary: ev.Worker.Summary}
	if ev.NewState == string(classifier.StateBlocked) {
		notice.Heading, notice.Sentence = s.promptWords(ev.Worker)
	}
	return notice
}

// workerPushPath is where the last blocked or failed push of each Worker is
// kept, beside the rest of the daemon's state.
func workerPushPath(manager *auth.Manager) string {
	if manager == nil || manager.StorageDir() == "" {
		return ""
	}
	return filepath.Join(manager.StorageDir(), "worker-pushes.json")
}

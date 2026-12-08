package brain

import (
	"strconv"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

// NotePluginSignInLost tells Chat, once per loss, that a plugin account
// stopped working and what fixes it. id and at identify the loss, so a
// repeated report of the same one adds no second row.
func (s *Service) NotePluginSignInLost(id string, at time.Time, title, body string) {
	threadID, err := s.store.ChatThreadID()
	if err != nil || strings.TrimSpace(threadID) == "" {
		logger.Warn("plugin sign-in lost but there is no Chat thread for the notice", "plugin", id, applog.Err(err))
		return
	}
	host, _ := s.store.HostSession()
	sessionID := firstNonEmpty(host.ID, "plugins")
	if _, err := s.store.AppendTimelineItem(TimelineItem{
		ID:         "plugin-signin-lost:" + id + ":" + strconv.FormatInt(at.UnixNano(), 10),
		ThreadID:   threadID,
		SessionID:  sessionID,
		ExecutorID: host.ExecutorID,
		Role:       "assistant",
		Kind:       timelineKindPluginNotice,
		Status:     "warning",
		Title:      title,
		Body:       body,
		// The row's Sign in renews this account.
		PluginAccountID: id,
	}); err != nil {
		logger.Warn("plugin sign-in lost and the Chat notice failed", "plugin", id, applog.Err(err))
	}
}

// NoteAgentBrowserSignInsLost tells Chat that the agents' browser lost the
// person's sign-ins to sites, so they sign in again once instead of each
// Worker finding a site signed out and asking.
func (s *Service) NoteAgentBrowserSignInsLost(sites []string, at time.Time) {
	if len(sites) == 0 {
		return
	}
	threadID, err := s.store.ChatThreadID()
	if err != nil || strings.TrimSpace(threadID) == "" {
		logger.Warn("agent browser sign-ins lost but there is no Chat thread for the notice", applog.Err(err))
		return
	}
	host, _ := s.store.HostSession()
	if _, err := s.store.AppendTimelineItem(TimelineItem{
		ID:         "browser-signins-lost:" + strconv.FormatInt(at.UnixNano(), 10),
		ThreadID:   threadID,
		SessionID:  firstNonEmpty(host.ID, "browser"),
		ExecutorID: host.ExecutorID,
		Role:       "assistant",
		Kind:       timelineKindBrowserNotice,
		Status:     "warning",
		Title:      "Agents' browser signed out",
		Body:       agentBrowserSignInsLostBody(sites),
	}); err != nil {
		logger.Warn("agent browser sign-ins lost and the Chat notice failed", applog.Err(err))
	}
}

func agentBrowserSignInsLostBody(sites []string) string {
	return "The agents' browser no longer has your sign-in for " + strings.Join(sites, ", ") +
		". To sign in again, open an agent's screen in Screen and sign in there."
}

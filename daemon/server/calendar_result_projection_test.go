package server

import (
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/work"
)

func TestHistoricalBrainThreadUsesOnlyItsCalendarProjection(t *testing.T) {
	service, calendarStore := newBrainCalendarFixture(t, "thread-current", "thread-history")
	result := finishScheduledResult(t, calendarStore, "item-history", "History", "thread-history", "historical result", "")
	srv := &Server{brain: service, calendar: calendarStore}
	conversation := work.CodexConversation{
		Available: true,
		Activity:  &work.ProviderActivity{ID: "current-activity", Status: work.ProviderActivityRunning},
		Events:    []work.CodexConversationEvent{{ID: "current-provider-event", Kind: "assistant_message"}},
	}

	got := srv.brainScopedConversation("brain-thread:thread-history", conversation, time.Now())
	if !got.Available || got.Reason != "" || got.Activity != nil || len(got.Events) != 1 || got.Events[0].ID != result.ID {
		t.Fatalf("historical projection = %#v", got)
	}
}

func TestUnknownBrainThreadIsRejectedBeforeCalendarProjection(t *testing.T) {
	service, calendarStore := newBrainCalendarFixture(t, "thread-current")
	_ = finishScheduledResult(t, calendarStore, "item-unknown", "Unknown", "thread-unknown", "hidden", "")
	srv := &Server{brain: service, calendar: calendarStore}
	conversation := work.CodexConversation{
		Available: true,
		Activity:  &work.ProviderActivity{ID: "provider-activity", Status: work.ProviderActivityRunning},
		Events:    []work.CodexConversationEvent{{ID: "provider-event", Kind: "assistant_message"}},
	}

	got := srv.brainScopedConversation("brain-thread:thread-unknown", conversation, time.Now())
	if got.Available || got.Reason != "brain_thread_unknown" || got.Activity != nil || len(got.Events) != 0 {
		t.Fatalf("unknown thread projection = %#v", got)
	}
}

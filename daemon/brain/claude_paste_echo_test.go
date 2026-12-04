package brain

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

func TestDurableRowsProjectTaskNotificationsAndUnwrapPastes(t *testing.T) {
	at := time.Date(2026, 10, 7, 1, 39, 13, 353000000, time.UTC)
	notification := "<task-notification>\n<task-id>a3e33bf1f19bac0f0</task-id>\n<status>completed</status>\n" +
		"<summary>Agent \"Check name conflicts\" finished</summary>\n<result>**Verdict:** weak.</result>\n</task-notification>"
	items := []TimelineItem{
		{ID: "s:n:user", SessionID: "s", Role: "user", Body: notification, CreatedAt: at, Kind: timelineKindUserMessage},
		{ID: "s:p:user", SessionID: "s", Role: "user", Body: "<pasted_content id=\"4f28\">\nhello <b>\n</pasted_content id=\"4f28\">", CreatedAt: at, Kind: timelineKindUserMessage},
		{ID: "admission", SessionID: "s", Role: "user", Body: notification, CreatedAt: at, Kind: timelineKindUserMessage, BrainAdmission: true, AdmissionSHA256: AdmissionDigest(notification)},
	}
	events := TimelineItemsToConversationEvents(items)
	if len(events) != 3 {
		t.Fatalf("events=%+v", events)
	}
	if events[0].ID != "s:n:user" || events[0].Kind != "status" || events[0].Source != work.TaskNotificationConversationSource ||
		events[0].Title != `Agent "Check name conflicts" finished` || events[0].Body != "**Verdict:** weak." || events[0].Status != "done" {
		t.Fatalf("legacy notification row must project as a card: %+v", events[0])
	}
	if events[1].Kind != timelineKindUserMessage || events[1].Body != "hello <b>" {
		t.Fatalf("legacy paste row must show without envelope: %+v", events[1])
	}
	if events[2].Kind != timelineKindUserMessage || events[2].Body != notification {
		t.Fatalf("the user's own admitted words never become a card: %+v", events[2])
	}
}

// Large Mewla Work Event deliveries to the Brain Host arrive paste-wrapped. The
// display unwrap must not keep the canonical envelope from binding the turn,
// and the transport envelope must stay out of the visible conversation.
func TestPasteWrappedCanonicalWorkEventStillBindsAndStaysHidden(t *testing.T) {
	payload := work.FormatDirectWorkEventInput(work.DirectWorkEventInput{
		EventID: "e49f5d9b3c77c963", WorkID: "9042e98d-cc24-4bec-921b-0630bd09c4f7", WorkRevision: 8,
		HandlingID: "handling", ProviderTurnID: "turn", WorkTitle: "Work", Kind: "session.done",
		Source: "worker", Summary: strings.Repeat("large event 你好 ", 150), NextAction: "review",
	})
	if _, ok := work.ParseCanonicalDirectWorkEventInput(payload); !ok {
		t.Fatal("fixture must be a canonical envelope")
	}
	wrapped := "\n\n<pasted_content id=\"4f28\">\n" + payload + "\n</pasted_content id=\"4f28\">\n"
	at := time.Date(2026, 10, 7, 8, 56, 53, 983000000, time.UTC)
	path := filepath.Join(t.TempDir(), "session.jsonl")
	row, _ := json.Marshal(map[string]any{"type": "user", "sessionId": "session", "uuid": "native-input", "timestamp": at.Format(time.RFC3339Nano), "message": map[string]any{"role": "user", "content": wrapped}})
	if err := os.WriteFile(path, append(row, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	conversation, err := work.LoadHostConversationByIdentity(work.HostTranscriptIdentity{Provider: work.WorkerProviderClaude, SessionID: "session", Path: path})
	if err != nil {
		t.Fatal(err)
	}
	// Same filtering as HostBoundProviderConversation.
	conversation.Events = work.SuppressPrivateHostTurns(conversation.Events)
	conversation.Activity = &work.ProviderActivity{ID: "activity", Status: work.ProviderActivityRunning, StartedAt: at.Format(time.RFC3339Nano)}
	submission := watcher.InputAdmission{SessionID: "host", ProposedTurnID: "turn", Receipt: "turn", PayloadSHA256: AdmissionDigest(payload), AcceptedAt: at.Add(-time.Second)}
	if _, _, matched := boundHostConversationSubmissionResolution(conversation, submission, at.Add(time.Second)); !matched {
		t.Fatal("paste-wrapped canonical work event must still bind its pending admission")
	}
	if visible := work.SanitizeConversationProjection(conversation).Events; len(visible) != 0 {
		t.Fatalf("transport-only work event must not be a visible user row: %+v", visible)
	}
	if providerEventMaterializable(conversation.Events[0]) {
		t.Fatal("transport-only work event must not be materialized into Brain history")
	}
}

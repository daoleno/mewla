package brain

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

// compactionDelivery is 2026-12-30 09:14: two events reached Claude (2.1.358)
// while it compacted, the person's own words after each. Until the compaction
// ended the transcript held only that they were queued; then Claude wrote all
// four in one go, dated when they were sent, as queued_command attachments of
// the turn that the compaction had interrupted. The text is invented, the
// records are that shape.
type compactionDelivery struct {
	t       *testing.T
	store   *Store
	fw      *fakeWatcher
	service *Service
	path    string
	last    string // the newest record's uuid: the next one's parent
	at      time.Time
	items   [2]Work
	claims  [2]WorkReviewAction
	events  [2]WorkEvent
	prompts [2]string
}

const (
	compactionHost    = "host:@compacting"
	compactionSession = "0c0f0a4e-0000-4000-8000-000000000001"
)

func (d *compactionDelivery) append(records ...map[string]any) {
	d.t.Helper()
	file, err := os.OpenFile(d.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		d.t.Fatal(err)
	}
	defer file.Close()
	for _, record := range records {
		record["sessionId"] = compactionSession
		if uuid, ok := record["uuid"].(string); ok {
			if record["subtype"] != "compact_boundary" && d.last != "" {
				record["parentUuid"] = d.last
			}
			d.last = uuid
		}
		raw, err := json.Marshal(record)
		if err != nil {
			d.t.Fatal(err)
		}
		if _, err := file.Write(append(raw, '\n')); err != nil {
			d.t.Fatal(err)
		}
	}
}

func (d *compactionDelivery) stamp(after time.Duration) string {
	return d.at.Add(after).UTC().Format(time.RFC3339Nano)
}

func (d *compactionDelivery) queued(operation, content string, after time.Duration) map[string]any {
	record := map[string]any{"type": "queue-operation", "operation": operation, "timestamp": d.stamp(after), "content": content}
	if operation == "remove" {
		record["reason"] = "absorbed_mid_turn"
	}
	return record
}

func (d *compactionDelivery) absorbed(uuid, prompt string, after time.Duration) map[string]any {
	return map[string]any{
		"type": "attachment", "uuid": uuid, "timestamp": d.stamp(after),
		"attachment": map[string]any{
			"type": "queued_command", "prompt": prompt, "commandMode": "prompt",
			"origin": map[string]any{"kind": "human"}, "timestamp": d.stamp(after), "humanTurn": true,
		},
	}
}

func (d *compactionDelivery) reply(uuid, text string, after time.Duration) map[string]any {
	return map[string]any{
		"type": "assistant", "uuid": uuid, "timestamp": d.stamp(after),
		"message": map[string]any{"role": "assistant", "stop_reason": "end_turn", "content": []map[string]any{{"type": "text", "text": text}}},
	}
}

func (d *compactionDelivery) lane() {
	d.t.Helper()
	if _, err := d.service.reconcileHostLaneLocked(); err != nil {
		d.t.Fatalf("lane pass: %v", err)
	}
	if len(d.fw.sentCalls) != 0 {
		d.t.Fatalf("the transcript did not prove %d of the held events", len(d.fw.sentCalls))
	}
}

// newCompactionDelivery stops where Mewla had given up waiting: both events
// submitted, both ambiguous, the transcript holding only that they are queued.
func newCompactionDelivery(t *testing.T) *compactionDelivery {
	t.Helper()
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".claude", "projects", "-brain", compactionSession+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	d := &compactionDelivery{t: t, store: store, path: path, at: time.Now().UTC().Truncate(time.Millisecond)}
	if err := store.ReplaceHostSessionBinding(compactionHost, "claude", compactionSession, path, filepath.Join(home, ".claude")); err != nil {
		t.Fatal(err)
	}
	d.fw = &fakeWatcher{
		sessions: map[string]*classifier.Worker{compactionHost: {ID: compactionHost, Hidden: true, Command: "claude"}},
		// The Session's own look at a pending submission sees the newest
		// message alone, which is the person's.
		sendErr: &watcher.InputSubmissionError{Result: watcher.InputResult{Outcome: watcher.InputAmbiguous}, Cause: fmt.Errorf("the newest message is another")},
	}
	d.service = newTestService(t, store, d.fw, nil)

	d.append(
		map[string]any{"type": "user", "uuid": "earlier", "timestamp": d.stamp(-10 * time.Minute), "message": map[string]any{"role": "user", "content": "How is the garden?"}},
		d.reply("earlier-reply", "Green.", -9*time.Minute),
		// The turn being compacted: a background task's end opened it.
		map[string]any{
			"type": "user", "uuid": "task-end", "timestamp": d.stamp(-20 * time.Second), "promptSource": "system",
			"origin": map[string]any{"kind": "task-notification"}, "turnOrigin": "task_notification",
			"message": map[string]any{"role": "user", "content": "<task-notification>\n<task-id>b0</task-id>\n<status>completed</status>\n<summary>Watering done</summary>\n</task-notification>"},
		},
	)
	for index, name := range []string{"rain gauge", "greenhouse"} {
		item := createSignalTestWork(t, store, name, "worker:@"+name)
		d.events[index] = appendSignalTestEvent(t, store, item, name)
		claimed, ok, err := store.ClaimNextReviewAction(compactionHost)
		if err != nil || !ok || claimed.WorkID != item.ID {
			t.Fatalf("claim %s ok=%v err=%v", name, ok, err)
		}
		if item, err = store.Work(item.ID); err != nil {
			t.Fatal(err)
		}
		payload, err := marshalDirectWorkEventInput(claimed, item)
		if err != nil {
			t.Fatal(err)
		}
		if _, created, err := store.PrepareInputAdmission(watcher.InputAdmission{
			WorkID: claimed.WorkID, SessionID: compactionHost, ProposedTurnID: claimed.ProviderTurnID,
			Receipt: claimed.ProviderTurnID, ClaimToken: claimed.HandlingID, PayloadSHA256: AdmissionDigest(payload),
			ProcessIdentity: "host-process-identity", PaneGeneration: "host-pane-generation",
			AcceptedAt: claimed.ClaimedAt.UTC(), Mode: watcher.InputAdmissionFresh,
		}); err != nil || !created {
			t.Fatalf("prepare %s created=%v err=%v", name, created, err)
		}
		if err := store.MarkInputAdmissionAmbiguous(compactionHost, claimed.ProviderTurnID, "no correlated provider admission was observed"); err != nil {
			t.Fatal(err)
		}
		d.fw.setReceiptOutcome(claimed.ProviderTurnID, watcher.InputAmbiguous)
		d.items[index], d.claims[index] = item, claimed
		d.prompts[index] = fmt.Sprintf("<pasted_content id=\"64a%d\">\n%s\n</pasted_content id=\"64a%d\">", index, payload, index)
	}
	// Claude queues what it is sent after it is sent: date the queued records
	// from now, however long a loaded machine took over the claims above.
	d.at = time.Now().UTC().Truncate(time.Millisecond)
	d.append(
		d.queued("enqueue", d.prompts[0], time.Second),
		d.queued("enqueue", "Yes, water it.", 2*time.Second),
		d.queued("enqueue", d.prompts[1], 3*time.Second),
		d.queued("enqueue", "Tomorrow is fine.", 4*time.Second),
	)
	if _, err := d.service.reconcileHostLaneLocked(); err != nil {
		t.Fatalf("lane pass: %v", err)
	}
	for _, item := range d.items {
		if reviewLeaseDelivered(t, store, item.ID) {
			t.Fatal("a queued message Claude has not taken counts as delivered")
		}
	}
	// The pass asked the Session about its pending submissions, which this fake
	// counts as sending; the real one never sends a pending submission again.
	d.fw.sentCalls = nil
	return d
}

// compacted writes what Claude wrote when the compaction ended, up to the
// first reply of the turn it goes on with.
func (d *compactionDelivery) compacted() {
	const end = 90 * time.Second
	d.append(
		map[string]any{"type": "system", "subtype": "compact_boundary", "uuid": "boundary", "timestamp": d.stamp(end), "content": "Conversation compacted"},
		map[string]any{"type": "user", "uuid": "summary", "timestamp": d.stamp(end), "isCompactSummary": true, "turnOrigin": "task_notification", "message": map[string]any{"role": "user", "content": "This session is being continued: the garden was watered."}},
		d.queued("remove", d.prompts[0], end),
		d.queued("remove", "Yes, water it.", end),
		d.queued("remove", d.prompts[1], end),
		d.queued("remove", "Tomorrow is fine.", end),
		d.absorbed("event-1", d.prompts[0], time.Second),
		d.absorbed("answer-1", "Yes, water it.", 2*time.Second),
		d.absorbed("event-2", d.prompts[1], 3*time.Second),
		d.absorbed("answer-2", "Tomorrow is fine.", 4*time.Second),
		map[string]any{
			"type": "assistant", "uuid": "goes-on", "timestamp": d.stamp(end + 4*time.Second),
			"message": map[string]any{"role": "assistant", "stop_reason": "tool_use", "content": []map[string]any{{"type": "tool_use", "id": "call-1", "name": "Bash", "input": map[string]any{"command": "date"}}}},
		},
	)
}

// compactedTurn is the turn that took them: Mewla dates it from the summary,
// which carries the origin of the turn it interrupted, so after they were sent.
const compactedTurn = compactionSession + ":activity:summary"

func (d *compactionDelivery) requireDeliveredIn(activityID string) {
	d.t.Helper()
	for index, item := range d.items {
		requireReviewDelivered(d.t, d.store, item.ID)
		turn, found, err := d.store.TurnByID(compactionHost, d.claims[index].ProviderTurnID)
		if err != nil || !found || turn.ActivityID != activityID {
			d.t.Fatalf("event %d is of turn %+v found=%v err=%v, want activity %s", index+1, turn, found, err, activityID)
		}
	}
}

func TestEventsClaudeTookDuringACompactionAreDelivered(t *testing.T) {
	d := newCompactionDelivery(t)
	d.compacted()
	d.lane()
	d.requireDeliveredIn(compactedTurn)

	// Brain is in the one turn that took both: both stay open to its answer.
	d.lane()
	for _, item := range d.items {
		resolveDeliveredReview(t, d.store, item.ID, WorkDispositionContinue)
	}
}

func TestEventsOfOneTurnAreHandledWhenItEnds(t *testing.T) {
	d := newCompactionDelivery(t)
	d.compacted()
	d.lane()
	d.append(d.reply("done", "Both read.", 3*time.Minute))
	if _, _, err := d.store.ApplyTurnFact(d.service.providerTerminalFact(compactionHost, d.claims[1].ProviderTurnID, watcher.ProviderActivityObservation{
		ID: compactedTurn, Status: "completed", StartedAt: d.at.Add(-20 * time.Second), SettledAt: d.at.Add(3 * time.Minute),
	}, "done")); err != nil {
		t.Fatal(err)
	}
	d.lane()
	d.requireHandled()
}

func (d *compactionDelivery) requireHandled() {
	d.t.Helper()
	for _, event := range d.events {
		if handled, found, err := d.service.WorkEventHandled(event.WorkID, event.ID); err != nil || !found || !handled {
			d.t.Fatalf("event of %s handled=%v found=%v err=%v: the next one waits behind it", event.WorkID, handled, found, err)
		}
	}
}

// The two of 12-30 were found hours later: other turns had come, the messages
// were past what Chat keeps, and Brain had written on the Work.
func TestAHeldEventIsFoundLongAfterClaudeTookIt(t *testing.T) {
	d := newCompactionDelivery(t)
	d.compacted()
	d.append(d.reply("done", "Both read.", 3*time.Minute))
	for turn := 0; turn < 300; turn++ {
		after := 4*time.Minute + time.Duration(turn)*time.Second
		d.append(
			map[string]any{"type": "user", "uuid": fmt.Sprintf("later-%d", turn), "timestamp": d.stamp(after), "message": map[string]any{"role": "user", "content": "And now?"}},
			d.reply(fmt.Sprintf("later-reply-%d", turn), "Still green.", after+100*time.Millisecond),
		)
	}
	next := "Ask about the roses."
	for _, item := range d.items {
		if _, err := d.store.UpdateWork(item.ID, WorkUpdate{NextAction: &next}); err != nil {
			t.Fatal(err)
		}
	}
	conversation, err := work.LoadHostConversationByIdentity(work.HostTranscriptIdentity{Provider: work.WorkerProviderClaude, SessionID: compactionSession, Path: d.path})
	if err != nil {
		t.Fatal(err)
	}
	if first, ok := parseBoundHostAdmissionTime(conversation.Events[0].Timestamp); !ok || first.Before(d.at.Add(4*time.Minute)) {
		t.Fatalf("the messages are meant to be past what Chat keeps, which starts %s", first)
	}
	d.lane()
	d.requireDeliveredIn(compactedTurn)
	d.lane()
	d.requireHandled()
}

// A message is of the turn that took it, never of a later one: a provider that
// names its earlier turns (Codex) says which, and one that does not leaves an
// event the person wrote after unproved once it is in another turn.
func TestAnEventIsNeverOfALaterTurn(t *testing.T) {
	at := time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC)
	stamp := func(after time.Duration) string { return at.Add(after).Format(time.RFC3339Nano) }
	const payload = "the event"
	first := work.ProviderActivity{ID: "first", Status: work.ProviderActivityCompleted, StartedAt: stamp(time.Second), SettledAt: stamp(time.Minute)}
	second := work.ProviderActivity{ID: "second", Status: work.ProviderActivityRunning, StartedAt: stamp(2 * time.Minute)}
	conversation := work.CodexConversation{
		Available: true, Source: "provider", SessionID: "session", Path: "/transcript", Activity: &second,
		Events: []work.CodexConversationEvent{
			{ID: "event", Seq: 1, Kind: "user_message", Body: payload, Timestamp: stamp(time.Second)},
			{ID: "words", Seq: 2, Kind: "user_message", Body: "And the roses?", Timestamp: stamp(2 * time.Minute)},
		},
	}
	submission := watcher.InputAdmission{SessionID: "host", ProposedTurnID: "turn", Receipt: "turn", PayloadSHA256: AdmissionDigest(payload), AcceptedAt: at}
	if resolution, _, matched := boundHostConversationSubmissionResolution(conversation, submission, at.Add(time.Hour)); matched {
		t.Fatalf("an event of an earlier turn was given to %q", resolution.ActivityID)
	}
	conversation.ProviderActivities = []work.ProviderActivity{first, second}
	if resolution, _, matched := boundHostConversationSubmissionResolution(conversation, submission, at.Add(time.Hour)); !matched || resolution.ActivityID != "first" {
		t.Fatalf("matched=%v activity=%q, want the turn that took it", matched, resolution.ActivityID)
	}
}

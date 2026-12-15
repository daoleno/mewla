package brain

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/work"
)

func TestDirectWorkEventInputIsDeterministicBoundedAndComplete(t *testing.T) {
	event := WorkReviewAction{
		EventID:               "event-direct-1",
		WorkID:                "work-direct-1",
		Kind:                  "session.done",
		SourceName:            "Worker One",
		Summary:               "Completed the exact requested implementation.",
		PayloadRef:            "session:mewla-worker-worker:@1",
		HandlingID:            "handling-direct-1",
		ProviderTurnID:        "provider-turn-direct-1",
		DeliveryWorkRevision:  7,
		DeliverySequenceFence: 11,
	}
	item := Work{
		ID:         event.WorkID,
		Title:      "Implement direct delivery",
		Objective:  "This full objective must never be delivered.",
		NextAction: "Review the compact result and decide the Work state.",
		ContextRef: "worklog:direct-delivery.md",
	}

	first, err := marshalDirectWorkEventInput(event, item)
	if err != nil {
		t.Fatal(err)
	}
	second, err := marshalDirectWorkEventInput(event, item)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("direct input is not deterministic:\nfirst=%q\nsecond=%q", first, second)
	}
	if len(first) > directWorkEventInputMaxBytes {
		t.Fatalf("direct input bytes=%d, limit=%d", len(first), directWorkEventInputMaxBytes)
	}
	if strings.Contains(first, item.Objective) ||
		strings.Contains(first, "delivery_token") ||
		strings.Contains(first, "mewla brain "+"event") {
		t.Fatalf("direct input leaked forbidden content: %q", first)
	}
	got := decodeDirectWorkEventInput(t, first)
	want := work.DirectWorkEventInput{
		EventID:            "event-direct-1",
		WorkID:             item.ID,
		WorkRevision:       event.DeliveryWorkRevision,
		HandlingID:         event.HandlingID,
		ProviderTurnID:     event.ProviderTurnID,
		EventSequenceFence: event.DeliverySequenceFence,
		WorkTitle:          item.Title,
		Kind:               event.Kind,
		Source:             event.SourceName,
		Summary:            event.Summary,
		NextAction:         item.NextAction,
		ContextRef:         item.ContextRef,
		PayloadRef:         event.PayloadRef,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("direct input = %#v, want %#v", got, want)
	}
}

func decodeDirectWorkEventInput(t *testing.T, payload string) work.DirectWorkEventInput {
	t.Helper()
	input, ok := work.ParseCanonicalDirectWorkEventInput(payload)
	if !ok {
		t.Fatalf("unexpected direct input = %q", payload)
	}
	return input
}

func TestDirectWorkEventInputCompactsDescriptiveFieldsWithoutChangingIdentity(t *testing.T) {
	event := WorkReviewAction{
		EventID: "event-exact-identity", WorkID: "work-exact-identity",
		HandlingID: "handling-exact-identity", ProviderTurnID: "provider-turn-exact-identity",
		DeliveryWorkRevision: 1, Kind: strings.Repeat("kind ", 100),
		SourceName: strings.Repeat("source ", 100), Summary: strings.Repeat("summary ", 200),
		PayloadRef: strings.Repeat("payload/", 200),
	}
	item := Work{
		ID:         event.WorkID,
		Title:      strings.Repeat("title ", 200),
		Objective:  strings.Repeat("secret objective ", 500),
		NextAction: strings.Repeat("next ", 300),
		ContextRef: strings.Repeat("context/", 200),
	}

	payload, err := marshalDirectWorkEventInput(event, item)
	if err != nil {
		t.Fatal(err)
	}
	if len(payload) > directWorkEventInputMaxBytes || !utf8.ValidString(payload) {
		t.Fatalf("direct input bytes=%d valid_utf8=%v", len(payload), utf8.ValidString(payload))
	}
	if !strings.Contains(payload, event.EventID) || !strings.Contains(payload, event.WorkID) {
		t.Fatalf("identity changed in compact input: %q", payload)
	}
	if strings.Contains(payload, item.Objective) {
		t.Fatal("full objective leaked into compact input")
	}
}

// The no-owner list's next action says how to handle each kind of entry; cut
// at the ordinary 360 runes, Brain never read what to do with an unchecked
// result or a Trigger (12-16).
func TestNoOwnerListDeliversItsWholeNextAction(t *testing.T) {
	event := WorkReviewAction{
		EventID: "event-list", WorkID: "no-owner:20261216T000000Z", HandlingID: "handling-list",
		ProviderTurnID: "provider-turn-list", DeliveryWorkRevision: 1, Kind: noOwnerEventKind,
		SourceName: "Work owners", Summary: "1 Work was accepted on less than a bar asks for.",
		DetailsJSON: `{"works":[{"work_id":"w1","why":"unchecked"}]}`,
	}
	item := Work{ID: event.WorkID, Title: "Works with no owner", NextAction: noOwnerNext}
	payload, err := marshalDirectWorkEventInput(event, item)
	if err != nil {
		t.Fatal(err)
	}
	got := decodeDirectWorkEventInput(t, payload)
	if got.NextAction != noOwnerNext {
		t.Fatalf("no-owner next action cut: %q", got.NextAction)
	}
	if !strings.Contains(got.NextAction, "send its Worker to check what is missing") || !strings.Contains(got.NextAction, "trigger_closed") {
		t.Fatalf("unchecked or Trigger handling missing: %q", got.NextAction)
	}
	// An ordinary event keeps its short next action.
	plain, err := marshalDirectWorkEventInput(WorkReviewAction{EventID: "e", WorkID: "w", HandlingID: "h", ProviderTurnID: "p", DeliveryWorkRevision: 1, Kind: "turn_done"}, Work{ID: "w", NextAction: noOwnerNext})
	if err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(decodeDirectWorkEventInput(t, plain).NextAction); n != directWorkEventNextActionRuneLimit {
		t.Fatalf("ordinary next action runes=%d", n)
	}
}

// A no-owner list is a Review with no Worker, so its projected next action is
// the generic one; the event carries the list's own instruction instead, and
// any other event keeps the Work's (12-16).
func TestNoOwnerListDeliversItsOwnInstructionOverTheProjectedOne(t *testing.T) {
	event := WorkReviewAction{EventID: "e", WorkID: "no-owner:x", HandlingID: "h", ProviderTurnID: "p", DeliveryWorkRevision: 1,
		Kind: noOwnerEventKind, DetailsJSON: `{"works":[]}`}
	payload, err := marshalDirectWorkEventInput(event, Work{ID: event.WorkID, NextAction: reviewResultNext})
	if err != nil {
		t.Fatal(err)
	}
	if got := decodeDirectWorkEventInput(t, payload).NextAction; got != noOwnerNext {
		t.Fatalf("no-owner next action = %q", got)
	}
	plain, err := marshalDirectWorkEventInput(WorkReviewAction{EventID: "e", WorkID: "w", HandlingID: "h", ProviderTurnID: "p", DeliveryWorkRevision: 1, Kind: "turn_done"}, Work{ID: "w", NextAction: reviewResultNext})
	if err != nil {
		t.Fatal(err)
	}
	if got := decodeDirectWorkEventInput(t, plain).NextAction; got != reviewResultNext {
		t.Fatalf("result next action cut or replaced: %q", got)
	}
}

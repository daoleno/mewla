package server

import (
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/work"
)

// Replies a head read recovers are older than the rows a phone already
// holds. The Brain thread's next revision carries them (and the rows they
// renumbered) as upserts, deletes nothing, and a phone that applies it holds
// the thread a fresh snapshot gives, in time order. Synthetic rows.
func TestBrainThreadDeltaCarriesRecoveredOlderReplies(t *testing.T) {
	start := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	row := func(id string, second int, kind, body string) brain.TimelineItem {
		role := "assistant"
		if kind == "user_message" {
			role = "user"
		}
		return brain.TimelineItem{ID: id, ThreadID: "brain_1", SessionID: "synthetic-session", Kind: kind, Role: role, Body: body,
			CreatedAt: start.Add(time.Duration(second) * time.Second), Origin: brain.TimelineOriginProvider}
	}
	shown := []brain.TimelineItem{
		row("receipt-1", 5, "user_message", "synthetic question"),
		row("synthetic-session:900", 40, "assistant_message", "synthetic answer 3"),
		row("synthetic-session:950", 50, "assistant_message", "synthetic answer 4"),
	}
	recovered := []brain.TimelineItem{
		row("synthetic-session:100", 10, "assistant_message", "synthetic answer 1"),
		row("synthetic-session:300", 20, "assistant_message", "synthetic answer 2"),
	}
	byTime := func(items []brain.TimelineItem) []brain.TimelineItem {
		out := append([]brain.TimelineItem{}, items...)
		sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
		return out
	}
	before := timelineItemsToConversationEventsForServer(byTime(shown))
	after := timelineItemsToConversationEventsForServer(byTime(append(append([]brain.TimelineItem{}, shown...), recovered...)))
	held := map[string]work.CodexConversationEvent{}
	for _, event := range before {
		held[event.ID] = event
	}
	upserts, deletes := codexConversationDelta(held, after)
	if len(deletes) != 0 {
		t.Fatalf("the delta deletes %v", deletes)
	}
	sent := map[string]bool{}
	for _, event := range upserts {
		sent[event.ID] = true
	}
	for _, item := range recovered {
		if !sent[item.ID] {
			t.Fatalf("recovered row %s not sent; upserts %d", item.ID, len(upserts))
		}
	}
	for _, event := range upserts {
		held[event.ID] = event
	}
	merged := make([]work.CodexConversationEvent, 0, len(held))
	for _, event := range held {
		merged = append(merged, event)
	}
	sort.SliceStable(merged, func(i, j int) bool {
		if merged[i].Timestamp != merged[j].Timestamp {
			return merged[i].Timestamp < merged[j].Timestamp
		}
		return merged[i].Seq < merged[j].Seq
	})
	var got, want []string
	for _, event := range merged {
		got = append(got, event.ID)
	}
	for _, event := range after {
		want = append(want, event.ID)
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("phone holds %v, a snapshot gives %v", got, want)
	}
	// The same revision again changes nothing.
	if again, gone := codexConversationDelta(held, after); len(again) != 0 || len(gone) != 0 {
		t.Fatalf("a repeated revision sends %d and deletes %d", len(again), len(gone))
	}
}

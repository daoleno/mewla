package server

import (
	"fmt"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
)

// A search finds a message older than the 240 rows Brain's chat is sent, and a
// page around it opens there; paging from its ends reaches the rest.
func TestBrainHistorySearchThenPageAroundHit(t *testing.T) {
	f := newBrainWorkFixture(t)
	start := time.Date(2026, 11, 20, 4, 0, 0, 0, time.UTC)
	for i := range 300 {
		role, kind := "assistant", "assistant_message"
		if i%2 == 0 {
			role, kind = "user", "user_message"
		}
		body := fmt.Sprintf("row %d", i)
		if i == 20 {
			body = "直接做成 macOS 原生应用，不需要另起技术栈。"
		}
		if _, err := f.store.AppendTimelineItem(brain.TimelineItem{
			ID: fmt.Sprintf("m-%d", i), ThreadID: "thread", SessionID: "host", Role: role, Kind: kind,
			Body: body, CreatedAt: start.Add(time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
	}

	found := f.request(t, map[string]any{"type": "brain_history_search", "request_id": "s1", "query": "技术栈"})
	hits, _ := found["hits"].([]any)
	if found["type"] != "brain_history_search" || found["total"] != float64(1) || len(hits) != 1 {
		t.Fatalf("search = %#v", found)
	}
	hit := hits[0].(map[string]any)
	if hit["id"] != "m-20" || hit["conversation_id"] != "thread" || hit["who"] != "user" {
		t.Fatalf("hit = %#v", hit)
	}
	segments := hit["segments"].([]any)
	if len(segments) != 3 || segments[1].(map[string]any)["text"] != "技术栈" || segments[1].(map[string]any)["hit"] != true {
		t.Fatalf("segments = %#v", segments)
	}

	page := f.request(t, map[string]any{"type": "brain_history_page", "request_id": "p1", "thread_id": "thread", "id": "m-20", "before": 5, "after": 5})
	events, _ := page["events"].([]any)
	if page["type"] != "brain_history_page" || len(events) != 11 || page["older"] != true || page["newer"] != true {
		t.Fatalf("page = %#v", page)
	}
	if first, mid := events[0].(map[string]any), events[5].(map[string]any); first["id"] != "m-15" || mid["id"] != "m-20" || mid["kind"] != "user_message" {
		t.Fatalf("events[0]=%v events[5]=%v", first["id"], mid["id"])
	}
	oldest := f.request(t, map[string]any{"type": "brain_history_page", "request_id": "p2", "thread_id": "thread", "id": "m-15", "before": 100})
	if events, _ := oldest["events"].([]any); len(events) != 16 || oldest["older"] != false {
		t.Fatalf("oldest page = %d events, older=%v", len(events), oldest["older"])
	}

	missing := f.request(t, map[string]any{"type": "brain_history_page", "request_id": "p3", "thread_id": "thread", "id": "nope"})
	if missing["type"] != "error" || missing["code"] != "brain_history_not_found" {
		t.Fatalf("missing = %#v", missing)
	}
	empty := f.request(t, map[string]any{"type": "brain_history_search", "request_id": "s2", "query": " "})
	if empty["type"] != "error" || empty["code"] != "brain_history_search_failed" {
		t.Fatalf("empty = %#v", empty)
	}
}

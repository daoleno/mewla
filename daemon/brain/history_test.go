package brain

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/memorysearch"
)

// seedThread appends n alternating user/assistant rows to a thread, a minute
// apart from start; row i has id "<thread>-<i>".
func seedThread(t *testing.T, store *Store, thread string, start time.Time, n int, body func(int) string) {
	t.Helper()
	for i := range n {
		role, kind := "assistant", timelineKindAssistantMessage
		if i%2 == 0 {
			role, kind = "user", timelineKindUserMessage
		}
		if _, err := store.AppendTimelineItem(TimelineItem{
			ID: fmt.Sprintf("%s-%d", thread, i), ThreadID: thread, SessionID: "host", Role: role, Kind: kind,
			Body: body(i), CreatedAt: start.Add(time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func pageIDs(page TimelinePage) []string {
	ids := make([]string, len(page.Items))
	for i, item := range page.Items {
		ids[i] = item.ID
	}
	return ids
}

func TestThreadTimelinePageAroundAMessage(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 20, 4, 0, 0, 0, time.UTC)
	seedThread(t, store, "old", start, 300, func(i int) string { return fmt.Sprintf("message %d", i) })
	seedThread(t, store, "now", start.Add(48*time.Hour), 10, func(i int) string { return fmt.Sprintf("now %d", i) })

	// Far beyond the newest 240 a chat is sent.
	page, err := store.ThreadTimelinePage("old", "old-10", 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(pageIDs(page)); got != "[old-7 old-8 old-9 old-10 old-11 old-12]" || !page.Older || !page.Newer || page.ThreadID != "old" {
		t.Fatalf("page = %s older=%v newer=%v", got, page.Older, page.Newer)
	}
	// Paging older from the page's first row reaches the start.
	older, err := store.ThreadTimelinePage("old", "old-7", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(older.Items) != 8 || older.Items[0].ID != "old-0" || older.Older || !older.Newer {
		t.Fatalf("older = %v older=%v newer=%v", pageIDs(older), older.Older, older.Newer)
	}
	// Paging newer from the end of the thread stops there.
	newer, err := store.ThreadTimelinePage("old", "old-297", 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(pageIDs(newer)); got != "[old-297 old-298 old-299]" || newer.Newer || !newer.Older {
		t.Fatalf("newer = %s", got)
	}
	// Sides are bounded.
	wide, err := store.ThreadTimelinePage("old", "old-299", 10_000, 10_000)
	if err != nil {
		t.Fatal(err)
	}
	if len(wide.Items) != maxTimelinePageSide+1 || wide.Items[0].ID != "old-99" {
		t.Fatalf("wide page holds %d rows", len(wide.Items))
	}
	// A message of another thread is not in this one.
	if _, err := store.ThreadTimelinePage("old", "now-1", 5, 5); !errors.Is(err, ErrTimelineRowNotFound) {
		t.Fatalf("other thread's message: %v", err)
	}
	if _, err := store.ThreadTimelinePage("old", "nope", 5, 5); !errors.Is(err, ErrTimelineRowNotFound) {
		t.Fatalf("unknown message: %v", err)
	}
}

func TestFindHistorySearchesEveryThread(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 20, 4, 0, 0, 0, time.UTC)
	seedThread(t, store, "old", start, 4, func(i int) string {
		if i == 1 {
			return "直接做成 macOS 原生应用，不需要另起技术栈。"
		}
		return fmt.Sprintf("old %d", i)
	})
	seedThread(t, store, "now", start.Add(48*time.Hour), 4, func(i int) string {
		if i == 3 {
			return "这是我的错：技术栈应该先问你。"
		}
		return fmt.Sprintf("now %d", i)
	})
	service := NewService(store, nil, nil)
	result, err := service.FindHistory(context.Background(), memorysearch.FindOptions{Query: "技术栈"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 2 || result.Hits[0].ID != "now-3" || result.Hits[0].Conv != "now" || result.Hits[1].ID != "old-1" || result.Hits[1].Conv != "old" {
		t.Fatalf("result = %+v", result)
	}
	// A row appended later is found by the next search.
	seedThread(t, store, "later", start.Add(96*time.Hour), 1, func(int) string { return "技术栈 again" })
	again, err := service.FindHistory(context.Background(), memorysearch.FindOptions{Query: "技术栈", Conv: "later"})
	if err != nil {
		t.Fatal(err)
	}
	if again.Total != 1 || again.Hits[0].ID != "later-0" {
		t.Fatalf("after append = %+v", again)
	}
	// The hit opens in its thread.
	page, err := service.ThreadTimelinePage(result.Hits[1].Conv, result.Hits[1].ID, 1, 1)
	if err != nil || fmt.Sprint(pageIDs(page)) != "[old-0 old-1 old-2]" {
		t.Fatalf("page = %v, %v", pageIDs(page), err)
	}
}

package memorysearch

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// threadRow is a chat row of a Brain thread.
func threadRow(seq int64, thread, id, kind, at, body string, extra map[string]any) ChatRow {
	role := "assistant"
	if kind == "user_message" {
		role = "user"
	}
	fields := map[string]any{"id": id, "thread_id": thread, "role": role, "kind": kind, "body": body, "created_at": at}
	for key, value := range extra {
		fields[key] = value
	}
	raw, _ := json.Marshal(fields)
	return ChatRow{Seq: seq, Body: raw}
}

func findFixture(t *testing.T) *Index {
	t.Helper()
	ix, err := Open(filepath.Join(t.TempDir(), IndexName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ix.Close() })
	src := &memSource{rows: []ChatRow{
		threadRow(1, "t-old", "o1", "user_message", "2026-11-20T04:51:21Z", "mewla 开发一个 mac 版本，有 minimal 模式", nil),
		threadRow(2, "t-old", "o2", "assistant_message", "2026-11-20T04:55:03Z", "NSH 0.6.0 能把同一套 TSX 直接做成 macOS 原生应用，不需要另起技术栈。", nil),
		threadRow(3, "t-now", "n1", "user_message", "2026-12-03T08:15:18Z", "不是？用什么语言你都不和我商量？", map[string]any{"brain_admission": true}),
		threadRow(4, "t-now", "n2", "assistant_message", "2026-12-03T08:15:55Z", "这是我的错：技术栈应该先问你。\n\n**技术栈**\n1. 链下服务语言用 TypeScript。", nil),
		// The provider transcript's copy of what the person typed: one place in the chat, not two.
		threadRow(5, "t-now", "n1-echo", "user_message", "2026-12-03T08:15:19Z", "不是？用什么语言你都不和我商量？", map[string]any{"origin": "transcript"}),
		// What the person typed in Brain's terminal: only the transcript has it.
		threadRow(6, "t-now", "n3", "user_message", "2026-12-03T08:20:00Z", "Astra 那边 502 还在吗", map[string]any{"origin": "transcript"}),
		threadRow(7, "t-now", "n4", "assistant_message", "2026-12-03T08:21:00Z", "每次调 Claude 失败后，会自动改用 GPT-6.2 Astra，而且都成功了。", nil),
		// A compaction summary fed back as a user row: never a hit.
		threadRow(8, "t-now", "n5", "user_message", "2026-12-03T08:22:00Z", "Summary: Astra fallback discussed", map[string]any{"origin": "provider"}),
		threadRow(9, "t-now", "w1", "work_card", "2026-12-03T08:23:00Z", "#379 merged; gpt-6.2-astra research ran", map[string]any{"work_id": "work-379"}),
	}}
	if _, err := ix.Refresh(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	return ix
}

func hitIDs(result FindResult) string {
	ids := make([]string, len(result.Hits))
	for i, hit := range result.Hits {
		ids[i] = hit.ID
	}
	return strings.Join(ids, ",")
}

func marked(hit FindHit) string {
	var out strings.Builder
	for _, segment := range hit.Segments {
		if segment.Hit {
			out.WriteString("[" + segment.Text + "]")
		} else {
			out.WriteString(segment.Text)
		}
	}
	return out.String()
}

func TestFindChineseAcrossThreadsNewestFirst(t *testing.T) {
	ix := findFixture(t)
	result, err := ix.Find(context.Background(), FindOptions{Query: "技术栈"})
	if err != nil {
		t.Fatal(err)
	}
	if got := hitIDs(result); got != "n2,o2" || result.Total != 2 {
		t.Fatalf("hits = %s (total %d), want n2,o2", got, result.Total)
	}
	if result.Hits[0].Conv != "t-now" || result.Hits[1].Conv != "t-old" {
		t.Fatalf("conversations = %s, %s", result.Hits[0].Conv, result.Hits[1].Conv)
	}
	// Every occurrence is marked, newlines fold to spaces.
	if got := marked(result.Hits[0]); got != "这是我的错：[技术栈]应该先问你。 **[技术栈]** 1. 链下服务语言用 TypeScript。" {
		t.Fatalf("segments = %q", got)
	}
}

func TestFindShortChineseTermFallsBackToLike(t *testing.T) {
	ix := findFixture(t)
	// Two runes: shorter than a trigram.
	result, err := ix.Find(context.Background(), FindOptions{Query: "商量"})
	if err != nil {
		t.Fatal(err)
	}
	// The transcript copy of n1 folds into n1.
	if got := hitIDs(result); got != "n1" {
		t.Fatalf("hits = %s, want n1", got)
	}
	if got := marked(result.Hits[0]); got != "不是？用什么语言你都不和我[商量]？" {
		t.Fatalf("segments = %q", got)
	}
}

func TestFindEnglishCaseInsensitiveAllTerms(t *testing.T) {
	ix := findFixture(t)
	result, err := ix.Find(context.Background(), FindOptions{Query: "astra"})
	if err != nil {
		t.Fatal(err)
	}
	// The terminal-typed row stays (no typed copy); the summary never matches.
	if got := hitIDs(result); got != "w1,n4,n3" {
		t.Fatalf("hits = %s, want w1,n4,n3", got)
	}
	if result.Hits[0].Who != WhoWork || result.Hits[0].WorkID != "work-379" {
		t.Fatalf("work hit = %+v", result.Hits[0])
	}
	if got := marked(result.Hits[1]); !strings.Contains(got, "GPT-6.2 [Astra]") {
		t.Fatalf("segments = %q", got)
	}
	both, err := ix.Find(context.Background(), FindOptions{Query: "Astra 502"})
	if err != nil {
		t.Fatal(err)
	}
	if got := hitIDs(both); got != "n3" {
		t.Fatalf("two terms = %s, want n3", got)
	}
}

func TestFindKeepsOneThreadAndOneSide(t *testing.T) {
	ix := findFixture(t)
	result, err := ix.Find(context.Background(), FindOptions{Query: "技术栈", Conv: "t-old"})
	if err != nil {
		t.Fatal(err)
	}
	if got := hitIDs(result); got != "o2" {
		t.Fatalf("thread hits = %s, want o2", got)
	}
	mine, err := ix.Find(context.Background(), FindOptions{Query: "astra", From: "user"})
	if err != nil {
		t.Fatal(err)
	}
	if got := hitIDs(mine); got != "n3" {
		t.Fatalf("from me = %s, want n3", got)
	}
	if _, err := ix.Find(context.Background(), FindOptions{Query: "astra", From: "context"}); err == nil {
		t.Fatal("from context should be refused")
	}
	if _, err := ix.Find(context.Background(), FindOptions{Query: "  "}); err == nil {
		t.Fatal("empty query should be refused")
	}
}

func TestFindLimitKeepsTotal(t *testing.T) {
	ix := findFixture(t)
	result, err := ix.Find(context.Background(), FindOptions{Query: "astra", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := hitIDs(result); got != "w1" || result.Total != 3 {
		t.Fatalf("hits = %s total %d, want w1 of 3", got, result.Total)
	}
}

func TestSegmentsWindowLongText(t *testing.T) {
	body := strings.Repeat("前", 100) + "技术栈" + strings.Repeat("后", 300)
	got := segments(body, []string{"技术栈"})
	if len(got) != 3 || !strings.HasPrefix(got[0].Text, "…") || !got[1].Hit || got[1].Text != "技术栈" || !strings.HasSuffix(got[2].Text, "…") {
		t.Fatalf("segments = %+v", got)
	}
	if n := len([]rune(got[0].Text)) - 1; n != segmentBefore {
		t.Fatalf("before the hit: %d runes, want %d", n, segmentBefore)
	}
	// No match (a typed copy matched elsewhere): the start of the text, unmarked.
	plain := segments("short text", []string{"zzz"})
	if len(plain) != 1 || plain[0].Hit || plain[0].Text != "short text" {
		t.Fatalf("plain = %+v", plain)
	}
}

func TestUseSharesOneIndexPerStateDir(t *testing.T) {
	dir := t.TempDir()
	src := &memSource{rows: []ChatRow{threadRow(1, "t", "a", "assistant_message", "2026-12-03T08:00:00Z", "hello Astra", nil)}}
	for i := range 2 {
		err := Use(context.Background(), dir, src, func(ix *Index) error {
			result, err := ix.Find(context.Background(), FindOptions{Query: "astra"})
			if err == nil && result.Total != 1 {
				t.Fatalf("pass %d: total %d", i, result.Total)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

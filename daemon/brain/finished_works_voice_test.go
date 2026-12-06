package brain

import (
	"testing"
	"time"
)

// The person's voice (the language a finished Work's line is written in) is
// what they typed, never Claude's compaction summary stored beside it.
func TestFinishedWorkVoiceSkipsTheCompactionSummary(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, nil, nil)
	now := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	for _, item := range []TimelineItem{
		{ID: "u1", ThreadID: "t1", SessionID: "s1", Kind: timelineKindUserMessage, Role: "user", Body: "把域名迁过去", CreatedAt: now},
		{ID: "c1", ThreadID: "t1", SessionID: "s1", Kind: timelineKindUserMessage, Role: "user", Body: "This session is being continued from a previous conversation.", CreatedAt: now.Add(time.Minute), Origin: TimelineOriginProvider},
	} {
		if _, err := store.AppendTimelineItem(item); err != nil {
			t.Fatal(err)
		}
	}
	got := svc.finishedWork(Work{ID: "w1", SourceThreadID: "t1"}, now.Add(time.Hour)).Voice
	if len(got) != 1 || got[0] != "把域名迁过去" {
		t.Fatalf("voice = %q", got)
	}
}

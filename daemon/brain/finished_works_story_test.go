package brain

import (
	"strings"
	"testing"
	"time"
)

// Friends finds its cartoons in how a Work went: the waits and the retries.
func TestFinishedWorkTellsHowItWent(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	got := NewService(store, nil, nil).finishedWork(Work{ID: "w1", Shown: &WorkShown{Title: "Lamp", SoFar: []ShownMoment{
		{At: at, Text: "asked whether to start"}, {At: at.Add(14 * time.Minute), Text: "told to start"},
	}}}, at.Add(time.Hour)).Story
	if len(got) != 2 || !strings.HasSuffix(got[0], " asked whether to start") || !strings.HasPrefix(got[1], at.Add(14*time.Minute).Local().Format("01-02 15:04")) {
		t.Fatalf("story = %q", got)
	}
}

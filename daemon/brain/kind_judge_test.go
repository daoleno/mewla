package brain

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTheKindJudgeNamesAWorkOnce(t *testing.T) {
	f := newProgressJudgeFixture(t)
	f.model.answers = []string{fmt.Sprintf(`{"kinds":[{"id":%q,"kind":"fix"},{"id":"not-asked","kind":"build"}]}`, f.workID)}
	named, err := f.service.judgeKinds(context.Background())
	if err != nil || named != 1 {
		t.Fatalf("named %d, %v", named, err)
	}
	if kind := f.work(t).Shown.Kind; kind != "fix" {
		t.Fatalf("kind = %q", kind)
	}
	if len(f.model.prompts) != 1 || !strings.Contains(f.model.prompts[0], f.workID) {
		t.Fatalf("prompts = %q", f.model.prompts)
	}
	// Named: nothing left to ask.
	if named, err := f.service.judgeKinds(context.Background()); err != nil || named != 0 || len(f.model.prompts) != 1 {
		t.Fatalf("asked again: %d %v %d", named, err, len(f.model.prompts))
	}
}

func TestThePersonsKindSticksAndCanBeHandedBack(t *testing.T) {
	f := newProgressJudgeFixture(t)
	if _, err := f.store.SetWorkShown(f.workID, ShownKind, "Research", f.now()); err != nil {
		t.Fatal(err)
	}
	if err := f.store.applyWorkKinds(map[string]string{f.workID: "build"}, nil); err != nil {
		t.Fatal(err)
	}
	if kind := f.work(t).Shown.Kind; kind != "research" {
		t.Fatalf("the judge overwrote the person's kind: %q", kind)
	}
	items, _ := f.store.ListWork()
	if len(worksWithoutKind(items, f.now(), 10)) != 0 {
		t.Fatal("a kind the person set is asked about")
	}
	if _, err := f.store.SetWorkShown(f.workID, ShownKind, "", f.now()); err != nil {
		t.Fatal(err)
	}
	items, _ = f.store.ListWork()
	if kind := f.work(t).Shown.Kind; kind != "" || len(worksWithoutKind(items, f.now(), 10)) != 1 {
		t.Fatalf("handed back: kind %q", kind)
	}
	if _, err := f.store.SetWorkShown(f.workID, ShownKind, "chores", f.now()); !errors.Is(err, ErrShownField) {
		t.Fatalf("an unknown kind: %v", err)
	}
}

func TestOldWorksAreNotAskedAbout(t *testing.T) {
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	items := []Work{
		{ID: "new", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour)},
		{ID: "old", CreatedAt: now.Add(-90 * 24 * time.Hour), UpdatedAt: now.Add(-60 * 24 * time.Hour)},
		{ID: "named", CreatedAt: now, UpdatedAt: now, Shown: &WorkShown{Kind: "ops"}},
		{ID: "newer", CreatedAt: now, UpdatedAt: now},
	}
	got := worksWithoutKind(items, now, 10)
	if len(got) != 2 || got[0].ID != "newer" || got[1].ID != "new" {
		t.Fatalf("got %+v", got)
	}
}

func TestUsageAttributionFollowsLinksMergesAndThePerson(t *testing.T) {
	f := newProgressJudgeFixture(t)
	transcript := filepath.Join(t.TempDir(), "session.jsonl")
	at := f.now()
	if _, err := f.store.RecordWorkTranscript(WorkTranscriptLink{WorkID: f.workID, SessionID: "s1", Executor: "claude", TranscriptPath: transcript, RecordedAt: at}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.SetWorkShown(f.workID, ShownProject, "Kite", at); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.AppendTimelineItem(TimelineItem{ID: "u1", ThreadID: "t", SessionID: "s", Role: "user", Kind: "user_message", Body: "go", CreatedAt: at}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.AppendTimelineItem(TimelineItem{ID: "a1", ThreadID: "t", SessionID: "s", Role: "assistant", Kind: "assistant_message", Body: "ok", CreatedAt: at}); err != nil {
		t.Fatal(err)
	}
	a, err := f.store.UsageAttribution()
	if err != nil {
		t.Fatal(err)
	}
	links := a.Links[transcript]
	if len(links) != 1 || links[0].WorkID != f.workID {
		t.Fatalf("links = %+v", a.Links)
	}
	if info := a.Works[f.workID]; info.Project != "Kite" || info.Title == "" {
		t.Fatalf("work = %+v", info)
	}
	if len(a.Person) != 1 || !a.Person[0].Equal(at) {
		t.Fatalf("person = %v", a.Person)
	}
	if !PersonAnswered("device") || PersonAnswered("brain") || PersonAnswered("timeout") {
		t.Fatal("PersonAnswered")
	}
}

package brain

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type replyCase struct {
	Name       string              `json:"name"`
	Reply      []string            `json:"reply"`
	Headers    []string            `json:"headers"`
	Counts     map[string][]string `json:"counts"`
	Attributed []string            `json:"attributed"`
}

// The cases the chat's headings are held to too (ui/chat/WorkHeaderCases.test.tsx).
func replyCases(t *testing.T) []replyCase {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "client", "core", "timeline", "workHeaderCases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []replyCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) == 0 {
		t.Fatal("no cases")
	}
	return file.Cases
}

func TestARepliesPartsCountForTheirOwnWork(t *testing.T) {
	for _, c := range replyCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			body := strings.Join(c.Reply, "\n")
			headers := []string{}
			for _, part := range cutReply(body).headings {
				headers = append(headers, part.workID)
			}
			if !slices.Equal(headers, c.Headers) {
				t.Fatalf("headings %v, the chat draws %v", headers, c.Headers)
			}
			for id, want := range c.Counts {
				got, about := replyFor(body, map[string]bool{id: true}, slices.Contains(c.Attributed, id), nil)
				expected := strings.TrimSpace(strings.Join(want, "\n"))
				if got != expected || about != (expected != "") {
					t.Errorf("for %s: about=%v\n got:\n%s\nwant:\n%s", id[:8], about, got, expected)
				}
			}
		})
	}
}

// Owner 12-24 13:32: one reply about several Works put two films, an issue and
// a vendor's page on a Work that made none of them. The reply's shape is kept,
// its words are invented.
func TestAWorkTakesOnlyItsPartOfAReplyAboutSeveral(t *testing.T) {
	store, service, clock := waitEndFixture(t)
	files := t.TempDir()
	sheet, crow := filepath.Join(files, "sheet.mp4"), filepath.Join(files, "crow.mp4")
	writeFile(t, sheet, "mp4")
	writeFile(t, crow, "mp4")
	create := func(title string) Work {
		item, err := store.CreateWork(Work{Title: title, Objective: title})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	app, film, sound := create("Phone test build"), create("Films made with code"), create("Sound for films")
	link := func(item Work) string { return "[" + item.Title + "](mewla://brain/work/" + item.ID + ")" }
	body := strings.Join([]string{
		"**Moving the gateway: keep its sign-in on the old box**",
		"",
		"[The vendor says so](https://vendor.example.com/gateway/). Somebody asked for [sound](https://github.com/someone/else/issues/12).",
		"",
		"```mewla-ask work=" + sound.ID,
		"Wait, or try now?",
		"+ Wait",
		"```",
		"",
		link(app),
		"",
		"New builds are on the way.",
		"",
		link(film),
		"",
		"1. " + sheet,
		"2. " + crow,
		"",
		"```mewla-ask work=" + film.ID,
		"Post these?",
		"+ Both",
		"```",
	}, "\n")
	clock.now = clock.now.Add(time.Minute)
	current, _ := store.Work(app.ID)
	if _, err := store.AppendTimelineItem(TimelineItem{ID: "brain-1", ThreadID: current.SourceThreadID, SessionID: "host", Role: "assistant",
		Kind: timelineKindAssistantMessage, Body: body, CreatedAt: clock.now}); err != nil {
		t.Fatal(err)
	}

	said := func(item Work) (string, []string) {
		thread, _, deliverables := service.workThread(item.ID)
		var text []string
		for _, row := range thread {
			if row.Kind == WorkThreadBrain {
				text = append(text, row.Text)
			}
		}
		var names []string
		for _, d := range deliverables {
			names = append(names, d.Name)
		}
		slices.Sort(names)
		return strings.Join(text, "\n"), names
	}
	if text, names := said(app); text != link(app)+"\n\nNew builds are on the way." || len(names) != 0 {
		t.Errorf("the phone build takes its part alone:\n%s\n%v", text, names)
	}
	if text, names := said(film); !strings.HasPrefix(text, link(film)) || strings.Contains(text, "New builds") || strings.Contains(text, "vendor") ||
		!slices.Equal(names, []string{"crow.mp4", "sheet.mp4"}) {
		t.Errorf("the films keep their files:\n%s\n%v", text, names)
	}
	if text, names := said(sound); text != "Wait, or try now?\n- Wait" || len(names) != 0 {
		t.Errorf("an ask tagged for a Work counts for it, nothing around it:\n%s\n%v", text, names)
	}

	// The other readers of "a reply that names this Work".
	replies := brainRepliesAbout(mustTimeline(t, store, current.SourceThreadID), nil, app, app.CreatedAt, clock.now)
	if len(replies) != 1 || replies[0].Body != link(app)+"\n\nNew builds are on the way." {
		t.Errorf("acceptance reads its part alone: %+v", replies)
	}
	closed, _ := store.Work(app.ID)
	if finished := service.finishedWork(closed, clock.now); len(finished.Media) != 0 || strings.Contains(finished.Context, "crow.mp4") ||
		!strings.Contains(finished.Context, "New builds are on the way.") {
		t.Errorf("the finished Work is told its part alone: media=%v\n%s", finished.Media, finished.Context)
	}
}

// Owner 12-24: a page Brain only cites is not what the Work produced. One
// counts when a Worker's report (or a scheduled run's result) names it, or
// Brain hands it over: its address written out, or a link opening a paragraph.
func TestAPageCountsWhenTheWorkHandedItOver(t *testing.T) {
	base := time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)
	resolver := deliverableResolver{}
	got := resolver.resolve([]deliverableMention{
		{itemID: "b1", at: base, fromBrain: true, texts: []string{strings.Join([]string{
			"The vendor [says so](https://vendor.example.com/gateway/), and [somebody asked](https://github.com/someone/else/issues/9) today.",
			"Docs: [limits](<https://vendor.example.com/limits>) and [the report](https://ex.example.com/report).",
			"Posted: https://social.example.com/me/status/1",
			"Download: [get.example.com/app](https://get.example.com/app/), or <https://get.example.com/beta>.",
			"Sign in at `https://login.example.com/a/1` first.",
			"Its [PR](https://github.com/acme/thing/pull/4) is in.",
			"Cited twice: [here](https://both.example.com/x), that is https://both.example.com/x",
			"",
			"**[Thing 1.2](https://github.com/acme/thing/releases/tag/v1.2)** is out.",
			"",
			"- [A claim in a list](https://list.example.com/claim)",
			"",
			"> A draft that says https://draft.example.com/promo",
			"```",
			"curl https://command.example.com/run",
			"```",
			"Running at http://localhost:8080/ and http://127.0.0.1:3000/queue.",
		}, "\n")}},
		{itemID: "e1", at: base, texts: []string{"Released, see [the notes](https://github.com/acme/thing/releases/tag/v1); [the report](https://ex.example.com/report) is up; tested on http://[::1]:9/."}},
		{itemID: "c1", at: base, texts: []string{"Today: [a story](https://news.example.com/story)"}},
	}, nil)
	var pages []string
	for _, d := range got {
		pages = append(pages, d.Key)
	}
	slices.Sort(pages)
	want := []string{
		"https://both.example.com/x",
		"https://ex.example.com/report",
		"https://get.example.com/app/",
		"https://get.example.com/beta",
		"https://github.com/acme/thing/pull/4",
		"https://github.com/acme/thing/releases/tag/v1",
		"https://github.com/acme/thing/releases/tag/v1.2",
		"https://login.example.com/a/1",
		"https://news.example.com/story",
		"https://social.example.com/me/status/1",
	}
	if !slices.Equal(pages, want) {
		t.Errorf("pages:\n%s\nwant:\n%s", strings.Join(pages, "\n"), strings.Join(want, "\n"))
	}
}

func mustTimeline(t *testing.T, store *Store, thread string) []TimelineItem {
	t.Helper()
	rows, err := store.ThreadTimeline(thread, 100)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

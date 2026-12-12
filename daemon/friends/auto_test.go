package friends_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/friends"
)

// fakeModel answers the three asks by their instructions: the decision, the
// privacy check and the picture check.
type fakeModel struct {
	mu        sync.Mutex
	decide    func(system, prompt string) (string, error)
	privacy   func(prompt string) (string, error)
	pictures  func(prompt string, images []string) (string, error)
	decisions []string // every decision prompt (system + input)
	checks    int
	looked    [][]string
}

func (m *fakeModel) ask(_ context.Context, system, prompt, _ string, images []string) (json.RawMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var answer string
	var err error
	switch {
	case strings.HasPrefix(system, "You decide whether one finished"):
		m.decisions = append(m.decisions, system+"\n"+prompt)
		answer, err = m.decide(system, prompt)
	case strings.HasPrefix(system, "You check one post"):
		m.checks++
		if m.privacy == nil {
			answer = `{"clean":true,"reason":"generic"}`
		} else {
			answer, err = m.privacy(prompt)
		}
	case strings.HasPrefix(system, "You check pictures"):
		for _, image := range images {
			if _, statErr := os.Stat(image); statErr != nil {
				return nil, statErr
			}
		}
		m.looked = append(m.looked, images)
		if m.pictures == nil {
			answer = `{"clean":true,"reason":"a drawing"}`
		} else {
			answer, err = m.pictures(prompt, images)
		}
	default:
		return nil, errors.New("unexpected ask")
	}
	if err != nil {
		return nil, err
	}
	return json.RawMessage(answer), nil
}

func (m *fakeModel) decisionCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.decisions)
}

func postAnswer(text string, media ...string) func(string, string) (string, error) {
	return func(string, string) (string, error) {
		encoded, _ := json.Marshal(map[string]any{"post": true, "text": text, "media": append([]string{}, media...), "why": "made a thing"})
		return string(encoded), nil
	}
}

func nothingAnswer(string, string) (string, error) {
	return `{"post":false,"text":"","media":[],"why":"routine"}`, nil
}

type autoFixture struct {
	*fixture
	clock *time.Time
	works []friends.FinishedWork
	model *fakeModel
	auto  *friends.Auto
	told  []friends.AutoEntry
}

func newAutoFixture(t *testing.T, autoPost bool) *autoFixture {
	t.Helper()
	f := &autoFixture{fixture: newFixture(t), model: &fakeModel{decide: nothingAnswer}}
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	f.clock = &now
	f.local.Now = func() time.Time { return *f.clock }
	f.enableOn(t)
	if err := f.client.Do(context.Background(), "PUT", "/me/auto-post", map[string]any{"enabled": autoPost}, nil); err != nil {
		t.Fatal(err)
	}
	f.auto = &friends.Auto{
		Local: f.local, Ask: f.model.ask, Check: f.model.ask,
		Works: func(since time.Time) ([]friends.FinishedWork, error) {
			var out []friends.FinishedWork
			for _, work := range f.works {
				if !work.ClosedAt.Before(since) {
					out = append(out, work)
				}
			}
			return out, nil
		},
		Told: func(entry friends.AutoEntry) { f.told = append(f.told, entry) },
		Now:  func() time.Time { return *f.clock },
	}
	return f
}

func (f *autoFixture) advance(d time.Duration) { *f.clock = f.clock.Add(d) }

func (f *autoFixture) finish(id, title string, media ...string) {
	f.works = append(f.works, friends.FinishedWork{ID: id, Title: title, ClosedAt: *f.clock, Card: "Done: " + title, Media: media})
}

func (f *autoFixture) pass(t *testing.T) {
	t.Helper()
	if err := f.auto.Pass(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (f *autoFixture) log(t *testing.T) []friends.AutoEntry {
	t.Helper()
	entries, err := friends.NewStore(f.local.StateDir).AutoLog()
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

type testPost struct {
	ID    string            `json:"id"`
	Text  string            `json:"text"`
	Via   string            `json:"via"`
	Media []json.RawMessage `json:"media"`
}

func (f *autoFixture) myPosts(t *testing.T) []testPost {
	t.Helper()
	me, err := f.client.Me(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Posts []testPost `json:"posts"`
	}
	if err := f.client.Do(context.Background(), "GET", "/people/"+me.ID+"/posts", nil, &out); err != nil {
		t.Fatal(err)
	}
	return out.Posts
}

func drafts(t *testing.T, f *autoFixture) []friends.Draft {
	t.Helper()
	// The fixture's clock, not the real one: drafts expire after DraftTTL,
	// and the fixture's date (12-04) was more than that ago on 12-11.
	store := friends.NewStore(f.local.StateDir)
	store.Now = func() time.Time { return *f.clock }
	list, err := store.Drafts()
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestAutoConsidersOnlyWorkThatFinishedAfterFriendsWasTurnedOn(t *testing.T) {
	f := newAutoFixture(t, true)
	f.works = append(f.works, friends.FinishedWork{ID: "old", Title: "Before", ClosedAt: f.clock.Add(-time.Hour)})
	f.model.decide = postAnswer("I drew a heron.")
	f.advance(time.Hour)
	f.pass(t)
	if n := f.model.decisionCount(); n != 0 {
		t.Fatalf("%d decisions for Work that finished before Friends was on", n)
	}
}

func TestAutoPostsAFinishedWorkOnceAndTellsTheOwner(t *testing.T) {
	f := newAutoFixture(t, true)
	f.finish("w1", "Heron drawing")
	f.model.decide = postAnswer("I drew a heron standing on one leg.")
	// Not before the Work has stayed done a while: a runtime close may be reopened.
	f.advance(5 * time.Minute)
	f.pass(t)
	if n := f.model.decisionCount(); n != 0 {
		t.Fatalf("decided %d times before the Work settled", n)
	}
	f.advance(10 * time.Minute)
	f.pass(t)
	posts := f.myPosts(t)
	if len(posts) != 1 || posts[0].Text != "I drew a heron standing on one leg." || posts[0].Via != "auto" {
		t.Fatalf("posts = %+v", posts)
	}
	if len(f.told) != 1 || f.told[0].Outcome != friends.AutoPosted || f.told[0].PostID != posts[0].ID {
		t.Fatalf("told = %+v", f.told)
	}
	f.advance(time.Hour)
	f.pass(t)
	if n := f.model.decisionCount(); n != 1 || len(f.myPosts(t)) != 1 {
		t.Fatalf("decided %d times, %d posts", n, len(f.myPosts(t)))
	}
}

func TestAutoNothingIsTheUsualAnswerAndOnlyLogged(t *testing.T) {
	f := newAutoFixture(t, true)
	f.finish("w1", "Bump dependencies")
	f.advance(15 * time.Minute)
	f.pass(t)
	log := f.log(t)
	if len(log) != 1 || log[0].Outcome != friends.AutoNothing || len(f.myPosts(t)) != 0 || len(drafts(t, f)) != 0 || len(f.told) != 0 {
		t.Fatalf("log = %+v, told = %+v", log, f.told)
	}
}

func TestAutoKeepsADraftWhenThePrivacyCheckIsNotClean(t *testing.T) {
	f := newAutoFixture(t, true)
	f.finish("w1", "Logo for a bank")
	f.model.decide = postAnswer("I drew three calm logo ideas for a bank.")
	f.model.privacy = func(string) (string, error) { return `{"clean":false,"reason":"reveals a client"}`, nil }
	f.advance(15 * time.Minute)
	f.pass(t)
	if len(f.myPosts(t)) != 0 {
		t.Fatal("posted what the privacy check held")
	}
	list := drafts(t, f)
	if len(list) != 1 || list[0].Text != "I drew three calm logo ideas for a bank." {
		t.Fatalf("drafts = %+v", list)
	}
	log := f.log(t)
	if len(log) != 1 || log[0].Outcome != friends.AutoDraft || !strings.Contains(log[0].Why, "reveals a client") {
		t.Fatalf("log = %+v", log)
	}
}

func TestAutoKeepsADraftWhenTheCheckCannotAnswer(t *testing.T) {
	f := newAutoFixture(t, true)
	f.finish("w1", "Poem")
	f.model.decide = postAnswer("I wrote a short poem about rain.")
	f.model.privacy = func(string) (string, error) { return "", errors.New("rate limited") }
	f.advance(15 * time.Minute)
	f.pass(t)
	if len(f.myPosts(t)) != 0 || len(drafts(t, f)) != 1 {
		t.Fatalf("posts %d drafts %d", len(f.myPosts(t)), len(drafts(t, f)))
	}
}

func TestAutoDecisionThatFailsDecidesNothingAndIsTriedAgain(t *testing.T) {
	f := newAutoFixture(t, true)
	f.finish("w1", "Poem")
	f.model.decide = func(string, string) (string, error) { return "", errors.New("overloaded") }
	f.advance(15 * time.Minute)
	f.pass(t)
	if len(f.log(t)) != 0 || len(drafts(t, f)) != 0 {
		t.Fatal("a failed decision decided something")
	}
	f.model.decide = postAnswer("I wrote a short poem about rain.")
	f.advance(time.Minute)
	f.pass(t)
	if n := f.model.decisionCount(); n != 1 {
		t.Fatalf("retried at once: %d decisions", n)
	}
	f.advance(10 * time.Minute)
	f.pass(t)
	if len(f.myPosts(t)) != 1 {
		t.Fatal("not posted after the retry")
	}
}

func TestAutoPacesABacklogAndNeverPassesTheCap(t *testing.T) {
	f := newAutoFixture(t, true)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		f.finish(id, "Drawing "+id)
	}
	f.model.decide = func(_ string, prompt string) (string, error) {
		for _, id := range []string{"a", "b", "c", "d", "e"} {
			if strings.Contains(prompt, "title: Drawing "+id+"\n") {
				return postAnswer("I drew picture "+id+".")("", "")
			}
		}
		return "", errors.New("unknown work")
	}
	f.advance(15 * time.Minute)
	f.pass(t)
	if n := len(f.myPosts(t)); n != 1 {
		t.Fatalf("%d posts at once from a backlog", n)
	}
	// Three wait at most: the oldest beyond that are skipped, not posted later.
	skipped := 0
	for _, entry := range f.log(t) {
		if entry.Outcome == friends.AutoSkipped {
			skipped++
		}
	}
	if skipped != 2 {
		t.Fatalf("skipped %d, want 2: %+v", skipped, f.log(t))
	}
	f.advance(time.Hour)
	f.pass(t)
	if n := len(f.myPosts(t)); n != 1 {
		t.Fatalf("%d posts before the spacing passed", n)
	}
	f.advance(2 * time.Hour)
	f.pass(t)
	f.advance(3 * time.Hour)
	f.pass(t)
	if n := len(f.myPosts(t)); n != 3 {
		t.Fatalf("%d posts after two spacings, want 3", n)
	}
	// Today's cap (3) is used up: the next waits, and a day later it is too old.
	f.finish("f", "Drawing f")
	f.model.decide = postAnswer("I drew picture f.")
	f.advance(3 * time.Hour)
	f.pass(t)
	if n := len(f.myPosts(t)); n != 3 {
		t.Fatalf("%d posts, over the daily cap", n)
	}
	f.advance(25 * time.Hour)
	f.pass(t)
	if n := len(f.myPosts(t)); n != 3 {
		t.Fatalf("a day-old waiting post went out: %d posts", n)
	}
	if log := f.log(t); log[len(log)-1].WorkID != "f" || log[len(log)-1].Outcome != friends.AutoSkipped {
		t.Fatalf("the late one was not skipped: %+v", log[len(log)-1])
	}
}

func TestAutoPostOffKeepsDraftsInstead(t *testing.T) {
	f := newAutoFixture(t, false)
	f.finish("w1", "Heron drawing")
	f.model.decide = postAnswer("I drew a heron.")
	f.advance(15 * time.Minute)
	f.pass(t)
	if len(f.myPosts(t)) != 0 || len(drafts(t, f)) != 1 {
		t.Fatalf("posts %d drafts %d", len(f.myPosts(t)), len(drafts(t, f)))
	}
	if log := f.log(t); log[0].Why != "auto-post is off" {
		t.Fatalf("log = %+v", log)
	}
}

func TestAutoAttachesPicturesOnlyWhenAllowedAndChecked(t *testing.T) {
	f := newAutoFixture(t, true)
	picture := writeFile(t, t.TempDir(), "heron.jpg", jpegWithEXIF(t, 30, 20, 1))
	f.model.decide = postAnswer("I drew a heron.", "m1")

	// Not allowed: the post waits as a draft with its picture.
	f.finish("w1", "Heron", picture)
	f.advance(15 * time.Minute)
	f.pass(t)
	if list := drafts(t, f); len(f.myPosts(t)) != 0 || len(list) != 1 || len(list[0].Media) != 1 {
		t.Fatalf("not allowed: posts %d drafts %+v", len(f.myPosts(t)), list)
	}
	if len(f.model.looked) != 0 {
		t.Fatal("looked at pictures that could not be attached anyway")
	}

	// Allowed, but the picture check sees something: a draft again.
	if err := f.client.Do(context.Background(), "PUT", "/me/auto-post", map[string]any{"media": true}, nil); err != nil {
		t.Fatal(err)
	}
	f.model.pictures = func(string, []string) (string, error) {
		return `{"clean":false,"reason":"a terminal with a path"}`, nil
	}
	f.finish("w2", "Heron again", picture)
	f.advance(15 * time.Minute)
	f.pass(t)
	if len(f.myPosts(t)) != 0 || len(drafts(t, f)) != 2 {
		t.Fatal("posted a picture the check held")
	}

	// Allowed and clean: it goes out with the picture, and the check looked
	// at the prepared copy, not the original.
	f.model.pictures = nil
	f.finish("w3", "Heron third", picture)
	f.advance(15 * time.Minute)
	f.pass(t)
	posts := f.myPosts(t)
	if len(posts) != 1 || len(posts[0].Media) != 1 {
		t.Fatalf("posts = %+v", posts)
	}
	last := f.model.looked[len(f.model.looked)-1]
	if len(last) != 1 || last[0] == picture {
		t.Fatalf("picture check looked at %v", last)
	}
}

func allowAutoMedia(t *testing.T, f *autoFixture) {
	t.Helper()
	if err := f.client.Do(context.Background(), "PUT", "/me/auto-post", map[string]any{"media": true}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestAutoPostsAVideoWhenEveryFrameIsClean(t *testing.T) {
	ffmpeg := ffmpegTool(t)
	f := newAutoFixture(t, true)
	allowAutoMedia(t, f)
	video := makeSilentVideo(t, ffmpeg, t.TempDir(), "clip.mp4", "10")
	f.model.decide = postAnswer("I made a short clip.", "m1")
	f.finish("w1", "Clip", video)
	f.advance(15 * time.Minute)
	f.pass(t)
	posts := f.myPosts(t)
	if len(posts) != 1 || len(posts[0].Media) != 1 || !strings.Contains(string(posts[0].Media[0]), `"video"`) {
		t.Fatalf("posts = %+v", posts)
	}
	// The check saw frames of the copy that went out, not the original, and
	// all of them in one look.
	if len(f.model.looked) != 1 || len(f.model.looked[0]) != 4 {
		t.Fatalf("the check looked at %v", f.model.looked)
	}
	for _, image := range f.model.looked[0] {
		if !strings.Contains(filepath.Base(image), "video-frame-") {
			t.Fatalf("looked at %s", image)
		}
	}
}

func TestAutoKeepsAVideoAsADraftWhenOneFrameIsNotClean(t *testing.T) {
	ffmpeg := ffmpegTool(t)
	f := newAutoFixture(t, true)
	allowAutoMedia(t, f)
	video := makeSilentVideo(t, ffmpeg, t.TempDir(), "clip.mp4", "10")
	f.model.decide = postAnswer("I made a short clip.", "m1")
	f.model.pictures = func(_ string, images []string) (string, error) {
		return `{"clean":false,"reason":"a chat window with a name","frames":["` + filepath.Base(images[1]) + `"]}`, nil
	}
	f.finish("w1", "Clip", video)
	f.advance(15 * time.Minute)
	f.pass(t)
	if len(f.myPosts(t)) != 0 {
		t.Fatal("a video with a leaking frame went out")
	}
	list := drafts(t, f)
	if len(list) != 1 || len(list[0].Media) != 1 || list[0].Media[0].Kind != friends.KindVideo {
		t.Fatalf("drafts = %+v", list)
	}
	log := f.log(t)
	if len(log) != 1 || log[0].Outcome != friends.AutoDraft || !strings.Contains(log[0].Why, "frame at 3.3 s") || !strings.Contains(log[0].Why, "a chat window with a name") {
		t.Fatalf("log = %+v", log)
	}
}

func TestAutoKeepsAVideoWithSoundAsADraft(t *testing.T) {
	ffmpeg := ffmpegTool(t)
	f := newAutoFixture(t, true)
	allowAutoMedia(t, f)
	video := makeVideo(t, ffmpeg, t.TempDir(), "talk.mp4", "3")
	f.model.decide = postAnswer("I made a short clip.", "m1")
	f.finish("w1", "Clip", video)
	f.advance(15 * time.Minute)
	f.pass(t)
	if log := f.log(t); len(f.myPosts(t)) != 0 || len(log) != 1 || log[0].Outcome != friends.AutoDraft || !strings.Contains(log[0].Why, "sound") {
		t.Fatalf("log = %+v", log)
	}
}

func TestAutoKeepsAVideoWhenPicturesAreNotAllowed(t *testing.T) {
	ffmpeg := ffmpegTool(t)
	f := newAutoFixture(t, true)
	video := makeSilentVideo(t, ffmpeg, t.TempDir(), "clip.mp4", "3")
	f.model.decide = postAnswer("I made a short clip.", "m1")
	f.finish("w1", "Clip", video)
	f.advance(15 * time.Minute)
	f.pass(t)
	if len(f.myPosts(t)) != 0 || len(f.model.looked) != 0 || len(drafts(t, f)) != 1 {
		t.Fatalf("posts %d looked %v", len(f.myPosts(t)), f.model.looked)
	}
}

func TestAutoFollowsThePromptAndWhatTheOwnerDeleted(t *testing.T) {
	f := newAutoFixture(t, true)
	f.auto.Spacing = time.Minute
	f.model.decide = postAnswer("I drew a heron.")
	f.finish("w1", "Heron")
	f.advance(15 * time.Minute)
	f.pass(t)
	posts := f.myPosts(t)
	if len(posts) != 1 {
		t.Fatal("no post")
	}
	if !strings.Contains(f.model.decisions[0], "Never reveal a project") {
		t.Fatal("the decision did not read the default prompt")
	}
	// The owner deletes it and asks Brain for Chinese posts about drawings.
	if err := f.client.DeletePost(context.Background(), posts[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, found, err := friends.NewStore(f.local.StateDir).NoteDeleted(posts[0].ID); err != nil || !found {
		t.Fatalf("note deleted: %v %v", found, err)
	}
	if err := friends.NewStore(f.local.StateDir).SetPrompt("用中文写，多发画的图。"); err != nil {
		t.Fatal(err)
	}
	f.model.decide = postAnswer("我画了一只鹭。")
	f.finish("w2", "Another heron")
	f.advance(15 * time.Minute)
	f.pass(t)
	last := f.model.decisions[len(f.model.decisions)-1]
	if !strings.Contains(last, "用中文写，多发画的图。") || strings.Contains(last, "Never reveal a project") {
		t.Fatalf("the decision did not read the new prompt: %s", last)
	}
	if !strings.Contains(last, "posts the person deleted") || !strings.Contains(last, "I drew a heron.") {
		t.Fatal("the decision did not see the deleted post")
	}
	log := f.log(t)
	if log[0].DeletedAt == nil {
		t.Fatalf("log = %+v", log)
	}
}

func TestTurningFriendsBackOnDoesNotPostTheBacklog(t *testing.T) {
	f := newAutoFixture(t, true)
	if err := f.local.Disable(); err != nil {
		t.Fatal(err)
	}
	f.model.decide = postAnswer("I drew a heron.")
	f.advance(time.Hour)
	f.finish("w1", "While off")
	f.advance(time.Hour)
	f.pass(t)
	f.enableOn(t)
	f.advance(time.Hour)
	f.pass(t)
	if n := f.model.decisionCount(); n != 0 {
		t.Fatalf("%d decisions for Work that finished while Friends was off", n)
	}
}

func TestANewFriendsAccountStartsWithAutoPostOnAndAnOldOneKeepsItsChoice(t *testing.T) {
	f := newFixture(t)
	f.enableOn(t)
	ctx := context.Background()
	me, err := f.client.Me(ctx)
	if err != nil || !me.AutoPost || me.AutoMedia {
		t.Fatalf("new person = %+v, %v", me, err)
	}
	if err := f.client.Do(ctx, "PUT", "/me/auto-post", map[string]any{"enabled": false}, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.local.Disable(); err != nil {
		t.Fatal(err)
	}
	f.enableOn(t)
	if me, err := f.client.Me(ctx); err != nil || me.AutoPost {
		t.Fatalf("turning on again changed the owner's choice: %+v, %v", me, err)
	}
}

func TestPromptIsSeededKeptAndReset(t *testing.T) {
	stateDir := t.TempDir()
	store := friends.NewStore(stateDir)
	// Friends never set up here: the default, nothing written.
	text, custom, err := store.Prompt()
	if err != nil || custom || text != friends.DefaultPrompt {
		t.Fatalf("prompt = %q %v %v", text, custom, err)
	}
	if _, err := os.Stat(store.PromptPath()); !os.IsNotExist(err) {
		t.Fatal("wrote a prompt while Friends was never set up")
	}
	if err := store.SaveState(friends.State{Handle: "alice"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Prompt(); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(store.PromptPath()); string(raw) != friends.DefaultPrompt {
		t.Fatal("default not seeded")
	}
	if err := store.SetPrompt("Write in German."); err != nil {
		t.Fatal(err)
	}
	if text, custom, _ := store.Prompt(); !custom || text != "Write in German.\n" {
		t.Fatalf("custom = %q %v", text, custom)
	}
	if err := store.SetPrompt(strings.Repeat("x", friends.MaxPromptBytes+1)); !errors.Is(err, friends.ErrPromptTooLong) {
		t.Fatalf("too long = %v", err)
	}
	if err := store.ResetPrompt(); err != nil {
		t.Fatal(err)
	}
	if text, custom, _ := store.Prompt(); custom || text != friends.DefaultPrompt {
		t.Fatal("reset did not restore the default")
	}
}

func TestAnUntouchedOlderDefaultPromptFollowsTheNewDefault(t *testing.T) {
	for _, name := range []string{"prompt-default-0.4.68.md", "prompt-default-0.4.69.md", "prompt-default-0.4.70.md"} {
		old, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		store := friends.NewStore(t.TempDir())
		if err := store.SaveState(friends.State{Handle: "alice"}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(store.PromptPath(), old, 0o600); err != nil {
			t.Fatal(err)
		}
		if text, custom, err := store.Prompt(); err != nil || custom || text != friends.DefaultPrompt {
			t.Fatalf("%s: an untouched old default stayed: custom=%v err=%v", name, custom, err)
		}
		if raw, _ := os.ReadFile(store.PromptPath()); string(raw) != friends.DefaultPrompt {
			t.Fatalf("%s: the old default was not replaced on disk", name)
		}
		// The same text with one word changed is the person's own.
		edited := strings.Replace(string(old), "Nothing is the usual answer.", "Nothing is the usual answer, truly.", 1)
		if err := os.WriteFile(store.PromptPath(), []byte(edited), 0o600); err != nil {
			t.Fatal(err)
		}
		if text, custom, _ := store.Prompt(); !custom || text != edited {
			t.Fatalf("%s: an edited prompt was replaced", name)
		}
	}
}

func TestTheDecisionHearsThePersonsLanguage(t *testing.T) {
	model := &fakeModel{decide: nothingAnswer}
	work := friends.FinishedWork{ID: "w", Title: "Poem", Voice: []string{"帮我写一首诗"}}
	if _, err := friends.Decide(context.Background(), model.ask, friends.DefaultPrompt, work, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := model.decisions[0]; !strings.Contains(got, "帮我写一首诗") || !strings.Contains(got, "with none of their words to go by, write in English") {
		t.Fatalf("decision input = %s", got)
	}
}

func TestAPublicProjectMayBeNamedAndShownAndNothingElseLoosens(t *testing.T) {
	roots := t.TempDir()
	for _, name := range []string{"lumenfield", "quillwright"} {
		if err := os.MkdirAll(filepath.Join(roots, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MEWLA_FRIENDS_PROJECT_ROOTS", roots)
	f := newAutoFixture(t, true)
	if err := f.client.Do(context.Background(), "PUT", "/me/auto-post", map[string]any{"media": true}, nil); err != nil {
		t.Fatal(err)
	}
	picture := writeFile(t, t.TempDir(), "page.jpg", jpegWithEXIF(t, 30, 20, 1))
	f.model.privacy = func(prompt string) (string, error) {
		if strings.Contains(prompt, "lumenfield") && strings.Contains(prompt, "private names on this computer") &&
			strings.Contains(strings.SplitN(prompt, "private names on this computer", 2)[1], "lumenfield") {
			return `{"clean":false,"reason":"it names lumenfield"}`, nil
		}
		return `{"clean":true,"reason":"generic"}`, nil
	}
	f.model.decide = postAnswer("Lumenfield now has a hand-drawn page.", "m1")

	// Not declared: the scrubber stops it, as before.
	f.finish("w1", "Page", picture)
	f.advance(15 * time.Minute)
	f.pass(t)
	if len(f.myPosts(t)) != 0 || len(drafts(t, f)) != 0 {
		t.Fatalf("an undeclared project went out or was kept: posts %d", len(f.myPosts(t)))
	}
	if log := f.log(t); len(log) != 1 || log[0].Outcome != friends.PlanRefused || !strings.Contains(log[0].Why, "lumenfield") {
		t.Fatalf("log = %+v", log)
	}

	// Declared: it goes out with its picture, and the models were told so
	// and are not given the name as a private one.
	if _, err := f.local.AddPublic("Lumenfield"); err != nil {
		t.Fatal(err)
	}
	f.finish("w2", "Page again", picture)
	f.advance(15 * time.Minute)
	f.pass(t)
	posts := f.myPosts(t)
	if len(posts) != 1 || len(posts[0].Media) != 1 {
		t.Fatalf("a declared project did not go out: posts %+v log %+v", posts, f.log(t))
	}
	decision := f.model.decisions[len(f.model.decisions)-1]
	if !strings.Contains(decision, "public projects") || !strings.Contains(decision, "Lumenfield") {
		t.Fatalf("the decision was not told the project is public:\n%s", decision)
	}
	for _, name := range f.local.PrivateNames("") {
		if strings.EqualFold(name, "lumenfield") || strings.EqualFold(name, "mewla") {
			t.Fatalf("private names still list %q", name)
		}
	}
	found := false
	for _, name := range f.local.PrivateNames("") {
		found = found || strings.EqualFold(name, "quillwright")
	}
	if !found {
		t.Fatal("another project is no longer private")
	}

	// Another project is still stopped, and so is a declared one next to a host.
	f.model.decide = postAnswer("Quillwright now has a hand-drawn page.")
	f.finish("w3", "Other", picture)
	f.advance(15 * time.Minute)
	f.pass(t)
	f.model.decide = postAnswer("Lumenfield now runs on 192.0.2.7.")
	f.finish("w4", "Host", picture)
	f.advance(15 * time.Minute)
	f.pass(t)
	if len(f.myPosts(t)) != 1 {
		t.Fatalf("something else went out: %d posts", len(f.myPosts(t)))
	}
}

func TestPublicProjectsStayOutOfWhatTheWorkTouched(t *testing.T) {
	model := &fakeModel{decide: postAnswer("Lumenfield got a page.")}
	considerer := &friends.Considerer{Ask: model.ask, Public: []string{"Lumenfield"}}
	work := friends.FinishedWork{ID: "w", Title: "Page", Names: []string{"lumenfield", "Quillwright", "Mewla"}}
	if _, err := considerer.Consider(context.Background(), friends.DefaultPrompt, work, nil, nil); err != nil {
		t.Fatal(err)
	}
	got := model.decisions[0]
	if !strings.Contains(got, "names this Work touched: Quillwright\n") {
		t.Fatalf("names the privacy check holds a post to:\n%s", got)
	}
}

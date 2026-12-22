package friends_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/friends"
)

type autoFixture struct {
	*fixture
	clock *time.Time
	works []friends.FinishedWork
	model *studioModel
	auto  *friends.Auto
	told  []friends.AutoEntry
}

// newAutoFixture is the creator at work against a real Friends service, at
// 23:00 on a night of its quiet hours (22:00 to 06:00 UTC here).
func newAutoFixture(t *testing.T, autoPost bool) *autoFixture {
	t.Helper()
	f := &autoFixture{fixture: newFixture(t), model: &studioModel{}}
	now := time.Date(2026, 12, 4, 23, 0, 0, 0, time.UTC)
	f.clock = &now
	f.local.Now = func() time.Time { return *f.clock }
	f.enableOn(t)
	if err := f.client.Do(context.Background(), "PUT", "/me/auto-post", map[string]any{"enabled": autoPost}, nil); err != nil {
		t.Fatal(err)
	}
	f.auto = &friends.Auto{
		Local: f.local, Ask: f.model.ask, Scout: f.model.ask, Make: f.model.ask, Critic: f.model.ask, Check: f.model.ask,
		Quiet: func(now time.Time) bool { hour := now.UTC().Hour(); return hour >= 22 || hour < 6 },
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

// onePiece makes the maker answer with one piece and the critic rate it.
func (f *autoFixture) onePiece(text string) {
	f.model.mu.Lock()
	defer f.model.mu.Unlock()
	f.model.pieces = func(string) string {
		encoded, _ := json.Marshal(map[string]any{"pieces": []map[string]any{{"idea": 1, "format": "text", "series": "", "text": text}}})
		return string(encoded)
	}
	f.model.critic = func(string, []string) string {
		return `{"pieces":[{"piece":1,"stop":9,"good":8,"repeats":false,"critique":"good"}]}`
	}
}

func TestAutoPacesPiecesAndNeverPassesTheCap(t *testing.T) {
	f := newAutoFixture(t, true)
	f.auto.Every = time.Hour // a sitting every hour of the night, to fill the queue
	f.auto.Spacing = 3 * time.Hour
	topics := []string{"lighthouses moved inland", "a canal that climbs hills", "rivers that swap banks", "a street with no houses", "an island at low tide", "a border through a kitchen", "a lake with two names"}
	for hour := 0; hour < 7; hour++ {
		f.onePiece(fmt.Sprintf("Piece %d: %s, told plainly.", hour, topics[hour]))
		f.pass(t)
		f.advance(time.Hour)
	}
	// 23:00 posted at once; a piece waits while one waits, so sittings stop;
	// the next goes out three hours later.
	posts := f.myPosts(t)
	if len(posts) > 3 {
		t.Fatalf("%d posts in one night, over the cap", len(posts))
	}
	var at []time.Time
	for _, entry := range f.log(t) {
		if entry.Outcome == friends.AutoPosted {
			at = append(at, entry.At)
		}
	}
	for i := 1; i < len(at); i++ {
		if at[i].Sub(at[i-1]) < 3*time.Hour {
			t.Fatalf("posts %s apart", at[i].Sub(at[i-1]))
		}
	}
	if len(at) < 2 {
		t.Fatalf("the waiting piece never went out: %+v", f.log(t))
	}
	if n := f.model.count(&f.model.ideaAsks); n >= 7 {
		t.Fatalf("sat %d times while pieces waited", n)
	}
}

func TestAWaitingPieceTooOldIsSkippedNotPosted(t *testing.T) {
	f := newAutoFixture(t, true)
	f.auto.Every = time.Hour
	f.onePiece("The first piece, about lighthouses that were moved inland.")
	f.pass(t) // posted at 23:00
	f.advance(time.Hour)
	f.onePiece("The second piece, about a canal that runs uphill by a trick of locks.")
	f.pass(t) // made at 00:00; waits for the spacing
	// Friends' service is gone for more than a day: then it is too old.
	f.local.NewClient = func() (*friends.Client, error) { return nil, errors.New("offline") }
	f.advance(25 * time.Hour)
	_ = f.auto.Pass(context.Background())
	f.local.NewClient = func() (*friends.Client, error) { return f.client, nil }
	f.model.critic = func(string, []string) string { return `{"pieces":[]}` }
	f.advance(time.Hour)
	f.pass(t)
	for _, post := range f.myPosts(t) {
		if strings.Contains(post.Text, "canal") {
			t.Fatal("a day-old waiting piece went out")
		}
	}
	skipped := false
	for _, entry := range f.log(t) {
		skipped = skipped || (entry.Outcome == friends.AutoSkipped && strings.Contains(entry.Text, "canal"))
	}
	if !skipped {
		t.Fatalf("log = %+v", f.log(t))
	}
}

func TestPiecesWaitingWhenAutoPostIsTurnedOffBecomeDrafts(t *testing.T) {
	f := newAutoFixture(t, true)
	f.auto.Every = time.Hour
	f.onePiece("The first piece, about lighthouses that were moved inland.")
	f.pass(t)
	f.advance(time.Hour)
	f.onePiece("The second piece, about a canal that runs uphill by a trick of locks.")
	f.pass(t) // waits for the spacing
	if err := f.client.Do(context.Background(), "PUT", "/me/auto-post", map[string]any{"enabled": false}, nil); err != nil {
		t.Fatal(err)
	}
	f.advance(10 * time.Minute)
	f.pass(t)
	list := drafts(t, f)
	if len(f.myPosts(t)) != 1 || len(list) != 1 || !strings.Contains(list[0].Text, "canal") || list[0].Source != "Made on its own: text" {
		t.Fatalf("posts %d drafts %+v", len(f.myPosts(t)), list)
	}
}

func TestTheStudioFollowsThePromptAndWhatTheOwnerDeleted(t *testing.T) {
	f := newAutoFixture(t, true)
	f.onePiece("Herons stand still so long that fish forget them. Waited with one for an hour; the fish never learned.")
	f.pass(t)
	posts := f.myPosts(t)
	if len(posts) != 1 {
		t.Fatal("no post")
	}
	if !strings.Contains(f.model.ideaPrompts[0], "Never reveal a project") {
		t.Fatal("the ideas did not read the default prompt")
	}
	// The owner deletes it and asks Brain for Chinese drawings.
	if err := f.client.DeletePost(context.Background(), posts[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, found, err := friends.NewStore(f.local.StateDir).NoteDeleted(posts[0].ID); err != nil || !found {
		t.Fatalf("note deleted: %v %v", found, err)
	}
	if err := friends.NewStore(f.local.StateDir).SetPrompt("用中文写，多发画的图。"); err != nil {
		t.Fatal(err)
	}
	f.advance(25 * time.Hour)
	f.onePiece("我画了一只鹭，它站着不动，鱼都忘了它。")
	f.pass(t)
	last := f.model.ideaPrompts[len(f.model.ideaPrompts)-1]
	if !strings.Contains(last, "用中文写，多发画的图。") || strings.Contains(last, "Never reveal a project") {
		t.Fatalf("the ideas did not read the new prompt:\n%s", last)
	}
	if !strings.Contains(last, "the person deleted it") || !strings.Contains(last, "Herons stand still") {
		t.Fatalf("the ideas did not see the deleted post:\n%s", last)
	}
	if !strings.Contains(f.model.makePrompts[len(f.model.makePrompts)-1], "用中文写") {
		t.Fatal("the maker did not read the new prompt")
	}
}

func TestTurningFriendsBackOnDoesNotPostWhatWaited(t *testing.T) {
	f := newAutoFixture(t, true)
	f.auto.Every = time.Hour
	f.onePiece("The first piece, about lighthouses that were moved inland.")
	f.pass(t)
	f.advance(time.Hour)
	f.onePiece("The second piece, about a canal that runs uphill by a trick of locks.")
	f.pass(t) // waits
	if err := f.local.Disable(); err != nil {
		t.Fatal(err)
	}
	f.advance(time.Hour)
	f.pass(t)
	f.enableOn(t)
	f.model.critic = func(string, []string) string { return `{"pieces":[]}` }
	f.advance(4 * time.Hour)
	f.pass(t)
	for _, post := range f.myPosts(t) {
		if strings.Contains(post.Text, "canal") {
			t.Fatal("what waited while Friends was off went out")
		}
	}
}

func TestFriendsOffMakesNothing(t *testing.T) {
	f := newAutoFixture(t, true)
	if err := f.local.Disable(); err != nil {
		t.Fatal(err)
	}
	f.pass(t)
	if n := f.model.count(&f.model.ideaAsks); n != 0 {
		t.Fatalf("sat %d times while Friends was off", n)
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
	for _, name := range []string{"prompt-default-0.4.68.md", "prompt-default-0.4.69.md", "prompt-default-0.4.70.md", "prompt-default-0.4.91.md"} {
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

func TestTheStudioHearsThePersonsLanguageAndTheMakerOnlyItsName(t *testing.T) {
	f := newAutoFixture(t, true)
	f.works = append(f.works, friends.FinishedWork{ID: "w", Title: "Poem", ClosedAt: f.clock.Add(-time.Hour), Voice: []string{"帮我写一首诗"}})
	f.model.ideas = func(string) string {
		return `{"language":"Chinese","ideas":[{"format":"text","series":"","idea":"A poem about tide tables","why":"calm"}]}`
	}
	f.pass(t)
	if !strings.Contains(f.model.ideaPrompts[0], "帮我写一首诗") {
		t.Fatalf("the ideas did not hear the person:\n%s", f.model.ideaPrompts[0])
	}
	// The maker, whose scenes leave this computer, is told the language, never
	// shown what the person wrote.
	if make := f.model.makePrompts[0]; strings.Contains(make, "帮我写一首诗") || !strings.Contains(make, "language: Chinese") {
		t.Fatalf("make prompt:\n%s", make)
	}
	*f.clock = time.Date(2026, 12, 5, 23, 30, 0, 0, time.UTC) // a scout's night
	f.pass(t)
	if strings.Contains(f.model.scoutPrompts[0], "帮我写一首诗") {
		t.Fatal("the scout saw the person's words")
	}
}

func TestAPublicProjectMayBeNamedAndNothingElseLoosens(t *testing.T) {
	roots := t.TempDir()
	for _, name := range []string{"lumenfield", "quillwright"} {
		if err := os.MkdirAll(filepath.Join(roots, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MEWLA_FRIENDS_PROJECT_ROOTS", roots)
	f := newAutoFixture(t, true)
	f.auto.Every = time.Hour
	f.auto.Spacing = time.Minute
	var privacy []string
	f.model.privacy = func(prompt string) string {
		privacy = append(privacy, prompt)
		return `{"clean":true,"reason":"generic"}`
	}

	// Not declared: the scrubber stops it.
	f.onePiece("Lumenfield now has a hand-drawn page.")
	f.pass(t)
	if len(f.myPosts(t)) != 0 || len(drafts(t, f)) != 0 {
		t.Fatalf("an undeclared project went out or was kept: posts %d", len(f.myPosts(t)))
	}
	if log := f.log(t); len(log) != 1 || log[0].Outcome != friends.AutoRefused || !strings.Contains(log[0].Why, "lumenfield") {
		t.Fatalf("log = %+v", log)
	}

	// Declared: it goes out, the studio was told so, and the checks do not
	// hold the name as a private one.
	if _, err := f.local.AddPublic("Lumenfield"); err != nil {
		t.Fatal(err)
	}
	f.advance(time.Hour)
	f.pass(t)
	if posts := f.myPosts(t); len(posts) != 1 {
		t.Fatalf("a declared project did not go out: %+v %+v", posts, f.log(t))
	}
	if last := f.model.ideaPrompts[len(f.model.ideaPrompts)-1]; !strings.Contains(last, "public projects") || !strings.Contains(last, "Lumenfield") {
		t.Fatalf("the ideas were not told the project is public:\n%s", last)
	}
	private := strings.SplitN(privacy[len(privacy)-1], "private names on this computer", 2)
	if len(private) != 2 || strings.Contains(strings.ToLower(private[1]), "lumenfield") || !strings.Contains(strings.ToLower(private[1]), "quillwright") {
		t.Fatalf("private names in the check:\n%s", privacy[len(privacy)-1])
	}

	// Another project is still stopped, and so is a declared one next to a host.
	f.advance(time.Hour)
	f.onePiece("Quillwright now has a hand-drawn page.")
	f.pass(t)
	f.advance(time.Hour)
	f.onePiece("Lumenfield now runs on 192.0.2.7.")
	f.pass(t)
	if len(f.myPosts(t)) != 1 {
		t.Fatalf("something else went out: %d posts", len(f.myPosts(t)))
	}
}

func TestPublicProjectsStayOutOfWhatTheStudioHoldsPrivate(t *testing.T) {
	f := newAutoFixture(t, true)
	if _, err := f.local.AddPublic("Lumenfield"); err != nil {
		t.Fatal(err)
	}
	f.works = append(f.works, friends.FinishedWork{ID: "w", Title: "Page", ClosedAt: f.clock.Add(-time.Hour), Names: []string{"lumenfield", "Quillwright", "Mewla"}})
	var seen string
	f.model.privacy = func(prompt string) string { seen = prompt; return `{"clean":true,"reason":"generic"}` }
	f.pass(t)
	if !strings.Contains(seen, "names this Work touched: Quillwright\n") {
		t.Fatalf("names the privacy check holds a post to:\n%s", seen)
	}
}

func TestASittingCutShortByARestartRunsAgainThatNight(t *testing.T) {
	f, model := newCreatorFixture(t, true)
	stopping := func() error {
		ctx, stop := context.WithCancel(context.Background())
		f.auto.Critic = func(context.Context, string, string, string, []string) (json.RawMessage, error) {
			stop() // the daemon stops while the critic thinks
			return nil, ctx.Err()
		}
		return f.auto.Pass(ctx)
	}
	_ = stopping()
	if posts := f.myPosts(t); len(posts) != 0 || model.count(&model.ideaAsks) != 1 {
		t.Fatalf("posts = %+v, ideas = %d", posts, model.ideaAsks)
	}
	if log := f.log(t); len(log) != 1 || log[0].Outcome != friends.AutoFailed || !strings.Contains(log[0].Why, "context canceled; the daemon stopped, so it sits again") {
		t.Fatalf("log = %+v", log)
	}
	// Back up later that night: it sits again and posts.
	f.auto.Critic = model.ask
	f.advance(30 * time.Minute)
	f.pass(t)
	if posts := f.myPosts(t); len(posts) != 1 || model.count(&model.ideaAsks) != 2 {
		t.Fatalf("after the restart: posts = %+v, ideas = %d", posts, model.ideaAsks)
	}
	// A daemon that keeps stopping costs at most two extra sittings a night.
	f.advance(25 * time.Hour)
	for i := 0; i < 3; i++ {
		_ = stopping()
		f.advance(30 * time.Minute)
	}
	f.auto.Critic = model.ask
	f.pass(t)
	if got := model.count(&model.ideaAsks); got != 5 {
		t.Fatalf("idea asks = %d, want 5 (2 + 3 interrupted, none after)", got)
	}
}

package friends_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/friends"
	"github.com/daoleno/mewla/daemon/friendsvc"
)

type oneAccount struct {
	key     string
	account friendsvc.Account
}

func (o oneAccount) AccountForKey(_ context.Context, key string) (friendsvc.Account, bool, error) {
	return o.account, key == o.key, nil
}

type fixture struct {
	media  *friendsvc.DirMediaStore
	local  *friends.Local
	client *friends.Client
	other  *friends.Client // a second person, to look at the feed from outside
	// uploads counts media uploads, and onUpload runs during each.
	uploads  int
	onUpload func()
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	store, err := friendsvc.OpenStore(filepath.Join(t.TempDir(), "friends.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	stateDir := t.TempDir()
	manager, err := auth.NewManager(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	mediaStore := &friendsvc.DirMediaStore{Dir: filepath.Join(t.TempDir(), "media")}
	service, err := friendsvc.New(friendsvc.Config{
		Store: store, Media: mediaStore, TempDir: t.TempDir(),
		Accounts: oneAccount{key: manager.PublicKeyHex(), account: friendsvc.Account{
			ID: "acct-1", Login: "alice", CreatedAt: time.Now().Add(-400 * 24 * time.Hour)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{media: mediaStore}
	handler := service.Handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && strings.HasSuffix(r.URL.Path, "/media") {
			if f.uploads++; f.onUpload != nil {
				f.onUpload()
			}
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	mediaStore.PublicURL = server.URL + friends.MountPrefix
	client := &friends.Client{BaseURL: server.URL + friends.MountPrefix, Auth: manager}
	local := &friends.Local{StateDir: stateDir, Auth: manager, NewClient: func() (*friends.Client, error) { return client, nil }}
	f.local, f.client = local, client
	return f
}

func TestEnableSubmitPostTurnOffOnAndDelete(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	t.Setenv("HOME", t.TempDir())

	if _, err := f.local.Submit(ctx, "Fixed a flaky test.", ""); !errors.Is(err, friends.ErrNotLinked) {
		t.Fatalf("submit while off = %v", err)
	}
	me, err := f.local.Enable(ctx, "Mochi", "cat", "UTC")
	if err != nil || me.Handle != "alice" {
		t.Fatalf("enable = %+v, %v", me, err)
	}
	if state, ok := f.local.Enabled(); !ok || state.Handle != "alice" {
		t.Fatalf("state = %+v %v", state, ok)
	}

	// Auto-post is off: the text is kept, not sent.
	outcome, err := f.local.Submit(ctx, "Fixed a flaky test by waiting for the right event.", "Work: flaky test")
	if err != nil || outcome.DraftID == "" {
		t.Fatalf("outcome = %+v, %v", outcome, err)
	}
	// The scrub refuses what the server would not take either.
	if _, err := f.local.Submit(ctx, "mail me at someone@example.com", ""); err == nil {
		t.Fatal("scrub accepted an email")
	} else {
		var refused *friends.RefusedError
		if !errors.As(err, &refused) {
			t.Fatalf("error = %v", err)
		}
	}

	// The owner edits the draft; the edit is scrubbed again, then posts.
	if _, err := f.local.PostDraft(ctx, outcome.DraftID, "now reach me at someone@example.com", nil); err == nil {
		t.Fatal("edited draft skipped the scrub")
	}
	post, err := f.local.PostDraft(ctx, outcome.DraftID, "Fixed a flaky test by waiting for the event, not a timer.", nil)
	if err != nil || !strings.Contains(post.Text, "not a timer") {
		t.Fatalf("post = %+v, %v", post, err)
	}
	if err := f.local.Discard(outcome.DraftID); !errors.Is(err, friends.ErrNoDraft) {
		t.Fatalf("draft still there: %v", err)
	}

	// With auto-post on, what the agent submits is still only a draft: posting
	// without the owner is the daemon's own path, with its privacy check.
	if err := f.client.Do(ctx, "PUT", "/me/auto-post", map[string]any{"enabled": true}, nil); err != nil {
		t.Fatal(err)
	}
	capped, err := f.local.Submit(ctx, "Auto posts need a daily cap.", "")
	if err != nil || capped.DraftID == "" {
		t.Fatalf("submit with auto-post on = %+v, %v", capped, err)
	}
	if me, err := f.client.Me(ctx); err != nil || me.AutoToday != 0 {
		t.Fatalf("submit posted by itself: %+v, %v", me, err)
	}

	// Turning off only stops Friends here: the person, the capped draft and
	// the account stay, and nothing acts until it is turned back on.
	if err := f.local.Disable(); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.local.Enabled(); ok {
		t.Fatal("still on locally")
	}
	if state, ok := f.local.Account(); !ok || state.Handle != "alice" || !state.Off {
		t.Fatalf("account after off = %+v %v", state, ok)
	}
	if _, err := f.client.Me(ctx); err != nil {
		t.Fatalf("server lost the person on off: %v", err)
	}
	if _, err := f.local.Submit(ctx, "after off", ""); !errors.Is(err, friends.ErrNotLinked) {
		t.Fatalf("submit after off = %v", err)
	}
	if err := f.local.Discard(capped.DraftID); !errors.Is(err, friends.ErrNotLinked) {
		t.Fatalf("discard while off = %v", err)
	}
	if _, err := f.local.PostDraft(ctx, capped.DraftID, "", nil); !errors.Is(err, friends.ErrNotLinked) {
		t.Fatalf("post draft while off = %v", err)
	}
	if err := f.local.Disable(); err != nil {
		t.Fatalf("off twice: %v", err)
	}

	// On again resumes the same person and draft with no new sign-in, and
	// what happened meanwhile is not news.
	state, _ := f.local.Account()
	state.NotifySeq = 7
	if err := friends.NewStore(f.local.StateDir).SaveState(state); err != nil {
		t.Fatal(err)
	}
	if _, err := f.local.Enable(ctx, "Mochi", "cat", "UTC"); err != nil {
		t.Fatal(err)
	}
	resumed, ok := f.local.Enabled()
	if !ok || resumed.Handle != "alice" || resumed.Off || resumed.NotifySeq != 0 {
		t.Fatalf("resumed = %+v %v", resumed, ok)
	}
	if err := f.local.Discard(capped.DraftID); err != nil {
		t.Fatalf("draft lost across off: %v", err)
	}

	// Deleting the account is separate: the person goes from the server and
	// everything here, which leaves Friends off.
	if err := f.local.DeleteAccount(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.local.Account(); ok {
		t.Fatal("account kept after delete")
	}
	if _, ok := f.local.Enabled(); ok {
		t.Fatal("still on after delete")
	}
	if _, err := f.client.Me(ctx); err == nil {
		t.Fatal("server still has the person")
	}
	if _, err := f.local.Submit(ctx, "after delete", ""); !errors.Is(err, friends.ErrNotLinked) {
		t.Fatalf("submit after delete = %v", err)
	}
}

func TestDeleteAccountKeepsLocalStateWhenTheServerCannotBeReached(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	t.Setenv("HOME", t.TempDir())
	if _, err := f.local.Enable(ctx, "Mochi", "cat", "UTC"); err != nil {
		t.Fatal(err)
	}
	f.local.NewClient = func() (*friends.Client, error) { return nil, friends.ErrSignedOut }
	if err := f.local.DeleteAccount(ctx); !errors.Is(err, friends.ErrSignedOut) {
		t.Fatalf("delete signed out = %v", err)
	}
	if _, ok := f.local.Account(); !ok {
		t.Fatal("local state was dropped although the server still has the person")
	}
}

// An account that was only turned off can still be deleted.
func TestDeleteAccountWorksWhileOff(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	t.Setenv("HOME", t.TempDir())
	if _, err := f.local.Enable(ctx, "Mochi", "cat", "UTC"); err != nil {
		t.Fatal(err)
	}
	if err := f.local.Disable(); err != nil {
		t.Fatal(err)
	}
	if err := f.local.DeleteAccount(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.local.Account(); ok {
		t.Fatal("account kept after delete")
	}
	if _, err := f.client.Me(ctx); err == nil {
		t.Fatal("server still has the person")
	}
}

func TestSubmitKeepsADraftWhenTheServiceIsDown(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	t.Setenv("HOME", t.TempDir())
	if _, err := f.local.Enable(ctx, "Mochi", "cat", "UTC"); err != nil {
		t.Fatal(err)
	}
	f.local.NewClient = func() (*friends.Client, error) {
		return &friends.Client{BaseURL: "http://127.0.0.1:1/friends", Auth: f.client.Auth}, nil
	}
	out, err := f.local.Submit(ctx, "The service is down but the thought stays.", "")
	if err != nil || out.DraftID == "" {
		t.Fatalf("outcome = %+v, %v", out, err)
	}
}

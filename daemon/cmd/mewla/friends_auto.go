package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/connections"
	"github.com/daoleno/mewla/daemon/friends"
	"github.com/daoleno/mewla/daemon/push"
	"github.com/daoleno/mewla/daemon/work"
)

// friendsMakerModel is Claude's model for thinking and making when routing.md
// has no row for them.
const friendsMakerModel = ""

// friendsAutoInterval is how often the creator looks whether a sitting is
// due or a piece may go out.
const friendsAutoInterval = 2 * time.Minute

// runFriendsAuto runs the Friends creator (friends.Auto): about once a day, in
// the owner's night, it makes pieces with the Brain host's agent and posts the
// one a critic and the privacy checks let through. Each step is asked of the
// model routing.md's row for it ("Friends create", "Friends scout", "Friends
// make", "Friends critic", "Friends facts", "Friends check"), the Brain host's agent otherwise. It acts only
// while Friends is on. Isolated runs may shorten its pace with
// MEWLA_FRIENDS_AUTO_INTERVAL, MEWLA_FRIENDS_CREATE_EVERY and
// MEWLA_FRIENDS_AUTO_SPACING (Go durations).
func runFriendsAuto(ctx context.Context, authManager *auth.Manager, brainService *brain.Service, brainStore *brain.Store, brainRoot string, pusher *push.Client, plugins *connections.Manager) {
	preferred := func() string { return work.InferWorkerProvider(brainService.HostExecutor().Command) }
	models := newFriendsModels(brainStore.RoutingGuidePath(), filepath.Join(brainRoot, "judge-friends"), preferred, friendsMakerModel, nil)
	artist := newFriendsArtist(plugins.Handle, authManager.StorageDir())
	auto := &friends.Auto{
		Local: &friends.Local{StateDir: authManager.StorageDir(), Auth: authManager},
		Ask:   models.Think, Scout: models.Scout, Make: models.Make, Critic: models.Critic, Check: models.Check, Facts: models.Facts,
		Draw: artist.Draw, CanDraw: artist.Ready,
		Works: func(since time.Time) ([]friends.FinishedWork, error) {
			works, err := brainService.FinishedWorks(since)
			out := make([]friends.FinishedWork, len(works))
			for i, w := range works {
				out[i] = friends.FinishedWork{ID: w.ID, Title: w.Title, ClosedAt: w.ClosedAt, Card: w.Card, Story: w.Story, Asked: w.Asked, Context: w.Context, Names: w.Names, Media: w.Media, Voice: w.Voice}
			}
			return out, err
		},
		Told:    func(entry friends.AutoEntry) { tellFriendsAutoPost(pusher, entry) },
		Every:   envDuration("MEWLA_FRIENDS_CREATE_EVERY"),
		Spacing: envDuration("MEWLA_FRIENDS_AUTO_SPACING"),
	}
	interval := friendsAutoInterval
	if d := envDuration("MEWLA_FRIENDS_AUTO_INTERVAL"); d > 0 {
		interval = d
	}
	auto.Run(ctx, interval)
}

// tellFriendsAutoPost tells the phone a post went out without the person, and
// opens it, with its Delete, on a tap. Drafts are announced by the drafts
// notice already.
func tellFriendsAutoPost(pusher *push.Client, entry friends.AutoEntry) {
	if pusher == nil || entry.Outcome != friends.AutoPosted {
		return
	}
	body := entry.Text
	if r := []rune(body); len(r) > 120 {
		body = string(r[:120]) + "…"
	}
	_ = pusher.Send(push.Message{
		Title: "Posted to Friends", Body: body,
		Data: map[string]string{"type": "friends", "screen": "post", "post_id": entry.PostID},
	})
}

func envDuration(name string) time.Duration {
	d, err := time.ParseDuration(strings.TrimSpace(os.Getenv(name)))
	if err != nil || d <= 0 {
		return 0
	}
	return d
}

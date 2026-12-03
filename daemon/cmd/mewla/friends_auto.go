package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/friends"
	"github.com/daoleno/mewla/daemon/push"
	"github.com/daoleno/mewla/daemon/watch"
	"github.com/daoleno/mewla/daemon/work"
)

// friendsAutoInterval is how often auto-post looks for finished Work.
const friendsAutoInterval = 2 * time.Minute

// runFriendsAuto posts finished Work to Friends by itself (friends.Auto): the
// decision and the checks are asked of the model routing.md's "Friends post"
// and "Friends check" rows name, the Brain host's agent otherwise. It acts
// only while Friends is on. Isolated runs may shorten its pace with
// MEWLA_FRIENDS_AUTO_INTERVAL, MEWLA_FRIENDS_AUTO_SETTLE and
// MEWLA_FRIENDS_AUTO_SPACING (Go durations).
func runFriendsAuto(ctx context.Context, authManager *auth.Manager, brainService *brain.Service, brainStore *brain.Store, brainRoot string, pusher *push.Client) {
	preferred := func() string { return work.InferWorkerProvider(brainService.HostExecutor().Command) }
	decideAsker := watch.NewAsker(watch.AskerOptions{
		Task: "Friends post", RoutingPath: brainStore.RoutingGuidePath(), Workdir: filepath.Join(brainRoot, "judge-friends"),
		Preferred: preferred, BudgetUSD: "0.5", Effort: "low",
	})
	checkAsker := watch.NewAsker(watch.AskerOptions{
		Task: "Friends check", RoutingPath: brainStore.RoutingGuidePath(), Workdir: filepath.Join(brainRoot, "judge-friends"),
		Preferred: preferred, BudgetUSD: "0.5", Effort: "medium",
	})
	asking := func(asker *watch.Asker) friends.AskFunc {
		return func(ctx context.Context, system, prompt, schema string, images []string) (json.RawMessage, error) {
			answer, _, err := asker.AskImages(ctx, system, prompt, schema, images)
			return answer, err
		}
	}
	auto := &friends.Auto{
		Local: &friends.Local{StateDir: authManager.StorageDir(), Auth: authManager},
		Ask:   asking(decideAsker),
		Check: asking(checkAsker),
		Works: func(since time.Time) ([]friends.FinishedWork, error) {
			works, err := brainService.FinishedWorks(since)
			out := make([]friends.FinishedWork, len(works))
			for i, w := range works {
				out[i] = friends.FinishedWork{ID: w.ID, Title: w.Title, ClosedAt: w.ClosedAt, Card: w.Card, Asked: w.Asked, Context: w.Context, Names: w.Names, Media: w.Media, Voice: w.Voice}
			}
			return out, err
		},
		Told:    func(entry friends.AutoEntry) { tellFriendsAutoPost(pusher, entry) },
		Settle:  envDuration("MEWLA_FRIENDS_AUTO_SETTLE"),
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

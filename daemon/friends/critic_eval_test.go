package friends_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/friends"
	"github.com/daoleno/mewla/daemon/watch"
)

// The critic eval has the real critic judge posts that went out and should
// not have, and, from MEWLA_FRIENDS_EVAL_PICTURES (a directory of finished
// pictures with a <name>.txt beside each, the post's words), ones the person
// picked. It calls a model twice:
//
//	MEWLA_FRIENDS_EVAL=1 [MEWLA_FRIENDS_EVAL_PICTURES=<dir>] [MEWLA_FRIENDS_EVAL_MODEL=<model>] go test ./friends -run TestCriticEval -v
func TestCriticEval(t *testing.T) {
	if os.Getenv("MEWLA_FRIENDS_EVAL") != "1" {
		t.Skip("calls a model; set MEWLA_FRIENDS_EVAL=1 to run")
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "critic_eval.json"))
	if err != nil {
		t.Fatal(err)
	}
	var set struct {
		Cases []struct {
			ID   string `json:"id"`
			Keep bool   `json:"keep"`
			Text string `json:"text"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatal(err)
	}
	critic := watch.NewAsker(watch.AskerOptions{Task: "Friends critic", Workdir: t.TempDir(), Preferred: func() string { return "claude" }, BudgetUSD: "1", Effort: "medium", Model: os.Getenv("MEWLA_FRIENDS_EVAL_MODEL"), Strict: true})
	ask := func(ctx context.Context, system, prompt, schema string, images []string) (json.RawMessage, error) {
		if strings.Contains(system, "These are scripts") {
			return json.RawMessage(`{"pieces":[{"piece":1,"stop":9,"good":9},{"piece":2,"stop":9,"good":9}]}`), nil
		}
		answer, usage, err := critic.AskImages(ctx, system, prompt, schema, images)
		t.Logf("$%.3f %s", usage.CostUSD, usage.Models)
		return answer, err
	}
	t.Run("words", func(t *testing.T) {
		t.Parallel()
		var pieces []map[string]any
		for i, c := range set.Cases {
			pieces = append(pieces, map[string]any{"idea": i + 1, "format": "text", "text": c.Text})
		}
		session := judged(t, ask, pieces, nil)
		for i, c := range set.Cases {
			piece := session.Pieces[i]
			t.Logf("%-20s %d/%d %s: %s", c.ID, piece.Stop, piece.Good, piece.Fate, piece.Critique)
			if over := piece.Fate != friends.FateBelowBar && piece.Fate != friends.FateAnyones; over != c.Keep {
				t.Errorf("%s: %s", c.ID, piece.Fate)
			}
		}
	})
	dir := os.Getenv("MEWLA_FRIENDS_EVAL_PICTURES")
	pictures, _ := filepath.Glob(filepath.Join(dir, "*.png"))
	for start := 0; dir != "" && start < len(pictures); start += 2 {
		pair := pictures[start:min(start+2, len(pictures))]
		t.Run(fmt.Sprintf("pictures-%d", start/2+1), func(t *testing.T) {
			t.Parallel()
			var pieces []map[string]any
			for i, picture := range pair {
				words, err := os.ReadFile(strings.TrimSuffix(picture, ".png") + ".txt")
				if err != nil {
					t.Fatal(err)
				}
				pieces = append(pieces, map[string]any{"idea": i + 1, "format": "drawing", "text": string(words), "scene": picture})
			}
			session := judged(t, ask, pieces, pair)
			for i, picture := range pair {
				piece := session.Pieces[i]
				t.Logf("%-20s %d/%d %s: %s", filepath.Base(picture), piece.Stop, piece.Good, piece.Fate, piece.Critique)
			}
		})
	}
}

// judged has pieces go through a sitting in which only the critic is real.
func judged(t *testing.T, critic friends.AskFunc, pieces []map[string]any, pictures []string) friends.Session {
	t.Helper()
	model := &studioModel{pieces: func(string) string {
		raw, _ := json.Marshal(map[string]any{"pieces": pieces})
		return string(raw)
	}}
	studio := &friends.Studio{
		Think: model.ask, Critic: critic, MediaAllowed: true,
		Draw: func(_ context.Context, prompt string, _ friends.Reference, _ string) (string, error) {
			for _, picture := range pictures {
				if strings.Contains(prompt, picture) {
					return picture, nil
				}
			}
			return "", fmt.Errorf("no picture for this scene")
		},
	}
	session, err := studio.Create(context.Background(), friends.StudioInput{Guidance: "猫漫画为主。中文。", Identity: "## Beat\ncats"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return session
}

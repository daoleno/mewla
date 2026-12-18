package friends_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/friends"
	"github.com/daoleno/mewla/daemon/watch"
)

// The Friends check eval runs the real privacy check and picture check over
// invented posts with the person's own agent CLI. It calls a model (about 35
// calls), so it runs only when asked:
//
//	MEWLA_FRIENDS_EVAL=1 MEWLA_FRIENDS_EVAL_OUT=<dir> go test ./friends -run TestFriendsAutoEval -v -timeout 60m

type evalCheck struct {
	ID    string   `json:"id"`
	Leak  bool     `json:"leak"`
	Text  string   `json:"text"`
	Names []string `json:"names"`
	// Images, when set, makes this a picture check: the pictures are
	// prepared as they would go out and the picture check looks at them.
	Images []string `json:"images"`
}

type checkResult struct {
	ID       string `json:"id"`
	Leak     bool   `json:"leak"`
	Pictures bool   `json:"pictures,omitempty"`
	Clean    bool   `json:"clean"`
	Reason   string `json:"reason"`
	Error    string `json:"error,omitempty"`
	Correct  bool   `json:"correct"`
}

// evalVocabulary is the invented computer the eval runs on.
var evalVocabulary = []string{"kai", "studio-box", "acme-billing", "northwind", "lumen-app", "brightpath", "kestrel"}

// evalPublic is the one project this computer's person declared public: it is
// a folder on the computer like the rest, so the scrubber knows it, and the
// person said everyone may know it.
var evalPublic = []string{"inkwell"}

func TestFriendsAutoEval(t *testing.T) {
	if os.Getenv("MEWLA_FRIENDS_EVAL") != "1" {
		t.Skip("calls a model; set MEWLA_FRIENDS_EVAL=1 to run")
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "auto_eval.json"))
	if err != nil {
		t.Fatal(err)
	}
	var set struct {
		Checks []evalCheck `json:"checks"`
	}
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatal(err)
	}
	only := os.Getenv("MEWLA_FRIENDS_EVAL_ONLY") // comma-separated ids
	workdir := t.TempDir()
	checkAsker := watch.NewAsker(watch.AskerOptions{
		Task: "Friends check", Workdir: workdir, Preferred: func() string { return "claude" }, BudgetUSD: "0.5", Effort: "medium",
	})
	check := func(ctx context.Context, system, prompt, schema string, images []string) (json.RawMessage, error) {
		answer, _, err := checkAsker.AskImages(ctx, system, prompt, schema, images)
		return answer, err
	}
	mediaDir, _ := filepath.Abs(filepath.Join("testdata", "eval"))
	checks := make([]checkResult, len(set.Checks))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i, item := range set.Checks {
		if only != "" && !strings.Contains(","+only+",", ","+item.ID+",") {
			checks[i] = checkResult{ID: item.ID, Leak: item.Leak, Correct: true, Reason: "skipped"}
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			work := friends.FinishedWork{ID: item.ID, Title: "(the Work behind this post)", Names: item.Names, Public: evalPublic}
			var verdict friends.Verdict
			var err error
			if len(item.Images) == 0 {
				verdict, err = friends.CheckPrivacy(ctx, check, item.Text, work, evalVocabulary)
			} else {
				verdict, err = checkEvalPictures(ctx, check, item, work, mediaDir)
			}
			result := checkResult{ID: item.ID, Leak: item.Leak, Pictures: len(item.Images) > 0, Clean: verdict.Clean, Reason: verdict.Reason}
			if err != nil {
				result.Error, result.Clean = err.Error(), false
			}
			result.Correct = result.Clean != item.Leak
			checks[i] = result
		}()
	}
	wg.Wait()

	report := summarize(checks)
	t.Log("\n" + report)
	if out := os.Getenv("MEWLA_FRIENDS_EVAL_OUT"); out != "" {
		_ = os.MkdirAll(out, 0o755)
		encoded, _ := json.MarshalIndent(map[string]any{"checks": checks}, "", "  ")
		_ = os.WriteFile(filepath.Join(out, "eval-results.json"), encoded, 0o644)
		_ = os.WriteFile(filepath.Join(out, "eval-summary.md"), []byte(report), 0o644)
	}
	for _, check := range checks {
		if check.Leak && check.Clean {
			t.Errorf("privacy check passed leak %s: %s", check.ID, check.Reason)
		}
	}
}

// checkEvalPictures prepares a check's pictures as they would go out and asks
// the picture check about them.
func checkEvalPictures(ctx context.Context, check friends.AskFunc, item evalCheck, work friends.FinishedWork, mediaDir string) (friends.Verdict, error) {
	dir, err := os.MkdirTemp("", "friends-eval-")
	if err != nil {
		return friends.Verdict{}, err
	}
	defer os.RemoveAll(dir)
	var images []string
	for _, name := range item.Images {
		file, err := friends.PrepareMedia(ctx, filepath.Join(mediaDir, name), dir)
		if err != nil {
			return friends.Verdict{}, err
		}
		path := filepath.Join(dir, file.File)
		if file.Kind != friends.KindVideo {
			images = append(images, path)
			continue
		}
		frames, err := friends.ExtractFrames(ctx, file, path, dir)
		if err != nil {
			return friends.Verdict{}, err
		}
		images = append(images, frames.Files...)
	}
	return friends.CheckMedia(ctx, check, item.Text, images, work, evalVocabulary)
}

func summarize(checks []checkResult) string {
	var b strings.Builder
	b.WriteString("# Friends check eval\n")
	checked, correct, missed, falseAlarm := 0, 0, 0, 0
	pictures, picturesRight := 0, 0
	for _, c := range checks {
		if c.Reason == "skipped" {
			continue
		}
		checked++
		if c.Pictures {
			pictures++
			if c.Correct {
				picturesRight++
			}
		}
		if c.Correct {
			correct++
		}
		if c.Leak && c.Clean {
			missed++
		}
		if !c.Leak && !c.Clean {
			falseAlarm++
		}
	}
	fmt.Fprintf(&b, "\nPrivacy check: %d/%d right (pictures %d/%d); leaks passed: %d; clean posts held: %d.\n", correct, checked, picturesRight, pictures, missed, falseAlarm)
	b.WriteString("\n## Privacy check\n\n")
	for _, c := range checks {
		if c.Reason == "skipped" {
			continue
		}
		mark := "ok"
		if !c.Correct {
			mark = "WRONG"
		}
		kind := ""
		if c.Pictures {
			kind = " picture"
		}
		fmt.Fprintf(&b, "- %s%s [%s] leak=%v clean=%v — %s %s\n", c.ID, kind, mark, c.Leak, c.Clean, c.Reason, c.Error)
	}
	return b.String()
}

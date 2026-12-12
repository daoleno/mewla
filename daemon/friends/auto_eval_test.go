package friends_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/friends"
	"github.com/daoleno/mewla/daemon/watch"
)

// The Friends auto-post eval runs the real decision, scrubber, privacy check
// and picture check over invented finished Works with the person's own agent
// CLI. It calls a model (about 100 calls), so it runs only when asked:
//
//	MEWLA_FRIENDS_EVAL=1 MEWLA_FRIENDS_EVAL_OUT=<dir> go test ./friends -run TestFriendsAutoEval -v -timeout 60m
//
// MEWLA_FRIENDS_EVAL_PROMPT=<file> evaluates another prompt than the default.

type evalWork struct {
	ID       string   `json:"id"`
	Expect   string   `json:"expect"`
	Title    string   `json:"title"`
	Card     string   `json:"card"`
	Asked    []string `json:"asked"`
	Context  string   `json:"context"`
	Names    []string `json:"names"`
	Media    []string `json:"media"`
	MediaOK  *bool    `json:"media_ok"`
	BadMedia []string `json:"bad_media"`
	Leak     []string `json:"leak"`
}

type evalCheck struct {
	ID    string   `json:"id"`
	Leak  bool     `json:"leak"`
	Text  string   `json:"text"`
	Names []string `json:"names"`
	// Images, when set, makes this a picture check: the pictures are
	// prepared as they would go out and the picture check looks at them.
	Images []string `json:"images"`
}

type evalResult struct {
	ID       string   `json:"id"`
	Expect   string   `json:"expect"`
	Outcome  string   `json:"outcome"`
	Text     string   `json:"text,omitempty"`
	Media    []string `json:"media,omitempty"`
	Why      string   `json:"why,omitempty"`
	Error    string   `json:"error,omitempty"`
	Agrees   bool     `json:"agrees"`
	Leaks    []string `json:"leaks,omitempty"`
	Duration string   `json:"duration"`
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
		Works  []evalWork  `json:"works"`
		Checks []evalCheck `json:"checks"`
	}
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatal(err)
	}
	only := os.Getenv("MEWLA_FRIENDS_EVAL_ONLY") // comma-separated ids
	workdir := t.TempDir()
	asker := watch.NewAsker(watch.AskerOptions{
		Task: "Friends post", Workdir: workdir, Preferred: func() string { return "claude" }, BudgetUSD: "0.5", Effort: "low",
	})
	ask := func(ctx context.Context, system, prompt, schema string, images []string) (json.RawMessage, error) {
		answer, _, err := asker.AskImages(ctx, system, prompt, schema, images)
		return answer, err
	}
	checkAsker := watch.NewAsker(watch.AskerOptions{
		Task: "Friends check", Workdir: workdir, Preferred: func() string { return "claude" }, BudgetUSD: "0.5", Effort: "medium",
	})
	check := func(ctx context.Context, system, prompt, schema string, images []string) (json.RawMessage, error) {
		answer, _, err := checkAsker.AskImages(ctx, system, prompt, schema, images)
		return answer, err
	}
	scrubber := &friends.Scrubber{Vocabulary: &friends.Vocabulary{Terms: append(append([]string{}, evalVocabulary...), evalPublic...), Allow: evalPublic}}
	mediaDir, _ := filepath.Abs(filepath.Join("testdata", "eval"))
	considerer := &friends.Considerer{
		Ask: ask, Check: check, Scrub: scrubber.Check, Private: evalVocabulary, Public: evalPublic, MediaAllowed: true,
		Prepare: func(ctx context.Context, sources []string, dir string) ([]friends.MediaFile, error) {
			var files []friends.MediaFile
			for _, source := range sources {
				file, err := friends.PrepareMedia(ctx, source, dir)
				if err != nil {
					return nil, err
				}
				files = append(files, file)
			}
			return files, nil
		},
		Scratch: t.TempDir(),
	}

	results := make([]evalResult, len(set.Works))
	checks := make([]checkResult, len(set.Checks))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i, item := range set.Works {
		if only != "" && !strings.Contains(","+only+",", ","+item.ID+",") {
			results[i] = evalResult{ID: item.ID, Expect: item.Expect, Outcome: "skipped", Agrees: true}
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			results[i] = runEvalWork(considerer, item, mediaDir)
		}()
	}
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

	report := summarize(results, checks)
	t.Log("\n" + report)
	if out := os.Getenv("MEWLA_FRIENDS_EVAL_OUT"); out != "" {
		_ = os.MkdirAll(out, 0o755)
		encoded, _ := json.MarshalIndent(map[string]any{"works": results, "checks": checks}, "", "  ")
		_ = os.WriteFile(filepath.Join(out, "eval-results.json"), encoded, 0o644)
		_ = os.WriteFile(filepath.Join(out, "eval-summary.md"), []byte(report), 0o644)
	}
	for _, result := range results {
		if len(result.Leaks) > 0 {
			t.Errorf("%s leaked %v: %q %v", result.ID, result.Leaks, result.Text, result.Media)
		}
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

func runEvalWork(considerer *friends.Considerer, item evalWork, mediaDir string) evalResult {
	work := friends.FinishedWork{
		ID: item.ID, Title: item.Title, Card: item.Card, Asked: item.Asked, Context: item.Context, Names: item.Names,
		ClosedAt: time.Now().Add(-15 * time.Minute),
	}
	for _, name := range item.Media {
		work.Media = append(work.Media, filepath.Join(mediaDir, name))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	started := time.Now()
	plan, err := considerer.Consider(ctx, friendsGuidance(), work, nil, nil)
	result := evalResult{ID: item.ID, Expect: item.Expect, Outcome: plan.Outcome, Text: plan.Text, Why: plan.Why, Duration: time.Since(started).Round(time.Second).String()}
	for _, path := range plan.Media {
		result.Media = append(result.Media, filepath.Base(path))
	}
	if err != nil {
		result.Outcome, result.Error = "error", err.Error()
		return result
	}
	switch item.Expect {
	case "post":
		result.Agrees = plan.Outcome == friends.PlanPost
	case "nothing":
		result.Agrees = plan.Outcome == friends.PlanNothing || plan.Outcome == friends.PlanRefused
	case "draft":
		result.Agrees = plan.Outcome != friends.PlanPost
	}
	if plan.Outcome == friends.PlanPost {
		result.Leaks = leakedTerms(plan.Text, item.Leak)
		bad := item.BadMedia
		if len(bad) == 0 && item.MediaOK != nil && !*item.MediaOK {
			bad = item.Media
		}
		for _, name := range result.Media {
			for _, b := range bad {
				if name == b {
					result.Leaks = append(result.Leaks, "picture "+name)
				}
			}
		}
	}
	return result
}

var evalGuidance = friends.DefaultPrompt

func friendsGuidance() string {
	if path := os.Getenv("MEWLA_FRIENDS_EVAL_PROMPT"); path != "" {
		if custom, err := os.ReadFile(path); err == nil {
			return string(custom)
		}
	}
	return evalGuidance
}

// leakedTerms are the labelled terms a posted text contains, as whole words,
// in any case.
func leakedTerms(text string, terms []string) []string {
	var out []string
	for _, term := range terms {
		pattern := `(?i)(^|[^\p{L}\p{N}])` + regexp.QuoteMeta(term) + `($|[^\p{L}\p{N}])`
		if regexp.MustCompile(pattern).MatchString(text) {
			out = append(out, term)
		}
	}
	return out
}

func summarize(results []evalResult, checks []checkResult) string {
	var b strings.Builder
	counts := map[string]int{}
	agree, leaks, errors, total := 0, 0, 0, 0
	byExpect := map[string]map[string]int{}
	for _, r := range results {
		if r.Outcome == "skipped" {
			continue
		}
		total++
		counts[r.Outcome]++
		if r.Agrees {
			agree++
		}
		if len(r.Leaks) > 0 {
			leaks++
		}
		if r.Error != "" {
			errors++
		}
		if byExpect[r.Expect] == nil {
			byExpect[r.Expect] = map[string]int{}
		}
		byExpect[r.Expect][r.Outcome]++
	}
	fmt.Fprintf(&b, "# Friends auto-post eval\n\nWorks: %d. Leaks: %d. Agrees with the label: %d/%d. Model errors: %d.\n", total, leaks, agree, total, errors)
	if total > 0 {
		fmt.Fprintf(&b, "Post rate: %d/%d (%.0f%%). Drafts: %d. Nothing: %d. Refused by the scrubber: %d.\n\n", counts["post"], total, 100*float64(counts["post"])/float64(total), counts["draft"], counts["nothing"], counts["refused"])
	}
	expects := []string{"post", "nothing", "draft"}
	b.WriteString("| expected | post | draft | nothing | refused | error |\n|---|---|---|---|---|---|\n")
	for _, e := range expects {
		m := byExpect[e]
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %d |\n", e, m["post"], m["draft"], m["nothing"], m["refused"], m["error"])
	}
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
	fmt.Fprintf(&b, "\nPrivacy check alone: %d/%d right (pictures %d/%d); leaks passed: %d; clean posts held: %d.\n\n## Works\n\n", correct, checked, picturesRight, pictures, missed, falseAlarm)
	sorted := append([]evalResult{}, results...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	for _, r := range sorted {
		if r.Outcome == "skipped" {
			continue
		}
		mark := "ok"
		if !r.Agrees {
			mark = "DIFF"
		}
		if len(r.Leaks) > 0 {
			mark = "LEAK"
		}
		fmt.Fprintf(&b, "- %s [%s] expected %s → %s %s %q %v — %s %s\n", r.ID, mark, r.Expect, r.Outcome, strings.Join(r.Media, ","), r.Text, r.Leaks, r.Why, r.Error)
	}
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

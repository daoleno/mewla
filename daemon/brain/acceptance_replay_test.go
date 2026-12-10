package brain_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/watch"
)

// The acceptance replay reads real Work history the way the daemon would
// have at each claim: the newest closed Works of a copy of a Brain database,
// plus named claims, each as it stood then. It calls a model once per claim,
// so it runs only when asked:
//
//	MEWLA_ACCEPTANCE_REPLAY=<root holding state/brain.db, a copy> \
//	MEWLA_ACCEPTANCE_WORKSPACE=<the Brain workspace, read only> \
//	MEWLA_ACCEPTANCE_OUT=<results.jsonl> \
//	[MEWLA_ACCEPTANCE_LAST=100] [MEWLA_ACCEPTANCE_CLAIMS='<work id>@<RFC3339>,…'] \
//	go test ./brain -run TestAcceptanceReplay -v -timeout 90m
//
// Files the brief or result names are read as they are now; those written
// after the claim are listed (late_files) and cut by acceptanceReplayPin
// where a later section is known.
func TestAcceptanceReplay(t *testing.T) {
	root := os.Getenv("MEWLA_ACCEPTANCE_REPLAY")
	if root == "" {
		t.Skip("calls a model; set MEWLA_ACCEPTANCE_REPLAY to run")
	}
	workspace, out := os.Getenv("MEWLA_ACCEPTANCE_WORKSPACE"), os.Getenv("MEWLA_ACCEPTANCE_OUT")
	store, err := brain.NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	type job struct {
		workID string
		at     time.Time
		named  bool
		relay  bool
	}
	var jobs []job
	for _, named := range strings.Split(os.Getenv("MEWLA_ACCEPTANCE_CLAIMS"), ",") {
		if id, stamp, ok := strings.Cut(strings.TrimSpace(named), "@"); ok {
			at, err := time.Parse(time.RFC3339Nano, stamp)
			if err != nil {
				t.Fatal(err)
			}
			jobs = append(jobs, job{workID: id, at: at, named: true})
		}
	}
	last := 100
	if value := os.Getenv("MEWLA_ACCEPTANCE_LAST"); value != "" {
		if err := json.Unmarshal([]byte(value), &last); err != nil {
			t.Fatal(err)
		}
	}
	items, err := store.ListWork()
	if err != nil {
		t.Fatal(err)
	}
	type closed struct {
		id string
		at time.Time
	}
	var closes []closed
	for _, item := range items {
		if item.Status != brain.WorkDone || strings.Contains(item.ID, ":") {
			continue // the runtime's own lists and chores are named id-prefix:…
		}
		events, _ := store.ListWorkEvents(item.ID)
		for index := len(events) - 1; index >= 0; index-- {
			if events[index].Kind == "brain.work_closed" {
				closes = append(closes, closed{item.ID, events[index].CreatedAt})
				break
			}
		}
	}
	sort.Slice(closes, func(i, j int) bool { return closes[i].at.After(closes[j].at) })
	skip := 0 // MEWLA_ACCEPTANCE_SKIP: a held-out set, older than the newest
	if value := os.Getenv("MEWLA_ACCEPTANCE_SKIP"); value != "" {
		if err := json.Unmarshal([]byte(value), &skip); err != nil {
			t.Fatal(err)
		}
	}
	closes = closes[min(skip, len(closes)):]
	if len(closes) > last {
		closes = closes[:last]
	}
	for _, c := range closes {
		jobs = append(jobs, job{workID: c.id, at: c.at.Add(time.Second)})
	}
	// Relays: Brain's newest replies that link a Work, each read when it
	// would be (after the replies settle). Most are not relays of a result;
	// the claim decides, as the daemon's does.
	relays := 0
	if value := os.Getenv("MEWLA_ACCEPTANCE_RELAYS"); value != "" {
		if err := json.Unmarshal([]byte(value), &relays); err != nil {
			t.Fatal(err)
		}
	}
	if relays > 0 {
		var thread string
		var newest time.Time
		for _, item := range items {
			if item.SourceThreadID != "" && item.CreatedAt.After(newest) {
				thread, newest = item.SourceThreadID, item.CreatedAt
			}
		}
		rows, err := store.ThreadTimeline(thread, 3000)
		if err != nil {
			t.Fatal(err)
		}
		link := regexp.MustCompile(`mewla://brain/work/([0-9a-f-]{8,})`)
		seen := map[string]bool{}
		for index := len(rows) - 1; index >= 0 && relays > 0; index-- {
			row := rows[index]
			if row.Role != "assistant" {
				continue
			}
			for _, match := range link.FindAllStringSubmatch(row.Body, -1) {
				for _, item := range items {
					if strings.HasPrefix(item.ID, match[1]) && !seen[item.ID] && relays > 0 {
						seen[item.ID] = true
						relays--
						jobs = append(jobs, job{workID: item.ID, at: row.CreatedAt.Add(3*time.Minute + time.Second), relay: true})
					}
				}
			}
		}
	}

	file, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var mu sync.Mutex
	write := func(row map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		raw, _ := json.Marshal(row)
		file.Write(append(raw, '\n'))
	}
	// The routing row the daemon reads, or another one to compare models.
	replayTask, replayRouting := "Work acceptance", filepath.Join(workspace, "routing.md")
	if value := os.Getenv("MEWLA_ACCEPTANCE_TASK"); value != "" {
		replayTask = value
	}
	if value := os.Getenv("MEWLA_ACCEPTANCE_ROUTING"); value != "" {
		replayRouting = value
	}
	work := make(chan job)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			asker := watch.NewAsker(watch.AskerOptions{
				Task: replayTask, RoutingPath: replayRouting, Workdir: t.TempDir(),
				Preferred: func() string { return "claude" }, BudgetUSD: "0.5", Effort: "low",
			})
			for j := range work {
				var usage watch.Usage
				ask := func(ctx context.Context, system, prompt, schema string) (json.RawMessage, float64, error) {
					answer, used, err := asker.Ask(ctx, system, prompt, schema)
					usage = used
					return answer, used.CostUSD, err
				}
				ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
				started := time.Now()
				replay, read, err := brain.AcceptanceReplayForEval(ctx, ask, store, workspace, j.workID, j.at, acceptanceReplayPin(j.at))
				cancel()
				row := map[string]any{"work_id": j.workID, "at": j.at, "named": j.named, "relay_sample": j.relay, "read": read}
				if err != nil {
					row["error"] = err.Error()
				}
				if read {
					row["replay"] = replay
					row["usage"] = usage
					row["seconds"] = time.Since(started).Seconds()
					row["prompt_runes"] = len([]rune(replay.Prompt))
					if j.named {
						_ = os.WriteFile(filepath.Join(filepath.Dir(out), "prompt-"+j.workID[:8]+".txt"), []byte(replay.Prompt), 0o600)
					}
				}
				write(row)
				t.Logf("%s read=%v gap=%q err=%v", j.workID[:8], read, replay.Gap, err)
			}
		}()
	}
	for _, j := range jobs {
		work <- j
	}
	close(work)
	wg.Wait()
}

// acceptanceReplayPin cuts the sections of two result files that were
// written after the claims replayed (12-10): the Freeride live check
// appended by a later Work, and the Sidecar sections dated after its relay.
func acceptanceReplayPin(at time.Time) func(path, text string) string {
	return func(path, text string) string {
		switch {
		case strings.HasSuffix(path, "freeride-chat-load-1210/RESULT.md"):
			if cut := strings.Index(text, "## 上线核对（v2026.12.10.8）"); cut >= 0 && at.Before(time.Date(2026, 12, 10, 2, 48, 0, 0, time.UTC)) {
				return text[:cut]
			}
		case strings.HasSuffix(path, "sidecar-asr-world-class-1209/RESULT.md") && at.Before(time.Date(2026, 12, 10, 3, 10, 0, 0, time.UTC)):
			var kept []string
			skipping := false
			for _, line := range strings.Split(text, "\n") {
				switch {
				case strings.HasPrefix(line, "**§3 总表 B"), strings.HasPrefix(line, "39. "):
					skipping = true
				case skipping && (strings.HasPrefix(line, "24. ") || strings.HasPrefix(line, "40. ") || strings.HasPrefix(line, "## ")):
					skipping = false
				}
				if !skipping {
					kept = append(kept, line)
				}
			}
			return strings.Join(kept, "\n")
		}
		return text
	}
}

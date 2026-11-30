package watch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The jobs below are the GitHub plugin's real answers for the two runs of
// 2026-11-30 (testdata/plugin_jobs_*.json, workflow_jobs_filter "all"): GitHub
// had no macOS arm64 runner, so one job of each run was cancelled without a
// runner (runner_id and runner_name absent, no steps) and GitHub still ended
// the run as "failure". Run 46511560962 was then re-run: its attempt 2 is
// queued, and its jobs come back beside attempt 1's.

const (
	runCI   = 46507170449 // workflow "CI", attempt 1 ended failure at 20:52:17Z
	runWarm = 46511560962 // "Warm native build caches", attempt 1 ended failure at 21:12:24Z
)

var (
	ciEnded   = time.Date(2026, 11, 30, 20, 52, 17, 0, time.UTC)
	warmEnded = time.Date(2026, 11, 30, 21, 12, 24, 0, time.UTC)
)

type ciRig struct {
	collector *Collector
	store     *Store
	external  *fakeExternal
	now       time.Time
}

func newCIRig(t *testing.T, now time.Time) *ciRig {
	t.Helper()
	home := t.TempDir()
	repo := filepath.Join(home, "work", "mewla")
	gitRepo(t, repo, "git@github.com:acme/mewla.git")
	collector, store := newTestCollector(t, home)
	if _, ok := store.ProjectForCWD(repo, time.Now()); !ok {
		t.Fatal("no project")
	}
	rig := &ciRig{collector: collector, store: store, now: now}
	collector.now = func() time.Time { return rig.now }
	rig.external = &fakeExternal{responses: map[string]fakeResponse{
		"search_repositories acme/mewla": {Status: 200, Body: repoMeta("acme/mewla")},
		"list_issues acme/mewla":         {Status: 200, Body: []byte(`{"issues":[]}`)},
		"list_pull_requests acme/mewla":  {Status: 200, Body: []byte("[]")},
	}, linear: map[string]string{}}
	collector.external = rig.external
	return rig
}

func (r *ciRig) collect() { r.collector.Collect(context.Background(), []string{SourceExternal}, true) }

func (r *ciRig) at(now time.Time) *ciRig { r.now = now; return r }

func fixtureRun(name string, id int, conclusion string, attempt int, at time.Time) map[string]any {
	return map[string]any{"id": id, "name": name, "display_title": "commit", "head_branch": "main", "status": "completed",
		"conclusion": conclusion, "run_attempt": attempt, "updated_at": at.Format(time.RFC3339)}
}

func (r *ciRig) listRuns(items ...map[string]any) {
	raw, _ := json.Marshal(map[string]any{"total_count": len(items), "workflow_runs": items})
	r.external.responses["actions_list acme/mewla"] = fakeResponse{Status: 200, Body: raw}
}

// plugin sets the run's jobs to the plugin's real recorded answer, after change
// has edited the decoded {"jobs":{"total_count":N,"jobs":[...]}}.
func (r *ciRig) plugin(t *testing.T, runID int, change func(jobs []map[string]any) []map[string]any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", fmt.Sprintf("plugin_jobs_%d.json", runID)))
	if err != nil {
		t.Fatal(err)
	}
	if change != nil {
		var answer struct {
			Jobs struct {
				Total int              `json:"total_count"`
				Jobs  []map[string]any `json:"jobs"`
			} `json:"jobs"`
		}
		if err := json.Unmarshal(raw, &answer); err != nil {
			t.Fatal(err)
		}
		answer.Jobs.Jobs = change(answer.Jobs.Jobs)
		answer.Jobs.Total = len(answer.Jobs.Jobs)
		raw, _ = json.Marshal(answer)
	}
	r.external.responses[fmt.Sprintf("list_workflow_jobs acme/mewla %d", runID)] = fakeResponse{Status: 200, Body: raw}
}

func problemsOf(store *Store, rule string) (open, closed int) {
	for _, problem := range store.Problems(Filter{Kind: rule}) {
		if problem.Active {
			open++
		} else {
			closed++
		}
	}
	return
}

func TestRealPluginAnswersForARunNobodyCouldStartRaiseNothingUrgent(t *testing.T) {
	rig := newCIRig(t, ciEnded.Add(3*time.Hour))
	rig.listRuns(fixtureRun("CI", runCI, "failure", 1, ciEnded), fixtureRun("Warm native build caches", runWarm, "failure", 1, warmEnded))
	rig.plugin(t, runCI, nil)
	rig.plugin(t, runWarm, nil) // attempt 2 is queued beside attempt 1; attempt 1 decides
	rig.collect()

	if failed := rig.store.Signals(Filter{Kind: kindCIFailed}); len(failed) != 0 {
		t.Fatalf("a run that never got a runner was recorded as failed: %+v", failed)
	}
	if waits := rig.store.Signals(Filter{Kind: kindCIWaiting}); len(waits) != 2 {
		t.Fatalf("waiting signals = %+v", waits)
	}
	if open, _ := problemsOf(rig.store, RuleCIRed); open != 0 {
		t.Fatal("CI is red")
	}
	waiting := rig.store.Problems(Filter{Kind: RuleCIWaiting})
	if len(waiting) != 2 || !waiting[0].Active || waiting[0].Severe || urgent(waiting[0], rig.now) || urgent(waiting[1], rig.now) {
		t.Fatalf("waiting problems = %+v", waiting)
	}
}

func TestShortWaitForARunnerSaysNothing(t *testing.T) {
	rig := newCIRig(t, ciEnded.Add(20*time.Minute))
	rig.listRuns(fixtureRun("CI", runCI, "failure", 1, ciEnded))
	rig.plugin(t, runCI, nil)
	rig.collect()
	if problems := rig.store.Problems(Filter{}); len(problems) != 0 {
		t.Fatalf("problems after a short wait: %+v", problems)
	}
}

func TestAJobThatRanAndFailedIsStillRed(t *testing.T) {
	rig := newCIRig(t, ciEnded.Add(3*time.Hour))
	rig.listRuns(fixtureRun("CI", runCI, "failure", 1, ciEnded))
	rig.plugin(t, runCI, func(jobs []map[string]any) []map[string]any {
		jobs[0]["conclusion"] = "failure" // "Daemon (Go)" ran on a runner and failed
		return jobs
	})
	rig.collect()
	red := rig.store.Problems(Filter{Kind: RuleCIRed})
	if len(red) != 1 || !red[0].Active || !red[0].Severe || !urgent(red[0], rig.now) {
		t.Fatalf("red problems = %+v", red)
	}
	if open, _ := problemsOf(rig.store, RuleCIWaiting); open != 0 {
		t.Fatal("a failed run also said waiting")
	}
}

func TestAJobCancelledOnARunnerIsAFailureAndAnEarlierFailedAttemptIsNotExcused(t *testing.T) {
	// A person cancelled a job mid-run: it has a runner and steps.
	rig := newCIRig(t, ciEnded.Add(3*time.Hour))
	rig.listRuns(fixtureRun("CI", runCI, "failure", 1, ciEnded))
	rig.plugin(t, runCI, func(jobs []map[string]any) []map[string]any {
		jobs[0]["conclusion"] = "cancelled"
		return jobs
	})
	rig.collect()
	if open, _ := problemsOf(rig.store, RuleCIRed); open != 1 {
		t.Fatal("a job cancelled on a runner is not a wait")
	}

	// Attempt 1 really failed, attempt 2 never got a runner: the run is
	// listed as its latest attempt (2), whose jobs say wait; attempt 1's
	// failure is its own signal and stays.
	rig = newCIRig(t, warmEnded.Add(3*time.Hour))
	rig.listRuns(fixtureRun("Warm native build caches", runWarm, "failure", 1, warmEnded))
	rig.plugin(t, runWarm, func(jobs []map[string]any) []map[string]any {
		for _, job := range jobs {
			if job["run_attempt"] == float64(1) && job["conclusion"] == "success" {
				job["conclusion"] = "failure"
				break
			}
		}
		return jobs
	})
	rig.collect()
	if open, _ := problemsOf(rig.store, RuleCIRed); open != 1 {
		t.Fatal("an attempt that failed on a runner was excused by another attempt's jobs")
	}
}

func TestUnreadableJobsStayRed(t *testing.T) {
	rig := newCIRig(t, ciEnded.Add(3*time.Hour))
	rig.listRuns(fixtureRun("CI", runCI, "failure", 1, ciEnded))
	rig.collect() // no answer for the jobs at all
	if open, _ := problemsOf(rig.store, RuleCIRed); open != 1 {
		t.Fatal("a run whose jobs could not be read is not red")
	}
}

func TestRerunGoingGreenClearsTheWait(t *testing.T) {
	rig := newCIRig(t, warmEnded.Add(3*time.Hour))
	rig.listRuns(fixtureRun("Warm native build caches", runWarm, "failure", 1, warmEnded))
	rig.plugin(t, runWarm, nil)
	rig.collect()
	if open, _ := problemsOf(rig.store, RuleCIWaiting); open != 1 {
		t.Fatal("no wait recorded")
	}
	rig.at(warmEnded.Add(4*time.Hour)).listRuns(
		fixtureRun("Warm native build caches", runWarm, "failure", 1, warmEnded),
		fixtureRun("Warm native build caches", runWarm, "success", 2, warmEnded.Add(3*time.Hour+30*time.Minute)))
	rig.collect()
	if open, closed := problemsOf(rig.store, RuleCIWaiting); open != 0 || closed != 1 {
		t.Fatalf("after the re-run went green: open %d closed %d", open, closed)
	}
	if open, _ := problemsOf(rig.store, RuleCIRed); open != 0 {
		t.Fatal("CI is red after a green re-run")
	}
}

func TestAWaitThenARealFailureIsRedNotWaiting(t *testing.T) {
	rig := newCIRig(t, ciEnded.Add(3*time.Hour))
	rig.listRuns(fixtureRun("CI", runCI, "failure", 1, ciEnded))
	rig.plugin(t, runCI, nil)
	rig.collect()

	later := ciEnded.Add(2*time.Hour + 30*time.Minute)
	rig.at(ciEnded.Add(4*time.Hour)).listRuns(fixtureRun("CI", runCI, "failure", 1, ciEnded), fixtureRun("CI", 46520000001, "failure", 1, later))
	rig.collect()
	if open, _ := problemsOf(rig.store, RuleCIRed); open != 1 {
		t.Fatal("a real failure after a wait is not red")
	}
	if open, _ := problemsOf(rig.store, RuleCIWaiting); open != 0 {
		t.Fatal("the wait stayed open after a real result")
	}
}

// What the live daemon holds from tonight: the failures recorded before Watch
// read jobs, and a red problem raised from them. One pass corrects them.
func TestFailuresRecordedBeforeJobsWereReadBecomeWaits(t *testing.T) {
	rig := newCIRig(t, warmEnded.Add(30*time.Minute))
	projectID := rig.store.Projects()[0].ID
	old := func(workflow string, run int, at time.Time) Signal {
		return Signal{
			ID:     signalID(SourceExternal, "github-run|acme/mewla|"+fmt.Sprint(run)+"|1"),
			Source: SourceExternal, ProjectID: projectID, Time: at, Kind: kindCIFailed,
			Excerpt: workflow + " failure on main: commit",
			Refs:    map[string]string{"repo": "acme/mewla", "run": fmt.Sprint(run), "workflow": workflow, "branch": "main", "conclusion": "failure"},
		}
	}
	if _, err := rig.store.Append([]Signal{old("CI", runCI, ciEnded), old("Warm native build caches", runWarm, warmEnded)}); err != nil {
		t.Fatal(err)
	}
	if _, err := evaluateRules(rig.store, rig.now); err != nil {
		t.Fatal(err)
	}
	if open, _ := problemsOf(rig.store, RuleCIRed); open != 2 {
		t.Fatalf("the old signals should be red first: %d", open)
	}

	// Now: CI's attempt 2 was cancelled, Warm's attempt 2 is queued, so
	// neither is a completed run Watch could list again.
	rig.listRuns()
	rig.plugin(t, runCI, nil)
	rig.plugin(t, runWarm, nil)
	rig.collect()

	if open, closed := problemsOf(rig.store, RuleCIRed); open != 0 || closed != 2 {
		t.Fatalf("red problems: open %d closed %d", open, closed)
	}
	if waits := rig.store.Signals(Filter{Kind: kindCIWaiting}); len(waits) != 2 {
		t.Fatalf("waiting signals = %+v", waits)
	}
	for _, problem := range rig.store.Problems(Filter{}) {
		if problem.Active && urgent(problem, rig.now) {
			t.Fatalf("urgent: %+v", problem)
		}
	}
	// The pass is once: the same signals are not recorded again.
	before := rig.store.SignalCount()
	rig.collect()
	if rig.store.SignalCount() != before {
		t.Fatal("the correction was recorded twice")
	}
}

// A failure the service no longer has jobs for (404) is answered, not a read
// to repeat on every pass; only the failures after a workflow's last pass are
// read at all.
func TestCorrectionPassIsOnceAndOnlyForTheCurrentRedStreak(t *testing.T) {
	rig := newCIRig(t, warmEnded.Add(30*time.Minute))
	projectID := rig.store.Projects()[0].ID
	signal := func(kind string, run int, at time.Time) Signal {
		return Signal{
			ID:     signalID(SourceExternal, "github-run|acme/mewla|"+fmt.Sprint(run)+"|1"),
			Source: SourceExternal, ProjectID: projectID, Time: at, Kind: kind,
			Refs: map[string]string{"repo": "acme/mewla", "run": fmt.Sprint(run), "workflow": "CI", "branch": "main", "conclusion": "failure"},
		}
	}
	if _, err := rig.store.Append([]Signal{
		signal(kindCIFailed, 1, ciEnded.Add(-5*time.Hour)), // before the pass: history, not read
		signal(kindCIPassed, 2, ciEnded.Add(-4*time.Hour)),
		signal(kindCIFailed, 999, ciEnded.Add(-time.Hour)), // jobs gone: a 404
	}); err != nil {
		t.Fatal(err)
	}
	rig.listRuns()
	rig.collect()
	var cursor githubCursor
	rig.store.Cursor("external:github:"+projectID, &cursor)
	if !cursor.JobsChecked {
		t.Fatal("a refused read made the correction pass repeat")
	}
	var reads []string
	for _, call := range rig.external.calls {
		if strings.HasPrefix(call, "list_workflow_jobs") {
			reads = append(reads, call)
		}
	}
	if len(reads) != 1 || reads[0] != "list_workflow_jobs acme/mewla 999" {
		t.Fatalf("jobs read: %v", reads)
	}
}

package watch

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// Fixtures recorded from 2026-12-01: GitHub had no macOS arm64 runner, so a
// run's one non-success job ("Daemon (Go, macOS)") was cancelled without ever
// being given a runner, and GitHub still ended the run as "failure".

func ciCapacityRig(t *testing.T) (*Collector, *Store, *fakeExternal, func(...any) fakeResponse, func(name string, id int, conclusion string, ago time.Duration, attempt int) map[string]any) {
	t.Helper()
	home := t.TempDir()
	repo := filepath.Join(home, "work", "mewla")
	gitRepo(t, repo, "git@github.com:acme/mewla.git")
	collector, store := newTestCollector(t, home)
	if _, ok := store.ProjectForCWD(repo, time.Now()); !ok {
		t.Fatal("no project")
	}
	now := time.Now().UTC()
	run := func(name string, id int, conclusion string, ago time.Duration, attempt int) map[string]any {
		return map[string]any{"id": id, "name": name, "display_title": "commit", "head_branch": "main",
			"status": "completed", "conclusion": conclusion, "run_attempt": attempt, "updated_at": now.Add(-ago).Format(time.RFC3339)}
	}
	runs := func(items ...any) fakeResponse {
		raw, _ := json.Marshal(map[string]any{"workflow_runs": items})
		return fakeResponse{Status: 200, Body: raw}
	}
	external := &fakeExternal{responses: map[string]fakeResponse{
		"search_repositories acme/mewla": {Status: 200, Body: repoMeta("acme/mewla")},
		"list_issues acme/mewla":         {Status: 200, Body: []byte(`{"issues":[]}`)},
		"list_pull_requests acme/mewla":  {Status: 200, Body: []byte("[]")},
	}, linear: map[string]string{}}
	collector.external = external
	return collector, store, external, runs, run
}

func setJobs(external *fakeExternal, runID int, jobs ...map[string]any) {
	raw, _ := json.Marshal(map[string]any{"total_count": len(jobs), "jobs": jobs})
	external.responses[fmt.Sprintf("list_workflow_jobs acme/mewla %d", runID)] = fakeResponse{Status: 200, Body: raw}
}

func goodJob(name string) map[string]any {
	return map[string]any{"name": name, "status": "completed", "conclusion": "success", "runner_id": 7, "runner_name": "GitHub Actions 7",
		"steps": []any{map[string]any{"name": "Run", "conclusion": "success"}}}
}

// neverAcquired is the job as the API gave it: cancelled, no runner, no steps.
func neverAcquired(name string) map[string]any {
	return map[string]any{"name": name, "status": "completed", "conclusion": "cancelled", "runner_id": 0, "runner_name": "", "steps": []any{}}
}

func TestCIRunNobodyCouldStartRaisesNothingUrgent(t *testing.T) {
	collector, store, external, runs, run := ciCapacityRig(t)
	external.responses["actions_list acme/mewla"] = runs(run("CI", 46507170449, "failure", 3*time.Hour, 1))
	setJobs(external, 46507170449, goodJob("Daemon (Go, Linux)"), goodJob("UI"), neverAcquired("Daemon (Go, macOS)"))
	collector.Collect(context.Background(), []string{SourceExternal}, true)

	if failed := store.Signals(Filter{Kind: kindCIFailed}); len(failed) != 0 {
		t.Fatalf("a run that never got a runner was recorded as failed: %+v", failed)
	}
	if red := store.Problems(Filter{Kind: RuleCIRed}); len(red) != 0 {
		t.Fatalf("CI is red: %+v", red)
	}
	waiting := store.Problems(Filter{Kind: RuleCIWaiting})
	if len(waiting) != 1 || !waiting[0].Active || waiting[0].Severe {
		t.Fatalf("waiting problems = %+v", waiting)
	}
	if urgent(waiting[0], time.Now()) {
		t.Fatal("a wait for a runner is urgent")
	}
}

func TestCIShortWaitForRunnerSaysNothing(t *testing.T) {
	collector, store, external, runs, run := ciCapacityRig(t)
	external.responses["actions_list acme/mewla"] = runs(run("CI", 1, "failure", 20*time.Minute, 1))
	setJobs(external, 1, goodJob("UI"), neverAcquired("Daemon (Go, macOS)"))
	collector.Collect(context.Background(), []string{SourceExternal}, true)
	if problems := store.Problems(Filter{}); len(problems) != 0 {
		t.Fatalf("problems after a short wait: %+v", problems)
	}
}

func TestCIRunWithAJobThatRanAndFailedIsStillRed(t *testing.T) {
	collector, store, external, runs, run := ciCapacityRig(t)
	external.responses["actions_list acme/mewla"] = runs(run("CI", 2, "failure", 3*time.Hour, 1))
	failed := goodJob("UI")
	failed["conclusion"] = "failure"
	setJobs(external, 2, failed, neverAcquired("Daemon (Go, macOS)"))
	collector.Collect(context.Background(), []string{SourceExternal}, true)

	red := store.Problems(Filter{Kind: RuleCIRed})
	if len(red) != 1 || !red[0].Active || !red[0].Severe || !urgent(red[0], time.Now()) {
		t.Fatalf("red problems = %+v", red)
	}
	if waiting := store.Problems(Filter{Kind: RuleCIWaiting}); len(waiting) != 0 {
		t.Fatalf("a failed run also said waiting: %+v", waiting)
	}
}

func TestCICancelledJobThatRanIsAFailureAndUnreadableJobsStayRed(t *testing.T) {
	collector, store, external, runs, run := ciCapacityRig(t)
	external.responses["actions_list acme/mewla"] = runs(run("CI", 3, "failure", 3*time.Hour, 1), run("Pages", 4, "failure", 3*time.Hour, 1))
	cancelled := neverAcquired("Daemon (Go, macOS)")
	cancelled["runner_name"] = "GitHub Actions 9"
	setJobs(external, 3, cancelled) // started on a runner, then cancelled: it ran
	// Run 4's jobs cannot be read at all.
	collector.Collect(context.Background(), []string{SourceExternal}, true)
	if red := store.Problems(Filter{Kind: RuleCIRed}); len(red) != 2 {
		t.Fatalf("red problems = %+v", red)
	}
}

func TestCIWaitingClearsWhenTheRerunGoesGreen(t *testing.T) {
	collector, store, external, runs, run := ciCapacityRig(t)
	external.responses["actions_list acme/mewla"] = runs(run("Warm native build caches", 46511560962, "failure", 3*time.Hour, 1))
	setJobs(external, 46511560962, neverAcquired("Release macOS terminal engine"))
	collector.Collect(context.Background(), []string{SourceExternal}, true)
	if waiting := store.Problems(Filter{Kind: RuleCIWaiting}); len(waiting) != 1 || !waiting[0].Active {
		t.Fatalf("waiting problems = %+v", waiting)
	}

	// Attempt 2 is queued (not completed, so not listed), then runs and passes.
	external.responses["actions_list acme/mewla"] = runs(
		run("Warm native build caches", 46511560962, "failure", 3*time.Hour, 1),
		run("Warm native build caches", 46511560962, "success", time.Minute, 2))
	collector.Collect(context.Background(), []string{SourceExternal}, true)
	waiting := store.Problems(Filter{Kind: RuleCIWaiting})
	if len(waiting) != 1 || waiting[0].Active {
		t.Fatalf("after the re-run went green: %+v", waiting)
	}
	if red := store.Problems(Filter{Kind: RuleCIRed}); len(red) != 0 {
		t.Fatalf("CI is red after a green re-run: %+v", red)
	}
}

func TestCIWaitingThenRealFailureIsRedNotWaiting(t *testing.T) {
	collector, store, external, runs, run := ciCapacityRig(t)
	external.responses["actions_list acme/mewla"] = runs(run("CI", 5, "failure", 4*time.Hour, 1))
	setJobs(external, 5, neverAcquired("Daemon (Go, macOS)"))
	collector.Collect(context.Background(), []string{SourceExternal}, true)

	external.responses["actions_list acme/mewla"] = runs(run("CI", 5, "failure", 4*time.Hour, 1), run("CI", 6, "failure", time.Hour, 1))
	collector.Collect(context.Background(), []string{SourceExternal}, true)
	if red := store.Problems(Filter{Kind: RuleCIRed}); len(red) != 1 || !red[0].Active {
		t.Fatalf("red problems = %+v", red)
	}
	if waiting := store.Problems(Filter{Kind: RuleCIWaiting}); len(waiting) != 1 || waiting[0].Active {
		t.Fatalf("waiting should have closed: %+v", waiting)
	}
}

func mustRuns(items ...any) fakeResponse {
	raw, _ := json.Marshal(map[string]any{"workflow_runs": items})
	return fakeResponse{Status: 200, Body: raw}
}

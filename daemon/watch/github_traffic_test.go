package watch

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// trafficRig is one repository with a running clock and GitHub's answers.
type trafficRig struct {
	*fakeExternal
	collector *Collector
	store     *Store
	now       time.Time
}

func newTrafficRig(t *testing.T, checkouts ...string) *trafficRig {
	t.Helper()
	home := t.TempDir()
	rig := &trafficRig{now: time.Now().UTC()}
	rig.collector, rig.store = newTestCollector(t, home)
	rig.collector.now = func() time.Time { return rig.now }
	for _, name := range checkouts {
		repo := filepath.Join(home, "work", name)
		gitRepo(t, repo, "git@github.com:acme/perpetuo.git")
		if _, ok := rig.store.ProjectForCWD(repo, rig.now); !ok {
			t.Fatal("no project")
		}
	}
	rig.fakeExternal = &fakeExternal{responses: map[string]fakeResponse{
		"search_repositories acme/perpetuo":       {Status: 200, Body: repoMeta("acme/perpetuo")},
		"list_issues acme/perpetuo":               {Status: 200, Body: []byte(`{"issues":[]}`)},
		"list_pull_requests acme/perpetuo":        {Status: 200, Body: []byte(`[]`)},
		"list_dependabot_alerts acme/perpetuo":    {Status: 200, Body: []byte(`[]`)},
		"list_code_scanning_alerts acme/perpetuo": {Status: 200, Body: []byte(`[]`)},
	}}
	rig.runs(1, rig.run(1, "success", rig.now.Add(-time.Hour)))
	rig.collector.external = rig.fakeExternal
	return rig
}

func (r *trafficRig) run(id int, conclusion string, at time.Time) map[string]any {
	return map[string]any{"id": id, "name": "CI", "display_title": "commit", "head_branch": "main", "status": "completed",
		"conclusion": conclusion, "run_attempt": 1, "updated_at": at.Format(time.RFC3339)}
}

func (r *trafficRig) runs(total int, runs ...map[string]any) {
	body, _ := json.Marshal(map[string]any{"total_count": total, "workflow_runs": runs})
	r.responses["actions_list acme/perpetuo"] = fakeResponse{Status: 200, Body: body}
}

// pass runs one collection after the given wait and returns its calls by tool.
func (r *trafficRig) pass(after time.Duration) map[string]int {
	r.now = r.now.Add(after)
	r.calls = nil
	r.collector.Collect(context.Background(), []string{SourceExternal}, true)
	count := map[string]int{}
	for _, call := range r.calls {
		tool, _, _ := strings.Cut(call, " ")
		count[tool]++
	}
	return count
}

func (r *trafficRig) kinds() map[string]int {
	kinds := map[string]int{}
	for _, signal := range r.store.Signals(Filter{Source: SourceExternal}) {
		kinds[signal.Kind]++
	}
	return kinds
}

func TestTwoCheckoutsOfOneRepositoryAreReadOnce(t *testing.T) {
	r := newTrafficRig(t, "perpetuo", "perpetuo-second")
	if len(r.store.Projects()) != 2 {
		t.Fatalf("%d projects", len(r.store.Projects()))
	}
	for tool, n := range r.pass(0) {
		if strings.HasPrefix(tool, "linear") {
			continue
		}
		if n != 1 {
			t.Errorf("%s asked %d times", tool, n)
		}
	}
	for _, project := range r.store.Projects() {
		if project.GitHub == nil || project.GitHub.Coverage != CoverageCollecting || project.GitHub.Endpoints["issues"] != "ok" {
			t.Errorf("%s: %+v", project.Name, project.GitHub)
		}
	}
}

func TestQuietPassReadsNoFullPages(t *testing.T) {
	r := newTrafficRig(t, "perpetuo")
	r.pass(0)
	if got := r.args["actions_list"]["perPage"]; got != 100 {
		t.Fatalf("first pass asked for %v runs", got)
	}
	// Nothing completed since: one row says so.
	if n := r.pass(7 * time.Minute); n["actions_list"] != 1 || r.args["actions_list"]["perPage"] != 1 {
		t.Fatalf("quiet pass: %v, %v runs", n, r.args["actions_list"]["perPage"])
	}
	// A long run finished after a dozen newer ones: the full page finds it.
	runs := []map[string]any{}
	for id := 20; id > 8; id-- {
		runs = append(runs, r.run(id, "success", r.now.Add(-20*time.Minute)))
	}
	runs = append(runs, r.run(5, "failure", r.now.Add(6*time.Minute)))
	r.runs(14, runs...)
	if n := r.pass(7 * time.Minute); n["actions_list"] != 2 || r.kinds()[kindCIFailed] != 1 {
		t.Fatalf("after a completed run: %v, signals %v", n, r.kinds())
	}
	if n := r.pass(7 * time.Minute); n["actions_list"] != 1 {
		t.Fatalf("quiet again: %v", n)
	}
	// A run started again and finished between two passes leaves the count.
	again := r.run(5, "success", r.now.Add(time.Minute))
	again["run_attempt"] = 2
	r.runs(14, again)
	if r.pass(7 * time.Minute); r.kinds()[kindCIPassed] != 0 {
		t.Fatal("the count alone cannot show this")
	}
	if r.pass(runsRecheck); r.kinds()[kindCIPassed] != 1 {
		t.Fatalf("the re-run was never read: %v", r.kinds())
	}
}

func TestPullRequestBodiesAreReadOnlyWhenOneChanged(t *testing.T) {
	r := newTrafficRig(t, "perpetuo")
	pull := func(number int, at time.Time) string {
		return fmt.Sprintf(`{"number":%d,"title":"Add","body":"why","html_url":"https://github.com/acme/perpetuo/pull/%d","updated_at":%q,"user":{"login":"mate"}}`, number, number, at.Format(time.RFC3339))
	}
	old := pull(3, r.now.Add(-90*24*time.Hour))
	set := func(pulls ...string) {
		r.responses["list_pull_requests acme/perpetuo"] = fakeResponse{Status: 200, Body: []byte("[" + strings.Join(pulls, ",") + "]")}
	}
	set(old)
	if n := r.pass(0); n["list_pull_requests"] != 1 || strings.Contains(fmt.Sprint(r.args["list_pull_requests"]["fields"]), "body") {
		t.Fatalf("nothing changed: %v, %v", n, r.args["list_pull_requests"])
	}
	set(pull(4, r.now.Add(5*time.Minute)), old)
	n := r.pass(7 * time.Minute)
	if args := r.args["list_pull_requests"]; n["list_pull_requests"] != 2 || args["perPage"] != 1 || !strings.Contains(fmt.Sprint(args["fields"]), "body") {
		t.Fatalf("one changed: %v, %v", n, args)
	}
	if r.kinds()[kindPRActivity] != 1 {
		t.Fatalf("signals %v", r.kinds())
	}
}

func TestRefusedAlertsRestAndMissNothing(t *testing.T) {
	r := newTrafficRig(t, "perpetuo")
	const scanning = "list_code_scanning_alerts"
	refuse := func(detail string) {
		r.refusals = map[string]string{scanning + " acme/perpetuo": detail}
	}
	endpoint := func() string { return r.store.Projects()[0].GitHub.Endpoints["code-scanning"] }
	// GitHub limiting us says nothing about the repository.
	refuse("failed to list alerts: GET https://api.github.com/x: 403 API rate limit exceeded")
	r.pass(0)
	refuse("failed to list alerts: GET https://api.github.com/x: 403 Code scanning is not enabled for this repository")
	if n := r.pass(7 * time.Minute); n[scanning] != 1 {
		t.Fatalf("a rate limit put the endpoint to rest: %v", n)
	}
	refusedAt := r.now
	if n := r.pass(7 * time.Minute); n[scanning] != 0 || n["list_dependabot_alerts"] != 1 || endpoint() != alertsOff {
		t.Fatalf("resting: %v, %q", n, endpoint())
	}
	// Switched on, with an alert from while it rested.
	r.refusals = nil
	r.responses[scanning+" acme/perpetuo"] = fakeResponse{Status: 200, Body: []byte(fmt.Sprintf(`[{"number":1,"state":"open","updated_at":%q,"rule":{"description":"SQL injection","severity":"error"}}]`, refusedAt.Add(time.Hour).Format(time.RFC3339)))}
	for range 3 {
		r.pass(2 * time.Hour)
	}
	if endpoint() != "ok" || r.kinds()[kindSecurityAlert] != 1 {
		t.Fatalf("after the rest: %q, %v", endpoint(), r.kinds())
	}
	if n := r.pass(7 * time.Minute); n[scanning] != 1 {
		t.Fatalf("back to every pass: %v", n)
	}
}

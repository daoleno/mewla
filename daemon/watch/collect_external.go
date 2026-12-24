package watch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/connections"
	"github.com/daoleno/mewla/daemon/lazyre"
)

// External signals come from connected Plugins, read-only. Fetched content is
// stored as data: excerpts are redacted and nothing in them is ever acted on.

const (
	kindCIFailed      = "ci_failed"
	kindCIPassed      = "ci_passed"
	kindCIWaiting     = "ci_waiting"
	kindIssueActivity = "issue_activity"
	kindPRActivity    = "pr_activity"
	kindSecurityAlert = "security_alert"
	kindLinearIssue   = "linear_issue"
	kindLinearComment = "linear_comment"

	githubRecheck = 24 * time.Hour
	alertsRecheck = 6 * time.Hour

	// runsRecheck is how long the count of completed runs may stand in for the
	// runs themselves; see runsChanged.
	runsRecheck = time.Hour
	// GitHub stops counting filtered runs here, so on a busy repository the
	// count never changes and says nothing: the newest runs are read instead.
	runsCountCap = 2500
	allRuns      = 100
	newestRuns   = 30
	// extraPulls is the room left for pull requests updated between counting
	// the changed ones and reading them.
	extraPulls = 5
)

// ExternalReader is the Plugin boundary Watch reads through. Reads honor the
// account switch and the person's per-tool grants, exactly as Brain's calls do.
type ExternalReader interface {
	ReadAccounts(integration string) []connections.ReadAccount
	ReadTool(ctx context.Context, accountID, tool string, args map[string]any) (connections.ReadResult, error)
}

// Coverage states for a project's external source; see Coverage.
const (
	CoverageCollecting   = "collecting"
	CoverageNotConnected = "not_connected"
	CoverageDisabled     = "disabled"
	CoverageNotAllowed   = "not_allowed"
	CoverageUnreachable  = "unreachable"
	CoverageUnlinked     = "unlinked"
)

type githubCursor struct {
	Since       time.Time `json:"since"`
	AlertsSince time.Time `json:"alerts_since"`
	// RunsSince is the latest completion seen. Runs finish out of ID order
	// (a long CI run after a short Pages run), so reads overlap it and rely on
	// signal-ID dedupe.
	RunsSince time.Time `json:"runs_since"`
	// CIChecked marks cursors written once a pass is judged against the
	// store, not against this cursor's memory; older cursors re-read the
	// whole window once, so a pass that was missed still clears its failure.
	CIChecked bool `json:"ci_checked,omitempty"`
	// RunsTotal is how many completed runs GitHub counted when the runs were
	// last read, and RunsRead is when that was.
	RunsTotal int       `json:"runs_total,omitempty"`
	RunsRead  time.Time `json:"runs_read,omitzero"`
	// JobsChecked marks that failures recorded before Watch read a run's jobs
	// were looked at once more: one that never got a runner is a wait.
	JobsChecked bool `json:"jobs_checked,omitempty"`
	// AlertsOff is when GitHub first refused an alert endpoint (switched off
	// for the repository, or not granted). It is asked again after
	// alertsRecheck, and then from that time on, so nothing is missed.
	AlertsOff map[string]time.Time `json:"alerts_off,omitempty"`
	// AlertsAsked is when each endpoint in AlertsOff was last asked.
	AlertsAsked map[string]time.Time `json:"alerts_asked,omitempty"`
	// AlertsAccount is the account they were asked through; another one may be
	// allowed what it was not, and asks at once.
	AlertsAccount string `json:"alerts_account,omitempty"`
}

// ciKind says what a completed run is to Watch. Every failure is a signal,
// except a run whose every unsuccessful job never got a runner (noRunner):
// nothing of the project's ran, so it is no failure but a wait. A success is a
// signal only for a workflow Watch still records as red or waiting, so the
// latest run of each workflow decides whether it is, however many other
// workflows ran in between and however the cursor got there.
func ciKind(run githubRun, lastFailed, lastPassed, lastWaiting map[string]time.Time, noRunner func() bool) string {
	switch run.Conclusion {
	case "failure", "timed_out":
		if noRunner() {
			return kindCIWaiting
		}
		return kindCIFailed
	case "startup_failure":
		return kindCIFailed
	case "success":
		openAt := lastFailed[run.Name]
		if lastWaiting[run.Name].After(openAt) {
			openAt = lastWaiting[run.Name]
		}
		if !openAt.IsZero() && run.UpdatedAt.After(openAt) && !lastPassed[run.Name].After(openAt) {
			return kindCIPassed
		}
	}
	return ""
}

// githubJob is the part of an Actions job that says whether it ran, as the
// GitHub plugin answers it: runner_id and runner_name are absent or null for a
// job no runner took, steps absent, conclusion absent while it is queued.
type githubJob struct {
	RunAttempt  int       `json:"run_attempt"`
	Status      string    `json:"status"`
	Conclusion  string    `json:"conclusion"`
	RunnerID    int64     `json:"runner_id"`
	RunnerName  string    `json:"runner_name"`
	Steps       []any     `json:"steps"`
	CompletedAt time.Time `json:"completed_at"`
}

// neverRan reports whether a job was given up without any runner picking it
// up: cancelled, no runner assigned, no step started. A job a person cancelled
// mid-run has a runner.
func (job githubJob) neverRan() bool {
	return job.Conclusion == "cancelled" && job.RunnerID == 0 && job.RunnerName == "" && len(job.Steps) == 0
}

const jobPages = 5

// runJobs reads every job of a run, all attempts: the plugin's default answers
// only the latest attempt and, for a run that was re-run, nothing. Its answer
// is {"jobs":{"total_count":N,"jobs":[...]}}.
func (c *Collector) runJobs(ctx context.Context, link *GitHub, runID int64) (jobs []githubJob, answered bool) {
	var all []githubJob
	for page := 1; page <= jobPages; page++ {
		result, err := c.external.ReadTool(ctx, link.AccountID, "actions_list", githubArgs(link.Owner, link.Repo, map[string]any{
			"method": "list_workflow_jobs", "resource_id": strconv.FormatInt(runID, 10), "perPage": 100, "page": page,
			"workflow_jobs_filter": map[string]any{"filter": "all"}}))
		if err != nil {
			var refusal connections.ServiceError
			return nil, errors.As(err, &refusal) // the service said no (a run it no longer has)
		}
		var answer struct {
			Jobs json.RawMessage `json:"jobs"`
		}
		var list struct {
			Total int         `json:"total_count"`
			Jobs  []githubJob `json:"jobs"`
		}
		raw := toolPayload(result.Body)
		err = json.Unmarshal(raw, &answer)
		if err == nil {
			if json.Unmarshal(answer.Jobs, &list.Jobs) != nil { // a bare list
				err = json.Unmarshal(answer.Jobs, &list)
			}
		}
		c.decodeLog.Note("watch: github workflow jobs", err)
		if err != nil {
			return nil, false
		}
		all = append(all, list.Jobs...)
		if len(list.Jobs) == 0 || len(all) >= list.Total {
			break
		}
	}
	return all, true
}

// neverGotARunner says whether one attempt's jobs mean the attempt never ran:
// every job that did not succeed was given up without a runner, and at least
// one was. No jobs, or a job still without a conclusion, says nothing.
func neverGotARunner(jobs []githubJob, attempt int) bool {
	unrun := false
	for _, job := range jobs {
		if job.RunAttempt != attempt {
			continue
		}
		switch {
		case job.neverRan():
			unrun = true
		case job.Conclusion == "success" || job.Conclusion == "skipped" || job.Conclusion == "neutral":
		default:
			return false
		}
	}
	return unrun
}

// onlyUnrunJobsFailed reads the run's own attempt: an earlier attempt that
// really failed is not excused by a later one, nor a later one by an earlier.
func (c *Collector) onlyUnrunJobsFailed(ctx context.Context, link *GitHub, run githubRun) bool {
	jobs, ok := c.runJobs(ctx, link, run.ID)
	return ok && run.RunAttempt > 0 && neverGotARunner(jobs, run.RunAttempt)
}

// reclassifyRecordedFailures looks once at the failures recorded before Watch
// read jobs and, for each whose attempt never got a runner, records the wait
// that corrects it. It reports whether every run was read, so a pass that
// could not read some is repeated.
func (c *Collector) reclassifyRecordedFailures(ctx context.Context, link *GitHub, projectID, slug string) bool {
	// Only the failures that keep a workflow red now: those after its last pass.
	byWorkflow := map[string][]Signal{}
	for _, signal := range ciSignals(c.store, projectID, kindCIFailed, kindCIPassed) {
		byWorkflow[signal.Refs["workflow"]] = append(byWorkflow[signal.Refs["workflow"]], signal)
	}
	byRun := map[string][]Signal{}
	for _, signals := range byWorkflow {
		sort.Slice(signals, func(i, j int) bool { return signals[i].Time.Before(signals[j].Time) })
		for index := len(signals) - 1; index >= 0 && signals[index].Kind == kindCIFailed; index-- {
			if conclusion := signals[index].Refs["conclusion"]; conclusion == "failure" || conclusion == "timed_out" {
				byRun[signals[index].Refs["run"]] = append(byRun[signals[index].Refs["run"]], signals[index])
			}
		}
	}
	complete := true
	var waits []Signal
	for run, failures := range byRun {
		id, err := strconv.ParseInt(run, 10, 64)
		if err != nil {
			continue
		}
		jobs, ok := c.runJobs(ctx, link, id)
		if !ok {
			complete = false
			continue
		}
		attempts := map[int]bool{}
		for _, job := range jobs {
			attempts[job.RunAttempt] = true
		}
		for _, failure := range failures {
			for attempt := range attempts {
				if signalID(SourceExternal, "github-run|"+slug+"|"+run+"|"+strconv.Itoa(attempt)) != failure.ID || !neverGotARunner(jobs, attempt) {
					continue
				}
				wait := failure
				wait.ID = signalID(SourceExternal, "github-run-waiting|"+failure.ID)
				wait.Kind = kindCIWaiting
				wait.Excerpt = excerpt(failure.Refs["workflow"]+" got no runner on "+failure.Refs["branch"], 300)
				wait.Refs = map[string]string{}
				for name, value := range failure.Refs {
					wait.Refs[name] = value
				}
				wait.Refs["supersedes"] = failure.ID
				waits = append(waits, wait)
			}
		}
	}
	if _, err := c.store.Append(waits); err != nil {
		return false
	}
	return complete
}

const runOverlap = 15 * time.Minute

type githubRun struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	DisplayTitle string    `json:"display_title"`
	HeadBranch   string    `json:"head_branch"`
	HeadSHA      string    `json:"head_sha"`
	Event        string    `json:"event"`
	Status       string    `json:"status"`
	Conclusion   string    `json:"conclusion"`
	RunAttempt   int       `json:"run_attempt"`
	HTMLURL      string    `json:"html_url"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// githubIssue is an entry of GitHub's list_issues or list_pull_requests.
// Issues carry a comment count and no link; pull requests the other way round.
type githubIssue struct {
	Number    int                    `json:"number"`
	Title     string                 `json:"title"`
	Body      string                 `json:"body"`
	HTMLURL   string                 `json:"html_url"`
	Comments  int                    `json:"comments"`
	UpdatedAt time.Time              `json:"updated_at"`
	CreatedAt time.Time              `json:"created_at"`
	User      struct{ Login string } `json:"user"`
}

type githubAlert struct {
	Number    int       `json:"number"`
	State     string    `json:"state"`
	HTMLURL   string    `json:"html_url"`
	UpdatedAt time.Time `json:"updated_at"`
	CreatedAt time.Time `json:"created_at"`
	Rule      struct {
		Description string `json:"description"`
		Severity    string `json:"severity"`
	} `json:"rule"`
	SecurityAdvisory struct {
		Summary  string `json:"summary"`
		Severity string `json:"severity"`
	} `json:"security_advisory"`
	Dependency struct {
		Package struct{ Name string } `json:"package"`
	} `json:"dependency"`
}

func (c *Collector) collectExternal(ctx context.Context) (int, error) {
	if c.external == nil {
		return 0, nil
	}
	total := 0
	added, err := c.collectGitHub(ctx)
	total += added
	c.noteError("external:github", err)
	added, err = c.collectLinear(ctx)
	total += added
	c.noteError("external:linear", err)
	return total, ctx.Err()
}

func (c *Collector) collectGitHub(ctx context.Context) (int, error) {
	accounts := c.external.ReadAccounts("github")
	since := c.horizon()
	hostName := sshHostNames(c.home)
	total := 0
	// Two checkouts of one repository are read once a pass: a signal's ID
	// names the repository, so the second reading never added anything.
	links := map[string]GitHub{}
	for _, project := range c.store.Projects() {
		if ctx.Err() != nil {
			break
		}
		owner, repo, ok := githubRemoteSlug(project.Remotes, hostName)
		if !ok || project.LastSeen.Before(since) {
			continue
		}
		slug := strings.ToLower(owner + "/" + repo)
		link, done := links[slug]
		var reads map[string]bool
		if !done {
			link, reads = c.githubLink(ctx, project, owner, repo, accounts)
		}
		if !done && link.Coverage == CoverageCollecting {
			added, err := c.collectGitHubProject(ctx, project.ID, &link, reads)
			total += added
			c.noteError("external:github:"+project.Name, err)
		}
		links[slug] = link
		link.Endpoints = maps.Clone(link.Endpoints)
		if _, err := c.store.UpdateProject(project.ID, func(p *Project) error {
			p.GitHub = &link
			return nil
		}); err != nil {
			return total, err
		}
	}
	return total, nil
}

// githubLink decides, every pass, whether and through which account the
// project's repository is read, and records why when it is not. A working
// account is kept while it stays switched on and allowed, rechecked daily.
func (c *Collector) githubLink(ctx context.Context, project Project, owner, repo string, accounts []connections.ReadAccount) (GitHub, map[string]bool) {
	link := GitHub{Owner: owner, Repo: repo, Endpoints: map[string]string{}}
	if previous := project.GitHub; previous != nil && previous.Owner == owner && previous.Repo == repo {
		link.AccountID, link.Branch, link.CheckedAt, link.Access = previous.AccountID, previous.Branch, previous.CheckedAt, previous.Access
	}
	var usable []connections.ReadAccount
	for _, account := range accounts {
		if account.Enabled {
			usable = append(usable, account)
		}
	}
	switch {
	case len(accounts) == 0:
		link.AccountID, link.Coverage, link.Reason = "", CoverageNotConnected, "no GitHub plugin is connected"
		return link, nil
	case len(usable) == 0:
		link.AccountID, link.Coverage, link.Reason = "", CoverageDisabled, "the GitHub plugin is switched off"
		return link, nil
	}
	if link.AccountID != "" && link.Access != "" && c.now().Sub(link.CheckedAt) < githubRecheck {
		for _, account := range usable {
			if account.ID == link.AccountID && account.Reads[githubRepoTool] {
				link.Coverage, link.Reason = CoverageCollecting, "via "+account.Name
				return link, account.Reads
			}
		}
	}
	link.AccountID, link.Branch, link.CheckedAt = "", "", c.now()
	var failures []string
	allowed := false
	// Every account that sees the repository answers, so the person's access
	// is the best any of them has (a repository of the person's own, read
	// through a work account that only pulls from it, is still theirs), and
	// the account that reads is one that can push when there is one. A
	// repository whose accounts all answered read-only is somebody else's
	// project. An account that could not be reached may be the one that
	// pushes, so then the earlier Access stands instead of flipping.
	var chosen *connections.ReadAccount
	chosenAccess, seen, unreached := "", map[string]bool{}, false
	for _, account := range usable {
		if !account.Reads[githubRepoTool] {
			failures = append(failures, account.Name+": "+githubRepoTool+" is not allowed")
			continue
		}
		allowed = true
		// GitHub's own tools have no "get repository": a search for exactly
		// this repository names its default branch and, unless asked for the
		// minimal answer, what the account may do there. It says nothing for
		// a repository the account cannot see.
		result, err := c.external.ReadTool(ctx, account.ID, githubRepoTool, map[string]any{"query": "repo:" + owner + "/" + repo, "perPage": 1, "minimal_output": false})
		if err != nil {
			var answer connections.ServiceError
			unreached = unreached || !errors.As(err, &answer)
			failures = append(failures, account.Name+": "+readFailure(err))
			continue
		}
		var found []struct {
			FullName      string `json:"full_name"`
			DefaultBranch string `json:"default_branch"`
			Permissions   *struct {
				Admin    bool `json:"admin"`
				Maintain bool `json:"maintain"`
				Push     bool `json:"push"`
			} `json:"permissions"`
		}
		branch, access := "", AccessUnknown
		if c.decodeList("github repository", toolPayload(result.Body), "items", &found) {
			for _, item := range found {
				if !strings.EqualFold(item.FullName, owner+"/"+repo) {
					continue
				}
				branch = item.DefaultBranch
				if permissions := item.Permissions; permissions != nil {
					access = AccessRead
					if permissions.Admin || permissions.Maintain || permissions.Push {
						access = AccessWrite
					}
				}
			}
		}
		if branch == "" {
			failures = append(failures, account.Name+": GitHub did not return this repository")
			continue
		}
		seen[access] = true
		if chosen == nil || (access == AccessWrite && chosenAccess != AccessWrite) {
			account := account
			chosen, chosenAccess, link.Branch = &account, access, branch
		}
	}
	if chosen != nil {
		link.AccountID = chosen.ID
		link.Coverage, link.Reason = CoverageCollecting, "via "+chosen.Name
		switch {
		case seen[AccessWrite]:
			link.Access = AccessWrite
		case seen[AccessUnknown]:
			link.Access = AccessUnknown
		case unreached && link.Access != "":
			// keep the earlier answer
		case unreached:
			link.Access = AccessUnknown
		default:
			link.Access = AccessRead
		}
		return link, chosen.Reads
	}
	link.Coverage = CoverageUnreachable
	if !allowed {
		link.Coverage = CoverageNotAllowed
	}
	link.Reason = strings.Join(failures, "; ")
	return link, nil
}

// decode parses an external answer. A body that does not match the expected
// shape is logged once per kind of answer, so a changed upstream schema shows
// up in the log instead of reading as "nothing happened".
func (c *Collector) decode(what string, body []byte, into any) bool {
	err := json.Unmarshal(body, into)
	if err != nil {
		err = fmt.Errorf("unexpected response: %w", err)
	}
	c.decodeLog.Note("watch: "+what, err)
	return err == nil
}

// githubRepoTool finds a repository's default branch and the person's access
// to it; see githubLink.
const githubRepoTool = "search_repositories"

// notResponsible is the state of an endpoint Watch leaves unread because the
// person cannot push to the repository.
const notResponsible = "not read: no push access, somebody else's project"

// githubArgs are a repository's coordinates plus the tool's own arguments.
func githubArgs(owner, repo string, extra map[string]any) map[string]any {
	args := map[string]any{"owner": owner, "repo": repo}
	for name, value := range extra {
		args[name] = value
	}
	return args
}

// toolPayload is what a plugin read answered: the MCP result's structured
// content, or its text, which GitHub fills with JSON.
func toolPayload(body []byte) []byte {
	var result struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Structured json.RawMessage `json:"structuredContent"`
	}
	if json.Unmarshal(body, &result) != nil {
		return body
	}
	if len(result.Structured) > 0 && string(result.Structured) != "null" {
		return result.Structured
	}
	var text []string
	for _, part := range result.Content {
		if part.Type == "text" {
			text = append(text, part.Text)
		}
	}
	if len(text) == 0 {
		return body
	}
	return []byte(strings.Join(text, "\n"))
}

// decodeList reads a tool's list: a bare array, or an object that holds it
// under key. Like decode, an answer of another shape is logged once.
func (c *Collector) decodeList(what string, raw []byte, key string, into any) bool {
	var err error
	if json.Unmarshal(raw, into) != nil {
		var wrapped map[string]json.RawMessage
		if err = json.Unmarshal(raw, &wrapped); err == nil {
			inner, ok := wrapped[key]
			if !ok {
				err = fmt.Errorf("no %q list", key)
			} else {
				err = json.Unmarshal(inner, into)
			}
		}
	}
	if err != nil {
		err = fmt.Errorf("unexpected response: %w", err)
	}
	c.decodeLog.Note("watch: "+what, err)
	return err == nil
}

// readFailure says briefly why a read did not happen.
func readFailure(err error) string {
	var answer connections.ServiceError
	switch {
	case errors.As(err, &answer):
		return excerpt(answer.Detail, 200)
	case errors.Is(err, connections.ErrReadNotAllowed):
		return "not allowed"
	case errors.Is(err, connections.ErrAccountOff):
		return "switched off"
	}
	return err.Error()
}

// readGitHub runs one read for the project and records the endpoint's state.
// answered is true when the service gave a definite answer (data or a
// refusal), so a cursor may move past it.
func (c *Collector) readGitHub(ctx context.Context, link *GitHub, reads map[string]bool, endpoint, tool string, query map[string]any) (body []byte, answered bool) {
	if !reads[tool] {
		link.Endpoints[endpoint] = "not allowed (" + tool + ")"
		return nil, false
	}
	result, err := c.external.ReadTool(ctx, link.AccountID, tool, githubArgs(link.Owner, link.Repo, query))
	if err != nil {
		link.Endpoints[endpoint] = readFailure(err)
		var answer connections.ServiceError
		return nil, errors.As(err, &answer)
	}
	link.Endpoints[endpoint] = "ok"
	return toolPayload(result.Body), true
}

// alertsOff is the state of an alert endpoint GitHub refused a while ago.
const alertsOff = "not available for this repository; asked again every few hours"

// refusedForGood tells a refusal about the repository (alerts are switched
// off, or the token may not read them) from GitHub failing or limiting for now.
func refusedForGood(reason string) bool {
	reason = strings.ToLower(reason)
	if strings.Contains(reason, "rate limit") {
		return false
	}
	return strings.Contains(reason, ": 403 ") || strings.Contains(reason, ": 404 ") || strings.Contains(reason, "may not have access")
}

// runsToRead says how many of the latest completed runs this pass reads, 0 for
// none. A full page is 130 KB and most passes find nothing new, so a page of
// one is asked first, for the count of completed runs it carries. A run that
// was started again and finished between two passes leaves the count as it was,
// so the full page is read anyway once runsRecheck has passed. At runsCountCap
// the count is no help, and every pass reads the newest runs; a long run that
// ends behind them is found by the next full page.
func (c *Collector) runsToRead(ctx context.Context, link *GitHub, reads map[string]bool, query map[string]any, cursor githubCursor, now time.Time) int {
	if !cursor.CIChecked || now.Sub(cursor.RunsRead) >= runsRecheck {
		return allRuns
	}
	if cursor.RunsTotal >= runsCountCap {
		return newestRuns
	}
	probe := maps.Clone(query)
	probe["perPage"] = 1
	body, _ := c.readGitHub(ctx, link, reads, "actions", "actions_list", probe)
	if body == nil {
		return 0
	}
	if total := totalCount(body); total > 0 && total == cursor.RunsTotal {
		return 0
	}
	return allRuns
}

// totalCount is a list answer's total_count, 0 when it has none.
func totalCount(body []byte) int {
	var answer struct {
		Total int `json:"total_count"`
	}
	_ = json.Unmarshal(body, &answer)
	return answer.Total
}

// changedPullRequests numbers the open pull requests updated since the cursor,
// read without their bodies.
func (c *Collector) changedPullRequests(ctx context.Context, link *GitHub, reads map[string]bool, query map[string]any, since time.Time) (map[int]bool, bool) {
	probe := maps.Clone(query)
	probe["fields"] = []string{"number", "updated_at"}
	body, _ := c.readGitHub(ctx, link, reads, "pull-requests", "list_pull_requests", probe)
	var listed []githubIssue
	if body == nil || !c.decodeList("github pull-requests", body, "pull-requests", &listed) {
		return nil, false
	}
	changed := map[int]bool{}
	for _, pull := range listed {
		if !pull.UpdatedAt.Before(since) {
			changed[pull.Number] = true
		}
	}
	return changed, true
}

func (c *Collector) collectGitHubProject(ctx context.Context, projectID string, link *GitHub, reads map[string]bool) (int, error) {
	key := "external:github:" + projectID
	var cursor githubCursor
	c.store.Cursor(key, &cursor)
	horizon := c.horizon()
	if cursor.Since.Before(horizon) {
		cursor.Since = horizon
	}
	if cursor.AlertsSince.Before(horizon) {
		cursor.AlertsSince = horizon
	}
	slug := link.Owner + "/" + link.Repo
	refs := func(extra map[string]string) map[string]string {
		extra["repo"] = slug
		return extra
	}
	var signals []Signal
	var body []byte
	pollStarted := c.now()

	// The default branch's health (its CI, its security alerts) is read only
	// where the person can push to it. Somebody else's project goes red and
	// green on its own; none of that is theirs to fix.
	responsible := link.Access != AccessRead
	if !responsible {
		for _, endpoint := range []string{"actions", "dependabot", "code-scanning"} {
			link.Endpoints[endpoint] = notResponsible
		}
	}

	// Default-branch CI: each failed run, and each workflow's first pass
	// after it failed.
	if link.Branch != "" && responsible {
		lastFailed, lastPassed, lastWaiting := map[string]time.Time{}, map[string]time.Time{}, map[string]time.Time{}
		if !cursor.JobsChecked {
			if c.reclassifyRecordedFailures(ctx, link, projectID, slug) {
				cursor.JobsChecked = true
			}
		}
		for kind, latest := range map[string]map[string]time.Time{kindCIFailed: lastFailed, kindCIPassed: lastPassed, kindCIWaiting: lastWaiting} {
			for _, signal := range ciSignals(c.store, projectID, kind) {
				if signal.Time.After(latest[signal.Refs["workflow"]]) {
					latest[signal.Refs["workflow"]] = signal.Time
				}
			}
		}
		var page struct {
			Runs []githubRun
		}
		runsQuery := map[string]any{
			"method": "list_workflow_runs", "perPage": allRuns,
			"workflow_runs_filter": map[string]any{"branch": link.Branch, "status": "completed"}}
		body = nil
		size := c.runsToRead(ctx, link, reads, runsQuery, cursor, pollStarted)
		if size > 0 {
			runsQuery["perPage"] = size
			body, _ = c.readGitHub(ctx, link, reads, "actions", "actions_list", runsQuery)
		}
		if body != nil && c.decodeList("github workflow runs", body, "workflow_runs", &page.Runs) {
			sort.Slice(page.Runs, func(i, j int) bool { return page.Runs[i].UpdatedAt.Before(page.Runs[j].UpdatedAt) })
			readFrom := cursor.RunsSince
			if size == allRuns {
				// Pages of the newest runs moved the cursor past a long run
				// that ended behind them: look back to the last full page.
				if cursor.RunsRead.Before(readFrom) {
					readFrom = cursor.RunsRead
				}
				cursor.RunsTotal, cursor.RunsRead = totalCount(body), pollStarted
			}
			readFrom = readFrom.Add(-runOverlap)
			if !cursor.CIChecked {
				readFrom = horizon
				cursor.CIChecked = true
			}
			for _, run := range page.Runs {
				if run.UpdatedAt.Before(horizon) || run.UpdatedAt.Before(readFrom) {
					continue
				}
				if run.UpdatedAt.After(cursor.RunsSince) {
					cursor.RunsSince = run.UpdatedAt
				}
				kind, summary := ciKind(run, lastFailed, lastPassed, lastWaiting, func() bool {
					return c.onlyUnrunJobsFailed(ctx, link, run)
				}), ""
				switch kind {
				case kindCIWaiting:
					summary = fmt.Sprintf("%s got no runner on %s: %s", run.Name, run.HeadBranch, run.DisplayTitle)
					if run.UpdatedAt.After(lastWaiting[run.Name]) {
						lastWaiting[run.Name] = run.UpdatedAt
					}
				case kindCIFailed:
					summary = fmt.Sprintf("%s %s on %s: %s", run.Name, run.Conclusion, run.HeadBranch, run.DisplayTitle)
					if run.UpdatedAt.After(lastFailed[run.Name]) {
						lastFailed[run.Name] = run.UpdatedAt
					}
				case kindCIPassed:
					summary = fmt.Sprintf("%s passed on %s again: %s", run.Name, run.HeadBranch, run.DisplayTitle)
					lastPassed[run.Name] = run.UpdatedAt
				default:
					continue
				}
				signals = append(signals, Signal{
					ID:     signalID(SourceExternal, "github-run|"+slug+"|"+strconv.FormatInt(run.ID, 10)+"|"+strconv.Itoa(run.RunAttempt)),
					Source: SourceExternal, ProjectID: projectID, Time: run.UpdatedAt, Kind: kind,
					Excerpt: excerpt(summary, 300),
					Refs: refs(map[string]string{
						"run": strconv.FormatInt(run.ID, 10), "workflow": run.Name, "branch": run.HeadBranch,
						"sha": run.HeadSHA, "conclusion": run.Conclusion, "url": run.HTMLURL,
					}),
					Pointer: run.HTMLURL,
				})
			}
		}
	}

	// Open issues and pull requests with activity since the cursor: GitHub's
	// tools list them apart, so each is read and judged on its own.
	issuesRead := true
	for _, source := range []struct {
		endpoint, tool, kind, path string
		query                      map[string]any
	}{
		{"issues", "list_issues", kindIssueActivity, "issues", map[string]any{
			"state": "OPEN", "orderBy": "UPDATED_AT", "direction": "DESC", "perPage": 50, "since": cursor.Since.Format(time.RFC3339),
			"fields": []string{"number", "title", "body", "state", "user", "comments", "created_at", "updated_at"}}},
		{"pull-requests", "list_pull_requests", kindPRActivity, "pull", map[string]any{
			"state": "open", "sort": "updated", "direction": "desc", "perPage": 50}},
	} {
		var changed map[int]bool
		if source.endpoint == "pull-requests" {
			// The tool has no "since" and its answer is mostly bodies, so ask
			// first which changed, then read only those.
			var ok bool
			changed, ok = c.changedPullRequests(ctx, link, reads, source.query, cursor.Since)
			if !ok {
				issuesRead = false
				continue
			}
			if len(changed) == 0 {
				continue
			}
			source.query["perPage"] = min(len(changed)+extraPulls, 50)
			source.query["fields"] = []string{"number", "title", "body", "html_url", "user", "updated_at"}
		}
		body, _ = c.readGitHub(ctx, link, reads, source.endpoint, source.tool, source.query)
		if body == nil {
			issuesRead = false
			continue
		}
		var issues []githubIssue
		// An answer that does not parse is not an answer: the cursor stays
		// where it was and the next pass reads the same window again.
		if !c.decodeList("github "+source.endpoint, body, source.endpoint, &issues) {
			issuesRead = false
			continue
		}
		for _, issue := range issues {
			delete(changed, issue.Number)
			if issue.UpdatedAt.Before(cursor.Since) {
				continue
			}
			url := issue.HTMLURL
			if url == "" {
				url = "https://github.com/" + slug + "/" + source.path + "/" + strconv.Itoa(issue.Number)
			}
			signals = append(signals, Signal{
				ID:     signalID(SourceExternal, "github-issue|"+slug+"|"+strconv.Itoa(issue.Number)+"|"+issue.UpdatedAt.Format(time.RFC3339)),
				Source: SourceExternal, ProjectID: projectID, Time: issue.UpdatedAt, Kind: source.kind,
				Excerpt: excerpt(fmt.Sprintf("#%d %s — %s", issue.Number, issue.Title, issue.Body), 400),
				Refs: refs(map[string]string{"number": strconv.Itoa(issue.Number), "author": issue.User.Login,
					"comments": strconv.Itoa(issue.Comments), "url": url}),
				Pointer: url,
			})
		}
		if len(changed) > 0 {
			// One that changed was pushed off the page or closed meanwhile;
			// the next pass looks from the same time again.
			issuesRead = false
		}
	}

	// Security alerts, where the account's grant allows reading them.
	alertsRead := true
	if cursor.AlertsAccount != link.AccountID {
		cursor.AlertsAccount, cursor.AlertsAsked = link.AccountID, nil
	}
	for _, alertKind := range []struct{ endpoint, tool string }{
		{"dependabot", "list_dependabot_alerts"}, {"code-scanning", "list_code_scanning_alerts"},
	} {
		if !responsible {
			continue
		}
		offSince, off := cursor.AlertsOff[alertKind.endpoint]
		if off && reads[alertKind.tool] && pollStarted.Sub(cursor.AlertsAsked[alertKind.endpoint]) < alertsRecheck {
			link.Endpoints[alertKind.endpoint] = alertsOff
			continue
		}
		body, answered := c.readGitHub(ctx, link, reads, alertKind.endpoint, alertKind.tool, map[string]any{"state": "open", "perPage": 50})
		alertsRead = alertsRead && answered
		if body == nil {
			if answered && refusedForGood(link.Endpoints[alertKind.endpoint]) {
				if cursor.AlertsOff == nil {
					cursor.AlertsOff = map[string]time.Time{}
				}
				if cursor.AlertsAsked == nil {
					cursor.AlertsAsked = map[string]time.Time{}
				}
				if !off {
					cursor.AlertsOff[alertKind.endpoint] = pollStarted
				}
				cursor.AlertsAsked[alertKind.endpoint] = pollStarted
			}
			continue
		}
		since := cursor.AlertsSince
		if off && offSince.Before(since) {
			since = offSince
		}
		var alerts []githubAlert
		if !c.decodeList("github "+alertKind.endpoint+" alerts", body, "alerts", &alerts) {
			alertsRead = false
			continue
		}
		delete(cursor.AlertsOff, alertKind.endpoint)
		delete(cursor.AlertsAsked, alertKind.endpoint)
		for _, alert := range alerts {
			if alert.UpdatedAt.Before(since) {
				continue
			}
			summary := firstNonEmpty(alert.SecurityAdvisory.Summary, alert.Rule.Description)
			severity := firstNonEmpty(alert.SecurityAdvisory.Severity, alert.Rule.Severity)
			signals = append(signals, Signal{
				ID:     signalID(SourceExternal, "github-alert|"+alertKind.endpoint+"|"+slug+"|"+strconv.Itoa(alert.Number)+"|"+alert.UpdatedAt.Format(time.RFC3339)),
				Source: SourceExternal, ProjectID: projectID, Time: alert.UpdatedAt, Kind: kindSecurityAlert,
				Excerpt: excerpt(fmt.Sprintf("%s alert #%d (%s): %s %s", alertKind.endpoint, alert.Number, severity, alert.Dependency.Package.Name, summary), 300),
				Refs:    refs(map[string]string{"alert": strconv.Itoa(alert.Number), "kind": alertKind.endpoint, "severity": severity, "url": alert.HTMLURL}),
				Pointer: alert.HTMLURL,
			})
		}
	}

	added, err := c.store.Append(signals)
	if err != nil {
		return 0, err
	}
	if issuesRead {
		cursor.Since = pollStarted.Add(-time.Minute)
	}
	if alertsRead {
		cursor.AlertsSince = pollStarted.Add(-time.Minute)
	}
	return added, c.store.SetCursor(key, cursor)
}

// Linear: teams are matched to projects as suggestions that the user confirms
// once; issues and comments are collected only for confirmed teams.

type linearTeamRecord struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

// linearIssueRecord matches Linear's list_issues entries, whose id is the
// human identifier (FRE-12) and whose project and status are names.
type linearIssueRecord struct {
	ID         string `json:"id"`
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	Status     any    `json:"status"`
	Project    any    `json:"project"`
	UpdatedAt  string `json:"updatedAt"`
}

var linearIdentifier = lazyre.New(`^[A-Z][A-Z0-9]{0,9}-\d+$`)

func (r linearIssueRecord) identifier() string {
	if r.Identifier != "" {
		return r.Identifier
	}
	if linearIdentifier.MatchString(r.ID) {
		return r.ID
	}
	return ""
}

type linearCommentRecord struct {
	ID        string `json:"id"`
	Body      string `json:"body"`
	UpdatedAt string `json:"updatedAt"`
	CreatedAt string `json:"createdAt"`
	Author    struct {
		Name string `json:"name"`
	} `json:"author"`
}

var linearIssueLink = lazyre.New(`linear\.app/[A-Za-z0-9_-]+/issue/([A-Z][A-Z0-9]{0,9})-\d+`)

const linearCommentIssues = 20

func (c *Collector) collectLinear(ctx context.Context) (int, error) {
	accounts := c.external.ReadAccounts("linear")
	teams := map[string]LinearTeam{}
	reads := map[string]map[string]bool{}
	var lastErr error
	usable, teamsAllowed := 0, 0
	for _, account := range accounts {
		if !account.Enabled {
			continue
		}
		usable++
		reads[account.ID] = account.Reads
		if !account.Reads["list_teams"] {
			continue
		}
		teamsAllowed++
		result, err := c.external.ReadTool(ctx, account.ID, "list_teams", map[string]any{"limit": 100})
		if err != nil {
			lastErr = fmt.Errorf("%s: %s", account.Name, readFailure(err))
			continue
		}
		var records []linearTeamRecord
		collectRecords(result.Body, &records, func(r linearTeamRecord) bool { return r.Key != "" && r.ID != "" })
		for _, record := range records {
			teams[record.Key] = LinearTeam{AccountID: account.ID, TeamID: record.ID, Key: record.Key, Name: record.Name}
		}
	}
	c.linearTeams = len(teams)
	if len(teams) > 0 {
		c.suggestLinear(teams)
	}
	total := 0
	for _, project := range c.store.Projects() {
		if project.Linear == nil || project.Linear.Confirmed == nil {
			continue
		}
		key := project.Linear.Confirmed.Key
		team, seen := teams[key]
		coverage, reason := CoverageCollecting, ""
		switch {
		case len(accounts) == 0:
			coverage, reason = CoverageNotConnected, "no Linear plugin is connected"
		case usable == 0:
			coverage, reason = CoverageDisabled, "the Linear plugin is switched off"
		case teamsAllowed == 0:
			coverage, reason = CoverageNotAllowed, "list_teams is not allowed"
		case !seen:
			coverage, reason = CoverageUnreachable, "no connected Linear account sees team "+key
		case !reads[team.AccountID]["list_issues"]:
			coverage, reason = CoverageNotAllowed, "list_issues is not allowed"
		default:
			added, err := c.collectLinearTeam(ctx, project.ID, team, reads[team.AccountID])
			total += added
			if err != nil {
				lastErr = err
				coverage, reason = CoverageUnreachable, err.Error()
			}
		}
		if _, err := c.store.UpdateProject(project.ID, func(p *Project) error {
			if p.Linear != nil {
				p.Linear.Coverage, p.Linear.Reason = coverage, reason
			}
			return nil
		}); err != nil {
			return total, err
		}
	}
	return total, lastErr
}

// suggestLinear proposes team mappings by name and by issue links seen in a
// project's own transcripts.
func (c *Collector) suggestLinear(teams map[string]LinearTeam) {
	linked := map[string]map[string]int{}
	for _, signal := range c.store.Signals(Filter{Source: SourceHuman}) {
		if signal.ProjectID == "" {
			continue
		}
		for _, match := range linearIssueLink.FindAllStringSubmatch(signal.Excerpt, -1) {
			if linked[signal.ProjectID] == nil {
				linked[signal.ProjectID] = map[string]int{}
			}
			linked[signal.ProjectID][match[1]]++
		}
	}
	for _, project := range c.store.Projects() {
		if project.Builtin {
			continue
		}
		var suggested []LinearTeam
		name := strings.ToLower(project.Name)
		for key, team := range teams {
			reason := ""
			switch {
			case strings.EqualFold(team.Key, project.Name) || strings.EqualFold(team.Name, project.Name):
				reason = "team name matches the project"
			case len(name) >= 4 && (strings.Contains(strings.ToLower(team.Name), name) || strings.Contains(name, strings.ToLower(team.Name)) && len(team.Name) >= 4):
				reason = "team name resembles the project"
			case linked[project.ID][key] > 0:
				reason = fmt.Sprintf("%d issue links in this project's sessions", linked[project.ID][key])
			}
			if reason != "" {
				team.Reason = reason
				suggested = append(suggested, team)
			}
		}
		sort.Slice(suggested, func(i, j int) bool { return suggested[i].Key < suggested[j].Key })
		current := project.Linear
		if current == nil && len(suggested) == 0 {
			continue
		}
		if current != nil && sameTeams(current.Suggested, suggested) {
			continue
		}
		_, _ = c.store.UpdateProject(project.ID, func(p *Project) error {
			if p.Linear == nil {
				p.Linear = &Linear{}
			}
			p.Linear.Suggested = suggested
			return nil
		})
	}
}

func sameTeams(left, right []LinearTeam) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

type linearCursor struct {
	Since time.Time `json:"since"`
}

func (c *Collector) collectLinearTeam(ctx context.Context, projectID string, team LinearTeam, reads map[string]bool) (int, error) {
	// Step 1 read issues under "external:linear:" but could not parse them,
	// so that cursor moved past issues it never stored.
	key := "external:linear-issues:" + projectID + ":" + team.Key
	var cursor linearCursor
	c.store.Cursor(key, &cursor)
	if horizon := c.horizon(); cursor.Since.Before(horizon) {
		cursor.Since = horizon
	}
	pollStarted := c.now()
	result, err := c.external.ReadTool(ctx, team.AccountID, "list_issues", map[string]any{
		"team": team.TeamID, "updatedAt": cursor.Since.Format(time.RFC3339), "orderBy": "updatedAt", "limit": 100,
	})
	if err != nil {
		return 0, fmt.Errorf("list_issues: %s", readFailure(err))
	}
	var issues []linearIssueRecord
	collectRecords(result.Body, &issues, func(r linearIssueRecord) bool { return r.identifier() != "" && r.Title != "" })
	var signals []Signal
	for index, issue := range issues {
		identifier := issue.identifier()
		updated, _ := time.Parse(time.RFC3339, issue.UpdatedAt)
		if updated.IsZero() {
			updated = pollStarted
		}
		refs := map[string]string{"issue": identifier, "team": team.Key, "url": issue.URL}
		if state, ok := issue.Status.(string); ok {
			refs["state"] = state
		}
		// The Linear project is kept as evidence; the issue belongs to the
		// project the user confirmed for its team.
		if name, ok := issue.Project.(string); ok && name != "" {
			refs["linear_project"] = name
		}
		signals = append(signals, Signal{
			ID:     signalID(SourceExternal, "linear-issue|"+identifier+"|"+issue.UpdatedAt),
			Source: SourceExternal, ProjectID: projectID, Time: updated, Kind: kindLinearIssue,
			Excerpt: excerpt(identifier+" "+issue.Title, 300), Refs: refs, Pointer: issue.URL,
		})
		if index >= linearCommentIssues || !reads["list_comments"] {
			continue
		}
		comments, err := c.external.ReadTool(ctx, team.AccountID, "list_comments", map[string]any{"issueId": identifier, "limit": 20})
		if err != nil {
			continue
		}
		var records []linearCommentRecord
		collectRecords(comments.Body, &records, func(r linearCommentRecord) bool { return r.ID != "" && r.Body != "" })
		for _, comment := range records {
			at, _ := time.Parse(time.RFC3339, firstNonEmpty(comment.UpdatedAt, comment.CreatedAt))
			if at.Before(cursor.Since) {
				continue
			}
			commentRefs := map[string]string{"issue": identifier, "team": team.Key, "comment": comment.ID, "author": comment.Author.Name}
			if name := refs["linear_project"]; name != "" {
				commentRefs["linear_project"] = name
			}
			signals = append(signals, Signal{
				ID:     signalID(SourceExternal, "linear-comment|"+comment.ID+"|"+comment.UpdatedAt),
				Source: SourceExternal, ProjectID: projectID, Time: at, Kind: kindLinearComment,
				Excerpt: excerpt(identifier+": "+comment.Body, 400), Refs: commentRefs, Pointer: issue.URL,
			})
		}
	}
	added, err := c.store.Append(signals)
	if err != nil {
		return 0, err
	}
	cursor.Since = pollStarted.Add(-time.Minute)
	return added, c.store.SetCursor(key, cursor)
}

// collectRecords finds every JSON object in raw that decodes into T and
// passes keep. Linear's MCP results wrap lists in varying envelopes.
func collectRecords[T any](raw []byte, out *[]T, keep func(T) bool) {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return
	}
	var walk func(any, int)
	walk = func(node any, depth int) {
		if depth > 6 {
			return
		}
		switch typed := node.(type) {
		case []any:
			for _, item := range typed {
				walk(item, depth+1)
			}
		case map[string]any:
			encoded, _ := json.Marshal(typed)
			var record T
			if json.Unmarshal(encoded, &record) == nil && keep(record) {
				*out = append(*out, record)
				return
			}
			for _, child := range typed {
				walk(child, depth+1)
			}
		case string:
			// Some MCP servers return JSON as text content.
			trimmed := strings.TrimSpace(typed)
			if depth < 5 && (strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) {
				var inner any
				if json.Unmarshal([]byte(trimmed), &inner) == nil {
					walk(inner, depth+1)
				}
			}
		}
	}
	walk(value, 0)
}

package watch

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"time"
)

// Rules flag a few unambiguous problems without a model. Each rule returns
// every subject it currently flags; the registry keeps stable IDs and marks
// subjects no longer flagged inactive.

const (
	RuleCIRed         = "ci_red"
	RuleCIWaiting     = "ci_waiting"
	RuleRepeatedError = "repeated_error"
	RuleWorkerStalls  = "worker_stalls"

	repeatedErrorCount  = 5
	repeatedErrorWindow = 10 * time.Minute
	repeatedErrorRecent = 7 * 24 * time.Hour
	// ciWaitingAfter is how long a workflow's runs may all go without a
	// runner before Watch says so; a shorter wait is the platform's queue.
	ciWaitingAfter = 2 * time.Hour
	stallCount     = 2
	stallRecent    = 7 * 24 * time.Hour
	maxEvidence    = 20
)

func problemID(rule, subject string) string {
	sum := sha256.Sum256([]byte(rule + "\x00" + subject))
	return "w_" + hex.EncodeToString(sum[:])[:12]
}

func evidenceIDs(signals []Signal) []string {
	ids := make([]string, 0, min(len(signals), maxEvidence))
	for index := len(signals) - 1; index >= 0 && len(ids) < maxEvidence; index-- {
		ids = append(ids, signals[index].ID)
	}
	return ids
}

// evaluateRules runs every rule against the store and records the results.
func evaluateRules(store *Store, now time.Time) (int, error) {
	changed := 0
	for rule, evaluate := range map[string]func(*Store, time.Time) []Problem{
		RuleCIRed:         ruleCIRed,
		RuleCIWaiting:     ruleCIWaiting,
		RuleRepeatedError: ruleRepeatedError,
		RuleWorkerStalls:  ruleWorkerStalls,

		RuleNotificationDelivery: ruleNotificationDelivery,
		RuleNotificationBurst:    ruleNotificationBurst,
	} {
		n, err := store.RecordProblems(rule, evaluate(store, now))
		if err != nil {
			return changed, err
		}
		changed += n
	}
	return changed, nil
}

// ciSignals are the stored CI results of the given kinds (for one project, or
// every project when projectID is empty), without a failure that Watch later
// found never ran: a waiting signal names the failure it corrects in
// Refs["supersedes"], since stored signals are never rewritten.
func ciSignals(store *Store, projectID string, kinds ...string) []Signal {
	superseded := map[string]bool{}
	for _, signal := range store.Signals(Filter{ProjectID: projectID, Source: SourceExternal, Kind: kindCIWaiting}) {
		if id := signal.Refs["supersedes"]; id != "" {
			superseded[id] = true
		}
	}
	var out []Signal
	for _, kind := range kinds {
		for _, signal := range store.Signals(Filter{ProjectID: projectID, Source: SourceExternal, Kind: kind}) {
			if !superseded[signal.ID] {
				out = append(out, signal)
			}
		}
	}
	return out
}

// ruleCIRed flags each default-branch workflow whose latest result is a
// failure, with how long it has been red. Workflows are judged separately: a
// passing Pages deploy does not clear a failing test workflow. A project
// whose repository the person cannot push to is somebody else's: its runs stay
// stored, but are no problem of theirs, so a problem raised before that was
// known closes on the next pass.
func ruleCIRed(store *Store, now time.Time) []Problem {
	foreign := map[string]bool{}
	for _, project := range store.Projects() {
		foreign[project.ID] = project.GitHub != nil && project.GitHub.Access == AccessRead
	}
	byWorkflow := map[string][]Signal{}
	for _, signal := range ciSignals(store, "", kindCIFailed, kindCIPassed) {
		if foreign[signal.ProjectID] {
			continue
		}
		key := signal.ProjectID + "|" + signal.Refs["workflow"]
		byWorkflow[key] = append(byWorkflow[key], signal)
	}
	var out []Problem
	for key, signals := range byWorkflow {
		sort.Slice(signals, func(i, j int) bool { return signals[i].Time.Before(signals[j].Time) })
		latest := signals[len(signals)-1]
		if latest.Kind != kindCIFailed {
			continue
		}
		streak := signals
		for index := len(signals) - 1; index >= 0; index-- {
			if signals[index].Kind == kindCIPassed {
				streak = signals[index+1:]
				break
			}
		}
		since := streak[0].Time
		out = append(out, Problem{
			ID: problemID(RuleCIRed, key), ProjectID: latest.ProjectID, Rule: RuleCIRed, Subject: key,
			Title:    fmt.Sprintf("CI is red on %s: %s", latest.Refs["branch"], latest.Refs["workflow"]),
			Detail:   fmt.Sprintf("%d failed runs since %s (red for %s); latest: %s", len(streak), since.Format(time.RFC3339), now.Sub(since).Round(time.Minute), latest.Excerpt),
			Severe:   true,
			Count:    len(streak),
			Evidence: evidenceIDs(streak), FirstSeen: since, LastSeen: latest.Time,
		})
	}
	return out
}

// ruleCIWaiting says, calmly, that a default-branch workflow has had no result
// for a while because its runs never got a runner: not a failure, nothing
// severe, nobody woken. It closes with the workflow's next run that ran,
// whichever way it ended (a failure is then ruleCIRed's).
func ruleCIWaiting(store *Store, now time.Time) []Problem {
	foreign := map[string]bool{}
	for _, project := range store.Projects() {
		foreign[project.ID] = project.GitHub != nil && project.GitHub.Access == AccessRead
	}
	byWorkflow := map[string][]Signal{}
	for _, signal := range ciSignals(store, "", kindCIFailed, kindCIPassed, kindCIWaiting) {
		if foreign[signal.ProjectID] {
			continue
		}
		key := signal.ProjectID + "|" + signal.Refs["workflow"]
		byWorkflow[key] = append(byWorkflow[key], signal)
	}
	var out []Problem
	for key, signals := range byWorkflow {
		sort.Slice(signals, func(i, j int) bool { return signals[i].Time.Before(signals[j].Time) })
		latest := signals[len(signals)-1]
		if latest.Kind != kindCIWaiting {
			continue
		}
		streak := signals
		for index := len(signals) - 1; index >= 0; index-- {
			if signals[index].Kind != kindCIWaiting {
				streak = signals[index+1:]
				break
			}
		}
		since := streak[0].Time
		if now.Sub(since) < ciWaitingAfter {
			continue
		}
		out = append(out, Problem{
			ID: problemID(RuleCIWaiting, key), ProjectID: latest.ProjectID, Rule: RuleCIWaiting, Subject: key,
			Title:    fmt.Sprintf("CI is waiting for a runner on %s: %s", latest.Refs["branch"], latest.Refs["workflow"]),
			Detail:   fmt.Sprintf("%d runs never got a runner since %s (%s); nothing of the project failed", len(streak), since.Format(time.RFC3339), now.Sub(since).Round(time.Minute)),
			Count:    1,
			Evidence: evidenceIDs(streak), FirstSeen: since, LastSeen: latest.Time,
		})
	}
	return out
}

// ruleRepeatedError flags a daemon problem (kind and subject) seen repeatedly within a
// short window during the last week.
func ruleRepeatedError(store *Store, now time.Time) []Problem {
	since := now.Add(-repeatedErrorRecent)
	bySignature := map[string][]Signal{}
	for _, signal := range store.Signals(Filter{Source: SourceRuntime, Since: since}) {
		key := signal.ProjectID + "|" + signal.Refs["signature"]
		bySignature[key] = append(bySignature[key], signal)
	}
	var out []Problem
	for key, signals := range bySignature {
		if len(signals) < repeatedErrorCount {
			continue
		}
		sort.Slice(signals, func(i, j int) bool { return signals[i].Time.Before(signals[j].Time) })
		burst, start := 0, 0
		for end := range signals {
			for signals[end].Time.Sub(signals[start].Time) > repeatedErrorWindow {
				start++
			}
			burst = max(burst, end-start+1)
		}
		if burst < repeatedErrorCount {
			continue
		}
		latest := signals[len(signals)-1]
		out = append(out, Problem{
			ID: problemID(RuleRepeatedError, key), ProjectID: latest.ProjectID, Rule: RuleRepeatedError, Subject: latest.Refs["signature"],
			Title:    "Repeated daemon error: " + excerpt(latest.Refs["pattern"], 120),
			Detail:   fmt.Sprintf("%d times in the last week, up to %d within %s; latest: %s", len(signals), burst, repeatedErrorWindow, latest.Excerpt),
			Severe:   burst >= 3*repeatedErrorCount,
			Count:    len(signals),
			Evidence: evidenceIDs(signals), FirstSeen: signals[0].Time, LastSeen: latest.Time,
		})
	}
	return out
}

// ruleWorkerStalls flags Work whose Worker was lost or stalled repeatedly
// during the last week.
func ruleWorkerStalls(store *Store, now time.Time) []Problem {
	since := now.Add(-stallRecent)
	byWork := map[string][]Signal{}
	for _, kind := range []string{"turn_lost", "stalled", "lease_expired"} {
		for _, signal := range store.Signals(Filter{Source: SourceProcess, Kind: kind, Since: since}) {
			byWork[signal.Refs["work"]] = append(byWork[signal.Refs["work"]], signal)
		}
	}
	var out []Problem
	for workID, signals := range byWork {
		// One turn's stall, loss and lease rows are one incident.
		incidents := map[string]bool{}
		for _, signal := range signals {
			incidents[firstNonEmpty(signal.Refs["turn"], signal.Refs["event"], signal.Time.String())] = true
		}
		if workID == "" || len(incidents) < stallCount {
			continue
		}
		sort.Slice(signals, func(i, j int) bool { return signals[i].Time.Before(signals[j].Time) })
		latest := signals[len(signals)-1]
		title := firstNonEmpty(latest.Refs["work_title"], workID)
		out = append(out, Problem{
			ID: problemID(RuleWorkerStalls, workID), ProjectID: latest.ProjectID, Rule: RuleWorkerStalls, Subject: workID,
			Title:    fmt.Sprintf("Worker stalled or lost %d times: %s", len(incidents), title),
			Detail:   fmt.Sprintf("Work %s; latest %s at %s: %s", workID, latest.Kind, latest.Time.Format(time.RFC3339), latest.Excerpt),
			Count:    len(incidents),
			Evidence: evidenceIDs(signals), FirstSeen: signals[0].Time, LastSeen: latest.Time,
		})
	}
	return out
}

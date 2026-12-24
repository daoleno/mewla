package watch

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/agentmodels"
)

// Judgment is routed like Worker work: one row of routing.md, whose Task cell
// starts with "Watch judgment", names the executor, model and reasoning.
//
//	| Watch judgment | pi | opencode-go/deepseek-v4.1-flash | low |
//
// The file belongs to the user and Brain. It is read strictly, checked against
// the executors that can judge and are installed, and read again whenever it
// changes. A missing or invalid row falls back to the automatic choice, and
// the status says why. The row picks only who judges: the no-tools, no-hooks,
// no-session, redaction, batch and per-run cost limits hold whatever it says.

const routingTask = "Watch judgment"

// judgeRoute is a validated routing row. Model and Effort are empty when the
// row says "default": the executor's own choice.
type judgeRoute struct {
	Executor string
	Model    string
	Effort   string
}

// canJudge says which agents Watch knows how to run without tools, hooks or a
// session (judgeAgents). Which levels each takes is its own to say
// (agentmodels).
func canJudge(executor string) bool {
	return executor == "claude" || executor == "codex" || executor == "pi"
}

func isDefaultCell(value string) bool {
	switch strings.ToLower(value) {
	case "", "default", "client default", "-":
		return true
	}
	return false
}

// parseRoutingRow finds the row whose Task cell starts with task ("Watch
// judgment", "Work progress"). found is false when the file has none; err
// explains a row that is there but cannot be used. find returns an executor's
// program; an error is one that is not installed.
func parseRoutingRow(text, task string, find func(string) (string, error)) (route judgeRoute, found bool, err error) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for index := range cells {
			cells[index] = strings.TrimSpace(strings.Trim(strings.TrimSpace(cells[index]), "`"))
		}
		if !strings.HasPrefix(strings.ToLower(cells[0]), strings.ToLower(task)) {
			continue
		}
		if len(cells) != 4 {
			return judgeRoute{}, true, fmt.Errorf("the %s row needs four cells (Task | Executor | Model | Reasoning), found %d", task, len(cells))
		}
		executor := strings.ToLower(cells[1])
		if !canJudge(executor) {
			return judgeRoute{}, true, fmt.Errorf("executor %q cannot judge here (claude, codex or pi)", cells[1])
		}
		program, findErr := find(executor)
		if findErr != nil {
			return judgeRoute{}, true, fmt.Errorf("executor %q is not installed", executor)
		}
		route = judgeRoute{Executor: executor}
		if !isDefaultCell(cells[2]) {
			if strings.ContainsAny(cells[2], " \t\"'") || strings.HasPrefix(cells[2], "-") {
				return judgeRoute{}, true, fmt.Errorf("model %q is not a model id", cells[2])
			}
			route.Model = cells[2]
		}
		if !isDefaultCell(cells[3]) {
			level := strings.ToLower(cells[3])
			if err := agentmodels.CheckLevel(executor, program, route.Model, level); err != nil {
				return judgeRoute{}, true, fmt.Errorf("reasoning %q: %w", cells[3], err)
			}
			route.Effort = level
		}
		return route, true, nil
	}
	return judgeRoute{}, false, nil
}

// Routing says where the judgment executor came from.
type Routing struct {
	// Source is "routing.md" or "automatic".
	Source string `json:"source"`
	// Reason says why routing.md was not used, when it was not.
	Reason string `json:"reason,omitempty"`
}

type routingCache struct {
	modified time.Time
	size     int64
	route    judgeRoute
	valid    bool
	reason   string
}

// routed returns the route routing.md gives now. The file is stat'ed on every
// call and parsed again only when it changed.
func (j *judge) routed() (judgeRoute, Routing) {
	automatic := Routing{Source: "automatic"}
	if j.routingPath == "" {
		return judgeRoute{}, automatic
	}
	info, err := os.Stat(j.routingPath)
	if err != nil {
		automatic.Reason = "routing.md is not readable: " + err.Error()
		return judgeRoute{}, automatic
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	cached := j.routing
	// A row that could not be used is read again each time: what it names may
	// be installed or updated meanwhile, and the agent's own answers are kept.
	if cached == nil || !cached.valid || !cached.modified.Equal(info.ModTime()) || cached.size != info.Size() {
		cached = &routingCache{modified: info.ModTime(), size: info.Size()}
		raw, readErr := os.ReadFile(j.routingPath)
		switch route, found, parseErr := parseRoutingRow(string(raw), j.task(), j.lookPath); {
		case readErr != nil:
			cached.reason = "routing.md is not readable: " + readErr.Error()
		case parseErr != nil:
			cached.reason = parseErr.Error()
		case !found:
			cached.reason = "routing.md has no " + j.task() + " row"
		default:
			cached.route, cached.valid = route, true
		}
		j.routing = cached
	}
	if cached.valid {
		return cached.route, Routing{Source: "routing.md"}
	}
	automatic.Reason = cached.reason
	return judgeRoute{}, automatic
}

// task is the routing row this judge reads: Watch's own, or the one an Asker
// was made for.
func (j *judge) task() string {
	if j.routingTask != "" {
		return j.routingTask
	}
	return routingTask
}

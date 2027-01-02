package watch

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/agentmodels"
	"github.com/daoleno/mewla/daemon/work"
)

// Judgment is routed like Worker work: one row of routing.md, whose Task cell
// starts with "Watch judgment", names the executor, model and reasoning.
//
//	| Watch judgment | pi | opencode-go/deepseek-v4.1-flash | low |
//
// The file belongs to the user and Brain. It is read strictly, checked against
// the executors that can judge and are installed, and read again whenever it
// changes. With no row a strict judgment follows Brain. An unusable row
// stops it. The row never changes what the agent is allowed to do.

const routingTask = "Watch judgment"

// judgeRoute is a validated routing row. Model and Effort are empty when the
// row says "default": the executor's own choice.
type judgeRoute struct {
	Executor  string
	Model     string
	Effort    string
	configDir string
	automatic bool
}

// canJudge says which agents Watch knows how to run without tools, hooks or a
// session (judgeAgents). Which levels each takes is its own to say
// (agentmodels).
func canJudge(executor string) bool {
	for _, agent := range judgeAgents {
		if agent.name == executor {
			return true
		}
	}
	return false
}

func isDefaultCell(value string) bool {
	switch strings.ToLower(value) {
	case "", "default", "client default", "-":
		return true
	}
	return false
}

var errInvalidReasoning = errors.New("invalid reasoning level")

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
			return judgeRoute{}, true, errors.New("the selected executor cannot judge here")
		}
		program, findErr := find(executor)
		if findErr != nil {
			return judgeRoute{}, true, fmt.Errorf("executor %q is not installed", executor)
		}
		route = judgeRoute{Executor: executor}
		if !isDefaultCell(cells[2]) {
			if strings.ContainsAny(cells[2], " \t\"'") || strings.HasPrefix(cells[2], "-") {
				return judgeRoute{}, true, errors.New("the Model cell is not a model id")
			}
			route.Model = cells[2]
		}
		if !isDefaultCell(cells[3]) {
			level := strings.ToLower(cells[3])
			if err := agentmodels.CheckLevel(work.LaunchProgramProvider(executor), program, route.Model, level); err != nil {
				return judgeRoute{}, true, fmt.Errorf("%w: %v", errInvalidReasoning, err)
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
	// Reason explains a missing or unusable route.
	Reason string `json:"reason,omitempty"`
}

type routingCache struct {
	modified time.Time
	size     int64
	route    judgeRoute
}

// routed returns the route and its status for display and non-strict callers.
func (j *judge) routed() (judgeRoute, Routing) {
	route, routing, _ := j.resolveRoute()
	return route, routing
}

// resolveRoute distinguishes no choice (no path, file or row) from a choice
// we cannot honor. Strict callers must stop on the latter, even if Brain is
// available. Never put the workspace path in a judgment error.
func (j *judge) resolveRoute() (judgeRoute, Routing, error) {
	status := Routing{Source: "automatic"}
	if j.routingPath == "" {
		return judgeRoute{}, status, nil
	}
	route, err := j.readRoute()
	switch {
	case errors.Is(err, os.ErrNotExist):
		status.Reason = "routing.md is not readable"
	case err != nil:
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			err = errors.New("routing.md is not readable")
		}
		if j.strict {
			status.Source = "routing.md"
			// Agent diagnostics can include arbitrary cell contents.
			if errors.Is(err, errInvalidReasoning) {
				err = errInvalidReasoning
			}
		}
		status.Reason = err.Error()
		return judgeRoute{}, status, fmt.Errorf("routing.md (%s): %w", j.task(), err)
	case route.Executor == "":
		status.Reason = "routing.md has no " + j.task() + " row"
	default:
		status.Source = "routing.md"
	}
	return route, status, nil
}

// Cache only successful reads. An agent may be installed or removed without
// a change to routing.md.
func (j *judge) readRoute() (judgeRoute, error) {
	info, err := os.Stat(j.routingPath)
	if err != nil {
		return judgeRoute{}, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	cached := j.routing
	if cached != nil && cached.modified.Equal(info.ModTime()) && cached.size == info.Size() {
		if name := cached.route.Executor; name != "" {
			if _, err := j.lookPath(name); err != nil {
				j.routing = nil
				return judgeRoute{}, fmt.Errorf("executor %q is not installed", name)
			}
		}
		return cached.route, nil
	}
	raw, err := os.ReadFile(j.routingPath)
	if err != nil {
		return judgeRoute{}, err
	}
	route, _, err := parseRoutingRow(string(raw), j.task(), j.lookPath)
	if err == nil {
		j.routing = &routingCache{modified: info.ModTime(), size: info.Size(), route: route}
	}
	return route, err
}

// task is the routing row this judge reads: Watch's own, or the one an Asker
// was made for.
func (j *judge) task() string {
	if j.routingTask != "" {
		return j.routingTask
	}
	return routingTask
}

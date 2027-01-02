package watch

import (
	"errors"
	"fmt"
	"strings"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/work"
)

// HostChoice is read afresh for each question. A model belongs to one sign-in.
type HostChoice struct {
	Agent, Model, ConfigDir string
}

// BrainChoice takes a fresh snapshot whenever a background task starts.
func BrainChoice(s *brain.Service) func() HostChoice {
	return func() HostChoice {
		ex := s.HostExecutor()
		model, _ := s.HostModelAndEffort(ex.ID)
		return ExecutorChoice(ex, model)
	}
}

// ExecutorChoice identifies one configured Brain account.
func ExecutorChoice(ex work.WorkerExecutor, model string) HostChoice {
	agent := ex.Provider
	if agent == work.WorkerProviderAntigravity {
		agent = "agy"
	}
	if key := work.ConfigDirEnv(ex.Provider); key != "" && ex.ConfigDir == "" && strings.Contains(ex.Command, key+"=") {
		// A hand-written command may select another account. Don't use the default.
		return HostChoice{}
	}
	return HostChoice{agent, model, ex.ConfigDir}
}

// selectAgents resolves both the row and the host once for this run. A missing
// program never changes which provider receives a strict or web question.
func (j *judge) selectAgents() ([]judgeAgent, judgeRoute, error) {
	row, _, err := j.resolveRoute()
	if !j.strict && !j.web && j.host == nil {
		order := j.order()
		if len(order) == 0 {
			return nil, row, errors.New("no supported judgment agent is installed")
		}
		return order, row, nil
	}
	if err != nil {
		return nil, row, err
	}
	var host HostChoice
	if j.host != nil {
		host = j.host()
	} else if j.preferred != nil {
		host.Agent = strings.ToLower(strings.TrimSpace(j.preferred()))
	}
	if row.Executor == "" {
		row.Executor = host.Agent
		row.automatic = true
		row.Model = host.Model
		if j.model != "" && host.Agent == "claude" {
			row.Model = j.model
		}
	}
	if row.Executor == host.Agent {
		row.configDir = host.ConfigDir
	}
	if row.Executor == "dsh" {
		return nil, row, errors.New("DSH opens a web app and cannot run background searches.")
	}
	if row.configDir != "" && row.Executor != "claude" && row.Executor != "codex" && row.Executor != "pi" {
		return nil, row, errors.New("This agent cannot use its selected account for background tasks.")
	}
	for _, agent := range judgeAgents {
		if agent.name != row.Executor {
			continue
		}
		if j.web && agent.name == "pi" {
			return nil, row, errors.New("Pi needs an extension to search the web.")
		}
		if err := otherAgentReady(agent.name, j.web); err != nil {
			return nil, row, err
		}
		if _, err := j.lookPath(agent.name); err != nil {
			return nil, row, fmt.Errorf("%s is not installed on this computer.", agent.name)
		}
		return []judgeAgent{agent}, row, nil
	}
	return nil, row, errors.New("Brain’s agent cannot run isolated background tasks.")
}

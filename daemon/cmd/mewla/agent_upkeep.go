package main

import (
	"context"
	"os"
	"runtime"
	"time"

	"github.com/daoleno/mewla/daemon/agentmodels"
	"github.com/daoleno/mewla/daemon/agentupkeep"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/modelprofiles"
	"github.com/daoleno/mewla/daemon/statedir"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

// agentUpkeepOff is why this daemon leaves the computer's agents alone, ""
// when it keeps them up to date. One Mewla per computer does: the one on the
// person's own state. A test daemon, or Mewla Dev beside the installed one,
// never changes what is installed here.
func agentUpkeepOff(stateDir string, beside bool) string {
	home, _ := os.UserHomeDir()
	switch {
	case runtime.GOOS == "windows":
		return "Windows is not covered yet"
	case os.Getenv("MEWLA_NO_AUTOUPDATE") != "" && !inMacApp():
		return "MEWLA_NO_AUTOUPDATE is set"
	case beside:
		return "this Mewla runs beside the installed one"
	case brain.HostOff():
		return "this Mewla runs no agent"
	case home == "" || statedir.Canonical(stateDir) != statedir.Canonical(statedir.Default(home)):
		return "this Mewla runs on a state folder of its own"
	}
	return ""
}

func newAgentKeeper(stateDir string, beside bool, w *watcher.Watcher, brainService *brain.Service) *agentupkeep.Keeper {
	off := agentUpkeepOff(stateDir, beside)
	if off != "" {
		logger.Info("the agents on this computer are not kept up to date", "reason", off)
	}
	keeper := agentupkeep.New(agentupkeep.Options{
		StateDir: stateDir,
		Mewla:    watcher.ExecutablePath(),
		Off:      off != "",
		Updated:  agentmodels.Forget,
		AtWork: func(agent string) bool {
			return agentAtWork(agent, w.Workers(), w.SessionIdleAtPrompt)
		},
		Brain: func() (agentupkeep.Brain, bool) { return brainSession(brainService, w, time.Now()) },
		MoveBrain: func(session, why string) {
			// At work since it was asked: later, then.
			if brain, ok := brainSession(brainService, w, time.Now()); ok && brain.Session == session && !brain.RestingSince.IsZero() {
				brainService.RestartHost(session, why)
			}
		},
	})
	catalog := modelprofiles.InstalledCodexCatalog()
	keeper.SetModels(func() []string {
		models, err := catalog()
		if err != nil {
			logger.Info("cannot read which models the installed Codex lists", applog.Err(err))
		}
		return models.IDs
	})
	return keeper
}

type brainHost interface {
	CurrentHostSessionID() string
	HostResumable(session, provider string) bool
}

type sessionLooker interface {
	GetWorker(id string) *classifier.Worker
	SessionRestingSince(id string, now time.Time) (time.Time, bool)
}

// brainSession is Brain's own Session on this computer, for its updates.
func brainSession(host brainHost, sessions sessionLooker, now time.Time) (agentupkeep.Brain, bool) {
	worker := sessions.GetWorker(host.CurrentHostSessionID())
	if worker == nil || worker.Computer != "" {
		return agentupkeep.Brain{}, false
	}
	provider := work.InferWorkerProvider(worker.Command)
	brain := agentupkeep.Brain{
		Session: worker.ID, Agent: provider, Command: worker.Command, StartedAt: worker.StartedAt,
		Resumable: host.HostResumable(worker.ID, provider),
	}
	if provider == work.WorkerProviderClaude {
		brain.ProcessID = worker.ProcessID
		if image := claudeImage(worker.ProcessID); isClaudeImage(image) {
			brain.Image = image
		}
	}
	if since, resting := sessions.SessionRestingSince(worker.ID, now); resting {
		brain.RestingSince = since
	}
	return brain, true
}

// agentAtWork reports whether a Session of agent on this computer has a turn
// under way. A turn may be silent for hours (a persistent one sleeps): what
// counts is that the agent has not said it ended, never how long ago it
// printed something. A Worker that asks something (blocked) after its turn
// ended is not at work.
func agentAtWork(agent string, workers []*classifier.Worker, idle func(id string) bool) bool {
	if agent == "agy" {
		agent = work.WorkerProviderAntigravity
	}
	for _, worker := range workers {
		if worker == nil || worker.Computer != "" || (worker.State != classifier.StateRunning && worker.State != classifier.StateBlocked) {
			continue
		}
		if work.InferWorkerProvider(worker.Command) == agent && !idle(worker.ID) {
			return true
		}
	}
	return false
}

type agentLaunches interface {
	Launching(context.Context, string) error
	Wanted(model string)
}

// launchingAgent is called before a Session starts command: it waits for the
// end of an install that replaces its agent (there is none to start
// meanwhile), and the keeper hears the model of a Codex one.
func launchingAgent(ctx context.Context, keeper agentLaunches, command string) error {
	provider := work.InferWorkerProvider(command)
	if provider == work.WorkerProviderAntigravity {
		provider = "agy"
	}
	if err := keeper.Launching(ctx, provider); err != nil {
		return err
	}
	if provider == work.WorkerProviderCodex {
		if model := work.LaunchModelFlag(command); model != "" {
			go keeper.Wanted(model)
		}
	}
	return nil
}

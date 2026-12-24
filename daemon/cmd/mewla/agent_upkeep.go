package main

import (
	"os"
	"runtime"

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

func newAgentKeeper(stateDir string, beside bool, w *watcher.Watcher) *agentupkeep.Keeper {
	off := agentUpkeepOff(stateDir, beside)
	if off != "" {
		logger.Info("the agents on this computer are not kept up to date", "reason", off)
	}
	keeper := agentupkeep.New(agentupkeep.Options{
		StateDir: stateDir,
		Mewla:    watcher.ExecutablePath(),
		Off:      off != "",
		AtWork: func(agent string) bool {
			return agentAtWork(agent, w.Workers(), w.SessionIdleAtPrompt)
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

// agentAtWork reports whether a Session of agent on this computer has a turn
// under way. A turn may be silent for hours (a persistent one sleeps): what
// counts is that the agent has not said it ended, never how long ago it
// printed something. A Worker that asks something (blocked) after its turn
// ended is not at work.
func agentAtWork(agent string, workers []*classifier.Worker, idle func(id string) bool) bool {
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

type codexKeeper interface {
	Launching()
	Wanted(model string)
}

// launchingCodex is called before a Session starts command: a Codex one waits
// for the end of an install that replaces Codex (there is none to start
// meanwhile), and the keeper hears its model.
func launchingCodex(keeper codexKeeper, command string) {
	if work.InferWorkerProvider(command) != work.WorkerProviderCodex {
		return
	}
	keeper.Launching()
	if model := work.LaunchModelFlag(command); model != "" {
		go keeper.Wanted(model)
	}
}

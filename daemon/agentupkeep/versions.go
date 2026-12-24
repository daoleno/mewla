package agentupkeep

import (
	"context"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/hostdeps"
)

var anyVersionRe = regexp.MustCompile(`\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+)?`)

// Agents are the agents installed on this computer, each with the version a
// Session started now would run, in Mewla's order.
func (k *Keeper) Agents(ctx context.Context) []Status {
	ids := hostdeps.AgentOrder()
	found := make([]*Status, len(ids))
	path := k.path()
	var wait sync.WaitGroup
	for i, id := range ids {
		copy, err := k.resolve(hostdeps.AgentCommand(id))
		if id == "codex" && k.goneInInstall(copy) {
			status := k.Codex()
			found[i] = &status
			continue
		}
		if err != nil {
			continue
		}
		if id == "codex" {
			wait.Go(func() {
				status := k.codexNow(ctx, copy, path)
				found[i] = &status
			})
			continue
		}
		wait.Go(func() {
			found[i] = &Status{ID: id, Version: sayVersion(ctx, copy.Program, personEnv(path, filepath.Dir(copy.Program)))}
		})
	}
	wait.Wait()
	list := []Status{}
	for _, status := range found {
		if status != nil {
			list = append(list, *status)
		}
	}
	return list
}

// codexNow is what the last pass knows, corrected by what Codex says now.
func (k *Keeper) codexNow(ctx context.Context, copy agentcopy.Copy, path string) Status {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	version, err := k.version(ctx, copy.Program, personEnv(path, filepath.Dir(copy.Program)))
	status := k.Codex()
	switch {
	case k.Installing(), status.Reason == ReasonBroken && err != nil:
	case err != nil && !noVerdict(err):
		status = Status{ID: "codex", Reason: ReasonBroken, Cause: cause(err), Updating: status.Updating}
	case err != nil:
		status.Version = ""
	case version != status.Version:
		// Updated by hand since the last pass: its reason is over.
		if !status.Service {
			status = Status{ID: "codex", Updating: status.Updating}
		}
		status.Version = version
	}
	return status
}

// sayVersion asks each time: all of them together take half a second, and what
// the page shows is then what runs.
func sayVersion(ctx context.Context, program string, env []string) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "--version")
	cmd.Dir, cmd.Env, cmd.WaitDelay = "/", env, 2*time.Second
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return anyVersionRe.FindString(string(out))
}

// goneInInstall: the Codex of an install that is under way or was cut off is
// not in its place. It is still the person's, whatever other copy is found.
func (k *Keeper) goneInInstall(found agentcopy.Copy) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.codex.Installing != nil && !samePlace(found, k.codex.Installing.Copy)
}

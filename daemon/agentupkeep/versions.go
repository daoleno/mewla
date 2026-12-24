package agentupkeep

import (
	"context"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"time"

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
		if err != nil {
			// Gone from its place by an install that was cut off, or is under
			// way: it is still the person's, and the page says so.
			if id == "codex" && k.owesCodex() {
				status := k.Codex()
				found[i] = &status
			}
			continue
		}
		wait.Go(func() {
			found[i] = &Status{ID: id, Version: sayVersion(ctx, copy.Program, personEnv(path, filepath.Dir(copy.Program)))}
		})
	}
	wait.Wait()
	list := []Status{}
	for _, status := range found {
		if status == nil {
			continue
		}
		if status.ID == "codex" {
			version := status.Version
			*status = k.Codex()
			// Updated by hand since the last pass: its reason is over.
			if version != "" && version != status.Version {
				if !status.Service {
					*status = Status{ID: "codex", Updating: status.Updating}
				}
				status.Version = version
			}
		}
		list = append(list, *status)
	}
	return list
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

// owesCodex: an install of Codex has begun and is not known to have ended.
func (k *Keeper) owesCodex() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.codex.Installing != nil
}

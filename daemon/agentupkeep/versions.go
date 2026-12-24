package agentupkeep

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/hostdeps"
)

var anyVersionRe = regexp.MustCompile(`\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+)?`)

// build names one build of a program: one that has not been replaced says the
// same version, so it is asked once.
type build struct {
	path    string
	size    int64
	modTime int64
}

var versions = struct {
	sync.Mutex
	known map[build]string
}{known: map[build]string{}}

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
			continue
		}
		wait.Go(func() {
			found[i] = &Status{ID: id, Version: sayVersion(ctx, copy.Program, copy.Real, personEnv(path, filepath.Dir(copy.Program)))}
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

func sayVersion(ctx context.Context, program, real string, env []string) string {
	info, err := os.Stat(real)
	if err != nil {
		return ""
	}
	key := build{path: real, size: info.Size(), modTime: info.ModTime().UnixNano()}
	versions.Lock()
	version, known := versions.known[key]
	versions.Unlock()
	if known {
		return version
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "--version")
	cmd.Dir, cmd.Env, cmd.WaitDelay = "/", env, 2*time.Second
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	version = anyVersionRe.FindString(string(out))
	versions.Lock()
	versions.known[key] = version
	versions.Unlock()
	return version
}

package agentupkeep

import (
	"context"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

var anyVersionRe = regexp.MustCompile(`\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+)?`)

// shown is the agent's row on the computer's page, nil when it is not
// installed: what the last pass knows, corrected by what the agent says now.
func (k *keeper) shown(ctx context.Context) *Status {
	if pending := k.status(); pending.Reason == ReasonRecovery {
		k.mu.Lock()
		cut, failed := k.rec.Installing, k.rec.Reason == ReasonRecovery
		k.mu.Unlock()
		if cut != nil && !k.Installing() {
			read, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			v, err := k.installedVersion(read, k.path(), cut.Copy)
			pending.Version = v
			if failed && err != nil && !noVerdict(err) && !cut.Broken && stable(cut.From) {
				pending.LastWorkingVersion = cut.From
				pending.Command = cut.repairCommand(k.id)
			}
		}
		return &pending
	}
	copy, err := k.resolve(k.command())
	if k.goneInInstall(copy) {
		status := k.status()
		return &status
	}
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	version, err := k.version(ctx, copy.Program, personEnv(k.path(), filepath.Dir(copy.Program)))
	status := k.status()
	switch {
	case k.Installing(), status.Reason == ReasonBroken && err != nil:
	case err != nil && !noVerdict(err):
		status = Status{ID: k.id, Reason: ReasonBroken, Cause: cause(err), Updating: status.Updating}
	case err != nil:
		status.Version = ""
	case version != status.Version:
		// Updated by hand since the last pass: its reason is over.
		if !status.Service {
			status = Status{ID: k.id, Updating: status.Updating}
		}
		status.Version = version
	}
	return &status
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

// goneInInstall: the agent of an install that is under way or was cut off is
// not in its place. It is still the person's, whatever other copy is found.
func (k *keeper) goneInInstall(found agentcopy.Copy) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.rec.Installing != nil && !samePlace(found, k.rec.Installing.Copy)
}

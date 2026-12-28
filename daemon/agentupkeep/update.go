package agentupkeep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/hostdeps"
)

// One boundary for every command that can change an installation. The
// original context stays attached through the last check, including a
// fallback after another command and a service update.
type updateRequest struct {
	cliVersion          string
	copy                agentcopy.Copy
	path, from, version string
	source              source
	service             backgroundService
	cut                 *installing
	lock                *os.File
	started             bool
	held                hold
	leave               *left
}

var errDeferred = errors.New("update deferred")

func (k *keeper) startUpdate(ctx context.Context, u *updateRequest, run func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if checked, ok := u.source.(checkedSource); ok {
		if err := checked.confirmRelease(ctx, u.version); err != nil {
			return err
		}
	}
	c := u.copy
	if c.Unconfirmed || !hostdeps.RefreshLoginSettings(k.command(), c.Launcher) {
		u.leave = &left{Code: ReasonSettings}
		return errDeferred
	}
	if c.Launcher != "" {
		current, err := k.resolve(k.command())
		if err != nil || !samePlace(current, c) || current.Unconfirmed {
			return errInstallChanged
		}
		now, err := k.version(ctx, current.Program, personEnv(u.path, filepath.Dir(current.Program)))
		want := u.from
		if u.service != nil {
			want = u.cliVersion
		}
		if u.cut != nil && u.cut.Broken {
			if err == nil { // repaired since the trial
				return errInstallChanged
			}
		} else if err != nil || now != want {
			return errInstallChanged
		}
		c = current
		if u.cut != nil && u.cut.Original != nil {
			now, err := revisions(u.cut.paths())
			if err != nil || !slices.Equal(now, u.cut.Original) {
				return errInstallChanged
			}
		}
	}
	if u.service != nil {
		if u.service.Version() != u.from {
			return errInstallChanged
		}
		if startupCheckOff(codexHomeDir()) {
			u.leave = &left{Code: ReasonTurnedOff}
			return errDeferred
		}
		u.leave = u.service.Left()
		if u.leave != nil {
			return errDeferred
		}
		if serviceAtWork(ctx, u.service) {
			u.held = serviceTurn
		}
	} else {
		next, leave := k.source(c, u.path)
		if leave != nil || next == nil {
			u.leave = leave
			return errDeferred
		}
		if checked, ok := u.source.(checkedSource); ok && !checked.sameChannel(next) {
			return errInstallChanged
		}
		if k.cutsService(ctx, u.source) {
			u.held = serviceTurn
		}
	}
	if u.held == free {
		u.held = k.holding(c)
	}
	if u.held != free {
		return errDeferred
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	u.started = true
	return run(outliving(ctx, u.lock))
}

func (k *keeper) apply(ctx context.Context, src source, trials, path string, r *record, own bool) bool {
	cut := r.Installing
	wait, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	lock, err := takeInstallLock(wait, filepath.Join(k.opts.StateDir, "agent-install.lock"))
	u := &updateRequest{copy: cut.Copy, source: src, cut: cut, from: cut.From, version: cut.To, path: path, lock: lock}
	fallback := false
	if err == nil {
		defer lock.Close()
		err = k.startUpdate(ctx, u, func(run context.Context) error {
			if own {
				done, err := k.updatesItself(run, cut.Copy, src, cut.To, path)
				_, only := src.(*ownWay)
				fallback = !done && !only
				return err
			}
			err := src.Install(run, trials, cut.To)
			fallback = err != nil && holdsTried(src)
			return err
		})
	}
	if !u.started || errors.Is(err, errManualUpdate) || errors.Is(err, errInstallChanged) {
		if ctx.Err() != nil {
			return false
		}
		_, r.Installing = cut.Kept.drop(), nil
		switch {
		case u.held != free:
			r.waits(u.held)
		case u.leave != nil:
			r.Reason, r.Command = u.leave.Code, u.leave.Command
		case errors.Is(err, errInstallChanged), errors.Is(err, errDeferred):
			r.RetryAt = k.now().Add(pollEvery)
		case errors.Is(err, errManualUpdate), errors.Is(err, errCaskChanged):
			r.Reason = ReasonManual
		case errors.Is(err, errCaskPinned):
			r.Reason = ReasonPinned
		default:
			r.Reason, r.Cause, r.RetryAt = ReasonFailed, cause(err), k.now().Add(soon)
		}
		return false
	}
	// Only the writer records what actually landed. Persist before checking
	// cancellation: the next daemon must never invent this observation.
	cut.Succeeded = err == nil
	if cut.capture() != nil || k.keepRecord(*r) != nil {
		k.preserve(r)
		return false
	}
	if fallback && len(cut.Original) > 0 && slices.Equal(cut.Original, cut.Written) && !cut.Broken {
		k.complete(r, cut.From)
		return ctx.Err() == nil
	}
	k.finishUpdate(ctx, path, r, err)
	if fallback && ctx.Err() == nil && r.Installing == nil && r.Version == cut.From && r.Reason == ReasonFailed {
		r.Reason, r.Cause = "", ""
		return true
	}
	return false
}

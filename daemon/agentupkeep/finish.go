package agentupkeep

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

func (k *keeper) probeInstalled(ctx context.Context, path string, c agentcopy.Copy) (verdict, error) {
	dir, err := k.trialFolder()
	if err != nil {
		return verdict{}, errCheckLate
	}
	defer os.RemoveAll(dir)
	return k.check(ctx, trial{Program: c.Program, Dir: dir, PATH: joinPath(append([]string{filepath.Dir(c.Program)}, filepath.SplitList(path)...)...)})
}

// Only an installer which recorded its result can enter here. A failed
// command may have changed the package. Check the exact files it left,
// including the receipt, before deciding whether to put the backup back.
func (k *keeper) finishUpdate(ctx context.Context, path string, r *record, installErr error) bool {
	cut := r.Installing
	if !cut.verify() {
		return k.yield(ctx, path, r)
	}
	v, err := k.version(ctx, cut.Copy.Program, personEnv(path, filepath.Dir(cut.Copy.Program)))
	if ctx.Err() != nil {
		return false
	}
	if errors.Is(err, errInstallChanged) {
		return k.yield(ctx, path, r)
	}
	if err != nil && noVerdict(err) {
		cut.Unasked++
		if cut.Unasked < unaskedTries {
			r.Latest, r.Reason, r.Cause, r.RetryAt = cut.To, ReasonBroken, cause(err), k.now().Add(pollEvery)
			return false
		}
	}
	candidate := err == nil && stable(v) && !newer(cut.To, v)
	if cut.Cask != nil && (!cut.Succeeded || v != cut.To || cut.Cask.verify(cut.Copy, cut.Cask.To) != nil) {
		candidate = false
		installErr = errors.Join(installErr, errCaskChanged)
	}
	if candidate && cut.Digest != "" {
		file := cut.Copy.Program
		if cut.Cask != nil {
			file = cut.Cask.binary(cut.Copy)
		}
		digest, e := binaryDigest(file)
		if e != nil || digest != cut.Digest {
			candidate = false
			installErr = errInstallChanged
		}
	}
	var checkErr error
	if candidate && v != cut.From && (cut.Digest != "" || !k.identifies(cut.Copy, v, r.Proof)) {
		tested, e := k.probeInstalled(ctx, path, cut.Copy)
		if e == nil && tested.Version != v {
			e = errors.New("the installed version changed during its check")
		}
		checkErr = e
		candidate = e == nil
	}
	if ctx.Err() != nil {
		return false
	}
	if !cut.verify() {
		return k.yield(ctx, path, r)
	}
	if candidate {
		if k.align != nil && k.stale(v) {
			if held := k.holding(cut.Copy); held != free {
				if k.restoreKnown(ctx, path, r, cut.Written) {
					r.Latest = cut.To
					r.waits(held)
				}
				return false
			}
			k.alignService(ctx, cut.Copy, path, v)
			if ctx.Err() != nil {
				return false
			}
		}
		if !k.identifies(cut.Copy, v, r.Proof) {
			r.Proof = nil
			if hash, e := k.identify(cut.Copy.Program); e == nil {
				r.Proof = &checkProof{Place: cut.Copy, Version: v, Digest: hash}
			}
		}
		k.complete(r, v)
		return true
	}
	if v == cut.From && err == nil && cut.Cask == nil {
		k.complete(r, v)
	} else if !k.restoreKnown(ctx, path, r, cut.Written) {
		return false
	}
	r.Latest, r.Reason, r.Cause = cut.To, ReasonFailed, causeOf(installErr, err)
	if errors.Is(installErr, errNotKnown) {
		r.Reason, r.Cause = ReasonOtherTool, ""
		return false
	}
	if checkErr != nil {
		if r.Proof != nil && r.Proof.Version == v {
			r.Proof = nil
		}
		r.Latest = v
		if errors.Is(checkErr, errCheckLate) {
			r.Cause = checkLateCause
			return false
		}
		r.Reason, r.Skipped, r.Cause = ReasonSkipped, v, ""
	}
	k.report(k.id+" "+r.Latest, "the update did not take, "+k.name+" stays on "+r.Version, errors.Join(installErr, err, checkErr))
	return false
}

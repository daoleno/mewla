package agentupkeep

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

// An interrupted install is not a lock. On startup a Session (including
// Brain) can arrive before the first pass. Wait out any surviving writer,
// then ask the actual executable, following all its links.
func (k *keeper) canStart(ctx context.Context, c agentcopy.Copy) error {
	lock, err := takeInstallLock(ctx, filepath.Join(k.opts.StateDir, "agent-install.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	// A new Session may now use a different working installation.
	if current, e := k.resolve(k.command()); e == nil && !current.Unconfirmed && current.Program != "" {
		c = current
	}
	_, err = k.installedVersion(ctx, k.path(), c)
	return err
}

func (k *keeper) installedVersion(ctx context.Context, path string, c agentcopy.Copy) (string, error) {
	if !filepath.IsAbs(c.Program) {
		return "", os.ErrNotExist
	}
	return k.version(ctx, c.Program, personEnv(path, filepath.Dir(c.Program)))
}

// Without a matching writer observation we can check the program, never
// replace it. The check controls future updates, not permission to run it.
func (k *keeper) yield(ctx context.Context, path string, r *record) bool {
	c := r.Installing.Copy
	k.preserve(r)
	before, statErr := fileRevision(c.Program)
	v, err := k.installedVersion(ctx, path, c)
	if err != nil || ctx.Err() != nil {
		return false
	}
	r.Version = v
	checked, err := k.probeInstalled(ctx, path, c)
	if err != nil || checked.Version != v || ctx.Err() != nil || statErr != nil {
		return false
	}
	if after, err := fileRevision(c.Program); err != nil || before != after {
		return false
	}
	k.complete(r, v)
	return true
}

func (k *keeper) preserve(r *record) {
	r.Proof = nil
	r.Version, r.Latest, r.Command, r.Cause, r.Reason = "", "", "", "", ReasonRecovery
	r.RetryAt = k.now().Add(soon)
}

func (k *keeper) mend(ctx context.Context, path string, r *record) {
	cut := r.Installing
	k.beginInstall(cut.Copy, true)
	wait, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	lock, err := takeInstallLock(wait, filepath.Join(k.opts.StateDir, "agent-install.lock"))
	if err != nil {
		k.preserve(r)
		k.finishInstall(ctx, r)
		return
	}
	// The previous process may have saved a result while we waited.
	if latest := openBook(k.opts.StateDir).records[k.id]; latest.Installing != nil && latest.Installing.Kept.Dir == cut.Kept.Dir {
		*r = latest
		cut = r.Installing
	}
	seen, readErr := revisions(cut.paths())
	switch {
	case len(cut.Written) > 0 && readErr == nil && slices.Equal(seen, cut.Written):
		k.finishUpdate(ctx, path, r, nil)
	case readErr == nil && cut.parked(seen):
		k.restoreKnown(ctx, path, r, seen)
	default:
		// Nothing more can be written. Even a slow protocol check must
		// not hold a launch of a working program.
		lock.Close()
		k.endInstall()
		k.yield(ctx, path, r)
		return
	}
	lock.Close()
	k.finishInstall(ctx, r)
}

// The package manager creates the replacement directory as soon as it
// parks the original. Only a missing launcher and the original release
// itself authorize replacing this partial tree. Metadata alone cannot.
func (cut *installing) parked(seen []string) bool {
	paths := cut.Kept.Paths
	if len(cut.Written) != 0 || len(paths) < 2 || len(cut.Original) < len(paths) ||
		paths[0].Path != cut.Copy.Launcher || present(paths[0].Path) || present(cut.Copy.Program) {
		return false
	}
	if cut.Cask != nil {
		// The old release must be away. Leave a new receipt or a
		// different owner's metadata in place.
		if len(paths) != 7 || present(paths[1].Path) {
			return false
		}
		if present(paths[3].Path+".upgrading") && cut.parkedPath(3) == "" {
			return false
		}
		for _, i := range []int{3, 5, 6} {
			if present(paths[i].Path) && seen[i] != cut.Original[i] {
				return false
			}
		}
	} else if cut.Copy.Manager != agentcopy.NPM || len(paths) != 2 {
		return false
	}
	return cut.parkedPath(1) != ""
}

func (k *keeper) complete(r *record, v string) {
	cut := r.Installing
	_, r.Installing = cut.Kept.drop(), nil
	r.Copy, r.Version, r.Latest, r.Reason, r.Cause = cut.Copy, v, "", "", ""
	r.RetryAt = time.Time{}
	if v != cut.From {
		r.BehindSince = time.Time{}
		if k.opts.Updated != nil {
			k.opts.Updated()
		}
	}
}

func (k *keeper) restoreKnown(ctx context.Context, path string, r *record, veto []string) bool {
	cut := r.Installing
	now, err := revisions(cut.paths())
	if ctx.Err() != nil || err != nil || !slices.Equal(now, veto) || cut.Kept.restore(veto, cut) != nil {
		k.preserve(r)
		return false
	}
	v, err := k.installedVersion(ctx, path, cut.Copy)
	if err != nil || v != cut.From || cut.Cask != nil && cut.Cask.verify(cut.Copy, cut.Cask.From) != nil {
		k.preserve(r)
		return false
	}
	k.complete(r, v)
	return true
}

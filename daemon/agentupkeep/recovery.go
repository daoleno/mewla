package agentupkeep

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

// Recovery is read-only by default. A journal without the writer's
// observation (including 0.5.20) is a description of intent, not ownership.
type diskState int

const (
	unknownFiles diskState = iota
	previousRelease
	targetRelease
	anotherRelease
	partialPackage
	noPackage
)

type entryState int

const (
	entryPresent entryState = iota
	entryMissing
	entryForeign
)

type observation struct {
	state  diskState
	entry  entryState
	starts bool
}

type decision int

const (
	preserveFiles decision = iota
	acceptOriginal
	restoreBackup
)

func recovery(d observation) decision {
	if d.entry == entryForeign {
		return preserveFiles
	}
	switch d.state {
	case previousRelease:
		if d.starts {
			return acceptOriginal
		}
		return restoreBackup
	case targetRelease:
		if !d.starts {
			return restoreBackup
		}
	case partialPackage, noPackage:
		return restoreBackup
	}
	return preserveFiles
}

func (cut *installing) classify(version string) diskState {
	switch version {
	case "":
		return unknownFiles
	case cut.From:
		return previousRelease
	case cut.To:
		return targetRelease
	default:
		return anotherRelease
	}
}

// Read only the recorded absolute paths. A dangling link installed by
// another writer is a file, even when Stat and LookPath cannot find it.
func (k *keeper) inspectDisk(ctx context.Context, path string, cut *installing) observation {
	c := cut.Copy
	unknown := observation{state: unknownFiles}
	if c.Unconfirmed || !filepath.IsAbs(c.Program) {
		return unknown
	}
	entry := entryPresent
	info, err := os.Lstat(c.Program)
	switch {
	case errors.Is(err, os.ErrNotExist):
		entry = entryMissing
	case err != nil:
		return unknown
	case info.Mode()&os.ModeSymlink != 0:
		target, e := os.Readlink(c.Program)
		if e == nil && !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(c.Program), target)
		}
		if e != nil || target != c.Real && (cut.Cask == nil || target != cut.Cask.target(c, cut.Cask.To)) {
			return observation{entry: entryForeign}
		}
	case !info.Mode().IsRegular() || c.Program != c.Real:
		return observation{entry: entryForeign}
	}
	var manifest string
	program := c.Program
	if c.Manager == agentcopy.NPM {
		dir := filepath.Join(c.Root, "lib", "node_modules", c.Package)
		if c.Package == "" || !filepath.IsLocal(c.Package) || !inside(dir, c.Real) ||
			!directPath(c.Root, c.Real) || !directPath(c.Root, filepath.Join(dir, "package.json")) {
			return unknown
		}
		program = c.Real
		var pkg struct{ Name, Version string }
		raw, err := os.ReadFile(filepath.Join(dir, "package.json"))
		switch {
		case err == nil:
			if json.Unmarshal(raw, &pkg) != nil || pkg.Name != c.Package || !stable(pkg.Version) {
				return unknown
			}
			manifest = pkg.Version
		case !errors.Is(err, os.ErrNotExist) || present(filepath.Join(dir, "package.json")):
			return unknown
		}
	} else if c.Manager == agentcopy.Homebrew {
		// A 0.5.20 backup of the whole Caskroom may include other releases.
		if cut.Cask == nil {
			return unknown
		}
		receipt, err := cut.Cask.receipt(c)
		if err != nil || receipt.Source.Tap != "homebrew/cask" {
			return unknown
		}
		switch receipt.Source.Version {
		case cut.Cask.From:
			manifest = cut.From
		case cut.Cask.To:
			manifest = cut.To
		default:
			return observation{state: anotherRelease}
		}
		if entry == entryMissing {
			program = cut.Cask.target(c, receipt.Source.Version)
		}
	} else if c.Manager != agentcopy.Installer {
		return unknown // no safe inference about a manager's shared package store
	}
	if cut.classify(manifest) == anotherRelease {
		return observation{state: anotherRelease, entry: entry}
	}
	file, err := os.Stat(program)
	if errors.Is(err, os.ErrNotExist) {
		if present(program) {
			return unknown
		}
		if manifest != "" {
			return observation{state: cut.classify(manifest), entry: entry}
		}
		if c.Manager == agentcopy.NPM {
			dir := filepath.Join(c.Root, "lib", "node_modules", c.Package)
			items, e := os.ReadDir(dir)
			if e == nil && len(items) == 0 {
				return observation{state: partialPackage, entry: entry}
			}
			if !errors.Is(e, os.ErrNotExist) || present(dir) {
				return unknown
			}
		} else if len(cut.Kept.Paths) != 1 {
			return unknown
		}
		return observation{state: noPackage, entry: entry}
	}
	if err != nil || !file.Mode().IsRegular() || file.Mode().Perm()&0111 == 0 {
		return unknown
	}
	f, err := os.Open(program)
	if err != nil {
		return unknown
	}
	if f.Close() != nil {
		return unknown
	}
	v, err := k.version(ctx, program, personEnv(path, filepath.Dir(program)))
	if err != nil {
		// A package manifest can identify a release that fails at startup.
		// An arbitrary executable that refuses --version has no such identity.
		if manifest == "" || noVerdict(err) {
			return unknown
		}
		return observation{state: cut.classify(manifest), entry: entry}
	}
	if manifest != "" && manifest != v {
		return unknown
	}
	return observation{state: cut.classify(v), entry: entry, starts: entry == entryPresent}
}

// A manifest or executable under a replaced link would describe a
// different package. ENOENT is the only acceptable missing component.
func directPath(root, path string) bool {
	if !inside(root, path) || !filepath.IsAbs(root) {
		return false
	}
	for {
		info, err := os.Lstat(path)
		if err == nil && info.Mode()&os.ModeSymlink != 0 || err != nil && !errors.Is(err, os.ErrNotExist) {
			return false
		}
		if path == root {
			return true
		}
		path = filepath.Dir(path)
	}
}

func inside(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

// No package, backup, or previous trial is discarded on ambiguity.
func (k *keeper) preserve(r *record) {
	r.clearProof()
	r.Version, r.Latest, r.Command, r.Cause, r.Reason = "", "", "", "", ReasonRecovery
	r.RetryAt = k.now().Add(soon)
}

func (k *keeper) mend(ctx context.Context, path string, r *record) bool {
	cut := r.Installing
	k.beginInstall(cut.Copy, true)
	defer k.finishInstall(ctx, r)
	wait, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	lock, err := takeInstallLock(wait, filepath.Join(k.opts.StateDir, "agent-install.lock"))
	if err != nil {
		k.preserve(r)
		return false
	}
	defer lock.Close()
	// A writer may have finished while we waited for the lock.
	if latest := openBook(k.opts.StateDir).records[k.id]; latest.Installing != nil && latest.Installing.Kept.Dir == cut.Kept.Dir && latest.Installing.Finished {
		*r = latest
		cut = r.Installing
	}
	if len(cut.Written) > 0 {
		return k.finishUpdate(ctx, path, r, nil)
	}
	// This observation can veto a restore if anything changes. It is never
	// stored in Written or used as evidence that we made the change.
	seen, err := revisions(cut.paths())
	if err != nil {
		k.preserve(r)
		return false
	}
	disk := k.inspectDisk(ctx, path, cut)
	if ctx.Err() != nil {
		return false
	}
	switch recovery(disk) {
	case acceptOriginal:
		k.complete(r, cut.From)
		return true
	case restoreBackup:
		return k.restoreKnown(ctx, path, r, seen)
	default:
		if disk.state == targetRelease && disk.starts {
			// A working target may be someone else's choice. A failed probe is
			// never permission to uninstall it or mark the release as skipped.
			_, _ = k.probeInstalled(ctx, path, cut.Copy)
		}
		k.preserve(r)
		return false
	}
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
	var originalNPM []string
	if cut.Copy.Manager == agentcopy.NPM {
		originalNPM = cut.Original
	}
	now, err := revisions(cut.paths())
	if ctx.Err() != nil || err != nil || !slices.Equal(now, veto) || cut.Kept.restore(veto, originalNPM) != nil {
		k.preserve(r)
		return false
	}
	v, err := k.version(ctx, cut.Copy.Program, personEnv(path, filepath.Dir(cut.Copy.Program)))
	if err != nil || v != cut.From || cut.Cask != nil && cut.Cask.verify(cut.Copy, cut.Cask.From) != nil {
		k.preserve(r)
		return false
	}
	k.complete(r, v)
	return true
}

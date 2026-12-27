package agentupkeep

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/hostdeps"
)

// fileRevision identifies a generation of a path across a daemon restart.
// A launcher can be retargeted while both version files remain in place.
// Include the directory entries for packages that the manager swaps whole.
func fileRevision(path string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(path, func(name string, d fs.DirEntry, err error) error {
		if name == path && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%q %s %d %d %d\n", name, fileID(info), info.Mode(), info.Size(), info.ModTime().UnixNano())
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(name)
			if err != nil {
				return err
			}
			fmt.Fprintf(h, "%q\n", target)
			if name == path {
				if file, err := os.Stat(name); err == nil {
					fmt.Fprintf(h, "%s %d %d\n", fileID(file), file.Size(), file.ModTime().UnixNano())
				} else if !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
		}
		if filepath.Base(name) == "INSTALL_RECEIPT.json" && info.Mode().IsRegular() {
			raw, err := os.ReadFile(name)
			if err != nil {
				return err
			}
			h.Write(raw)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func binaryDigest(program string) (string, error) {
	f, err := os.Open(program)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", errInstallChanged
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func revisions(paths []string) ([]string, error) {
	var result []string
	for _, path := range paths {
		rev, err := fileRevision(path)
		if err != nil {
			return nil, err
		}
		result = append(result, rev)
	}
	return result, nil
}

func (cut *installing) paths() []string {
	paths := make([]string, 0, len(cut.Kept.Paths)+1)
	for _, item := range cut.Kept.Paths {
		paths = append(paths, item.Path)
	}
	if cut.Copy.Program != "" && !slices.Contains(paths, cut.Copy.Program) {
		paths = append(paths, cut.Copy.Program)
	}
	return paths
}

// capture freezes what the updater actually left, before a version probe or
// protocol check can block. Never take a second snapshot as fresh authority.
func (cut *installing) capture() error {
	if cut.Written != nil {
		return nil
	}
	rev, err := revisions(cut.paths())
	if err != nil {
		return err
	}
	cut.Written = rev
	return nil
}

// A different writer now owns the installation. Give up our journal, not
// their files. In particular neither skip their release nor report it broken.
func (k *keeper) superseded(ctx context.Context, path string, r *record) {
	cut := r.Installing
	_, r.Installing = cut.Kept.drop(), nil
	r.Reason, r.Latest, r.Cause, r.Command = "", "", "", ""
	r.Version = ""
	r.Passed, r.Resumed, r.ResumedFrom = "", "", ""
	r.BehindSince = time.Time{}
	r.RetryAt = k.now().Add(pollEvery)
	if c, err := k.resolve(k.command()); err == nil {
		if v, err := k.version(ctx, c.Program, personEnv(path, filepath.Dir(c.Program))); err == nil {
			if newer(cut.From, v) {
				r.Held = v
			}
			r.Copy, r.Version = c, v
		}
	}
	if k.opts.Updated != nil {
		k.opts.Updated()
	}
}

func (k *keeper) stillOurs(ctx context.Context, path string, r *record) bool {
	if ctx.Err() != nil {
		return false
	}
	now, err := revisions(r.Installing.paths())
	if err != nil {
		r.unknownSettings(k.now())
		return false
	}
	if slices.Equal(now, r.Installing.Written) {
		return true
	}
	k.superseded(ctx, path, r)
	return false
}

// A command which outlived the daemon may have left no completion record.
// A third version belongs to someone else. When the updater stages one
// particular executable, the bytes must also be those it tried.
func (cut *installing) external(version string) bool {
	if version != "" && version != cut.From && version != cut.To && (!cut.Finished || cut.Digest != "") {
		return true
	}
	if cut.Cask != nil && !cut.Cask.owns(cut.Copy) {
		return true
	}
	if cut.Digest == "" || version == cut.From {
		return false
	}
	program := cut.Copy.Program
	if cut.Cask != nil {
		program = cut.Cask.binary(cut.Copy)
	}
	if _, err := os.Stat(program); errors.Is(err, fs.ErrNotExist) {
		return false
	}
	digest, err := binaryDigest(program)
	return err != nil || digest != cut.Digest
}

var errPreferencesChanged = errors.New("update preferences changed")

type heldBack struct{ why hold }

func (e heldBack) Error() string { return "the agent is in use" }

// Check again after all potentially slow staging, backup, locking, and brew
// metadata calls. No further package query runs between this and the write.
func (k *keeper) beforeWrite(ctx context.Context, src source, path string, cut *installing) error {
	if cask, ok := src.(*agentCask); ok {
		got, err := cask.Latest(ctx)
		if err != nil {
			return err
		}
		if got != cut.To {
			return errCaskChanged
		}
	}
	if !hostdeps.RefreshLoginSettings(k.command(), cut.Copy.Launcher) {
		return errPreferencesChanged
	}
	current, err := k.resolve(k.command())
	if err != nil || current != cut.Copy {
		return errInstallChanged
	}
	if !cut.Broken && current.Launcher != "" {
		now, err := k.version(ctx, current.Program, personEnv(path, filepath.Dir(current.Program)))
		if err != nil || now != cut.From {
			return errInstallChanged
		}
	}
	again, leave := k.source(current, path)
	if leave != nil || again == nil || isolatedUpdate(src) && !sameSource(src, again) {
		return errPreferencesChanged
	}
	if cut.Original != nil {
		now, err := revisions(cut.paths())
		if err != nil || !slices.Equal(cut.Original, now) {
			return errInstallChanged
		}
	}
	if !cut.Broken {
		if held := k.holding(current); held != free {
			return heldBack{held}
		}
	}
	return ctx.Err()
}

func (k *keeper) restore(ctx context.Context, path string, r *record) error {
	if !k.stillOurs(ctx, path, r) {
		return errInstallChanged
	}
	cut := r.Installing
	err := cut.Kept.restore(cut.Written)
	if errors.Is(err, errInstallChanged) {
		k.superseded(ctx, path, r)
		return err
	}
	if err == nil && cut.Cask != nil {
		err = cut.Cask.verify(cut.Copy, cut.Cask.From)
	}
	return err
}

// The file identity of the launcher is separate from that of a link's
// target. Casks also have a receipt that names the active version.
type caskChange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

func (c caskChange) binary(copy agentcopy.Copy) string {
	name := "claude"
	if copy.Package == "codex" {
		name = "bin/codex"
	}
	if copy.Package == "antigravity-cli" {
		name = "antigravity"
	}
	return filepath.Join(copy.Root, "Caskroom", copy.Package, c.To, name)
}

func (k *keeper) inspectResult(ctx context.Context, path, version string, runErr error, r *record) bool {
	if !k.stillOurs(ctx, path, r) {
		return false
	}
	cut := r.Installing
	if errors.Is(runErr, errInstallChanged) || cut.external(version) {
		k.superseded(ctx, path, r)
		return false
	}
	return k.stillOurs(ctx, path, r)
}

func (k *keeper) rejectCask(ctx context.Context, path string, r *record, err error) {
	cut := r.Installing
	if err == nil {
		err = errCaskChanged
	}
	if !k.goesBack(ctx, path, r) {
		return
	}
	r.Latest, r.Reason, r.Cause = cut.To, ReasonFailed, cause(err)
	r.Passed, r.Resumed, r.ResumedFrom = "", "", ""
	k.report(k.id+" "+cut.To, "the cask upgrade could not be verified, restored "+cut.From, err)
}

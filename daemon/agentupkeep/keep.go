package agentupkeep

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

// aside is the working copy, set aside before an updater replaces it and
// dropped once the new one has started: its programs as hard links, so it takes
// next to no space of its own, and no network to put back. It is on the install's own disk.
type aside struct {
	Dir   string      `json:"dir"`
	Paths []asidePath `json:"paths"`
}

type asidePath struct {
	Path string `json:"path"`
	// Absent: there was nothing, and going back removes what came since.
	Absent bool `json:"absent,omitempty"`
}

// asideName is the folder's name; nothing else is ever removed whole.
const asideName = ".mewla-kept"

func (a aside) twin(i int) string { return filepath.Join(a.Dir, strconv.Itoa(i)) }

// keep sets paths aside in dir.
func keep(dir string, paths []string) (aside, error) {
	// A shared prefix can hold a pending recovery for a different agent.
	if err := os.MkdirAll(dir, 0700); err != nil {
		return aside{}, err
	}
	folder, err := os.MkdirTemp(dir, asideName+"-")
	if err != nil {
		return aside{}, err
	}
	a := aside{Dir: folder}
	for i, path := range paths {
		err := linkTree(path, a.twin(i))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			_ = a.drop()
			return a, fmt.Errorf("set %s aside: %w", path, err)
		}
		if err != nil {
			if _, there := os.Lstat(path); there == nil {
				_ = a.drop()
				return a, fmt.Errorf("set %s aside: %w", path, err)
			}
		}
		a.Paths = append(a.Paths, asidePath{Path: path, Absent: err != nil})
	}
	return a, nil
}

func (a aside) restore(written []string, cut *installing) error {
	if len(a.Paths) == 0 {
		return errors.New("nothing was set aside")
	}
	// All of it is there, or nothing is touched.
	for i, p := range a.Paths {
		if _, err := os.Lstat(a.twin(i)); err != nil && !p.Absent {
			return err
		}
	}
	for i, p := range a.Paths {
		// Check each destination immediately before moving it. Never use an
		// old observation to remove a newly arrived file or receipt.
		if written != nil {
			got, err := fileRevision(p.Path)
			if err != nil || i >= len(written) || got != written[i] {
				return errInstallChanged
			}
		}
		if cut != nil && len(cut.Written) == 0 && written[i] == cut.Original[i] {
			continue // e.g. Homebrew has not touched the receipt
		}
		// Prefer the manager's exact original, including cask metadata.
		from := a.twin(i)
		if cut != nil {
			if parked := cut.parkedPath(i); parked != "" {
				from = parked
			} else if i == 1 && len(cut.Written) == 0 {
				return errInstallChanged
			}
		}
		if err := a.putBackOne(i, p, from); err != nil {
			return err
		}
	}
	return nil
}

// The original release is path 1 for both managers. Homebrew also
// parks that release's metadata separately at path 3.
func (cut *installing) parkedPath(i int) string {
	if i >= len(cut.Original) || cut.Kept.Paths[i].Absent {
		return ""
	}
	path, original := cut.Kept.Paths[i].Path, cut.Original[i]
	if cut.Copy.Manager == agentcopy.Homebrew && cut.Cask != nil && (i == 1 || i == 3) {
		if rev, err := fileRevision(path + ".upgrading"); err == nil && rev == original {
			return path + ".upgrading"
		}
		return ""
	}
	if cut.Copy.Manager != agentcopy.NPM || i != 1 {
		return ""
	}
	dir := filepath.Dir(path)
	prefix := "." + filepath.Base(path) + "-"
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		if f.IsDir() && strings.HasPrefix(f.Name(), prefix) && len(f.Name()) == len(prefix)+8 {
			candidate := filepath.Join(dir, f.Name())
			if rev, err := fileRevision(candidate); err == nil && rev == original {
				return candidate
			}
		}
	}
	return ""
}

func (a aside) putBackOne(i int, p asidePath, from string) error {
	broken := a.twin(i) + "-broken"
	if err := os.RemoveAll(broken); err != nil {
		return err
	}
	if _, err := os.Lstat(p.Path); err == nil {
		if err := os.Rename(p.Path, broken); err != nil {
			// Never remove a live installation if it cannot be moved aside.
			return err
		}
	}
	if p.Absent {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p.Path), 0o755); err != nil {
		return err
	}
	if os.Rename(from, p.Path) == nil {
		return nil
	}
	return linkTree(from, p.Path)
}

func (a aside) drop() error {
	if base := filepath.Base(a.Dir); base != asideName && !strings.HasPrefix(base, asideName+"-") {
		return nil
	}
	return os.RemoveAll(a.Dir)
}

// linkTree makes to the same as from, its large files hard links where the
// disk allows it.
func linkTree(from, to string) error {
	info, err := os.Lstat(from)
	if err != nil {
		return err
	}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(from)
		if err != nil {
			return err
		}
		return os.Symlink(target, to)
	case info.IsDir():
		if err := os.Mkdir(to, 0o700); err != nil {
			return err
		}
		entries, err := os.ReadDir(from)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := linkTree(filepath.Join(from, entry.Name()), filepath.Join(to, entry.Name())); err != nil {
				return err
			}
		}
		return os.Chmod(to, info.Mode().Perm())
	case info.Mode().IsRegular():
		// A small file (a version note, a manifest) may be written in place,
		// which would change its twin too; a program is replaced.
		if info.Size() > 1<<20 && os.Link(from, to) == nil {
			return nil
		}
		return copyFile(from, to, info.Mode().Perm())
	}
	return nil // a socket or a pipe is no part of a package
}

func copyFile(from, to string, mode fs.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

package agentupkeep

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/daoleno/mewla/daemon/agentcopy"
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
		fmt.Fprintf(h, "%q %s %d %d %d\n", name[len(path):], fileID(info), info.Mode(), info.Size(), info.ModTime().UnixNano())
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
		if (filepath.Base(name) == "INSTALL_RECEIPT.json" || filepath.Base(name) == "package.json") && info.Mode().IsRegular() {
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

// verify compares with the writer's observation. Reading a journal never
// grants ownership of a file found after a restart.
func (cut *installing) verify() bool {
	if len(cut.Written) == 0 || !cut.Finished {
		return false
	}
	now, err := revisions(cut.paths())
	return err == nil && slices.Equal(now, cut.Written)
}

package skills

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Mewla ships no Skills. Up to v0.5.7 it wrote one into the agents' global
// Skills folders, each with this marker holding the hash of what was written;
// those copies are removed here. A folder without the marker is the person's
// own, and a marked one whose files no longer match was edited by the person:
// both are left as they are.
const shippedMarker = ".mewla-bundled"

// RemoveShipped removes the Skills an earlier Mewla wrote under home and
// returns the folders it removed.
func RemoveShipped(home string, env EnvResolver) ([]string, error) {
	if env == nil {
		env = osEnvResolver()
	}
	var removed []string
	var errs []error
	for _, agent := range supportedAgents {
		root := globalSkillsDir(Adapters[agent], home, env)
		entries, err := os.ReadDir(root)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		for _, entry := range entries {
			target := filepath.Join(root, entry.Name())
			if !entry.IsDir() || !untouchedShipped(target) {
				continue
			}
			if err := os.RemoveAll(target); err != nil {
				errs = append(errs, err)
				continue
			}
			removed = append(removed, target)
		}
	}
	return removed, errors.Join(errs...)
}

// untouchedShipped reports whether dir is exactly what an earlier Mewla wrote:
// its marker and regular files that still hash to it.
func untouchedShipped(dir string) bool {
	marker, err := os.ReadFile(filepath.Join(dir, shippedMarker))
	if err != nil {
		return false
	}
	files := map[string][]byte{}
	err = filepath.WalkDir(dir, func(p string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil || rel == shippedMarker {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > 1<<20 || len(files) > 64 {
			return errors.New("not as written")
		}
		files[filepath.ToSlash(rel)], err = os.ReadFile(p)
		return err
	})
	return err == nil && shippedHash(files) == strings.TrimSpace(string(marker))
}

// shippedHash is the hash the marker holds.
func shippedHash(files map[string][]byte) string {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		fmt.Fprintf(h, "%s\x00%d\x00", name, len(files[name]))
		h.Write(files[name])
	}
	return hex.EncodeToString(h.Sum(nil))
}

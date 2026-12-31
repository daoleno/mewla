package gc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/daoleno/mewla/daemon/platform"
)

// Cargo never deletes what it built before, so a target folder several
// Sessions share only grows. One in the shared cache that is over BuildLimit
// is cleared between builds: the next build starts from nothing.
//
// Only what cargo itself makes is deleted: the profile folders (debug,
// release, …) of a target folder. A CACHEDIR.TAG alone clears nothing, since
// uv marks its downloads with one and every virtual environment too.
const (
	// BuildLimit is what a target folder may hold. A full build of our largest
	// takes about 11 GiB (debug and describe, 2026-12), so a folder over it
	// holds mostly what older sources left.
	BuildLimit int64 = 30 << 30
	// BuildQuiet is how long nothing may have been written in it: a script
	// may still copy what cargo just finished.
	BuildQuiet = time.Hour

	buildDepth = 3
	cacheTag   = "CACHEDIR.TAG"
)

// cacheTagText is the file cargo wants in a target folder before cargo clean
// deletes it; it writes one only into a folder it made itself.
const cacheTagText = `Signature: 8a477f597d28d172789f06886806bc55
# This file is a cache directory tag created by mewla gc for cargo.
# For information about cache directory tags see https://bford.info/cachedir/
`

// buildFolder is one cargo target folder and its profile folders.
type buildFolder struct {
	path     string
	profiles []string
}

func buildRound(l Look, take bool) ([]Verdict, error) {
	return buildRoundOver(l, take, BuildLimit)
}

func buildRoundOver(l Look, take bool, limit int64) ([]Verdict, error) {
	verdicts := []Verdict{}
	var errs []error
	for _, b := range findBuilds(resolved(CacheDir(l.Root)), buildDepth) {
		v := Verdict{Path: b.path}
		bytes, changed, err := b.measure()
		v.Bytes = bytes
		switch {
		case err != nil:
			v.Why = "cannot read it: " + err.Error()
		case bytes <= limit:
			v.Why = fmt.Sprintf("under its limit of %d GiB", limit>>30)
		case l.now().Sub(changed) < BuildQuiet:
			v.Why = "over its limit, but built in less than an hour ago"
		default:
			v.Why, err = clearBuild(l, b, take)
			v.Takes = v.Why == ""
			if v.Takes {
				v.Why = fmt.Sprintf("over its limit of %d GiB, and no build runs in it", limit>>30)
			}
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", b.path, err))
		}
		if v.Takes && take {
			Record(l.Root, Event{At: l.now(), Action: ActionEvicted, Kind: SizeCache, Subject: b.path, Bytes: bytes, Detail: v.Why})
		}
		if take {
			b.tag()
		}
		verdicts = append(verdicts, v)
	}
	return verdicts, errors.Join(errs...)
}

// findBuilds finds the target folders at most depth folders below dir. dir
// itself is never one.
func findBuilds(dir string, depth int) []buildFolder {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var found []buildFolder
	for _, entry := range entries {
		if !entry.IsDir() { // a symlink is none
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if profiles := profilesOf(path); len(profiles) > 0 {
			found = append(found, buildFolder{path: path, profiles: profiles})
		} else if depth > 1 {
			found = append(found, findBuilds(path, depth-1)...)
		}
	}
	return found
}

// profilesOf lists the profile folders of a target folder: its own, and
// those of the platforms below it (target/aarch64-apple-darwin/debug).
func profilesOf(dir string) []string {
	var profiles []string
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if isProfile(path) {
			profiles = append(profiles, path)
			continue
		}
		below, _ := os.ReadDir(path)
		for _, b := range below {
			if sub := filepath.Join(path, b.Name()); b.IsDir() && isProfile(sub) && !isProfile(dir) {
				profiles = append(profiles, sub)
			}
		}
	}
	return profiles
}

// isProfile reports whether cargo made dir: only it keeps fingerprints.
func isProfile(dir string) bool {
	for _, name := range []string{".fingerprint", "deps"} {
		if info, err := os.Lstat(filepath.Join(dir, name)); err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

func (b buildFolder) measure() (int64, time.Time, error) {
	use := newDiskUse()
	var changed time.Time
	for _, profile := range b.profiles {
		err := filepath.WalkDir(profile, func(_ string, entry fs.DirEntry, err error) error {
			if errors.Is(err, os.ErrNotExist) {
				return nil // a build is replacing it
			}
			if err != nil {
				return err
			}
			info, err := entry.Info()
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			use.add(info)
			if info.ModTime().After(changed) {
				changed = info.ModTime()
			}
			return nil
		})
		if err != nil {
			return use.bytes, changed, err
		}
	}
	return use.bytes, changed, nil
}

// clearBuild empties the profile folders of b, or says why not. Cargo holds
// its lock files for the whole of a build; this holds them while it deletes
// and leaves them in place, so a build that starts meanwhile waits, then
// builds from nothing.
func clearBuild(l Look, b buildFolder, take bool) (why string, err error) {
	keeps, err := readKeeps(l.Root)
	if err != nil {
		return "cannot read what is kept: " + err.Error(), nil
	}
	if keptIn(keeps, b.path) {
		return "kept", nil
	}
	usage, err := l.holders()
	if err != nil {
		return "cannot read which processes use it: " + err.Error(), nil
	}
	if pid, used := usage.Uses(b.path); used {
		return "over its limit, but process " + itoa(pid) + " uses it", nil
	}
	for _, profile := range b.profiles {
		locks, err := filepath.Glob(filepath.Join(profile, ".cargo*lock"))
		if err != nil {
			return "cannot read its locks: " + err.Error(), nil
		}
		// The oldest name, which every cargo takes, is made when it is missing.
		if own := filepath.Join(profile, ".cargo-lock"); take && !slices.Contains(locks, own) {
			locks = append(locks, own)
		}
		for _, lock := range locks {
			flags := os.O_RDWR
			if take {
				flags |= os.O_CREATE
			}
			file, err := os.OpenFile(lock, flags, 0o644)
			if err != nil {
				return "cannot read its locks: " + err.Error(), nil
			}
			defer file.Close() // releases it
			free, err := platform.TryLock(file)
			if err != nil {
				return "cannot read its locks: " + err.Error(), nil
			}
			if !free {
				return "over its limit, but a build runs in it", nil
			}
		}
	}
	if !take {
		return "", nil
	}
	for _, profile := range b.profiles {
		entries, err := os.ReadDir(profile)
		if err != nil {
			return "it could not be cleared: " + err.Error(), err
		}
		// The fingerprints go first: without them cargo builds a unit again,
		// so a clearing that is cut short leaves nothing taken for built.
		errs := []error{RemoveTree(filepath.Join(profile, ".fingerprint"))}
		for _, entry := range entries {
			if matched, _ := filepath.Match(".cargo*lock", entry.Name()); matched || entry.Name() == ".fingerprint" {
				continue
			}
			errs = append(errs, RemoveTree(filepath.Join(profile, entry.Name())))
		}
		if err := errors.Join(errs...); err != nil {
			return "it could not be cleared: " + err.Error(), err
		}
	}
	return "", nil
}

// tag gives a target folder the CACHEDIR.TAG cargo clean asks for. Only one
// cargo marked as its own (.rustc_info.json) gets it.
func (b buildFolder) tag() {
	if _, err := os.Stat(filepath.Join(b.path, ".rustc_info.json")); err != nil {
		return
	}
	file, err := os.OpenFile(filepath.Join(b.path, cacheTag), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return
	}
	_, _ = file.WriteString(cacheTagText)
	_ = file.Close()
}

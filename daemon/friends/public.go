package friends

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// maxPublicProjects and maxPublicNameRunes keep the list a short sentence, not
// a dump of every folder.
const (
	maxPublicProjects  = 100
	maxPublicNameRunes = 64
)

// PlatformName is the platform Friends runs on. Naming it on Friends reveals
// nothing, so it is always allowed.
const PlatformName = "Mewla"

func (s *Store) publicPath() string { return filepath.Join(s.Dir, "public.json") }

type publicFile struct {
	Projects []string `json:"projects"`
}

// Public lists the projects the person declared public, in the spelling they
// typed. It works whether or not Friends is on: the list is the person's
// statement about their projects, not part of the account.
func (s *Store) Public() ([]string, error) {
	raw, err := os.ReadFile(s.publicPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var file publicFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("public.json is not readable: %w", err)
	}
	return file.Projects, nil
}

func (s *Store) savePublic(projects []string) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(publicFile{Projects: projects})
	if err != nil {
		return err
	}
	return atomicfile.Write(s.publicPath(), raw, 0o600)
}

// AddPublic declares a project public. Names are matched the way Terms are
// (case, separators and camelCase do not matter), so adding it twice keeps one
// entry. It reports whether the list changed.
func (s *Store) AddPublic(name string) (changed bool, err error) {
	name = strings.TrimSpace(name)
	key := squash(name)
	switch {
	case key == "":
		return false, errors.New("a project name needs letters or digits")
	case len([]rune(name)) > maxPublicNameRunes:
		return false, fmt.Errorf("a project name is at most %d characters", maxPublicNameRunes)
	}
	projects, err := s.Public()
	if err != nil {
		return false, err
	}
	for _, have := range projects {
		if squash(have) == key {
			return false, nil
		}
	}
	if len(projects) >= maxPublicProjects {
		return false, fmt.Errorf("at most %d public projects", maxPublicProjects)
	}
	return true, s.savePublic(append(projects, name))
}

// RemovePublic takes a project off the list and reports whether it was there.
func (s *Store) RemovePublic(name string) (changed bool, err error) {
	key := squash(name)
	projects, err := s.Public()
	if err != nil {
		return false, err
	}
	kept := make([]string, 0, len(projects))
	for _, have := range projects {
		if key == "" || squash(have) != key {
			kept = append(kept, have)
		}
	}
	if len(kept) == len(projects) {
		return false, nil
	}
	return true, s.savePublic(kept)
}

// publicNames are the names a post may carry: the projects the person declared
// public, and the platform. Both go to the scrubber's Allow.
func (l *Local) publicNames() []string {
	projects, _ := l.store().Public()
	return projects
}

// Public lists this computer's public projects.
func (l *Local) Public() []string { return l.publicNames() }

// ErrNotAProject means a name is one of this computer's own identifiers, which
// a public project must never unblock.
var ErrNotAProject = errors.New("that is the name of this computer or its user, not a project; Friends keeps blocking it")

// AddPublic declares a project public on this computer. The scrubber's Allow
// matches by name, so a project called like the host or the user would
// unblock them too; those are refused.
func (l *Local) AddPublic(name string) (bool, error) {
	key := squash(name)
	if key != "" {
		for _, own := range l.ownNames() {
			if squash(own) == key {
				return false, ErrNotAProject
			}
		}
	}
	return l.store().AddPublic(name)
}

// RemovePublic takes a project off the public list.
func (l *Local) RemovePublic(name string) (bool, error) { return l.store().RemovePublic(name) }

// ownNames are the host, user and home names the scrubber always blocks.
func (l *Local) ownNames() []string {
	var names []string
	if host, err := os.Hostname(); err == nil {
		names = append(names, host)
		if short, _, found := strings.Cut(host, "."); found {
			names = append(names, short)
		}
	}
	if current, err := user.Current(); err == nil {
		names = append(names, current.Username, current.Name)
	}
	if home, err := os.UserHomeDir(); err == nil {
		names = append(names, filepath.Base(home))
	}
	return names
}

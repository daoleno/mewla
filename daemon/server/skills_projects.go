package server

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

// maxSkillsProjects bounds the projects the Skills page offers.
const maxSkillsProjects = 24

// skillsProjects: the folders the person's Sessions work in that are on this computer now, newest
// first. Extensions offers them as the projects whose Skills it can show; nothing picks one.
func (s *Server) skillsProjects() []string {
	if s == nil {
		return nil
	}
	sessions := s.currentVisibleWorkerSessions()
	workers := make([]classifier.Worker, 0, len(sessions))
	for _, worker := range sessions {
		// An ended Session keeps the folder of its last run.
		workers = append(workers, s.endedRunWorker(*worker))
	}
	home, _ := os.UserHomeDir()
	return knownProjectFolders(workers, home, isDirectory)
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// knownProjectFolders: each Session folder once, newest Session first, only folders that exist.
// Home and the root are no project: a project's Skills there are the global ones.
func knownProjectFolders(workers []classifier.Worker, home string, exists func(string) bool) []string {
	type folder struct {
		path string
		at   time.Time
	}
	newest := map[string]time.Time{}
	for _, worker := range workers {
		path := strings.TrimSpace(worker.Cwd)
		if path == "" || !filepath.IsAbs(path) {
			continue
		}
		path = filepath.Clean(path)
		at := worker.UpdatedAt
		if worker.StartedAt.After(at) {
			at = worker.StartedAt
		}
		if known, ok := newest[path]; !ok || at.After(known) {
			newest[path] = at
		}
	}
	cleanHome := ""
	if strings.TrimSpace(home) != "" {
		cleanHome = filepath.Clean(home)
	}
	folders := make([]folder, 0, len(newest))
	for path, at := range newest {
		if path == cleanHome || filepath.Dir(path) == path {
			continue
		}
		folders = append(folders, folder{path: path, at: at})
	}
	sort.Slice(folders, func(i, j int) bool {
		if !folders[i].at.Equal(folders[j].at) {
			return folders[i].at.After(folders[j].at)
		}
		return folders[i].path < folders[j].path
	})
	out := make([]string, 0, len(folders))
	for _, candidate := range folders {
		if len(out) == maxSkillsProjects {
			break
		}
		if exists(candidate.path) {
			out = append(out, candidate.path)
		}
	}
	return out
}

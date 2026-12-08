package server

import (
	"slices"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

func TestKnownProjectFoldersAreSessionFoldersNewestFirstThatExist(t *testing.T) {
	at := func(minute int) time.Time { return time.Date(2026, 12, 8, 10, minute, 0, 0, time.UTC) }
	workers := []classifier.Worker{
		{ID: "a", Cwd: "/work/alpha", UpdatedAt: at(1)},
		{ID: "b", Cwd: "/work/beta/", UpdatedAt: at(5)},
		{ID: "c", Cwd: "/work/alpha", UpdatedAt: at(9)},
		{ID: "d", Cwd: "/work/gone", UpdatedAt: at(7)},
		{ID: "e", Cwd: "/home/me", UpdatedAt: at(8)},
		{ID: "f", Cwd: "/", UpdatedAt: at(8)},
		{ID: "g", Cwd: "relative/path", UpdatedAt: at(8)},
		{ID: "h", Cwd: "  ", UpdatedAt: at(8)},
		{ID: "i", Cwd: "/work/started", StartedAt: at(6)},
	}
	exists := func(path string) bool { return path != "/work/gone" }
	got := knownProjectFolders(workers, "/home/me/", exists)
	want := []string{"/work/alpha", "/work/started", "/work/beta"}
	if !slices.Equal(got, want) {
		t.Fatalf("projects = %v, want %v", got, want)
	}
}

func TestKnownProjectFoldersAreBounded(t *testing.T) {
	workers := make([]classifier.Worker, 0, maxSkillsProjects+5)
	for i := range maxSkillsProjects + 5 {
		workers = append(workers, classifier.Worker{Cwd: "/p/" + string(rune('a'+i)), UpdatedAt: time.Unix(int64(i), 0)})
	}
	if got := knownProjectFolders(workers, "", func(string) bool { return true }); len(got) != maxSkillsProjects {
		t.Fatalf("len = %d", len(got))
	}
	if got := knownProjectFolders(nil, "", func(string) bool { return true }); len(got) != 0 {
		t.Fatalf("no Sessions = %v", got)
	}
}

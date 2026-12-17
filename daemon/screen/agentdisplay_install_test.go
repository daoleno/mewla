package screen

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// installBackend is a backend whose agents' display needs a driver (Windows's).
type installBackend struct {
	*FakeBackend
	dirs    []string
	install error
}

func (b *installBackend) AddAgentDisplay(dir string, done func(error)) {
	b.dirs = append(b.dirs, dir)
	if done != nil {
		done(b.install)
	}
}

// Agents always get their display: every start adds it, with nothing to turn on
// and nothing kept about it.
func TestEveryStartAddsTheAgentDisplay(t *testing.T) {
	dir := t.TempDir()
	for i := 1; i <= 2; i++ {
		b := &installBackend{FakeBackend: NewFakeBackend(64, 48)}
		NewServiceWith(dir, b).addAgentDisplay()
		if len(b.dirs) != 1 || b.dirs[0] != dir {
			t.Fatalf("start %d: the backend heard %v", i, b.dirs)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, configFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a choice was kept: %v", err)
	}
}

// A refused install is said in the log; the next start asks again.
func TestARefusedInstallIsAskedAgainAtTheNextStart(t *testing.T) {
	dir := t.TempDir()
	b := &installBackend{FakeBackend: NewFakeBackend(64, 48), install: errors.New("not given")}
	NewServiceWith(dir, b).addAgentDisplay()
	again := &installBackend{FakeBackend: NewFakeBackend(64, 48)}
	NewServiceWith(dir, again).addAgentDisplay()
	if len(again.dirs) != 1 {
		t.Fatalf("the next start heard %v", again.dirs)
	}
}

func TestAComputerWithNothingToInstallIsLeftAlone(t *testing.T) {
	NewServiceWith(t.TempDir(), NewFakeBackend(64, 48)).addAgentDisplay()
}

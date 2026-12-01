//go:build linux || darwin

package watcher

import (
	"os"

	"github.com/daoleno/mewla/daemon/gc"
)

// scratchOf is unit's scratch while it is still there and still marked as
// the unit's own.
func (m *portableDelegatedResourceManager) scratchOf(unit string) (string, bool) {
	dir, err := m.resourceTempDir(unit)
	if err != nil {
		return "", false
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return "", false
	}
	if marked, ok := readDelegatedTempMarker(dir); !ok || marked != unit {
		return "", false
	}
	return dir, true
}

// unitOfSession is the unit the GC ledger last bound to Session id.
func (m *portableDelegatedResourceManager) unitOfSession(id string) string {
	if m.tempRoot == "" {
		return ""
	}
	unit := gc.UnitOfSession(m.stateRoot(), id)
	if !validDelegatedResourceUnit(m.owner, unit) {
		return ""
	}
	return unit
}

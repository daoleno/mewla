//go:build linux || darwin

package watcher

import (
	"errors"
	"sort"
	"testing"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/userunit"
	"github.com/daoleno/mewla/daemon/workerproc"
)

// KeepSharedServicesApart moves an agent's background service (Codex's) out of
// the unit of the Session or session host it was first started in, where the
// end of that unit would end it for every terminal on the computer. The
// processes go on undisturbed. Only Linux has such units.
func KeepSharedServicesApart() {
	// A test never moves the processes of the computer it runs on.
	if testing.Testing() || !userunit.Available() {
		return
	}
	records, err := workerproc.Processes(true)
	if err != nil {
		logger.Warn("cannot look for shared agent services", applog.Err(err))
		return
	}
	var pids []int
	for pid := range workerproc.SharedServices(records) {
		if userunit.InMewlaUnit(pid) {
			pids = append(pids, pid)
		}
	}
	if len(pids) == 0 {
		return
	}
	sort.Ints(pids)
	scope, err := userunit.PlaceApart(pids, "mewla-codex-service", "Codex background service")
	if err != nil {
		if !errors.Is(err, userunit.ErrUnsupported) {
			logger.Warn("cannot keep Codex's background service apart from the Session it was started in", applog.Err(err), "pids", pids)
		}
		return
	}
	logger.Info("Codex's background service runs apart from the Session it was started in", "scope", scope, "pids", pids)
}

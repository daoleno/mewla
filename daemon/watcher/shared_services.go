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

// KeepSharedServicesApart moves an agent's background service (Codex's, OpenCode's) out of
// the unit of the Session or session host it was first started in, where the
// end of that unit would end it for every terminal on the computer. The
// processes go on undisturbed. Only Linux has such units.
func KeepSharedServicesApart() {
	// A test never moves the processes of the computer it runs on.
	if testing.Testing() || !userunit.Available() {
		return
	}
	placeSharedServicesApart(sharedServicePlacer{
		services: func() (roots, all map[int]workerproc.Process, err error) {
			records, err := workerproc.Processes(true)
			return workerproc.SharedServiceRoots(records), workerproc.SharedServices(records), err
		},
		inUnit: userunit.InMewlaUnit,
		place: func(pids []int) (string, error) {
			return userunit.PlaceApart(pids, "mewla-agent-service", "Background service of a coding agent")
		},
	})
}

type sharedServicePlacer struct {
	services func() (roots, all map[int]workerproc.Process, err error)
	inUnit   func(pid int) bool
	place    func(pids []int) (string, error)
}

// placeSharedServicesApart moves the services first, then what they run: what
// they start from then on is born beside them. systemd refuses a whole list
// for one process that has just ended, so each refusal is asked again with a
// new one.
func placeSharedServicesApart(p sharedServicePlacer) {
	const tries = 5
	for _, childrenToo := range []bool{false, true} {
		var err error
		for range tries {
			var roots, all map[int]workerproc.Process
			if roots, all, err = p.services(); err != nil {
				break
			}
			if childrenToo {
				roots = all
			}
			var pids []int
			for pid := range roots {
				if p.inUnit(pid) {
					pids = append(pids, pid)
				}
			}
			if len(pids) == 0 {
				break
			}
			sort.Ints(pids)
			var scope string
			if scope, err = p.place(pids); err == nil {
				logger.Info("an agent's background service runs apart from the Session it was started in", "scope", scope, "pids", pids)
				break
			}
			if errors.Is(err, userunit.ErrUnsupported) {
				return
			}
		}
		if err != nil {
			logger.Warn("cannot keep an agent's background service apart from the Session it was started in", applog.Err(err))
		}
	}
}

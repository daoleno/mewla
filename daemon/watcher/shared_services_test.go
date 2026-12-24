//go:build linux || darwin

package watcher

import (
	"errors"
	"slices"
	"testing"

	"github.com/daoleno/mewla/daemon/workerproc"
)

// A child of the service that ends between the list and the move made systemd
// refuse the whole move, and the Session's end then ended the service.
func TestTheServiceIsMovedEvenWhenOneOfItsChildrenHasJustEnded(t *testing.T) {
	const service, updater, child, ending = 20, 30, 21, 22
	list := func(pids ...int) map[int]workerproc.Process {
		found := map[int]workerproc.Process{}
		for _, pid := range pids {
			found[pid] = workerproc.Process{PID: pid}
		}
		return found
	}
	apart := map[int]bool{}
	reads, refused := 0, 0
	placeSharedServicesApart(sharedServicePlacer{
		services: func() (map[int]workerproc.Process, map[int]workerproc.Process, error) {
			reads++
			if reads < 4 { // the ending child is still listed twice after it is gone
				return list(service, updater), list(service, updater, child, ending), nil
			}
			return list(service, updater), list(service, updater, child), nil
		},
		inUnit: func(pid int) bool { return !apart[pid] },
		place: func(pids []int) (string, error) {
			if slices.Contains(pids, ending) {
				refused++
				return "", errors.New("No such process")
			}
			for _, pid := range pids {
				apart[pid] = true
			}
			return "scope", nil
		},
	})
	if !apart[service] || !apart[updater] || !apart[child] {
		t.Fatalf("moved %v", apart)
	}
	if refused == 0 {
		t.Fatal("the test met no refusal")
	}
}

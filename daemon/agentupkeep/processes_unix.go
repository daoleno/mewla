//go:build !windows

package agentupkeep

import (
	"os"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/workerproc"
)

// processes are this user's whose arguments match; tests replace it.
var processes = running

func running(match func(args []string) bool) []process {
	records, err := workerproc.Processes(false)
	if err != nil {
		logger.Info("cannot list processes", applog.Err(err))
		return nil
	}
	var found []process
	for pid, p := range records {
		if p.UID != os.Getuid() || pid == os.Getpid() {
			continue
		}
		if args := workerproc.Args(pid); len(args) > 0 && match(args) {
			found = append(found, process{args: args, session: p.WorkerID})
		}
	}
	return found
}

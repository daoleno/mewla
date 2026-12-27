//go:build !windows

package agentupkeep

import (
	"os"
	"runtime"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/workerproc"
)

// processes are this user's whose arguments match, and whether that could be
// found out; tests replace it.
var processes = running

func running(match func(args []string) bool) ([]process, bool) {
	records, err := workerproc.Processes(false)
	if err != nil {
		logger.Info("cannot list processes", applog.Err(err))
		return nil, false
	}
	var found []process
	for pid, p := range records {
		// macOS lists them without their user, and gives no arguments of
		// another one's.
		if pid == os.Getpid() || (runtime.GOOS != "darwin" && p.UID != os.Getuid()) {
			continue
		}
		if args := workerproc.Args(pid); len(args) > 0 && match(args) {
			found = append(found, process{args: args, session: p.WorkerID})
		}
	}
	return found, true
}

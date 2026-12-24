//go:build !windows

package agentupkeep

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/workerproc"
)

// ownGroup puts a command in a session of its own, so that stopping it stops
// everything it runs, and what it leaves on purpose is nobody's child.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

// writable reports whether this user may write in path, or make it.
func writable(path string) bool {
	for unix.Access(path, unix.F_OK) == unix.ENOENT && filepath.Dir(path) != path {
		path = filepath.Dir(path)
	}
	return unix.Access(path, unix.W_OK) == nil
}

func ownedByRoot(path string) bool {
	var info unix.Stat_t
	return unix.Stat(path, &info) == nil && info.Uid == 0
}

// removeOpen takes an open file's name away.
func removeOpen(file *os.File) { _ = os.Remove(file.Name()) }

// takeInstallLock waits for the end of an install that a daemon before this
// one started, and holds the lock until it is closed.
func takeInstallLock(ctx context.Context, path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return file, nil
		}
		if err == unix.EWOULDBLOCK || err == unix.EINTR {
			err = pause(ctx, installPoll)
		}
		if err != nil {
			_ = file.Close()
			return nil, err
		}
	}
}

// execAtWork reports whether a `codex exec` of this copy runs: an agent or a
// script outside Mewla started it, and it works until it ends. A codex open in
// a plain terminal does not say whether it works.
func execAtWork(copy agentcopy.Copy) bool {
	records, err := workerproc.Processes(false)
	if err != nil {
		return false
	}
	for pid, p := range records {
		if p.UID != os.Getuid() || !strings.Contains(p.Args, "codex") {
			continue
		}
		args := workerproc.Args(pid)
		if len(args) < 2 || filepath.Base(args[0]) != "codex" || !(slices.Contains(args[1:], "exec") || args[1] == "e") {
			continue
		}
		if !strings.Contains(args[0], "/") || args[0] == copy.Launcher || (copy.Root != "" && strings.HasPrefix(args[0], copy.Root+"/")) {
			return true
		}
	}
	return false
}

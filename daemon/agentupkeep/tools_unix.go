//go:build !windows

package agentupkeep

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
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

func fileID(info os.FileInfo) string {
	stat := info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)
}

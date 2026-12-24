//go:build !windows

package agentupkeep

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// ownGroup puts a command in a session of its own, so that stopping it stops
// everything it runs, and what it leaves on purpose is nobody's child.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

func writable(path string) bool { return unix.Access(path, unix.W_OK) == nil }

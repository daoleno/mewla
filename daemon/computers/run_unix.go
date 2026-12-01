//go:build !windows

package computers

import (
	"os/exec"
	"syscall"
)

// setRunProcessGroup puts the command in its own group, so its timeout stops
// what it started too.
func setRunProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

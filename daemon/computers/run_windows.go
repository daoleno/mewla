//go:build windows

package computers

import (
	"os/exec"
	"strconv"
)

// setRunProcessGroup makes the command's timeout, or its computer's removal,
// stop everything it started: taskkill ends the whole tree (review fix 6).
func setRunProcessGroup(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		if err := kill.Run(); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
}

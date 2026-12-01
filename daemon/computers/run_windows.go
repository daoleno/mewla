//go:build windows

package computers

import "os/exec"

func setRunProcessGroup(*exec.Cmd) {}

//go:build unix

package macupdate

import "syscall"

// alive: a process with this pid exists.
func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

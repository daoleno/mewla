//go:build unix

package repomap

import "syscall"

// LowerPriority makes this process (and the git it starts) yield to the
// computer's other work: a map is never urgent.
func LowerPriority() {
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, 0, 10)
}

//go:build !windows

package computers

import (
	"os"
	"syscall"
)

// openPlain opens path for reading without ever waiting: a FIFO put in a
// plain file's place after it was checked opens at once instead of blocking.
func openPlain(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

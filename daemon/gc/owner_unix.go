//go:build unix

package gc

import (
	"io/fs"
	"os"
	"syscall"
)

// anothers says a file belongs to another user than the daemon's.
func anothers(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) != os.Geteuid()
}

//go:build unix

package gc

import (
	"io/fs"
	"syscall"
)

// diskUse adds up what files take on disk, one with several names once
// (cargo and bun link files instead of copying them). APFS clones are counted
// whole: what they share cannot be asked cheaply.
type diskUse struct {
	bytes int64
	seen  map[[2]uint64]bool
}

func newDiskUse() *diskUse { return &diskUse{seen: map[[2]uint64]bool{}} }

func (u *diskUse) add(info fs.FileInfo) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() {
		return
	}
	if st.Nlink > 1 {
		id := [2]uint64{uint64(st.Dev), uint64(st.Ino)}
		if u.seen[id] {
			return
		}
		u.seen[id] = true
	}
	u.bytes += st.Blocks * 512
}

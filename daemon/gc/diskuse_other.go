//go:build !unix

package gc

import "io/fs"

type diskUse struct{ bytes int64 }

func newDiskUse() *diskUse { return &diskUse{} }

func (u *diskUse) add(info fs.FileInfo) {
	if info.Mode().IsRegular() {
		u.bytes += info.Size()
	}
}

//go:build !unix

package gc

import "io/fs"

// anothers is not asked on Windows: containers there run in a virtual machine
// and leave no other owner on the person's files.
func anothers(fs.FileInfo) bool { return false }

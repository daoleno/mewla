//go:build windows

package computers

import "os"

// openPlain opens path for reading; Windows has no FIFOs in the file system.
func openPlain(path string) (*os.File, error) { return os.Open(path) }
